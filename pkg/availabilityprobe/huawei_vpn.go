package availabilityprobe

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os/exec"
	"time"
)

//go:embed huawei_vpn.py
var huaweiVPNReader string

//go:embed huawei_ssh.py
var huaweiSSHTransport string

type HuaweiVPNConfig struct {
	Host              string `json:"host"`
	Port              uint16 `json:"port"`
	Username          string `json:"username"`
	Password          string `json:"password"`
	Fingerprint       string `json:"fingerprint"`
	IncludeInspection bool   `json:"includeInspection,omitempty"`
}

type VPNUsers struct {
	Count                int                      `json:"count"`
	Gateways             []VPNGateway             `json:"gateways"`
	Users                []VPNUser                `json:"users"`
	Certificate          *DeviceCertificate       `json:"certificate,omitempty"`
	IPPools              []VPNIPPool              `json:"ipPools,omitempty"`
	SystemDiscards       []FirewallDiscardCounter `json:"systemDiscards,omitempty"`
	TotalDiscardRate     *float64                 `json:"totalDiscardRate,omitempty"`
	CategoryDiscardRates map[string]float64       `json:"categoryDiscardRates,omitempty"`
	PPPoESessions        []PPPoESession           `json:"pppoeSessions,omitempty"`
	IPsec                *IPsecSummary            `json:"ipsec,omitempty"`
	Inspection           *FirewallInspection      `json:"inspection,omitempty"`
}

type VPNGateway struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type VPNUser struct {
	Gateway      string    `json:"gateway"`
	Username     string    `json:"username"`
	AssignedIP   string    `json:"assignedIp"`
	ClientIP     string    `json:"clientIp,omitempty"`
	AuthMode     string    `json:"authMode,omitempty"`
	TunnelMode   string    `json:"tunnelMode,omitempty"`
	UpstreamMB   *float64  `json:"upstreamMB,omitempty"`
	DownstreamMB *float64  `json:"downstreamMB,omitempty"`
	Group        string    `json:"group,omitempty"`
	Role         string    `json:"role,omitempty"`
	LoginAt      time.Time `json:"loginAt"`
}

type DeviceCertificate struct {
	Subject       string  `json:"subject,omitempty"`
	NotBefore     string  `json:"notBefore,omitempty"`
	NotAfter      string  `json:"notAfter,omitempty"`
	DaysRemaining *int    `json:"daysRemaining,omitempty"`
}

type VPNIPPool struct {
	Name     string `json:"name"`
	Status   string `json:"status,omitempty"`
	Total    int    `json:"total"`
	Used     int    `json:"used"`
	Idle     int    `json:"idle"`
	Expired  int    `json:"expired"`
	Conflict int    `json:"conflict"`
	Disabled int    `json:"disabled"`
}

type FirewallDiscardCounter struct {
	Reason     string   `json:"reason"`
	Count      uint64   `json:"count"`
	RatePerSec *float64 `json:"ratePerSec,omitempty"`
}

type PPPoESession struct {
	ID        string `json:"id"`
	Dialer    string `json:"dialer"`
	Bundle    string `json:"bundle,omitempty"`
	Interface string `json:"interface"`
	State     string `json:"state"`
	ACName    string `json:"acName,omitempty"`
}

type IPsecTunnel struct {
	ConnID string `json:"connId,omitempty"`
	Peer   string `json:"peer"`
	VPN    string `json:"vpn,omitempty"`
	Flags  string `json:"flags,omitempty"`
	Phase  string `json:"phase,omitempty"`
}

type IPsecSummary struct {
	IKESACount   int           `json:"ikeSaCount"`
	IPsecSACount int           `json:"ipsecSaCount"`
	Tunnels      []IPsecTunnel `json:"tunnels,omitempty"`
}

type FirewallInspection struct {
	InspectedAt        string               `json:"inspectedAt,omitempty"`
	InterfaceZones     map[string]string    `json:"interfaceZones,omitempty"`
	InterfaceIPs       []InterfaceIPBrief   `json:"interfaceIPs,omitempty"`
	EthTrunks          []EthTrunkSummary    `json:"ethTrunks,omitempty"`
	Healthchecks       []HealthcheckSummary `json:"healthchecks,omitempty"`
	NATAddressGroups   []NATAddressGroup    `json:"natAddressGroups,omitempty"`
	TemperatureSensors []TemperatureSensor  `json:"temperatureSensors,omitempty"`
	FansDetail         []FanDetail          `json:"fansDetail,omitempty"`
	PowerDetail        []PowerDetail        `json:"powerDetail,omitempty"`
	HRP                *HRPStatus           `json:"hrp,omitempty"`
	License            *LicenseStatus       `json:"license,omitempty"`
	ConfigStatus       *ConfigSaveStatus    `json:"configStatus,omitempty"`
	RoutingStats       *RoutingStats        `json:"routingStats,omitempty"`
	BlacklistCount     *int                 `json:"blacklistCount,omitempty"`
	HardwareSpec       *HardwareSpec        `json:"hardwareSpec,omitempty"`
	PublicIPChanges    []PublicIPChange     `json:"publicIpChanges,omitempty"`
}

type InterfaceIPBrief struct {
	Interface string `json:"interface"`
	IPMask    string `json:"ipMask,omitempty"`
	Physical  string `json:"physical"`
	Protocol  string `json:"protocol"`
	VPN       string `json:"vpn,omitempty"`
}

