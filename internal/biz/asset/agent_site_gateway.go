package asset

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

const (
	siteEnrollmentTTL = 15 * time.Minute
	siteHeartbeatTTL  = 30 * time.Second
	siteTaskPending   = "pending"
	siteTaskRunning   = "running"
	siteTaskDone      = "done"
	siteTaskFailed    = "failed"
)

var (
	ErrSiteGatewayUnauthorized    = errors.New("站点网关身份无效或已停用")
	ErrSiteGatewayOffline         = errors.New("站点网关离线，请检查网关到 OpsCenter 的连接")
	ErrSiteGatewayAddressMismatch = errors.New("配置的站点 HTTPS 地址与 OpsCenter 的站点记录不一致")
	ErrSiteTaskLease              = errors.New("网关任务已过期或不属于当前执行者")
	ErrSiteGatewayNotFound        = errors.New("站点网关不存在")
	ErrSiteGatewayEnabled         = errors.New("请先停用站点网关后再删除")
	ErrSiteGatewayHasHosts        = errors.New("该站点网关仍绑定接入主机，请先全部改为直连后再删除")
	ErrSiteGatewayHasSelfHost     = errors.New("该站点网关仍关联本机资产，请先解除关联后再删除")
	ErrSiteGatewayUpgradeActive   = errors.New("该站点网关有升级任务正在处理，暂不能删除")
)

