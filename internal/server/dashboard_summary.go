package server

import (
	"context"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	auditbiz "github.com/ydcloud-dy/opshub/internal/biz/audit"
	databasemodel "github.com/ydcloud-dy/opshub/internal/biz/database"
	mfamodel "github.com/ydcloud-dy/opshub/internal/biz/mfa"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
	k8smodels "github.com/ydcloud-dy/opshub/plugins/kubernetes/data/models"
	sslcertmodel "github.com/ydcloud-dy/opshub/plugins/ssl-cert/model"
	taskmodel "github.com/ydcloud-dy/opshub/plugins/task/model"
	"gorm.io/gorm"
)

type DashboardAccountSecurity struct {
	MFAEnabled             bool `json:"mfaEnabled"`
	ExpiringPersonalGrants int  `json:"expiringPersonalGrants"`
	IsPlatformAdmin        bool `json:"isPlatformAdmin"`
}

type DashboardComputeDomain struct {
	Authorized     bool  `json:"authorized"`
	TotalHosts     int64 `json:"totalHosts"`
	OnlineHosts    int64 `json:"onlineHosts"`
	OfflineHosts   int64 `json:"offlineHosts"`
	LinuxHosts     int64 `json:"linuxHosts"`
	WindowsHosts   int64 `json:"windowsHosts"`
	TotalGateways  int64 `json:"totalGateways"`
	OnlineGateways int64 `json:"onlineGateways"`
	TotalAgents    int64 `json:"totalAgents"`
	HealthyAgents  int64 `json:"healthyAgents"`
}

type DashboardKubernetesDomain struct {
	Authorized       bool  `json:"authorized"`
	TotalClusters    int64 `json:"totalClusters"`
	HealthyClusters  int64 `json:"healthyClusters"`
	AbnormalClusters int64 `json:"abnormalClusters"`
	TotalNodes       int64 `json:"totalNodes"`
	TotalPods        int64 `json:"totalPods"`
}

type DashboardDataVirtDomain struct {
	Authorized          bool             `json:"authorized"`
	DatabasesAuthorized bool             `json:"databasesAuthorized"`
	TotalDatabases      int64            `json:"totalDatabases"`
	EnabledDatabases    int64            `json:"enabledDatabases"`
	EngineBreakdown     map[string]int64 `json:"engineBreakdown,omitempty"`
	VirtAuthorized      bool             `json:"virtAuthorized"`
	TotalVirtPlatforms  int64            `json:"totalVirtPlatforms"`
	TotalVirtGuests     int64            `json:"totalVirtGuests"`
}

type DashboardNetworkCertDomain struct {
	Authorized            bool  `json:"authorized"`
	NetworkAuthorized     bool  `json:"networkAuthorized"`
	TotalNetworkDevices   int64 `json:"totalNetworkDevices"`
	FirewallCount         int64 `json:"firewallCount"`
	SwitchRouterCount     int64 `json:"switchRouterCount"`
	SSLAuthorized         bool  `json:"sslAuthorized"`
	TotalCertificates     int64 `json:"totalCertificates"`
	ExpiringCertificates  int64 `json:"expiringCertificates"`
	CredentialsAuthorized bool  `json:"credentialsAuthorized"`
	TotalCredentials      int64 `json:"totalCredentials"`
	RiskCredentials       int64 `json:"riskCredentials"`
}

type DashboardCloudBillingDomain struct {
	Authorized           bool    `json:"authorized"`
	CloudAuthorized      bool    `json:"cloudAuthorized"`
	TotalCloudAccounts   int64   `json:"totalCloudAccounts"`
	EnabledCloudAccounts int64   `json:"enabledCloudAccounts"`
	BillingAuthorized    bool    `json:"billingAuthorized"`
	BillingMonth         string  `json:"billingMonth"`
	MonthlyAmount        float64 `json:"monthlyAmount"`
	Currency             string  `json:"currency"`
}

type DashboardOperationsDomain struct {
	Authorized       bool  `json:"authorized"`
	InspectionsAuth  bool  `json:"inspectionsAuthorized"`
	InspectedHosts7d int64 `json:"inspectedHosts7d"`
	RiskHosts7d      int64 `json:"riskHosts7d"`
	TotalReports7d   int64 `json:"totalReports7d"`
	TasksAuth        bool  `json:"tasksAuthorized"`
	TotalTasks7d     int64 `json:"totalTasks7d"`
	SuccessTasks7d   int64 `json:"successTasks7d"`
	FailedTasks7d    int64 `json:"failedTasks7d"`
}

type DashboardDomains struct {
	Compute         DashboardComputeDomain      `json:"compute"`
	Kubernetes      DashboardKubernetesDomain   `json:"kubernetes"`
	DataAndVirt     DashboardDataVirtDomain     `json:"dataAndVirt"`
	NetworkAndCerts DashboardNetworkCertDomain  `json:"networkAndCerts"`
	CloudAndBilling DashboardCloudBillingDomain `json:"cloudAndBilling"`
	Operations      DashboardOperationsDomain   `json:"operations"`
}

type DashboardGovernanceItem struct {
	Key           string            `json:"key"`
	Category      string            `json:"category"`
	CategoryLabel string            `json:"categoryLabel"`
	Severity      string            `json:"severity"`
	Title         string            `json:"title"`
	Target        string            `json:"target"`
	Detail        string            `json:"detail"`
	OccurredAt    string            `json:"occurredAt,omitempty"`
	JumpPath      string            `json:"jumpPath"`
	JumpQuery     map[string]string `json:"jumpQuery,omitempty"`
	HostID        uint              `json:"hostId,omitempty"`
	ClusterID     uint              `json:"clusterId,omitempty"`
	DatabaseID    uint              `json:"databaseId,omitempty"`
	sortPriority  int
	sortTime      time.Time
}

type DashboardDayPoint struct {
	Date      string `json:"date"`
	FullDate  string `json:"fullDate"`
	Total     int64  `json:"total"`
	Mutations int64  `json:"mutations"`
}

type DashboardAuditItem struct {
	ID          uint   `json:"id"`
	Username    string `json:"username"`
	Module      string `json:"module"`
	Action      string `json:"action"`
	Description string `json:"description"`
	Method      string `json:"method"`
	Status      int    `json:"status"`
	CreatedAt   string `json:"createdAt"`
}

