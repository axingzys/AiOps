// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
// FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
// COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
// IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
// CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

package asset

import (
	"strings"
	"time"
	"unicode"

	"gorm.io/gorm"
)

const (
	OSTypeLinux   = "linux"
	OSTypeWindows = "windows"

	HostSourceTypeSelf  = "self"
	HostSourceTypeCloud = "cloud"

	HostMachineTypePhysical = "physical"
	HostMachineTypeVirtual  = "virtual"
	HostMachineTypeUnknown  = "unknown"

	HostRoleStandard   = "standard"
	HostRoleHypervisor = "hypervisor"

	HypervisorTypeESXi   = "esxi"
	HypervisorTypePVE    = "pve"
	HypervisorTypeKVM    = "kvm"
	HypervisorTypeHyperV = "hyperv"
	HypervisorTypeOther  = "other"

	HostMachineTypeSourceManual         = "manual"
	HostMachineTypeSourceCloud          = "cloud"
	HostMachineTypeSourceVirtualization = "virtualization"
	HostMachineTypeSourceAgent          = "agent"
	HostMachineTypeSourceUnknown        = "unknown"

	ManagementModeSSH   = "ssh"
	ManagementModeWinRM = "winrm"
	ManagementModeAgent = "agent"
	ManagementModeNone  = "none"

	CollectStatusOnline        = "online"
	CollectStatusOffline       = "offline"
	CollectStatusUnknown       = "unknown"
	CollectStatusNotConfigured = "not_configured"
	CollectStatusPending       = "pending"
)

const (
	HostTagMaxCount  = 10
	HostTagMaxLength = 32
)

// SplitHostTags normalizes legacy comma-separated tags and newer free-form input.
func SplitHostTags(raw string) []string {
	var tags []string
	seen := make(map[string]struct{})

	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '，' || r == ';' || r == '；' || unicode.IsSpace(r)
	}) {
		tag := strings.TrimSpace(part)
		if tag == "" {
			continue
		}
		runes := []rune(tag)
		if len(runes) > HostTagMaxLength {
			tag = string(runes[:HostTagMaxLength])
		}
		key := strings.ToLower(tag)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		tags = append(tags, tag)
		if len(tags) >= HostTagMaxCount {
			break
		}
	}

	return tags
}

func NormalizeHostTags(raw string) string {
	return strings.Join(SplitHostTags(raw), ",")
}

func NormalizeHostSourceType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case HostSourceTypeCloud:
		return HostSourceTypeCloud
	default:
		return HostSourceTypeSelf
	}
}

func IsValidHostSourceType(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case HostSourceTypeSelf, HostSourceTypeCloud:
		return true
	default:
		return false
	}
}

func NormalizeHostMachineType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case HostMachineTypePhysical:
		return HostMachineTypePhysical
	case HostMachineTypeVirtual:
		return HostMachineTypeVirtual
	default:
		return HostMachineTypeUnknown
	}
}

func IsValidHostMachineType(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case HostMachineTypePhysical, HostMachineTypeVirtual, HostMachineTypeUnknown:
		return true
	default:
		return false
	}
}

func HostMachineTypeText(machineType string) string {
	switch NormalizeHostMachineType(machineType) {
	case HostMachineTypePhysical:
		return "物理机"
	case HostMachineTypeVirtual:
		return "虚拟机"
	default:
		return "待识别"
	}
}

func NormalizeHostMachineTypeSource(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case HostMachineTypeSourceManual:
		return HostMachineTypeSourceManual
	case HostMachineTypeSourceCloud:
		return HostMachineTypeSourceCloud
	case HostMachineTypeSourceVirtualization:
		return HostMachineTypeSourceVirtualization
	case HostMachineTypeSourceAgent:
		return HostMachineTypeSourceAgent
	default:
		return HostMachineTypeSourceUnknown
	}
}

func HostMachineTypeSourceText(source string) string {
	switch NormalizeHostMachineTypeSource(source) {
	case HostMachineTypeSourceManual:
		return "手动设置"
	case HostMachineTypeSourceCloud:
		return "云平台识别"
	case HostMachineTypeSourceVirtualization:
		return "虚拟化平台识别"
	case HostMachineTypeSourceAgent:
		return "Agent识别"
	default:
		return "尚未识别"
	}
}

