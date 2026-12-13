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

package kubernetes

import (
	"context"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/ydcloud-dy/opshub/internal/biz/aiops"
	"github.com/ydcloud-dy/opshub/internal/plugin"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	appLogger "github.com/ydcloud-dy/opshub/pkg/logger"
	k8srepo "github.com/ydcloud-dy/opshub/plugins/kubernetes/data/repository"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/server"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"go.uber.org/zap"
)

// Plugin Kubernetes 插件实现
type Plugin struct {
	runtimeMu                sync.Mutex
	db                       *gorm.DB
	name                     string
	ctx                      context.Context
	cancelCtx                context.CancelFunc
	operations               *k8sservice.ResourceOperationService
	serviceAccess            *k8sservice.ServiceAccessGateway
	assetResolver            k8sservice.ExternalAssetResolver
	terminalSessionValidator server.TerminalSessionValidator
}

// New 创建插件实例
func New() *Plugin {
	return &Plugin{
		name: "kubernetes",
	}
}

// Name 返回插件名称
func (p *Plugin) Name() string {
	return "kubernetes"
}

// Description 返回插件描述
func (p *Plugin) Description() string {
	return "Kubernetes 集群管理插件"
}

// Version 返回插件版本
func (p *Plugin) Version() string {
	return "1.0.0"
}

// Author 返回插件作者
func (p *Plugin) Author() string {
	return "J"
}

// Enable 启用插件
func (p *Plugin) Enable(db *gorm.DB) error {
	p.runtimeMu.Lock()
	defer p.runtimeMu.Unlock()
	// Manager.Enable can be invoked repeatedly. Retain the same runtime so that
	// Disable always cancels every worker owned by this plugin instance.
	if p.ctx != nil && p.ctx.Err() == nil {
		return nil
	}
	p.db = db

	// 自动迁移所有插件相关的表
	models := []interface{}{
		&Cluster{},
		&model.K8sUserRoleBinding{},
		&model.UserKubeConfig{},
		&model.TerminalSession{},
		&model.ClusterInspection{},
		&model.WorkloadYAMLHistory{},
		&model.ClusterAddon{},
		&model.ClusterAddonTask{},
		&model.LoggingQueryRecord{},
		&model.LoggingTailSession{},
		&model.ContainerFileAudit{},
		&model.KubernetesAlertRule{},
		&model.KubernetesAlertState{},
		&model.TrafficGatewayDiagnosticAction{},
		&model.TrafficGatewayAudit{},
		&model.TrafficGatewayReportExport{},
		&model.TrafficGatewayManagedController{},
		&model.APMExternalEndpointAlias{},
	}

	for _, m := range models {
		if !db.Migrator().HasTable(m) {
			if err := db.AutoMigrate(m); err != nil {
				return err
			}
		}
	}
	if err := migrateTerminalSessionTargets(db); err != nil {
		return err
	}
	if err := migrateClusterStatusCache(db); err != nil {
		return err
	}
	if err := k8srepo.MigrateClusterKubeConfigs(db); err != nil {
		return err
	}
	// Shared logging integrations and traffic snapshots still use these tables.
	if err := runCapabilityV2Migrations(db); err != nil {
		return err
	}
	if err := migrateResourceYAMLHistory(db); err != nil {
		return err
	}

	if err := k8sservice.MigrateHelmReleasePlans(db); err != nil {
		return err
	}
	if err := k8sservice.MigrateStoragePlans(db); err != nil {
		return err
	}
	if err := k8sservice.MigrateResourceOperations(db); err != nil {
		return err
	}
	if err := k8sservice.MigratePlatformRoleAccess(db); err != nil {
		return err
	}
	if err := k8sservice.MigrateNamespaceAccess(db); err != nil {
		return err
	}
	if err := k8sservice.MigrateClientAccess(db); err != nil {
		return err
	}
	if err := k8sservice.MigrateCIReleaseCredentials(db); err != nil {
		return err
	}
	if err := k8sservice.MigrateDebugSessions(db); err != nil {
		return err
	}
	if err := k8sservice.MigrateCustomResourceAudit(db); err != nil {
		return err
	}
	if err := k8sservice.MigrateServiceAccessSessions(db); err != nil {
		return err
	}
	if err := k8sservice.MigrateApplications(db); err != nil {
		return err
	}
	clusterService := k8sservice.NewClusterService(db)
	if err := p.prepareOperations(db); err != nil {
		return err
	}
	aiops.RegisterKubernetesProvider(
		k8sservice.NewAIOpsK8sProvider(db, clusterService, p.operations, p.assetResolver).
			WithTracingBridge(server.NewAddonHandler(clusterService, db)),
	)
	p.ctx, p.cancelCtx = context.WithCancel(context.Background())
	var accessErr error
	p.serviceAccess, accessErr = k8sservice.NewServiceAccessGatewayFromEnv(db, clusterService)
	if accessErr == nil {
		accessErr = p.serviceAccess.Start(p.ctx)
	}
	if accessErr != nil {
		appLogger.Warn("Kubernetes Service 临时访问未启用", zap.Error(accessErr))
	}
	_ = db.Model(&model.TerminalSession{}).Where("status = ?", model.SessionStatusRecording).
		Update("status", model.SessionStatusFailed).Error
	go p.operations.Run(p.ctx)
	go p.startAlertScheduler(p.ctx, db)
	go clusterService.RunStatusSync(p.ctx)
	go k8sservice.NewPlatformRoleAccessService(db, clusterService).RunPendingRevocationSync(p.ctx)

	return nil
}

