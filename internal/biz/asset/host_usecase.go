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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aliyun/alibaba-cloud-sdk-go/sdk/requests"
	"github.com/aliyun/alibaba-cloud-sdk-go/services/ecs"
	"github.com/aws/aws-sdk-go-v2/aws"
	awscfg "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/profile"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/cvm/v20170312"
	"github.com/xuri/excelize/v2"
	"github.com/ydcloud-dy/opshub/internal/conf"
	"github.com/ydcloud-dy/opshub/pkg/collector"
	sshclient "github.com/ydcloud-dy/opshub/pkg/ssh"
	"github.com/ydcloud-dy/opshub/pkg/utils"
	"golang.org/x/crypto/ssh"
)

type HostUseCase struct {
	hostRepo        HostRepo
	credentialRepo  CredentialRepo
	groupRepo       AssetGroupRepo
	cloudRepo       CloudAccountRepo
	agentRepo       AssetAgentRepo
	inventoryRepo   AssetHostInventoryRepo
	identityRepo    HostMachineIdentityRepo
	promCfg         conf.PrometheusConfig
	agentSecretKey  []byte
	siteGateway     *AgentUseCase
	siteFileHostKey func(context.Context, uint, string) ssh.HostKeyCallback
}

func (uc *HostUseCase) SetAgentSiteGateway(agent *AgentUseCase) { uc.siteGateway = agent }

func (uc *HostUseCase) DefaultGroupForSiteGateway(ctx context.Context, siteID uint) uint {
	if siteID == 0 || uc.siteGateway == nil || uc.siteGateway.siteGatewayRepo == nil {
		return 0
	}
	gw, err := uc.siteGateway.siteGatewayRepo.GetGateway(ctx, siteID)
	if err != nil || gw == nil || gw.DefaultGroupID == 0 {
		return 0
	}
	if uc.groupRepo != nil {
		if _, gErr := uc.groupRepo.GetByID(ctx, gw.DefaultGroupID); gErr != nil {
			return 0
		}
	}
	return gw.DefaultGroupID
}

func (uc *HostUseCase) SetSiteFileHostKeyCallback(callback func(context.Context, uint, string) ssh.HostKeyCallback) {
	uc.siteFileHostKey = callback
}

func NewHostUseCase(hostRepo HostRepo, credentialRepo CredentialRepo, groupRepo AssetGroupRepo, cloudRepo CloudAccountRepo, agentRepo AssetAgentRepo, inventoryRepo AssetHostInventoryRepo, promCfg conf.PrometheusConfig, agentSecretKey []byte) *HostUseCase {
	return &HostUseCase{
		hostRepo:       hostRepo,
		credentialRepo: credentialRepo,
		groupRepo:      groupRepo,
		cloudRepo:      cloudRepo,
		agentRepo:      agentRepo,
		inventoryRepo:  inventoryRepo,
		promCfg:        promCfg,
		agentSecretKey: agentSecretKey,
	}
}

// Create 创建主机
func (uc *HostUseCase) Create(ctx context.Context, req *HostRequest) (*Host, error) {
	return uc.CreateAtSite(ctx, req, 0)
}

func (uc *HostUseCase) CreateAtSite(ctx context.Context, req *HostRequest, siteID uint) (*Host, error) {
	host := req.ToModel()
	uc.applyConnectionConfig(host, req)
	if siteID != 0 {
		if uc.siteGateway == nil || uc.siteGateway.siteGatewayRepo == nil {
			return nil, ErrSiteGatewayOffline
		}
		if _, err := gatewayTargetIP(host.IP); err != nil {
			return nil, err
		}
		gateway, err := uc.siteGateway.siteGatewayRepo.GetGateway(ctx, siteID)
		if err != nil || !gateway.Enabled {
			return nil, errors.New("站点网关不存在或已停用")
		}
		now := time.Now()
		host.AgentSiteGatewayID, host.AgentSiteGatewayBoundAt = siteID, &now
	}
	if host.ParentHostID > 0 {
		parent, pErr := uc.hostRepo.GetByID(ctx, host.ParentHostID)
		if pErr != nil || parent == nil {
			return nil, errors.New("所选所属宿主机不存在")
		}
		if NormalizeHostRole(parent.HostRole) != HostRoleHypervisor {
			return nil, errors.New("所选母机不是虚拟化宿主机")
		}
	}
	if err := uc.validateCredentialBindings(ctx, host, nil); err != nil {
		return nil, err
	}

	if err := uc.hostRepo.CreateOrUpdate(ctx, host); err != nil {
		return nil, err
	}
	uc.recordInitialMachineIdentity(ctx, host)

	return host, nil
}

// Update 更新主机
func (uc *HostUseCase) Update(ctx context.Context, req *HostRequest) error {
	host, err := uc.hostRepo.GetByID(ctx, req.ID)
	if err != nil {
		return fmt.Errorf("主机不存在")
	}

	// 检查IP是否被其他主机使用
	existHost, err := uc.hostRepo.GetByIP(ctx, req.IP)
	if err == nil && existHost != nil && existHost.ID != req.ID {
		return fmt.Errorf("IP地址 %s 已被其他主机使用", req.IP)
	}
	previous := *host

	host.Name = req.Name
	host.GroupID = req.GroupID
	host.Type = NormalizeHostSourceType(req.Type)
	if strings.TrimSpace(req.HostRole) != "" {
		host.HostRole = NormalizeHostRole(req.HostRole)
	} else {
		host.HostRole = NormalizeHostRole(host.HostRole)
	}
	if host.HostRole == HostRoleHypervisor {
		if strings.TrimSpace(req.HypervisorType) != "" || host.HypervisorType == "" {
			host.HypervisorType = NormalizeHypervisorType(req.HypervisorType)
		}
		host.ParentHostID = 0
	} else {
		host.HypervisorType = ""
		if req.ParentHostID != nil {
			if *req.ParentHostID == host.ID && host.ID != 0 {
				return errors.New("宿主机不能设为自身")
			}
			if *req.ParentHostID > 0 {
				parent, pErr := uc.hostRepo.GetByID(ctx, *req.ParentHostID)
				if pErr != nil || parent == nil {
					return errors.New("所选所属宿主机不存在")
				}
				if NormalizeHostRole(parent.HostRole) != HostRoleHypervisor {
					return errors.New("所选母机不是虚拟化宿主机")
				}
			}
			host.ParentHostID = *req.ParentHostID
		}
	}
	machineIdentityChanged := false
	if strings.TrimSpace(req.MachineType) != "" {
		machineType := NormalizeHostMachineType(req.MachineType)
		if machineType == HostMachineTypeUnknown && NormalizeHostMachineType(host.MachineType) != HostMachineTypeUnknown {
			host.MachineType = HostMachineTypeUnknown
			host.MachineTypeSource = HostMachineTypeSourceUnknown
			host.MachineTypeLocked = false
			host.MachineTypeConfidence = 0
			host.MachineTypeDetectedAt = nil
			host.MachineTypeEvidence = ""
			host.MachineTypeConflict = false
			host.MachineTypeConflictMsg = ""
			host.VirtualizationVendor = ""
			machineIdentityChanged = true
		} else if machineType != HostMachineTypeUnknown && NormalizeHostMachineType(host.MachineType) != machineType {
			now := time.Now()
			host.MachineType = machineType
			host.MachineTypeSource = HostMachineTypeSourceManual
			host.MachineTypeLocked = true
			host.MachineTypeConfidence = 100
			host.MachineTypeDetectedAt = &now
			host.MachineTypeEvidence = `{"reason":"编辑主机时人工设置"}`
			host.MachineTypeConflict = false
			host.MachineTypeConflictMsg = ""
			host.VirtualizationVendor = ""
			machineIdentityChanged = true
		}
	}
	host.CloudProvider = req.CloudProvider
	host.CloudInstanceID = req.CloudInstanceID
	if req.CloudAccountID != 0 {
		host.CloudAccountID = req.CloudAccountID
	} else if req.Type != "cloud" || (req.CloudProvider == "" && req.CloudInstanceID == "") {
		host.CloudAccountID = 0
	} else if req.CloudProvider != previous.CloudProvider || req.CloudInstanceID != previous.CloudInstanceID {
		host.CloudAccountID = 0
	}
	host.IP = req.IP
	uc.applyConnectionConfig(host, req)
	host.Tags = NormalizeHostTags(req.Tags)
	host.Description = req.Description

	if err := uc.validateCredentialBindings(ctx, host, &previous); err != nil {
		return err
	}

	fields := []string{
		"Name", "GroupID", "Type", "HostRole", "HypervisorType", "ParentHostID",
		"CloudProvider", "CloudInstanceID", "CloudAccountID", "IP", "Tags", "Description",
		"OSType", "SSHUser", "Port", "CredentialID", "ManagementMode", "ManagementPort", "ManagementCredentialID",
		"CollectionModeExplicit", "WinRMPort", "WinRMCredentialID", "SSHAccessEnabled",
		"DesktopEnabled", "DesktopProtocol", "DesktopPort", "DesktopCredentialID", "DesktopSecurity", "DesktopIgnoreCert",
	}
	if previous.CollectionMode() != host.CollectionMode() || previous.CollectStatus == "" {
		fields = append(fields, "Status", "CollectStatus", "CollectError", "LastCollectAt")
	}
	if machineIdentityChanged {
		fields = append(fields, "MachineType", "MachineTypeSource", "MachineTypeLocked", "MachineTypeConfidence",
			"MachineTypeDetectedAt", "MachineTypeEvidence", "MachineTypeConflict", "MachineTypeConflictMsg", "VirtualizationVendor")
	}
	if err := uc.hostRepo.UpdateFields(ctx, host, fields...); err != nil {
		return err
	}
	if machineIdentityChanged {
		uc.recordManualMachineIdentity(ctx, host, 0, "编辑主机时人工设置")
	}
	return nil
}

func (uc *HostUseCase) applyConnectionConfig(host *Host, req *HostRequest) {
	previousMode := host.CollectionMode()
	if req.OSType != "" {
		host.OSType = req.OSType
	}
	if req.CollectionMode != "" || host.CollectionModeExplicit {
		applySeparateHostConnections(host, req)
	} else {
		uc.applyManagementConfig(host, req)
	}
	host.DesktopEnabled = req.DesktopEnabled
	if req.DesktopProtocol != "" {
		host.DesktopProtocol = req.DesktopProtocol
	}
	if req.DesktopPort > 0 {
		host.DesktopPort = req.DesktopPort
	}
	if req.CollectionMode != "" || host.DesktopEnabled {
		host.DesktopCredentialID = req.DesktopCredentialID
	} else if !host.CollectionModeExplicit {
		host.DesktopCredentialID = 0
	}
	if req.DesktopSecurity != "" {
		host.DesktopSecurity = req.DesktopSecurity
	}
	host.DesktopIgnoreCert = req.DesktopIgnoreCert
	if host.CollectStatus == "" || previousMode != host.CollectionMode() {
		host.Status = -1
		host.CollectStatus = DefaultCollectStatus(host.CollectionMode())
		host.CollectError = ""
		host.LastCollectAt = nil
	}
}

func applySeparateHostConnections(host *Host, req *HostRequest) {
	sshAccess := host.AllowsSSHAccess()
	winRMPort, winRMCredentialID := host.WinRMSettings()
	mode := firstNonEmpty([]string{req.CollectionMode, req.ManagementMode, host.CollectionMode()})
	if req.SSHAccessEnabled != nil {
		sshAccess = *req.SSHAccessEnabled
	}
	if req.CollectionMode != "" || host.OSType != OSTypeWindows || mode == ManagementModeSSH {
		host.Port = NormalizeManagementPort(ManagementModeSSH, host.Port, req.Port)
		host.CredentialID = req.CredentialID
		if req.CollectionMode == "" {
			host.CredentialID = NormalizeManagementCredentialID(ManagementModeSSH, req.ManagementCredentialID, req.CredentialID)
		}
		if sshUser := strings.TrimSpace(req.SSHUser); sshUser != "" {
			host.SSHUser = sshUser
		}
	}
	host.CollectionModeExplicit = true
	host.ManagementMode = mode
	host.SSHAccessEnabled = &sshAccess
	if host.OSType == OSTypeWindows {
		if req.CollectionMode == "" && (mode == ManagementModeWinRM || mode == ManagementModeAgent) {
			if req.ManagementPort > 0 {
				winRMPort = req.ManagementPort
			}
			if req.ManagementCredentialID > 0 {
				winRMCredentialID = req.ManagementCredentialID
			}
		}
		if req.WinRMPort != nil {
			winRMPort = *req.WinRMPort
		}
		if req.WinRMCredentialID != nil {
			winRMCredentialID = *req.WinRMCredentialID
		}
		host.WinRMPort, host.WinRMCredentialID = &winRMPort, &winRMCredentialID
	}

	// Keep the legacy API fields usable for callers that still read them.
	switch mode {
	case ManagementModeSSH:
		host.ManagementPort, host.ManagementCredentialID = host.Port, host.CredentialID
	case ManagementModeWinRM, ManagementModeAgent:
		if host.OSType == OSTypeWindows {
			host.ManagementPort, host.ManagementCredentialID = winRMPort, winRMCredentialID
		} else {
			host.ManagementPort, host.ManagementCredentialID = host.AgentPort, host.CredentialID
		}
	case ManagementModeNone:
		host.ManagementPort, host.ManagementCredentialID = 0, 0
	}
}

