package asset

import (
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
)

const (
	NetworkDeviceVPNPurpose     = "network_device.vpn"
	NetworkVPNInspectInterval   = 10 * time.Minute
	maxPublicIPChangeHistory    = 20
)

var (
	ErrNetworkVPNCredential  = errors.New("请选择可用的 SSH 用户名密码凭据")
	ErrNetworkVPNFingerprint = errors.New("请输入设备 SSH 证书的 SHA-256 指纹")
	ErrNetworkVPNDevice      = errors.New("VPN 用户采集仅支持防火墙")
)

type NetworkDeviceVPN struct {
	DeviceID      uint      `gorm:"primaryKey;autoIncrement:false"`
	CredentialID  uint      `gorm:"not null;index"`
	Enabled       bool      `gorm:"not null;index:idx_network_vpn_due,priority:1"`
	Port          uint16    `gorm:"not null"`
	Fingerprint   string    `gorm:"size:64;not null"`
	Generation    uint64    `gorm:"not null"`
	NextPollAt    time.Time `gorm:"index:idx_network_vpn_due,priority:2"`
	LastAttemptAt *time.Time
	LastSuccessAt *time.Time
	LastInspectAt *time.Time
	LastError     string `gorm:"size:300"`
	OnlineCount   *int
	Snapshot      *availabilityprobe.VPNUsers `gorm:"serializer:json;type:mediumtext"`
}

func (NetworkDeviceVPN) TableName() string { return "asset_network_device_vpn_monitors" }

type NetworkVPNInput struct {
	Enabled      bool   `json:"enabled"`
	CredentialID uint   `json:"credentialId"`
	Port         uint16 `json:"port"`
	Fingerprint  string `json:"fingerprint" binding:"max=100"`
}

func (input NetworkVPNInput) Config() (NetworkDeviceVPN, error) {
	if !input.Enabled {
		return NetworkDeviceVPN{}, nil
	}
	if input.CredentialID == 0 {
		return NetworkDeviceVPN{}, ErrNetworkVPNCredential
	}
	fingerprint := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(input.Fingerprint)), ":", "")
	decoded, err := hex.DecodeString(fingerprint)
	if err != nil || len(decoded) != 32 {
		return NetworkDeviceVPN{}, ErrNetworkVPNFingerprint
	}
	port := input.Port
	if port == 0 {
		port = 22
	}
	return NetworkDeviceVPN{Enabled: true, CredentialID: input.CredentialID, Port: port, Fingerprint: fingerprint}, nil
}

func (m NetworkDeviceVPN) Status(now time.Time) string {
	return networkMonitorStatus(m.Enabled, m.LastError, m.LastSuccessAt, now)
}

func BuildNetworkVPNSnapshot(previous *availabilityprobe.VPNUsers, prevAt *time.Time, current *availabilityprobe.VPNUsers, now time.Time) *availabilityprobe.VPNUsers {
	if current == nil {
		return nil
	}
	if current.Certificate != nil && current.Certificate.NotAfter != "" {
		if notAfter, err := time.Parse(time.RFC3339, current.Certificate.NotAfter); err == nil {
			days := int(math.Floor(notAfter.Sub(now).Hours() / 24))
			current.Certificate.DaysRemaining = &days
		}
	}
	if current.Inspection == nil && previous != nil && previous.Inspection != nil {
		copied := *previous.Inspection
		current.Inspection = &copied
	} else if current.Inspection != nil && previous != nil && previous.Inspection != nil {
		history := append([]availabilityprobe.PublicIPChange(nil), previous.Inspection.PublicIPChanges...)
		prevIPs := externalInterfaceIPs(previous.Inspection)
		curIPs := externalInterfaceIPs(current.Inspection)
		var detected []availabilityprobe.PublicIPChange
		for iface, newIP := range curIPs {
			oldIP := prevIPs[iface]
			if oldIP != "" && newIP != "" && oldIP != newIP {
				detected = append(detected, availabilityprobe.PublicIPChange{
					Interface:  iface,
					OldIP:      oldIP,
					NewIP:      newIP,
					DetectedAt: now.UTC().Format(time.RFC3339),
				})
			}
		}
		if len(detected) > 0 {
			history = append(detected, history...)
			if len(history) > maxPublicIPChangeHistory {
				history = history[:maxPublicIPChangeHistory]
			}
		}
		current.Inspection.PublicIPChanges = history
	}

	if previous != nil && prevAt != nil {
		elapsed := now.Sub(*prevAt).Seconds()
		if elapsed > 0 && elapsed <= NetworkMonitorFreshness.Seconds() && len(previous.SystemDiscards) > 0 && len(current.SystemDiscards) > 0 {
			prevCounts := make(map[string]uint64, len(previous.SystemDiscards))
			for _, item := range previous.SystemDiscards {
				prevCounts[item.Reason] = item.Count
			}
			var totalRate float64
			hasRate := false
			categories := map[string]float64{
				"ttl_exceed":          0,
				"service_manage_deny": 0,
				"car":                 0,
				"fragment":            0,
				"session_limit":       0,
				"nat":                 0,
				"slb":                 0,
				"other":               0,
			}
			for i := range current.SystemDiscards {
				reason := current.SystemDiscards[i].Reason
				prevVal, ok := prevCounts[reason]
				if !ok || current.SystemDiscards[i].Count < prevVal {
					continue
				}
				rate := float64(current.SystemDiscards[i].Count-prevVal) / elapsed
				current.SystemDiscards[i].RatePerSec = &rate
				totalRate += rate
				categories[ClassifyDiscardReason(reason)] += rate
				hasRate = true
			}
			if hasRate {
				current.TotalDiscardRate = &totalRate
				categories["total"] = totalRate
				current.CategoryDiscardRates = categories
			}
		}
	}
	return current
}

func ClassifyDiscardReason(reason string) string {
	lower := strings.ToLower(reason)
	switch {
	case strings.Contains(lower, "ttl exceed"):
		return "ttl_exceed"
	case strings.Contains(lower, "service-manage deny"):
		return "service_manage_deny"
	case strings.Contains(lower, "car"):
		return "car"
	case strings.Contains(lower, "frag"):
		return "fragment"
	case strings.Contains(lower, "session") || strings.Contains(lower, "bwm"):
		return "session_limit"
	case strings.Contains(lower, "nat") || strings.Contains(lower, "rev port"):
		return "nat"
	case strings.Contains(lower, "slb"):
		return "slb"
	default:
		return "other"
	}
}

func externalInterfaceIPs(insp *availabilityprobe.FirewallInspection) map[string]string {
	result := make(map[string]string)
	if insp == nil {
		return result
	}
	for _, item := range insp.InterfaceIPs {
		if item.IPMask == "" {
			continue
		}
		zone := strings.ToLower(insp.InterfaceZones[item.Interface])
		if strings.HasPrefix(strings.ToLower(item.Interface), "dialer") || zone == "untrust" {
			result[item.Interface] = item.IPMask
		}
	}
	return result
}