type EthTrunkSummary struct {
	Name        string           `json:"name"`
	WorkingMode string           `json:"workingMode,omitempty"`
	Status      string           `json:"status"`
	UpPorts     int              `json:"upPorts"`
	Members     []EthTrunkMember `json:"members,omitempty"`
}

type EthTrunkMember struct {
	Name     string `json:"name"`
	Flags    string `json:"flags,omitempty"`
	Status   string `json:"status"`
	PortType string `json:"portType,omitempty"`
	Weight   int    `json:"weight,omitempty"`
}

type HealthcheckSummary struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Up    int    `json:"up"`
	Down  int    `json:"down"`
	Init  int    `json:"init"`
}

type NATAddressGroup struct {
	Name           string   `json:"name"`
	ID             int      `json:"id"`
	Mode           string   `json:"mode,omitempty"`
	Status         string   `json:"status,omitempty"`
	ReferenceCount int      `json:"referenceCount"`
	Sections       []string `json:"sections,omitempty"`
}

type TemperatureSensor struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	MinorC   int    `json:"minorC"`
	MajorC   int    `json:"majorC"`
	FatalC   int    `json:"fatalC"`
	CurrentC int    `json:"currentC"`
}

type FanDetail struct {
	Name         string `json:"name"`
	Present      bool   `json:"present"`
	Status       string `json:"status"`
	SpeedPercent int    `json:"speedPercent"`
	SpeedRpm     int    `json:"speedRpm"`
	Mode         string `json:"mode,omitempty"`
	Airflow      string `json:"airflow,omitempty"`
}

type PowerDetail struct {
	Name        string  `json:"name"`
	Present     bool    `json:"present"`
	Mode        string  `json:"mode,omitempty"`
	State       string  `json:"state"`
	CurrentA    float64 `json:"currentA"`
	VoltageV    float64 `json:"voltageV"`
	ActualWatts float64 `json:"actualWatts"`
	RatedWatts  float64 `json:"ratedWatts"`
	LeftWatts   float64 `json:"leftWatts"`
}

type HRPStatus struct {
	Enabled bool   `json:"enabled"`
	Role    string `json:"role"`
	Summary string `json:"summary,omitempty"`
}

type LicenseStatus struct {
	Activated bool   `json:"activated"`
	Status    string `json:"status"`
	ExpireAt  string `json:"expireAt,omitempty"`
}

type ConfigSaveStatus struct {
	Consistent    *bool  `json:"consistent,omitempty"`
	ManualSavedAt string `json:"manualSavedAt,omitempty"`
	AutoSavedAt   string `json:"autoSavedAt,omitempty"`
	Summary       string `json:"summary,omitempty"`
}

type RoutingStats struct {
	SummaryPrefixes int                   `json:"summaryPrefixes"`
	TotalRoutes     int                   `json:"totalRoutes"`
	ActiveRoutes    int                   `json:"activeRoutes"`
	Protocols       []RoutingProtocolStat `json:"protocols,omitempty"`
}

type RoutingProtocolStat struct {
	Protocol string `json:"protocol"`
	Total    int    `json:"total"`
	Active   int    `json:"active"`
}

type HardwareSpec struct {
	MemoryMB    int    `json:"memoryMB"`
	FlashMB     int    `json:"flashMB"`
	StartupTime string `json:"startupTime,omitempty"`
	BoardType   string `json:"boardType,omitempty"`
}

type PublicIPChange struct {
	Interface  string `json:"interface"`
	OldIP      string `json:"oldIp"`
	NewIP      string `json:"newIp"`
	DetectedAt string `json:"detectedAt"`
}

func ReadHuaweiVPNUsers(ctx context.Context, config HuaweiVPNConfig) (*VPNUsers, error) {
	output, err := runHuaweiRead(ctx, config, huaweiVPNReader)
	if ctx.Err() != nil {
		return nil, errors.New("VPN 采集超时")
	}
	if err != nil {
		return nil, errors.New("VPN 采集程序无法运行")
	}
	var result struct {
		Snapshot *VPNUsers `json:"snapshot"`
		Error    string    `json:"error"`
	}
	if json.Unmarshal(output, &result) != nil {
		return nil, errors.New("无法读取 VPN 采集结果")
	}
	switch result.Error {
	case "certificate":
		return nil, errors.New("设备 SSH 证书指纹不符或证书已过期")
	case "authentication":
		return nil, errors.New("设备拒绝 SSH 凭据")
	case "response":
		return nil, errors.New("设备未返回完整的 SSL VPN 在线用户数据")
	case "timeout":
		return nil, errors.New("VPN 采集超时")
	case "transport":
		return nil, errors.New("无法建立设备的 SSH 会话")
	}
	if result.Snapshot == nil || result.Snapshot.Count < 0 || result.Snapshot.Count != len(result.Snapshot.Users) {
		return nil, errors.New("设备未返回完整的 SSL VPN 在线用户数据")
	}
	return result.Snapshot, nil
}

func runHuaweiRead(ctx context.Context, config HuaweiVPNConfig, script string) ([]byte, error) {
	payload, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "python3", "-IB", "-c", huaweiSSHTransport+"\n"+script)
	cmd.Stdin = bytes.NewReader(payload)
	return cmd.Output()
}