// prepareOperations is called with runtimeMu held. Handlers retain the same
// service through disable and re-enable while only its worker is restarted.
func (p *Plugin) prepareOperations(db *gorm.DB) error {
	if p.operations != nil {
		return nil
	}
	p.db = db
	clusterService := k8sservice.NewClusterService(db)
	operations := k8sservice.NewResourceOperationService(db, clusterService)
	if err := k8sservice.RegisterNamespaceAccessExecutor(operations, k8sservice.NewNamespaceAccessService(db, clusterService, operations)); err != nil {
		return err
	}
	if err := k8sservice.RegisterClientAccessExecutor(operations, k8sservice.NewClientAccessService(db, clusterService, operations)); err != nil {
		return err
	}
	if err := k8sservice.RegisterInspectionOperationExecutor(operations, k8sservice.NewInspectionService(db, clusterService)); err != nil {
		return err
	}
	if err := server.RegisterResourceActionExecutors(operations, clusterService); err != nil {
		return err
	}
	if err := server.RegisterCIReleaseExecutor(operations, clusterService, k8sservice.NewCIReleaseService(db, clusterService)); err != nil {
		return err
	}
	if err := k8sservice.RegisterHelmOperationExecutors(operations, k8sservice.NewHelmPlanService(db, clusterService)); err != nil {
		return err
	}
	if err := k8sservice.RegisterStorageOperationExecutors(operations, k8sservice.NewStoragePlanService(db, clusterService)); err != nil {
		return err
	}
	p.operations = operations
	return nil
}

func (p *Plugin) routeOperations(db *gorm.DB) *k8sservice.ResourceOperationService {
	p.runtimeMu.Lock()
	defer p.runtimeMu.Unlock()
	if err := p.prepareOperations(db); err != nil {
		appLogger.Error("Kubernetes 操作路由初始化失败", zap.Error(err))
		return nil
	}
	return p.operations
}

func migrateResourceYAMLHistory(db *gorm.DB) error {
	if err := db.AutoMigrate(&model.ResourceYAMLHistory{}); err != nil {
		return err
	}
	if db.Migrator().HasIndex(&model.ResourceYAMLHistory{}, "idx_k8s_resource_yaml_target") {
		if err := db.Migrator().DropIndex(&model.ResourceYAMLHistory{}, "idx_k8s_resource_yaml_target"); err != nil {
			return err
		}
	}
	return nil
}

