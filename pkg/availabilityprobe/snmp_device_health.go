package availabilityprobe

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"
)

const (
	snmpHealthTimeout  = 3 * time.Second
	snmpHealthRowLimit = 64
	snmpSystemName     = ".1.3.6.1.2.1.1.5.0"
	snmpSystemDesc     = ".1.3.6.1.2.1.1.1.0"
	snmpSystemObjectID = ".1.3.6.1.2.1.1.2.0"
	snmpEntityClass    = ".1.3.6.1.2.1.47.1.1.1.1.5"
	snmpEntityModel    = ".1.3.6.1.2.1.47.1.1.1.1.13"
	snmpEntitySoftware = ".1.3.6.1.2.1.47.1.1.1.1.10"
	snmpEntityFirmware = ".1.3.6.1.2.1.47.1.1.1.1.9"
	snmpHuaweiEntity   = ".1.3.6.1.4.1.2011.5.25.31.1.1"
	snmpHuaweiCPU      = snmpHuaweiEntity + ".1.1.5"
	snmpHuaweiMemory   = snmpHuaweiEntity + ".1.1.7"
	snmpHuaweiTemp     = snmpHuaweiEntity + ".1.1.11"
	snmpHuaweiFan      = snmpHuaweiEntity + ".10.1.7"
	snmpHuaweiPower    = snmpHuaweiEntity + ".18.1.6"
	snmpHuaweiSessions     = ".1.3.6.1.4.1.2011.6.122.15.1.2.1.4.0"
	snmpHuaweiSessRate     = ".1.3.6.1.4.1.2011.6.122.15.1.2.1.3.0"
	snmpHuaweiTCPSessions  = ".1.3.6.1.4.1.2011.6.122.15.1.2.1.5.0"
	snmpHuaweiUDPSessions  = ".1.3.6.1.4.1.2011.6.122.15.1.2.1.6.0"
	snmpHuaweiICMPSessions = ".1.3.6.1.4.1.2011.6.122.15.1.2.1.7.0"
)

var (
	errHealthColumnDone  = errors.New("SNMP health value found")
	errHealthColumnLimit = errors.New("SNMP health column limit reached")
	huaweiFirewallModel  = regexp.MustCompile("(?i)\\b(?:Eudemon|USG)[0-9][A-Za-z0-9]*(?:[-/][A-Za-z0-9]+)*\\b")
	huaweiProductVersion = regexp.MustCompile("(?i)\\bV[0-9]+R[0-9]+C[0-9]+(?:SPC[0-9]+)?(?:SPH[0-9]+)?\\b")
)

type SNMPDeviceHealth struct {
	SystemName           string               `json:"systemName,omitempty"`
	Description          string               `json:"description,omitempty"`
	Model                string               `json:"model,omitempty"`
	Version              string               `json:"version,omitempty"`
	CPUPercent           *int64               `json:"cpuPercent,omitempty"`
	MemPercent           *int64               `json:"memoryPercent,omitempty"`
	Temperature          *int64               `json:"temperatureC,omitempty"`
	Fans                 *SNMPComponentHealth `json:"fans,omitempty"`
	Power                *SNMPComponentHealth `json:"power,omitempty"`
	ActiveSessions       *uint64              `json:"activeSessions,omitempty"`
	NewSessionsPerSecond *uint64              `json:"newSessionsPerSecond,omitempty"`
	TCPSessions          *uint64              `json:"tcpSessions,omitempty"`
	UDPSessions          *uint64              `json:"udpSessions,omitempty"`
	ICMPSessions         *uint64              `json:"icmpSessions,omitempty"`
	Partial              bool                 `json:"partial,omitempty"`
}

type SNMPComponentHealth struct {
	Normal   int `json:"normal"`
	Abnormal int `json:"abnormal"`
	Standby  int `json:"standby"`
	Unknown  int `json:"unknown"`
}