// Host 主机模型
type Host struct {
	gorm.Model
	Name                   string      `gorm:"type:varchar(100);not null;comment:主机名称" json:"name"`
	GroupID                uint        `gorm:"column:group_id;comment:分组ID" json:"groupId"`
	Group                  *AssetGroup `gorm:"-" json:"group,omitempty"`
	Type                   string      `gorm:"type:varchar(20);not null;default:'self';comment:资源来源 self:自建 cloud:云平台" json:"type"`
	MachineType            string      `gorm:"column:machine_type;type:varchar(20);not null;default:'unknown';index;comment:资源形态 physical:物理机 virtual:虚拟机 unknown:待识别" json:"machineType"`
	MachineTypeSource      string      `gorm:"column:machine_type_source;type:varchar(20);not null;default:'unknown';comment:形态判定来源 manual/cloud/virtualization/agent/unknown" json:"machineTypeSource"`
	MachineTypeLocked      bool        `gorm:"column:machine_type_locked;not null;default:false;index;comment:是否锁定人工判定" json:"machineTypeLocked"`
	MachineTypeConfidence  int         `gorm:"column:machine_type_confidence;not null;default:0;comment:形态判定置信度0-100" json:"machineTypeConfidence"`
	MachineTypeDetectedAt  *time.Time  `gorm:"column:machine_type_detected_at;comment:最近形态判定时间" json:"machineTypeDetectedAt,omitempty"`
	MachineTypeEvidence    string      `gorm:"column:machine_type_evidence;type:text;comment:最近形态判定证据JSON" json:"-"`
	MachineTypeConflict    bool        `gorm:"column:machine_type_conflict;not null;default:false;index;comment:自动证据是否与当前判定冲突" json:"machineTypeConflict"`
	MachineTypeConflictMsg string      `gorm:"column:machine_type_conflict_message;type:varchar(500);comment:形态判定冲突说明" json:"machineTypeConflictMessage"`
	VirtualizationVendor   string      `gorm:"column:virtualization_vendor;type:varchar(64);comment:虚拟化厂商或技术" json:"virtualizationVendor"`
	HostRole               string      `gorm:"column:host_role;type:varchar(24);not null;default:'standard';index;comment:主机角色 standard:普通主机 hypervisor:虚拟化宿主机" json:"hostRole"`
	HypervisorType         string      `gorm:"column:hypervisor_type;type:varchar(32);comment:虚拟化宿主机类型 esxi/pve/kvm/hyperv/other" json:"hypervisorType,omitempty"`
	ParentHostID           uint        `gorm:"column:parent_host_id;not null;default:0;index;comment:所属虚拟化宿主机资产ID" json:"parentHostId,omitempty"`
	CloudProvider          string      `gorm:"type:varchar(50);comment:云厂商 aliyun/tencent/aws" json:"cloudProvider,omitempty"`
	CloudInstanceID        string      `gorm:"type:varchar(100);comment:云实例ID" json:"cloudInstanceId,omitempty"`
	CloudAccountID         uint        `gorm:"column:cloud_account_id;comment:云账号ID" json:"cloudAccountId,omitempty"`
	OSType                 string      `gorm:"column:os_type;type:varchar(20);default:'linux';comment:操作系统类型 linux/windows" json:"osType"`
	SSHUser                string      `gorm:"type:varchar(50);comment:SSH用户名" json:"sshUser"`
	IP                     string      `gorm:"type:varchar(50);not null;comment:IP地址" json:"ip"`
	Port                   int         `gorm:"type:int;default:22;comment:SSH端口" json:"port"`
	CredentialID           uint        `gorm:"column:credential_id;comment:凭证ID" json:"credentialId"`
	ManagementMode         string      `gorm:"column:management_mode;type:varchar(20);default:'ssh';comment:管理方式 ssh/winrm/agent/none" json:"managementMode"`
	ManagementPort         int         `gorm:"column:management_port;default:22;comment:管理端口" json:"managementPort"`
	ManagementCredentialID uint        `gorm:"column:management_credential_id;comment:管理凭证ID" json:"managementCredentialId"`
	CollectionModeExplicit bool        `gorm:"not null;default:false" json:"-"`
	WinRMPort              *int        `gorm:"column:winrm_port" json:"winrmPort,omitempty"`
	WinRMCredentialID      *uint       `gorm:"column:winrm_credential_id" json:"winrmCredentialId,omitempty"`
	SSHAccessEnabled       *bool       `gorm:"column:ssh_access_enabled" json:"sshAccessEnabled,omitempty"`
	DesktopEnabled         bool        `gorm:"column:desktop_enabled;default:false;comment:是否启用桌面访问" json:"desktopEnabled"`
	DesktopProtocol        string      `gorm:"column:desktop_protocol;type:varchar(20);default:'rdp';comment:桌面协议 rdp" json:"desktopProtocol"`
	DesktopPort            int         `gorm:"column:desktop_port;default:3389;comment:桌面端口" json:"desktopPort"`
	DesktopCredentialID    uint        `gorm:"column:desktop_credential_id;comment:桌面凭证ID" json:"desktopCredentialId"`
	DesktopSecurity        string      `gorm:"column:desktop_security;type:varchar(20);default:'nla';comment:桌面安全模式" json:"desktopSecurity"`
	DesktopIgnoreCert      bool        `gorm:"column:desktop_ignore_cert;default:true;comment:桌面是否忽略证书" json:"desktopIgnoreCert"`
	Credential             *Credential `gorm:"-" json:"credential,omitempty"`
	ManagementCredential   *Credential `gorm:"-" json:"managementCredential,omitempty"`
	DesktopCredential      *Credential `gorm:"-" json:"desktopCredential,omitempty"`
	Tags                   string      `gorm:"type:varchar(500);comment:主机标签(逗号分隔)" json:"tags"`
	Description            string      `gorm:"type:varchar(500);comment:备注" json:"description"`
	Status                 int         `gorm:"type:tinyint;default:1;comment:状态 1:在线 0:离线 -1:未知" json:"status"`
	LastSeen               *time.Time  `gorm:"column:last_seen;comment:最后连接时间" json:"lastSeen,omitempty"`
	CollectStatus          string      `gorm:"column:collect_status;type:varchar(20);default:'unknown';comment:采集状态 online/offline/unknown/not_configured" json:"collectStatus"`
	CollectError           string      `gorm:"column:collect_error;type:varchar(500);comment:采集错误" json:"collectError"`
	LastCollectAt          *time.Time  `gorm:"column:last_collect_at;comment:最后采集时间" json:"lastCollectAt,omitempty"`
	PrimaryPrivateIP       string      `gorm:"column:primary_private_ip;type:varchar(50);comment:主内网IP" json:"primaryPrivateIp"`
	PrimaryPublicIP        string      `gorm:"column:primary_public_ip;type:varchar(50);comment:主公网IP" json:"primaryPublicIp"`
	PublicNetworkJSON      string      `gorm:"column:public_network_json;type:text" json:"-"`
	AgentID                string      `gorm:"column:agent_id;type:varchar(100);comment:Agent ID" json:"agentId"`
	AgentVersion           string      `gorm:"column:agent_version;type:varchar(50);comment:Agent 版本" json:"agentVersion"`
	AgentLastHeartbeatAt   *time.Time  `gorm:"column:agent_last_heartbeat_at;comment:Agent 最后心跳时间" json:"agentLastHeartbeatAt,omitempty"`
	AgentPort              int         `gorm:"column:agent_port;default:19100;comment:Agent监听端口" json:"agentPort"`
	AgentLastReportAt      *time.Time  `gorm:"column:agent_last_report_at;comment:Agent最后上报时间" json:"agentLastReportAt,omitempty"`
	AgentLastError         string      `gorm:"column:agent_last_error;type:varchar(500);comment:Agent最近错误" json:"agentLastError"`
	OS                     string      `gorm:"type:varchar(100);comment:操作系统" json:"os"`
	Kernel                 string      `gorm:"type:varchar(100);comment:内核版本" json:"kernel"`
	Arch                   string      `gorm:"type:varchar(50);comment:架构" json:"arch"`

	AgentSiteGatewayID      uint       `gorm:"column:agent_site_gateway_id;not null;default:0;index" json:"agentSiteGatewayId,omitempty"`
	AgentSiteGatewayBoundAt *time.Time `json:"-"`

	// 扩展信息字段（JSON存储）
	CPUInfo     string  `gorm:"type:text;comment:CPU信息JSON" json:"-"`
	CPUCores    int     `gorm:"type:int;comment:CPU核心数" json:"cpuCores"`
	CPUUsage    float64 `gorm:"type:float;comment:CPU使用率" json:"cpuUsage"`
	MemoryTotal uint64  `gorm:"type:bigint;comment:内存总容量(字节)" json:"memoryTotal"`
	MemoryUsed  uint64  `gorm:"type:bigint;comment:已用内存(字节)" json:"memoryUsed"`
	MemoryUsage float64 `gorm:"type:float;comment:内存使用率" json:"memoryUsage"`
	DiskTotal   uint64  `gorm:"type:bigint;comment:磁盘总容量(字节)" json:"diskTotal"`
	DiskUsed    uint64  `gorm:"type:bigint;comment:已用磁盘(字节)" json:"diskUsed"`
	DiskUsage   float64 `gorm:"type:float;comment:磁盘使用率" json:"diskUsage"`
	Uptime      string  `gorm:"type:varchar(100);comment:运行时间" json:"uptime"`
	Hostname    string  `gorm:"type:varchar(100);comment:主机名" json:"hostname"`
}