type DashboardActivityPulse struct {
	Authorized     bool                 `json:"authorized"`
	TodayTotal     int64                `json:"todayTotal"`
	TodayMutations int64                `json:"todayMutations"`
	WeekTotal      int64                `json:"weekTotal"`
	WeekMutations  int64                `json:"weekMutations"`
	Trend          []DashboardDayPoint  `json:"trend"`
	RecentChanges  []DashboardAuditItem `json:"recentChanges"`
}

type DashboardFootprintItem struct {
	Key       string `json:"key"`
	Kind      string `json:"kind"`
	KindLabel string `json:"kindLabel"`
	Title     string `json:"title"`
	Subtitle  string `json:"subtitle"`
	Status    string `json:"status"`
	Timestamp string `json:"timestamp"`
	JumpPath  string `json:"jumpPath"`
	HostID    uint   `json:"hostId,omitempty"`
	sortTime  time.Time
}

type DashboardSummaryResponse struct {
	GeneratedAt      string                    `json:"generatedAt"`
	AccountSecurity  DashboardAccountSecurity  `json:"accountSecurity"`
	Domains          DashboardDomains          `json:"domains"`
	Governance       []DashboardGovernanceItem `json:"governance"`
	ActivityPulse    DashboardActivityPulse    `json:"activityPulse"`
	RecentFootprints []DashboardFootprintItem  `json:"recentFootprints"`
}

type dashboardActor struct {
	UserID            uint
	IsPlatformAdmin   bool
	CanManageAllHosts bool
	AllowedHostIDs    []uint

	CanHosts           bool
	CanAgents          bool
	CanHostInspections bool
	CanNetworkDevices  bool
	CanCredentials     bool
	CanCloudAccounts   bool
	CanCloudBilling    bool
	CanDatabases       bool
	CanVirtualization  bool
	CanOperationLogs   bool
	CanKubernetes      bool
	CanSSLCerts        bool
	CanTasks           bool
}

type DashboardSummaryHandler struct {
	db            *gorm.DB
	auth          *rbacservice.AuthMiddleware
	roles         rbacbiz.RoleRepo
	assetPerms    rbacbiz.AssetPermissionRepo
	pluginEnabled func(name string) bool
	nowFunc       func() time.Time
}

func NewDashboardSummaryHandler(
	db *gorm.DB,
	auth *rbacservice.AuthMiddleware,
	pluginEnabled func(name string) bool,
) *DashboardSummaryHandler {
	return &DashboardSummaryHandler{
		db:            db,
		auth:          auth,
		roles:         rbacdata.NewRoleRepo(db),
		assetPerms:    rbacdata.NewAssetPermissionRepo(db),
		pluginEnabled: pluginEnabled,
		nowFunc:       time.Now,
	}
}

func (h *DashboardSummaryHandler) isPluginEnabled(name string) bool {
	if h.pluginEnabled == nil {
		return true
	}
	return h.pluginEnabled(name)
}

func (h *DashboardSummaryHandler) resolveActor(ctx context.Context, userID uint) (dashboardActor, int, string) {
	if userID == 0 {
		return dashboardActor{}, http.StatusUnauthorized, "未登录"
	}
	active, err := rbacdata.IsActiveUser(ctx, h.db, userID)
	if err != nil {
		return dashboardActor{}, http.StatusInternalServerError, "账号状态校验失败"
	}
	if !active {
		return dashboardActor{}, http.StatusForbidden, "账号已禁用"
	}

	roles, err := h.roles.GetByUserID(ctx, userID)
	if err != nil {
		return dashboardActor{}, http.StatusInternalServerError, "读取角色权限失败"
	}

	isPlatformAdmin := rbacbiz.HasPlatformAction(roles, rbacbiz.ActionPlatformAdminister)
	canManageAllHosts := isPlatformAdmin || rbacbiz.HasPlatformAction(roles, rbacbiz.ActionHostManageAll)

	var allowedHostIDs []uint
	if !canManageAllHosts && h.assetPerms != nil {
		ids, permErr := h.assetPerms.GetUserAccessibleHostIDsWithPermission(ctx, userID, rbacbiz.PermissionView)
		if permErr == nil && ids != nil {
			allowedHostIDs = ids
		} else {
			allowedHostIDs = []uint{}
		}
	}

	hasPerm := func(codes ...string) bool {
		if isPlatformAdmin {
			return true
		}
		if h.auth == nil {
			return false
		}
		for _, code := range codes {
			if ok, checkErr := h.auth.HasMenuPermission(ctx, userID, code); checkErr == nil && ok {
				return true
			}
		}
		return false
	}

	return dashboardActor{
		UserID:             userID,
		IsPlatformAdmin:    isPlatformAdmin,
		CanManageAllHosts:  canManageAllHosts,
		AllowedHostIDs:     allowedHostIDs,
		CanHosts:           hasPerm("host-management"),
		CanAgents:          hasPerm("asset-agents"),
		CanHostInspections: hasPerm("asset_host_inspections"),
		CanNetworkDevices:  hasPerm(assetbiz.NetworkDeviceMenuCode, assetbiz.NetworkDeviceMonitorMenuCode),
		CanCredentials:     hasPerm("credential:view"),
		CanCloudAccounts:   hasPerm("cloud-accounts"),
		CanCloudBilling:    hasPerm("asset:billing:view"),
		CanDatabases:       hasPerm("database:instance:view"),
		CanVirtualization:  isPlatformAdmin,
		CanOperationLogs:   hasPerm("operation-logs"),
		CanKubernetes:      h.isPluginEnabled("kubernetes") && hasPerm("_kubernetes_kubernetes_clusters", "_kubernetes_kubernetes_explorer", "_kubernetes_kubernetes_applications"),
		CanSSLCerts:        h.isPluginEnabled("ssl-cert") && hasPerm("_ssl_cert_ssl_cert_certificates", "_ssl-cert_ssl-cert_certificates"),
		CanTasks:           h.isPluginEnabled("task") && hasPerm("_task_task_execute", "_task_task_execution_history"),
	}, 0, ""
}

func (h *DashboardSummaryHandler) GetSummary(c *gin.Context) {
	ctx := c.Request.Context()
	userID := rbacservice.GetUserID(c)
	actor, errCode, errMsg := h.resolveActor(ctx, userID)
	if errCode != 0 {
		response.ErrorCode(c, errCode, errMsg)
		return
	}

	summary := h.buildSummary(ctx, actor)
	response.Success(c, summary)
}

