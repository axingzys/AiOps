package asset

import (
	"errors"
	"fmt"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
)

const (
	NetworkLinkDown      = "down"
	NetworkLinkRecovered = "recovered"
	NetworkLinkResource  = "network_device"
)

var ErrNetworkLinkChannel = errors.New("请选择已启用的告警通道")

type NetworkLinkState struct {
	NetworkInterfaceKey
	Observed string `json:"observed,omitempty"`
	Firing   bool   `json:"firing,omitempty"`
}

type NetworkLinkEvent struct {
	ID             uint       `gorm:"primaryKey" json:"id"`
	DeviceID       uint       `gorm:"index:idx_network_link_device_time,priority:1" json:"-"`
	DeviceName     string     `gorm:"size:100" json:"-"`
	DeviceAddress  string     `gorm:"size:255" json:"-"`
	Generation     uint64     `json:"-"`
	InterfaceIndex uint32     `json:"interfaceIndex"`
	InterfaceName  string     `gorm:"size:128" json:"interfaceName"`
	Kind           string     `gorm:"size:12" json:"kind"`
	OccurredAt     time.Time  `gorm:"type:datetime(3);index:idx_network_link_device_time,priority:2" json:"occurredAt"`
	ChannelID      uint       `json:"-"`
	Delivery       string     `gorm:"size:12;index:idx_network_link_delivery,priority:1" json:"delivery,omitempty"`
	NextDelivery   *time.Time `gorm:"type:datetime(3);index:idx_network_link_delivery,priority:2" json:"-"`
}

func (NetworkLinkEvent) TableName() string { return "asset_network_link_events" }

func (e NetworkLinkEvent) DetailPath() string {
	return fmt.Sprintf("/monitor/network-devices?deviceId=%d&interface=%d&at=%d&event=%d", e.DeviceID, e.InterfaceIndex, e.OccurredAt.UnixMilli(), e.ID)
}

type NetworkLinkChannel struct {
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	ChannelType string `json:"channelType"`
}

func NetworkLinkStatus(port availabilityprobe.SNMPInterface) string {
	switch {
	case port.Admin == 2:
		return "disabled"
	case port.Admin == 1 && port.Oper == 1:
		return "up"
	case port.Admin == 1 && (port.Oper == 2 || port.Oper == 6 || port.Oper == 7):
		return NetworkLinkDown
	default:
		return "unknown"
	}
}

// EvaluateNetworkLinks applies two consecutive observations for each key interface.
// A failed or incomplete observation ends the streak without confirming a recovery.
func EvaluateNetworkLinks(m NetworkDeviceMonitor, snapshot *NetworkMonitorSnapshot) ([]NetworkLinkState, []NetworkLinkEvent) {
	active := make(map[NetworkInterfaceKey]NetworkLinkState, len(m.LinkStates))
	for _, state := range m.LinkStates {
		active[state.NetworkInterfaceKey] = state
	}
	observed := make(map[NetworkInterfaceKey]string)
	continuous := false
	if snapshot != nil {
		continuous = m.Snapshot != nil && m.LastError == "" && snapshot.Uptime >= m.Snapshot.Uptime &&
			snapshot.At.After(m.Snapshot.At) && snapshot.At.Sub(m.Snapshot.At) <= NetworkMonitorFreshness
		for _, port := range snapshot.Ports {
			key := NetworkInterfaceKey{Index: port.Index, Name: port.Name}
			observed[key] = NetworkLinkStatus(port.SNMPInterface)
		}
	}
	var states []NetworkLinkState
	var events []NetworkLinkEvent
	for _, key := range m.KeyInterfaces {
		state := active[key]
		state.NetworkInterfaceKey = key
		status := observed[key]
		if status == "disabled" {
			continue
		}
		if status != "up" && status != NetworkLinkDown {
			status = ""
		}
		if continuous && status != "" && state.Observed == status && state.Firing != (status == NetworkLinkDown) {
			state.Firing = status == NetworkLinkDown
			kind := NetworkLinkRecovered
			if state.Firing {
				kind = NetworkLinkDown
			}
			event := NetworkLinkEvent{DeviceID: m.DeviceID, Generation: m.Generation, InterfaceIndex: key.Index, InterfaceName: key.Name,
				Kind: kind, OccurredAt: snapshot.At, ChannelID: m.LinkChannelID}
			if event.ChannelID != 0 {
				event.Delivery, event.NextDelivery = "pending", &event.OccurredAt
			}
			events = append(events, event)
		}
		state.Observed = status
		if state.Observed != "" || state.Firing {
			states = append(states, state)
		}
	}
	return states, events
}