// Disable 禁用插件
func (p *Plugin) Disable(db *gorm.DB) error {
	p.runtimeMu.Lock()
	defer p.runtimeMu.Unlock()
	if p.cancelCtx != nil {
		p.cancelCtx()
	}
	if p.serviceAccess != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = p.serviceAccess.Close(ctx)
	}
	return nil
}

// SetTerminalSessionValidator sets the platform session check before routes are registered.
func (p *Plugin) SetTerminalSessionValidator(validate func(context.Context, *rbacservice.JwtClaims) error) {
	p.terminalSessionValidator = validate
}

// RegisterRoutes 注册路由
func (p *Plugin) RegisterRoutes(router *gin.RouterGroup, db *gorm.DB) {
	group := router.Group("")
	group.Use(func(c *gin.Context) {
		if !p.runtimeEnabled() {
			c.AbortWithStatusJSON(503, gin.H{"code": 503, "message": "容器管理插件已停止"})
			return
		}
		c.Next()
	})
	server.RegisterRoutesWithTerminalSessionValidator(group, db, p.terminalSessionValidator, p.routeOperations(db))
	server.RegisterServiceAccessRoutesWithProvider(group.Group("/kubernetes"), func() *k8sservice.ServiceAccessGateway {
		p.runtimeMu.Lock()
		defer p.runtimeMu.Unlock()
		return p.serviceAccess
	})
	server.RegisterApplicationRoutesWithProvider(group.Group("/kubernetes"), func() *k8sservice.ApplicationService {
		p.runtimeMu.Lock()
		defer p.runtimeMu.Unlock()
		return k8sservice.NewApplicationService(p.db, k8sservice.NewClusterService(p.db), p.operations, p.assetResolver)
	})
}

// SetApplicationAssetResolver bridges platform assets without introducing a
// dependency from the independently built Kubernetes module to their services.
func (p *Plugin) SetApplicationAssetResolver(resolver k8sservice.ExternalAssetResolver) {
	p.runtimeMu.Lock()
	defer p.runtimeMu.Unlock()
	p.assetResolver = resolver
}

// RegisterPublicRoutes exposes only target-scoped CI credentials. Platform JWT
// authentication is deliberately unchanged for all normal plugin routes.
func (p *Plugin) RegisterPublicRoutes(router *gin.RouterGroup, db *gorm.DB, enabled func() bool) {
	server.RegisterCIPublicRoutes(router, k8sservice.NewCIReleaseService(db, k8sservice.NewClusterService(db)), p.routeOperations(db), func() bool {
		return p.runtimeEnabled() && enabled != nil && enabled()
	})
}

func (p *Plugin) runtimeEnabled() bool {
	p.runtimeMu.Lock()
	defer p.runtimeMu.Unlock()
	return p.ctx != nil && p.ctx.Err() == nil
}

func (p *Plugin) startAlertScheduler(ctx context.Context, db *gorm.DB) {
	if db == nil || ctx == nil {
		return
	}

	clusterService := k8sservice.NewClusterService(db)
	alertService := server.NewKubernetesAlertService(clusterService, db)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			alertService.CheckRules(ctx)
		}
	}
}