// AuthorizationChanges previews the connection and group changes that Update saves.
func (uc *HostUseCase) AuthorizationChanges(ctx context.Context, req *HostRequest) (bindingChanged, groupChanged bool, err error) {
	current, err := uc.hostRepo.GetByID(ctx, req.ID)
	if err != nil {
		return false, false, err
	}
	proposed := *current
	proposed.IP = req.IP
	uc.applyConnectionConfig(&proposed, req)
	currentWinRMPort, currentWinRM := current.WinRMSettings()
	newWinRMPort, newWinRM := proposed.WinRMSettings()
	bindingChanged = current.IP != proposed.IP || current.Port != proposed.Port ||
		current.SSHUser != proposed.SSHUser || current.ManagementPort != proposed.ManagementPort ||
		currentWinRMPort != newWinRMPort || current.DesktopPort != proposed.DesktopPort ||
		current.SSHCredentialID() != proposed.SSHCredentialID() || currentWinRM != newWinRM ||
		current.CollectionMode() != proposed.CollectionMode() || !strings.EqualFold(current.OSType, proposed.OSType) ||
		current.AllowsSSHAccess() != proposed.AllowsSSHAccess() ||
		current.DesktopCredentialID != proposed.DesktopCredentialID ||
		(current.DesktopEnabled != proposed.DesktopEnabled && proposed.DesktopCredentialID > 0) ||
		!strings.EqualFold(current.DesktopProtocol, proposed.DesktopProtocol) ||
		(proposed.DesktopCredentialID > 0 && (!strings.EqualFold(current.DesktopSecurity, proposed.DesktopSecurity) || current.DesktopIgnoreCert != proposed.DesktopIgnoreCert))
	return bindingChanged, current.GroupID != req.GroupID, nil
}

func (uc *HostUseCase) applyManagementConfig(host *Host, req *HostRequest) {
	existingSSHUser := strings.TrimSpace(host.SSHUser)
	existingCredentialID := host.CredentialID
	existingManagementCredentialID := host.ManagementCredentialID
	osType := host.OSType
	if osType == "" {
		osType = OSTypeLinux
	}

	requestedSSHPort := req.Port
	if requestedSSHPort == 0 {
		requestedSSHPort = host.Port
	}
	if requestedSSHPort == 0 {
		requestedSSHPort = 22
	}

	mode := NormalizeManagementMode(osType, req.ManagementMode, req.CredentialID, req.ManagementCredentialID)
	managementPort := NormalizeManagementPort(mode, req.ManagementPort, requestedSSHPort)
	managementCredentialID := NormalizeManagementCredentialID(mode, req.ManagementCredentialID, req.CredentialID)
	if mode == ManagementModeAgent && managementCredentialID == 0 {
		managementCredentialID = NormalizeManagementCredentialID(ManagementModeAgent, existingManagementCredentialID, existingCredentialID)
	}

	host.ManagementMode = mode
	host.ManagementPort = managementPort
	host.ManagementCredentialID = managementCredentialID

	if osType == OSTypeLinux || mode == ManagementModeSSH {
		sshUser := strings.TrimSpace(req.SSHUser)
		if sshUser == "" {
			sshUser = existingSSHUser
		}
		host.SSHUser = sshUser
		host.Port = requestedSSHPort
		host.CredentialID = managementCredentialID
	} else {
		host.SSHUser = ""
		host.Port = 22
		host.CredentialID = 0
	}

}

func normalizeCredentialProtocol(protocol string) string {
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	if protocol == "" {
		return ManagementModeSSH
	}
	return protocol
}

func (uc *HostUseCase) validateCredentialBindings(ctx context.Context, host, previous *Host) error {
	mode := uc.effectiveManagementMode(host)
	if host.CollectionModeExplicit {
		winRMPort, winRMID := host.WinRMSettings()
		if mode == ManagementModeWinRM && winRMID == 0 {
			return fmt.Errorf("WinRM 采集需要配置 Windows 主机的 WinRM 凭据")
		}
		var previousSSH, previousWinRM uint
		sameOS := previous != nil && strings.EqualFold(defaultString(previous.OSType, OSTypeLinux), defaultString(host.OSType, OSTypeLinux))
		if sameOS && previous.IP == host.IP {
			previousSSH = previous.SSHCredentialID()
			previousWinRMPort, winRMID := previous.WinRMSettings()
			previousWinRM = winRMID
			if previous.Port != host.Port || previous.SSHUser != host.SSHUser || (mode == ManagementModeSSH && previous.CollectionMode() != mode) || (host.AllowsSSHAccess() && !previous.AllowsSSHAccess()) {
				previousSSH = 0
			}
			if previousWinRMPort != winRMPort || (mode == ManagementModeWinRM && previous.CollectionMode() != mode) {
				previousWinRM = 0
			}
		}
		if err := uc.validateHostManagementCredential(ctx, host.OSType, ManagementModeSSH, host.SSHCredentialID(), previousSSH); err != nil {
			return err
		}
		if err := uc.validateHostManagementCredential(ctx, host.OSType, ManagementModeWinRM, winRMID, previousWinRM); err != nil {
			return err
		}
	} else if err := uc.validateLegacyManagementCredential(ctx, host, previous); err != nil {
		return err
	}

	if host.DesktopCredentialID > 0 {
		credential, err := uc.credentialRepo.GetByID(ctx, host.DesktopCredentialID)
		if err != nil {
			return fmt.Errorf("桌面凭证不存在")
		}
		unchanged := previous != nil && previous.IP == host.IP && previous.DesktopPort == host.DesktopPort &&
			previous.DesktopCredentialID == host.DesktopCredentialID &&
			strings.EqualFold(previous.DesktopProtocol, host.DesktopProtocol) &&
			(!host.DesktopEnabled || previous.DesktopEnabled) &&
			strings.EqualFold(defaultString(previous.OSType, OSTypeLinux), defaultString(host.OSType, OSTypeLinux))
		if !unchanged {
			if err := ValidateCredentialForBinding(credential, CredentialOptionQuery{
				TargetType: "windows",
				Purpose:    "host.desktop",
				Protocol:   "rdp",
			}); err != nil {
				return fmt.Errorf("桌面凭据不可用: %w", err)
			}
		}
	}

	return nil
}

func (uc *HostUseCase) validateHostManagementCredential(ctx context.Context, osType, protocol string, id, previousID uint) error {
	if id == 0 || id == previousID {
		return nil
	}
	credential, err := uc.credentialRepo.GetByID(ctx, id)
	if err != nil {
		return fmt.Errorf("%s 凭据不存在", strings.ToUpper(protocol))
	}
	if err := ValidateCredentialForBinding(credential, CredentialOptionQuery{
		TargetType: defaultString(osType, OSTypeLinux),
		Purpose:    "host.management",
		Protocol:   protocol,
	}); err != nil {
		return fmt.Errorf("%s 凭据不可用: %w", strings.ToUpper(protocol), err)
	}
	return nil
}

func (uc *HostUseCase) validateLegacyManagementCredential(ctx context.Context, host, previous *Host) error {
	mode := uc.effectiveManagementMode(host)
	managementCredentialID := uc.effectiveManagementCredentialID(host)
	if mode == ManagementModeWinRM && managementCredentialID == 0 {
		return fmt.Errorf("WinRM 管理方式需要选择 WinRM 凭证")
	}
	if managementCredentialID > 0 {
		credential, err := uc.credentialRepo.GetByID(ctx, managementCredentialID)
		if err != nil {
			return fmt.Errorf("管理凭证不存在")
		}

		expectedProtocol := ""
		switch mode {
		case ManagementModeSSH, ManagementModeWinRM:
			expectedProtocol = mode
		case ManagementModeAgent:
			if strings.EqualFold(host.OSType, OSTypeWindows) {
				if _, winRMID := host.WinRMSettings(); winRMID == managementCredentialID {
					expectedProtocol = ManagementModeWinRM
				} else if host.AllowsSSHAccess() && host.SSHCredentialID() == managementCredentialID {
					expectedProtocol = ManagementModeSSH
				}
			} else if host.AllowsSSHAccess() {
				expectedProtocol = ManagementModeSSH
			}
		}
		endpointChanged := previous != nil && (previous.IP != host.IP ||
			(previous.SSHUser != host.SSHUser && host.AllowsSSHAccess()) ||
			(previous.Port != host.Port && host.AllowsSSHAccess()) ||
			(previous.ManagementPort != host.ManagementPort && mode == ManagementModeWinRM))
		if previous != nil && strings.EqualFold(host.OSType, OSTypeWindows) && mode == ManagementModeAgent {
			currentPort, winRMID := host.WinRMSettings()
			previousPort, _ := previous.WinRMSettings()
			if winRMID == managementCredentialID && (previous.IP != host.IP || previousPort != currentPort) {
				expectedProtocol = ManagementModeWinRM
				endpointChanged = true
			}
		}

		targetType := "linux"
		if strings.EqualFold(host.OSType, OSTypeWindows) {
			targetType = "windows"
		}
		unchanged := previous != nil && !endpointChanged &&
			uc.effectiveManagementCredentialID(previous) == managementCredentialID &&
			uc.effectiveManagementMode(previous) == mode &&
			(strings.EqualFold(previous.OSType, host.OSType) || (previous.OSType == "" && host.OSType == OSTypeLinux))
		if !unchanged && expectedProtocol != "" {
			if err := ValidateCredentialForBinding(credential, CredentialOptionQuery{
				TargetType: targetType,
				Purpose:    "host.management",
				Protocol:   expectedProtocol,
			}); err != nil {
				return fmt.Errorf("管理凭据不可用: %w", err)
			}
		}
	}

	return nil
}

// Delete 删除主机
func (uc *HostUseCase) Delete(ctx context.Context, id uint) error {
	if err := uc.cleanupHostAgentArtifacts(ctx, id); err != nil {
		return err
	}
	return uc.hostRepo.Delete(ctx, id)
}

// GetByID 根据ID获取主机详情
func (uc *HostUseCase) GetByID(ctx context.Context, id uint) (*HostInfoVO, error) {
	host, err := uc.hostRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	vo := uc.toInfoVO(host)

	gateways, err := uc.siteGateway.selfGatewaysByHost(ctx, []uint{host.ID})
	if err != nil {
		return nil, err
	}
	if gateway, ok := gateways[host.ID]; ok {
		applySelfGatewayState(vo, gateway, time.Now())
	}

	// 加载分组信息
	if host.GroupID > 0 && uc.groupRepo != nil {
		group, err := uc.groupRepo.GetByID(ctx, host.GroupID)
		if err == nil && group != nil {
			vo.GroupName = group.Name
		}
	}
	uc.enrichTopologyVO(ctx, []*HostInfoVO{vo}, nil)

	// 加载凭证信息
	if vo.CredentialID > 0 {
		credential, err := uc.credentialRepo.GetByID(ctx, vo.CredentialID)
		if err == nil && credential != nil {
			vo.Credential = uc.toCredentialVO(credential)
		}
	}
	if host.ManagementCredentialID > 0 {
		credential, err := uc.credentialRepo.GetByID(ctx, host.ManagementCredentialID)
		if err == nil && credential != nil {
			vo.ManagementCredential = uc.toCredentialVO(credential)
		}
	}
	if host.DesktopCredentialID > 0 {
		credential, err := uc.credentialRepo.GetByID(ctx, host.DesktopCredentialID)
		if err == nil && credential != nil {
			vo.DesktopCredential = uc.toCredentialVO(credential)
		}
	}

	return vo, nil
}

// List 分页查询主机列表
func (uc *HostUseCase) List(ctx context.Context, query HostListQuery, groupID uint, onlyDirectGroup bool) ([]*HostInfoVO, int64, *HostMachineTypeFacets, error) {
	if groupID > 0 {
		groups, err := uc.groupRepo.GetAll(ctx)
		if err != nil {
			return nil, 0, nil, err
		}
		group := findAssetGroup(buildAssetGroupTree(groups), groupID)
		if group == nil {
			return []*HostInfoVO{}, 0, &HostMachineTypeFacets{}, nil
		}
		if onlyDirectGroup {
			query.GroupIDs = []uint{group.ID}
		} else {
			query.GroupIDs = collectAssetGroupIDs(nil, group)
		}
	}

	hosts, total, err := uc.hostRepo.List(ctx, query)
	if err != nil {
		return nil, 0, nil, err
	}
	facets, err := uc.hostRepo.MachineTypeFacets(ctx, query)
	if err != nil {
		return nil, 0, nil, err
	}

	ids := make([]uint, 0, len(hosts))
	for _, host := range hosts {
		ids = append(ids, host.ID)
	}
	gateways, err := uc.siteGateway.selfGatewaysByHost(ctx, ids)
	if err != nil {
		return nil, 0, nil, err
	}
	now := time.Now()

	var vos []*HostInfoVO
	for _, host := range hosts {
		vo := uc.toInfoVO(host)
		if gateway, ok := gateways[host.ID]; ok {
			applySelfGatewayState(vo, gateway, now)
		}

		// 加载分组信息
		if host.GroupID > 0 {
			group, err := uc.groupRepo.GetByID(ctx, host.GroupID)
			if err == nil && group != nil {
				vo.GroupName = group.Name
			}
		}

		// 加载凭证信息
		if vo.CredentialID > 0 {
			credential, err := uc.credentialRepo.GetByID(ctx, vo.CredentialID)
			if err == nil && credential != nil {
				vo.Credential = uc.toCredentialVO(credential)
			}
		}
		if host.ManagementCredentialID > 0 {
			credential, err := uc.credentialRepo.GetByID(ctx, host.ManagementCredentialID)
			if err == nil && credential != nil {
				vo.ManagementCredential = uc.toCredentialVO(credential)
			}
		}
		if host.DesktopCredentialID > 0 {
			credential, err := uc.credentialRepo.GetByID(ctx, host.DesktopCredentialID)
			if err == nil && credential != nil {
				vo.DesktopCredential = uc.toCredentialVO(credential)
			}
		}

		vos = append(vos, vo)
	}
	uc.enrichTopologyVO(ctx, vos, query.AccessibleHostIDs)

	return vos, total, facets, nil
}

type hostParentCountRepo interface {
	CountChildrenByParentHostIDs(ctx context.Context, parentIDs []uint, accessibleHostIDs []uint) (map[uint]int, error)
}