// HostRequest 主机请求
type HostRequest struct {
	ID                     uint   `json:"id"`
	Name                   string `json:"name" binding:"required,min=2,max=100"`
	GroupID                uint   `json:"groupId"`
	Type                   string `json:"type" binding:"required,oneof=self cloud"`
	MachineType            string `json:"machineType" binding:"omitempty,oneof=physical virtual unknown"`
	MachineTypeSource      string `json:"-"`
	MachineTypeLocked      *bool  `json:"machineTypeLocked"`
	HostRole               string `json:"hostRole" binding:"omitempty,oneof=standard hypervisor"`
	HypervisorType         string `json:"hypervisorType" binding:"omitempty,max=32"`
	ParentHostID           *uint  `json:"parentHostId"`
	CloudProvider          string `json:"cloudProvider,omitempty"`
	CloudInstanceID        string `json:"cloudInstanceId,omitempty"`
	CloudAccountID         uint   `json:"cloudAccountId,omitempty"`
	OSType                 string `json:"osType" binding:"omitempty,oneof=linux windows"`
	SSHUser                string `json:"sshUser"`
	IP                     string `json:"ip" binding:"required,ip"`
	Port                   int    `json:"port" binding:"omitempty,min=1,max=65535"`
	CredentialID           uint   `json:"credentialId"`
	ManagementMode         string `json:"managementMode" binding:"omitempty,oneof=ssh winrm agent none"`
	ManagementPort         int    `json:"managementPort" binding:"omitempty,min=0,max=65535"`
	ManagementCredentialID uint   `json:"managementCredentialId"`
	CollectionMode         string `json:"collectionMode" binding:"omitempty,oneof=ssh winrm agent none"`
	WinRMPort              *int   `json:"winrmPort" binding:"omitempty,min=1,max=65535"`
	WinRMCredentialID      *uint  `json:"winrmCredentialId"`
	SSHAccessEnabled       *bool  `json:"sshAccessEnabled"`
	DesktopEnabled         bool   `json:"desktopEnabled"`
	DesktopProtocol        string `json:"desktopProtocol" binding:"omitempty,oneof=rdp"`
	DesktopPort            int    `json:"desktopPort" binding:"omitempty,min=1,max=65535"`
	DesktopCredentialID    uint   `json:"desktopCredentialId"`
	DesktopSecurity        string `json:"desktopSecurity" binding:"omitempty,oneof=nla tls any"`
	DesktopIgnoreCert      bool   `json:"desktopIgnoreCert"`
	Tags                   string `json:"tags"`
	Description            string `json:"description"`
}

// HostInfoVO 主机信息VO
type HostInfoVO struct {
	ID                     uint          `json:"id"`
	AgentSiteGatewayID     uint          `json:"agentSiteGatewayId,omitempty"`
	Name                   string        `json:"name"`
	GroupName              string        `json:"groupName"`
	GroupID                uint          `json:"groupId"`
	Type                   string        `json:"type"`
	TypeText               string        `json:"typeText"`
	MachineType            string        `json:"machineType"`
	MachineTypeText        string        `json:"machineTypeText"`
	MachineTypeSource      string        `json:"machineTypeSource"`
	MachineTypeSourceText  string        `json:"machineTypeSourceText"`
	MachineTypeLocked      bool          `json:"machineTypeLocked"`
	MachineTypeConfidence  int           `json:"machineTypeConfidence"`
	MachineTypeDetectedAt  string        `json:"machineTypeDetectedAt,omitempty"`
	MachineTypeEvidence    any           `json:"machineTypeEvidence,omitempty"`
	MachineTypeConflict    bool          `json:"machineTypeConflict"`
	MachineTypeConflictMsg string        `json:"machineTypeConflictMessage,omitempty"`
	VirtualizationVendor   string        `json:"virtualizationVendor,omitempty"`
	HostRole               string        `json:"hostRole"`
	HypervisorType         string        `json:"hypervisorType,omitempty"`
	HypervisorTypeText     string        `json:"hypervisorTypeText,omitempty"`
	ParentHostID           uint          `json:"parentHostId,omitempty"`
	ParentHostName         string        `json:"parentHostName,omitempty"`
	ParentHostIP           string        `json:"parentHostIp,omitempty"`
	ParentGroupName        string        `json:"parentGroupName,omitempty"`
	ChildGuestCount        int           `json:"childGuestCount,omitempty"`
	CloudProvider          string        `json:"cloudProvider,omitempty"`
	CloudProviderText      string        `json:"cloudProviderText,omitempty"`
	CloudInstanceID        string        `json:"cloudInstanceId,omitempty"`
	CloudAccountID         uint          `json:"cloudAccountId,omitempty"`
	OSType                 string        `json:"osType"`
	SSHUser                string        `json:"sshUser"`
	IP                     string        `json:"ip"`
	Port                   int           `json:"port"`
	CredentialID           uint          `json:"credentialId"`
	Credential             *CredentialVO `json:"credential,omitempty"`
	ManagementMode         string        `json:"managementMode"`
	ManagementModeText     string        `json:"managementModeText"`
	ManagementPort         int           `json:"managementPort"`
	ManagementCredentialID uint          `json:"managementCredentialId"`
	ManagementCredential   *CredentialVO `json:"managementCredential,omitempty"`
	CollectionMode         string        `json:"collectionMode"`
	WinRMPort              int           `json:"winrmPort"`
	WinRMCredentialID      uint          `json:"winrmCredentialId"`
	SSHAccessEnabled       bool          `json:"sshAccessEnabled"`
	DesktopEnabled         bool          `json:"desktopEnabled"`
	DesktopProtocol        string        `json:"desktopProtocol"`
	DesktopPort            int           `json:"desktopPort"`
	DesktopCredentialID    uint          `json:"desktopCredentialId"`
	DesktopCredential      *CredentialVO `json:"desktopCredential,omitempty"`
	DesktopSecurity        string        `json:"desktopSecurity"`
	DesktopIgnoreCert      bool          `json:"desktopIgnoreCert"`
	Tags                   []string      `json:"tags"`
	Description            string        `json:"description"`
	Status                 int           `json:"status"`
	StatusText             string        `json:"statusText"`
	LastSeen               string        `json:"lastSeen,omitempty"`
	CollectStatus          string        `json:"collectStatus"`
	CollectStatusText      string        `json:"collectStatusText"`
	CollectError           string        `json:"collectError"`
	LastCollectAt          string        `json:"lastCollectAt,omitempty"`
	PrimaryPrivateIP       string        `json:"primaryPrivateIp,omitempty"`
	PrimaryPublicIP        string        `json:"primaryPublicIp,omitempty"`
	PublicNetwork          HostNetworkVO `json:"publicNetwork"`
	AgentID                string        `json:"agentId,omitempty"`
	AgentHeartbeatStatus   string        `json:"agentHeartbeatStatus"`
	AgentVersion           string        `json:"agentVersion,omitempty"`
	AgentLastHeartbeatAt   string        `json:"agentLastHeartbeatAt,omitempty"`
	AgentPort              int           `json:"agentPort"`
	AgentLastReportAt      string        `json:"agentLastReportAt,omitempty"`
	AgentLastError         string        `json:"agentLastError,omitempty"`
	OS                     string        `json:"os"`
	Kernel                 string        `json:"kernel"`
	Arch                   string        `json:"arch"`
	CreateTime             string        `json:"createTime"`
	UpdateTime             string        `json:"updateTime"`
	// 扩展信息
	CPUCores    int     `json:"cpuCores"`
	CPUUsage    float64 `json:"cpuUsage"`
	MemoryTotal uint64  `json:"memoryTotal"`
	MemoryUsed  uint64  `json:"memoryUsed"`
	MemoryUsage float64 `json:"memoryUsage"`
	DiskTotal   uint64  `json:"diskTotal"`
	DiskUsed    uint64  `json:"diskUsed"`
	DiskUsage   float64 `json:"diskUsage"`
	Uptime      string  `json:"uptime"`
	Hostname    string  `json:"hostname"`

	SelfGateway *HostSelfGatewayVO `json:"selfGateway,omitempty"`
}

