package asset

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
)

const (
	NetworkDeviceMonitorMenuCode = "network_device_monitoring"
	NetworkDeviceSNMPPurpose     = "network_device.snmp"
	NetworkMonitorInterval       = time.Minute
	NetworkMonitorFreshness      = 90 * time.Second
)

var (
	ErrNetworkMonitorCredential = errors.New("请选择可用的只读 SNMP 凭据")
	ErrNetworkMonitorInterface  = errors.New("接口已变化，请刷新后重试")
)

type NetworkDeviceMonitor struct {
	DeviceID      uint      `gorm:"primaryKey;autoIncrement:false"`
	CredentialID  uint      `gorm:"not null;index"`
	Enabled       bool      `gorm:"not null;index:idx_network_monitor_due,priority:1"`
	Port          uint16    `gorm:"not null"`
	Auth          string    `gorm:"size:12"`
	Privacy       string    `gorm:"size:12"`
	Context       string    `gorm:"size:100"`
	Generation    uint64    `gorm:"not null"`
	NextPollAt    time.Time `gorm:"index:idx_network_monitor_due,priority:2"`
	LastAttemptAt *time.Time
	LastSuccessAt *time.Time
	LastError     string                  `gorm:"size:300"`
	Snapshot      *NetworkMonitorSnapshot `gorm:"serializer:json;type:mediumtext"`
	KeyInterfaces []NetworkInterfaceKey   `gorm:"serializer:json;type:text"`
	LinkStates    []NetworkLinkState      `gorm:"serializer:json;type:mediumtext"`
	LinkChannelID uint                    `gorm:"not null;default:0"`
	AlertPolicy   *NetworkAlertPolicy     `gorm:"serializer:json;type:text"`
	AlertStates   []NetworkAlertState     `gorm:"serializer:json;type:mediumtext"`
}

func (NetworkDeviceMonitor) TableName() string { return "asset_network_device_monitors" }

type NetworkInterfaceKey struct {
	Index uint32 `json:"index"`
	Name  string `json:"name"`
}

type NetworkMonitorSnapshot struct {
	At        time.Time                           `json:"at"`
	Uptime    uint64                              `json:"uptime"`
	Truncated bool                                `json:"truncated"`
	Ports     []NetworkPortSample                 `json:"ports"`
	Health    *availabilityprobe.SNMPDeviceHealth `json:"health,omitempty"`
}

type NetworkPortSample struct {
	availabilityprobe.SNMPInterface
	InBPS           *float64 `json:"inBps"`
	OutBPS          *float64 `json:"outBps"`
	ErrorRate       *float64 `json:"errorRate"`
	DiscardRate     *float64 `json:"discardRate"`
	BroadcastRate   *float64 `json:"broadcastRate,omitempty"`
	MulticastRate   *float64 `json:"multicastRate,omitempty"`
	SpeedDowngraded bool     `json:"speedDowngraded,omitempty"`
}

type NetworkMonitorInput struct {
	Enabled      bool   `json:"enabled"`
	CredentialID uint   `json:"credentialId"`
	Port         uint16 `json:"port"`
	Auth         string `json:"auth" binding:"omitempty,oneof=SHA SHA256 SHA512"`
	Privacy      string `json:"privacy" binding:"omitempty,oneof=AES AES256"`
	Context      string `json:"context" binding:"max=100"`
}

func (input NetworkMonitorInput) Config() NetworkDeviceMonitor {
	port, auth, privacy := input.Port, input.Auth, input.Privacy
	if port == 0 {
		port = 161
	}
	if auth == "" {
		auth = "SHA"
	}
	if privacy == "" {
		privacy = "AES"
	}
	return NetworkDeviceMonitor{
		Enabled: input.Enabled, CredentialID: input.CredentialID, Port: port,
		Auth: auth, Privacy: privacy, Context: strings.TrimSpace(input.Context),
	}
}

func NetworkDeviceHost(address string) string {
	if _, err := netip.ParseAddr(address); err == nil {
		return address
	}
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	parsed, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return parsed.Hostname()
}

