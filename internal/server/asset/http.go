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
	"context"
	"fmt"
	"io"
	"time"

	"github.com/gin-gonic/gin"
	aiopsbiz "github.com/ydcloud-dy/opshub/internal/biz/aiops"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"github.com/ydcloud-dy/opshub/internal/conf"
	assetdata "github.com/ydcloud-dy/opshub/internal/data/asset"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	assetService "github.com/ydcloud-dy/opshub/internal/service/asset"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
	monitorServer "github.com/ydcloud-dy/opshub/plugins/monitor/server"
	monitorService "github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"golang.org/x/crypto/ssh"
	"gorm.io/gorm"
)

type HTTPServer struct {
	assetGroupService           *assetService.AssetGroupService
	networkDeviceService        *assetService.NetworkDeviceService
	networkDeviceMonitor        *assetService.NetworkDeviceMonitorService
	hostService                 *assetService.HostService
	cloudBillingService         *assetService.CloudBillingService
	hostInspectionService       *assetService.HostInspectionService
	agentService                *assetService.AgentService
	desktopService              *assetService.DesktopService
	virtualizationService       *assetService.VirtualizationService
	virtualizationSyncOptions   assetbiz.VirtualizationAutoSyncOptions
	virtualizationSyncScheduler *assetbiz.VirtualizationAutoSyncScheduler
	cloudBillingSyncOptions     assetbiz.CloudBillingAutoSyncOptions
	cloudBillingSyncScheduler   *assetbiz.CloudBillingAutoSyncScheduler
	terminalManager             *TerminalManager
	terminalTickets             *terminalTicketStore
	terminalAuditHandler        *TerminalAuditHandler
	authMiddleware              *rbacService.AuthMiddleware
}

const (
	permCloudBillingView = "asset:billing:view"
	permCloudBillingSync = "asset:billing:sync"
	// OSS detail sources can exercise the configured cloud account's OSS read
	// permission. Keep them behind a separate administrator-granted capability
	// instead of widening every billing-sync role into a generic OSS reader.
	permCloudBillingOSSDetail = "asset:billing:oss-detail"
	// Billing source configuration may hold an encrypted, provider-authorized
	// browser session. Keep it behind a separate capability from ordinary bill
	// viewing and syncing.
	permCloudBillingSource = "asset:billing:source"

	permCredentialView   = "credential:view"
	permCredentialCreate = "credential:create"
	permCredentialUpdate = "credential:update"
	permCredentialRotate = "credential:rotate"
	permCredentialBind   = "credential:bind"
	permCredentialTest   = "credential:test"
	permCredentialDelete = "credential:delete"

	permAssetGroupManage = "business-group"
)

func NewHTTPServer(
	assetGroupService *assetService.AssetGroupService,
	hostService *assetService.HostService,
	cloudBillingService *assetService.CloudBillingService,
	hostInspectionService *assetService.HostInspectionService,
	agentService *assetService.AgentService,
	desktopService *assetService.DesktopService,
	virtualizationService *assetService.VirtualizationService,
	terminalManager *TerminalManager,
	terminalCfg conf.TerminalConfig,
	virtualizationCfg conf.VirtualizationConfig,
	cloudBillingCfg conf.CloudBillingConfig,
	prometheusCfg conf.PrometheusConfig,
	db *gorm.DB,
	authMiddleware *rbacService.AuthMiddleware,
) *HTTPServer {
	if hostService != nil && authMiddleware != nil {
		hostService.SetCredentialBindPermissionChecker(authMiddleware.HasMenuPermission)
	}
	if desktopService != nil && authMiddleware != nil {
		desktopService.SetSessionValidator(authMiddleware.ValidateSession)
	}
	if assetGroupService != nil && authMiddleware != nil {
		assetGroupService.SetManagementPermissionChecker(func(ctx context.Context, userID uint) (bool, error) {
			return authMiddleware.HasMenuPermission(ctx, userID, permAssetGroupManage)
		})
	}
	availability := monitorServer.NewAvailabilityHandler(db, authMiddleware.HasMenuPermission)
	return &HTTPServer{
		assetGroupService:    assetGroupService,
		networkDeviceService: assetService.NewNetworkDeviceService(assetdata.NewNetworkDeviceRepo(db), authMiddleware),
		networkDeviceMonitor: assetService.NewNetworkDeviceMonitorService(assetdata.NewNetworkDeviceMonitorRepo(db),
			assetdata.NewCredentialRepo(db), prometheusCfg, authMiddleware, monitorService.NewAlertDispatcher(db), availability.LookupHTTPSPortal),
		hostService:               hostService,
		cloudBillingService:       cloudBillingService,
		hostInspectionService:     hostInspectionService,
		agentService:              agentService,
		desktopService:            desktopService,
		virtualizationService:     virtualizationService,
		virtualizationSyncOptions: buildVirtualizationAutoSyncOptions(virtualizationCfg),
		cloudBillingSyncOptions:   buildCloudBillingAutoSyncOptions(cloudBillingCfg),
		terminalManager:           terminalManager,
		terminalTickets:           newTerminalTicketStore(terminalTicketTTL),
		terminalAuditHandler:      NewTerminalAuditHandler(db, terminalCfg),
		authMiddleware:            authMiddleware,
	}
}

func buildCloudBillingAutoSyncOptions(cfg conf.CloudBillingConfig) assetbiz.CloudBillingAutoSyncOptions {
	return assetbiz.CloudBillingAutoSyncOptions{
		Enabled:              cfg.Enabled,
		Timezone:             cfg.GetTimezone(),
		DailySyncAt:          cfg.GetDailySyncAt(),
		MonthlyReconcileAt:   cfg.GetMonthlyReconcileAt(),
		MonthlyReconcileDays: cfg.GetMonthlyReconcileDays(),
		WorkerScanInterval:   time.Duration(cfg.GetWorkerScanSeconds()) * time.Second,
		WorkerConcurrency:    cfg.GetWorkerConcurrency(),
		TaskTimeout:          time.Duration(cfg.GetTaskTimeoutSeconds()) * time.Second,
		RetryMaxAttempts:     cfg.GetRetryMaxAttempts(),
		RetryInitialDelay:    time.Duration(cfg.GetRetryInitialDelayMinutes()) * time.Minute,
		RetryMaxDelay:        time.Duration(cfg.GetRetryMaxDelayMinutes()) * time.Minute,
		MaxRecordsPerSync:    cfg.GetMaxRecordsPerSync(),
		Interval:             time.Duration(cfg.GetSyncIntervalMinutes()) * time.Minute,
		InitialDelay:         time.Duration(cfg.GetInitialDelaySeconds()) * time.Second,
	}
}