func readSNMPDeviceHealth(ctx context.Context, session *gosnmp.GoSNMP) *SNMPDeviceHealth {
	ctx, cancel := context.WithTimeout(ctx, snmpHealthTimeout)
	defer cancel()
	session.Context = ctx
	session.MaxOids = 3

	health := &SNMPDeviceHealth{}
	identity, ok := getHealthValues(session, snmpSystemName, snmpSystemDesc, snmpSystemObjectID)
	health.Partial = !ok
	objectID := ""
	for _, pdu := range identity {
		switch pdu.Name {
		case snmpSystemName:
			health.SystemName = snmpText(pdu, 128)
		case snmpSystemDesc:
			health.Description = snmpText(pdu, 256)
		case snmpSystemObjectID:
			if pdu.Type == gosnmp.ObjectIdentifier {
				objectID, _ = pdu.Value.(string)
			}
		}
	}

	const huaweiEnterprise = "1.3.6.1.4.1.2011"
	objectID = strings.TrimPrefix(objectID, ".")
	huawei := objectID == huaweiEnterprise || strings.HasPrefix(objectID, huaweiEnterprise+".") ||
		strings.Contains(strings.ToLower(health.Description), "huawei")
	if huawei {
		readHuaweiHealth(session, health)
	}
	identityOK := readChassisIdentity(session, health)
	if huawei {
		fillHuaweiIdentity(health)
	}
	health.Partial = health.Partial || (!identityOK && (health.Model == "" || health.Version == ""))
	return health
}

func readHuaweiHealth(session *gosnmp.GoSNMP, health *SNMPDeviceHealth) {
	sessionsOK := readHuaweiSessionCounters(session, health)
	var cpuOK, memOK, tempOK, fanOK, powerOK bool
	health.Power, powerOK = readComponentHealth(session, snmpHuaweiPower, true)
	health.CPUPercent, cpuOK = maxHealthValue(session, snmpHuaweiCPU, 0, 100)
	health.MemPercent, memOK = maxHealthValue(session, snmpHuaweiMemory, 0, 100)
	health.Temperature, tempOK = maxHealthValue(session, snmpHuaweiTemp, -100, 200)
	health.Fans, fanOK = readComponentHealth(session, snmpHuaweiFan, false)
	health.Partial = health.Partial || !(sessionsOK && cpuOK && memOK && tempOK && fanOK && powerOK)
}

func readHuaweiSessionCounters(session *gosnmp.GoSNMP, health *SNMPDeviceHealth) bool {
	parent := session.Context
	ctx, cancel := context.WithTimeout(parent, time.Second)
	session.Context = ctx
	defer func() {
		cancel()
		session.Context = parent
	}()

	values, ok := getHealthValues(session, snmpHuaweiSessions, snmpHuaweiSessRate)
	for _, pdu := range values {
		switch pdu.Name {
		case snmpHuaweiSessions:
			health.ActiveSessions = readSessionGauge(pdu)
		case snmpHuaweiSessRate:
			health.NewSessionsPerSecond = readSessionGauge(pdu)
		}
	}
	// Best-effort protocol session counters; never degrade health.Partial if unsupported.
	if protoValues, protoOK := getHealthValues(session, snmpHuaweiTCPSessions, snmpHuaweiUDPSessions, snmpHuaweiICMPSessions); protoOK {
		for _, pdu := range protoValues {
			switch pdu.Name {
			case snmpHuaweiTCPSessions:
				health.TCPSessions = readSessionGauge(pdu)
			case snmpHuaweiUDPSessions:
				health.UDPSessions = readSessionGauge(pdu)
			case snmpHuaweiICMPSessions:
				health.ICMPSessions = readSessionGauge(pdu)
			}
		}
	}
	return ok
}

func readSessionGauge(pdu gosnmp.SnmpPDU) *uint64 {
	// Huawei encodes these instantaneous readings as Counter64.
	switch pdu.Type {
	case gosnmp.Counter64, gosnmp.Counter32, gosnmp.Integer, gosnmp.Gauge32:
		number := gosnmp.ToBigInt(pdu.Value)
		if number.IsUint64() {
			value := number.Uint64()
			return &value
		}
	}
	return nil
}

func fillHuaweiIdentity(health *SNMPDeviceHealth) {
	if health.Model == "" {
		health.Model = huaweiFirewallModel.FindString(health.Description)
	}
	if health.Version == "" {
		health.Version = huaweiProductVersion.FindString(health.Description)
	}
}