// GetMenus 获取菜单配置
func (p *Plugin) GetMenus() []plugin.MenuConfig {
	parentPath := "/kubernetes"

	return []plugin.MenuConfig{
		{
			Name:       "容器管理",
			Path:       parentPath,
			Icon:       "Platform",
			Sort:       100,
			Hidden:     false,
			ParentPath: "",
		},
		{
			Name:       "集群管理",
			Path:       "/kubernetes/clusters",
			Icon:       "OfficeBuilding",
			Sort:       1,
			Hidden:     false,
			ParentPath: parentPath,
		},
		{
			Name:       "节点管理",
			Path:       "/kubernetes/nodes",
			Icon:       "Monitor",
			Sort:       2,
			Hidden:     false,
			ParentPath: parentPath,
		},
		{
			Name:       "命名空间",
			Path:       "/kubernetes/namespaces",
			Icon:       "FolderOpened",
			Sort:       3,
			Hidden:     false,
			ParentPath: parentPath,
		},
		{
			Name:       "工作负载",
			Path:       "/kubernetes/workloads",
			Icon:       "Tools",
			Sort:       4,
			Hidden:     false,
			ParentPath: parentPath,
		},
		{Name: "资源探索", Path: "/kubernetes/explorer", Icon: "Search", Sort: 5, Hidden: false, ParentPath: parentPath},
		{Name: "扩展资源", Path: "/kubernetes/custom-resources", Icon: "Connection", Sort: 13, Hidden: true, ParentPath: parentPath},
		{Name: "应用与故障证据", Path: "/kubernetes/applications", Icon: "Connection", Sort: 14, Hidden: false, ParentPath: parentPath},
		{Name: "日志查询", Path: "/kubernetes/logging", Icon: "Document", Sort: 5, Hidden: false, ParentPath: parentPath},
		{Name: "链路追踪", Path: "/kubernetes/tracing", Icon: "Connection", Sort: 5, Hidden: false, ParentPath: parentPath},
		{
			Name:       "网络管理",
			Path:       "/kubernetes/network",
			Icon:       "Connection",
			Sort:       6,
			Hidden:     false,
			ParentPath: parentPath,
		},
		{
			Name:       "配置管理",
			Path:       "/kubernetes/config",
			Icon:       "Document",
			Sort:       7,
			Hidden:     false,
			ParentPath: parentPath,
		},
		{
			Name:       "存储管理",
			Path:       "/kubernetes/storage",
			Icon:       "Files",
			Sort:       8,
			Hidden:     false,
			ParentPath: parentPath,
		},
		{
			Name:       "访问控制",
			Path:       "/kubernetes/access",
			Icon:       "Lock",
			Sort:       9,
			Hidden:     false,
			ParentPath: parentPath,
		},
		{
			Name:       "终端审计",
			Path:       "/kubernetes/audit",
			Icon:       "View",
			Sort:       10,
			Hidden:     false,
			ParentPath: parentPath,
		},
		{Name: "查看全部 Kubernetes 终端录制", ParentPath: "/kubernetes/audit", Permission: server.TerminalAuditPermission},
		{
			Name:       "应用诊断",
			Path:       "/kubernetes/application-diagnosis",
			Icon:       "Cpu",
			Sort:       11,
			Hidden:     false,
			ParentPath: parentPath,
		},
		{
			Name:       "集群巡检",
			Path:       "/kubernetes/cluster-inspection",
			Icon:       "DocumentChecked",
			Sort:       12,
			Hidden:     false,
			ParentPath: parentPath,
		},
	}
}

// GetClusterClientset 获取指定集群的 clientset（供插件内部其他模块使用）
func (p *Plugin) GetClusterClientset(clusterID uint, kubeConfig string) (*kubernetes.Clientset, error) {
	config, err := clientcmd.RESTConfigFromKubeConfig([]byte(kubeConfig))
	if err != nil {
		return nil, err
	}

	return kubernetes.NewForConfig(config)
}

// Cluster 集群模型（用于 AutoMigrate）
type Cluster struct {
	ID             uint   `gorm:"primarykey"`
	CreatedAt      string `json:"createdAt"`
	UpdatedAt      string `json:"updatedAt"`
	Name           string `gorm:"size:100;not null;uniqueIndex"`
	Alias          string `gorm:"size:100"`
	APIEndpoint    string `gorm:"size:500;not null"`
	KubeConfig     string `gorm:"type:text;not null"`
	Version        string `gorm:"size:50"`
	Status         int    `gorm:"default:1"`
	Region         string `gorm:"size:100"`
	Provider       string `gorm:"size:50"`
	Description    string `gorm:"size:500"`
	CreatedBy      uint
	IsDeleted      bool       `gorm:"default:false;index"`
	NodeCount      int        `gorm:"default:0"`
	PodCount       int        `gorm:"default:0"`
	StatusSyncedAt *time.Time `gorm:"type:datetime"`
}

// TableName 指定表名
func (Cluster) TableName() string {
	return "k8s_clusters"
}