func buildVirtualizationAutoSyncOptions(cfg conf.VirtualizationConfig) assetbiz.VirtualizationAutoSyncOptions {
	return assetbiz.VirtualizationAutoSyncOptions{
		Enabled:         cfg.Sync.Enabled,
		Interval:        time.Duration(cfg.Sync.GetIntervalSeconds()) * time.Second,
		InitialDelay:    time.Duration(cfg.Sync.GetInitialDelaySeconds()) * time.Second,
		PlatformTimeout: time.Duration(cfg.Sync.GetPlatformTimeoutSeconds()) * time.Second,
		Concurrency:     cfg.Sync.GetConcurrency(),
	}
}

func (s *HTTPServer) StartBackground(ctx context.Context) {
	if s == nil {
		return
	}
	if s.agentService != nil {
		s.agentService.StartUpgradeWorker(ctx)
	}
	if s.networkDeviceMonitor != nil {
		s.networkDeviceMonitor.Start(ctx)
	}
	if s.virtualizationService != nil {
		s.virtualizationSyncScheduler = s.virtualizationService.StartAutoSync(ctx, s.virtualizationSyncOptions)
	}
	if s.cloudBillingService != nil {
		s.cloudBillingSyncScheduler = s.cloudBillingService.StartAutoSync(ctx, s.cloudBillingSyncOptions)
	}
	if s.hostInspectionService != nil {
		s.hostInspectionService.StartWorker(ctx)
	}
}

func (s *HTTPServer) StopBackground(ctx context.Context) error {
	if s == nil {
		return nil
	}
	if s.terminalManager != nil {
		s.terminalManager.Shutdown(ctx)
	}
	if s.networkDeviceMonitor != nil {
		if err := s.networkDeviceMonitor.Stop(ctx); err != nil {
			return err
		}
	}
	if s.agentService != nil {
		if err := s.agentService.StopUpgradeWorker(ctx); err != nil {
			return err
		}
	}
	if s.hostInspectionService != nil {
		if err := s.hostInspectionService.StopWorker(ctx); err != nil {
			return err
		}
	}
	if s.virtualizationSyncScheduler != nil {
		if err := s.virtualizationSyncScheduler.Stop(ctx); err != nil {
			return err
		}
	}
	if s.cloudBillingSyncScheduler != nil {
		return s.cloudBillingSyncScheduler.Stop(ctx)
	}
	return nil
}