func (h *DashboardSummaryHandler) buildSummary(ctx context.Context, actor dashboardActor) DashboardSummaryResponse {
	now := h.nowFunc()
	out := DashboardSummaryResponse{
		GeneratedAt:      now.Format(time.RFC3339),
		Governance:       make([]DashboardGovernanceItem, 0),
		RecentFootprints: make([]DashboardFootprintItem, 0),
		ActivityPulse: DashboardActivityPulse{
			Trend:         buildEmptySevenDayTrend(now),
			RecentChanges: make([]DashboardAuditItem, 0),
		},
	}

	var mu sync.Mutex
	addGov := func(items ...DashboardGovernanceItem) {
		if len(items) == 0 {
			return
		}
		mu.Lock()
		out.Governance = append(out.Governance, items...)
		mu.Unlock()
	}
	addFootprints := func(items ...DashboardFootprintItem) {
		if len(items) == 0 {
			return
		}
		mu.Lock()
		out.RecentFootprints = append(out.RecentFootprints, items...)
		mu.Unlock()
	}

	var wg sync.WaitGroup

	// 1. Account security (MFA + Expiring Personal Grants)
	wg.Add(1)
	go func() {
		defer wg.Done()
		sec, items := h.collectAccountSecurity(ctx, actor, now)
		mu.Lock()
		out.AccountSecurity = sec
		mu.Unlock()
		addGov(items...)
	}()

	// 2. Compute, Site Gateways, Agents & SSH Footprints
	wg.Add(1)
	go func() {
		defer wg.Done()
		comp, fps := h.collectComputeAndSessions(ctx, actor, now)
		mu.Lock()
		out.Domains.Compute = comp
		mu.Unlock()
		addFootprints(fps...)
	}()

	// 3. Kubernetes Clusters
	wg.Add(1)
	go func() {
		defer wg.Done()
		k8sDom, govs := h.collectKubernetes(ctx, actor, now)
		mu.Lock()
		out.Domains.Kubernetes = k8sDom
		mu.Unlock()
		addGov(govs...)
	}()

	// 4. Databases & Virtualization
	wg.Add(1)
	go func() {
		defer wg.Done()
		dvDom := h.collectDataAndVirt(ctx, actor)
		mu.Lock()
		out.Domains.DataAndVirt = dvDom
		mu.Unlock()
	}()

	// 5. Network Devices, SSL Certificates & Credentials
	wg.Add(1)
	go func() {
		defer wg.Done()
		ncDom, govs := h.collectNetworkAndCerts(ctx, actor, now)
		mu.Lock()
		out.Domains.NetworkAndCerts = ncDom
		mu.Unlock()
		addGov(govs...)
	}()

	// 6. Cloud Accounts & Monthly Billing
	wg.Add(1)
	go func() {
		defer wg.Done()
		cbDom := h.collectCloudAndBilling(ctx, actor, now)
		mu.Lock()
		out.Domains.CloudAndBilling = cbDom
		mu.Unlock()
	}()

	// 7. Host Inspections & Automation Tasks (Operations Domain + Governance + Footprints)
	wg.Add(1)
	go func() {
		defer wg.Done()
		opsDom, govs, fps := h.collectInspectionsAndTasks(ctx, actor, now)
		mu.Lock()
		out.Domains.Operations = opsDom
		mu.Unlock()
		addGov(govs...)
		addFootprints(fps...)
	}()

	// 8. 7-Day Activity & Change Audit Pulse
	wg.Add(1)
	go func() {
		defer wg.Done()
		pulse := h.collectActivityPulse(ctx, actor, now)
		mu.Lock()
		out.ActivityPulse = pulse
		mu.Unlock()
	}()

	wg.Wait()

	out.Governance = rankAndCapGovernance(out.Governance, 18)
	out.RecentFootprints = rankAndCapFootprints(out.RecentFootprints, 6)
	return out
}

func (h *DashboardSummaryHandler) scopeHostQuery(db *gorm.DB, actor dashboardActor, column string) (*gorm.DB, bool) {
	if actor.CanManageAllHosts {
		return db, true
	}
	if len(actor.AllowedHostIDs) == 0 {
		return db, false
	}
	return db.Where(column+" IN ?", actor.AllowedHostIDs), true
}

func (h *DashboardSummaryHandler) collectAccountSecurity(
	ctx context.Context,
	actor dashboardActor,
	now time.Time,
) (DashboardAccountSecurity, []DashboardGovernanceItem) {
	sec := DashboardAccountSecurity{
		IsPlatformAdmin: actor.IsPlatformAdmin,
	}
	var items []DashboardGovernanceItem

	var mfaCount int64
	if err := h.db.WithContext(ctx).Model(&mfamodel.UserMFA{}).
		Where("user_id = ? AND totp_enabled = ? AND totp_verified = ?", actor.UserID, true, true).
		Count(&mfaCount).Error; err == nil && mfaCount > 0 {
		sec.MFAEnabled = true
	} else if err == nil {
		items = append(items, DashboardGovernanceItem{
			Key:           "security:mfa",
			Category:      "security",
			CategoryLabel: "账号与合规",
			Severity:      "info",
			Title:         "当前账号尚未绑定 MFA 两步验证",
			Target:        "个人账号安全",
			Detail:        "开启 TOTP 两步验证可保护 SSH 终端、凭据与高危变更操作",
			JumpPath:      "/mfa-settings",
			sortPriority:  3,
			sortTime:      now,
		})
	}

	soon := now.Add(7 * 24 * time.Hour)
	var assetGrantExpiring, menuGrantExpiring int64
	_ = h.db.WithContext(ctx).Model(&rbacbiz.SysUserAssetPermission{}).
		Where("user_id = ? AND expires_at IS NOT NULL AND expires_at > ? AND expires_at <= ?", actor.UserID, now, soon).
		Count(&assetGrantExpiring).Error
	_ = h.db.WithContext(ctx).Model(&rbacbiz.SysUserMenu{}).
		Where("user_id = ? AND expires_at IS NOT NULL AND expires_at > ? AND expires_at <= ?", actor.UserID, now, soon).
		Count(&menuGrantExpiring).Error

	sec.ExpiringPersonalGrants = int(assetGrantExpiring + menuGrantExpiring)
	if sec.ExpiringPersonalGrants > 0 {
		items = append(items, DashboardGovernanceItem{
			Key:           "security:personal-grants",
			Category:      "security",
			CategoryLabel: "账号与合规",
			Severity:      "warning",
			Title:         strconv.Itoa(sec.ExpiringPersonalGrants) + " 项个人临时权限将在 7 天内到期",
			Target:        "临时授权有效期",
			Detail:        "到期后对应主机或菜单访问将自动回收，如需续期请联系管理员",
			JumpPath:      "/profile",
			sortPriority:  2,
			sortTime:      now,
		})
	}

	return sec, items
}

