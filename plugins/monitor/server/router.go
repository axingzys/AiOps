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
	"net/http"

	"github.com/gin-gonic/gin"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
)

const (
	alertChannelMenuPermission   = "_monitor_monitor_alert_channels"
	alertReceiverMenuPermission  = "_monitor_monitor_alert_receivers"
	alertLogMenuPermission       = "_monitor_monitor_alert_logs"
	hostMonitorMenuPermission    = "_monitor_monitor_hosts"
	hostAlertMenuPermission      = "_monitor_monitor_host_alert_rules"
	hostInspectionMenuPermission = "asset_host_inspections"
	fileBackupMenuPermission     = "_monitor_monitor_file_backups"
	credentialBindPermission     = "credential:bind"
)

type monitorMenuPermissionChecker func(ctx context.Context, userID uint, code string) (bool, error)

func newMonitorMenuPermissionChecker(db *gorm.DB) monitorMenuPermissionChecker {
	return rbacdata.NewMenuPermissionChecker(db)
}

func requireMonitorMenuPermission(checker monitorMenuPermissionChecker, codes ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := rbacservice.GetUserID(c)
		if userID == 0 {
			c.JSON(http.StatusUnauthorized, gin.H{"code": http.StatusUnauthorized, "message": "未登录"})
			c.Abort()
			return
		}
		if checker == nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": http.StatusInternalServerError, "message": "权限检查未初始化"})
			c.Abort()
			return
		}
		for _, code := range codes {
			allowed, err := checker(c.Request.Context(), userID, code)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"code": http.StatusInternalServerError, "message": "权限检查失败"})
				c.Abort()
				return
			}
			if !allowed {
				c.JSON(http.StatusForbidden, gin.H{"code": http.StatusForbidden, "message": "权限不足"})
				c.Abort()
				return
			}
		}
		c.Next()
	}
}

func requireAnyMonitorMenuPermission(checker monitorMenuPermissionChecker, codes ...string) gin.HandlerFunc {
	if checker == nil {
		return requireMonitorMenuPermission(nil)
	}
	return requireMonitorMenuPermission(func(ctx context.Context, userID uint, _ string) (bool, error) {
		for _, code := range codes {
			allowed, err := checker(ctx, userID, code)
			if allowed || err != nil {
				return allowed, err
			}
		}
		return false, nil
	}, "")
}

