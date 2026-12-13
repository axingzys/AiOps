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

package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
	mfabiz "github.com/ydcloud-dy/opshub/internal/biz/mfa"
	"github.com/ydcloud-dy/opshub/internal/conf"
	mfadata "github.com/ydcloud-dy/opshub/internal/data/mfa"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	"github.com/ydcloud-dy/opshub/internal/plugin"
	assetserver "github.com/ydcloud-dy/opshub/internal/server/asset"
	auditserver "github.com/ydcloud-dy/opshub/internal/server/audit"
	databaseserver "github.com/ydcloud-dy/opshub/internal/server/database"
	identityserver "github.com/ydcloud-dy/opshub/internal/server/identity"
	mfaserver "github.com/ydcloud-dy/opshub/internal/server/mfa"
	"github.com/ydcloud-dy/opshub/internal/server/rbac"
	systemserver "github.com/ydcloud-dy/opshub/internal/server/system"
	"github.com/ydcloud-dy/opshub/internal/service"
	mfaservice "github.com/ydcloud-dy/opshub/internal/service/mfa"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	appLogger "github.com/ydcloud-dy/opshub/pkg/logger"
	"github.com/ydcloud-dy/opshub/pkg/middleware"
	k8splugin "github.com/ydcloud-dy/opshub/plugins/kubernetes"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	monitorplugin "github.com/ydcloud-dy/opshub/plugins/monitor"
	monitorserver "github.com/ydcloud-dy/opshub/plugins/monitor/server"
	monitorservice "github.com/ydcloud-dy/opshub/plugins/monitor/service"
	nginxplugin "github.com/ydcloud-dy/opshub/plugins/nginx"
	sslcertplugin "github.com/ydcloud-dy/opshub/plugins/ssl-cert"
	taskplugin "github.com/ydcloud-dy/opshub/plugins/task"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// HTTPServer HTTP服务器
type HTTPServer struct {
	server                 *http.Server
	conf                   *conf.Config
	svc                    *service.Service
	db                     *gorm.DB
	pluginMgr              *plugin.Manager
	uploadSrv              *UploadServer
	database               *databaseserver.HTTPServer
	asset                  *assetserver.HTTPServer
	auditCancel            context.CancelFunc
	siteAgentReportMetrics *assetserver.SiteAgentReportMetrics
	siteAgentReportServer  *http.Server
	siteAgentReportCancel  context.CancelFunc
}

// NewHTTPServer 创建HTTP服务器
func NewHTTPServer(conf *conf.Config, svc *service.Service, db *gorm.DB, redisClient *redis.Client) *HTTPServer {
	// 设置Gin模式
	gin.SetMode(conf.Server.Mode)

	// 创建路由
	router := gin.New()

	// 使用中间件
	router.Use(middleware.Logger())
	router.Use(middleware.Recovery())
	router.Use(middleware.CORS())
	router.Use(middleware.AuditLogOperation(db))

	// 创建插件管理器
	pluginMgr := plugin.NewManager(db)

	// 创建上传服务
	uploadDir := "./web/public/uploads"
	uploadURL := "/uploads"
	uploadSrv := NewUploadServer(db, uploadDir, uploadURL)

	// 注册 Kubernetes 插件
	if err := pluginMgr.Register(k8splugin.New()); err != nil {
		appLogger.Error("注册Kubernetes插件失败", zap.Error(err))
	}

	// 注册 Task 插件
	if err := pluginMgr.Register(taskplugin.New()); err != nil {
		appLogger.Error("注册Task插件失败", zap.Error(err))
	}

	// 注册 Monitor 插件
	if err := pluginMgr.Register(monitorplugin.New()); err != nil {
		appLogger.Error("注册Monitor插件失败", zap.Error(err))
	}

	// 注册 Nginx 插件
	if err := pluginMgr.Register(nginxplugin.New()); err != nil {
		appLogger.Error("注册Nginx插件失败", zap.Error(err))
	}

	// 注册 ssl-cert 插件
	if err := pluginMgr.Register(sslcertplugin.New()); err != nil {
		appLogger.Error("注册ssl-cert插件失败", zap.Error(err))
	}

	// 注册路由
	s := &HTTPServer{
		conf:      conf,
		svc:       svc,
		db:        db,
		pluginMgr: pluginMgr,
		uploadSrv: uploadSrv,
	}
	if addr := strings.TrimSpace(conf.Monitoring.Prometheus.SiteAgentReportListenAddr); addr != "" {
		s.siteAgentReportMetrics = assetserver.NewSiteAgentReportMetrics(redisClient)
		metricsMux := http.NewServeMux()
		metricsMux.Handle("GET /metrics", s.siteAgentReportMetrics)
		s.siteAgentReportServer = &http.Server{
			Addr: addr, Handler: metricsMux, ReadHeaderTimeout: 3 * time.Second,
			WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second,
		}
	}

	// 恢复已启用插件的运行状态。
	s.enablePlugins()
	if err := databaseserver.EnsureWorkspaceMenus(db); err != nil {
		appLogger.Error("初始化数据库监控和审计菜单失败", zap.Error(err))
	}
	if err := assetserver.EnsureNetworkDeviceMonitorMenu(db); err != nil {
		appLogger.Error("初始化网络设备监控菜单失败", zap.Error(err))
	}

	// 启停期间保持路由注册稳定。
	s.registerRoutes(router, conf.Server.JWTSecret)
	if s.siteAgentReportMetrics != nil {
		s.siteAgentReportMetrics.SetAdditionalMetrics(s.asset.AppendNetworkDeviceMetrics)
	}

	// 创建HTTP服务器
	s.server = &http.Server{
		Addr:         fmt.Sprintf(":%d", conf.Server.HttpPort),
		Handler:      router,
		ReadTimeout:  time.Duration(conf.Server.ReadTimeout) * time.Millisecond,
		WriteTimeout: time.Duration(conf.Server.WriteTimeout) * time.Millisecond,
	}

	return s
}