func (h *DashboardSummaryHandler) collectComputeAndSessions(
	ctx context.Context,
	actor dashboardActor,
	now time.Time,
) (DashboardComputeDomain, []DashboardFootprintItem) {
	dom := DashboardComputeDomain{
		Authorized: actor.CanHosts || actor.CanAgents,
	}
	if !dom.Authorized {
		return dom, nil
	}

	if actor.CanHosts {
		if q, ok := h.scopeHostQuery(h.db.WithContext(ctx).Model(&assetbiz.Host{}), actor, "id"); ok {
			var agg struct {
				Total   int64
				Online  int64
				Offline int64
				Linux   int64
				Windows int64
			}
			_ = q.Select(`
				COUNT(*) AS total,
				COALESCE(SUM(CASE WHEN status = 1 THEN 1 ELSE 0 END), 0) AS online,
				COALESCE(SUM(CASE WHEN status <> 1 THEN 1 ELSE 0 END), 0) AS offline,
				COALESCE(SUM(CASE WHEN LOWER(COALESCE(os_type, 'linux')) <> 'windows' THEN 1 ELSE 0 END), 0) AS linux,
				COALESCE(SUM(CASE WHEN LOWER(COALESCE(os_type, '')) = 'windows' THEN 1 ELSE 0 END), 0) AS windows
			`).Scan(&agg).Error
			dom.TotalHosts = agg.Total
			dom.OnlineHosts = agg.Online
			dom.OfflineHosts = agg.Offline
			dom.LinuxHosts = agg.Linux
			dom.WindowsHosts = agg.Windows
		}
	}

	freshCutoff := now.Add(-3 * time.Minute)
	if actor.CanHosts || actor.CanAgents {
		if q, ok := h.scopeHostQuery(h.db.WithContext(ctx).Model(&assetbiz.AssetAgent{}), actor, "host_id"); ok {
			var agentAgg struct {
				Total   int64
				Healthy int64
			}
			_ = q.Select(`
				COUNT(*) AS total,
				COALESCE(SUM(CASE WHEN last_heartbeat_at IS NOT NULL AND last_heartbeat_at >= ? THEN 1 ELSE 0 END), 0) AS healthy
			`, freshCutoff).Scan(&agentAgg).Error
			dom.TotalAgents = agentAgg.Total
			dom.HealthyAgents = agentAgg.Healthy
		}

		var gwAgg struct {
			Total  int64
			Online int64
		}
		_ = h.db.WithContext(ctx).Model(&assetbiz.AgentSiteGateway{}).
			Where("enabled = ?", true).
			Select(`
				COUNT(*) AS total,
				COALESCE(SUM(CASE WHEN last_seen_at IS NOT NULL AND last_seen_at >= ? THEN 1 ELSE 0 END), 0) AS online
			`, freshCutoff).Scan(&gwAgg).Error
		dom.TotalGateways = gwAgg.Total
		dom.OnlineGateways = gwAgg.Online
	}

	var footprints []DashboardFootprintItem
	if actor.CanHosts {
		var sessions []assetbiz.TerminalSession
		if err := h.db.WithContext(ctx).Model(&assetbiz.TerminalSession{}).
			Where("user_id = ?", actor.UserID).
			Order("created_at DESC").
			Limit(15).
			Find(&sessions).Error; err == nil {
			footprints = deduplicateSSHFootprints(sessions, 4)
		}
	}

	return dom, footprints
}

func (h *DashboardSummaryHandler) collectKubernetes(
	ctx context.Context,
	actor dashboardActor,
	now time.Time,
) (DashboardKubernetesDomain, []DashboardGovernanceItem) {
	dom := DashboardKubernetesDomain{Authorized: actor.CanKubernetes}
	if !dom.Authorized {
		return dom, nil
	}

	var clusters []k8smodels.Cluster
	if err := h.db.WithContext(ctx).Model(&k8smodels.Cluster{}).
		Select("id, name, alias, status, node_count, pod_count, updated_at").
		Find(&clusters).Error; err != nil {
		return dom, nil
	}

	var govs []DashboardGovernanceItem
	for _, cl := range clusters {
		dom.TotalClusters++
		dom.TotalNodes += int64(cl.NodeCount)
		dom.TotalPods += int64(cl.PodCount)
		if cl.Status == k8smodels.ClusterStatusNormal {
			dom.HealthyClusters++
		} else {
			dom.AbnormalClusters++
			displayName := strings.TrimSpace(cl.Alias)
			if displayName == "" {
				displayName = cl.Name
			}
			govs = append(govs, DashboardGovernanceItem{
				Key:           "k8s:cluster:" + strconv.FormatUint(uint64(cl.ID), 10),
				Category:      "network_agent",
				CategoryLabel: "集群与连接",
				Severity:      "critical",
				Title:         "Kubernetes 集群连接异常",
				Target:        displayName,
				Detail:        "集群 API Server 状态异常或已被标记为不可用，请检查集群凭据与连通性",
				OccurredAt:    cl.UpdatedAt.Format(time.RFC3339),
				JumpPath:      "/kubernetes/clusters",
				ClusterID:     cl.ID,
				sortPriority:  1,
				sortTime:      now,
			})
		}
	}
	return dom, govs
}

func (h *DashboardSummaryHandler) collectDataAndVirt(
	ctx context.Context,
	actor dashboardActor,
) DashboardDataVirtDomain {
	dom := DashboardDataVirtDomain{
		Authorized:          actor.CanDatabases || actor.CanVirtualization,
		DatabasesAuthorized: actor.CanDatabases,
		VirtAuthorized:      actor.CanVirtualization,
	}
	if !dom.Authorized {
		return dom
	}

	if actor.CanDatabases {
		type engineRow struct {
			DBType  string
			Total   int64
			Enabled int64
		}
		var rows []engineRow
		if err := h.db.WithContext(ctx).Model(&databasemodel.DatabaseInstance{}).
			Select(`
				LOWER(COALESCE(db_type, 'other')) AS db_type,
				COUNT(*) AS total,
				COALESCE(SUM(CASE WHEN status = 'enabled' THEN 1 ELSE 0 END), 0) AS enabled
			`).
			Group("LOWER(COALESCE(db_type, 'other'))").
			Scan(&rows).Error; err == nil {
			dom.EngineBreakdown = make(map[string]int64, len(rows))
			for _, r := range rows {
				dom.TotalDatabases += r.Total
				dom.EnabledDatabases += r.Enabled
				if r.DBType != "" {
					dom.EngineBreakdown[r.DBType] = r.Total
				}
			}
		}
	}

	if actor.CanVirtualization {
		_ = h.db.WithContext(ctx).Model(&assetbiz.VirtualizationPlatform{}).Count(&dom.TotalVirtPlatforms).Error
		_ = h.db.WithContext(ctx).Model(&assetbiz.VirtualizationGuest{}).Count(&dom.TotalVirtGuests).Error
	}

	return dom
}

