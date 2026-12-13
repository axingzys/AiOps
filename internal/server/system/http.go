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

package system

import (
	"net/http"

	"github.com/gin-gonic/gin"
	systembiz "github.com/ydcloud-dy/opshub/internal/biz/system"
	systemdata "github.com/ydcloud-dy/opshub/internal/data/system"
	systemservice "github.com/ydcloud-dy/opshub/internal/service/system"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"gorm.io/gorm"
)

// HTTPServer 系统配置HTTP服务器
type HTTPServer struct {
	configService          *systemservice.ConfigService
	authMiddleware         menuPermissionMiddleware
	storageUsage           gin.HandlerFunc
	auditPreview           gin.HandlerFunc
	databaseHistory        gin.HandlerFunc
	databaseHistoryPreview gin.HandlerFunc
	historicalLogPreview   gin.HandlerFunc
	db                     *gorm.DB
}

type menuPermissionMiddleware interface {
	RequireMenuPermission(code string) gin.HandlerFunc
	RequireAdmin() gin.HandlerFunc
}

// NewHTTPServer 创建系统配置HTTP服务器
func NewHTTPServer(configService *systemservice.ConfigService, authMiddleware menuPermissionMiddleware, db *gorm.DB) *HTTPServer {
	return &HTTPServer{
		configService:          configService,
		authMiddleware:         authMiddleware,
		storageUsage:           systemservice.NewStorageUsageHandler(db),
		auditPreview:           systemservice.NewAuditRetentionPreviewHandler(db, configService),
		databaseHistory:        systemservice.NewDatabaseHistoryPolicyHandler(db),
		databaseHistoryPreview: systemservice.NewDatabaseHistoryPreviewHandler(db),
		historicalLogPreview:   systemservice.NewHistoricalLogPreviewHandler(db),
		db:                     db,
	}
}

// RegisterRoutes 注册路由
func (s *HTTPServer) RegisterRoutes(auth *gin.RouterGroup, public *gin.RouterGroup) {
	// 需要认证的路由
	system := auth.Group("/system")
	system.GET("/mfa-policy", s.configService.GetMFAPolicy)
	system.GET("/database-policy", s.requirePermission("database:instance:view"), s.configService.GetDatabaseRuntimePolicy)
	requireAdmin := s.requirePermission("system-config")
	if s.authMiddleware != nil {
		requireAdmin = s.authMiddleware.RequireAdmin()
	}
	{
		config := system.Group("/config", s.requirePermission("system-config"))
		{
			config.GET("", s.configService.GetAllConfig)
			config.GET("/basic", s.configService.GetBasicConfig)
			config.PUT("/basic", s.configService.SaveBasicConfig)
			config.GET("/security", s.configService.GetSecurityConfig)
			config.PUT("/security", requireAdmin, s.configService.SaveSecurityConfig)
			config.GET("/monitoring", s.configService.GetMonitoringConfig)
			config.PUT("/monitoring", s.configService.SaveMonitoringConfig)
			config.GET("/audit-log/preview", s.auditPreview)
			config.GET("/audit-log", s.configService.GetAuditLogConfig)
			config.PUT("/audit-log", requireAdmin, s.configService.SaveAuditLogConfig)
			config.GET("/storage-usage", s.storageUsage)
			config.GET("/database-history", s.databaseHistory)
			config.PUT("/database-history", requireAdmin, s.databaseHistory)
			config.GET("/database-history/preview", s.databaseHistoryPreview)
			config.GET("/log-history-preview", s.historicalLogPreview)
			config.GET("/database", s.configService.GetDatabaseConfig)
			config.PUT("/database", requireAdmin, s.configService.SaveDatabaseConfig)
			config.PUT("/database/permission-mode", requireAdmin, s.configService.SaveDatabasePermissionMode)
			config.POST("/logo", s.configService.UploadLogo)

			// LDAP 配置
			config.GET("/ldap", s.configService.GetLDAPConfig)
			config.PUT("/ldap", requireAdmin, s.configService.SaveLDAPConfig)
			config.POST("/ldap/test", requireAdmin, s.configService.TestLDAPConnection)

			// 全链路智能运维 (AIOps) 配置与调用审计
			s.registerAIOpsConfigRoutes(config, requireAdmin, s.db)
		}
	}

	// 公开路由（无需认证）
	public.GET("/config", s.configService.GetPublicConfig)
}

func (s *HTTPServer) requirePermission(code string) gin.HandlerFunc {
	if s.authMiddleware == nil {
		return func(c *gin.Context) {
			response.ErrorCode(c, http.StatusInternalServerError, "权限检查未初始化")
			c.Abort()
		}
	}
	return s.authMiddleware.RequireMenuPermission(code)
}

// NewSystemServices 创建系统服务依赖
func NewSystemServices(db *gorm.DB, uploadDir string) (*systemservice.ConfigService, *systembiz.ConfigUseCase) {
	// 初始化Repository
	configRepo := systemdata.NewConfigRepo(db)
	loginAttemptRepo := systemdata.NewLoginAttemptRepo(db)

	// 初始化UseCase
	configUseCase := systembiz.NewConfigUseCase(configRepo, loginAttemptRepo)

	// 初始化Service
	configService := systemservice.NewConfigService(configUseCase, uploadDir)

	return configService, configUseCase
}