func (s *HTTPServer) RegisterRoutes(r *gin.RouterGroup) {
	networkDevices := r.Group("/network-devices", s.authMiddleware.RequireMenuPermission(assetbiz.NetworkDeviceMenuCode))
	networkDevices.GET("", s.networkDeviceService.List)
	networkDevices.GET("/:id", s.networkDeviceService.Get)
	manageNetworkDevices := s.authMiddleware.RequireMenuPermission(assetbiz.NetworkDeviceManagePermission)
	bindDeviceCredential := s.authMiddleware.RequireMenuPermission(permCredentialBind)
	networkDevices.GET("/:id/configuration", manageNetworkDevices, s.networkDeviceMonitor.FirewallConfiguration)
	networkDevices.POST("/:id/configuration/port-preview", manageNetworkDevices, s.networkDeviceMonitor.PreviewFirewallPortMapping)
	networkDevices.POST("", manageNetworkDevices, bindDeviceCredential, s.networkDeviceService.Create)
	networkDevices.PUT("/:id", manageNetworkDevices, bindDeviceCredential, s.networkDeviceService.Update)
	networkDevices.DELETE("/:id", manageNetworkDevices, s.networkDeviceService.Delete)

	networkMonitors := r.Group("/network-device-monitoring", s.authMiddleware.RequireMenuPermission(assetbiz.NetworkDeviceMonitorMenuCode))
	networkMonitors.GET("", s.networkDeviceMonitor.List)
	networkMonitors.GET("/link-channels", manageNetworkDevices, s.networkDeviceMonitor.LinkChannels)
	networkMonitors.GET("/:id", s.networkDeviceMonitor.Detail)
	networkMonitors.GET("/:id/trend", s.networkDeviceMonitor.Trend)
	networkMonitors.GET("/:id/health-trend", s.networkDeviceMonitor.HealthTrend)
	networkMonitors.GET("/:id/session-trend", s.networkDeviceMonitor.SessionTrend)
	networkMonitors.GET("/:id/discard-trend", s.networkDeviceMonitor.DiscardTrend)
	networkMonitors.GET("/:id/vpn", s.networkDeviceMonitor.VPNDetails)
	networkMonitors.GET("/:id/vpn/trend", s.networkDeviceMonitor.VPNTrend)
	networkMonitors.PUT("/:id/vpn/settings", manageNetworkDevices, bindDeviceCredential, s.networkDeviceMonitor.ConfigureVPN)
	networkMonitors.PUT("/:id/settings", manageNetworkDevices, bindDeviceCredential, s.networkDeviceMonitor.Configure)
	networkMonitors.PUT("/:id/key-interface", manageNetworkDevices, s.networkDeviceMonitor.KeyInterface)
	networkMonitors.PUT("/:id/link-alerts/settings", manageNetworkDevices, s.networkDeviceMonitor.ConfigureLinkAlerts)
	networkMonitors.PUT("/:id/alert-policy", manageNetworkDevices, s.networkDeviceMonitor.ConfigureAlertPolicy)
	networkMonitors.POST("/:id/inspect", manageNetworkDevices, s.networkDeviceMonitor.TriggerInspection)
	networkMonitors.PUT("/:id/vpn/portal", manageNetworkDevices, s.authMiddleware.RequireMenuPermission(monitorServer.AvailabilityMenuPermission), s.networkDeviceMonitor.ConfigureVPNPortal)

	r.GET("/site-gateways/options", s.agentService.SiteGatewayOptions)
	site := r.Group("/site-gateways", s.authMiddleware.RequirePlatformAction(rbacbiz.ActionSiteGatewayManage))
	site.GET("", s.agentService.SiteGatewayList)
	site.GET("/installers", s.agentService.SiteGatewayInstallers)
	site.POST("", s.agentService.SiteGatewayCreate)
	site.PUT("/:id", s.agentService.SiteGatewayUpdate)
	site.POST("/:id/sync-group", s.agentService.SiteGatewaySyncGroup)
	site.GET("/:id/hosts", s.agentService.SiteGatewayMembers)
	site.POST("/:id/hosts", s.hostService.CreateHostInSite)
	site.POST("/:id/rotate", s.agentService.SiteGatewayRotate)
	site.PUT("/:id/enabled", s.agentService.SiteGatewaySetEnabled)
	site.DELETE("/:id", s.agentService.SiteGatewayDelete)
	site.PUT("/:id/self-host", s.agentService.SiteGatewaySetSelfHost)
	site.POST("/:id/upgrade", s.agentService.SiteGatewayStartUpgrade)
	site.GET("/:id/upgrades", s.agentService.SiteGatewayUpgradeHistory)
	// 资产分组管理
	groups := r.Group("/asset-groups")
	{
		groups.GET("/tree", s.assetGroupService.GetGroupTree)
		groups.GET("/navigation", s.assetGroupService.GetGroupNavigation)
		manageGroups := s.authMiddleware.RequireMenuPermission(permAssetGroupManage)
		groups.GET("/parent-options", manageGroups, s.assetGroupService.GetParentOptions)
		groups.POST("", manageGroups, s.assetGroupService.CreateGroup)
		groups.POST("/reorder", manageGroups, s.assetGroupService.ReorderGroup)
		groups.GET("/:id", manageGroups, s.assetGroupService.GetGroup)
		groups.PUT("/:id", manageGroups, s.assetGroupService.UpdateGroup)
		groups.DELETE("/:id", manageGroups, s.assetGroupService.DeleteGroup)
		groups.POST("/:id/convert-hypervisor", manageGroups, s.assetGroupService.ConvertGroupToHypervisor)
	}

	// 主机管理
	hosts := r.Group("/hosts")
	{
		hosts.GET("", s.hostService.ListHosts)
		hosts.GET("/perspectives", s.hostService.GetHostPerspectives)
		hosts.GET("/template/download", s.hostService.DownloadExcelTemplate)
		hosts.POST("/import",
			s.authMiddleware.RequireMenuPermission(permCredentialBind),
			s.hostService.ImportFromExcel)
		hosts.POST("/batch-collect", s.hostService.BatchCollectHostInfo)
		hosts.POST("/batch-machine-identity/detect", s.hostService.BatchDetectMachineIdentity)
		hosts.POST("/batch-move-group", s.hostService.BatchMoveHostsGroup)
		hosts.POST("/batch-parent-host", s.hostService.BatchAssignHostsParent)
		hosts.POST("/batch-tags", s.hostService.BatchUpdateHostsTags)
		hosts.POST("/batch-delete", s.hostService.BatchDeleteHosts)
		hosts.GET("/:id/machine-identity/events",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionView),
			s.hostService.ListMachineIdentityEvents)
		hosts.POST("/:id/machine-identity/detect",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionCollect),
			s.hostService.DetectMachineIdentity)
		hosts.PUT("/:id/machine-identity",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionEdit),
			s.hostService.SetMachineIdentityLock)
		hosts.POST("/:id/inspection",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionCollect),
			s.hostInspectionService.RunHostInspection)
		hosts.GET("/:id/inspection-reports/latest",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionView),
			s.hostInspectionService.GetLatestReport)
		hosts.GET("/:id/trends",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionView),
			s.hostService.GetMetricTrend)
		hosts.GET("/resource-summaries", s.hostService.GetResourceSummaries)

		// 查看权限 - 查看主机详情
		hosts.GET("/:id",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionView),
			s.hostService.GetHost)

		// 编辑权限 - 创建、修改主机配置
		hosts.POST("", s.hostService.CreateHost)
		hosts.PUT("/:id",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionEdit),
			s.hostService.UpdateHost)

		// 删除权限 - 删除主机
		hosts.DELETE("/:id",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionDelete),
			s.hostService.DeleteHost)

		// 采集权限 - 采集主机信息
		hosts.POST("/:id/collect",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionCollect),
			s.hostService.CollectHostInfo)
		hosts.POST("/:id/test", s.authMiddleware.RequireHostPermission(rbacbiz.PermissionCollect), s.hostService.TestHostConnection)
		hosts.GET("/:id/agent/bootstrap",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionEdit),
			s.agentService.GetHostBootstrap)
		hosts.PUT("/:id/agent/site-gateway",
			s.authMiddleware.RequireAdmin(), s.authMiddleware.RequireHostPermission(rbacbiz.PermissionEdit), s.agentService.SiteGatewayBindHost)
		hosts.POST("/:id/agent/site-preflight",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionEdit), s.agentService.SiteGatewayPreflight)
		hosts.GET("/:id/agent/capabilities",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionView),
			s.agentService.GetMonitoringCapability)
		hosts.GET("/:id/agent/monitoring-recommendations",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionView),
			s.agentService.GetMonitoringRecommendations)
		hosts.POST("/:id/desktop/sessions",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionDesktop),
			s.desktopService.CreateDesktopSession)
		hosts.POST("/:id/desktop/site-preflight",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionDesktop),
			s.desktopService.SiteRDPPreflight)

		// 文件管理权限 - 文件上传、下载、删除
		hosts.GET("/:id/files",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionFile),
			s.hostService.ListHostFiles)
		hosts.POST("/:id/files/upload",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionFile),
			s.hostService.UploadHostFile)
		hosts.GET("/:id/files/download",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionFile),
			s.hostService.DownloadHostFile)
		hosts.DELETE("/:id/files",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionFile),
			s.hostService.DeleteHostFile)
	}

	r.GET("/host-inspection-tasks", s.hostInspectionService.ListTasks)

	hostInspectionReports := r.Group("/host-inspection-reports")
	{
		hostInspectionReports.GET("", s.hostInspectionService.ListReports)
		hostInspectionReports.GET("/:id", s.hostInspectionService.GetReport)
		hostInspectionReports.GET("/:id/comparison", s.hostInspectionService.CompareReport)
		hostInspectionReports.GET("/:id/export", s.hostInspectionService.ExportReport)
		hostInspectionReports.POST("/:id/email", s.hostInspectionService.EmailReport)
	}

	hostInspectionBatches := r.Group("/host-inspection-batches")
	{
		hostInspectionBatches.POST("", s.hostInspectionService.CreateBatch)
		hostInspectionBatches.GET("", s.hostInspectionService.ListBatches)
		hostInspectionBatches.GET("/:id", s.hostInspectionService.GetBatch)
		hostInspectionBatches.POST("/:id/retry-failed", s.hostInspectionService.RetryFailedBatch)
		hostInspectionBatches.GET("/:id/export", s.hostInspectionService.ExportBatch)
		hostInspectionBatches.POST("/:id/email", s.hostInspectionService.EmailBatch)
	}

	r.GET("/host-inspection-monitor-rules", s.hostInspectionService.ListInspectionMonitorRules)
	hostInspectionTemplates := r.Group("/host-inspection-templates")
	{
		hostInspectionTemplates.GET("", s.hostInspectionService.ListInspectionTemplates)
		hostInspectionTemplates.POST("", s.hostInspectionService.CreateInspectionTemplate)
		hostInspectionTemplates.GET("/:id", s.hostInspectionService.GetInspectionTemplate)
		hostInspectionTemplates.PUT("/:id", s.hostInspectionService.UpdateInspectionTemplate)
		hostInspectionTemplates.DELETE("/:id", s.hostInspectionService.DeleteInspectionTemplate)
	}
	hostInspectionIssues := r.Group("/host-inspection-issues")
	{
		hostInspectionIssues.GET("", s.hostInspectionService.ListIssues)
		hostInspectionIssues.GET("/:id", s.hostInspectionService.GetIssue)
		hostInspectionIssues.GET("/:id/events", s.hostInspectionService.ListIssueEvents)
		hostInspectionIssues.POST("/:id/actions", s.hostInspectionService.ApplyIssueAction)
		hostInspectionIssues.POST("/:id/recheck", s.hostInspectionService.RecheckIssue)
	}
	r.GET("/host-inspection/deliveries", s.hostInspectionService.ListDeliveries)
	r.POST("/host-inspection/deliveries/:id/retry", s.hostInspectionService.RetryDelivery)

	hostInspectionEmailLogs := r.Group("/host-inspection-email-logs")
	{
		hostInspectionEmailLogs.GET("", s.hostInspectionService.ListEmailLogs)
	}

	hostInspectionSchedules := r.Group("/host-inspection-schedules")
	{
		hostInspectionSchedules.GET("", s.hostInspectionService.ListSchedules)
		hostInspectionSchedules.POST("", s.hostInspectionService.CreateSchedule)
		hostInspectionSchedules.GET("/:id", s.hostInspectionService.GetSchedule)
		hostInspectionSchedules.PUT("/:id", s.hostInspectionService.UpdateSchedule)
		hostInspectionSchedules.DELETE("/:id", s.hostInspectionService.DeleteSchedule)
		hostInspectionSchedules.POST("/:id/toggle", s.hostInspectionService.ToggleSchedule)
		hostInspectionSchedules.POST("/:id/run-now", s.hostInspectionService.RunScheduleNow)
		hostInspectionSchedules.GET("/:id/runs", s.hostInspectionService.ListScheduleRuns)
	}

	agents := r.Group("/agents")
	{
		agents.GET("", s.agentService.List)
		agents.GET("/governance", s.agentService.Governance)
		agents.POST("/deploy", s.agentService.Deploy)
		agents.POST("/reinstall", s.agentService.Reinstall)
		agents.POST("/safe-upgrade", s.agentService.SafeUpgrade)
		agents.GET("/safe-upgrades", s.agentService.ListSafeUpgrades)
		agents.GET("/safe-upgrades/:id", s.agentService.GetSafeUpgrade)
		agents.POST("/uninstall", s.agentService.Uninstall)
		agents.GET("/jobs/:id", s.agentService.GetJob)
		agents.GET("/:id/inventory",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionView),
			s.agentService.GetInventory)
	}

	// 凭证管理
	credentials := r.Group("/credentials")
	{
		credentials.GET("", s.authMiddleware.RequireMenuPermission(permCredentialView), s.hostService.ListCredentials)
		// /all 仅为旧客户端保留，新消费者必须使用带 targetType/purpose 的 options。
		// 两个下拉接口都属于“绑定”能力，不要求用户同时拥有凭据中心详情查看权。
		credentials.GET("/all", s.authMiddleware.RequireMenuPermission(permCredentialBind), s.hostService.GetAllCredentials)
		credentials.GET("/options", s.authMiddleware.RequireMenuPermission(permCredentialBind), s.hostService.GetCredentialOptions)
		credentials.GET("/:id/bindings", s.authMiddleware.RequireMenuPermission(permCredentialView), s.hostService.GetCredentialBindings)
		credentials.GET("/:id", s.authMiddleware.RequireMenuPermission(permCredentialView), s.hostService.GetCredential)
		credentials.POST("", s.authMiddleware.RequireMenuPermission(permCredentialCreate), s.hostService.CreateCredential)
		credentials.PUT("/:id", s.authMiddleware.RequireMenuPermission(permCredentialUpdate), s.hostService.UpdateCredential)
		credentials.POST("/:id/rotate", s.authMiddleware.RequireMenuPermission(permCredentialRotate), s.hostService.RotateCredential)
		credentials.POST("/:id/verify", s.authMiddleware.RequireMenuPermission(permCredentialTest), s.hostService.VerifyCredential)
		// /test 是旧前端兼容别名；该操作仅验证本地结构和密文完整性，不发起连接。
		credentials.POST("/:id/test", s.authMiddleware.RequireMenuPermission(permCredentialTest), s.hostService.VerifyCredential)
		credentials.DELETE("/:id", s.authMiddleware.RequireMenuPermission(permCredentialDelete), s.hostService.DeleteCredential)
	}

	// 云平台账号管理
	cloudAccounts := r.Group("/cloud-accounts", s.authMiddleware.RequireMenuPermission("cloud-accounts"))
	{
		cloudAccounts.GET("", s.hostService.ListCloudAccounts)
		cloudAccounts.GET("/all", s.hostService.GetAllCloudAccounts)
		cloudAccounts.GET("/:id", s.hostService.GetCloudAccount)
		cloudAccounts.GET("/:id/regions", s.hostService.GetCloudRegions)
		cloudAccounts.GET("/:id/instances", s.hostService.GetCloudInstances)
		cloudAccounts.POST("", s.hostService.CreateCloudAccount)
		cloudAccounts.PUT("/:id", s.hostService.UpdateCloudAccount)
		cloudAccounts.DELETE("/:id", s.hostService.DeleteCloudAccount)
		cloudAccounts.POST("/import", s.authMiddleware.RequireAdmin(), s.hostService.ImportFromCloud)
	}

	// 云费用管理。读与同步均通过独立按钮权限控制，避免拥有云账号管理
	// 权限的用户自动获得成本数据和外部账单拉取能力。
	cloudBilling := r.Group("/cloud-billing")
	{
		cloudBilling.GET("/overview", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.cloudBillingService.GetOverview)
		cloudBilling.GET("/records", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.cloudBillingService.ListRecords)
		cloudBilling.GET("/breakdown", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.cloudBillingService.ListBreakdown)
		cloudBilling.GET("/sync-jobs", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.cloudBillingService.ListSyncJobs)
		cloudBilling.POST("/sync", s.authMiddleware.RequireMenuPermission(permCloudBillingSync), s.cloudBillingService.Sync)
		cloudBilling.GET("/amap-sources", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.authMiddleware.RequireMenuPermission(permCloudBillingSource), s.cloudBillingService.ListAmapBillingSources)
		cloudBilling.POST("/amap-sources", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.authMiddleware.RequireMenuPermission(permCloudBillingSource), s.cloudBillingService.CreateAmapBillingSource)
		cloudBilling.PUT("/amap-sources/:id", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.authMiddleware.RequireMenuPermission(permCloudBillingSource), s.cloudBillingService.UpdateAmapBillingSource)
		cloudBilling.DELETE("/amap-sources/:id", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.authMiddleware.RequireMenuPermission(permCloudBillingSource), s.cloudBillingService.DeleteAmapBillingSource)
		cloudBilling.POST("/amap-sources/:id/verify", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.authMiddleware.RequireMenuPermission(permCloudBillingSource), s.cloudBillingService.VerifyAmapBillingSource)
		cloudBilling.POST("/amap-sources/:id/probe", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.authMiddleware.RequireMenuPermission(permCloudBillingSource), s.cloudBillingService.ProbeAmapBillingSource)
		cloudBilling.POST("/amap-sources/sync", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.authMiddleware.RequireMenuPermission(permCloudBillingSync), s.authMiddleware.RequireMenuPermission(permCloudBillingSource), s.cloudBillingService.SyncAmap)
		cloudBilling.GET("/amap-service-usage", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.authMiddleware.RequireMenuPermission(permCloudBillingSource), s.cloudBillingService.ListAmapServiceUsage)
		cloudBilling.POST("/amap-sources/:id/service-usage/sync", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.authMiddleware.RequireMenuPermission(permCloudBillingSync), s.authMiddleware.RequireMenuPermission(permCloudBillingSource), s.cloudBillingService.SyncAmapServiceUsage)
		// The detailed-bill result includes validation totals, so it requires both
		// the explicit external-sync permission and the normal billing-view
		// permission. This prevents a sync-only role from reading cost data.
		cloudBilling.POST("/aliyun-details/sync", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.authMiddleware.RequireMenuPermission(permCloudBillingSync), s.cloudBillingService.SyncAliyunBillDetails)
		cloudBilling.POST("/aliyun-bill-dates/sync", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.authMiddleware.RequireMenuPermission(permCloudBillingSync), s.cloudBillingService.SyncAliyunBillDates)
		cloudBilling.GET("/aliyun-oss-sources", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.authMiddleware.RequireMenuPermission(permCloudBillingOSSDetail), s.cloudBillingService.ListAliyunBillOSSSources)
		cloudBilling.POST("/aliyun-oss-sources", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.authMiddleware.RequireMenuPermission(permCloudBillingSync), s.authMiddleware.RequireMenuPermission(permCloudBillingOSSDetail), s.cloudBillingService.CreateAliyunBillOSSSource)
		cloudBilling.PUT("/aliyun-oss-sources/:id", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.authMiddleware.RequireMenuPermission(permCloudBillingSync), s.authMiddleware.RequireMenuPermission(permCloudBillingOSSDetail), s.cloudBillingService.UpdateAliyunBillOSSSource)
		cloudBilling.DELETE("/aliyun-oss-sources/:id", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.authMiddleware.RequireMenuPermission(permCloudBillingSync), s.authMiddleware.RequireMenuPermission(permCloudBillingOSSDetail), s.cloudBillingService.DeleteAliyunBillOSSSource)
		cloudBilling.POST("/aliyun-oss-sources/:id/scan", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.authMiddleware.RequireMenuPermission(permCloudBillingSync), s.authMiddleware.RequireMenuPermission(permCloudBillingOSSDetail), s.cloudBillingService.ScanAliyunBillOSSObjects)
		cloudBilling.GET("/aliyun-oss-imports", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.authMiddleware.RequireMenuPermission(permCloudBillingOSSDetail), s.cloudBillingService.ListAliyunBillOSSImports)
		cloudBilling.POST("/aliyun-oss-imports", s.authMiddleware.RequireMenuPermission(permCloudBillingView), s.authMiddleware.RequireMenuPermission(permCloudBillingSync), s.authMiddleware.RequireMenuPermission(permCloudBillingOSSDetail), s.cloudBillingService.ImportAliyunBillOSSDetails)
	}

	// 虚拟化平台管理（一期：平台/拓扑/纳管基础能力）
	virtualization := r.Group("/virtualization")
	virtualization.Use(s.authMiddleware.RequireAdmin())
	{
		virtualization.GET("/settings", s.virtualizationService.GetSettings)
		virtualization.PUT("/settings", s.virtualizationService.UpdateSettings)
		virtualization.GET("/action-logs", s.virtualizationService.ListActionLogs)

		platforms := virtualization.Group("/platforms")
		{
			platforms.GET("", s.virtualizationService.ListPlatforms)
			platforms.POST("", s.virtualizationService.CreatePlatform)
			platforms.GET("/:id", s.virtualizationService.GetPlatform)
			platforms.PUT("/:id", s.virtualizationService.UpdatePlatform)
			platforms.DELETE("/:id", s.virtualizationService.DeletePlatform)
			platforms.GET("/:id/trend", s.virtualizationService.GetPlatformTrend)
			platforms.POST("/:id/test", s.virtualizationService.TestPlatform)
			platforms.POST("/:id/sync", s.virtualizationService.SyncPlatform)
			platforms.GET("/:id/sync-jobs", s.virtualizationService.ListSyncJobs)
		}

		clusters := virtualization.Group("/clusters")
		{
			clusters.GET("/:id/trend", s.virtualizationService.GetClusterTrend)
		}

		virtualization.GET("/topology", s.virtualizationService.GetTopology)
		virtualization.PUT("/hosts/:id/asset-binding", s.virtualizationService.BindHostAsset)

		guests := virtualization.Group("/guests")
		{
			guests.GET("", s.virtualizationService.ListGuests)
			guests.GET("/:id", s.virtualizationService.GetGuest)
			guests.GET("/:id/precheck", s.virtualizationService.PrecheckGuestOnboard)
			guests.POST("/:id/console-link", s.virtualizationService.CreateGuestConsoleLink)
			guests.POST("/:id/power", s.virtualizationService.PowerGuest)
			guests.GET("/:id/snapshots", s.virtualizationService.ListGuestSnapshots)
			guests.POST("/:id/snapshots", s.virtualizationService.CreateGuestSnapshot)
			guests.POST("/:id/snapshots/rollback", s.virtualizationService.RollbackGuestSnapshot)
			guests.POST("/:id/snapshots/delete", s.virtualizationService.DeleteGuestSnapshot)
			guests.POST("/:id/onboard", s.virtualizationService.BindGuest)
			guests.POST("/:id/bind", s.virtualizationService.BindGuest)
			guests.POST("/:id/unbind", s.virtualizationService.UnbindGuest)
		}
	}

	// SSH终端 - 终端权限
	terminal := r.Group("/asset/terminal")
	{
		terminal.POST("/:id/ticket",
			s.authMiddleware.RequireHostPermission(rbacbiz.PermissionTerminal),
			s.IssueTerminalTicket)
		terminal.POST("/:id/resize", s.ResizeTerminal)
	}

	// 终端审计
	terminalSessions := r.Group("/terminal-sessions")
	{
		terminalSessions.GET("",
			s.authMiddleware.RequireMenuPermission("asset_terminal_audit"),
			s.terminalAuditHandler.ListTerminalSessions)
		terminalSessions.GET("/:id/play",
			s.authMiddleware.RequireMenuPermission("asset_terminal_audit"),
			s.terminalAuditHandler.PlayTerminalSession)
		terminalSessions.GET("/:id/download",
			s.authMiddleware.RequireMenuPermission("asset_terminal_audit"),
			s.terminalAuditHandler.DownloadTerminalSession)
		terminalSessions.GET("/:id/events",
			s.authMiddleware.RequireMenuPermission("asset_terminal_audit"),
			s.terminalAuditHandler.ListTerminalSessionEvents)
	}

	desktopSessions := r.Group("/desktop-sessions")
	{
		desktopSessions.GET("",
			s.authMiddleware.RequireMenuPermission("asset_terminal_audit"),
			s.desktopService.ListDesktopSessions)
		desktopSessions.GET("/:id/recording",
			s.authMiddleware.RequireMenuPermission("asset_terminal_audit"),
			s.desktopService.DownloadDesktopSessionRecording)
		desktopSessions.GET("/:id/recording/play",
			s.authMiddleware.RequireMenuPermission("asset_terminal_audit"),
			s.desktopService.PlayDesktopSessionRecording)
		desktopSessions.GET("/:id", s.desktopService.GetDesktopSession)
		desktopSessions.POST("/:id/connect", s.desktopService.ConnectDesktopSession)
		desktopSessions.POST("/:id/connected", s.desktopService.ConnectedDesktopSession)
		desktopSessions.GET("/:id/diagnostics", s.desktopService.GetDesktopDiagnostics)
		desktopSessions.POST("/:id/diagnostics", s.desktopService.RecordDesktopDiagnostics)
		desktopSessions.POST("/:id/recording/chunks", s.desktopService.AppendDesktopRecording)
		desktopSessions.POST("/:id/recording/complete", s.desktopService.CompleteDesktopRecording)
		desktopSessions.GET("/:id/files/capabilities", s.desktopService.GetDesktopFileCapabilities)
		desktopSessions.GET("/:id/files", s.desktopService.ListDesktopSessionFiles)
		desktopSessions.POST("/:id/files/upload", s.desktopService.UploadDesktopSessionFile)
		desktopSessions.GET("/:id/files/download", s.desktopService.DownloadDesktopSessionFile)
		desktopSessions.PUT("/:id/files/transfers/:transferId", s.desktopService.InitDesktopFileTransfer)
		desktopSessions.PATCH("/:id/files/transfers/:transferId/chunks", s.desktopService.AppendDesktopFileTransferChunk)
		desktopSessions.GET("/:id/files/transfers/:transferId", s.desktopService.GetDesktopFileTransfer)
		desktopSessions.DELETE("/:id/files/transfers/:transferId", s.desktopService.CancelDesktopFileTransfer)
		desktopSessions.POST("/:id/files/clipboard-audit", s.desktopService.RecordDesktopClipboardFileAudit)
		desktopSessions.POST("/:id/heartbeat", s.desktopService.HeartbeatDesktopSession)
		desktopSessions.POST("/:id/close", s.desktopService.CloseDesktopSession)
	}
}

