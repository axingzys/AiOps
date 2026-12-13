package asset

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"time"
)

func NormalizeHostRole(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case HostRoleHypervisor:
		return HostRoleHypervisor
	default:
		return HostRoleStandard
	}
}

func IsValidHostRole(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", HostRoleStandard, HostRoleHypervisor:
		return true
	default:
		return false
	}
}

func NormalizeHypervisorType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case HypervisorTypeESXi, "vmware":
		return HypervisorTypeESXi
	case HypervisorTypePVE, "proxmox":
		return HypervisorTypePVE
	case HypervisorTypeKVM, "qemu":
		return HypervisorTypeKVM
	case HypervisorTypeHyperV, "hyper-v":
		return HypervisorTypeHyperV
	case HypervisorTypeOther:
		return HypervisorTypeOther
	default:
		return HypervisorTypeESXi
	}
}

func HypervisorTypeText(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case HypervisorTypeESXi, "vmware":
		return "ESXi"
	case HypervisorTypePVE, "proxmox":
		return "PVE"
	case HypervisorTypeKVM, "qemu":
		return "KVM"
	case HypervisorTypeHyperV, "hyper-v":
		return "Hyper-V"
	case HypervisorTypeOther:
		return "宿主机"
	default:
		return "宿主机"
	}
}

type HostPerspectiveHypervisorVO struct {
	ID                 uint   `json:"id"`
	Name               string `json:"name"`
	IP                 string `json:"ip"`
	GroupID            uint   `json:"groupId,omitempty"`
	GroupName          string `json:"groupName,omitempty"`
	HypervisorType     string `json:"hypervisorType"`
	HypervisorTypeText string `json:"hypervisorTypeText"`
	Status             int    `json:"status"`
	CPUCores           int    `json:"cpuCores,omitempty"`
	MemoryTotal        uint64 `json:"memoryTotal,omitempty"`
	VMCount            int    `json:"vmCount"`
	OnlineVMCount      int    `json:"onlineVmCount"`
}

type HostPerspectiveTopologyVO struct {
	TotalHosts              int                            `json:"totalHosts"`
	HypervisorCount         int                            `json:"hypervisorCount"`
	BoundVMCount            int                            `json:"boundVmCount"`
	UnboundVMCount          int                            `json:"unboundVmCount"`
	StandalonePhysicalCount int                            `json:"standalonePhysicalCount"`
	Hypervisors             []*HostPerspectiveHypervisorVO `json:"hypervisors"`
}

type HostPerspectiveSiteItemVO struct {
	ID               uint   `json:"id"`
	Name             string `json:"name"`
	URL              string `json:"url"`
	Enabled          bool   `json:"enabled"`
	Online           bool   `json:"online"`
	DefaultGroupID   uint   `json:"defaultGroupId,omitempty"`
	DefaultGroupName string `json:"defaultGroupName,omitempty"`
	SelfHostID       *uint  `json:"selfHostId,omitempty"`
	SelfHostName     string `json:"selfHostName,omitempty"`
	MemberCount      int    `json:"memberCount"`
	TotalHostCount   int    `json:"totalHostCount"`
}

type HostPerspectiveSitesVO struct {
	DirectHostCount int                          `json:"directHostCount"`
	Gateways        []*HostPerspectiveSiteItemVO `json:"gateways"`
}

type HostPerspectiveTagItemVO struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

type HostPerspectiveTagsVO struct {
	TaggedHostCount   int                         `json:"taggedHostCount"`
	UntaggedHostCount int                         `json:"untaggedHostCount"`
	Items             []*HostPerspectiveTagItemVO `json:"items"`
}

type HostPerspectivesVO struct {
	Topology HostPerspectiveTopologyVO `json:"topology"`
	Sites    HostPerspectiveSitesVO    `json:"sites"`
	Tags     HostPerspectiveTagsVO     `json:"tags"`
}

type ConvertGroupToHypervisorRequest struct {
	HypervisorHostID       uint   `json:"hypervisorHostId"`
	HypervisorName         string `json:"hypervisorName"`
	HypervisorIP           string `json:"hypervisorIp"`
	HypervisorType         string `json:"hypervisorType"`
	TargetGroupID          *uint  `json:"targetGroupId"`
	MoveHostsToParentGroup bool   `json:"moveHostsToParentGroup"`
	DeleteSourceGroup      bool   `json:"deleteSourceGroup"`
}