func (uc *HostUseCase) enrichTopologyVO(ctx context.Context, vos []*HostInfoVO, accessibleHostIDs []uint) {
	if len(vos) == 0 || uc.hostRepo == nil {
		return
	}
	var hypervisorIDs []uint
	parentCache := make(map[uint]*Host)
	groupCache := make(map[uint]string)
	for _, vo := range vos {
		if vo == nil {
			continue
		}
		if vo.HostRole == HostRoleHypervisor {
			hypervisorIDs = append(hypervisorIDs, vo.ID)
		}
		if vo.ParentHostID > 0 {
			parent, cached := parentCache[vo.ParentHostID]
			if !cached {
				parent, _ = uc.hostRepo.GetByID(ctx, vo.ParentHostID)
				parentCache[vo.ParentHostID] = parent
			}
			if parent != nil {
				vo.ParentHostName = parent.Name
				vo.ParentHostIP = parent.IP
				if parent.GroupID > 0 && uc.groupRepo != nil {
					gName, gCached := groupCache[parent.GroupID]
					if !gCached {
						if g, gErr := uc.groupRepo.GetByID(ctx, parent.GroupID); gErr == nil && g != nil {
							gName = g.Name
						}
						groupCache[parent.GroupID] = gName
					}
					vo.ParentGroupName = gName
				}
			}
		}
	}
	if len(hypervisorIDs) > 0 {
		if counter, ok := uc.hostRepo.(hostParentCountRepo); ok {
			if counts, err := counter.CountChildrenByParentHostIDs(ctx, hypervisorIDs, accessibleHostIDs); err == nil {
				for _, vo := range vos {
					if vo != nil && vo.HostRole == HostRoleHypervisor {
						vo.ChildGuestCount = counts[vo.ID]
					}
				}
			}
		}
	}
}

// ListResourceSummaries returns saved resource snapshots for the requested hosts.
func (uc *HostUseCase) ListResourceSummaries(ctx context.Context, hostIDs []uint) ([]*HostResourceSummaryVO, error) {
	ids := make([]uint, 0, len(hostIDs))
	seen := make(map[uint]struct{}, len(hostIDs))
	for _, id := range hostIDs {
		if id == 0 {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return []*HostResourceSummaryVO{}, nil
	}

	hosts, _, err := uc.hostRepo.List(ctx, HostListQuery{
		Page:              1,
		PageSize:          len(ids),
		AccessibleHostIDs: ids,
	})
	if err != nil {
		return nil, err
	}

	gateways, err := uc.siteGateway.selfGatewaysByHost(ctx, ids)
	if err != nil {
		return nil, err
	}
	now := time.Now()

	summaries := make([]*HostResourceSummaryVO, 0, len(hosts))
	for _, host := range hosts {
		if host == nil {
			continue
		}
		info := uc.toInfoVO(host)
		if gateway, ok := gateways[host.ID]; ok {
			applySelfGatewayState(info, gateway, now)
		}
		summaries = append(summaries, &HostResourceSummaryVO{
			SelfGateway:          info.SelfGateway,
			ManagementModeText:   info.ManagementModeText,
			ID:                   info.ID,
			PublicNetwork:        info.PublicNetwork,
			Status:               info.Status,
			StatusText:           info.StatusText,
			CollectStatus:        info.CollectStatus,
			CollectStatusText:    info.CollectStatusText,
			CollectError:         info.CollectError,
			CPUCores:             info.CPUCores,
			CPUUsage:             info.CPUUsage,
			MemoryTotal:          info.MemoryTotal,
			MemoryUsed:           info.MemoryUsed,
			MemoryUsage:          info.MemoryUsage,
			DiskTotal:            info.DiskTotal,
			DiskUsed:             info.DiskUsed,
			DiskUsage:            info.DiskUsage,
			LastCollectAt:        info.LastCollectAt,
			AgentLastHeartbeatAt: info.AgentLastHeartbeatAt,
			AgentLastReportAt:    info.AgentLastReportAt,
		})
	}
	return summaries, nil
}

// toInfoVO 转换为InfoVO
func (uc *HostUseCase) toInfoVO(host *Host) *HostInfoVO {
	status := host.Status
	managementMode := uc.effectiveManagementMode(host)
	collectStatus := host.CollectStatus
	collectError := host.CollectError
	if collectStatus == "" {
		collectStatus = DefaultCollectStatus(managementMode)
	}
	if managementMode == ManagementModeAgent {
		status, collectStatus, collectError = AgentRuntimeState(host)
	}

	statusText := "未知"
	if status == 1 {
		statusText = "在线"
	} else if status == 0 {
		statusText = "离线"
	}

	typeText := "自建主机"
	if host.Type == HostSourceTypeCloud {
		typeText = "云主机"
	}
	machineType := NormalizeHostMachineType(host.MachineType)
	machineTypeSource := NormalizeHostMachineTypeSource(host.MachineTypeSource)

	var cloudProviderText string
	if host.CloudProvider != "" {
		switch host.CloudProvider {
		case "aliyun":
			cloudProviderText = "阿里云"
		case "tencent":
			cloudProviderText = "腾讯云"
		case "aws":
			cloudProviderText = "AWS"
		case "huawei":
			cloudProviderText = "华为云"
		default:
			cloudProviderText = host.CloudProvider
		}
	}

	tags := SplitHostTags(host.Tags)

	var lastSeen string
	if host.LastSeen != nil {
		lastSeen = host.LastSeen.Format("2006-01-02 15:04:05")
	}
	var lastCollectAt string
	if host.LastCollectAt != nil {
		lastCollectAt = host.LastCollectAt.Format("2006-01-02 15:04:05")
	}
	var agentLastHeartbeatAt string
	if host.AgentLastHeartbeatAt != nil {
		agentLastHeartbeatAt = host.AgentLastHeartbeatAt.Format("2006-01-02 15:04:05")
	}
	var agentLastReportAt string
	if host.AgentLastReportAt != nil {
		agentLastReportAt = host.AgentLastReportAt.Format("2006-01-02 15:04:05")
	}
	var machineTypeDetectedAt string
	if host.MachineTypeDetectedAt != nil {
		machineTypeDetectedAt = host.MachineTypeDetectedAt.Format("2006-01-02 15:04:05")
	}
	winRMPort, winRMCredentialID := host.WinRMSettings()

	return &HostInfoVO{
		ID:                     host.ID,
		Name:                   host.Name,
		GroupID:                host.GroupID,
		Type:                   host.Type,
		TypeText:               typeText,
		MachineType:            machineType,
		MachineTypeText:        HostMachineTypeText(machineType),
		MachineTypeSource:      machineTypeSource,
		MachineTypeSourceText:  HostMachineTypeSourceText(machineTypeSource),
		MachineTypeLocked:      host.MachineTypeLocked,
		MachineTypeConfidence:  ClampMachineIdentityConfidence(host.MachineTypeConfidence),
		MachineTypeDetectedAt:  machineTypeDetectedAt,
		MachineTypeEvidence:    decodeMachineIdentityEvidence(host.MachineTypeEvidence),
		MachineTypeConflict:    host.MachineTypeConflict,
		MachineTypeConflictMsg: host.MachineTypeConflictMsg,
		VirtualizationVendor:   host.VirtualizationVendor,
		HostRole:               NormalizeHostRole(host.HostRole),
		HypervisorType:         host.HypervisorType,
		HypervisorTypeText:     func() string {
			if NormalizeHostRole(host.HostRole) == HostRoleHypervisor {
				return HypervisorTypeText(host.HypervisorType)
			}
			return ""
		}(),
		ParentHostID:           host.ParentHostID,
		CloudProvider:          host.CloudProvider,
		CloudProviderText:      cloudProviderText,
		CloudInstanceID:        host.CloudInstanceID,
		CloudAccountID:         host.CloudAccountID,
		OSType:                 host.OSType,
		SSHUser:                host.SSHUser,
		IP:                     host.IP,
		Port:                   host.Port,
		CredentialID:           host.SSHCredentialID(),
		ManagementMode:         managementMode,
		ManagementModeText:     ManagementModeText(managementMode),
		ManagementPort:         uc.effectiveManagementPort(host),
		ManagementCredentialID: uc.effectiveManagementCredentialID(host),
		CollectionMode:         managementMode,
		WinRMPort:              winRMPort,
		WinRMCredentialID:      winRMCredentialID,
		SSHAccessEnabled:       host.AllowsSSHAccess(),
		DesktopEnabled:         host.DesktopEnabled,
		DesktopProtocol:        host.DesktopProtocol,
		DesktopPort:            host.DesktopPort,
		DesktopCredentialID:    host.DesktopCredentialID,
		DesktopSecurity:        host.DesktopSecurity,
		DesktopIgnoreCert:      host.DesktopIgnoreCert,
		Tags:                   tags,
		Description:            host.Description,
		Status:                 status,
		StatusText:             statusText,
		LastSeen:               lastSeen,
		CollectStatus:          collectStatus,
		CollectStatusText:      CollectStatusText(collectStatus),
		CollectError:           collectError,
		LastCollectAt:          lastCollectAt,
		PrimaryPrivateIP:       host.PrimaryPrivateIP,
		PrimaryPublicIP:        host.PrimaryPublicIP,
		PublicNetwork:          hostNetworkView(host, time.Now()),
		AgentID:                host.AgentID,
		AgentSiteGatewayID:     host.AgentSiteGatewayID,
		AgentHeartbeatStatus:   agentHeartbeatGovernanceStatus(host.AgentLastHeartbeatAt, time.Now()),
		AgentVersion:           host.AgentVersion,
		AgentLastHeartbeatAt:   agentLastHeartbeatAt,
		AgentPort:              host.AgentPort,
		AgentLastReportAt:      agentLastReportAt,
		AgentLastError:         host.AgentLastError,
		OS:                     host.OS,
		Kernel:                 host.Kernel,
		Arch:                   host.Arch,
		CreateTime:             host.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdateTime:             host.UpdatedAt.Format("2006-01-02 15:04:05"),
		// 扩展信息
		CPUCores:    host.CPUCores,
		CPUUsage:    host.CPUUsage,
		MemoryTotal: host.MemoryTotal,
		MemoryUsed:  host.MemoryUsed,
		MemoryUsage: host.MemoryUsage,
		DiskTotal:   host.DiskTotal,
		DiskUsed:    host.DiskUsed,
		DiskUsage:   host.DiskUsage,
		Uptime:      host.Uptime,
		Hostname:    host.Hostname,
	}
}

// CollectHostInfo 采集主机信息
func (uc *HostUseCase) CollectHostInfo(ctx context.Context, hostID uint) error {
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return fmt.Errorf("获取主机信息失败: %w", err)
	}

	gateways, err := uc.siteGateway.selfGatewaysByHost(ctx, []uint{hostID})
	if err != nil {
		return err
	}
	if gateway, ok := gateways[hostID]; ok {
		return uc.siteGateway.collectSiteGatewaySelfHost(ctx, gateway, hostID)
	}

	mode := uc.effectiveManagementMode(host)
	if host.AgentSiteGatewayID != 0 {
		mode = ManagementModeAgent
	}
	if mode == ManagementModeNone {
		uc.persistCollectFailure(ctx, host, CollectStatusNotConfigured, fmt.Errorf("主机未配置采集通道"), -1)
		return fmt.Errorf("主机未配置采集通道")
	}

	hostCollector := uc.selectCollector(host)
	if host.AgentSiteGatewayID != 0 {
		hostCollector = &agentHostCollector{useCase: uc}
	}
	info, err := hostCollector.Collect(ctx, host)
	if err != nil {
		if host.AgentSiteGatewayID != 0 {
			return fmt.Errorf("通过站点网关采集失败: %w", err)
		}
		collectStatus, runtimeStatus := uc.inferCollectFailure(host, err)
		uc.persistCollectFailure(ctx, host, collectStatus, err, runtimeStatus)
		return fmt.Errorf("采集主机信息失败: %w", err)
	}

	applyCollectedHostInfo(host, info, time.Now())
	return uc.hostRepo.UpdateCollection(ctx, host, true)
}

func applyCollectedHostInfo(host *Host, info *collector.SystemInfo, now time.Time) {
	// 更新主机信息
	host.OS = info.OS
	host.Kernel = info.Kernel
	host.Arch = info.Arch
	// 使用Threads作为CPU核心数，因为这是总CPU数量
	host.CPUCores = info.CPU.Threads
	host.CPUUsage = info.CPU.Usage
	host.MemoryTotal = info.Memory.Total
	host.MemoryUsed = info.Memory.Used
	host.MemoryUsage = info.Memory.Usage
	host.Uptime = info.Uptime
	host.Hostname = info.Hostname

	// 计算磁盘总容量和使用量
	var diskTotal, diskUsed uint64
	if len(info.Disk) > 0 {
		for _, disk := range summarizeReportedDisks(info.Disk) {
			diskTotal += disk.Total
			diskUsed += disk.Used
		}
	}
	host.DiskTotal = diskTotal
	host.DiskUsed = diskUsed
	if diskTotal > 0 {
		host.DiskUsage = float64(diskUsed) / float64(diskTotal) * 100
	} else {
		host.DiskUsage = 0
	}

	// 保存CPU详细信息为JSON
	if cpuJSON, err := info.CPU.ToJSON(); err == nil {
		host.CPUInfo = cpuJSON
	}

	host.Status = 1
	host.LastSeen = &now
	host.LastCollectAt = &now
	host.CollectStatus = CollectStatusOnline
	host.CollectError = ""
}

// createSSHClient 创建SSH客户端
func (uc *HostUseCase) createSSHClient(host *Host, credential *Credential) (*sshclient.Client, error) {
	return uc.createSSHClientContext(context.Background(), host, credential)
}

func (uc *HostUseCase) createSSHClientContext(ctx context.Context, host *Host, credential *Credential) (*sshclient.Client, error) {
	var privateKey []byte

	// 检查凭证信息是否完整
	if credential.Type == "password" && credential.Password == "" {
		return nil, fmt.Errorf("凭证类型为密码认证，但未填写密码")
	}
	if credential.Type == "key" && credential.PrivateKey == "" {
		return nil, fmt.Errorf("凭证类型为密钥认证，但未填写私钥")
	}

	// 如果是密钥认证，需要解密私钥
	if credential.Type == "key" && credential.PrivateKey != "" {
		// 这里私钥是从数据库读取的加密数据，需要先解密
		// 但在credentialRepo中已经返回了解密后的数据
		// 实际上我们需要修改CredentialRepo的GetByID方法来返回解密后的数据
		// 或者在这里解密
		privateKey = []byte(credential.PrivateKey)
	}

	client, err := sshclient.NewClientContext(
		ctx,
		host.IP,
		host.Port,
		host.SSHUser,
		credential.Password,
		privateKey,
		credential.Passphrase,
	)
	if err != nil {
		return nil, fmt.Errorf("创建SSH客户端失败: %w", err)
	}

	return client, nil
}