func readChassisIdentity(session *gosnmp.GoSNMP, health *SNMPDeviceHealth) bool {
	var chassis string
	ok := walkHealthColumn(session, snmpEntityClass, func(pdu gosnmp.SnmpPDU) bool {
		value, valid := healthInteger(pdu)
		if !valid || value != 3 { // ENTITY-MIB chassis
			return false
		}
		index, err := strconv.ParseUint(strings.TrimPrefix(pdu.Name, snmpEntityClass+"."), 10, 32)
		if err == nil && index > 0 {
			chassis = "." + strconv.FormatUint(index, 10)
		}
		return chassis != ""
	})
	if chassis == "" {
		return ok
	}
	model, software, firmware := snmpEntityModel+chassis, snmpEntitySoftware+chassis, snmpEntityFirmware+chassis
	values, ok := getHealthValues(session, model, software, firmware)
	var firmwareVersion string
	for _, pdu := range values {
		switch pdu.Name {
		case model:
			health.Model = snmpText(pdu, 128)
		case software:
			health.Version = snmpText(pdu, 128)
		case firmware:
			firmwareVersion = snmpText(pdu, 128)
		}
	}
	if health.Version == "" {
		health.Version = firmwareVersion
	}
	return ok
}

func getHealthValues(session *gosnmp.GoSNMP, oids ...string) ([]gosnmp.SnmpPDU, bool) {
	if session.Context.Err() != nil {
		return nil, false
	}
	packet, err := session.Get(oids)
	if err != nil || packet == nil || packet.Error != gosnmp.NoError {
		return nil, false
	}
	return packet.Variables, true
}

func walkHealthColumn(session *gosnmp.GoSNMP, oid string, visit func(gosnmp.SnmpPDU) bool) bool {
	if session.Context.Err() != nil {
		return false
	}
	var rows int
	walk := session.BulkWalk
	if oid == snmpHuaweiPower {
		// The short power table responds faster to GETNEXT on the pilot firewall.
		parent := session.Context
		ctx, cancel := context.WithTimeout(parent, time.Second)
		session.Context = ctx
		defer func() {
			cancel()
			session.Context = parent
		}()
		walk = session.Walk
	}
	err := walk(oid, func(pdu gosnmp.SnmpPDU) error {
		rows++
		if rows > snmpHealthRowLimit {
			return errHealthColumnLimit
		}
		if strings.HasPrefix(pdu.Name, oid+".") && visit(pdu) {
			return errHealthColumnDone
		}
		return nil
	})
	return err == nil || errors.Is(err, errHealthColumnDone)
}

func healthInteger(pdu gosnmp.SnmpPDU) (int64, bool) {
	if pdu.Type != gosnmp.Integer && pdu.Type != gosnmp.Gauge32 {
		return 0, false
	}
	value := gosnmp.ToBigInt(pdu.Value)
	return value.Int64(), value.IsInt64()
}

func maxHealthValue(session *gosnmp.GoSNMP, oid string, lower, upper int64) (*int64, bool) {
	var maximum *int64
	ok := walkHealthColumn(session, oid, func(pdu gosnmp.SnmpPDU) bool {
		if value, valid := healthInteger(pdu); valid && value >= lower && value <= upper && (maximum == nil || value > *maximum) {
			maximum = &value
		}
		return false
	})
	return maximum, ok
}

func readComponentHealth(session *gosnmp.GoSNMP, oid string, hasStandby bool) (*SNMPComponentHealth, bool) {
	var status *SNMPComponentHealth
	ok := walkHealthColumn(session, oid, func(pdu gosnmp.SnmpPDU) bool {
		value, valid := healthInteger(pdu)
		if !valid {
			return false
		}
		if status == nil {
			status = &SNMPComponentHealth{}
		}
		switch {
		case value == 1:
			status.Normal++
		case value == 2:
			status.Abnormal++
		case value == 3 && hasStandby:
			status.Standby++
		default:
			status.Unknown++
		}
		return false
	})
	return status, ok
}