func (m NetworkDeviceMonitor) ProbeConfig(host string, credential *Credential) (availabilityprobe.Config, error) {
	if err := ValidateCredentialForBinding(credential, CredentialOptionQuery{Purpose: NetworkDeviceSNMPPurpose}); err != nil {
		return availabilityprobe.Config{}, ErrNetworkMonitorCredential
	}
	config := availabilityprobe.Config{
		Type: "snmp", Target: net.JoinHostPort(host, strconv.Itoa(int(m.Port))), Timeout: 2,
		Username: credential.Username, Password: credential.Password, Passphrase: credential.Passphrase,
		Options: availabilityprobe.Options{SNMPVersion: "2"},
	}
	if credential.AuthMethod == "snmp_v3" {
		if credential.Username == "" || credential.Password == "" || credential.Passphrase == "" {
			return availabilityprobe.Config{}, errors.New("SNMPv3 凭据需包含用户名、认证密码和加密密码")
		}
		config.Options.SNMPVersion = "3"
		config.Options.SNMPLevel = "authPriv"
		config.Options.SNMPAuth = m.Auth
		config.Options.SNMPPrivacy = m.Privacy
		config.Options.SNMPContext = m.Context
	} else if credential.Password == "" {
		return availabilityprobe.Config{}, ErrNetworkMonitorCredential
	}
	return config, nil
}

func (m NetworkDeviceMonitor) Status(now time.Time) string {
	return networkMonitorStatus(m.Enabled, m.LastError, m.LastSuccessAt, now)
}

func networkMonitorStatus(enabled bool, lastError string, lastSuccessAt *time.Time, now time.Time) string {
	switch {
	case !enabled:
		return "paused"
	case lastError != "":
		return "failed"
	case lastSuccessAt == nil:
		return "waiting"
	case now.Sub(*lastSuccessAt) > NetworkMonitorFreshness:
		return "stale"
	default:
		return "ok"
	}
}

func BuildNetworkMonitorSnapshot(previous *NetworkMonitorSnapshot, row availabilityprobe.SNMPInterfaceSnapshot, now time.Time) NetworkMonitorSnapshot {
	snapshot := NetworkMonitorSnapshot{
		At: now, Uptime: row.Uptime, Truncated: row.Truncated, Health: row.Health,
		Ports: make([]NetworkPortSample, 0, len(row.Interfaces)),
	}
	oldPorts := make(map[uint32]NetworkPortSample)
	var seconds float64
	if previous != nil && row.Uptime >= previous.Uptime {
		elapsed := now.Sub(previous.At)
		if elapsed > 0 && elapsed <= NetworkMonitorFreshness {
			seconds = elapsed.Seconds()
			for _, port := range previous.Ports {
				oldPorts[port.Index] = port
			}
		}
	}
	for _, port := range row.Interfaces {
		current := NetworkPortSample{SNMPInterface: port}
		old, hasOld := oldPorts[port.Index]
		if hasOld && old.Name == port.Name && old.Oper == 1 && port.Oper == 1 && old.Admin == 1 && port.Admin == 1 && sameDiscontinuity(old.Discontinuity, port.Discontinuity) {
			current.InBPS = networkCounterRate(old.InBytes, port.InBytes, seconds, 8)
			current.OutBPS = networkCounterRate(old.OutBytes, port.OutBytes, seconds, 8)
			current.ErrorRate = sumNetworkRates(networkCounterRate(old.InErrors, port.InErrors, seconds, 1), networkCounterRate(old.OutErrors, port.OutErrors, seconds, 1))
			current.DiscardRate = sumNetworkRates(networkCounterRate(old.InDiscards, port.InDiscards, seconds, 1), networkCounterRate(old.OutDiscards, port.OutDiscards, seconds, 1))
			current.BroadcastRate = sumNetworkRates(networkCounterRate(old.InBroadcastPkts, port.InBroadcastPkts, seconds, 1), networkCounterRate(old.OutBroadcastPkts, port.OutBroadcastPkts, seconds, 1))
			current.MulticastRate = sumNetworkRates(networkCounterRate(old.InMulticastPkts, port.InMulticastPkts, seconds, 1), networkCounterRate(old.OutMulticastPkts, port.OutMulticastPkts, seconds, 1))
		}
		if port.Admin == 1 && port.Oper == 1 {
			current.SpeedDowngraded = isPortSpeedDowngraded(port, old, hasOld && old.Name == port.Name)
		}
		snapshot.Ports = append(snapshot.Ports, current)
	}
	return snapshot
}