type HostSelfGatewayVO struct {
	ID           uint   `json:"id"`
	Name         string `json:"name"`
	Online       bool   `json:"online"`
	Enabled      bool   `json:"enabled"`
	LastReportAt string `json:"lastReportAt,omitempty"`
}

// HostResourceSummaryVO 主机资源摘要
type HostResourceSummaryVO struct {
	PublicNetwork        HostNetworkVO `json:"publicNetwork"`
	ID                   uint          `json:"id"`
	Status               int           `json:"status"`
	StatusText           string        `json:"statusText"`
	CollectStatus        string        `json:"collectStatus"`
	CollectStatusText    string        `json:"collectStatusText"`
	CollectError         string        `json:"collectError"`
	CPUCores             int           `json:"cpuCores"`
	CPUUsage             float64       `json:"cpuUsage"`
	MemoryTotal          uint64        `json:"memoryTotal"`
	MemoryUsed           uint64        `json:"memoryUsed"`
	MemoryUsage          float64       `json:"memoryUsage"`
	DiskTotal            uint64        `json:"diskTotal"`
	DiskUsed             uint64        `json:"diskUsed"`
	DiskUsage            float64       `json:"diskUsage"`
	LastCollectAt        string        `json:"lastCollectAt"`
	AgentLastHeartbeatAt string        `json:"agentLastHeartbeatAt"`
	AgentLastReportAt    string        `json:"agentLastReportAt"`

	SelfGateway        *HostSelfGatewayVO `json:"selfGateway"`
	ManagementModeText string             `json:"managementModeText"`
}

type HostListQuery struct {
	Page              int
	PageSize          int
	Keyword           string
	GroupIDs          []uint
	Ungrouped         bool
	AccessibleHostIDs []uint
	Status            *int
	MachineType       string
	OSType            string
	SourceType        string
	SiteGatewayID     uint
	SiteScope         string
	HostRole          string
	ParentHostID      uint
	ParentScope       string
	Tag               string
}

type HostMachineTypeFacets struct {
	All      int64 `json:"all"`
	Physical int64 `json:"physical"`
	Virtual  int64 `json:"virtual"`
	Linux    int64 `json:"linux"`
	Windows  int64 `json:"windows"`
	Unknown  int64 `json:"unknown"`
}

// HostListVO 主机列表VO（用于分组下的主机列表）
type HostListVO struct {
	ID               uint   `json:"id"`
	Name             string `json:"name"`
	IP               string `json:"ip"`
	Status           int    `json:"status"`
	Port             int    `json:"port"`
	SSHUser          string `json:"sshUser"`
	OSType           string `json:"osType"`
	ManagementMode   string `json:"managementMode"`
	CollectStatus    string `json:"collectStatus"`
	DesktopEnabled   bool   `json:"desktopEnabled"`
	DesktopPort      int    `json:"desktopPort"`
	OS               string `json:"os"`
	PrimaryPrivateIP string `json:"primaryPrivateIp,omitempty"`
	PrimaryPublicIP  string `json:"primaryPublicIp,omitempty"`
}