// registerRoutes 注册路由
func (s *HTTPServer) registerRoutes(router *gin.Engine, jwtSecret string) {
	// Swagger 文档
	router.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))

	// 健康检查
	router.GET("/health", s.svc.Health)

	// 静态文件服务 - 上传的文件（禁止浏览器 MIME 嗅探与脚本执行）
	uploadsGroup := router.Group("/uploads")
	uploadsGroup.Use(func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; sandbox")
		c.Next()
	})
	uploadsGroup.Static("", "./web/public/uploads")

	// 创建 RBAC 服务
	platformRoles := k8sservice.NewPlatformRoleAccessService(s.db, nil)
	userService, roleService, departmentService, menuService, positionService, captchaService, assetPermissionService, authMiddleware := rbac.NewRBACServices(s.db, jwtSecret, platformRoles.WithPlatformRoleMutation)

	// RBAC 路由
	rbacServer := rbac.NewHTTPServer(userService, roleService, departmentService, menuService, positionService, captchaService, assetPermissionService, authMiddleware)
	rbacServer.RegisterRoutes(router)

	// 创建 System 服务
	uploadDir := "./web/public/uploads"
	configService, configUseCase := systemserver.NewSystemServices(s.db, uploadDir)

	// 设置配置用例到用户服务（用于密码验证和登录锁定）
	userService.SetConfigUseCase(configUseCase)

	// 创建并注入LDAP认证服务
	ldapAuthService := rbacservice.NewLDAPAuthService(configUseCase, userService.GetUserUseCase())
	userService.SetLDAPAuthService(ldapAuthService)

	// 创建 MFA 服务
	mfaRepo := mfadata.NewRepository(s.db)
	mfaUseCase := mfabiz.NewUseCase(mfaRepo, "OpsHub", []byte(jwtSecret))
	userService.SetMFAUseCase(mfaUseCase)

	// MFA HTTP服务
	mfaService := mfaservice.NewService(mfaUseCase, userService.GetAuthService(), userService.GetUserUseCase())
	mfaHTTPServer := mfaserver.NewHTTPServer(mfaService)
	mfaHTTPServer.SetConfigUseCase(configUseCase)

	// 创建 Audit 服务
	operationLogService, loginLogService, dataLogService := auditserver.NewAuditServices(s.db)

	// 创建 Asset 服务
	assetGroupService, hostService, cloudBillingService, hostInspectionService, agentService, desktopService, virtualizationService, terminalManager := assetserver.NewAssetServices(s.db, s.conf)
	agentService.SetWatchConfigProvider(monitorservice.NewHostAlertService(s.db))
	if s.siteAgentReportMetrics != nil {
		agentService.SetSiteAgentReportMetricRecorder(s.siteAgentReportMetrics.Record)
	}

	// 设置authMiddleware的assetPermissionRepo
	assetPermissionRepo := rbacdata.NewAssetPermissionRepo(s.db)
	authMiddleware.SetAssetPermissionRepo(assetPermissionRepo)

	// Asset 路由
	assetServer := assetserver.NewHTTPServer(assetGroupService, hostService, cloudBillingService, hostInspectionService, agentService, desktopService, virtualizationService, terminalManager, s.conf.Terminal, s.conf.Virtualization, s.conf.CloudBilling, s.conf.Monitoring.Prometheus, s.db, authMiddleware)
	s.asset = assetServer
	databaseServer := databaseserver.NewHTTPServer(s.db, authMiddleware)
	s.database = databaseServer

	// API v1 - 公开接口(不需要认证)
	public := router.Group("/api/v1/public")
	public.Use(agentService.SiteGatewayRelay)
	{
		public.GET("/example", s.svc.Example)
		monitorserver.RegisterAvailabilityPublicRoutes(public, s.db, func() bool { return s.pluginMgr.IsEnabled("monitor") })
		monitorserver.RegisterApplicationLogPublicRoutes(public, s.db, func() bool { return s.pluginMgr.IsEnabled("monitor") }, agentService.AuthenticateRuntime)
		assetServer.RegisterPublicRoutes(public)
		databaseServer.RegisterPublicRoutes(public, agentService.AuthenticateRuntime)
		if registered, ok := s.pluginMgr.GetPlugin("kubernetes"); ok {
			if kubernetesPlugin, ok := registered.(*k8splugin.Plugin); ok {
				kubernetesPlugin.RegisterPublicRoutes(public, s.db, func() bool { return s.pluginMgr.IsEnabled("kubernetes") })
			}
		}
	}

	// 身份认证模块暂不开放，如需启用请取消下方注释
	// identityServer, err := identityserver.NewIdentityServices(s.db, s.conf)
	// if err != nil {
	// 	appLogger.Error("创建Identity服务失败", zap.Error(err))
	// } else {
	// 	// 注册 Identity 公开路由
	// 	identityServer.RegisterPublicRoutes(public)
	// }
	var identityServer *identityserver.HTTPServer = nil
	_ = identityServer

	// API v1 - 需要认证的接口
	v1 := router.Group("/api/v1")
	v1.Use(authMiddleware.AuthRequired())
	rbac.RegisterPermissionGovernanceRoutes(v1, authMiddleware, s.db, databaseServer.DescribeEffectivePermissions, func() bool {
		return s.pluginMgr.IsEnabled("kubernetes")
	}, func(name string) bool {
		return s.pluginMgr.IsEnabled(name)
	})
	{
		// Audit 路由
		auditHTTPServer := auditserver.NewHTTPService(operationLogService, loginLogService, dataLogService)
		auditHTTPServer.RegisterRoutes(v1, authMiddleware)

		// 注册 Asset 路由
		assetServer.RegisterRoutes(v1)

		// 注册数据库管理路由
		databaseServer.RegisterRoutes(v1)

		// 注册消息队列管理路由

		// 身份认证模块暂不开放，如需启用请取消下方注释
		// if identityServer != nil {
		// 	identityServer.RegisterRoutes(v1)
		// 	identityServer.RegisterOAuth2Routes(router, authMiddleware.AuthRequired, authMiddleware.OptionalAuth)
		// }

		// 上传接口
		v1.POST("/upload/avatar", s.uploadSrv.UploadAvatar)
		v1.PUT("/profile/avatar", s.uploadSrv.UpdateUserAvatar)

		// 系统配置路由
		systemHTTPServer := systemserver.NewHTTPServer(configService, authMiddleware, s.db)
		systemHTTPServer.RegisterRoutes(v1, public)

		// MFA 路由
		mfaHTTPServer.RegisterRoutes(v1)

		// 首页仪表盘权限感知聚合接口
		dashboardSummaryHandler := NewDashboardSummaryHandler(s.db, authMiddleware, func(name string) bool {
			return s.pluginMgr.IsEnabled(name)
		})
		v1.GET("/dashboard/summary", dashboardSummaryHandler.GetSummary)
	}

	// 插件路由
	pluginsGroup := router.Group("/api/v1/plugins")
	pluginsGroup.Use(authMiddleware.AuthRequired())
	if p, ok := s.pluginMgr.GetPlugin("kubernetes"); ok {
		if kubernetesPlugin, ok := p.(*k8splugin.Plugin); ok {
			kubernetesPlugin.SetApplicationAssetResolver(&applicationAssetResolver{db: s.db})
			kubernetesPlugin.SetTerminalSessionValidator(authMiddleware.ValidateSession)
		}
	}
	s.pluginMgr.RegisterAllRoutes(pluginsGroup)

	// 插件管理接口
	pluginInfoGroup := router.Group("/api/v1/plugins")
	pluginInfoGroup.Use(authMiddleware.AuthRequired())
	{
		pluginInfoGroup.GET("", authMiddleware.RequireMenuPermission("plugin-list"), s.listPlugins)
		pluginInfoGroup.GET("/:name", authMiddleware.RequireMenuPermission("plugin-list"), s.getPlugin)
		pluginInfoGroup.GET("/:name/menus", authMiddleware.RequireMenuPermission("plugin-list"), s.getPluginMenus)
		pluginInfoGroup.POST("/:name/enable", authMiddleware.RequireAdmin(), s.enablePlugin)
		pluginInfoGroup.POST("/:name/disable", authMiddleware.RequireAdmin(), s.disablePlugin)
		pluginInfoGroup.POST("/upload", authMiddleware.RequireAdmin(), s.uploadSrv.UploadPlugin)
		pluginInfoGroup.DELETE("/:name/uninstall", authMiddleware.RequireAdmin(), s.uploadSrv.UninstallPlugin)
	}

	// 前端静态文件服务（后面会用到）
	// router.Static("/assets", "./web/dist/assets")
	// router.NoRoute(func(c *gin.Context) {
	//     c.File("./web/dist/index.html")
	// })
}

