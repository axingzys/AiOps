package availabilityprobe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gosnmp/gosnmp"
)

const MaxSNMPInterfaces = 512

var ErrSNMPInterfacesUnavailable = errors.New("SNMP 未返回接口状态，请核对 IF-MIB 读取权限")

type SNMPInterface struct {
	Index            uint32   `json:"index"`
	Name             string   `json:"name"`
	Alias            string   `json:"alias"`
	Type             uint64   `json:"interfaceType,omitempty"`
	Admin            uint64   `json:"admin"`
	Oper             uint64   `json:"oper"`
	Speed            uint64   `json:"speed"`
	InBytes          *uint64  `json:"inBytes,omitempty"`
	OutBytes         *uint64  `json:"outBytes,omitempty"`
	InErrors         *uint64  `json:"inErrors,omitempty"`
	OutErrors        *uint64  `json:"outErrors,omitempty"`
	InDiscards       *uint64  `json:"inDiscards,omitempty"`
	OutDiscards      *uint64  `json:"outDiscards,omitempty"`
	InBroadcastPkts  *uint64  `json:"inBroadcastPkts,omitempty"`
	OutBroadcastPkts *uint64  `json:"outBroadcastPkts,omitempty"`
	InMulticastPkts  *uint64  `json:"inMulticastPkts,omitempty"`
	OutMulticastPkts *uint64  `json:"outMulticastPkts,omitempty"`
	IPAddresses      []string `json:"ipAddresses,omitempty"`
	Discontinuity    *uint64  `json:"discontinuity,omitempty"`
}

type SNMPInterfaceSnapshot struct {
	Uptime     uint64            `json:"uptime"`
	Interfaces []SNMPInterface   `json:"interfaces"`
	Truncated  bool              `json:"truncated"`
	SampledAt  time.Time         `json:"-"`
	Health     *SNMPDeviceHealth `json:"health,omitempty"`
}

// ReadSNMPInterfaces samples IF-MIB before reading optional device health.
func ReadSNMPInterfaces(ctx context.Context, config Config) (SNMPInterfaceSnapshot, error) {
	var snapshot SNMPInterfaceSnapshot
	session := snmpSession(ctx, config)
	session.MaxRepetitions = 12
	if err := session.Connect(); err != nil {
		return snapshot, err
	}
	defer session.Conn.Close()

	const sysUpTime = ".1.3.6.1.2.1.1.3.0"
	system, err := session.Get([]string{sysUpTime})
	if err != nil {
		return snapshot, err
	}
	if system.Error != gosnmp.NoError || len(system.Variables) != 1 || system.Variables[0].Name != sysUpTime || system.Variables[0].Type != gosnmp.TimeTicks {
		return snapshot, errors.New("SNMP 未返回有效的 sysUpTime")
	}
	snapshot.Uptime = gosnmp.ToBigInt(system.Variables[0].Value).Uint64()

	table := make(map[uint32]*SNMPInterface)
	for _, extended := range []bool{false, true} {
		base := ".1.3.6.1.2.1.2.2.1"
		if extended {
			base = ".1.3.6.1.2.1.31.1.1.1"
		}
		scanned := 0
		limit := errors.New("SNMP 接口表超过单次采集上限")
		err := session.BulkWalk(base, func(pdu gosnmp.SnmpPDU) error {
			scanned++
			if scanned > MaxSNMPInterfaces*32 {
				return limit
			}
			column, key, ok := strings.Cut(strings.TrimPrefix(pdu.Name, base+"."), ".")
			index, parseErr := strconv.ParseUint(key, 10, 32)
			if !ok || parseErr != nil || index == 0 {
				return nil
			}
			port := table[uint32(index)]
			if port == nil && !extended {
				if len(table) == MaxSNMPInterfaces {
					snapshot.Truncated = true
					return nil
				}
				port = &SNMPInterface{Index: uint32(index)}
				table[port.Index] = port
			}
			if port != nil {
				digestInterfaceVariable(port, column, extended, pdu)
			}
			return nil
		})
		if errors.Is(err, limit) {
			snapshot.Truncated = true
		} else if err != nil {
			return snapshot, err
		}
	}
	readSNMPInterfaceIPs(ctx, session, table)
	snapshot.Interfaces = make([]SNMPInterface, 0, len(table))
	for _, port := range table {
		if port.Admin != 0 && port.Oper != 0 {
			snapshot.Interfaces = append(snapshot.Interfaces, *port)
		}
	}
	if len(snapshot.Interfaces) == 0 {
		return snapshot, ErrSNMPInterfacesUnavailable
	}
	sort.Slice(snapshot.Interfaces, func(i, j int) bool { return snapshot.Interfaces[i].Index < snapshot.Interfaces[j].Index })
	snapshot.SampledAt = time.Now()
	snapshot.Health = readSNMPDeviceHealth(ctx, session)
	return snapshot, nil
}