func (h *DashboardSummaryHandler) collectNetworkAndCerts(
	ctx context.Context,
	actor dashboardActor,
	now time.Time,
) (DashboardNetworkCertDomain, []DashboardGovernanceItem) {
	dom := DashboardNetworkCertDomain{
		Authorized:            actor.CanNetworkDevices || actor.CanSSLCerts || actor.CanCredentials,
		NetworkAuthorized:     actor.CanNetworkDevices,
		SSLAuthorized:         actor.CanSSLCerts,
		CredentialsAuthorized: actor.CanCredentials,
	}
	if !dom.Authorized {
		return dom, nil
	}

	var govs []DashboardGovernanceItem

	if actor.CanNetworkDevices {
		var netAgg struct {
			Total    int64
			Firewall int64
			Others   int64
		}
		if err := h.db.WithContext(ctx).Model(&assetbiz.NetworkDevice{}).
			Select(`
				COUNT(*) AS total,
				COALESCE(SUM(CASE WHEN device_type = 'firewall' THEN 1 ELSE 0 END), 0) AS firewall,
				COALESCE(SUM(CASE WHEN device_type <> 'firewall' THEN 1 ELSE 0 END), 0) AS others
			`).Scan(&netAgg).Error; err == nil {
			dom.TotalNetworkDevices = netAgg.Total
			dom.FirewallCount = netAgg.Firewall
			dom.SwitchRouterCount = netAgg.Others
		}

		// Surface network devices with SNMP collection failures or unsaved firewall configs
		type netRiskRow struct {
			DeviceID  uint
			Name      string
			Address   string
			LastError string
			UpdatedAt time.Time
		}
		var failedMonitors []netRiskRow
		if err := h.db.WithContext(ctx).Table("asset_network_device_monitors AS m").
			Select("m.device_id, d.name, d.address, m.last_error, m.updated_at").
			Joins("JOIN asset_network_devices d ON d.id = m.device_id").
			Where("m.enabled = ? AND COALESCE(m.last_error, '') <> ''", true).
			Limit(4).
			Scan(&failedMonitors).Error; err == nil {
			for _, m := range failedMonitors {
				govs = append(govs, DashboardGovernanceItem{
					Key:           "netdev:snmp:" + strconv.FormatUint(uint64(m.DeviceID), 10),
					Category:      "network_agent",
					CategoryLabel: "网络与接入",
					Severity:      "warning",
					Title:         "网络设备 SNMP 采集异常 · " + m.Name,
					Target:        m.Address,
					Detail:        m.LastError,
					OccurredAt:    m.UpdatedAt.Format(time.RFC3339),
					JumpPath:      "/asset/network-devices/" + strconv.FormatUint(uint64(m.DeviceID), 10),
					sortPriority:  2,
					sortTime:      m.UpdatedAt,
				})
			}
		}

		var unsavedFirewalls []netRiskRow
		if err := h.db.WithContext(ctx).Table("asset_network_device_vpn_monitors AS v").
			Select("v.device_id, d.name, d.address, v.updated_at").
			Joins("JOIN asset_network_devices d ON d.id = v.device_id").
			Where("v.enabled = ? AND v.snapshot LIKE ?", true, `%"consistent":false%`).
			Limit(4).
			Scan(&unsavedFirewalls).Error; err == nil {
			for _, fw := range unsavedFirewalls {
				govs = append(govs, DashboardGovernanceItem{
					Key:           "netdev:unsaved:" + strconv.FormatUint(uint64(fw.DeviceID), 10),
					Category:      "network_agent",
					CategoryLabel: "网络与接入",
					Severity:      "warning",
					Title:         "防火墙存在未保存运行配置 · " + fw.Name,
					Target:        fw.Address,
					Detail:        "运行配置与下次启动配置不一致，重启后可能丢失近期变更",
					OccurredAt:    fw.UpdatedAt.Format(time.RFC3339),
					JumpPath:      "/asset/network-devices/" + strconv.FormatUint(uint64(fw.DeviceID), 10),
					JumpQuery:     map[string]string{"tab": "config"},
					sortPriority:  2,
					sortTime:      fw.UpdatedAt,
				})
			}
		}
	}

	if actor.CanSSLCerts {
		certCutoff := now.Add(30 * 24 * time.Hour)
		_ = h.db.WithContext(ctx).Model(&sslcertmodel.SSLCertificate{}).Count(&dom.TotalCertificates).Error
		var riskCerts []sslcertmodel.SSLCertificate
		if err := h.db.WithContext(ctx).Model(&sslcertmodel.SSLCertificate{}).
			Select("id, name, domain, status, not_after, last_error, updated_at").
			Where("status IN ? OR (not_after IS NOT NULL AND not_after <= ?)",
				[]string{sslcertmodel.CertStatusExpiring, sslcertmodel.CertStatusExpired, sslcertmodel.CertStatusError},
				certCutoff,
			).
			Order("not_after ASC").
			Limit(5).
			Find(&riskCerts).Error; err == nil {
			_ = h.db.WithContext(ctx).Model(&sslcertmodel.SSLCertificate{}).
				Where("status IN ? OR (not_after IS NOT NULL AND not_after <= ?)",
					[]string{sslcertmodel.CertStatusExpiring, sslcertmodel.CertStatusExpired, sslcertmodel.CertStatusError},
					certCutoff,
				).Count(&dom.ExpiringCertificates).Error
			for _, cert := range riskCerts {
				sev := "warning"
				prio := 2
				detail := "证书即将到期，请确认自动续期与部署任务状态"
				if cert.Status == sslcertmodel.CertStatusExpired || (cert.NotAfter != nil && cert.NotAfter.Before(now)) {
					sev = "critical"
					prio = 1
					detail = "SSL 证书已过期，请立即续签并重新部署"
				} else if cert.Status == sslcertmodel.CertStatusError && cert.LastError != "" {
					detail = cert.LastError
				} else if cert.NotAfter != nil {
					days := int(cert.NotAfter.Sub(now).Hours() / 24)
					if days <= 7 {
						sev = "critical"
						prio = 1
					}
					detail = "距离到期剩余 " + strconv.Itoa(max(0, days)) + " 天"
				}
				govs = append(govs, DashboardGovernanceItem{
					Key:           "ssl:" + strconv.FormatUint(uint64(cert.ID), 10),
					Category:      "cert_cred",
					CategoryLabel: "证书与凭据",
					Severity:      sev,
					Title:         "SSL 证书预警 · " + cert.Domain,
					Target:        cert.Name,
					Detail:        detail,
					OccurredAt:    cert.UpdatedAt.Format(time.RFC3339),
					JumpPath:      "/ssl-cert/certificates",
					sortPriority:  prio,
					sortTime:      cert.UpdatedAt,
				})
			}
		}
	}

	if actor.CanCredentials {
		credCutoff := now.Add(14 * 24 * time.Hour)
		_ = h.db.WithContext(ctx).Model(&assetbiz.Credential{}).Count(&dom.TotalCredentials).Error
		_ = h.db.WithContext(ctx).Model(&assetbiz.Credential{}).
			Where("(expires_at IS NOT NULL AND expires_at <= ?) OR verify_status = 'failed'", credCutoff).
			Count(&dom.RiskCredentials).Error

		var riskCreds []assetbiz.Credential
		if err := h.db.WithContext(ctx).Model(&assetbiz.Credential{}).
			Select("id, name, protocol, target_type, expires_at, verify_status, updated_at").
			Where("(expires_at IS NOT NULL AND expires_at <= ?) OR verify_status = 'failed'", credCutoff).
			Order("expires_at ASC").
			Limit(4).
			Find(&riskCreds).Error; err == nil {
			for _, cred := range riskCreds {
				sev := "warning"
				prio := 2
				detail := "凭据即将到期，请及时轮换密钥或密码"
				if cred.ExpiresAt != nil && cred.ExpiresAt.Before(now) {
					sev = "critical"
					prio = 1
					detail = "凭据已超过有效期，关联采集或自动维护可能受阻"
				} else if cred.VerifyStatus == "failed" {
					detail = "最近一次凭据连通性校验失败，请核对凭据有效性"
				}
				govs = append(govs, DashboardGovernanceItem{
					Key:           "cred:" + strconv.FormatUint(uint64(cred.ID), 10),
					Category:      "cert_cred",
					CategoryLabel: "证书与凭据",
					Severity:      sev,
					Title:         "凭据治理提醒 · " + cred.Name,
					Target:        strings.ToUpper(cred.Protocol),
					Detail:        detail,
					OccurredAt:    cred.UpdatedAt.Format(time.RFC3339),
					JumpPath:      "/asset/credentials",
					sortPriority:  prio,
					sortTime:      cred.UpdatedAt,
				})
			}
		}
	}

	return dom, govs
}