// enablePlugins 恢复持久化的插件状态。
func (s *HTTPServer) enablePlugins() {
	for _, p := range s.pluginMgr.GetAllPlugins() {
		if err := s.pluginMgr.StartConfigured(p.Name()); err != nil {
			appLogger.Error("启用插件失败",
				zap.String("plugin", p.Name()),
				zap.Error(err),
			)
		} else if s.pluginMgr.IsEnabled(p.Name()) {
			appLogger.Info("插件启用成功",
				zap.String("plugin", p.Name()),
				zap.String("version", p.Version()),
			)
		}
	}
}

// listPlugins 获取所有插件列表
// @Summary 获取插件列表
// @Description 获取系统中所有已注册的插件列表
// @Tags 插件管理
// @Accept json
// @Produce json
// @Security Bearer
// @Success 200 {object} map[string]interface{} "插件列表"
// @Router /api/v1/plugins [get]
func (s *HTTPServer) listPlugins(c *gin.Context) {
	plugins := s.pluginMgr.GetAllPlugins()
	result := make([]map[string]interface{}, 0, len(plugins))

	for _, p := range plugins {
		enabled := s.pluginMgr.IsEnabled(p.Name())
		appLogger.Info("获取插件状态",
			zap.String("plugin", p.Name()),
			zap.Bool("enabled", enabled),
		)
		result = append(result, map[string]interface{}{
			"name":        p.Name(),
			"description": p.Description(),
			"version":     p.Version(),
			"author":      p.Author(),
			"enabled":     enabled,
		})
	}

	appLogger.Info("返回插件列表", zap.Int("count", len(result)))
	c.JSON(200, gin.H{
		"code":    0,
		"message": "success",
		"data":    result,
	})
}