type ConvertGroupToHypervisorResult struct {
	HypervisorID   uint   `json:"hypervisorId"`
	HypervisorName string `json:"hypervisorName"`
	BoundVMCount   int    `json:"boundVmCount"`
	DeletedGroup   bool   `json:"deletedGroup"`
}

// GetPerspectives computes RBAC-filtered multi-dimensional navigation summaries
// (virtualization topology, site gateways, and workload tags).
func (uc *HostUseCase) GetPerspectives(ctx context.Context, accessibleHostIDs []uint) (*HostPerspectivesVO, error) {
	result := &HostPerspectivesVO{
		Topology: HostPerspectiveTopologyVO{Hypervisors: []*HostPerspectiveHypervisorVO{}},
		Sites:    HostPerspectiveSitesVO{Gateways: []*HostPerspectiveSiteItemVO{}},
		Tags:     HostPerspectiveTagsVO{Items: []*HostPerspectiveTagItemVO{}},
	}
	if accessibleHostIDs != nil && len(accessibleHostIDs) == 0 {
		return result, nil
	}

	hosts, _, err := uc.hostRepo.List(ctx, HostListQuery{
		Page:              1,
		PageSize:          10000,
		AccessibleHostIDs: accessibleHostIDs,
	})
	if err != nil {
		return nil, err
	}

	groupNameByID := make(map[uint]string)
	if uc.groupRepo != nil {
		if groups, gErr := uc.groupRepo.GetAll(ctx); gErr == nil {
			for _, g := range groups {
				if g != nil {
					groupNameByID[g.ID] = g.Name
				}
			}
		}
	}

	hostByID := make(map[uint]*Host, len(hosts))
	hypervisors := make(map[uint]*HostPerspectiveHypervisorVO)
	for _, h := range hosts {
		if h == nil {
			continue
		}
		hostByID[h.ID] = h
		if NormalizeHostRole(h.HostRole) == HostRoleHypervisor {
			hvType := NormalizeHypervisorType(h.HypervisorType)
			hypervisors[h.ID] = &HostPerspectiveHypervisorVO{
				ID:                 h.ID,
				Name:               h.Name,
				IP:                 h.IP,
				GroupID:            h.GroupID,
				GroupName:          groupNameByID[h.GroupID],
				HypervisorType:     hvType,
				HypervisorTypeText: HypervisorTypeText(hvType),
				Status:             uc.runtimeStatusForHost(h),
				CPUCores:           h.CPUCores,
				MemoryTotal:        h.MemoryTotal,
			}
		}
	}

	// Self-host lookup for site gateways
	selfHostGateway := make(map[uint]uint)
	var allGateways []AgentSiteGateway
	if uc.siteGateway != nil && uc.siteGateway.siteGatewayRepo != nil {
		if gws, gwErr := uc.siteGateway.siteGatewayRepo.ListGateways(ctx); gwErr == nil {
			allGateways = gws
			for _, gw := range gws {
				if gw.SelfHostID != nil && *gw.SelfHostID > 0 {
					selfHostGateway[*gw.SelfHostID] = gw.ID
				}
			}
		}
	}

	tagCounts := make(map[string]int)
	tagDisplay := make(map[string]string)
	gatewayMembers := make(map[uint]int)

	result.Topology.TotalHosts = len(hosts)
	result.Topology.HypervisorCount = len(hypervisors)

	for _, h := range hosts {
		if h == nil {
			continue
		}
		isHypervisor := NormalizeHostRole(h.HostRole) == HostRoleHypervisor
		if !isHypervisor {
			if hv, ok := hypervisors[h.ParentHostID]; ok {
				hv.VMCount++
				if uc.runtimeStatusForHost(h) == 1 {
					hv.OnlineVMCount++
				}
				result.Topology.BoundVMCount++
			} else {
				switch NormalizeHostMachineType(h.MachineType) {
				case HostMachineTypeVirtual:
					result.Topology.UnboundVMCount++
				case HostMachineTypePhysical:
					result.Topology.StandalonePhysicalCount++
				}
			}
		}

		if h.AgentSiteGatewayID > 0 {
			gatewayMembers[h.AgentSiteGatewayID]++
		} else if _, isSelf := selfHostGateway[h.ID]; !isSelf {
			result.Sites.DirectHostCount++
		}

		tags := SplitHostTags(h.Tags)
		if len(tags) == 0 {
			result.Tags.UntaggedHostCount++
		} else {
			result.Tags.TaggedHostCount++
			for _, t := range tags {
				key := strings.ToLower(t)
				if _, exists := tagDisplay[key]; !exists {
					tagDisplay[key] = t
				}
				tagCounts[key]++
			}
		}
	}

	hvList := make([]*HostPerspectiveHypervisorVO, 0, len(hypervisors))
	for _, hv := range hypervisors {
		hvList = append(hvList, hv)
	}
	sort.Slice(hvList, func(i, j int) bool {
		if hvList[i].GroupName != hvList[j].GroupName {
			return hvList[i].GroupName < hvList[j].GroupName
		}
		if hvList[i].VMCount != hvList[j].VMCount {
			return hvList[i].VMCount > hvList[j].VMCount
		}
		return hvList[i].Name < hvList[j].Name
	})
	result.Topology.Hypervisors = hvList

	now := time.Now()
	for _, gw := range allGateways {
		memberCount := gatewayMembers[gw.ID]
		var selfID *uint
		var selfName string
		totalCount := memberCount
		if gw.SelfHostID != nil {
			if selfHost, visible := hostByID[*gw.SelfHostID]; visible {
				idCopy := selfHost.ID
				selfID = &idCopy
				selfName = selfHost.Name
				totalCount++
			}
		}
		if accessibleHostIDs != nil && totalCount == 0 {
			continue
		}
		result.Sites.Gateways = append(result.Sites.Gateways, &HostPerspectiveSiteItemVO{
			ID:               gw.ID,
			Name:             gw.Name,
			URL:              gw.URL,
			Enabled:          gw.Enabled,
			Online:           gw.Online(now),
			DefaultGroupID:   gw.DefaultGroupID,
			DefaultGroupName: groupNameByID[gw.DefaultGroupID],
			SelfHostID:       selfID,
			SelfHostName:     selfName,
			MemberCount:      memberCount,
			TotalHostCount:   totalCount,
		})
	}

	tagItems := make([]*HostPerspectiveTagItemVO, 0, len(tagCounts))
	for key, count := range tagCounts {
		tagItems = append(tagItems, &HostPerspectiveTagItemVO{
			Tag:   tagDisplay[key],
			Count: count,
		})
	}
	sort.Slice(tagItems, func(i, j int) bool {
		if tagItems[i].Count != tagItems[j].Count {
			return tagItems[i].Count > tagItems[j].Count
		}
		return tagItems[i].Tag < tagItems[j].Tag
	})
	result.Tags.Items = tagItems

	return result, nil
}

