package asset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

type SiteGatewayHostBinding struct {
	GatewayID   uint
	GatewayName string
	Role        string
}

type SiteGatewayInspectionResolution struct {
	HostIDs         []uint
	GatewayNames    []string
	OfflineWarnings []string
	MissingGateways []uint
	HostBindings    map[uint]SiteGatewayHostBinding
}

func normalizeSiteGatewayIDs(ids []uint) []uint {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[uint]struct{}, len(ids))
	out := make([]uint, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func includeGatewaySelfDefault(ptr *bool) bool {
	if ptr == nil {
		return true
	}
	return *ptr
}

func normalizeScheduleTargetType(raw string, siteGatewayIDs []uint) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		if len(siteGatewayIDs) > 0 {
			return HostInspectionScheduleTargetSiteGateways, nil
		}
		return HostInspectionScheduleTargetSelectedHosts, nil
	}
	switch trimmed {
	case HostInspectionScheduleTargetSelectedHosts, HostInspectionScheduleTargetSiteGateways:
		return trimmed, nil
	default:
		return "", fmt.Errorf("无效的巡检目标类型")
	}
}

func encodeScheduleTargetScope(siteGatewayIDs []uint, includeSelf bool) string {
	ids := normalizeSiteGatewayIDs(siteGatewayIDs)
	if len(ids) == 0 {
		return ""
	}
	include := includeSelf
	data, err := json.Marshal(HostInspectionScheduleTargetScope{
		SiteGatewayIDs:     ids,
		IncludeGatewaySelf: &include,
	})
	if err != nil {
		return ""
	}
	return string(data)
}

func decodeScheduleTargetScope(raw string) HostInspectionScheduleTargetScope {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return HostInspectionScheduleTargetScope{}
	}
	var scope HostInspectionScheduleTargetScope
	if err := json.Unmarshal([]byte(trimmed), &scope); err != nil {
		return HostInspectionScheduleTargetScope{}
	}
	scope.SiteGatewayIDs = normalizeSiteGatewayIDs(scope.SiteGatewayIDs)
	return scope
}

func resolveSiteGatewayInspectionTargets(
	ctx context.Context,
	gatewayRepo AgentSiteGatewayRepo,
	hostRepo HostRepo,
	gatewayIDs []uint,
	includeSelf bool,
	now time.Time,
) (*SiteGatewayInspectionResolution, error) {
	ids := normalizeSiteGatewayIDs(gatewayIDs)
	res := &SiteGatewayInspectionResolution{
		HostIDs:         make([]uint, 0),
		GatewayNames:    make([]string, 0, len(ids)),
		OfflineWarnings: make([]string, 0),
		MissingGateways: make([]uint, 0),
		HostBindings:    make(map[uint]SiteGatewayHostBinding),
	}
	if len(ids) == 0 {
		return res, nil
	}
	if gatewayRepo == nil {
		return nil, errors.New("站点网关服务未配置")
	}

	seenHosts := make(map[uint]struct{})
	for _, gwID := range ids {
		gw, err := gatewayRepo.GetGateway(ctx, gwID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				res.MissingGateways = append(res.MissingGateways, gwID)
				continue
			}
			return nil, err
		}
		if gw == nil {
			res.MissingGateways = append(res.MissingGateways, gwID)
			continue
		}
		res.GatewayNames = append(res.GatewayNames, gw.Name)
		if !gw.Enabled {
			res.OfflineWarnings = append(res.OfflineWarnings, fmt.Sprintf("站点网关「%s」当前已停用，本次巡检将基于平台最近上报的快照数据执行", gw.Name))
		} else if !gw.Online(now) {
			res.OfflineWarnings = append(res.OfflineWarnings, fmt.Sprintf("站点网关「%s」当前离线或联系超时，本次巡检将基于平台最近上报的快照数据执行", gw.Name))
		}

		if includeSelf && gw.SelfHostID != nil && *gw.SelfHostID > 0 {
			selfID := *gw.SelfHostID
			validSelf := true
			if hostRepo != nil {
				host, hostErr := hostRepo.GetByID(ctx, selfID)
				if hostErr != nil || host == nil || host.DeletedAt.Valid {
					validSelf = false
				}
			}
			if validSelf {
				if _, exists := seenHosts[selfID]; !exists {
					seenHosts[selfID] = struct{}{}
					res.HostIDs = append(res.HostIDs, selfID)
				}
				res.HostBindings[selfID] = SiteGatewayHostBinding{
					GatewayID:   gw.ID,
					GatewayName: gw.Name,
					Role:        HostInspectionSiteGatewayRoleSelf,
				}
			}
		}

		members, err := gatewayRepo.ListGatewayHosts(ctx, gw.ID)
		if err != nil {
			return nil, err
		}
		for _, member := range members {
			if member.ID == 0 || member.DeletedAt.Valid {
				continue
			}
			if _, exists := seenHosts[member.ID]; !exists {
				seenHosts[member.ID] = struct{}{}
				res.HostIDs = append(res.HostIDs, member.ID)
			}
			if _, hasBinding := res.HostBindings[member.ID]; !hasBinding {
				res.HostBindings[member.ID] = SiteGatewayHostBinding{
					GatewayID:   gw.ID,
					GatewayName: gw.Name,
					Role:        HostInspectionSiteGatewayRoleMember,
				}
			}
		}
	}
	return res, nil
}