// getPlugin 获取插件详情
// @Summary 获取插件详情
// @Description 获取指定插件的详细信息
// @Tags 插件管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param name path string true "插件名称"
// @Success 200 {object} map[string]interface{} "插件详情"
// @Failure 404 {object} map[string]interface{} "插件不存在"
// @Router /api/v1/plugins/{name} [get]
func (s *HTTPServer) getPlugin(c *gin.Context) {
	name := c.Param("name")
	plugin, exists := s.pluginMgr.GetPlugin(name)
	if !exists {
		c.JSON(404, gin.H{
			"code":    404,
			"message": "plugin not found",
		})
		return
	}

	c.JSON(200, gin.H{
		"code":    0,
		"message": "success",
		"data": map[string]interface{}{
			"name":        plugin.Name(),
			"description": plugin.Description(),
			"version":     plugin.Version(),
			"author":      plugin.Author(),
			"enabled":     s.pluginMgr.IsEnabled(name),
		},
	})
}

// getPluginMenus 获取插件的菜单配置
// @Summary 获取插件菜单
// @Description 获取指定插件的菜单配置信息
// @Tags 插件管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param name path string true "插件名称"
// @Success 200 {object} map[string]interface{} "菜单配置"
// @Failure 404 {object} map[string]interface{} "插件不存在"
// @Router /api/v1/plugins/{name}/menus [get]
func (s *HTTPServer) getPluginMenus(c *gin.Context) {
	name := c.Param("name")
	plugin, exists := s.pluginMgr.GetPlugin(name)
	if !exists {
		c.JSON(404, gin.H{
			"code":    404,
			"message": "plugin not found",
		})
		return
	}

	menus := plugin.GetMenus()
	c.JSON(200, gin.H{
		"code":    0,
		"message": "success",
		"data":    menus,
	})
}