func (h *DashboardSummaryHandler) collectCloudAndBilling(
	ctx context.Context,
	actor dashboardActor,
	now time.Time,
) DashboardCloudBillingDomain {
	month := now.Format("2006-01")
	dom := DashboardCloudBillingDomain{
		Authorized:        actor.CanCloudAccounts || actor.CanCloudBilling,
		CloudAuthorized:   actor.CanCloudAccounts,
		BillingAuthorized: actor.CanCloudBilling,
		BillingMonth:      month,
		Currency:          "CNY",
	}
	if !dom.Authorized {
		return dom
	}

	if actor.CanCloudAccounts {
		var cloudAgg struct {
			Total   int64
			Enabled int64
		}
		if err := h.db.WithContext(ctx).Model(&assetbiz.CloudAccount{}).
			Select(`
				COUNT(*) AS total,
				COALESCE(SUM(CASE WHEN status = 1 THEN 1 ELSE 0 END), 0) AS enabled
			`).Scan(&cloudAgg).Error; err == nil {
			dom.TotalCloudAccounts = cloudAgg.Total
			dom.EnabledCloudAccounts = cloudAgg.Enabled
		}
	}

	if actor.CanCloudBilling {
		var billAgg struct {
			Total    float64
			Currency string
		}
		if err := h.db.WithContext(ctx).Model(&assetbiz.CloudBillRecord{}).
			Select("COALESCE(SUM(amount), 0) AS total, MAX(COALESCE(currency, 'CNY')) AS currency").
			Where("billing_month = ?", month).
			Scan(&billAgg).Error; err == nil {
			dom.MonthlyAmount = billAgg.Total
			if strings.TrimSpace(billAgg.Currency) != "" {
				dom.Currency = billAgg.Currency
			}
		}
	}

	return dom
}