func (s *HTTPServer) AppendNetworkDeviceMetrics(ctx context.Context, writer io.Writer) {
	if s.networkDeviceMonitor != nil {
		s.networkDeviceMonitor.AppendMetrics(ctx, writer)
	}
}

func (s *HTTPServer) RegisterPublicRoutes(r *gin.RouterGroup) {
	site := r.Group("/site-gateways")
	site.POST("/enroll", s.agentService.SiteGatewayEnroll)
	site.GET("/health", s.agentService.SiteGatewayHealth)
	site.POST("/heartbeat", s.agentService.SiteGatewayHeartbeat)
	site.POST("/self-report", s.agentService.SiteGatewaySelfReport)
	site.POST("/claim", s.agentService.SiteGatewayClaim)
	site.GET("/terminal", s.agentService.SiteTerminalAttach)
	site.GET("/rdp", s.agentService.SiteRDPAttach)
	site.GET("/files", s.agentService.SiteFilesAttach)
	site.POST("/tasks/:id/result", s.agentService.SiteGatewayResult)
	site.POST("/upgrade/claim", s.agentService.SiteGatewayClaimUpgrade)
	site.GET("/upgrade/:id/package", s.agentService.SiteGatewayUpgradePackage)
	site.POST("/upgrade/:id/report", s.agentService.SiteGatewayReportUpgrade)
	site.GET("/metrics/targets", s.agentService.SiteGatewayMetricTargets)
	site.POST("/metrics/write", s.agentService.SiteGatewayMetricsWrite)
	site.GET("/binary/:arch", s.agentService.SiteGatewayBinary)
	r.GET("/desktop-sessions/:id/tunnel", s.desktopService.TunnelDesktopSession)
	// WebSocket 握手无法携带 Authorization header，因此只允许使用认证端点
	// 签发的短期、单次、绑定主机的 opaque ticket 进入这条公开路由。
	terminal := r.Group("/asset/terminal")
	terminal.GET("/:id", s.HandleSSHConnection)

	agents := r.Group("/agents")
	{
		agents.GET("/install.ps1", s.agentService.InstallPowerShellScript)
		agents.GET("/install.sh", s.agentService.InstallShellScript)
		agents.GET("/download/:os/:arch", s.agentService.DownloadBinary)
		agents.GET("/echo-ip", s.agentService.EchoIP)
		agents.POST("/register", s.agentService.Register)
		agents.POST("/report", s.agentService.Report)
	}
}