// RegisterRoutes 注册路由
func RegisterRoutes(router *gin.RouterGroup, db *gorm.DB) {
	handler := NewHandler(db)
	alertHandler := NewAlertHandler(db)
	hostHandler := NewHostHandler(db)
	fileBackupHandler := NewFileBackupHandler(db)
	permissionChecker := newMonitorMenuPermissionChecker(db)
	overviewHandler := NewOverviewHandler(db, permissionChecker)

	// 监控插件路由组 - 使用 /monitor 前缀
	monitorGroup := router.Group("/monitor")
	monitorGroup.GET("/overview", requireAnyMonitorMenuPermission(
		permissionChecker,
		monitorOverviewMenuPermission,
		hostMonitorMenuPermission,
		AvailabilityMenuPermission,
		hostAlertMenuPermission,
	), overviewHandler.GetOverview)
	monitorGroup.GET("/overview/pulse", overviewHandler.GetPulse)
	RegisterAIOpsRoutes(monitorGroup, db, permissionChecker)
	RegisterAvailabilityRoutes(monitorGroup, db, permissionChecker)
	RegisterApplicationLogRoutes(monitorGroup, db, permissionChecker)
	{
		// 域名监控路由组
		domains := monitorGroup.Group("/domains", requireMonitorMenuPermission(permissionChecker, "_monitor_monitor_domain"))
		{
			domains.GET("", handler.ListDomains)                 // 获取域名监控列表
			domains.GET("/stats", handler.GetStats)              // 获取统计数据
			domains.GET("/:id", handler.GetDomain)               // 获取域名监控详情
			domains.GET("/:id/history", handler.GetCheckHistory) // 获取检查历史
			domains.POST("", handler.CreateDomain)               // 创建域名监控
			domains.PUT("/:id", handler.UpdateDomain)            // 更新域名监控
			domains.DELETE("/:id", handler.DeleteDomain)         // 删除域名监控
			domains.POST("/:id/check", handler.CheckDomain)      // 立即检查域名
		}

		// 证书管理路由组
		certificates := monitorGroup.Group("/certificates", requireMonitorMenuPermission(permissionChecker, "_monitor_monitor_domain"))
		{
			certificates.POST("/upload", handler.UploadCertificate)     // 上传证书文件
			certificates.POST("/validate", handler.ValidateCertificate) // 验证证书内容
		}

		// 告警配置路由组
		alerts := monitorGroup.Group("/alerts")
		{
			// 告警通道管理
			channels := alerts.Group("/channels", requireMonitorMenuPermission(permissionChecker, alertChannelMenuPermission))
			{
				alerts.GET("/channels", requireAnyMonitorMenuPermission(permissionChecker, alertChannelMenuPermission, alertReceiverMenuPermission, hostAlertMenuPermission, hostInspectionMenuPermission), alertHandler.ListAlertChannels) // 获取告警通道列表
				channels.GET("/:id", alertHandler.GetAlertChannel)                                                                                                                                                                          // 获取告警通道详情
				channels.POST("", alertHandler.CreateAlertChannel)                                                                                                                                                                          // 创建告警通道
				channels.PUT("/:id", alertHandler.UpdateAlertChannel)                                                                                                                                                                       // 更新告警通道
				channels.DELETE("/:id", alertHandler.DeleteAlertChannel)                                                                                                                                                                    // 删除告警通道
				channels.POST("/:id/test", alertHandler.TestAlertChannel)
			}

			// 告警接收人管理
			receivers := alerts.Group("/receivers", requireMonitorMenuPermission(permissionChecker, alertReceiverMenuPermission))
			{
				alerts.GET("/receivers", requireAnyMonitorMenuPermission(permissionChecker, alertReceiverMenuPermission, hostInspectionMenuPermission), alertHandler.ListAlertReceivers) // 获取告警接收人列表
				receivers.GET("/:id", alertHandler.GetAlertReceiver)                                                                                                                     // 获取告警接收人详情
				receivers.POST("", alertHandler.CreateAlertReceiver)                                                                                                                     // 创建告警接收人
				receivers.PUT("/:id", alertHandler.UpdateAlertReceiver)                                                                                                                  // 更新告警接收人
				receivers.DELETE("/:id", alertHandler.DeleteAlertReceiver)                                                                                                               // 删除告警接收人
			}

			// 告警接收人与通道关联管理
			receiverChannels := alerts.Group("/receiver-channels", requireMonitorMenuPermission(permissionChecker, alertReceiverMenuPermission))
			{
				receiverChannels.GET("/:receiverId", alertHandler.ListReceiverChannels)                   // 获取接收人的通道关联列表
				receiverChannels.POST("/:receiverId", alertHandler.AddReceiverChannel)                    // 添加接收人通道关联
				receiverChannels.DELETE("/:receiverId/:channelId", alertHandler.RemoveReceiverChannel)    // 删除接收人通道关联
				receiverChannels.PUT("/:receiverId/:channelId", alertHandler.UpdateReceiverChannelConfig) // 更新接收人通道关联配置
			}

			// 告警日志管理
			logs := alerts.Group("/logs", requireMonitorMenuPermission(permissionChecker, alertLogMenuPermission))
			{
				logs.GET("", alertHandler.ListAlertLogs)       // 获取告警日志列表
				logs.GET("/stats", alertHandler.GetAlertStats) // 获取告警日志统计
			}

			// 告警统计
			alerts.GET("/stats", requireMonitorMenuPermission(permissionChecker, alertLogMenuPermission), alertHandler.GetAlertStats) // 获取告警统计信息
		}

		monitorGroup.GET("/hosts/assignable", requireAnyMonitorMenuPermission(permissionChecker, hostMonitorMenuPermission, hostAlertMenuPermission), hostHandler.ListAssignableHosts)
		hosts := monitorGroup.Group("/hosts", requireMonitorMenuPermission(permissionChecker, hostMonitorMenuPermission))
		{
			hosts.GET("", hostHandler.ListHosts)
			hosts.GET("/:id/overview", hostHandler.GetHostOverview)
			hosts.GET("/:id/history", hostHandler.GetHostHistory)
			hosts.GET("/:id/processes", hostHandler.ListHostProcesses)
			hosts.GET("/:id/ports", hostHandler.ListHostPorts)
		}

		hostAlertRules := monitorGroup.Group("/host-alert-rules", requireMonitorMenuPermission(permissionChecker, hostAlertMenuPermission))
		{
			hostAlertRules.GET("", hostHandler.ListHostAlertRules)
			hostAlertRules.GET("/stats", hostHandler.GetHostAlertRuleStats)
			hostAlertRules.GET("/templates", hostHandler.ListHostAlertRuleTemplates)
			hostAlertRules.POST("/preview", hostHandler.PreviewHostAlertRule)
			hostAlertRules.GET("/:id", hostHandler.GetHostAlertRule)
			hostAlertRules.GET("/:id/history", hostHandler.GetHostAlertRuleHistory)
			hostAlertRules.POST("", hostHandler.CreateHostAlertRule)
			hostAlertRules.PUT("/:id", hostHandler.UpdateHostAlertRule)
			hostAlertRules.DELETE("/:id", hostHandler.DeleteHostAlertRule)
		}

		hostAlertIncidents := monitorGroup.Group("/host-alert-incidents", requireMonitorMenuPermission(permissionChecker, hostAlertMenuPermission))
		{
			hostAlertIncidents.GET("", hostHandler.ListHostAlertIncidents)
			hostAlertIncidents.POST("/:id/ack", hostHandler.AcknowledgeHostAlertIncident)
			hostAlertIncidents.POST("/:id/unack", hostHandler.UnacknowledgeHostAlertIncident)
		}

		fileBackups := monitorGroup.Group("/file-backups")
		fileBackups.Use(requireMonitorMenuPermission(permissionChecker, fileBackupMenuPermission))
		{
			fileBackups.GET("/summary", fileBackupHandler.GetSummary)
			fileBackups.GET("/ssh-hosts", requireMonitorMenuPermission(permissionChecker, credentialBindPermission), fileBackupHandler.ListSSHHosts)
			fileBackups.GET("/policies", fileBackupHandler.ListPolicies)
			fileBackups.POST("/policies", requireMonitorMenuPermission(permissionChecker, credentialBindPermission), fileBackupHandler.CreatePolicy)
			fileBackups.GET("/policies/:id", fileBackupHandler.GetPolicy)
			fileBackups.PUT("/policies/:id", requireMonitorMenuPermission(permissionChecker, credentialBindPermission), fileBackupHandler.UpdatePolicy)
			fileBackups.DELETE("/policies/:id", fileBackupHandler.DeletePolicy)
			fileBackups.POST("/policies/:id/run", requireMonitorMenuPermission(permissionChecker, credentialBindPermission), fileBackupHandler.RunPolicy)
			fileBackups.POST("/test-source", requireMonitorMenuPermission(permissionChecker, credentialBindPermission), fileBackupHandler.TestPolicySource)
			fileBackups.POST("/test-destination", fileBackupHandler.TestPolicyDestination)
			fileBackups.GET("/runs", fileBackupHandler.ListRuns)
			fileBackups.GET("/runs/:id/download", fileBackupHandler.DownloadRunArtifact)
			fileBackups.GET("/alerts", fileBackupHandler.ListAlertStates)
		}
	}
}

// AutoMigrate 自动迁移表结构
func AutoMigrate(db *gorm.DB) error {
	return db.AutoMigrate(
		&model.DomainMonitor{},
		&model.DomainCheckHistory{},
		&model.AlertConfig{},
		&model.AlertChannel{},
		&model.AlertReceiver{},
		&model.AlertReceiverChannel{},
		&model.AlertLog{},
		&model.HostAlertRule{},
		&model.AlertIncident{},
		&model.FileBackupPolicy{},
		&model.FileBackupRun{},
		&model.FileBackupAlertState{},
	)
}