func readSNMPInterfaceIPs(ctx context.Context, session *gosnmp.GoSNMP, table map[uint32]*SNMPInterface) {
	if len(table) == 0 || ctx.Err() != nil {
		return
	}
	parent := session.Context
	subCtx, cancel := context.WithTimeout(ctx, time.Second)
	session.Context = subCtx
	defer func() {
		cancel()
		session.Context = parent
	}()

	const (
		ipAdEntIfIndex = ".1.3.6.1.2.1.4.20.1.2"
		ipAdEntNetMask = ".1.3.6.1.2.1.4.20.1.3"
		maxIPRows      = 256
	)
	ifIndexByIP := make(map[string]uint32)
	maskByIP := make(map[string]int)
	var rows int
	errStop := errors.New("ip table limit")
	_ = session.BulkWalk(ipAdEntIfIndex, func(pdu gosnmp.SnmpPDU) error {
		rows++
		if rows > maxIPRows {
			return errStop
		}
		ipText := strings.TrimPrefix(pdu.Name, ipAdEntIfIndex+".")
		if net.ParseIP(ipText).To4() == nil {
			return nil
		}
		if pdu.Type == gosnmp.Integer {
			idx := gosnmp.ToBigInt(pdu.Value).Int64()
			if idx > 0 && idx <= 1<<32-1 {
				ifIndexByIP[ipText] = uint32(idx)
			}
		}
		return nil
	})
	if len(ifIndexByIP) == 0 {
		return
	}
	rows = 0
	_ = session.BulkWalk(ipAdEntNetMask, func(pdu gosnmp.SnmpPDU) error {
		rows++
		if rows > maxIPRows {
			return errStop
		}
		ipText := strings.TrimPrefix(pdu.Name, ipAdEntNetMask+".")
		if _, ok := ifIndexByIP[ipText]; !ok {
			return nil
		}
		if maskText, ok := pdu.Value.(string); ok {
			if maskIP := net.ParseIP(strings.TrimSpace(maskText)).To4(); maskIP != nil {
				ones, bits := net.IPMask(maskIP).Size()
				if bits == 32 {
					maskByIP[ipText] = ones
				}
			}
		}
		return nil
	})
	for ipText, ifIdx := range ifIndexByIP {
		port := table[ifIdx]
		if port == nil {
			continue
		}
		entry := ipText
		if prefix, ok := maskByIP[ipText]; ok {
			entry = fmt.Sprintf("%s/%d", ipText, prefix)
		}
		if !slices.Contains(port.IPAddresses, entry) {
			port.IPAddresses = append(port.IPAddresses, entry)
		}
	}
	for _, port := range table {
		if len(port.IPAddresses) > 1 {
			sort.Strings(port.IPAddresses)
		}
	}
}

func digestInterfaceVariable(port *SNMPInterface, column string, extended bool, pdu gosnmp.SnmpPDU) {
	if pdu.Type == gosnmp.OctetString {
		text := snmpText(pdu, 128)
		if (extended && column == "1" && text != "") || (!extended && column == "2") {
			port.Name = text
		}
		if extended && column == "18" {
			port.Alias = text
		}
		return
	}
	value := gosnmp.ToBigInt(pdu.Value).Uint64()
	if extended && pdu.Type == gosnmp.Counter64 {
		switch column {
		case "6":
			port.InBytes = &value
		case "8":
			port.InMulticastPkts = &value
		case "9":
			port.InBroadcastPkts = &value
		case "10":
			port.OutBytes = &value
		case "12":
			port.OutMulticastPkts = &value
		case "13":
			port.OutBroadcastPkts = &value
		}
	}
	if extended && column == "15" && pdu.Type == gosnmp.Gauge32 && value > 0 {
		port.Speed = value * 1_000_000
	}
	if extended && column == "19" && pdu.Type == gosnmp.TimeTicks {
		port.Discontinuity = &value
	}
	if extended {
		return
	}
	switch column {
	case "3":
		if pdu.Type == gosnmp.Integer && value > 0 && value <= 1<<31-1 {
			port.Type = value
		}
	case "5":
		if pdu.Type == gosnmp.Gauge32 && value < 4_294_967_295 {
			port.Speed = value
		}
	case "7":
		if pdu.Type == gosnmp.Integer {
			port.Admin = value
		}
	case "8":
		if pdu.Type == gosnmp.Integer {
			port.Oper = value
		}
	case "13", "14", "19", "20":
		if pdu.Type == gosnmp.Counter32 {
			switch column {
			case "13":
				port.InDiscards = &value
			case "14":
				port.InErrors = &value
			case "19":
				port.OutDiscards = &value
			case "20":
				port.OutErrors = &value
			}
		}
	}
}

func snmpText(pdu gosnmp.SnmpPDU, maxRunes int) string {
	value, ok := pdu.Value.([]byte)
	if !ok || pdu.Type != gosnmp.OctetString {
		return ""
	}
	text := []rune(strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, string(value))))
	if len(text) > maxRunes {
		text = text[:maxRunes]
	}
	return string(text)
}