// ToModel 转换为模型
func (req *HostRequest) ToModel() *Host {
	sourceType := NormalizeHostSourceType(req.Type)
	hostRole := NormalizeHostRole(req.HostRole)
	hypervisorType := ""
	var parentHostID uint
	if hostRole == HostRoleHypervisor {
		hypervisorType = NormalizeHypervisorType(req.HypervisorType)
	} else if req.ParentHostID != nil {
		parentHostID = *req.ParentHostID
	}
	machineType := NormalizeHostMachineType(req.MachineType)
	if strings.TrimSpace(req.MachineType) == "" {
		if hostRole == HostRoleHypervisor {
			machineType = HostMachineTypePhysical
		} else if parentHostID > 0 {
			machineType = HostMachineTypeVirtual
		}
	}
	machineTypeSource := NormalizeHostMachineTypeSource(req.MachineTypeSource)
	machineTypeLocked := false
	machineTypeConfidence := 0
	var machineTypeDetectedAt *time.Time
	machineTypeEvidence := ""
	if strings.TrimSpace(req.MachineTypeSource) == "" {
		if strings.TrimSpace(req.MachineType) != "" {
			machineTypeSource = HostMachineTypeSourceManual
			if machineType != HostMachineTypeUnknown {
				machineTypeLocked = true
				machineTypeConfidence = 100
				now := time.Now()
				machineTypeDetectedAt = &now
				machineTypeEvidence = `{"reason":"创建主机时人工设置"}`
			}
		} else {
			machineTypeSource = HostMachineTypeSourceUnknown
		}
	}
	// Keep legacy cloud-import clients useful even before they send machineType.
	if strings.TrimSpace(req.MachineType) == "" && sourceType == HostSourceTypeCloud {
		machineType = HostMachineTypeVirtual
		machineTypeSource = HostMachineTypeSourceCloud
		machineTypeConfidence = 80
		now := time.Now()
		machineTypeDetectedAt = &now
		machineTypeEvidence = `{"reason":"云平台实例默认判定"}`
	}
	if machineType != HostMachineTypeUnknown && machineTypeConfidence == 0 {
		machineTypeConfidence = defaultMachineIdentityConfidence(machineTypeSource)
		now := time.Now()
		machineTypeDetectedAt = &now
		machineTypeEvidence = `{"reason":"根据资源来源形成初始判定"}`
		if machineTypeSource == HostMachineTypeSourceManual {
			machineTypeLocked = true
		}
	}
	if req.MachineTypeLocked != nil && machineType != HostMachineTypeUnknown {
		machineTypeLocked = *req.MachineTypeLocked
	}

	osType := req.OSType
	if osType == "" {
		osType = OSTypeLinux
	}

	port := req.Port
	if port == 0 {
		port = 22
	}

	managementMode := NormalizeManagementMode(osType, req.ManagementMode, req.CredentialID, req.ManagementCredentialID)
	managementPort := NormalizeManagementPort(managementMode, req.ManagementPort, port)
	managementCredentialID := NormalizeManagementCredentialID(managementMode, req.ManagementCredentialID, req.CredentialID)

	desktopProtocol := req.DesktopProtocol
	if desktopProtocol == "" {
		desktopProtocol = "rdp"
	}

	desktopPort := req.DesktopPort
	if desktopPort == 0 {
		desktopPort = 3389
	}

	desktopSecurity := req.DesktopSecurity
	if desktopSecurity == "" {
		desktopSecurity = "nla"
	}
	desktopCredentialID := req.DesktopCredentialID
	if !req.DesktopEnabled {
		desktopCredentialID = 0
	}

	return &Host{
		Name:                   req.Name,
		GroupID:                req.GroupID,
		Type:                   sourceType,
		MachineType:            machineType,
		MachineTypeSource:      machineTypeSource,
		MachineTypeLocked:      machineTypeLocked,
		MachineTypeConfidence:  machineTypeConfidence,
		MachineTypeDetectedAt:  machineTypeDetectedAt,
		MachineTypeEvidence:    machineTypeEvidence,
		HostRole:               hostRole,
		HypervisorType:         hypervisorType,
		ParentHostID:           parentHostID,
		CloudProvider:          req.CloudProvider,
		CloudInstanceID:        req.CloudInstanceID,
		CloudAccountID:         req.CloudAccountID,
		OSType:                 osType,
		SSHUser:                req.SSHUser,
		IP:                     req.IP,
		Port:                   port,
		CredentialID:           req.CredentialID,
		ManagementMode:         managementMode,
		ManagementPort:         managementPort,
		ManagementCredentialID: managementCredentialID,
		DesktopEnabled:         req.DesktopEnabled,
		DesktopProtocol:        desktopProtocol,
		DesktopPort:            desktopPort,
		DesktopCredentialID:    desktopCredentialID,
		DesktopSecurity:        desktopSecurity,
		DesktopIgnoreCert:      req.DesktopIgnoreCert,
		Tags:                   NormalizeHostTags(req.Tags),
		Description:            req.Description,
		Status:                 -1, // 初始状态未知
		CollectStatus:          DefaultCollectStatus(managementMode),
	}
}

const (
	CredentialCategoryHost       = "host"
	CredentialCategoryDatabase   = "database"
	CredentialCategoryMiddleware = "middleware"
	CredentialCategoryPlatform   = "platform"
	CredentialCategoryLegacy     = "legacy"

	CredentialStatusEnabled  = "enabled"
	CredentialStatusDisabled = "disabled"

	CredentialVerifyUnverified = "unverified"
	CredentialVerifyHealthy    = "healthy"
	CredentialVerifyFailed     = "failed"
	CredentialVerifyExpired    = "expired"

	CredentialAuthPassword        = "password"
	CredentialAuthSSHKey          = "ssh_key"
	CredentialAuthWindowsPassword = "windows_password"
	CredentialAuthDBPassword      = "db_password"
	CredentialAuthRedisPassword   = "redis_password"
	CredentialAuthRedisACL        = "redis_acl"
	CredentialAuthBasic           = "basic"
	CredentialAuthBearer          = "bearer"
	CredentialAuthSASLPlain       = "sasl_plain"
	CredentialAuthX509            = "x509"
	CredentialAuthLegacy          = "legacy"
)

// Credential 凭证模型。Protocol/Type 是旧版字段，保留给现有主机、
// 数据库和中间件调用链；Category/TargetType/AuthMethod 是凭据中心的语义字段。
type Credential struct {
	ID             uint           `gorm:"primarykey" json:"id"`
	CreatedAt      time.Time      `json:"createdAt"`
	UpdatedAt      time.Time      `json:"updatedAt"`
	DeletedAt      gorm.DeletedAt `gorm:"index" json:"deletedAt,omitempty"`
	Name           string         `gorm:"type:varchar(100);not null;comment:凭证名称" json:"name"`
	Protocol       string         `gorm:"type:varchar(20);not null;default:'ssh';comment:兼容连接协议 ssh/winrm/rdp" json:"protocol"`
	Type           string         `gorm:"type:varchar(20);not null;comment:兼容认证方式 password/key" json:"type"`
	Category       string         `gorm:"type:varchar(30);not null;default:'legacy';index;comment:凭据分类 host/database/middleware/platform/legacy" json:"category"`
	TargetType     string         `gorm:"column:target_type;type:varchar(40);not null;default:'legacy';index;comment:目标系统类型" json:"targetType"`
	AuthMethod     string         `gorm:"column:auth_method;type:varchar(40);not null;default:'legacy';index;comment:认证方式" json:"authMethod"`
	Status         string         `gorm:"type:varchar(20);not null;default:'enabled';index;comment:凭据状态" json:"status"`
	Username       string         `gorm:"type:varchar(100);comment:用户名" json:"username"`
	Domain         string         `gorm:"type:varchar(100);comment:Windows域名" json:"domain,omitempty"`
	Password       string         `gorm:"type:varchar(4096);comment:密码(加密)" json:"-"`
	PrivateKey     string         `gorm:"type:text;comment:私钥(加密)" json:"-"`
	Passphrase     string         `gorm:"type:varchar(4096);comment:私钥密码(加密)" json:"-"`
	Owner          string         `gorm:"type:varchar(100);comment:负责人" json:"owner"`
	Environment    string         `gorm:"type:varchar(50);index;comment:环境" json:"environment"`
	Tags           string         `gorm:"type:varchar(500);comment:标签" json:"tags"`
	ExpiresAt      *time.Time     `gorm:"column:expires_at;index;comment:到期时间" json:"expiresAt,omitempty"`
	LastVerifiedAt *time.Time     `gorm:"column:last_verified_at;comment:最近验证时间" json:"lastVerifiedAt,omitempty"`
	VerifyStatus   string         `gorm:"column:verify_status;type:varchar(20);not null;default:'unverified';index;comment:验证状态" json:"verifyStatus"`
	Description    string         `gorm:"type:varchar(500);comment:备注" json:"description"`

	// 三个标志只服务于写路径，避免更新元数据时把已有密文再次加密。
	PasswordChanged   bool `gorm:"-" json:"-"`
	PrivateKeyChanged bool `gorm:"-" json:"-"`
	PassphraseChanged bool `gorm:"-" json:"-"`
	SecretChangedBy   uint `gorm:"-" json:"-"`
}