func (uc *HostUseCase) runtimeStatusForHost(host *Host) int {
	if host == nil {
		return -1
	}
	if uc.effectiveManagementMode(host) == ManagementModeAgent {
		status, _, _ := AgentRuntimeState(host)
		return status
	}
	return host.Status
}

// BatchAssignParentHost binds or detaches VMs from a hypervisor host (parentHostID == 0 detaches).
func (uc *HostUseCase) BatchAssignParentHost(ctx context.Context, hostIDs []uint, parentHostID uint) error {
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

	if parentHostID > 0 {
		parent, err := uc.hostRepo.GetByID(ctx, parentHostID)
		if err != nil || parent == nil {
			return errors.New("所选宿主机不存在")
		}
		if NormalizeHostRole(parent.HostRole) != HostRoleHypervisor {
			return errors.New("所选目标不是虚拟化宿主机，请先将其角色设为虚拟化宿主机")
		}
		for _, id := range unique {
			if id == parentHostID {
				return errors.New("宿主机不能将自身设为所属母机")
			}
		}
	}

	for _, id := range unique {
		target, err := uc.hostRepo.GetByID(ctx, id)
		if err != nil || target == nil {
			return fmt.Errorf("主机 %d 不存在", id)
		}
		if parentHostID > 0 && NormalizeHostRole(target.HostRole) == HostRoleHypervisor {
			return fmt.Errorf("宿主机「%s」不能再挂载到其他宿主机下", target.Name)
		}
		target.ParentHostID = parentHostID
		fields := []string{"ParentHostID"}
		if parentHostID > 0 && NormalizeHostMachineType(target.MachineType) == HostMachineTypeUnknown {
			target.MachineType = HostMachineTypeVirtual
			target.MachineTypeSource = HostMachineTypeSourceManual
			target.MachineTypeConfidence = 95
			fields = append(fields, "MachineType", "MachineTypeSource", "MachineTypeConfidence")
		}
		if err := uc.hostRepo.UpdateFields(ctx, target, fields...); err != nil {
			return err
		}
	}
	return nil
}