func resolveHostSiteGatewayBindings(
	ctx context.Context,
	gatewayRepo AgentSiteGatewayRepo,
	hosts []*Host,
) map[uint]SiteGatewayHostBinding {
	bindings := make(map[uint]SiteGatewayHostBinding)
	if gatewayRepo == nil || len(hosts) == 0 {
		return bindings
	}
	gateways, err := gatewayRepo.ListGateways(ctx)
	if err != nil || len(gateways) == 0 {
		return bindings
	}
	byID := make(map[uint]AgentSiteGateway, len(gateways))
	bySelfHost := make(map[uint]AgentSiteGateway, len(gateways))
	for _, gw := range gateways {
		byID[gw.ID] = gw
		if gw.SelfHostID != nil && *gw.SelfHostID > 0 {
			bySelfHost[*gw.SelfHostID] = gw
		}
	}
	for _, host := range hosts {
		if host == nil || host.ID == 0 {
			continue
		}
		if host.AgentSiteGatewayID > 0 {
			if gw, ok := byID[host.AgentSiteGatewayID]; ok {
				bindings[host.ID] = SiteGatewayHostBinding{
					GatewayID:   gw.ID,
					GatewayName: gw.Name,
					Role:        HostInspectionSiteGatewayRoleMember,
				}
				continue
			}
		}
		if gw, ok := bySelfHost[host.ID]; ok {
			bindings[host.ID] = SiteGatewayHostBinding{
				GatewayID:   gw.ID,
				GatewayName: gw.Name,
				Role:        HostInspectionSiteGatewayRoleSelf,
			}
		}
	}
	return bindings
}

func formatSiteGatewayLabel(gatewayName, role string) string {
	name := strings.TrimSpace(gatewayName)
	if name == "" {
		return "直连"
	}
	if role == HostInspectionSiteGatewayRoleSelf {
		return name + "（本机）"
	}
	return name
}

func formatSiteGatewaySummaryLabel(gatewayNames []string) string {
	names := make([]string, 0, len(gatewayNames))
	seen := make(map[string]struct{}, len(gatewayNames))
	for _, raw := range gatewayNames {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	if len(names) == 0 {
		return ""
	}
	if len(names) == 1 {
		return names[0]
	}
	return fmt.Sprintf("%s 等 %d 个站点", names[0], len(names))
}

func formatSiteBatchTitle(prefix string, gatewayNames []string) string {
	label := formatSiteGatewaySummaryLabel(gatewayNames)
	if label == "" {
		return prefix
	}
	return fmt.Sprintf("%s：%s", prefix, label)
}

func extractSiteBatchTitleSuffix(batchName string) string {
	trimmed := strings.TrimSpace(batchName)
	const prefix = "站点巡检："
	if !strings.HasPrefix(trimmed, prefix) {
		return ""
	}
	suffix := strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
	suffix = strings.TrimSpace(strings.TrimSuffix(suffix, "· 失败重试"))
	return suffix
}

func collectBatchItemModelSiteGatewayNames(items []*HostInspectionBatchItem) []string {
	seen := make(map[string]struct{})
	names := make([]string, 0)
	for _, item := range items {
		if item == nil {
			continue
		}
		name := strings.TrimSpace(item.SiteGatewayNameSnapshot)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	return names
}

func collectBatchSiteGatewayNames(items []*HostInspectionBatchItemVO) []string {
	seen := make(map[string]struct{})
	names := make([]string, 0)
	for _, item := range items {
		if item == nil {
			continue
		}
		name := strings.TrimSpace(item.SiteGatewayName)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	return names
}

func collectSummarySiteGatewayNames(hosts []*HostInspectionHostSummaryVO) []string {
	seen := make(map[string]struct{})
	names := make([]string, 0)
	for _, item := range hosts {
		if item == nil {
			continue
		}
		name := strings.TrimSpace(item.SiteGatewayName)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	return names
}