// CredentialRequest 凭证请求
type CredentialRequest struct {
	ID              uint       `json:"id"`
	Name            string     `json:"name" binding:"required,min=2,max=100"`
	Protocol        string     `json:"protocol" binding:"omitempty,oneof=ssh winrm rdp"`
	Type            string     `json:"type" binding:"omitempty,oneof=password key"`
	Category        string     `json:"category" binding:"omitempty,oneof=host database middleware platform legacy"`
	TargetType      string     `json:"targetType" binding:"omitempty,max=40"`
	AuthMethod      string     `json:"authMethod" binding:"omitempty,max=40"`
	Status          string     `json:"status" binding:"omitempty,oneof=enabled disabled"`
	Username        string     `json:"username" binding:"omitempty,max=100"`
	Domain          string     `json:"domain,omitempty" binding:"omitempty,max=100"`
	Password        string     `json:"password"`
	ClearPassword   bool       `json:"clearPassword"`
	PrivateKey      string     `json:"privateKey"`
	ClearPrivateKey bool       `json:"clearPrivateKey"`
	Passphrase      string     `json:"passphrase"`
	ClearPassphrase bool       `json:"clearPassphrase"`
	Owner           string     `json:"owner" binding:"omitempty,max=100"`
	Environment     string     `json:"environment" binding:"omitempty,max=50"`
	Tags            string     `json:"tags" binding:"omitempty,max=500"`
	ExpiresAt       *time.Time `json:"expiresAt"`
	Description     string     `json:"description" binding:"omitempty,max=500"`
	OperatorID      uint       `json:"-"`
	OperatorName    string     `json:"-"`
	ClientIP        string     `json:"-"`
}

// CredentialRotateRequest 密码和密钥只写轮换请求。
type CredentialRotateRequest struct {
	Password        string `json:"password"`
	ClearPassword   bool   `json:"clearPassword"`
	PrivateKey      string `json:"privateKey"`
	ClearPrivateKey bool   `json:"clearPrivateKey"`
	Passphrase      string `json:"passphrase"`
	ClearPassphrase bool   `json:"clearPassphrase"`
	OperatorID      uint   `json:"-"`
	OperatorName    string `json:"-"`
	ClientIP        string `json:"-"`
}

type CredentialBinding struct {
	ResourceType string `json:"resourceType"`
	ResourceID   uint   `json:"resourceId"`
	ResourceName string `json:"resourceName"`
	Purpose      string `json:"purpose"`
	TargetType   string `json:"targetType"`
	Status       string `json:"status"`
}

type CredentialUsageSummary struct {
	Hosts                int64 `json:"hosts"`
	DatabaseInstances    int64 `json:"databaseInstances"`
	RunnerHosts          int64 `json:"runnerHosts"`
	SecretProfiles       int64 `json:"secretProfiles"`
	KubernetesScans      int64 `json:"kubernetesScans"`
	FileBackupPolicies   int64 `json:"fileBackupPolicies"`
	AvailabilityMonitors int64 `json:"availabilityMonitors"`
	NetworkDevices       int64 `json:"networkDevices"`
	Total                int64 `json:"total"`
}

// CredentialVO 凭证VO
type CredentialVO struct {
	ID               uint                         `json:"id"`
	Name             string                       `json:"name"`
	Protocol         string                       `json:"protocol"`
	Type             string                       `json:"type"`
	TypeText         string                       `json:"typeText"`
	Category         string                       `json:"category"`
	TargetType       string                       `json:"targetType"`
	AuthMethod       string                       `json:"authMethod"`
	Status           string                       `json:"status"`
	Username         string                       `json:"username"`
	Domain           string                       `json:"domain,omitempty"`
	Owner            string                       `json:"owner"`
	Environment      string                       `json:"environment"`
	Tags             string                       `json:"tags"`
	ExpiresAt        string                       `json:"expiresAt"`
	LastVerifiedAt   string                       `json:"lastVerifiedAt"`
	VerifyStatus     string                       `json:"verifyStatus"`
	Description      string                       `json:"description"`
	CreateTime       string                       `json:"createTime"`
	UpdateTime       string                       `json:"updateTime"`
	SecretConfigured bool                         `json:"secretConfigured"`
	HasPassword      bool                         `json:"hasPassword"`
	HasPrivateKey    bool                         `json:"hasPrivateKey"`
	HasPassphrase    bool                         `json:"hasPassphrase"`
	HostCount        int64                        `json:"hostCount"` // 旧版前端兼容
	TotalUsage       int64                        `json:"totalUsage"`
	UsageSummary     *CredentialUsageSummary      `json:"usageSummary,omitempty"`
	Bindings         []*CredentialBinding         `json:"bindings,omitempty"`
	Versions         []*CredentialSecretVersionVO `json:"versions,omitempty"`
	Audits           []*CredentialAuditEventVO    `json:"audits,omitempty"`
}

type CredentialSecretVersionVO struct {
	ID          uint   `json:"id"`
	Version     uint   `json:"version"`
	KeyID       string `json:"keyId"`
	State       string `json:"state"`
	ActivatedAt string `json:"activatedAt"`
	RevokedAt   string `json:"revokedAt"`
	CreatedAt   string `json:"createdAt"`
	CreatedBy   uint   `json:"createdBy"`
}

type CredentialAuditEventVO struct {
	ID           uint   `json:"id"`
	Action       string `json:"action"`
	Result       string `json:"result"`
	OperatorID   uint   `json:"operatorId"`
	OperatorName string `json:"operatorName"`
	ClientIP     string `json:"clientIp"`
	Message      string `json:"message"`
	CreatedAt    string `json:"createdAt"`
}

type CredentialListQuery struct {
	Page         int
	PageSize     int
	Keyword      string
	Category     string
	TargetType   string
	AuthMethod   string
	Status       string
	Environment  string
	VerifyStatus string
}

type CredentialOptionQuery struct {
	Keyword    string
	TargetType string
	Purpose    string
	Protocol   string
}