// BatchUpdateTags adds, removes, or replaces tags across multiple hosts.
func (uc *HostUseCase) BatchUpdateTags(ctx context.Context, hostIDs []uint, mode string, tags []string) error {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != "add" && mode != "remove" && mode != "replace" {
		return errors.New("标签操作模式无效")
	}
	normalizedInput := SplitHostTags(strings.Join(tags, ","))
	if (mode == "add" || mode == "remove") && len(normalizedInput) == 0 {
		return errors.New("请输入至少一个标签")
	}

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

	removeSet := make(map[string]bool, len(normalizedInput))
	for _, t := range normalizedInput {
		removeSet[strings.ToLower(t)] = true
	}

	for _, id := range unique {
		host, err := uc.hostRepo.GetByID(ctx, id)
		if err != nil || host == nil {
			return fmt.Errorf("主机 %d 不存在", id)
		}
		current := SplitHostTags(host.Tags)
		var next []string
		switch mode {
		case "replace":
			next = normalizedInput
		case "add":
			next = SplitHostTags(strings.Join(append(current, normalizedInput...), ","))
		case "remove":
			for _, t := range current {
				if !removeSet[strings.ToLower(t)] {
					next = append(next, t)
				}
			}
		}
		host.Tags = strings.Join(next, ",")
		if err := uc.hostRepo.UpdateFields(ctx, host, "Tags"); err != nil {
			return err
		}
	}
	return nil
}