func (uc *HostUseCase) inferCollectFailure(host *Host, err error) (string, int) {
	mode := uc.effectiveManagementMode(host)
	errMsg := err.Error()

	switch mode {
	case ManagementModeNone:
		return CollectStatusNotConfigured, -1
	case ManagementModeWinRM:
		if uc.effectiveManagementCredentialID(host) == 0 || strings.Contains(errMsg, "未配置 WinRM 凭证") || strings.Contains(errMsg, "WinRM 凭证未配置") || strings.Contains(errMsg, "当前管理方式需要 WinRM 凭证") {
			return CollectStatusNotConfigured, -1
		}
		if strings.Contains(errMsg, "创建WinRM连接失败") || strings.Contains(errMsg, "WinRM连接测试失败") || strings.Contains(errMsg, "WinRM执行失败") {
			return CollectStatusOffline, 0
		}
		return CollectStatusUnknown, -1
	case ManagementModeAgent:
		if strings.Contains(errMsg, "Agent 未注册") || strings.Contains(errMsg, "尚未上报") {
			return CollectStatusNotConfigured, -1
		}
		if strings.Contains(errMsg, "Agent 心跳超时") || strings.Contains(errMsg, "连接 Agent 实时采集接口失败") {
			return CollectStatusOffline, 0
		}
		return CollectStatusUnknown, -1
	default:
		if strings.Contains(errMsg, "未配置 SSH 凭证") || strings.Contains(errMsg, "未配置 SSH 用户名") {
			return CollectStatusNotConfigured, -1
		}
		if strings.Contains(errMsg, "创建SSH连接失败") || strings.Contains(errMsg, "连接测试失败") {
			return CollectStatusOffline, 0
		}
		return CollectStatusUnknown, -1
	}
}

func (uc *HostUseCase) persistCollectFailure(ctx context.Context, host *Host, collectStatus string, err error, runtimeStatus int) {
	now := time.Now()
	host.CollectStatus = collectStatus
	host.CollectError = err.Error()
	host.LastCollectAt = &now
	host.Status = runtimeStatus
	_ = uc.hostRepo.UpdateCollection(ctx, host, false)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// TestConnection 测试主机连接
func (uc *HostUseCase) TestConnection(ctx context.Context, hostID uint) error {
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return fmt.Errorf("获取主机信息失败: %w", err)
	}

	mode := uc.effectiveManagementMode(host)
	if mode == ManagementModeNone {
		return fmt.Errorf("主机未配置采集通道")
	}

	return uc.selectCollector(host).Test(ctx, host)
}

// BatchCollectHostInfo 批量采集主机信息
func (uc *HostUseCase) BatchCollectHostInfo(ctx context.Context, hostIDs []uint) error {
	for _, hostID := range hostIDs {
		// 采集失败时继续处理其他主机
		_ = uc.CollectHostInfo(ctx, hostID)
	}
	return nil
}

// BatchDelete 批量删除主机
func (uc *HostUseCase) BatchDelete(ctx context.Context, hostIDs []uint) error {
	for _, hostID := range hostIDs {
		if err := uc.Delete(ctx, hostID); err != nil {
			return fmt.Errorf("删除主机 %d 失败: %w", hostID, err)
		}
	}
	return nil
}

type hostGroupBatchRepo interface {
	BatchUpdateGroupID(ctx context.Context, hostIDs []uint, groupID uint) error
}