func isPortSpeedDowngraded(current availabilityprobe.SNMPInterface, previous NetworkPortSample, hasPrevious bool) bool {
	if current.Speed == 0 {
		return false
	}
	upper := strings.ToUpper(strings.TrimSpace(current.Name))
	switch {
	case strings.HasPrefix(upper, "10GE"), strings.HasPrefix(upper, "XGE"):
		if current.Speed < 10_000_000_000 {
			return true
		}
	case strings.HasPrefix(upper, "GE"):
		if current.Speed < 1_000_000_000 {
			return true
		}
	}
	return hasPrevious && previous.Oper == 1 && previous.Speed > current.Speed
}

func sameDiscontinuity(old, current *uint64) bool {
	return (old == nil && current == nil) || (old != nil && current != nil && *old == *current)
}

func networkCounterRate(old, current *uint64, seconds, multiplier float64) *float64 {
	if old == nil || current == nil || *current < *old {
		return nil
	}
	value := float64(*current-*old) / seconds * multiplier
	return &value
}

func sumNetworkRates(in, out *float64) *float64 {
	if in == nil || out == nil {
		return nil
	}
	rate := *in + *out
	return &rate
}

func NetworkMonitorMetricSelector(deviceID uint, port uint32, generation uint64) string {
	return fmt.Sprintf(`{__name__=~"opshub_network_interface_(bps|utilization_percent|errors_per_second|discards_per_second|broadcast_per_second|multicast_per_second)",network_device_id="%d",interface_index="%d",monitor_generation="%d"}`, deviceID, port, generation)
}

type NetworkDeviceMonitorRepo interface {
	Inventory(context.Context) ([]NetworkDevice, []NetworkDeviceMonitor, error)
	Device(context.Context, uint) (*NetworkDevice, *NetworkDeviceMonitor, error)
	Configure(context.Context, uint, NetworkDeviceMonitor) error
	SetKeyInterface(context.Context, uint, NetworkInterfaceKey, bool) error
	Due(context.Context, time.Time, int) ([]NetworkDeviceMonitor, error)
	Claim(context.Context, NetworkDeviceMonitor, time.Time) (bool, error)
	Record(context.Context, NetworkDeviceMonitor, time.Time, *NetworkMonitorSnapshot, string) error
	Fresh(context.Context, time.Time) ([]NetworkDeviceMonitor, error)
	LinkEvents(context.Context, uint) ([]NetworkLinkEvent, error)
	LinkEvent(context.Context, uint, uint) (*NetworkLinkEvent, error)
	LinkChannels(context.Context) ([]NetworkLinkChannel, error)
	SetLinkChannel(context.Context, uint, uint) error
	DueLinkNotifications(context.Context, time.Time) ([]NetworkLinkEvent, error)
	ClaimLinkNotification(context.Context, uint, time.Time, time.Time) (bool, error)
	FinishLinkNotification(context.Context, NetworkLinkEvent, time.Time, string, string, string) error
	SetVPNPortalMonitor(context.Context, uint, uint) error
	VPN(context.Context, uint) (*NetworkDevice, *NetworkDeviceVPN, error)
	ConfigureVPN(context.Context, uint, NetworkDeviceVPN) error
	DueVPN(context.Context, time.Time, int) ([]NetworkDeviceVPN, error)
	ClaimVPN(context.Context, NetworkDeviceVPN, time.Time) (bool, error)
	RecordVPN(context.Context, NetworkDeviceVPN, time.Time, *availabilityprobe.VPNUsers, string) error
	FreshVPN(context.Context, time.Time) ([]NetworkDeviceVPN, error)
	DeviceAlerts(context.Context, uint) ([]NetworkDeviceAlertEvent, error)
	SetAlertPolicy(context.Context, uint, NetworkAlertPolicy) error
	TriggerInspect(context.Context, uint, time.Time) error
	DueDeviceAlertNotifications(context.Context, time.Time) ([]NetworkDeviceAlertEvent, error)
	ClaimDeviceAlertNotification(context.Context, uint, time.Time, time.Time) (bool, error)
	FinishDeviceAlertNotification(context.Context, NetworkDeviceAlertEvent, time.Time, string, string, string) error
}