// ConvertGroupToHypervisor upgrades a legacy hypervisor sub-folder (such as "B机柜 / 192.168.169.81")
// into a hypervisor host record and binds direct member VMs to it.
func (uc *HostUseCase) ConvertGroupToHypervisor(ctx context.Context, groupID uint, req *ConvertGroupToHypervisorRequest) (*ConvertGroupToHypervisorResult, error) {
	if groupID == 0 || uc.groupRepo == nil {
		return nil, errors.New("无效的分组")
	}
	group, err := uc.groupRepo.GetByID(ctx, groupID)
	if err != nil || group == nil {
		return nil, errors.New("分组不存在")
	}

	targetGroupID := group.ParentID
	if req.TargetGroupID != nil {
		targetGroupID = *req.TargetGroupID
	}
	if targetGroupID == groupID && req.DeleteSourceGroup {
		targetGroupID = group.ParentID
	}

	var hypervisor *Host
	if req.HypervisorHostID > 0 {
		existing, err := uc.hostRepo.GetByID(ctx, req.HypervisorHostID)
		if err != nil || existing == nil {
			return nil, errors.New("所选宿主机不存在")
		}
		hypervisor = existing
		hypervisor.HostRole = HostRoleHypervisor
		hypervisor.ParentHostID = 0
		if strings.TrimSpace(req.HypervisorType) != "" || hypervisor.HypervisorType == "" {
			hypervisor.HypervisorType = NormalizeHypervisorType(req.HypervisorType)
		}
		if NormalizeHostMachineType(hypervisor.MachineType) != HostMachineTypePhysical {
			hypervisor.MachineType = HostMachineTypePhysical
			hypervisor.MachineTypeSource = HostMachineTypeSourceManual
			hypervisor.MachineTypeConfidence = 100
		}
		fields := []string{"HostRole", "HypervisorType", "ParentHostID", "MachineType", "MachineTypeSource", "MachineTypeConfidence"}
		if hypervisor.GroupID == groupID && (req.MoveHostsToParentGroup || req.DeleteSourceGroup) {
			hypervisor.GroupID = targetGroupID
			fields = append(fields, "GroupID")
		}
		if err := uc.hostRepo.UpdateFields(ctx, hypervisor, fields...); err != nil {
			return nil, err
		}
	} else {
		hvName := strings.TrimSpace(req.HypervisorName)
		if hvName == "" {
			hvName = strings.TrimSpace(group.Name)
		}
		hvIP := strings.TrimSpace(req.HypervisorIP)
		if hvIP == "" {
			if _, parseErr := netip.ParseAddr(strings.TrimSpace(group.Name)); parseErr == nil {
				hvIP = strings.TrimSpace(group.Name)
			}
		}
		if _, parseErr := netip.ParseAddr(hvIP); parseErr != nil {
			return nil, errors.New("请输入有效的宿主机 IP 地址，或选择已有宿主机")
		}
		hvType := NormalizeHypervisorType(req.HypervisorType)

		if existingByIP, findErr := uc.hostRepo.GetByIP(ctx, hvIP); findErr == nil && existingByIP != nil {
			hypervisor = existingByIP
			hypervisor.HostRole = HostRoleHypervisor
			hypervisor.HypervisorType = hvType
			hypervisor.ParentHostID = 0
			hypervisor.MachineType = HostMachineTypePhysical
			hypervisor.MachineTypeSource = HostMachineTypeSourceManual
			hypervisor.MachineTypeConfidence = 100
			fields := []string{"HostRole", "HypervisorType", "ParentHostID", "MachineType", "MachineTypeSource", "MachineTypeConfidence"}
			if hypervisor.GroupID == 0 || (hypervisor.GroupID == groupID && (req.MoveHostsToParentGroup || req.DeleteSourceGroup)) {
				hypervisor.GroupID = targetGroupID
				fields = append(fields, "GroupID")
			}
			if err := uc.hostRepo.UpdateFields(ctx, hypervisor, fields...); err != nil {
				return nil, err
			}
		} else {
			createReq := &HostRequest{
				Name:           hvName,
				GroupID:        targetGroupID,
				Type:           HostSourceTypeSelf,
				MachineType:    HostMachineTypePhysical,
				HostRole:       HostRoleHypervisor,
				HypervisorType: hvType,
				OSType:         OSTypeLinux,
				IP:             hvIP,
				Port:           22,
				ManagementMode: ManagementModeNone,
				CollectionMode: ManagementModeNone,
				Description:    strings.TrimSpace(group.Description),
			}
			created, createErr := uc.Create(ctx, createReq)
			if createErr != nil {
				return nil, createErr
			}
			hypervisor = created
		}
	}

	members, err := uc.hostRepo.GetByGroupID(ctx, groupID)
	if err != nil {
		return nil, err
	}
	boundCount := 0
	for _, m := range members {
		if m == nil || m.ID == hypervisor.ID {
			continue
		}
		if NormalizeHostRole(m.HostRole) == HostRoleHypervisor {
			continue
		}
		m.ParentHostID = hypervisor.ID
		fields := []string{"ParentHostID"}
		if NormalizeHostMachineType(m.MachineType) == HostMachineTypeUnknown {
			m.MachineType = HostMachineTypeVirtual
			m.MachineTypeSource = HostMachineTypeSourceManual
			m.MachineTypeConfidence = 95
			fields = append(fields, "MachineType", "MachineTypeSource", "MachineTypeConfidence")
		}
		if req.MoveHostsToParentGroup || req.DeleteSourceGroup {
			m.GroupID = targetGroupID
			fields = append(fields, "GroupID")
		}
		if err := uc.hostRepo.UpdateFields(ctx, m, fields...); err != nil {
			return nil, err
		}
		boundCount++
	}

	deletedGroup := false
	if req.DeleteSourceGroup {
		if adv, ok := uc.groupRepo.(assetGroupAdvancedRepo); ok {
			if delErr := adv.DeleteWithOptions(ctx, groupID, AssetGroupDeleteOptions{
				RelocateHosts: true,
				TargetGroupID: targetGroupID,
			}); delErr == nil {
				deletedGroup = true
			}
		} else if delErr := uc.groupRepo.Delete(ctx, groupID); delErr == nil {
			deletedGroup = true
		}
	}

	return &ConvertGroupToHypervisorResult{
		HypervisorID:   hypervisor.ID,
		HypervisorName: hypervisor.Name,
		BoundVMCount:   boundCount,
		DeletedGroup:   deletedGroup,
	}, nil
}