// BatchMoveGroup 批量移动主机所属分组（groupID == 0 表示移至未分组）
func (uc *HostUseCase) BatchMoveGroup(ctx context.Context, hostIDs []uint, groupID uint) error {
	unique := make([]uint, 0, len(hostIDs))
	seen := make(map[uint]bool, len(hostIDs))
	for _, id := range hostIDs {
		if id > 0 && !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	if len(unique) == 0 {
		return errors.New("请选择至少一台主机")
	}
	if groupID > 0 && uc.groupRepo != nil {
		if _, err := uc.groupRepo.GetByID(ctx, groupID); err != nil {
			return errors.New("目标分组不存在")
		}
	}
	for _, id := range unique {
		if _, err := uc.hostRepo.GetByID(ctx, id); err != nil {
			return fmt.Errorf("主机 %d 不存在", id)
		}
	}
	if batchRepo, ok := uc.hostRepo.(hostGroupBatchRepo); ok {
		return batchRepo.BatchUpdateGroupID(ctx, unique, groupID)
	}
	for _, id := range unique {
		target := &Host{GroupID: groupID}
		target.ID = id
		if err := uc.hostRepo.UpdateFields(ctx, target, "GroupID"); err != nil {
			return err
		}
	}
	return nil
}

func (uc *HostUseCase) cleanupHostAgentArtifacts(ctx context.Context, hostID uint) error {
	if hostID == 0 {
		return nil
	}
	if uc.agentRepo != nil {
		if err := uc.agentRepo.DeleteByHostID(ctx, hostID); err != nil {
			return fmt.Errorf("清理 Agent 记录失败: %w", err)
		}
	}
	if uc.inventoryRepo != nil {
		if err := uc.inventoryRepo.DeleteByHostID(ctx, hostID); err != nil {
			return fmt.Errorf("清理 Agent 库存失败: %w", err)
		}
	}
	if err := removePrometheusTargetFile(uc.promCfg, hostID); err != nil {
		return fmt.Errorf("清理 Prometheus 目标失败: %w", err)
	}
	return nil
}

// toCredentialVO 转换为CredentialVO
func (uc *HostUseCase) toCredentialVO(credential *Credential) *CredentialVO {
	return credentialToVO(credential, nil, nil)
}

// GetCredentialRepo 获取凭证Repo（用于终端功能）
func (uc *HostUseCase) GetCredentialRepo() CredentialRepo {
	return uc.credentialRepo
}

// GetByIDDecrypted 仅供后端连接执行器使用，严禁将结果直接返回 HTTP 客户端。
func (uc *CredentialUseCase) GetByIDDecrypted(ctx context.Context, id uint) (*Credential, error) {
	credential, err := uc.repo.GetByIDDecrypted(ctx, id)
	if err != nil {
		return nil, err
	}

	return credential, nil
}

type CredentialInUseError struct {
	Bindings []*CredentialBinding
}

func (e *CredentialInUseError) Error() string {
	return fmt.Sprintf("凭据正在被 %d 个资源绑定，请先解除绑定", len(e.Bindings))
}

type CredentialVerificationResult struct {
	Status     string `json:"status"`
	Message    string `json:"message"`
	VerifiedAt string `json:"verifiedAt"`
}

// CredentialUseCase 凭证用例
type CredentialUseCase struct {
	repo     CredentialRepo
	hostRepo HostRepo
}

func NewCredentialUseCase(repo CredentialRepo, hostRepo HostRepo) *CredentialUseCase {
	return &CredentialUseCase{
		repo:     repo,
		hostRepo: hostRepo,
	}
}

// Create 创建凭证，返回值永远不包含明文或密文秘密。
func (uc *CredentialUseCase) Create(ctx context.Context, req *CredentialRequest) (*CredentialVO, error) {
	credential := req.ToModel()
	if err := validateCredentialShape(credential); err != nil {
		return nil, err
	}
	if err := uc.repo.Create(ctx, credential); err != nil {
		return nil, err
	}
	uc.recordAudit(ctx, credential.ID, "create", "success", req.OperatorID, req.OperatorName, req.ClientIP, "创建凭据")
	return credentialToVO(credential, &CredentialUsageSummary{}, nil), nil
}

// Update 更新凭证
func (uc *CredentialUseCase) Update(ctx context.Context, req *CredentialRequest) error {
	if req.Password != "" || req.PrivateKey != "" || req.Passphrase != "" || req.ClearPassword || req.ClearPrivateKey || req.ClearPassphrase {
		return fmt.Errorf("秘密更新请使用独立轮换接口")
	}
	credential, err := uc.repo.GetByID(ctx, req.ID)
	if err != nil {
		return fmt.Errorf("凭证不存在")
	}

	credential.Name = strings.TrimSpace(req.Name)
	if req.Protocol != "" {
		credential.Protocol = strings.ToLower(strings.TrimSpace(req.Protocol))
	}
	if req.Type != "" {
		credential.Type = strings.ToLower(strings.TrimSpace(req.Type))
	}
	if req.Category != "" {
		credential.Category = strings.ToLower(strings.TrimSpace(req.Category))
	}
	if req.TargetType != "" {
		credential.TargetType = strings.ToLower(strings.TrimSpace(req.TargetType))
	}
	if req.AuthMethod != "" {
		credential.AuthMethod = strings.ToLower(strings.TrimSpace(req.AuthMethod))
	}
	if req.Status != "" {
		credential.Status = strings.ToLower(strings.TrimSpace(req.Status))
	}
	credential.Username = strings.TrimSpace(req.Username)
	credential.Domain = strings.TrimSpace(req.Domain)
	credential.Owner = strings.TrimSpace(req.Owner)
	credential.Environment = strings.TrimSpace(req.Environment)
	credential.Tags = strings.TrimSpace(req.Tags)
	credential.ExpiresAt = req.ExpiresAt
	credential.Description = strings.TrimSpace(req.Description)
	NormalizeCredentialMetadata(credential)

	if err := validateCredentialShape(credential); err != nil {
		return err
	}
	if err := uc.repo.Update(ctx, credential); err != nil {
		return err
	}
	uc.recordAudit(ctx, credential.ID, "update", "success", req.OperatorID, req.OperatorName, req.ClientIP, "更新凭据元数据")
	return nil
}

func (uc *CredentialUseCase) Rotate(ctx context.Context, id uint, req *CredentialRotateRequest) (*CredentialVO, error) {
	if req == nil || (req.Password == "" && req.PrivateKey == "" && req.Passphrase == "" && !req.ClearPassword && !req.ClearPrivateKey && !req.ClearPassphrase) {
		return nil, fmt.Errorf("请至少提供一项要更新或清除的秘密")
	}
	credential, err := uc.repo.GetByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("凭据不存在")
	}
	if req.Password != "" || req.ClearPassword {
		credential.Password = req.Password
		credential.PasswordChanged = true
	}
	if req.PrivateKey != "" || req.ClearPrivateKey {
		credential.PrivateKey = req.PrivateKey
		credential.PrivateKeyChanged = true
	}
	if req.Passphrase != "" || req.ClearPassphrase {
		credential.Passphrase = req.Passphrase
		credential.PassphraseChanged = true
	}
	credential.SecretChangedBy = req.OperatorID
	if err := uc.repo.Update(ctx, credential); err != nil {
		uc.recordAudit(ctx, id, "rotate", "failed", req.OperatorID, req.OperatorName, req.ClientIP, "凭据秘密轮换失败")
		return nil, err
	}
	uc.recordAudit(ctx, id, "rotate", "success", req.OperatorID, req.OperatorName, req.ClientIP, "凭据秘密已替换")
	updated, err := uc.GetDetail(ctx, id)
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// Delete 删除凭证
func (uc *CredentialUseCase) Delete(ctx context.Context, id, operatorID uint, operatorName, clientIP string) error {
	bindings, err := uc.repo.ListBindings(ctx, id)
	if err != nil {
		return err
	}
	if len(bindings) > 0 {
		uc.recordAudit(ctx, id, "delete", "denied", operatorID, operatorName, clientIP, "凭据存在资源绑定")
		return &CredentialInUseError{Bindings: bindings}
	}
	if err := uc.repo.Delete(ctx, id); err != nil {
		var inUse *CredentialInUseError
		if errors.As(err, &inUse) {
			uc.recordAudit(ctx, id, "delete", "denied", operatorID, operatorName, clientIP, "凭据存在资源绑定")
			return err
		}
		uc.recordAudit(ctx, id, "delete", "failed", operatorID, operatorName, clientIP, "删除凭据失败")
		return err
	}
	uc.recordAudit(ctx, id, "delete", "success", operatorID, operatorName, clientIP, "删除凭据")
	return nil
}

// GetByID 根据ID获取凭证
func (uc *CredentialUseCase) GetByID(ctx context.Context, id uint) (*Credential, error) {
	return uc.repo.GetByID(ctx, id)
}

func (uc *CredentialUseCase) GetDetail(ctx context.Context, id uint) (*CredentialVO, error) {
	credential, err := uc.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	bindings, err := uc.repo.ListBindings(ctx, id)
	if err != nil {
		return nil, err
	}
	summaries, err := uc.repo.GetUsageSummaries(ctx, []uint{id})
	if err != nil {
		return nil, err
	}
	versions, err := uc.repo.ListSecretVersions(ctx, id)
	if err != nil {
		return nil, err
	}
	audits, err := uc.repo.ListAuditEvents(ctx, id, 50)
	if err != nil {
		return nil, err
	}
	vo := credentialToVO(credential, summaries[id], bindings)
	vo.Versions = credentialSecretVersionsToVO(versions)
	vo.Audits = credentialAuditEventsToVO(audits)
	return vo, nil
}

func (uc *CredentialUseCase) GetBindings(ctx context.Context, id uint) ([]*CredentialBinding, error) {
	if _, err := uc.repo.GetByID(ctx, id); err != nil {
		return nil, err
	}
	return uc.repo.ListBindings(ctx, id)
}

// ValidateForBinding 是所有资源模块写入 credential_id 前的统一服务端校验。
// 旧资源在未改变凭据或用途时可由调用方跳过此方法以平滑升级；新绑定和换绑
// 必须调用。这里不解密秘密，也不发起外部网络连接。
func (uc *CredentialUseCase) ValidateForBinding(ctx context.Context, id uint, query CredentialOptionQuery) error {
	if id == 0 {
		return nil
	}
	credential, err := uc.repo.GetByID(ctx, id)
	if err != nil {
		return fmt.Errorf("凭据不存在")
	}
	return ValidateCredentialForBinding(credential, query)
}

// ValidateCredentialForBinding 校验凭据的运行状态、有效期和目标用途兼容性。
func ValidateCredentialForBinding(credential *Credential, query CredentialOptionQuery) error {
	if credential == nil {
		return fmt.Errorf("凭据不存在")
	}
	NormalizeCredentialMetadata(credential)
	if credential.Status != CredentialStatusEnabled {
		return fmt.Errorf("凭据已停用")
	}
	if credential.ExpiresAt != nil && !credential.ExpiresAt.After(time.Now()) {
		return fmt.Errorf("凭据已过期")
	}
	if !IsCredentialCompatible(credential, query) {
		return fmt.Errorf("凭据与目标类型或用途不兼容")
	}
	return nil
}

// List 分页查询凭证列表
func (uc *CredentialUseCase) List(ctx context.Context, query CredentialListQuery) ([]*CredentialVO, int64, error) {
	credentials, total, err := uc.repo.List(ctx, query)
	if err != nil {
		return nil, 0, err
	}
	ids := make([]uint, 0, len(credentials))
	for _, cred := range credentials {
		ids = append(ids, cred.ID)
	}
	summaries, err := uc.repo.GetUsageSummaries(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	vos := make([]*CredentialVO, 0, len(credentials))
	for _, cred := range credentials {
		vos = append(vos, credentialToVO(cred, summaries[cred.ID], nil))
	}

	return vos, total, nil
}

// GetAll 获取所有凭证（用于下拉选择）
func (uc *CredentialUseCase) GetAll(ctx context.Context) ([]*CredentialVO, error) {
	credentials, err := uc.repo.GetAll(ctx)
	if err != nil {
		return nil, err
	}

	vos := make([]*CredentialVO, 0, len(credentials))
	for _, cred := range credentials {
		vos = append(vos, credentialToVO(cred, nil, nil))
	}

	return vos, nil
}

func (uc *CredentialUseCase) Options(ctx context.Context, query CredentialOptionQuery) ([]*CredentialVO, error) {
	if strings.TrimSpace(query.TargetType) == "" && strings.TrimSpace(query.Purpose) == "" && strings.TrimSpace(query.Protocol) == "" {
		return nil, fmt.Errorf("凭据选项查询必须指定 targetType、purpose 或 protocol")
	}
	credentials, err := uc.repo.GetAll(ctx)
	if err != nil {
		return nil, err
	}
	keyword := strings.ToLower(strings.TrimSpace(query.Keyword))
	options := make([]*CredentialVO, 0)
	for _, credential := range credentials {
		if credential.Status != CredentialStatusEnabled || (credential.ExpiresAt != nil && credential.ExpiresAt.Before(time.Now())) {
			continue
		}
		if keyword != "" && !strings.Contains(strings.ToLower(credential.Name+" "+credential.Username+" "+credential.Tags), keyword) {
			continue
		}
		if !IsCredentialCompatible(credential, query) {
			continue
		}
		options = append(options, credentialToVO(credential, nil, nil))
	}
	return options, nil
}

func IsCredentialCompatible(credential *Credential, query CredentialOptionQuery) bool {
	if credential == nil {
		return false
	}
	NormalizeCredentialMetadata(credential)
	targetType := strings.ToLower(strings.TrimSpace(query.TargetType))
	purpose := strings.ToLower(strings.TrimSpace(query.Purpose))
	protocol := strings.ToLower(strings.TrimSpace(query.Protocol))
	targetType = canonicalCredentialTargetType(targetType)
	credentialTargetType := canonicalCredentialTargetType(credential.TargetType)
	if targetType == "" && purpose == "" && protocol == "" {
		return true
	}
	if purpose == NetworkDeviceCredentialPurpose {
		switch credentialTargetType {
		case "generic", "http", "snmp":
			return (targetType == "" || targetType == credentialTargetType || credentialTargetType == "generic") &&
				(protocol == "" || protocol == credential.Protocol)
		default:
			return false
		}
	}
	if purpose == NetworkDeviceSNMPPurpose {
		return credentialTargetType == "snmp" &&
			(credential.AuthMethod == "snmp_v3" || credential.AuthMethod == "snmp_community")
	}
	if purpose == NetworkDeviceVPNPurpose {
		return (credentialTargetType == "generic" || credentialTargetType == "linux") &&
			credential.Protocol == "ssh" && credential.AuthMethod == "password"
	}
	// 旧绑定由各资源更新路径在 ID 未变化时保留；这里仅决定能否创建新绑定。
	// 未分类凭据不得进入数据库、中间件或平台选择器，避免把历史 SSH 密码
	// 发送到错误的远端服务。主机用途仍可按明确协议兼容，便于逐步归类。
	if credential.Category == CredentialCategoryLegacy && credential.TargetType == CredentialCategoryLegacy {
		if strings.HasPrefix(purpose, "host.") || purpose == "runner.execution" {
			if protocol == "" {
				if purpose == "host.desktop" {
					protocol = "rdp"
				} else {
					protocol = "ssh"
				}
			}
			return credential.Protocol == protocol
		}
		return false
	}

	if strings.HasPrefix(purpose, "host.") || protocol != "" {
		if protocol == "" {
			if purpose == "host.desktop" {
				protocol = "rdp"
			} else if targetType == "windows" {
				protocol = "winrm"
			} else {
				protocol = "ssh"
			}
		}
		if credential.Protocol != protocol {
			return false
		}
		if credential.Category == CredentialCategoryLegacy {
			return true
		}
		if credential.Category != CredentialCategoryHost {
			return false
		}
		return credentialTargetType == targetType || credentialTargetType == "generic" || targetType == ""
	}

	compatibleTarget := credentialTargetType == targetType || credentialTargetType == "generic" || targetType == ""
	switch {
	case purpose == "database.connection" || isDatabaseTargetType(targetType):
		if credential.Category != CredentialCategoryDatabase {
			return false
		}
		if sameDatabaseCredentialFamily(credentialTargetType, targetType) {
			return true
		}
		return compatibleTarget
	case isMiddlewareTargetType(targetType):
		return credential.Category == CredentialCategoryMiddleware && compatibleTarget
	case strings.HasPrefix(purpose, "kubernetes.") || targetType == "kubernetes":
		return credential.Category == CredentialCategoryPlatform && compatibleTarget
	case purpose == "runner.execution":
		return credential.Category == CredentialCategoryHost && credential.Protocol == "ssh"
	default:
		return compatibleTarget
	}
}

func (uc *CredentialUseCase) Verify(ctx context.Context, id uint, operatorID uint, operatorName, clientIP string) (*CredentialVerificationResult, error) {
	now := time.Now()
	metadata, err := uc.repo.GetByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("凭据不存在")
	}
	if metadata.Status != CredentialStatusEnabled {
		uc.recordAudit(ctx, id, "test", "denied", operatorID, operatorName, clientIP, "凭据已停用，未执行密文完整性验证")
		return &CredentialVerificationResult{Status: CredentialVerifyFailed, Message: "凭据已停用，未执行密文完整性验证", VerifiedAt: now.Format(time.RFC3339)}, nil
	}
	if metadata.ExpiresAt != nil && !metadata.ExpiresAt.After(now) {
		_ = uc.repo.UpdateVerification(ctx, id, now, CredentialVerifyExpired)
		uc.recordAudit(ctx, id, "test", "failed", operatorID, operatorName, clientIP, "凭据已过期，未执行密文完整性验证")
		return &CredentialVerificationResult{Status: CredentialVerifyExpired, Message: "凭据已过期，未执行密文完整性验证", VerifiedAt: now.Format(time.RFC3339)}, nil
	}
	credential, err := uc.repo.GetByIDDecrypted(ctx, id)
	if err != nil {
		_ = uc.repo.UpdateVerification(ctx, id, now, CredentialVerifyFailed)
		uc.recordAudit(ctx, id, "test", "failed", operatorID, operatorName, clientIP, "凭据密文完整性验证失败")
		return &CredentialVerificationResult{Status: CredentialVerifyFailed, Message: "凭据密文无法解密", VerifiedAt: now.Format(time.RFC3339)}, nil
	}
	status, message := CredentialVerifyHealthy, "凭据结构和密文完整性验证通过"
	if credential.ExpiresAt != nil && credential.ExpiresAt.Before(now) {
		status, message = CredentialVerifyExpired, "凭据已过期"
	} else if !credentialHasExpectedSecret(credential) {
		status, message = CredentialVerifyFailed, "凭据缺少当前认证方式所需的秘密"
	}
	if err := uc.repo.UpdateVerification(ctx, id, now, status); err != nil {
		return nil, err
	}
	result := "success"
	if status != CredentialVerifyHealthy {
		result = "failed"
	}
	uc.recordAudit(ctx, id, "test", result, operatorID, operatorName, clientIP, message)
	return &CredentialVerificationResult{Status: status, Message: message, VerifiedAt: now.Format(time.RFC3339)}, nil
}

func credentialToVO(credential *Credential, summary *CredentialUsageSummary, bindings []*CredentialBinding) *CredentialVO {
	if credential == nil {
		return nil
	}
	NormalizeCredentialMetadata(credential)
	typeText := "密码"
	if credential.Type == "key" || credential.AuthMethod == CredentialAuthSSHKey {
		typeText = "SSH 私钥"
	}
	if summary == nil {
		summary = &CredentialUsageSummary{}
	}
	verifyStatus := credential.VerifyStatus
	if credential.ExpiresAt != nil && credential.ExpiresAt.Before(time.Now()) {
		verifyStatus = CredentialVerifyExpired
	}
	vo := &CredentialVO{
		ID:            credential.ID,
		Name:          credential.Name,
		Protocol:      credential.Protocol,
		Type:          credential.Type,
		TypeText:      typeText,
		Category:      credential.Category,
		TargetType:    credential.TargetType,
		AuthMethod:    credential.AuthMethod,
		Status:        credential.Status,
		Username:      credential.Username,
		Domain:        credential.Domain,
		Owner:         credential.Owner,
		Environment:   credential.Environment,
		Tags:          credential.Tags,
		VerifyStatus:  verifyStatus,
		Description:   credential.Description,
		CreateTime:    credential.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdateTime:    credential.UpdatedAt.Format("2006-01-02 15:04:05"),
		HasPassword:   credential.Password != "",
		HasPrivateKey: credential.PrivateKey != "",
		HasPassphrase: credential.Passphrase != "",
		HostCount:     summary.Hosts,
		TotalUsage:    summary.Total,
		UsageSummary:  summary,
		Bindings:      bindings,
	}
	vo.SecretConfigured = vo.HasPassword || vo.HasPrivateKey || (credential.AuthMethod == "snmp_v3" && credential.Username != "")
	if credential.ExpiresAt != nil {
		vo.ExpiresAt = credential.ExpiresAt.Format(time.RFC3339)
	}
	if credential.LastVerifiedAt != nil {
		vo.LastVerifiedAt = credential.LastVerifiedAt.Format(time.RFC3339)
	}
	return vo
}

func credentialSecretVersionsToVO(items []*CredentialSecretVersion) []*CredentialSecretVersionVO {
	result := make([]*CredentialSecretVersionVO, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		vo := &CredentialSecretVersionVO{
			ID:        item.ID,
			Version:   item.Version,
			KeyID:     item.KeyID,
			State:     item.State,
			CreatedAt: item.CreatedAt.Format("2006-01-02 15:04:05"),
			CreatedBy: item.CreatedBy,
		}
		if item.ActivatedAt != nil {
			vo.ActivatedAt = item.ActivatedAt.Format(time.RFC3339)
		}
		if item.RevokedAt != nil {
			vo.RevokedAt = item.RevokedAt.Format(time.RFC3339)
		}
		result = append(result, vo)
	}
	return result
}

func credentialAuditEventsToVO(items []*CredentialAuditEvent) []*CredentialAuditEventVO {
	result := make([]*CredentialAuditEventVO, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		result = append(result, &CredentialAuditEventVO{
			ID:           item.ID,
			Action:       item.Action,
			Result:       item.Result,
			OperatorID:   item.OperatorID,
			OperatorName: item.OperatorName,
			ClientIP:     item.ClientIP,
			Message:      item.Message,
			CreatedAt:    item.CreatedAt.Format("2006-01-02 15:04:05"),
		})
	}
	return result
}

func validateCredentialShape(credential *Credential) error {
	if credential == nil || strings.TrimSpace(credential.Name) == "" {
		return fmt.Errorf("凭据名称不能为空")
	}
	NormalizeCredentialMetadata(credential)
	if (credential.Protocol == "rdp" || credential.Protocol == "winrm") && credential.Type != "password" {
		return fmt.Errorf("%s 凭据仅支持密码认证", strings.ToUpper(credential.Protocol))
	}
	return nil
}

func credentialHasExpectedSecret(credential *Credential) bool {
	switch credential.AuthMethod {
	case "snmp_v3":
		return credential.Username != ""
	case CredentialAuthSSHKey, CredentialAuthBearer, CredentialAuthX509:
		return credential.PrivateKey != ""
	default:
		return credential.Password != "" || (credential.AuthMethod == CredentialAuthLegacy && credential.PrivateKey != "")
	}
}

func isDatabaseTargetType(value string) bool {
	switch value {
	case "mysql", "mariadb", "tidb", "oceanbase",
		"postgresql", "opengauss", "kingbase",
		"dameng", "sqlserver", "clickhouse", "oracle",
		"redis", "mongodb", "elasticsearch", "opensearch":
		return true
	default:
		return false
	}
}

func canonicalCredentialTargetType(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "postgres", "pgsql":
		return "postgresql"
	case "mongo":
		return "mongodb"
	default:
		return strings.ToLower(strings.TrimSpace(value))
	}
}