func (h *DashboardSummaryHandler) collectInspectionsAndTasks(
	ctx context.Context,
	actor dashboardActor,
	now time.Time,
) (DashboardOperationsDomain, []DashboardGovernanceItem, []DashboardFootprintItem) {
	opsDom := DashboardOperationsDomain{
		Authorized:      actor.CanHostInspections || actor.CanTasks,
		InspectionsAuth: actor.CanHostInspections,
		TasksAuth:       actor.CanTasks,
	}
	var govs []DashboardGovernanceItem
	var fps []DashboardFootprintItem
	recentWindow := now.Add(-7 * 24 * time.Hour)

	if actor.CanHostInspections {
		if qAgg, ok := h.scopeHostQuery(h.db.WithContext(ctx).Model(&assetbiz.HostInspectionReport{}), actor, "host_id"); ok {
			var inspAgg struct {
				TotalReports   int64
				InspectedHosts int64
				RiskHosts      int64
			}
			if err := qAgg.Select(`
				COUNT(*) AS total_reports,
				COUNT(DISTINCT host_id) AS inspected_hosts,
				COUNT(DISTINCT CASE WHEN critical_count > 0 OR high_count > 0 OR warning_count > 0 THEN host_id END) AS risk_hosts
			`).Where("created_at >= ?", recentWindow).Scan(&inspAgg).Error; err == nil {
				opsDom.TotalReports7d = inspAgg.TotalReports
				opsDom.InspectedHosts7d = inspAgg.InspectedHosts
				opsDom.RiskHosts7d = inspAgg.RiskHosts
			}
		}

		if q, ok := h.scopeHostQuery(h.db.WithContext(ctx).Model(&assetbiz.HostInspectionReport{}), actor, "host_id"); ok {
			var reports []assetbiz.HostInspectionReport
			if err := q.Select("id, host_id, host_name_snapshot, host_ip_snapshot, status, risk_level, summary, critical_count, high_count, warning_count, created_at").
				Where("created_at >= ?", recentWindow).
				Order("created_at DESC").
				Limit(8).
				Find(&reports).Error; err == nil {
				seenHosts := make(map[uint]bool)
				fpHosts := make(map[uint]bool)
				for _, rep := range reports {
					hostTitle := strings.TrimSpace(rep.HostNameSnapshot)
					if hostTitle == "" {
						hostTitle = rep.HostIPSnapshot
					}
					cleanSummary := compactInspectionSummary(rep.Summary, rep.CriticalCount, rep.HighCount, rep.WarningCount)
					if len(fpHosts) < 2 && !fpHosts[rep.HostID] {
						fpHosts[rep.HostID] = true
						st := "ok"
						if rep.CriticalCount > 0 || rep.HighCount > 0 {
							st = "danger"
						} else if rep.WarningCount > 0 {
							st = "warning"
						}
						fps = append(fps, DashboardFootprintItem{
							Key:       "inspect:" + strconv.FormatUint(uint64(rep.ID), 10),
							Kind:      "inspection",
							KindLabel: "主机巡检",
							Title:     hostTitle,
							Subtitle:  cleanSummary,
							Status:    st,
							Timestamp: rep.CreatedAt.Format(time.RFC3339),
							JumpPath:  "/asset/host-inspections/tasks/report/" + strconv.FormatUint(uint64(rep.ID), 10),
							HostID:    rep.HostID,
							sortTime:  rep.CreatedAt,
						})
					}

					if seenHosts[rep.HostID] || (rep.CriticalCount == 0 && rep.HighCount == 0 && rep.WarningCount == 0) {
						continue
					}
					seenHosts[rep.HostID] = true
					sev := "warning"
					prio := 2
					if rep.CriticalCount > 0 || rep.HighCount > 0 {
						sev = "critical"
						prio = 1
					}
					govs = append(govs, DashboardGovernanceItem{
						Key:           "inspection:host:" + strconv.FormatUint(uint64(rep.HostID), 10),
						Category:      "inspection_task",
						CategoryLabel: "巡检与作业",
						Severity:      sev,
						Title:         "主机巡检发现风险项 · " + hostTitle,
						Target:        rep.HostIPSnapshot,
						Detail:        cleanSummary,
						OccurredAt:    rep.CreatedAt.Format(time.RFC3339),
						JumpPath:      "/asset/host-inspections/tasks/report/" + strconv.FormatUint(uint64(rep.ID), 10),
						HostID:        rep.HostID,
						sortPriority:  prio,
						sortTime:      rep.CreatedAt,
					})
					if len(seenHosts) >= 4 {
						break
					}
				}
			}
		}
	}

	if actor.CanTasks {
		var taskAgg struct {
			Total   int64
			Success int64
			Failed  int64
		}
		if err := h.db.WithContext(ctx).Model(&taskmodel.JobTask{}).
			Select(`
				COUNT(*) AS total,
				COALESCE(SUM(CASE WHEN status IN ('success', 'completed') THEN 1 ELSE 0 END), 0) AS success,
				COALESCE(SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END), 0) AS failed
			`).
			Where("deleted_at IS NULL AND created_at >= ?", recentWindow).
			Scan(&taskAgg).Error; err == nil {
			opsDom.TotalTasks7d = taskAgg.Total
			opsDom.SuccessTasks7d = taskAgg.Success
			opsDom.FailedTasks7d = taskAgg.Failed
		}

		var tasks []taskmodel.JobTask
		if err := h.db.WithContext(ctx).Model(&taskmodel.JobTask{}).
			Select("id, name, task_type, status, error_message, created_at").
			Where("deleted_at IS NULL AND created_at >= ?", recentWindow).
			Order("created_at DESC").
			Limit(5).
			Find(&tasks).Error; err == nil {
			failedAdded := 0
			for idx, jt := range tasks {
				if idx < 2 {
					st := "ok"
					if jt.Status == "failed" {
						st = "danger"
					} else if jt.Status == "running" {
						st = "running"
					}
					fps = append(fps, DashboardFootprintItem{
						Key:       "task:" + strconv.FormatUint(uint64(jt.ID), 10),
						Kind:      "task",
						KindLabel: "自动化作业",
						Title:     jt.Name,
						Subtitle:  strings.ToUpper(jt.TaskType) + " · " + jt.Status,
						Status:    st,
						Timestamp: jt.CreatedAt.Format(time.RFC3339),
						JumpPath:  "/task/execution-history",
						sortTime:  jt.CreatedAt,
					})
				}

				if jt.Status == "failed" && failedAdded < 3 {
					failedAdded++
					detail := strings.TrimSpace(jt.ErrorMessage)
					if detail == "" {
						detail = "自动化作业执行失败，请查看任务输出日志定位失败节点"
					}
					govs = append(govs, DashboardGovernanceItem{
						Key:           "task:failed:" + strconv.FormatUint(uint64(jt.ID), 10),
						Category:      "inspection_task",
						CategoryLabel: "巡检与作业",
						Severity:      "warning",
						Title:         "自动化作业执行失败 · " + jt.Name,
						Target:        strings.ToUpper(jt.TaskType),
						Detail:        detail,
						OccurredAt:    jt.CreatedAt.Format(time.RFC3339),
						JumpPath:      "/task/execution-history",
						sortPriority:  2,
						sortTime:      jt.CreatedAt,
					})
				}
			}
		}
	}

	return opsDom, govs, fps
}

func buildEmptySevenDayTrend(now time.Time) []DashboardDayPoint {
	startOfToday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	points := make([]DashboardDayPoint, 0, 7)
	for i := 6; i >= 0; i-- {
		d := startOfToday.AddDate(0, 0, -i)
		points = append(points, DashboardDayPoint{
			Date:     d.Format("01/02"),
			FullDate: d.Format("2006-01-02"),
		})
	}
	return points
}