// enablePlugin 启用插件
// @Summary 启用插件
// @Description 启用指定的插件
// @Tags 插件管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param name path string true "插件名称"
// @Success 200 {object} map[string]interface{} "启用成功"
// @Failure 500 {object} map[string]interface{} "启用失败"
// @Router /api/v1/plugins/{name}/enable [post]
func (s *HTTPServer) enablePlugin(c *gin.Context) {
	name := c.Param("name")

	if err := s.pluginMgr.Enable(name); err != nil {
		appLogger.Error("启用插件失败",
			zap.String("plugin", name),
			zap.Error(err),
		)
		c.JSON(500, gin.H{
			"code":    500,
			"message": fmt.Sprintf("启用插件失败: %v", err),
		})
		return
	}
	if name == "monitor" {
		if err := databaseserver.EnsureWorkspaceMenus(s.db); err != nil {
			appLogger.Error("更新数据库监控菜单失败", zap.Error(err))
		}
		if err := assetserver.EnsureNetworkDeviceMonitorMenu(s.db); err != nil {
			appLogger.Error("更新网络设备监控菜单失败", zap.Error(err))
		}
	}

	appLogger.Info("插件启用成功", zap.String("plugin", name))
	c.JSON(200, gin.H{
		"code":    0,
		"message": "插件启用成功，请刷新页面以生效",
	})
}

// disablePlugin 禁用插件
// @Summary 禁用插件
// @Description 禁用指定的插件
// @Tags 插件管理
// @Accept json
// @Produce json
// @Security Bearer
// @Param name path string true "插件名称"
// @Success 200 {object} map[string]interface{} "禁用成功"
// @Failure 500 {object} map[string]interface{} "禁用失败"
// @Router /api/v1/plugins/{name}/disable [post]
func (s *HTTPServer) disablePlugin(c *gin.Context) {
	name := c.Param("name")

	if err := s.pluginMgr.Disable(name); err != nil {
		appLogger.Error("禁用插件失败",
			zap.String("plugin", name),
			zap.Error(err),
		)
		c.JSON(500, gin.H{
			"code":    500,
			"message": fmt.Sprintf("禁用插件失败: %v", err),
		})
		return
	}

	appLogger.Info("插件禁用成功", zap.String("plugin", name))
	c.JSON(200, gin.H{
		"code":    0,
		"message": "插件禁用成功，请刷新页面以生效",
	})
}

// Start 启动服务器
func (s *HTTPServer) Start() error {
	if s.siteAgentReportServer != nil {
		metricsCtx, cancel := context.WithCancel(context.Background())
		s.siteAgentReportCancel = cancel
		go s.siteAgentReportMetrics.Run(metricsCtx)
		go func() {
			if err := s.siteAgentReportServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				appLogger.Error("站点 Agent 指标监听启动失败", zap.Error(err))
			}
		}()
	}
	if s.auditCancel == nil {
		auditCtx, cancel := context.WithCancel(context.Background())
		s.auditCancel = cancel
		middleware.StartAuditLogCleanup(auditCtx, s.db)
	}
	if s.database != nil {
		s.database.StartBackground(context.Background())
	}
	if s.asset != nil {
		s.asset.StartBackground(context.Background())
	}

	appLogger.Info("HTTP服务器启动",
		zap.String("addr", s.server.Addr),
		zap.String("mode", s.conf.Server.Mode),
	)

	if err := s.server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("HTTP服务器启动失败: %w", err)
	}

	return nil
}

// Stop 停止服务器
func (s *HTTPServer) Stop(ctx context.Context) error {
	appLogger.Info("HTTP服务器停止中...")
	if s.siteAgentReportCancel != nil {
		s.siteAgentReportCancel()
		metricsCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := s.siteAgentReportServer.Shutdown(metricsCtx); err != nil {
			appLogger.Warn("停止站点 Agent 指标监听失败", zap.Error(err))
		}
	}
	if s.database != nil {
		if err := s.database.StopBackground(ctx); err != nil {
			return fmt.Errorf("数据库备份调度器停止失败: %w", err)
		}
	}
	if s.asset != nil {
		if err := s.asset.StopBackground(ctx); err != nil {
			return fmt.Errorf("资产后台调度器停止失败: %w", err)
		}
	}
	if s.auditCancel != nil {
		s.auditCancel()
		s.auditCancel = nil
	}
	if err := s.server.Shutdown(ctx); err != nil {
		return fmt.Errorf("HTTP服务器停止失败: %w", err)
	}
	appLogger.Info("HTTP服务器已停止")
	return nil
}