func sameDatabaseCredentialFamily(left, right string) bool {
	if left == "" || right == "" {
		return false
	}
	if left == right {
		return true
	}
	families := [][]string{
		{"mysql", "mariadb", "tidb", "oceanbase"},
		{"postgresql", "opengauss", "kingbase"},
		{"elasticsearch", "opensearch"},
	}
	for _, family := range families {
		leftMatch, rightMatch := false, false
		for _, member := range family {
			leftMatch = leftMatch || left == member
			rightMatch = rightMatch || right == member
		}
		if leftMatch && rightMatch {
			return true
		}
	}
	return false
}

func isMiddlewareTargetType(value string) bool {
	switch value {
	case "kafka", "rabbitmq", "activemq", "pulsar", "rocketmq":
		return true
	default:
		return false
	}
}

func (uc *CredentialUseCase) recordAudit(ctx context.Context, credentialID uint, action, result string, operatorID uint, operatorName, clientIP, message string) {
	_ = uc.repo.CreateAuditEvent(ctx, &CredentialAuditEvent{
		CredentialID: credentialID,
		Action:       action,
		Result:       result,
		OperatorID:   operatorID,
		OperatorName: strings.TrimSpace(operatorName),
		ClientIP:     strings.TrimSpace(clientIP),
		Message:      message,
	})
}

// CloudAccountUseCase 云平台账号用例
type CloudAccountUseCase struct {
	repo CloudAccountRepo
}

func NewCloudAccountUseCase(repo CloudAccountRepo) *CloudAccountUseCase {
	return &CloudAccountUseCase{repo: repo}
}

// Create 创建云平台账号
func (uc *CloudAccountUseCase) Create(ctx context.Context, req *CloudAccountRequest) (*CloudAccount, error) {
	// 创建时必须提供 AccessKey 和 SecretKey
	if req.AccessKey == "" {
		return nil, fmt.Errorf("AccessKey 不能为空")
	}
	if req.SecretKey == "" {
		return nil, fmt.Errorf("SecretKey 不能为空")
	}

	account := req.ToModel()

	if err := uc.repo.Create(ctx, account); err != nil {
		return nil, err
	}

	return account, nil
}

// Update 更新云平台账号
func (uc *CloudAccountUseCase) Update(ctx context.Context, req *CloudAccountRequest) error {
	account, err := uc.repo.GetByID(ctx, req.ID)
	if err != nil {
		return fmt.Errorf("云平台账号不存在")
	}

	account.Name = req.Name
	account.Provider = req.Provider
	// 只有提供了新的值才更新 AccessKey 和 SecretKey
	if req.AccessKey != "" {
		account.AccessKey = req.AccessKey
	}
	if req.SecretKey != "" {
		account.SecretKey = req.SecretKey
	}
	account.Region = req.Region
	account.Description = req.Description
	account.Status = req.Status

	return uc.repo.Update(ctx, account)
}

// Delete 删除云平台账号
func (uc *CloudAccountUseCase) Delete(ctx context.Context, id uint) error {
	return uc.repo.Delete(ctx, id)
}

// GetByID 根据ID获取云平台账号
func (uc *CloudAccountUseCase) GetByID(ctx context.Context, id uint) (*CloudAccount, error) {
	return uc.repo.GetByID(ctx, id)
}

// List 分页查询云平台账号列表
func (uc *CloudAccountUseCase) List(ctx context.Context, page, pageSize int) ([]*CloudAccountVO, int64, error) {
	accounts, total, err := uc.repo.List(ctx, page, pageSize)
	if err != nil {
		return nil, 0, err
	}

	var vos []*CloudAccountVO
	for _, acc := range accounts {
		vo := uc.toVO(acc)
		vos = append(vos, vo)
	}

	return vos, total, nil
}

// GetAll 获取所有启用的云平台账号
func (uc *CloudAccountUseCase) GetAll(ctx context.Context) ([]*CloudAccountVO, error) {
	accounts, err := uc.repo.GetAll(ctx)
	if err != nil {
		return nil, err
	}

	var vos []*CloudAccountVO
	for _, acc := range accounts {
		vo := uc.toVO(acc)
		vos = append(vos, vo)
	}

	return vos, nil
}

// GetRegions 获取云平台的区域列表
func (uc *CloudAccountUseCase) GetRegions(ctx context.Context, accountID uint) ([]*CloudRegionVO, error) {
	account, err := uc.repo.GetByID(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("云平台账号不存在")
	}

	// 根据不同的云厂商调用不同的SDK获取区域列表
	var regions []CloudRegion

	switch account.Provider {
	case "aliyun":
		regions, err = uc.listAliyunRegions(account)
	case "tencent":
		regions, err = uc.listTencentRegions(account)
	case "aws":
		regions, err = uc.listAWSRegions(account)
	case "jdcloud":
		regions, err = uc.listJDCloudRegions(account)
	default:
		return nil, fmt.Errorf("暂不支持该云平台")
	}

	if err != nil {
		return nil, fmt.Errorf("获取区域列表失败: %w", err)
	}

	// 转换为VO
	var vos []*CloudRegionVO
	for _, region := range regions {
		vos = append(vos, &CloudRegionVO{
			Value: region.Value,
			Label: region.Label,
		})
	}

	return vos, nil
}

// GetInstances 获取云平台的实例列表
func (uc *CloudAccountUseCase) GetInstances(ctx context.Context, accountID uint, region string) ([]*CloudInstanceVO, error) {
	account, err := uc.repo.GetByID(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("云平台账号不存在")
	}

	// 根据不同的云厂商调用不同的SDK获取实例列表
	var instances []CloudInstance

	switch account.Provider {
	case "aliyun":
		instances, err = uc.listAliyunInstances(account, region)
	case "tencent":
		instances, err = uc.listTencentInstances(account, region)
	case "aws":
		instances, err = uc.listAWSInstances(account, region)
	default:
		return nil, fmt.Errorf("暂不支持该云平台")
	}

	if err != nil {
		return nil, fmt.Errorf("获取云主机列表失败: %w", err)
	}

	// 转换为VO
	var vos []*CloudInstanceVO
	for _, inst := range instances {
		vos = append(vos, &CloudInstanceVO{
			InstanceID:   inst.InstanceID,
			Name:         inst.Name,
			InstanceType: inst.InstanceType,
			PublicIP:     inst.PublicIP,
			PrivateIP:    inst.PrivateIP,
			OS:           inst.OS,
			Status:       inst.Status,
		})
	}

	return vos, nil
}

// toVO 转换为VO
func (uc *CloudAccountUseCase) toVO(account *CloudAccount) *CloudAccountVO {
	providerText := account.Provider
	switch account.Provider {
	case "aliyun":
		providerText = "阿里云"
	case "tencent":
		providerText = "腾讯云"
	case "aws":
		providerText = "AWS"
	case "huawei":
		providerText = "华为云"
	case "jdcloud":
		providerText = "京东云"
	}

	return &CloudAccountVO{
		ID:           account.ID,
		Name:         account.Name,
		Provider:     account.Provider,
		ProviderText: providerText,
		Region:       account.Region,
		Description:  account.Description,
		Status:       account.Status,
		CreateTime:   account.CreatedAt.Format("2006-01-02 15:04:05"),
	}
}

// ImportFromCloud 从云平台导入主机
func (uc *CloudAccountUseCase) ImportFromCloud(ctx context.Context, req *CloudImportRequest, hostUseCase *HostUseCase) error {
	account, err := uc.repo.GetByID(ctx, req.AccountID)
	if err != nil {
		return fmt.Errorf("云平台账号不存在")
	}

	// 根据不同的云厂商调用不同的SDK获取实例列表
	var instances []CloudInstance

	switch account.Provider {
	case "aliyun":
		instances, err = uc.listAliyunInstances(account, req.Region)
	case "tencent":
		instances, err = uc.listTencentInstances(account, req.Region)
	case "aws":
		instances, err = uc.listAWSInstances(account, req.Region)
	default:
		return fmt.Errorf("暂不支持该云平台")
	}

	if err != nil {
		return fmt.Errorf("获取云主机列表失败: %w", err)
	}

	// 批量导入主机
	successCount := 0
	var importErrors []string

	for _, instance := range instances {
		// 如果指定了实例ID列表，只导入指定的实例
		if len(req.InstanceIDs) > 0 && !utils.Contains(req.InstanceIDs, instance.InstanceID) {
			continue
		}

		// 检查是否已存在（通过云实例ID）
		existHost, err := hostUseCase.hostRepo.GetByCloudInstanceID(ctx, instance.InstanceID)
		if err == nil && existHost != nil {
			// 主机已存在，更新云元数据并重新评估机器形态。
			existHost.GroupID = req.GroupID
			existHost.Name = instance.Name
			existHost.Type = HostSourceTypeCloud
			existHost.CloudProvider = account.Provider
			existHost.CloudAccountID = req.AccountID
			observation := cloudMachineIdentityObservation(account.Provider, instance, time.Now())
			if _, err := hostUseCase.ObserveMachineIdentity(ctx, existHost, observation, 0); err != nil {
				importErrors = append(importErrors, fmt.Sprintf("实例 %s 更新失败: %v", instance.InstanceID, err))
			} else {
				successCount++
			}
			continue
		}

		// 确定使用的IP地址（优先公网IP，如果没有则使用私网IP）
		ip := instance.PublicIP
		if ip == "" {
			ip = instance.PrivateIP
		}

		// 如果都没有IP，跳过该实例
		if ip == "" {
			importErrors = append(importErrors, fmt.Sprintf("实例 %s (%s) 没有IP地址，跳过", instance.Name, instance.InstanceID))
			continue
		}

		// 检查IP是否已被其他主机使用
		existByIP, _ := hostUseCase.hostRepo.GetByIP(ctx, ip)
		if existByIP != nil {
			// IP已被使用，但不是同一个云实例，更新该主机为云主机
			existByIP.Type = HostSourceTypeCloud
			existByIP.CloudProvider = account.Provider
			existByIP.CloudInstanceID = instance.InstanceID
			existByIP.CloudAccountID = req.AccountID
			existByIP.GroupID = req.GroupID
			existByIP.Name = instance.Name
			if instance.OS != "" {
				existByIP.OS = instance.OS
			}
			observation := cloudMachineIdentityObservation(account.Provider, instance, time.Now())
			if _, err := hostUseCase.ObserveMachineIdentity(ctx, existByIP, observation, 0); err != nil {
				importErrors = append(importErrors, fmt.Sprintf("实例 %s 关联IP失败: %v", instance.InstanceID, err))
			} else {
				successCount++
			}
			continue
		}

		// 创建新主机
		hostReq := &HostRequest{
			Name:            instance.Name,
			GroupID:         req.GroupID,
			Type:            HostSourceTypeCloud,
			CloudProvider:   account.Provider,
			CloudInstanceID: instance.InstanceID,
			CloudAccountID:  req.AccountID,
			SSHUser:         "root", // 默认使用root
			IP:              ip,
			Port:            22,
			Description:     fmt.Sprintf("从%s导入", account.Name),
		}

		host := hostReq.ToModel()
		host.Status = -1 // 初始状态未知
		host.OS = instance.OS
		observation := cloudMachineIdentityObservation(account.Provider, instance, time.Now())
		decision := ApplyHostMachineIdentityObservation(host, observation)

		if err := hostUseCase.hostRepo.Create(ctx, host); err != nil {
			importErrors = append(importErrors, fmt.Sprintf("实例 %s 创建失败: %v", instance.InstanceID, err))
		} else {
			if hostUseCase.identityRepo != nil {
				if err := hostUseCase.identityRepo.CreateEvent(ctx, NewHostMachineIdentityEvent(host.ID, observation, decision, 0)); err != nil {
					importErrors = append(importErrors, fmt.Sprintf("实例 %s 识别证据保存失败: %v", instance.InstanceID, err))
					continue
				}
			}
			successCount++
		}
	}

	if len(importErrors) > 0 {
		return fmt.Errorf("导入完成，成功 %d 个，失败: %s", successCount, strings.Join(importErrors, "; "))
	}

	return nil
}

// CloudInstance 云主机实例
type CloudInstance struct {
	InstanceID   string
	Name         string
	InstanceType string
	PublicIP     string
	PrivateIP    string
	OS           string
	Status       string
}

func cloudMachineIdentityObservation(provider string, instance CloudInstance, observedAt time.Time) HostMachineIdentityObservation {
	provider = strings.ToLower(strings.TrimSpace(provider))
	instanceType := strings.ToLower(strings.TrimSpace(instance.InstanceType))
	machineType := HostMachineTypeVirtual
	confidence := 85
	reason := "云平台返回普通计算实例"
	if strings.Contains(instanceType, "baremetal") || strings.Contains(instanceType, "bare-metal") ||
		(provider == "aws" && (strings.HasSuffix(instanceType, ".metal") || strings.Contains(instanceType, ".metal-"))) ||
		(provider == "aliyun" && (strings.HasPrefix(instanceType, "ecs.ebm") || strings.Contains(instanceType, ".ebm"))) {
		machineType = HostMachineTypePhysical
		confidence = 97
		reason = "云实例规格明确标识为裸金属"
	}
	return HostMachineIdentityObservation{
		MachineType:          machineType,
		Source:               HostMachineTypeSourceCloud,
		Confidence:           confidence,
		VirtualizationVendor: provider,
		Evidence: map[string]any{
			"provider":     provider,
			"instanceId":   instance.InstanceID,
			"instanceType": instance.InstanceType,
			"reason":       reason,
		},
		ObservedAt: observedAt,
	}
}

// CloudRegion 云区域
type CloudRegion struct {
	Value string
	Label string
}