// CredentialAuditEvent 只记录不含秘密的操作元数据。
type CredentialAuditEvent struct {
	gorm.Model
	CredentialID uint   `gorm:"column:credential_id;not null;index" json:"credentialId"`
	Action       string `gorm:"type:varchar(30);not null;index" json:"action"`
	Result       string `gorm:"type:varchar(20);not null;index" json:"result"`
	OperatorID   uint   `gorm:"column:operator_id;index" json:"operatorId"`
	OperatorName string `gorm:"column:operator_name;type:varchar(100)" json:"operatorName"`
	ClientIP     string `gorm:"column:client_ip;type:varchar(80)" json:"clientIp"`
	Message      string `gorm:"type:varchar(500)" json:"message"`
}

func (CredentialAuditEvent) TableName() string { return "credential_audit_events" }

// CredentialBindingRecord 为后续资源模块双写保留统一绑定表；当前读路径仍会实时聚合旧外键。
type CredentialBindingRecord struct {
	gorm.Model
	CredentialID uint   `gorm:"column:credential_id;not null;index;uniqueIndex:uk_credential_binding,priority:1" json:"credentialId"`
	ResourceType string `gorm:"column:resource_type;type:varchar(50);not null;index;uniqueIndex:uk_credential_binding,priority:2" json:"resourceType"`
	ResourceID   uint   `gorm:"column:resource_id;not null;index;uniqueIndex:uk_credential_binding,priority:3" json:"resourceId"`
	Purpose      string `gorm:"type:varchar(50);not null;uniqueIndex:uk_credential_binding,priority:4" json:"purpose"`
	TargetType   string `gorm:"column:target_type;type:varchar(40)" json:"targetType"`
	Status       string `gorm:"type:varchar(20);not null;default:'active';index" json:"status"`
	CreatedBy    uint   `gorm:"column:created_by" json:"createdBy"`
}

func (CredentialBindingRecord) TableName() string { return "credential_bindings" }

// CredentialSecretVersion 为秘密轮换历史保留结构。密文不通过 JSON 序列化。
type CredentialSecretVersion struct {
	gorm.Model
	CredentialID     uint       `gorm:"column:credential_id;not null;index;uniqueIndex:uk_credential_secret_version,priority:1" json:"credentialId"`
	Version          uint       `gorm:"not null;uniqueIndex:uk_credential_secret_version,priority:2" json:"version"`
	EncryptedPayload string     `gorm:"column:encrypted_payload;type:longtext;not null" json:"-"`
	KeyID            string     `gorm:"column:key_id;type:varchar(100)" json:"keyId"`
	State            string     `gorm:"type:varchar(20);not null;default:'current';index" json:"state"`
	ActivatedAt      *time.Time `gorm:"column:activated_at" json:"activatedAt,omitempty"`
	RevokedAt        *time.Time `gorm:"column:revoked_at" json:"revokedAt,omitempty"`
	CreatedBy        uint       `gorm:"column:created_by" json:"createdBy"`
}

func (CredentialSecretVersion) TableName() string { return "credential_secret_versions" }

// ToModel 转换为模型
func (req *CredentialRequest) ToModel() *Credential {
	credential := &Credential{
		Name:              strings.TrimSpace(req.Name),
		Protocol:          strings.ToLower(strings.TrimSpace(req.Protocol)),
		Type:              strings.ToLower(strings.TrimSpace(req.Type)),
		Category:          strings.ToLower(strings.TrimSpace(req.Category)),
		TargetType:        strings.ToLower(strings.TrimSpace(req.TargetType)),
		AuthMethod:        strings.ToLower(strings.TrimSpace(req.AuthMethod)),
		Status:            strings.ToLower(strings.TrimSpace(req.Status)),
		Username:          strings.TrimSpace(req.Username),
		Domain:            strings.TrimSpace(req.Domain),
		Password:          req.Password,
		PrivateKey:        req.PrivateKey,
		Passphrase:        req.Passphrase,
		Owner:             strings.TrimSpace(req.Owner),
		Environment:       strings.TrimSpace(req.Environment),
		Tags:              strings.TrimSpace(req.Tags),
		ExpiresAt:         req.ExpiresAt,
		Description:       strings.TrimSpace(req.Description),
		PasswordChanged:   req.Password != "" || req.ClearPassword,
		PrivateKeyChanged: req.PrivateKey != "" || req.ClearPrivateKey,
		PassphraseChanged: req.Passphrase != "" || req.ClearPassphrase,
		SecretChangedBy:   req.OperatorID,
	}
	NormalizeCredentialMetadata(credential)
	return credential
}

func NormalizeCredentialMetadata(credential *Credential) {
	if credential == nil {
		return
	}
	credential.Protocol = strings.ToLower(strings.TrimSpace(credential.Protocol))
	credential.Type = strings.ToLower(strings.TrimSpace(credential.Type))
	credential.Category = strings.ToLower(strings.TrimSpace(credential.Category))
	credential.TargetType = strings.ToLower(strings.TrimSpace(credential.TargetType))
	credential.AuthMethod = strings.ToLower(strings.TrimSpace(credential.AuthMethod))
	credential.Status = strings.ToLower(strings.TrimSpace(credential.Status))
	credential.VerifyStatus = strings.ToLower(strings.TrimSpace(credential.VerifyStatus))

	if credential.Category == "" {
		credential.Category = CredentialCategoryLegacy
	}
	if credential.TargetType == "" {
		credential.TargetType = CredentialCategoryLegacy
	}
	if credential.Status == "" {
		credential.Status = CredentialStatusEnabled
	}
	if credential.VerifyStatus == "" {
		credential.VerifyStatus = CredentialVerifyUnverified
	}

	if credential.AuthMethod == "" || credential.AuthMethod == CredentialAuthLegacy {
		switch {
		case credential.Type == "key":
			credential.AuthMethod = CredentialAuthSSHKey
		case credential.Protocol == "winrm" || credential.Protocol == "rdp":
			credential.AuthMethod = CredentialAuthWindowsPassword
		case credential.Category == CredentialCategoryDatabase:
			if credential.TargetType == "redis" {
				credential.AuthMethod = CredentialAuthRedisPassword
			} else {
				credential.AuthMethod = CredentialAuthDBPassword
			}
		case credential.Category == CredentialCategoryMiddleware:
			credential.AuthMethod = CredentialAuthBasic
		default:
			credential.AuthMethod = CredentialAuthPassword
		}
	}

	if credential.Type == "" {
		if credential.AuthMethod == CredentialAuthSSHKey {
			credential.Type = "key"
		} else {
			credential.Type = "password"
		}
	}
	if credential.Protocol == "" {
		switch credential.TargetType {
		case "windows":
			credential.Protocol = "winrm"
		default:
			// 旧消费者要求字段非空；数据库/MQ 读路径不使用它。
			credential.Protocol = ManagementModeSSH
		}
	}
}