func (h *DashboardSummaryHandler) collectActivityPulse(
	ctx context.Context,
	actor dashboardActor,
	now time.Time,
) DashboardActivityPulse {
	pulse := DashboardActivityPulse{
		Authorized:    actor.CanOperationLogs,
		Trend:         buildEmptySevenDayTrend(now),
		RecentChanges: make([]DashboardAuditItem, 0),
	}
	if !pulse.Authorized {
		return pulse
	}

	startOfToday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	sevenDaysStart := startOfToday.AddDate(0, 0, -6)

	const humanAuditFilter = "COALESCE(username, '') <> '' AND path NOT LIKE '/api/v1/public/%' AND path NOT LIKE '%/login%' AND path NOT LIKE '%/logout%' AND path NOT LIKE '%/captcha%'"

	type dayAggRow struct {
		Day       string
		Total     int64
		Mutations int64
	}
	var rows []dayAggRow
	if err := h.db.WithContext(ctx).Model(&auditbiz.SysOperationLog{}).
		Select(`
			DATE_FORMAT(created_at, '%Y-%m-%d') AS day,
			COUNT(*) AS total,
			COALESCE(SUM(CASE WHEN method IN ('POST','PUT','PATCH','DELETE') THEN 1 ELSE 0 END), 0) AS mutations
		`).
		Where("created_at >= ? AND "+humanAuditFilter, sevenDaysStart).
		Group("DATE_FORMAT(created_at, '%Y-%m-%d')").
		Scan(&rows).Error; err == nil {
		byDay := make(map[string]dayAggRow, len(rows))
		for _, r := range rows {
			key := r.Day
			if len(key) >= 10 {
				key = key[:10]
			}
			byDay[key] = r
		}
		todayKey := startOfToday.Format("2006-01-02")
		for idx := range pulse.Trend {
			k := pulse.Trend[idx].FullDate
			if agg, ok := byDay[k]; ok {
				pulse.Trend[idx].Total = agg.Total
				pulse.Trend[idx].Mutations = agg.Mutations
				pulse.WeekTotal += agg.Total
				pulse.WeekMutations += agg.Mutations
				if k == todayKey {
					pulse.TodayTotal = agg.Total
					pulse.TodayMutations = agg.Mutations
				}
			}
		}
	}

	var changes []auditbiz.SysOperationLog
	if err := h.db.WithContext(ctx).Model(&auditbiz.SysOperationLog{}).
		Select("id, username, real_name, module, action, description, method, status, created_at").
		Where("method IN ('POST','PUT','PATCH','DELETE') AND " + humanAuditFilter).
		Order("id DESC").
		Limit(8).
		Find(&changes).Error; err == nil {
		for _, log := range changes {
			actorName := strings.TrimSpace(log.RealName)
			if actorName == "" {
				actorName = log.Username
			}
			desc := strings.TrimSpace(log.Description)
			if desc == "" {
				desc = strings.TrimSpace(log.Module + " " + log.Action)
			}
			pulse.RecentChanges = append(pulse.RecentChanges, DashboardAuditItem{
				ID:          log.ID,
				Username:    actorName,
				Module:      log.Module,
				Action:      log.Action,
				Description: desc,
				Method:      log.Method,
				Status:      log.Status,
				CreatedAt:   log.CreatedAt.Format(time.RFC3339),
			})
		}
	}

	return pulse
}

func rankAndCapGovernance(items []DashboardGovernanceItem, limit int) []DashboardGovernanceItem {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].sortPriority != items[j].sortPriority {
			return items[i].sortPriority < items[j].sortPriority
		}
		return items[i].sortTime.After(items[j].sortTime)
	})
	if len(items) > limit {
		return items[:limit]
	}
	return items
}

var multiSpaceRegexp = regexp.MustCompile(`\s{2,}`)

func compactInspectionSummary(raw string, crit, high, warn int) string {
	s := strings.TrimSpace(raw)
	if idx := strings.Index(s, "；共 0 次"); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	s = strings.ReplaceAll(s, "数据不足 0", "")
	s = strings.TrimSpace(s)
	if s != "" {
		s = multiSpaceRegexp.ReplaceAllString(s, " · ")
		s = strings.Trim(s, " ·;；")
	}
	if s == "" {
		severe := crit + high
		if severe > 0 && warn > 0 {
			return "发现严重/高危项 " + strconv.Itoa(severe) + " 个 · 警告项 " + strconv.Itoa(warn) + " 个"
		}
		if severe > 0 {
			return "发现严重/高危项 " + strconv.Itoa(severe) + " 个"
		}
		if warn > 0 {
			return "发现警告项 " + strconv.Itoa(warn) + " 个"
		}
		return "全部巡检项正常"
	}
	return s
}

func deduplicateSSHFootprints(sessions []assetbiz.TerminalSession, limit int) []DashboardFootprintItem {
	if len(sessions) == 0 || limit <= 0 {
		return nil
	}
	counts := make(map[string]int, len(sessions))
	for _, sess := range sessions {
		key := "id:" + strconv.FormatUint(uint64(sess.HostID), 10)
		if sess.HostID == 0 {
			key = "ip:" + strings.TrimSpace(sess.HostIP)
		}
		counts[key]++
	}

	seen := make(map[string]bool, len(sessions))
	out := make([]DashboardFootprintItem, 0, min(limit, len(sessions)))
	for _, sess := range sessions {
		key := "id:" + strconv.FormatUint(uint64(sess.HostID), 10)
		if sess.HostID == 0 {
			key = "ip:" + strings.TrimSpace(sess.HostIP)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		hostLabel := strings.TrimSpace(sess.HostName)
		if hostLabel == "" {
			hostLabel = sess.HostIP
		}
		subtitle := strings.TrimSpace(sess.HostIP)
		if c := counts[key]; c > 1 {
			if subtitle != "" {
				subtitle += " · 近期连接 " + strconv.Itoa(c) + " 次"
			} else {
				subtitle = "近期连接 " + strconv.Itoa(c) + " 次"
			}
		}
		out = append(out, DashboardFootprintItem{
			Key:       "ssh:" + strconv.FormatUint(uint64(sess.ID), 10),
			Kind:      "ssh",
			KindLabel: "SSH 终端",
			Title:     hostLabel,
			Subtitle:  subtitle,
			Status:    "ok",
			Timestamp: sess.CreatedAt.Format(time.RFC3339),
			JumpPath:  "/asset/connections",
			HostID:    sess.HostID,
			sortTime:  sess.CreatedAt,
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}

func rankAndCapFootprints(items []DashboardFootprintItem, limit int) []DashboardFootprintItem {
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].sortTime.After(items[j].sortTime)
	})
	if len(items) > limit {
		return items[:limit]
	}
	return items
}