var awsRegionLabels = map[string]string{
	"us-east-1":      "美国东部 (弗吉尼亚北部)",
	"us-east-2":      "美国东部 (俄亥俄)",
	"us-west-1":      "美国西部 (加利福尼亚北部)",
	"us-west-2":      "美国西部 (俄勒冈)",
	"ca-central-1":   "加拿大 (中部)",
	"sa-east-1":      "南美洲 (圣保罗)",
	"eu-west-1":      "欧洲 (爱尔兰)",
	"eu-west-2":      "欧洲 (伦敦)",
	"eu-west-3":      "欧洲 (巴黎)",
	"eu-central-1":   "欧洲 (法兰克福)",
	"eu-central-2":   "欧洲 (苏黎世)",
	"eu-north-1":     "欧洲 (斯德哥尔摩)",
	"eu-south-1":     "欧洲 (米兰)",
	"eu-south-2":     "欧洲 (西班牙)",
	"ap-east-1":      "亚太地区 (香港)",
	"ap-south-1":     "亚太地区 (孟买)",
	"ap-south-2":     "亚太地区 (海得拉巴)",
	"ap-southeast-1": "亚太地区 (新加坡)",
	"ap-southeast-2": "亚太地区 (悉尼)",
	"ap-southeast-3": "亚太地区 (雅加达)",
	"ap-southeast-4": "亚太地区 (墨尔本)",
	"ap-northeast-1": "亚太地区 (东京)",
	"ap-northeast-2": "亚太地区 (首尔)",
	"ap-northeast-3": "亚太地区 (大阪)",
	"ap-east-2":      "亚太地区 (台北)",
	"me-south-1":     "中东 (巴林)",
	"me-central-1":   "中东 (阿联酋)",
	"af-south-1":     "非洲 (开普敦)",
	"il-central-1":   "以色列 (特拉维夫)",
}

// listAliyunRegions 获取阿里云区域列表
func (uc *CloudAccountUseCase) listAliyunRegions(account *CloudAccount) ([]CloudRegion, error) {
	// 使用杭州区域创建客户端（DescribeRegions API 可以使用任意区域）
	client, err := ecs.NewClientWithAccessKey(
		"cn-hangzhou",
		account.AccessKey,
		account.SecretKey,
	)
	if err != nil {
		return nil, fmt.Errorf("创建阿里云客户端失败: %w", err)
	}

	// 创建 DescribeRegions 请求
	request := ecs.CreateDescribeRegionsRequest()
	request.Scheme = "https"

	// 调用 API
	response, err := client.DescribeRegions(request)
	if err != nil {
		return nil, fmt.Errorf("获取阿里云区域列表失败: %w", err)
	}

	// 转换为 CloudRegion 格式
	var regions []CloudRegion
	for _, region := range response.Regions.Region {
		// 只返回可用的区域
		if region.LocalName != "" && region.RegionId != "" {
			regions = append(regions, CloudRegion{
				Value: region.RegionId,
				Label: fmt.Sprintf("%s (%s)", region.LocalName, region.RegionId),
			})
		}
	}

	return regions, nil
}

// listTencentRegions 获取腾讯云区域列表
func (uc *CloudAccountUseCase) listTencentRegions(account *CloudAccount) ([]CloudRegion, error) {
	// 创建腾讯云客户端
	cred := common.NewCredential(account.AccessKey, account.SecretKey)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "cvm.tencentcloudapi.com"

	// 使用默认区域 ap-guangzhou 来查询区域列表
	client, err := v20170312.NewClient(cred, "ap-guangzhou", cpf)
	if err != nil {
		return nil, fmt.Errorf("创建腾讯云客户端失败: %w", err)
	}

	// DescribeRegions 请求
	request := v20170312.NewDescribeRegionsRequest()

	response, err := client.DescribeRegions(request)
	if err != nil {
		return nil, fmt.Errorf("获取腾讯云区域列表失败: %w", err)
	}

	var regions []CloudRegion
	if response.Response.RegionSet != nil {
		for _, region := range response.Response.RegionSet {
			regionName := ""
			if region.RegionName != nil {
				regionName = *region.RegionName
			}
			regionID := ""
			if region.Region != nil {
				regionID = *region.Region
			}

			// 只返回可用的区域
			if region.RegionState != nil && *region.RegionState == "AVAILABLE" {
				regions = append(regions, CloudRegion{
					Value: regionID,
					Label: regionName,
				})
			}
		}
	}

	return regions, nil
}

// listJDCloudRegions 获取京东云区域列表
func (uc *CloudAccountUseCase) listJDCloudRegions(account *CloudAccount) ([]CloudRegion, error) {
	// 京东云区域列表
	return []CloudRegion{
		{Value: "cn-north-1", Label: "华北-北京"},
		{Value: "cn-east-1", Label: "华东-宿迁"},
		{Value: "cn-south-1", Label: "华南-广州"},
		{Value: "cn-southwest-1", Label: "西南-成都"},
		{Value: "ap-southeast-1", Label: "中国香港"},
	}, nil
}

func (uc *CloudAccountUseCase) listAWSRegions(account *CloudAccount) ([]CloudRegion, error) {
	client, err := uc.newAWSEC2Client(account, defaultAWSRegion(account.Region))
	if err != nil {
		return nil, err
	}

	response, err := client.DescribeRegions(context.Background(), &ec2.DescribeRegionsInput{
		AllRegions: aws.Bool(true),
	})
	if err != nil {
		return nil, fmt.Errorf("获取AWS区域列表失败: %w", err)
	}

	regions := make([]CloudRegion, 0, len(response.Regions))
	for _, region := range response.Regions {
		regionID := aws.ToString(region.RegionName)
		if regionID == "" {
			continue
		}

		optInStatus := aws.ToString(region.OptInStatus)
		if optInStatus == "not-opted-in" {
			continue
		}

		label := regionID
		if localName, ok := awsRegionLabels[regionID]; ok {
			label = fmt.Sprintf("%s (%s)", localName, regionID)
		}

		regions = append(regions, CloudRegion{
			Value: regionID,
			Label: label,
		})
	}

	sort.Slice(regions, func(i, j int) bool {
		return regions[i].Value < regions[j].Value
	})

	return regions, nil
}

// listAliyunInstances 获取阿里云实例列表
func (uc *CloudAccountUseCase) listAliyunInstances(account *CloudAccount, region string) ([]CloudInstance, error) {
	// 创建ECS客户端
	client, err := ecs.NewClientWithAccessKey(
		region,
		account.AccessKey,
		account.SecretKey,
	)
	if err != nil {
		return nil, fmt.Errorf("创建阿里云客户端失败: %w", err)
	}

	var allInstances []CloudInstance
	pageSize := 100
	pageNumber := 1

	for {
		// 创建请求
		request := ecs.CreateDescribeInstancesRequest()
		request.Scheme = "https"
		request.PageSize = requests.NewInteger(pageSize)
		request.PageNumber = requests.NewInteger(pageNumber)

		// 发送请求
		response, err := client.DescribeInstances(request)
		if err != nil {
			return nil, fmt.Errorf("获取阿里云实例失败: %w", err)
		}

		// 转换结果
		for _, instance := range response.Instances.Instance {
			var publicIP, privateIP string
			if len(instance.PublicIpAddress.IpAddress) > 0 {
				publicIP = instance.PublicIpAddress.IpAddress[0]
			}
			if len(instance.InnerIpAddress.IpAddress) > 0 {
				privateIP = instance.InnerIpAddress.IpAddress[0]
			}

			allInstances = append(allInstances, CloudInstance{
				InstanceID:   instance.InstanceId,
				Name:         instance.InstanceName,
				InstanceType: instance.InstanceType,
				PublicIP:     publicIP,
				PrivateIP:    privateIP,
				OS:           instance.OSName,
				Status:       instance.Status,
			})
		}

		// 检查是否还有更多页
		totalCount := int(response.TotalCount)
		if len(allInstances) >= totalCount || pageNumber*pageSize >= totalCount {
			break
		}
		pageNumber++

		// 最多获取10页（1000条）
		if pageNumber > 10 {
			break
		}
	}

	return allInstances, nil
}

// listTencentInstances 获取腾讯云实例列表
func (uc *CloudAccountUseCase) listTencentInstances(account *CloudAccount, region string) ([]CloudInstance, error) {
	// 创建腾讯云CVM客户端
	cred := common.NewCredential(account.AccessKey, account.SecretKey)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "cvm.tencentcloudapi.com"

	client, err := v20170312.NewClient(cred, region, cpf)
	if err != nil {
		return nil, fmt.Errorf("创建腾讯云客户端失败: %w", err)
	}

	// DescribeInstances 请求
	request := v20170312.NewDescribeInstancesRequest()
	limit := int64(100)
	request.Limit = &limit

	var allInstances []CloudInstance
	offset := int64(0)

	for {
		request.Offset = &offset
		response, err := client.DescribeInstances(request)
		if err != nil {
			return nil, fmt.Errorf("获取腾讯云实例失败: %w", err)
		}

		if response.Response.InstanceSet == nil || len(response.Response.InstanceSet) == 0 {
			break
		}

		for _, inst := range response.Response.InstanceSet {
			var publicIP, privateIP string
			if len(inst.PublicIpAddresses) > 0 && inst.PublicIpAddresses[0] != nil {
				publicIP = *inst.PublicIpAddresses[0]
			}
			if len(inst.PrivateIpAddresses) > 0 && inst.PrivateIpAddresses[0] != nil {
				privateIP = *inst.PrivateIpAddresses[0]
			}

			var osName string
			if inst.OsName != nil {
				osName = *inst.OsName
			}

			var instanceID, instanceName, instanceType, status string
			if inst.InstanceId != nil {
				instanceID = *inst.InstanceId
			}
			if inst.InstanceName != nil {
				instanceName = *inst.InstanceName
			}
			if inst.InstanceType != nil {
				instanceType = *inst.InstanceType
			}
			if inst.InstanceState != nil {
				status = *inst.InstanceState
			}

			allInstances = append(allInstances, CloudInstance{
				InstanceID:   instanceID,
				Name:         instanceName,
				InstanceType: instanceType,
				PublicIP:     publicIP,
				PrivateIP:    privateIP,
				OS:           osName,
				Status:       status,
			})
		}

		if len(response.Response.InstanceSet) < 100 {
			break
		}
		offset += 100
		if offset >= 1000 { // 最多获取1000个实例
			break
		}
	}

	return allInstances, nil
}

// listJDCloudInstances 获取京东云实例列表
func (uc *CloudAccountUseCase) listJDCloudInstances(account *CloudAccount, region string) ([]CloudInstance, error) {
	// 京东云使用 DescribeInstances API
	url := fmt.Sprintf("https://vm.%s.jdcloud-api.com/v2/regions/%s/instances?pageSize=100", region, region)

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("创建请求失败: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+account.SecretKey)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("调用京东云API失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("京东云API返回错误: %s", string(body))
	}

	// 解析京东云API响应
	var result struct {
		Result struct {
			Instances []struct {
				InstanceID   string `json:"instanceId"`
				Name         string `json:"name"`
				InstanceType string `json:"instanceType"`
				Status       string `json:"status"`
				PrimaryIP    string `json:"primaryIpAddress"`
				PrivateIP    string `json:"privateIpAddress"`
				OSName       string `json:"osName"`
			} `json:"instances"`
		} `json:"result"`
	}

	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("解析京东云响应失败: %w", err)
	}

	var instances []CloudInstance
	for _, inst := range result.Result.Instances {
		instances = append(instances, CloudInstance{
			InstanceID:   inst.InstanceID,
			Name:         inst.Name,
			InstanceType: inst.InstanceType,
			PublicIP:     inst.PrimaryIP,
			PrivateIP:    inst.PrivateIP,
			OS:           inst.OSName,
			Status:       inst.Status,
		})
	}

	return instances, nil
}

func (uc *CloudAccountUseCase) listAWSInstances(account *CloudAccount, region string) ([]CloudInstance, error) {
	awsRegion := strings.TrimSpace(region)
	if awsRegion == "" {
		awsRegion = account.Region
	}

	client, err := uc.newAWSEC2Client(account, defaultAWSRegion(awsRegion))
	if err != nil {
		return nil, err
	}

	paginator := ec2.NewDescribeInstancesPaginator(client, &ec2.DescribeInstancesInput{
		MaxResults: aws.Int32(100),
	})

	allInstances := make([]CloudInstance, 0, 100)
	pageCount := 0
	for paginator.HasMorePages() {
		response, err := paginator.NextPage(context.Background())
		if err != nil {
			return nil, fmt.Errorf("获取AWS实例失败: %w", err)
		}

		for _, reservation := range response.Reservations {
			for _, instance := range reservation.Instances {
				instanceID := aws.ToString(instance.InstanceId)
				if instanceID == "" {
					continue
				}

				name := instanceID
				for _, tag := range instance.Tags {
					if aws.ToString(tag.Key) == "Name" && aws.ToString(tag.Value) != "" {
						name = aws.ToString(tag.Value)
						break
					}
				}

				osName := aws.ToString(instance.PlatformDetails)
				if osName == "" {
					if strings.EqualFold(string(instance.Platform), "windows") {
						osName = "Windows"
					} else {
						osName = "Linux/UNIX"
					}
				}

				allInstances = append(allInstances, CloudInstance{
					InstanceID:   instanceID,
					Name:         name,
					InstanceType: string(instance.InstanceType),
					PublicIP:     aws.ToString(instance.PublicIpAddress),
					PrivateIP:    aws.ToString(instance.PrivateIpAddress),
					OS:           osName,
					Status:       strings.ToLower(string(instance.State.Name)),
				})
			}
		}

		pageCount++
		if pageCount >= 20 {
			break
		}
	}

	return allInstances, nil
}

func (uc *CloudAccountUseCase) newAWSEC2Client(account *CloudAccount, region string) (*ec2.Client, error) {
	awsCfg, err := awscfg.LoadDefaultConfig(context.Background(),
		awscfg.WithRegion(defaultAWSRegion(region)),
		awscfg.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(
			account.AccessKey,
			account.SecretKey,
			"",
		)),
	)
	if err != nil {
		return nil, fmt.Errorf("创建AWS客户端失败: %w", err)
	}

	return ec2.NewFromConfig(awsCfg), nil
}

func defaultAWSRegion(region string) string {
	if strings.TrimSpace(region) != "" {
		return region
	}
	return "us-east-1"
}