// NewAssetServices 创建asset相关的服务
func NewAssetServices(db *gorm.DB, cfg *conf.Config) (
	*assetService.AssetGroupService,
	*assetService.HostService,
	*assetService.CloudBillingService,
	*assetService.HostInspectionService,
	*assetService.AgentService,
	*assetService.DesktopService,
	*assetService.VirtualizationService,
	*TerminalManager,
) {
	// 初始化Repository
	assetGroupRepo := assetdata.NewAssetGroupRepo(db)
	hostRepo := assetdata.NewHostRepo(db)
	credentialRepo := assetdata.NewCredentialRepo(db)
	cloudAccountRepo := assetdata.NewCloudAccountRepo(db)
	cloudBillingRepo := assetdata.NewCloudBillingRepo(db)
	amapBillingSourceRepo := assetdata.NewAmapBillingSourceRepo(db)
	amapBillingLockRepo := assetdata.NewAmapBillingLockRepo(db)
	amapServiceUsageRepo := assetdata.NewAmapServiceUsageRepo(db)
	aliyunBillDetailStageRepo := assetdata.NewAliyunBillDetailStageRepo(db)
	aliyunBillOSSSourceRepo := assetdata.NewAliyunBillOSSSourceRepo(db)
	cloudBillingTaskRepo := assetdata.NewCloudBillingTaskRepo(db)
	cloudBillingLockRepo := assetdata.NewCloudBillingLockRepo(db)
	agentRepo := assetdata.NewAssetAgentRepo(db)
	hostInventoryRepo := assetdata.NewAssetHostInventoryRepo(db)
	hostMachineIdentityRepo := assetdata.NewHostMachineIdentityRepo(db)
	hostInspectionRepo := assetdata.NewHostInspectionRepo(db)
	publicIPHistoryRepo := assetdata.NewAssetHostPublicIPHistoryRepo(db)
	agentJobRepo := assetdata.NewAssetAgentJobRepo(db)
	desktopSessionRepo := assetdata.NewDesktopSessionRepo(db)
	virtualizationPlatformRepo := assetdata.NewVirtualizationPlatformRepo(db)
	virtualizationClusterRepo := assetdata.NewVirtualizationClusterRepo(db)
	virtualizationHostRepo := assetdata.NewVirtualizationHostRepo(db)
	virtualizationGuestRepo := assetdata.NewVirtualizationGuestRepo(db)
	virtualizationGuestBindingRepo := assetdata.NewVirtualizationGuestBindingRepo(db)
	virtualizationSyncJobRepo := assetdata.NewVirtualizationSyncJobRepo(db)
	virtualizationMetricRepo := assetdata.NewVirtualizationPlatformMetricRepo(db)
	virtualizationClusterMetricRepo := assetdata.NewVirtualizationClusterMetricRepo(db)
	virtualizationActionLogRepo := assetdata.NewVirtualizationActionLogRepo(db)
	virtualizationPolicyRepo := assetdata.NewVirtualizationPolicyRepo(db)
	assetPermissionRepo := rbacdata.NewAssetPermissionRepo(db)
	checkQueuedHostAccess := func(operation uint) func(context.Context, uint, uint) bool {
		return func(ctx context.Context, userID, hostID uint) bool {
			active, err := rbacdata.IsActiveUser(ctx, db, userID)
			if err != nil || !active {
				return false
			}
			allowed, err := assetPermissionRepo.CheckHostOperationPermission(ctx, userID, hostID, operation)
			return err == nil && allowed
		}
	}

	// 初始化UseCase
	assetGroupUseCase := assetbiz.NewAssetGroupUseCase(assetGroupRepo)
	credentialUseCase := assetbiz.NewCredentialUseCase(credentialRepo, hostRepo)
	cloudAccountUseCase := assetbiz.NewCloudAccountUseCase(cloudAccountRepo)
	cloudBillingUseCase := assetbiz.NewCloudBillingUseCaseWithAmapBillingCollectorAndUsage(
		cloudAccountRepo,
		cloudBillingRepo,
		hostRepo,
		assetbiz.NewCloudBillingProviders(cfg.CloudBilling.GetMaxRecordsPerSync()),
		cloudBillingTaskRepo,
		cloudBillingLockRepo,
		aliyunBillDetailStageRepo,
		aliyunBillOSSSourceRepo,
		assetbiz.NewAliyunBillOSSReader(),
		amapBillingSourceRepo,
		amapBillingLockRepo,
		amapServiceUsageRepo,
		[]byte(cfg.Server.JWTSecret),
		assetbiz.NewAmapBillingReader(cfg.CloudBilling.GetMaxRecordsPerSync()),
	)
	hostUseCase := assetbiz.NewHostUseCase(hostRepo, credentialRepo, assetGroupRepo, cloudAccountRepo, agentRepo, hostInventoryRepo, cfg.Monitoring.Prometheus, []byte(cfg.Server.JWTSecret))
	hostUseCase.SetMachineIdentityRepo(hostMachineIdentityRepo)
	monitorService.SetAvailabilityAgentExecutor(hostUseCase.ExecuteAvailabilityProbe)
	hostInspectionUseCase := assetbiz.NewHostInspectionUseCase(hostInspectionRepo, hostRepo, assetGroupRepo, hostInventoryRepo, hostUseCase, cfg.HostInspection, cfg.Agent)
	hostInspectionUseCase.SetMonitorProvider(monitorService.NewHostAlertService(db))
	hostInspectionUseCase.SetManualAuthorization(checkQueuedHostAccess(rbacbiz.PermissionCollect))
	hostInspectionUseCase.SetBrandProvider(func(ctx context.Context) string {
		var row struct {
			Value string `gorm:"column:value"`
		}
		if err := db.WithContext(ctx).Table("sys_config").Select("value").Where("`key` = ? AND deleted_at IS NULL", "system_name").Limit(1).Scan(&row).Error; err != nil {
			return ""
		}
		return row.Value
	})
	if err := hostInspectionUseCase.AddInspectionSource(monitorService.NewAvailabilityInspectionSource(db)); err != nil {
		panic(err)
	}
	if err := hostInspectionUseCase.AddInspectionSource(monitorService.NewApplicationLogInspectionSource(db)); err != nil {
		panic(err)
	}
	hostInspectionDispatcher := newHostInspectionScheduleAlertDispatcher(db)
	hostInspectionEmailUseCase := assetbiz.NewHostInspectionEmailUseCase(hostInspectionUseCase, hostInspectionDispatcher)
	hostInspectionScheduleUseCase := assetbiz.NewHostInspectionScheduleUseCase(
		hostInspectionRepo,
		hostRepo,
		hostInspectionUseCase,
		cfg.HostInspection,
		hostInspectionDispatcher,
	)
	hostInspectionScheduleUseCase.SetHostAuthorization(checkQueuedHostAccess(rbacbiz.PermissionCollect))
	siteGatewayRepo := assetdata.NewAgentSiteGatewayRepo(db)
	hostInspectionUseCase.SetSiteGatewayRepo(siteGatewayRepo)
	hostInspectionScheduleUseCase.SetSiteGatewayRepo(siteGatewayRepo)
	agentUseCase := assetbiz.NewAgentUseCase(hostRepo, credentialRepo, agentRepo, hostInventoryRepo, publicIPHistoryRepo, agentJobRepo, cfg.Server.JWTSecret, cfg.Agent, cfg.Monitoring.Prometheus)
	agentUseCase.SetMachineIdentityRepo(hostMachineIdentityRepo)
	agentUseCase.SetUpgradeRepo(assetdata.NewAgentUpgradeRepo(db))
	agentUseCase.SetUpgradeAuthorization(checkQueuedHostAccess(rbacbiz.PermissionEdit))
	agentUseCase.SetSiteGatewayRepo(siteGatewayRepo)
	agentUseCase.SetAssetGroupUseCase(assetGroupUseCase)
	agentUseCase.SetSiteGatewayUpgradeRepo(assetdata.NewSiteGatewayUpgradeRepo(db))
	siteGatewayPreflightRepo := assetdata.NewSiteGatewayPreflightRepo(db)
	agentUseCase.SetSiteGatewayPreflightRepo(siteGatewayPreflightRepo)
	hostUseCase.SetAgentSiteGateway(agentUseCase)
	desktopSessionUseCase := assetbiz.NewDesktopSessionUseCase(hostRepo, credentialRepo, desktopSessionRepo, cfg.Desktop)
	desktopSessionUseCase.SetSiteRDPConnector(agentUseCase)
	desktopSessionUseCase.SetSitePreflightRepo(siteGatewayPreflightRepo)
	desktopSessionUseCase.StartStaleSessionReconciler(context.Background())
	virtualizationUseCase := assetbiz.NewVirtualizationUseCase(
		virtualizationPlatformRepo,
		virtualizationClusterRepo,
		virtualizationHostRepo,
		virtualizationGuestRepo,
		virtualizationGuestBindingRepo,
		virtualizationSyncJobRepo,
		virtualizationMetricRepo,
		virtualizationClusterMetricRepo,
		virtualizationActionLogRepo,
		virtualizationPolicyRepo,
		hostRepo,
	)
	virtualizationUseCase.SetMachineIdentityRepo(hostMachineIdentityRepo)
	assetPermissionUseCase := rbacbiz.NewAssetPermissionUseCase(assetPermissionRepo)

	// 初始化Service
	assetGroupService := assetService.NewAssetGroupService(assetGroupUseCase, assetPermissionUseCase)
	assetGroupService.SetHostRepo(hostRepo)
	assetGroupService.SetHostUseCase(hostUseCase)
	hostService := assetService.NewHostService(hostUseCase, credentialUseCase, cloudAccountUseCase, assetPermissionUseCase)
	hostService.SetGroupPermissionChecker(assetPermissionRepo.CheckGroupOperationPermission)
	cloudBillingService := assetService.NewCloudBillingService(cloudBillingUseCase)
	hostInspectionService := assetService.NewHostInspectionService(hostInspectionUseCase, hostInspectionScheduleUseCase, hostInspectionEmailUseCase, assetPermissionUseCase, cfg.HostInspection)
	agentService := assetService.NewAgentService(agentUseCase, assetPermissionUseCase, cfg)
	desktopService := assetService.NewDesktopService(desktopSessionUseCase, hostUseCase, assetPermissionUseCase)
	virtualizationService := assetService.NewVirtualizationService(virtualizationUseCase)

	// 初始化TerminalManager
	recordingStore := newTerminalRecordingStore(cfg.Terminal)
	terminalManager := NewTerminalManager(hostUseCase, db, recordingStore)
	terminalManager.openSiteTerminal = agentUseCase.OpenSiteTerminal
	hostUseCase.SetSiteFileHostKeyCallback(func(ctx context.Context, hostID uint, address string) ssh.HostKeyCallback {
		return terminalHostKeyCallback(ctx, terminalDBHostKeyStore{db}, hostID, 0, address, nil)
	})
	_, _ = terminalManager.ReconcileOrphanTerminalSessions(context.Background(), time.Now())

	canTerminalHost := checkQueuedHostAccess(rbacbiz.PermissionTerminal)
	aiopsbiz.RegisterHostSSHProvider(&aiopsHostSSHAdapter{
		hostUseCase:     hostUseCase,
		db:              db,
		canTerminalHost: canTerminalHost,
	})

	return assetGroupService, hostService, cloudBillingService, hostInspectionService, agentService, desktopService, virtualizationService, terminalManager
}