type AgentSiteGateway struct {
	ID              uint       `gorm:"primaryKey" json:"id"`
	Name            string     `gorm:"size:100;not null" json:"name"`
	URL             string     `gorm:"size:255;not null;uniqueIndex" json:"url"`
	Enabled         bool       `gorm:"not null" json:"enabled"`
	EnrollmentHash  *string    `gorm:"size:64;uniqueIndex" json:"-"`
	EnrollmentUntil *time.Time `json:"enrollmentUntil,omitempty"`
	RuntimeHash     *string    `gorm:"size:64;uniqueIndex" json:"-"`
	LastSeenAt      *time.Time `json:"lastSeenAt,omitempty"`
	Version         string     `gorm:"size:64" json:"version,omitempty"`
	UpdaterKey      string     `gorm:"size:64" json:"-"`
	UpdaterSeenAt   *time.Time `json:"-"`
	SelfHostID      *uint      `gorm:"uniqueIndex" json:"selfHostId,omitempty"`
	SelfReportAt    *time.Time `json:"selfReportAt,omitempty"`
	SelfRequestedAt *time.Time `json:"-"`
	DefaultGroupID  uint       `gorm:"column:default_group_id;not null;default:0;index" json:"defaultGroupId,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
}

func (AgentSiteGateway) TableName() string { return "asset_agent_site_gateways" }

func (g AgentSiteGateway) Online(now time.Time) bool {
	return g.Enabled && g.LastSeenAt != nil && now.Sub(*g.LastSeenAt) < siteHeartbeatTTL
}

type AgentSiteGatewayView struct {
	AgentSiteGateway
	Online               bool                        `json:"online"`
	HostCount            int64                       `json:"hostCount"`
	SupportsRDP          bool                        `json:"supportsRdp"`
	DefaultGroupName     string                      `json:"defaultGroupName,omitempty"`
	SelfHostName         string                      `json:"selfHostName,omitempty"`
	SelfHostIP           string                      `json:"selfHostIp,omitempty"`
	SelfHostRDPEnabled   bool                        `json:"selfHostRdpEnabled,omitempty"`
	SelfDesktopPreflight *SiteGatewayPreflightResult `json:"selfDesktopPreflight,omitempty"`
	UpgradeMode          string                      `json:"upgradeMode"`
	UpgradeVersion     string                   `json:"upgradeVersion,omitempty"`
	UpgradeReady       bool                     `json:"upgradeReady"`
	UpgradeBlockReason string                   `json:"upgradeBlockReason,omitempty"`
	UpdaterStatus      string                   `json:"updaterStatus,omitempty"`
	UpdaterContactAt   *time.Time               `json:"updaterContactAt,omitempty"`
	Upgrade            *AgentSiteGatewayUpgrade `json:"upgrade,omitempty"`
}

type SiteGatewayOption struct {
	ID               uint   `json:"id"`
	Name             string `json:"name"`
	Enabled          bool   `json:"enabled"`
	Online           bool   `json:"online"`
	HostCount        int64  `json:"hostCount"`
	DefaultGroupID   uint   `json:"defaultGroupId,omitempty"`
	DefaultGroupName string `json:"defaultGroupName,omitempty"`
	SelfHostID       *uint  `json:"selfHostId,omitempty"`
	SelfHostName     string `json:"selfHostName,omitempty"`
	SelfHostIP       string `json:"selfHostIp,omitempty"`
}

type SiteGatewaySaveRequest struct {
	Name            string `json:"name"`
	URL             string `json:"url"`
	DefaultGroupID  uint   `json:"defaultGroupId"`
	AutoCreateGroup bool   `json:"autoCreateGroup"`
	ParentGroupID   uint   `json:"parentGroupId"`
}

type AgentSiteTask struct {
	ID        uint      `gorm:"primaryKey"`
	GatewayID uint      `gorm:"not null;index:idx_agent_site_task_queue,priority:1"`
	HostID    uint      `gorm:"not null;index"`
	Action    string    `gorm:"size:32;not null"`
	Version   string    `gorm:"size:50"`
	Status    string    `gorm:"size:16;not null;index:idx_agent_site_task_queue,priority:2"`
	Deadline  time.Time `gorm:"not null;index:idx_agent_site_task_queue,priority:3"`
	LeaseHash string    `gorm:"size:64"`
	Error     string    `gorm:"size:500"`
	Snapshot  []byte    `gorm:"type:longblob"`
	CreatedAt time.Time
}

func (AgentSiteTask) TableName() string { return "asset_agent_site_tasks" }

type AgentSiteGatewayRepo interface {
	ListGateways(context.Context) ([]AgentSiteGateway, error)
	GetGateway(context.Context, uint) (*AgentSiteGateway, error)
	CreateGateway(context.Context, *AgentSiteGateway) error
	SetGatewayEnrollment(context.Context, uint, string, time.Time) error
	SetGatewayEnabled(context.Context, uint, bool) error
	DeleteGateway(context.Context, uint) error
	RedeemGatewayEnrollment(context.Context, string, string, string, time.Time) (*AgentSiteGateway, error)
	AuthenticateGateway(context.Context, string) (*AgentSiteGateway, error)
	TouchGateway(context.Context, uint, string, string, time.Time) error
	CountGatewayHosts(context.Context, uint) (int64, error)
	ListGatewayHosts(context.Context, uint) ([]Host, error)
	BindGatewayHost(context.Context, uint, uint) error
	SetSelfHost(context.Context, uint, uint) (uint, error)
	ListSelfGateways(context.Context, []uint) ([]AgentSiteGateway, error)
	RequestSelfCollection(context.Context, uint, uint, time.Time) error
	SaveSelfReport(context.Context, *AgentSiteGateway, *Host, *AssetHostInventory, time.Time) error

	CreateSiteTask(context.Context, *AgentSiteTask) error
	ClaimSiteTask(context.Context, uint, string, time.Time) (*AgentSiteTask, error)
	GetSiteTask(context.Context, uint) (*AgentSiteTask, error)
	CompleteSiteTask(context.Context, uint, uint, string, string, string, []byte, time.Time) error
	DeleteExpiredSiteTasks(context.Context, time.Time) error
}

type siteGatewayKey struct{}

func ContextWithSiteGateway(ctx context.Context, gateway *AgentSiteGateway) context.Context {
	return context.WithValue(ctx, siteGatewayKey{}, gateway)
}

func siteGatewayFromContext(ctx context.Context) *AgentSiteGateway {
	gateway, _ := ctx.Value(siteGatewayKey{}).(*AgentSiteGateway)
	return gateway
}

func checkAgentSiteGateway(ctx context.Context, host *Host) error {
	gateway := siteGatewayFromContext(ctx)
	if gateway == nil && host.AgentSiteGatewayID == 0 || gateway != nil && gateway.ID == host.AgentSiteGatewayID {
		return nil
	}
	return errors.New("请使用该主机绑定的 Agent 接入地址")
}

func (uc *AgentUseCase) SetSiteGatewayRepo(repo AgentSiteGatewayRepo) { uc.siteGatewayRepo = repo }

func (uc *AgentUseCase) SetAssetGroupUseCase(groupUC *AssetGroupUseCase) {
	uc.assetGroupUseCase = groupUC
}

type siteGatewayGroupRepo interface {
	UpdateGatewayMetadata(ctx context.Context, id uint, name string, defaultGroupID uint) error
}

func (uc *AgentUseCase) siteGatewayBaseURL(ctx context.Context, host *Host, fallback string) (string, error) {
	if host.AgentSiteGatewayID == 0 {
		return resolveAgentBaseURL(fallback), nil
	}
	gateway, err := uc.siteGatewayRepo.GetGateway(ctx, host.AgentSiteGatewayID)
	if err != nil || !gateway.Enabled {
		return "", errors.New("主机绑定的站点网关不可用")
	}
	return gateway.URL, nil
}

func (uc *AgentUseCase) ListSiteGateways(ctx context.Context) ([]AgentSiteGatewayView, error) {
	gateways, err := uc.siteGatewayRepo.ListGateways(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]AgentSiteGatewayView, 0, len(gateways))
	type selfPreflightKey struct {
		gatewayID uint
		hostID    uint
	}
	var selfDesktopPreflights map[selfPreflightKey]*SiteGatewayPreflightResult
	if uc.siteGatewayPreflightRepo != nil {
		if rows, err := uc.siteGatewayPreflightRepo.ListDesktopPreflights(ctx); err == nil && len(rows) > 0 {
			selfDesktopPreflights = make(map[selfPreflightKey]*SiteGatewayPreflightResult, len(rows))
			for _, row := range rows {
				if row.Status != SitePreflightStatusPassed && row.Status != SitePreflightStatusFailed {
					continue
				}
				selfDesktopPreflights[selfPreflightKey{gatewayID: row.GatewayID, hostID: row.HostID}] = &SiteGatewayPreflightResult{
					Status:    row.Status,
					Message:   row.Message,
					CheckedAt: row.CheckedAt,
				}
			}
		}
	}
	now := time.Now()
	groupNames := uc.loadAssetGroupNames(ctx)
	for _, gateway := range gateways {
		count, err := uc.siteGatewayRepo.CountGatewayHosts(ctx, gateway.ID)
		if err != nil {
			return nil, err
		}
		view := AgentSiteGatewayView{
			AgentSiteGateway: gateway,
			Online:           gateway.Online(now),
			HostCount:        count,
			SupportsRDP:      gateway.Online(now) && uc.siteGatewaySupportsRDP(&gateway, now),
			DefaultGroupName: groupNames[gateway.DefaultGroupID],
		}
		if view.DefaultGroupName == "" {
			view.DefaultGroupID = 0
		}
		if gateway.SelfHostID != nil {
			if host, err := uc.hostRepo.GetByID(ctx, *gateway.SelfHostID); err == nil {
				view.SelfHostName = host.Name
				view.SelfHostIP = host.IP
				view.SelfHostRDPEnabled = host.OSType == OSTypeWindows && host.DesktopEnabled
			}
			if selfDesktopPreflights != nil {
				view.SelfDesktopPreflight = selfDesktopPreflights[selfPreflightKey{gatewayID: gateway.ID, hostID: *gateway.SelfHostID}]
			}
		}
		list = append(list, view)
	}
	return list, nil
}

// ListSiteGatewayOptions returns site gateway metadata scoped to the caller's
// accessible hosts. A nil accessibleHostIDs slice means unrestricted admin scope.
func (uc *AgentUseCase) ListSiteGatewayOptions(ctx context.Context, accessibleHostIDs []uint) ([]SiteGatewayOption, error) {
	if uc.siteGatewayRepo == nil {
		return []SiteGatewayOption{}, nil
	}
	if accessibleHostIDs != nil && len(accessibleHostIDs) == 0 {
		return []SiteGatewayOption{}, nil
	}
	var allowed map[uint]struct{}
	if accessibleHostIDs != nil {
		allowed = make(map[uint]struct{}, len(accessibleHostIDs))
		for _, id := range accessibleHostIDs {
			allowed[id] = struct{}{}
		}
	}
	gateways, err := uc.siteGatewayRepo.ListGateways(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	groupNames := uc.loadAssetGroupNames(ctx)
	options := make([]SiteGatewayOption, 0, len(gateways))
	for _, gateway := range gateways {
		defaultGroupID := gateway.DefaultGroupID
		defaultGroupName := groupNames[defaultGroupID]
		if defaultGroupName == "" {
			defaultGroupID = 0
		}
		option := SiteGatewayOption{
			ID:               gateway.ID,
			Name:             gateway.Name,
			Enabled:          gateway.Enabled,
			Online:           gateway.Online(now),
			DefaultGroupID:   defaultGroupID,
			DefaultGroupName: defaultGroupName,
		}
		if allowed == nil {
			count, err := uc.siteGatewayRepo.CountGatewayHosts(ctx, gateway.ID)
			if err != nil {
				return nil, err
			}
			option.HostCount = count
			if gateway.SelfHostID != nil {
				id := *gateway.SelfHostID
				option.SelfHostID = &id
				if uc.hostRepo != nil {
					if host, err := uc.hostRepo.GetByID(ctx, id); err == nil && host != nil && !host.DeletedAt.Valid {
						option.SelfHostName = host.Name
						option.SelfHostIP = host.IP
					}
				}
			}
			options = append(options, option)
			continue
		}
		hosts, err := uc.siteGatewayRepo.ListGatewayHosts(ctx, gateway.ID)
		if err != nil {
			return nil, err
		}
		var visibleCount int64
		for _, host := range hosts {
			if _, ok := allowed[host.ID]; ok {
				visibleCount++
			}
		}
		option.HostCount = visibleCount
		if gateway.SelfHostID != nil {
			if _, ok := allowed[*gateway.SelfHostID]; ok {
				id := *gateway.SelfHostID
				option.SelfHostID = &id
				if uc.hostRepo != nil {
					if host, err := uc.hostRepo.GetByID(ctx, id); err == nil && host != nil && !host.DeletedAt.Valid {
						option.SelfHostName = host.Name
						option.SelfHostIP = host.IP
					}
				}
			}
		}
		if option.HostCount > 0 || option.SelfHostID != nil {
			options = append(options, option)
		}
	}
	return options, nil
}

func (uc *AgentUseCase) CreateSiteGateway(ctx context.Context, name, address string) (*AgentSiteGateway, string, error) {
	return uc.CreateSiteGatewayWithGroup(ctx, SiteGatewaySaveRequest{Name: name, URL: address})
}

func (uc *AgentUseCase) CreateSiteGatewayWithGroup(ctx context.Context, req SiteGatewaySaveRequest) (*AgentSiteGateway, string, error) {
	name := strings.TrimSpace(req.Name)
	address, err := agentgateway.NormalizeHTTPSOrigin(req.URL)
	if err != nil || name == "" || len(name) > 100 || len(address) > 255 {
		return nil, "", errors.New("请输入网关名称和有效的内网 HTTPS 地址")
	}
	defaultGroupID, err := uc.resolveOrCreateGatewayGroup(ctx, name, req.DefaultGroupID, req.AutoCreateGroup, req.ParentGroupID)
	if err != nil {
		return nil, "", err
	}
	token := newSiteToken()
	hash := siteTokenHash(token)
	until := time.Now().Add(siteEnrollmentTTL)
	gateway := &AgentSiteGateway{
		Name:            name,
		URL:             address,
		Enabled:         true,
		EnrollmentHash:  &hash,
		EnrollmentUntil: &until,
		DefaultGroupID:  defaultGroupID,
	}
	if err := uc.siteGatewayRepo.CreateGateway(ctx, gateway); err != nil {
		return nil, "", err
	}
	return gateway, token, nil
}

func (uc *AgentUseCase) UpdateSiteGateway(ctx context.Context, id uint, req SiteGatewaySaveRequest) (*AgentSiteGateway, error) {
	gateway, err := uc.siteGatewayRepo.GetGateway(ctx, id)
	if err != nil || gateway == nil {
		return nil, ErrSiteGatewayNotFound
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = gateway.Name
	}
	if len(name) > 100 {
		return nil, errors.New("网关名称长度不能超过 100 个字符")
	}
	defaultGroupID, err := uc.resolveOrCreateGatewayGroup(ctx, name, req.DefaultGroupID, req.AutoCreateGroup, req.ParentGroupID)
	if err != nil {
		return nil, err
	}
	if updater, ok := uc.siteGatewayRepo.(siteGatewayGroupRepo); ok {
		if err := updater.UpdateGatewayMetadata(ctx, id, name, defaultGroupID); err != nil {
			return nil, err
		}
	}
	gateway.Name = name
	gateway.DefaultGroupID = defaultGroupID
	return gateway, nil
}

func (uc *AgentUseCase) SyncSiteGatewayHostsToDefaultGroup(ctx context.Context, id uint, onlyUngrouped bool, authorizeMove func(hostID, targetGroupID uint) error) (int, int, error) {
	gateway, err := uc.siteGatewayRepo.GetGateway(ctx, id)
	if err != nil || gateway == nil {
		return 0, 0, ErrSiteGatewayNotFound
	}
	groupNames := uc.loadAssetGroupNames(ctx)
	if gateway.DefaultGroupID == 0 || groupNames[gateway.DefaultGroupID] == "" {
		return 0, 0, errors.New("该站点网关尚未绑定有效的默认资产分组")
	}
	members, err := uc.siteGatewayRepo.ListGatewayHosts(ctx, id)
	if err != nil {
		return 0, 0, err
	}
	hostIDs := make([]uint, 0, len(members)+1)
	seen := make(map[uint]bool, len(members)+1)
	if gateway.SelfHostID != nil && *gateway.SelfHostID > 0 {
		seen[*gateway.SelfHostID] = true
		hostIDs = append(hostIDs, *gateway.SelfHostID)
	}
	for _, m := range members {
		if m.ID > 0 && !seen[m.ID] {
			seen[m.ID] = true
			hostIDs = append(hostIDs, m.ID)
		}
	}

	moved := 0
	total := 0
	for _, hostID := range hostIDs {
		host, hErr := uc.hostRepo.GetByID(ctx, hostID)
		if hErr != nil || host == nil {
			continue
		}
		total++
		if host.GroupID == gateway.DefaultGroupID {
			continue
		}
		isUngrouped := host.GroupID == 0 || groupNames[host.GroupID] == ""
		if onlyUngrouped && !isUngrouped {
			continue
		}
		if authorizeMove != nil {
			if err := authorizeMove(host.ID, gateway.DefaultGroupID); err != nil {
				return moved, total, err
			}
		}
		host.GroupID = gateway.DefaultGroupID
		if err := uc.hostRepo.UpdateFields(ctx, host, "GroupID"); err != nil {
			return moved, total, err
		}
		moved++
	}
	return moved, total, nil
}

func (uc *AgentUseCase) loadAssetGroupNames(ctx context.Context) map[uint]string {
	names := make(map[uint]string)
	if uc.assetGroupUseCase == nil || uc.assetGroupUseCase.groupRepo == nil {
		return names
	}
	groups, err := uc.assetGroupUseCase.groupRepo.GetAll(ctx)
	if err != nil {
		return names
	}
	for _, g := range groups {
		if g != nil {
			names[g.ID] = g.Name
		}
	}
	return names
}

func (uc *AgentUseCase) resolveOrCreateGatewayGroup(ctx context.Context, gatewayName string, defaultGroupID uint, autoCreate bool, parentGroupID uint) (uint, error) {
	if autoCreate && defaultGroupID == 0 {
		if uc.assetGroupUseCase == nil || uc.assetGroupUseCase.groupRepo == nil {
			return 0, errors.New("资产分组服务未初始化")
		}
		groups, err := uc.assetGroupUseCase.groupRepo.GetAll(ctx)
		if err != nil {
			return 0, err
		}
		for _, g := range groups {
			if g != nil && g.ParentID == parentGroupID && strings.EqualFold(strings.TrimSpace(g.Name), gatewayName) {
				return g.ID, nil
			}
		}
		newGroup := &AssetGroup{
			Name:        gatewayName,
			ParentID:    parentGroupID,
			Category:    AssetGroupCategorySite,
			Description: "站点网关自动关联资产分组",
			Status:      1,
		}
		if err := uc.assetGroupUseCase.Create(ctx, newGroup); err != nil {
			return 0, err
		}
		return newGroup.ID, nil
	}
	if defaultGroupID > 0 && uc.assetGroupUseCase != nil {
		if _, err := uc.assetGroupUseCase.GetByID(ctx, defaultGroupID); err != nil {
			return 0, errors.New("所选默认资产分组不存在")
		}
	}
	return defaultGroupID, nil
}

func (uc *AgentUseCase) AutoAssignGatewayDefaultGroupIfUngrouped(ctx context.Context, gatewayID, hostID uint, allowMove func(targetGroupID uint) bool) {
	if gatewayID == 0 || hostID == 0 || uc.siteGatewayRepo == nil || uc.hostRepo == nil {
		return
	}
	gateway, err := uc.siteGatewayRepo.GetGateway(ctx, gatewayID)
	if err != nil || gateway == nil || gateway.DefaultGroupID == 0 {
		return
	}
	groupNames := uc.loadAssetGroupNames(ctx)
	if len(groupNames) > 0 && groupNames[gateway.DefaultGroupID] == "" {
		return
	}
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil || host == nil {
		return
	}
	isUngrouped := host.GroupID == 0 || (len(groupNames) > 0 && groupNames[host.GroupID] == "")
	if !isUngrouped {
		return
	}
	if allowMove != nil && !allowMove(gateway.DefaultGroupID) {
		return
	}
	host.GroupID = gateway.DefaultGroupID
	_ = uc.hostRepo.UpdateFields(ctx, host, "GroupID")
}

func (uc *AgentUseCase) RotateSiteGateway(ctx context.Context, id uint) (string, time.Time, error) {
	token := newSiteToken()
	until := time.Now().Add(siteEnrollmentTTL)
	return token, until, uc.siteGatewayRepo.SetGatewayEnrollment(ctx, id, siteTokenHash(token), until)
}

func (uc *AgentUseCase) EnableSiteGateway(ctx context.Context, id uint, enabled bool) error {
	if err := uc.siteGatewayRepo.SetGatewayEnabled(ctx, id, enabled); err != nil {
		return err
	}
	if !enabled {
		uc.siteTerminals.closeGateway(id)
		uc.clearGatewayPreflights(ctx, id)
	}
	return nil
}

func (uc *AgentUseCase) DeleteSiteGateway(ctx context.Context, id uint) error {
	if uc.siteGatewayRepo == nil {
		return ErrSiteGatewayNotFound
	}
	if err := uc.siteGatewayRepo.DeleteGateway(ctx, id); err != nil {
		return err
	}
	uc.siteTerminals.closeGateway(id)
	uc.siteRDPCapabilities.Delete(id)
	uc.siteFileCapabilities.Delete(id)
	uc.siteSelfProcessCapabilities.Delete(id)
	return nil
}

type siteSelfProcessCapability struct {
	runtimeHash string
	supported   bool
	seenAt      time.Time
}

func (uc *AgentUseCase) SetSiteSelfProcessCapability(gateway *AgentSiteGateway, supported bool) {
	if uc == nil || gateway == nil || gateway.RuntimeHash == nil {
		return
	}
	uc.siteSelfProcessCapabilities.Store(gateway.ID, siteSelfProcessCapability{
		runtimeHash: *gateway.RuntimeHash,
		supported:   supported,
		seenAt:      time.Now(),
	})
}

func (uc *AgentUseCase) siteGatewaySupportsSelfProcessSnapshot(gateway *AgentSiteGateway, now time.Time) (supported bool, known bool) {
	if uc == nil || gateway == nil || gateway.RuntimeHash == nil {
		return false, false
	}
	raw, ok := uc.siteSelfProcessCapabilities.Load(gateway.ID)
	if !ok {
		return false, false
	}
	capState, ok := raw.(siteSelfProcessCapability)
	if !ok || capState.runtimeHash != *gateway.RuntimeHash || now.Sub(capState.seenAt) >= siteHeartbeatTTL {
		return false, false
	}
	return capState.supported, true
}

func (uc *AgentUseCase) EnrollSiteGateway(ctx context.Context, enrollment, siteURL string) (*agentgateway.Identity, error) {
	if !validSiteToken(enrollment) {
		return nil, ErrSiteGatewayUnauthorized
	}
	if siteURL != "" {
		var err error
		siteURL, err = agentgateway.NormalizeHTTPSOrigin(siteURL)
		if err != nil {
			return nil, ErrSiteGatewayAddressMismatch
		}
	}
	token := newSiteToken()
	gateway, err := uc.siteGatewayRepo.RedeemGatewayEnrollment(ctx, siteTokenHash(enrollment), siteTokenHash(token), siteURL, time.Now())
	if err != nil {
		return nil, err
	}
	uc.siteTerminals.closeGateway(gateway.ID)
	return &agentgateway.Identity{ID: gateway.ID, URL: gateway.URL, Token: token}, nil
}

func (uc *AgentUseCase) AuthenticateSiteGateway(ctx context.Context, token string) (*AgentSiteGateway, error) {
	if uc.siteGatewayRepo == nil || !validSiteToken(token) {
		return nil, ErrSiteGatewayUnauthorized
	}
	return uc.siteGatewayRepo.AuthenticateGateway(ctx, siteTokenHash(token))
}

func (uc *AgentUseCase) BindSiteGatewayHost(ctx context.Context, hostID, gatewayID uint) error {
	_, err := uc.withAgentOperation(ctx, hostID, func(runCtx context.Context) (*AgentJobVO, error) {
		host, err := uc.hostRepo.GetByID(runCtx, hostID)
		if err != nil || host.AgentSiteGatewayID == gatewayID {
			return nil, err
		}
		if gatewayID != 0 {
			if err := uc.checkGatewaySelfCollection(runCtx, hostID); err != nil {
				return nil, err
			}
			if _, err := gatewayTargetIP(host.IP); err != nil {
				return nil, err
			}
			gateway, err := uc.siteGatewayRepo.GetGateway(runCtx, gatewayID)
			if err != nil || !gateway.Enabled {
				return nil, errors.New("站点网关不存在或已停用")
			}
		}
		if err := uc.siteGatewayRepo.BindGatewayHost(runCtx, hostID, gatewayID); err != nil {
			return nil, err
		}
		if gatewayID != 0 {
			uc.AutoAssignGatewayDefaultGroupIfUngrouped(runCtx, gatewayID, hostID, nil)
		}
		uc.clearHostPreflights(runCtx, hostID)
		uc.siteTerminals.closeHost(hostID)
		if gatewayID != 0 {
			return nil, uc.removePrometheusTarget(hostID)
		}
		return nil, nil
	})
	return err
}

func (uc *AgentUseCase) SiteGatewayHosts(ctx context.Context, id uint) ([]Host, error) {
	return uc.siteGatewayRepo.ListGatewayHosts(ctx, id)
}

func (uc *AgentUseCase) RunSiteGatewayPreflight(ctx context.Context, hostID uint) error {
	host, err := uc.hostRepo.GetByID(ctx, hostID)
	if err != nil {
		return err
	}
	_, err = uc.runSiteTask(ctx, host, agentgateway.ActionPreflight, "")
	if host.AgentSiteGatewayID != 0 {
		if err == nil {
			saveSitePreflightRecord(ctx, uc.siteGatewayPreflightRepo, host.AgentSiteGatewayID, host.ID, SitePreflightKindMaintenance, SitePreflightStatusPassed, "维护连接和站点 HTTPS 回连检查通过。")
		} else {
			saveSitePreflightRecord(ctx, uc.siteGatewayPreflightRepo, host.AgentSiteGatewayID, host.ID, SitePreflightKindMaintenance, SitePreflightStatusFailed, err.Error())
		}
	}
	return err
}

func (uc *AgentUseCase) runSiteTask(ctx context.Context, host *Host, action, version string) ([]byte, error) {
	if host.AgentSiteGatewayID == 0 || uc.siteGatewayRepo == nil {
		return nil, errors.New("主机未绑定站点网关")
	}
	gateway, err := uc.siteGatewayRepo.GetGateway(ctx, host.AgentSiteGatewayID)
	if err != nil || !gateway.Online(time.Now()) {
		return nil, ErrSiteGatewayOffline
	}
	return uc.executeSiteGatewayTask(ctx, gateway, host, action, version)
}

func (uc *AgentUseCase) runSiteSelfProcessSnapshot(ctx context.Context, gateway *AgentSiteGateway, host *Host) ([]byte, error) {
	if gateway == nil || host == nil || uc.siteGatewayRepo == nil {
		return nil, ErrSiteGatewayOffline
	}
	current, err := uc.siteGatewayRepo.GetGateway(ctx, gateway.ID)
	if err != nil || current == nil || !current.Online(time.Now()) {
		return nil, ErrSiteGatewayOffline
	}
	if current.SelfHostID == nil || *current.SelfHostID != host.ID {
		return nil, ErrGatewaySelfHost
	}
	if supported, known := uc.siteGatewaySupportsSelfProcessSnapshot(current, time.Now()); known && !supported {
		return nil, errors.New("站点网关当前版本暂不支持本机全量进程采集，请升级站点网关")
	}
	return uc.executeSiteGatewayTask(ctx, current, host, agentgateway.ActionSelfProcessSnapshot, "")
}

func (uc *AgentUseCase) executeSiteGatewayTask(ctx context.Context, gateway *AgentSiteGateway, host *Host, action, version string) ([]byte, error) {
	limit := 20 * time.Second
	if action == agentgateway.ActionPreflight {
		limit = 25 * time.Second
	} else if action == agentgateway.ActionProcessSnapshot || action == agentgateway.ActionSelfProcessSnapshot {
		// Allow for polling, up to 20 seconds of Agent/gateway sampling and the result upload.
		limit = 35 * time.Second
	} else if action == agentgateway.ActionInstall {
		limit = 5 * time.Minute
	} else if action == agentgateway.ActionUpgrade {
		limit = 8 * time.Minute
	}
	taskCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	deadline, _ := taskCtx.Deadline()
	task := &AgentSiteTask{GatewayID: gateway.ID, HostID: host.ID, Action: action, Version: version, Status: siteTaskPending, Deadline: deadline}
	if err := uc.siteGatewayRepo.CreateSiteTask(taskCtx, task); err != nil {
		return nil, err
	}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-taskCtx.Done():
			return nil, fmt.Errorf("主机 %s 的网关任务未在期限内回执，请核对节点状态后重试", host.IP)
		case <-ticker.C:
			result, err := uc.siteGatewayRepo.GetSiteTask(taskCtx, task.ID)
			if err != nil {
				return nil, err
			}
			switch result.Status {
			case siteTaskDone:
				return result.Snapshot, nil
			case siteTaskFailed:
				return nil, errors.New(result.Error)
			}
		}
	}
}

func (uc *AgentUseCase) ClaimSiteGatewayTask(ctx context.Context, gateway *AgentSiteGateway) (*agentgateway.Assignment, error) {
	now := time.Now()
	lease := newSiteToken()
	hash := siteTokenHash(lease)
	task, err := uc.siteGatewayRepo.ClaimSiteTask(ctx, gateway.ID, hash, now)
	if err != nil || task == nil {
		return nil, err
	}
	assignment, err := uc.siteTaskAssignment(ctx, gateway, task, lease)
	if err != nil {
		return nil, uc.siteGatewayRepo.CompleteSiteTask(ctx, gateway.ID, task.ID, hash, siteTaskFailed, err.Error(), nil, time.Now())
	}
	return assignment, nil
}

func (uc *AgentUseCase) TouchSiteGateway(ctx context.Context, gateway *AgentSiteGateway, version string) error {
	if gateway.RuntimeHash == nil {
		return ErrSiteGatewayUnauthorized
	}
	return uc.siteGatewayRepo.TouchGateway(ctx, gateway.ID, *gateway.RuntimeHash, version, time.Now())
}

func (uc *AgentUseCase) SiteGatewayMetricTargets(ctx context.Context, gatewayID uint) ([]agentgateway.MetricTarget, error) {
	hosts, err := uc.siteGatewayRepo.ListGatewayHosts(ctx, gatewayID)
	if err != nil {
		return nil, err
	}
	site := strconv.FormatUint(uint64(gatewayID), 10)
	targets := make([]agentgateway.MetricTarget, 0, len(hosts))
	for _, host := range hosts {
		ip, err := gatewayTargetIP(host.IP)
		if err != nil || host.AgentID == "" || host.AgentLastReportAt == nil || host.AgentPort <= 0 || host.AgentPort > 65535 {
			continue
		}
		targets = append(targets, agentgateway.MetricTarget{
			Targets: []string{net.JoinHostPort(ip, strconv.Itoa(host.AgentPort))},
			Labels: map[string]string{"host_id": strconv.FormatUint(uint64(host.ID), 10), "host_name": host.Name,
				"os_type": host.OSType, agentgateway.MetricGatewayLabel: site},
		})
	}
	return targets, nil
}

func (uc *AgentUseCase) siteTaskAssignment(ctx context.Context, gateway *AgentSiteGateway, task *AgentSiteTask, lease string) (*agentgateway.Assignment, error) {
	host, err := uc.hostRepo.GetByID(ctx, task.HostID)
	if err != nil {
		return nil, errors.New("主机已移出当前站点")
	}
	if task.Action == agentgateway.ActionSelfProcessSnapshot {
		if gateway.SelfHostID == nil || *gateway.SelfHostID != host.ID {
			return nil, ErrGatewaySelfHost
		}
		address, _ := gatewayTargetIP(host.IP)
		return &agentgateway.Assignment{
			ID:       task.ID,
			Lease:    lease,
			Deadline: task.Deadline,
			Action:   task.Action,
			HostID:   host.ID,
			SiteURL:  gateway.URL,
			Target:   agentgateway.Target{Address: address, Port: 1, OS: host.OSType},
		}, nil
	}
	if host.AgentSiteGatewayID != gateway.ID {
		return nil, errors.New("主机已移出当前站点")
	}
	address, err := gatewayTargetIP(host.IP)
	if err != nil {
		return nil, err
	}
	assignment := &agentgateway.Assignment{ID: task.ID, Lease: lease, Deadline: task.Deadline, Action: task.Action, SiteURL: gateway.URL, Version: task.Version}
	assignment.Target = agentgateway.Target{Address: address, OS: host.OSType}
	if task.Action == agentgateway.ActionSnapshot || task.Action == agentgateway.ActionProcessSnapshot {
		agent, err := uc.agentRepo.GetByHostID(ctx, host.ID)
		if err != nil || agent.AgentID == "" || agent.AgentID != host.AgentID {
			return nil, errors.New("主机尚未注册 Agent")
		}
		assignment.Target.Port = firstPositive(agent.ListenPort, host.AgentPort, uc.agentCfg.GetDefaultListenPort())
		assignment.SnapshotToken, err = decryptAgentSecret(uc.signingKey, agent.AccessToken)
		if err != nil || assignment.SnapshotToken == "" {
			return nil, errors.New("无法读取主机 Agent 访问凭据")
		}
		return assignment, nil
	}
	if err := uc.configureSiteMaintenanceTarget(ctx, host, &assignment.Target); err != nil {
		return nil, err
	}
	switch task.Action {
	case agentgateway.ActionPreflight:
	case agentgateway.ActionInstall:
		assignment.InstallToken, _, err = uc.generateRegisterToken(host.ID)
	case agentgateway.ActionUpgrade:
		err = uc.prepareSiteUpgrade(ctx, host, assignment)
	default:
		return nil, errors.New("未知站点任务")
	}
	return assignment, err
}

func (uc *AgentUseCase) configureSiteMaintenanceTarget(ctx context.Context, host *Host, target *agentgateway.Target) error {
	switch host.OSType {
	case OSTypeLinux:
		sshHost, credential, err := uc.resolveLinuxDeployTarget(ctx, host)
		if err != nil {
			return fmt.Errorf("主机 %s 的 SSH 维护配置不可用: %w", host.IP, err)
		}
		target.Port, target.Username, target.Password = sshHost.Port, sshHost.SSHUser, credential.Password
		target.Key, target.Passphrase = credential.PrivateKey, credential.Passphrase
	case OSTypeWindows:
		winHost, credential, err := uc.resolveWindowsDeployTarget(ctx, host)
		if err != nil {
			return fmt.Errorf("主机 %s 的 WinRM 维护配置不可用: %w", host.IP, err)
		}
		if winHost.ManagementPort != 5986 {
			return fmt.Errorf("主机 %s 当前维护端口为 %d，站点维护要求 WinRM HTTPS（5986）", host.IP, winHost.ManagementPort)
		}
		username := formatWinRMUsername(credential)
		if username == "" || credential.Password == "" {
			return fmt.Errorf("主机 %s 请绑定有效的 WinRM 密码凭据", host.IP)
		}
		target.Port, target.Username, target.Password = winHost.ManagementPort, username, credential.Password
	default:
		return errors.New("当前操作系统不支持站点维护")
	}
	return nil
}

func (uc *AgentUseCase) prepareSiteUpgrade(ctx context.Context, host *Host, assignment *agentgateway.Assignment) error {
	if assignment.Version != agentVersionCurrent {
		return errors.New("目标版本已变化，请重新发起升级")
	}
	agent, err := uc.agentRepo.GetByHostID(ctx, host.ID)
	if err != nil {
		return errors.New("主机尚未安装 Agent")
	}
	home := defaultString(agent.InstallPath, defaultAgentInstallPath(host, uc.agentCfg))
	assignment.Service = defaultString(agent.ServiceName, defaultAgentServiceName(host, uc.agentCfg))
	if host.OSType == OSTypeWindows {
		assignment.BinaryPath = strings.TrimRight(home, `\`) + `\opshub-agent.exe`
		assignment.Packages, err = uc.windowsAgentBundles()
		return err
	}
	assignment.BinaryPath = path.Join(home, uc.agentCfg.GetBinaryName())
	return nil
}

func (uc *AgentUseCase) CompleteSiteGatewayTask(ctx context.Context, gatewayID, taskID uint, result agentgateway.Result) error {
	if !validSiteToken(result.Lease) || len(result.Error) > 500 || len(result.Snapshot) > agentgateway.MaxSnapshotBytes {
		return ErrSiteTaskLease
	}
	task, err := uc.siteGatewayRepo.GetSiteTask(ctx, taskID)
	if err != nil || task.GatewayID != gatewayID {
		return ErrSiteTaskLease
	}
	status := siteTaskDone
	if result.Error != "" {
		if task.Action == agentgateway.ActionProcessSnapshot && result.Error == agentgateway.UnsupportedTaskError {
			result.Error = "站点网关版本暂不支持全量进程采集，请升级站点网关"
		} else if task.Action == agentgateway.ActionSelfProcessSnapshot && (result.Error == agentgateway.UnsupportedTaskError || strings.Contains(result.Error, "授权网段")) {
			result.Error = "站点网关当前版本暂不支持本机全量进程采集，请升级站点网关"
		}
		status = siteTaskFailed
		result.Snapshot = nil
	} else if task.Action == agentgateway.ActionSnapshot {
		var snapshot AgentReportRequest
		if json.Unmarshal(result.Snapshot, &snapshot) != nil || strings.TrimSpace(snapshot.Version) == "" {
			return errors.New("无效的 Agent 快照")
		}
	} else if task.Action == agentgateway.ActionProcessSnapshot || task.Action == agentgateway.ActionSelfProcessSnapshot {
		snapshot, err := decodeProcessSnapshotPayload(result.Snapshot)
		if err == nil {
			result.Snapshot, err = encodeSiteProcessSnapshot(snapshot)
		}
		if err != nil {
			status = siteTaskFailed
			result.Error = err.Error()
			result.Snapshot = nil
		}
	} else {
		result.Snapshot = nil
	}
	return uc.siteGatewayRepo.CompleteSiteTask(ctx, gatewayID, taskID, siteTokenHash(result.Lease), status, result.Error, result.Snapshot, time.Now())
}

func (uc *AgentUseCase) PruneSiteGatewayTasks(ctx context.Context) error {
	return uc.siteGatewayRepo.DeleteExpiredSiteTasks(ctx, time.Now().Add(-24*time.Hour))
}

func newSiteToken() string {
	var bytes [32]byte
	_, _ = rand.Read(bytes[:]) // crypto/rand.Read never returns an error on supported Go versions.
	return base64.RawURLEncoding.EncodeToString(bytes[:])
}

func validSiteToken(token string) bool {
	if len(token) != 43 {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(token)
	return err == nil
}

func siteTokenHash(token string) string {
	value := sha256.Sum256([]byte(token))
	return hex.EncodeToString(value[:])
}

func gatewayTargetIP(raw string) (string, error) {
	ip, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil || ip.Zone() != "" || !ip.IsGlobalUnicast() {
		return "", errors.New("站点主机需要可路由的数字 IP 地址")
	}
	return ip.Unmap().String(), nil
}