// ExcelImportResult Excel导入结果
type ExcelImportResult struct {
	SuccessCount int      `json:"successCount"`
	FailedCount  int      `json:"failedCount"`
	FailedRows   []int    `json:"failedRows,omitempty"`
	Errors       []string `json:"errors,omitempty"`
}

// ImportFromExcel 从Excel批量导入主机
func (uc *HostUseCase) ImportFromExcel(ctx context.Context, excelData []byte) (*ExcelImportResult, error) {
	// 使用excelize读取Excel文件
	f, err := excelize.OpenReader(bytes.NewReader(excelData))
	if err != nil {
		return nil, fmt.Errorf("读取Excel文件失败: %w", err)
	}
	defer f.Close()

	// 获取第一个sheet
	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return nil, fmt.Errorf("Excel文件中没有工作表")
	}

	// 读取数据（跳过标题行，从第2行开始）
	rows, err := f.GetRows(sheets[0])
	if err != nil {
		return nil, fmt.Errorf("读取Excel数据失败: %w", err)
	}

	result := &ExcelImportResult{
		FailedRows: make([]int, 0),
		Errors:     make([]string, 0),
	}

	// 获取所有分组和凭证映射（支持分组名称、层级路径或分组编码）
	groups, _ := uc.groupRepo.GetAll(ctx)
	groupResolver := newExcelGroupResolver(groups)

	credentials, _ := uc.credentialRepo.GetAll(ctx)
	credentialNameMap := make(map[string]uint)
	for _, c := range credentials {
		credentialNameMap[c.Name] = c.ID
	}

	hypervisorMap := make(map[string]uint)
	if existingHypervisors, _, hvErr := uc.hostRepo.List(ctx, HostListQuery{Page: 1, PageSize: 5000, HostRole: HostRoleHypervisor}); hvErr == nil {
		for _, hv := range existingHypervisors {
			if hv == nil {
				continue
			}
			if ip := strings.ToLower(strings.TrimSpace(hv.IP)); ip != "" {
				hypervisorMap[ip] = hv.ID
			}
			if nm := strings.ToLower(strings.TrimSpace(hv.Name)); nm != "" {
				hypervisorMap[nm] = hv.ID
			}
		}
	}

	// 从第2行开始处理数据（第1行是标题）
	for i, row := range rows {
		rowNum := i + 1
		if i == 0 {
			// 跳过标题行
			continue
		}

		// 检查行是否为空
		if len(row) < 4 {
			continue
		}

		// 解析Excel行数据
		// 列顺序: 主机名称 | 分组编码 | SSH用户名 | IP地址 | SSH端口 | 凭证名称 | 标签 | 备注
		name := strings.TrimSpace(row[0])
		groupCode := strings.TrimSpace(row[1])
		sshUser := strings.TrimSpace(row[2])
		ip := strings.TrimSpace(row[3])
		port := 22
		if len(row) > 4 && row[4] != "" {
			p, err := strconv.Atoi(strings.TrimSpace(row[4]))
			if err == nil {
				port = p
			}
		}
		credentialName := ""
		if len(row) > 5 {
			credentialName = strings.TrimSpace(row[5])
		}
		tags := ""
		if len(row) > 6 {
			tags = strings.TrimSpace(row[6])
		}
		description := ""
		if len(row) > 7 {
			description = strings.TrimSpace(row[7])
		}
		hypervisorRef := ""
		if len(row) > 8 {
			hypervisorRef = strings.TrimSpace(row[8])
		}

		// 验证必填字段
		if name == "" || sshUser == "" || ip == "" {
			result.FailedCount++
			result.FailedRows = append(result.FailedRows, rowNum)
			result.Errors = append(result.Errors, fmt.Sprintf("第%d行: 缺少必填字段", rowNum))
			continue
		}

		// 验证IP格式
		hostReq := &HostRequest{
			Name:        name,
			SSHUser:     sshUser,
			IP:          ip,
			Port:        port,
			Tags:        tags,
			Description: description,
		}

		// 查找分组ID
		if groupCode != "" {
			resolvedID, resolveErr := groupResolver.Resolve(groupCode)
			if resolveErr == nil {
				hostReq.GroupID = resolvedID
			} else {
				result.FailedCount++
				result.FailedRows = append(result.FailedRows, rowNum)
				result.Errors = append(result.Errors, fmt.Sprintf("第%d行: %s", rowNum, resolveErr.Error()))
				continue
			}
		}

		// 查找凭证ID
		if credentialName != "" {
			if credentialID, ok := credentialNameMap[credentialName]; ok {
				hostReq.CredentialID = credentialID
			} else {
				result.FailedCount++
				result.FailedRows = append(result.FailedRows, rowNum)
				result.Errors = append(result.Errors, fmt.Sprintf("第%d行: 凭证名称'%s'不存在", rowNum, credentialName))
				continue
			}
		}
		if hypervisorRef != "" {
			if hvID, ok := hypervisorMap[strings.ToLower(hypervisorRef)]; ok {
				hvCopy := hvID
				hostReq.ParentHostID = &hvCopy
				if strings.TrimSpace(hostReq.MachineType) == "" {
					hostReq.MachineType = HostMachineTypeVirtual
				}
			} else {
				result.FailedCount++
				result.FailedRows = append(result.FailedRows, rowNum)
				result.Errors = append(result.Errors, fmt.Sprintf("第%d行: 所属宿主机'%s'不存在（请先录入虚拟化宿主机，填其IP或主机名）", rowNum, hypervisorRef))
				continue
			}
		}

		// 复用单条创建入口，确保导入的新凭据绑定执行同一套状态、有效期和
		// targetType/purpose/protocol 兼容性校验。
		if _, err := uc.Create(ctx, hostReq); err != nil {
			result.FailedCount++
			result.FailedRows = append(result.FailedRows, rowNum)
			result.Errors = append(result.Errors, fmt.Sprintf("第%d行: %s", rowNum, err.Error()))
		} else {
			result.SuccessCount++
		}
	}

	return result, nil
}

// ImportFromExcelWithType 从Excel批量导入主机（带类型和分组）
func (uc *HostUseCase) ImportFromExcelWithType(ctx context.Context, excelData []byte, hostType, machineType string, defaultGroupID uint) (*ExcelImportResult, error) {
	return uc.ImportFromExcelWithAuthorization(ctx, excelData, hostType, machineType, defaultGroupID, nil)
}

func (uc *HostUseCase) ImportFromExcelWithAuthorization(ctx context.Context, excelData []byte, hostType, machineType string, defaultGroupID uint, authorizeGroup func(uint) error) (*ExcelImportResult, error) {
	// 使用excelize读取Excel文件
	f, err := excelize.OpenReader(bytes.NewReader(excelData))
	if err != nil {
		return nil, fmt.Errorf("读取Excel文件失败: %w", err)
	}
	defer f.Close()

	// 获取第一个sheet
	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return nil, fmt.Errorf("Excel文件中没有工作表")
	}

	// 读取数据（跳过标题行，从第2行开始）
	rows, err := f.GetRows(sheets[0])
	if err != nil {
		return nil, fmt.Errorf("读取Excel数据失败: %w", err)
	}

	result := &ExcelImportResult{
		FailedRows: make([]int, 0),
		Errors:     make([]string, 0),
	}

	// 获取所有分组和凭证映射（支持分组名称、层级路径或分组编码）
	groups, _ := uc.groupRepo.GetAll(ctx)
	groupResolver := newExcelGroupResolver(groups)

	credentials, _ := uc.credentialRepo.GetAll(ctx)
	credentialNameMap := make(map[string]uint)
	for _, c := range credentials {
		credentialNameMap[c.Name] = c.ID
	}

	hypervisorMap := make(map[string]uint)
	if existingHypervisors, _, hvErr := uc.hostRepo.List(ctx, HostListQuery{Page: 1, PageSize: 5000, HostRole: HostRoleHypervisor}); hvErr == nil {
		for _, hv := range existingHypervisors {
			if hv == nil {
				continue
			}
			if ip := strings.ToLower(strings.TrimSpace(hv.IP)); ip != "" {
				hypervisorMap[ip] = hv.ID
			}
			if nm := strings.ToLower(strings.TrimSpace(hv.Name)); nm != "" {
				hypervisorMap[nm] = hv.ID
			}
		}
	}

	type importRow struct {
		number  int
		request *HostRequest
	}
	pending := make([]importRow, 0, len(rows))

	// Resolve every destination before writing any host.
	for i, row := range rows {
		rowNum := i + 1
		if i == 0 {
			// 跳过标题行
			continue
		}

		// 检查行是否为空
		if len(row) < 4 {
			continue
		}

		// 解析Excel行数据
		// 列顺序: 主机名称 | 分组编码 | SSH用户名 | IP地址 | SSH端口 | 凭证名称 | 标签 | 备注
		name := strings.TrimSpace(row[0])
		groupCode := strings.TrimSpace(row[1])
		sshUser := strings.TrimSpace(row[2])
		ip := strings.TrimSpace(row[3])
		port := 22
		if len(row) > 4 && row[4] != "" {
			p, err := strconv.Atoi(strings.TrimSpace(row[4]))
			if err == nil {
				port = p
			}
		}
		credentialName := ""
		if len(row) > 5 {
			credentialName = strings.TrimSpace(row[5])
		}
		tags := ""
		if len(row) > 6 {
			tags = strings.TrimSpace(row[6])
		}
		description := ""
		if len(row) > 7 {
			description = strings.TrimSpace(row[7])
		}
		hypervisorRef := ""
		if len(row) > 8 {
			hypervisorRef = strings.TrimSpace(row[8])
		}

		// 验证必填字段
		if name == "" || sshUser == "" || ip == "" {
			result.FailedCount++
			result.FailedRows = append(result.FailedRows, rowNum)
			result.Errors = append(result.Errors, fmt.Sprintf("第%d行: 缺少必填字段", rowNum))
			continue
		}

		// 验证IP格式
		hostReq := &HostRequest{
			Name:        name,
			Type:        hostType,
			MachineType: machineType,
			SSHUser:     sshUser,
			IP:          ip,
			Port:        port,
			Tags:        tags,
			Description: description,
		}

		// 如果有默认分组ID，使用默认分组
		if defaultGroupID > 0 {
			hostReq.GroupID = defaultGroupID
		}

		// 如果Excel中指定了分组（名称/路径/编码），查找分组ID
		if groupCode != "" {
			resolvedID, resolveErr := groupResolver.Resolve(groupCode)
			if resolveErr == nil {
				hostReq.GroupID = resolvedID
			} else {
				result.FailedCount++
				result.FailedRows = append(result.FailedRows, rowNum)
				result.Errors = append(result.Errors, fmt.Sprintf("第%d行: %s", rowNum, resolveErr.Error()))
				continue
			}
		}

		if authorizeGroup != nil {
			if err := authorizeGroup(hostReq.GroupID); err != nil {
				return nil, err
			}
		}

		// 查找凭证ID
		if credentialName != "" {
			if credentialID, ok := credentialNameMap[credentialName]; ok {
				hostReq.CredentialID = credentialID
			} else {
				result.FailedCount++
				result.FailedRows = append(result.FailedRows, rowNum)
				result.Errors = append(result.Errors, fmt.Sprintf("第%d行: 凭证名称'%s'不存在", rowNum, credentialName))
				continue
			}
		}
		if hypervisorRef != "" {
			if hvID, ok := hypervisorMap[strings.ToLower(hypervisorRef)]; ok {
				hvCopy := hvID
				hostReq.ParentHostID = &hvCopy
				if strings.TrimSpace(hostReq.MachineType) == "" {
					hostReq.MachineType = HostMachineTypeVirtual
				}
			} else {
				result.FailedCount++
				result.FailedRows = append(result.FailedRows, rowNum)
				result.Errors = append(result.Errors, fmt.Sprintf("第%d行: 所属宿主机'%s'不存在（请先录入虚拟化宿主机，填其IP或主机名）", rowNum, hypervisorRef))
				continue
			}
		}

		pending = append(pending, importRow{number: rowNum, request: hostReq})
	}

	for _, row := range pending {
		if _, err := uc.Create(ctx, row.request); err != nil {
			result.FailedCount++
			result.FailedRows = append(result.FailedRows, row.number)
			result.Errors = append(result.Errors, fmt.Sprintf("第%d行: %s", row.number, err.Error()))
		} else {
			result.SuccessCount++
		}
	}

	return result, nil
}

// ListFiles 列出主机目录下的文件
func (uc *HostUseCase) ListFiles(ctx context.Context, hostID uint, remotePath string) ([]*HostFileEntry, error) {
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return nil, fmt.Errorf("获取主机信息失败: %w", err)
	}

	if uc.shouldUseAgentFileProxy(host) {
		return uc.listFilesViaAgent(ctx, host, remotePath)
	}

	return uc.listFilesViaSSH(ctx, host, remotePath)
}

// UploadFile 上传文件到主机。默认冲突策略为 error，避免调用方遗漏参数时
// 静默覆盖远程文件。
func (uc *HostUseCase) UploadFile(ctx context.Context, hostID uint, reader io.Reader, remotePath, filename, conflictPolicy string) (*HostFileUploadResult, error) {
	return uc.UploadFileWithOptions(ctx, hostID, reader, remotePath, filename, conflictPolicy, HostFileUploadOptions{Size: -1})
}

// DownloadFile 从主机下载文件
func (uc *HostUseCase) DownloadFile(ctx context.Context, hostID uint, remotePath string, writer io.Writer) error {
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return fmt.Errorf("获取主机信息失败: %w", err)
	}

	if uc.shouldUseAgentFileProxy(host) {
		return uc.downloadFileViaAgent(ctx, host, remotePath, writer)
	}

	return uc.downloadFileViaSSH(ctx, host, remotePath, writer)
}

// DeleteFile 删除主机上的文件
func (uc *HostUseCase) DeleteFile(ctx context.Context, hostID uint, remotePath string) error {
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return fmt.Errorf("获取主机信息失败: %w", err)
	}

	if uc.shouldUseAgentFileProxy(host) {
		return uc.deleteFileViaAgent(ctx, host, remotePath)
	}

	return uc.deleteFileViaSSH(ctx, host, remotePath)
}