type aiopsHostSSHAdapter struct {
	hostUseCase     *assetbiz.HostUseCase
	db              *gorm.DB
	canTerminalHost func(context.Context, uint, uint) bool
}

func (a *aiopsHostSSHAdapter) ExecuteReadOnlySSH(
	ctx context.Context,
	userID uint,
	isPlatformAdmin bool,
	hostID uint,
	command string,
	timeout time.Duration,
) (aiopsbiz.HostSSHExecResult, error) {
	var res aiopsbiz.HostSSHExecResult
	res.HostID = hostID
	res.Command = command
	if a == nil || a.hostUseCase == nil {
		return res, fmt.Errorf("主机 SSH 服务尚未初始化")
	}
	if !isPlatformAdmin && (a.canTerminalHost == nil || !a.canTerminalHost(ctx, userID, hostID)) {
		return res, fmt.Errorf("当前账号无目标主机 (#%d) 的 SSH 终端访问权限", hostID)
	}
	cleanCmd, reason, ok := aiopsbiz.ValidateReadOnlyHostSSHCommand(command)
	if !ok {
		return res, fmt.Errorf("安全护栏拒绝执行该命令: %s", reason)
	}
	t0 := time.Now()
	out, code, viaGW, hName, hIP, trunc, err := a.hostUseCase.ExecuteReadOnlyDiagnosticSSH(ctx, hostID, cleanCmd, timeout)
	res.DurationMs = time.Since(t0).Milliseconds()
	res.HostName = hName
	res.HostIP = hIP
	res.ViaSiteGateway = viaGW
	if viaGW != "" && a.db != nil {
		var hostRow struct {
			AgentSiteGatewayID uint
		}
		if a.db.WithContext(ctx).Table("hosts").Select("agent_site_gateway_id").Where("id = ?", hostID).Limit(1).Scan(&hostRow).Error == nil && hostRow.AgentSiteGatewayID > 0 {
			var gwRow struct {
				Name string
			}
			if a.db.WithContext(ctx).Table("asset_agent_site_gateways").Select("name").Where("id = ?", hostRow.AgentSiteGatewayID).Limit(1).Scan(&gwRow).Error == nil && gwRow.Name != "" {
				res.ViaSiteGateway = gwRow.Name
			}
		}
	}
	res.Output = aiopsbiz.RedactText(out)
	res.ExitCode = code
	res.Truncated = trunc
	return res, err
}