func NormalizeManagementMode(osType, requestedMode string, credentialID, managementCredentialID uint) string {
	if requestedMode != "" {
		return requestedMode
	}
	if osType == OSTypeWindows {
		if managementCredentialID > 0 || credentialID > 0 {
			return ManagementModeSSH
		}
		return ManagementModeAgent
	}
	return ManagementModeSSH
}

func (h *Host) CollectionMode() string {
	return NormalizeManagementMode(h.OSType, h.ManagementMode, h.CredentialID, h.ManagementCredentialID)
}

func (h *Host) AllowsSSHAccess() bool {
	if h.SSHAccessEnabled != nil {
		return *h.SSHAccessEnabled
	}
	return h.OSType != OSTypeWindows || h.CollectionMode() == ManagementModeSSH
}

func (h *Host) SSHCredentialID() uint {
	if h.CredentialID > 0 {
		return h.CredentialID
	}
	if !h.CollectionModeExplicit && (h.OSType != OSTypeWindows || h.CollectionMode() == ManagementModeSSH) {
		return h.ManagementCredentialID
	}
	return 0
}

// WinRMSettings reads the dedicated binding, falling back to the old Windows
// WinRM/Agent settings. A stored zero credential ID explicitly clears the binding.
func (h *Host) WinRMSettings() (port int, credentialID uint) {
	if h.OSType != OSTypeWindows {
		return 0, 0
	}
	port = windowsWinRMPort
	mode := h.CollectionMode()
	if mode == ManagementModeWinRM || mode == ManagementModeAgent {
		credentialID = h.ManagementCredentialID
		if credentialID == 0 && mode == ManagementModeAgent {
			credentialID = h.CredentialID
		}
		if h.ManagementPort > 0 && h.ManagementPort != h.AgentPort {
			port = h.ManagementPort
		}
	}
	if h.WinRMPort != nil {
		port = *h.WinRMPort
	}
	if h.WinRMCredentialID != nil {
		credentialID = *h.WinRMCredentialID
	}
	return port, credentialID
}

func NormalizeManagementPort(mode string, requestedPort, sshPort int) int {
	if mode == ManagementModeSSH {
		if sshPort > 0 {
			return sshPort
		}
		if requestedPort > 0 {
			return requestedPort
		}
		return 22
	}
	if requestedPort > 0 {
		return requestedPort
	}
	switch mode {
	case ManagementModeWinRM:
		return 5985
	case ManagementModeAgent, ManagementModeNone:
		return 0
	default:
		if sshPort > 0 {
			return sshPort
		}
		return 22
	}
}

func NormalizeManagementCredentialID(mode string, managementCredentialID, sshCredentialID uint) uint {
	if mode == ManagementModeSSH {
		if sshCredentialID > 0 {
			return sshCredentialID
		}
		return managementCredentialID
	}
	if mode == ManagementModeWinRM {
		return managementCredentialID
	}
	if mode == ManagementModeAgent {
		if managementCredentialID > 0 {
			return managementCredentialID
		}
		return sshCredentialID
	}
	if mode == ManagementModeNone {
		return 0
	}
	if managementCredentialID > 0 {
		return managementCredentialID
	}
	return 0
}

func DefaultCollectStatus(mode string) string {
	if mode == ManagementModeNone {
		return CollectStatusNotConfigured
	}
	return CollectStatusUnknown
}

func ManagementModeText(mode string) string {
	switch mode {
	case ManagementModeWinRM:
		return "WinRM"
	case ManagementModeAgent:
		return "Agent"
	case ManagementModeNone:
		return "不采集"
	default:
		return "SSH"
	}
}

func CollectStatusText(status string) string {
	switch status {
	case CollectStatusOnline:
		return "在线"
	case CollectStatusOffline:
		return "离线"
	case CollectStatusNotConfigured:
		return "未配置采集"
	case CollectStatusPending:
		return "待上报"
	default:
		return "未知"
	}
}

// CloudAccount 云平台账号模型
type CloudAccount struct {
	gorm.Model
	Name        string `gorm:"type:varchar(100);not null;comment:账号名称" json:"name"`
	Provider    string `gorm:"type:varchar(50);not null;comment:云厂商 aliyun/tencent/aws/huawei" json:"provider"`
	AccessKey   string `gorm:"type:varchar(200);not null;comment:AccessKey" json:"-"`
	SecretKey   string `gorm:"type:text;not null;comment:SecretKey" json:"-"`
	Region      string `gorm:"type:varchar(100);comment:默认区域" json:"region"`
	Description string `gorm:"type:varchar(500);comment:备注" json:"description"`
	Status      int    `gorm:"type:tinyint;default:1;comment:状态 1:启用 0:禁用" json:"status"`
}

// CloudAccountRequest 云平台账号请求
type CloudAccountRequest struct {
	ID          uint   `json:"id"`
	Name        string `json:"name" binding:"required,min=2,max=100"`
	Provider    string `json:"provider" binding:"required,oneof=aliyun tencent aws huawei jdcloud"`
	AccessKey   string `json:"accessKey"`
	SecretKey   string `json:"secretKey"`
	Region      string `json:"region"`
	Description string `json:"description"`
	Status      int    `json:"status"`
}

// CloudAccountVO 云平台账号VO
type CloudAccountVO struct {
	ID           uint   `json:"id"`
	Name         string `json:"name"`
	Provider     string `json:"provider"`
	ProviderText string `json:"providerText"`
	Region       string `json:"region"`
	Description  string `json:"description"`
	Status       int    `json:"status"`
	CreateTime   string `json:"createTime"`
}

// ToModel 转换为模型
func (req *CloudAccountRequest) ToModel() *CloudAccount {
	return &CloudAccount{
		Name:        req.Name,
		Provider:    req.Provider,
		AccessKey:   req.AccessKey,
		SecretKey:   req.SecretKey,
		Region:      req.Region,
		Description: req.Description,
		Status:      req.Status,
	}
}

// CloudImportRequest 云主机导入请求
type CloudImportRequest struct {
	AccountID   uint     `json:"accountId" binding:"required"`
	AccountName string   `json:"accountName"`
	Region      string   `json:"region"`
	GroupID     uint     `json:"groupId"`
	InstanceIDs []string `json:"instanceIds"` // 要导入的实例ID列表
}

// CloudInstanceVO 云主机实例VO（用于前端展示）
type CloudInstanceVO struct {
	InstanceID   string `json:"instanceId"`
	Name         string `json:"name"`
	InstanceType string `json:"instanceType,omitempty"`
	PublicIP     string `json:"publicIp"`
	PrivateIP    string `json:"privateIp"`
	OS           string `json:"os"`
	Status       string `json:"status"`
}

// CloudRegionVO 云区域VO
type CloudRegionVO struct {
	Value string `json:"value"`
	Label string `json:"label"`
}
