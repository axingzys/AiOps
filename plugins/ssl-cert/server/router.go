package server

import (
	"net/http"

	"github.com/gin-gonic/gin"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"github.com/ydcloud-dy/opshub/plugins/ssl-cert/service"
	"gorm.io/gorm"
)

// RegisterRoutes 注册路由
func RegisterRoutes(router *gin.RouterGroup, db *gorm.DB, certSvc *service.CertificateService, dnsSvc *service.DNSProviderService, deploySvc *service.DeployService, taskSvc *service.TaskService) {
	check := rbacdata.NewMenuPermissionChecker(db)
	require := func(code string) gin.HandlerFunc {
		return func(c *gin.Context) {
			userID := rbacservice.GetUserID(c)
			allowed, err := check(c.Request.Context(), userID, code)
			if err != nil || !allowed {
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"code": 403, "message": "没有证书管理权限"})
				return
			}
			c.Next()
		}
	}
	requireAdmin := func(c *gin.Context) {
		admin, err := k8sservice.CurrentPlatformAdministrator(c.Request.Context(), db, rbacservice.GetUserID(c))
		if err != nil || !admin {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"code": 403, "message": "仅平台管理员可执行该证书操作"})
			return
		}
		c.Next()
	}

	// 证书管理
	certHandler := NewCertificateHandler(certSvc)
	certs := router.Group("/certificates", require("_ssl_cert_ssl_cert_certificates"))
	{
		certs.GET("", certHandler.List)
		certs.GET("/stats", certHandler.Stats)
		certs.GET("/cloud-accounts", certHandler.CloudAccounts)
		certs.GET("/:id", certHandler.Get)
		certs.POST("", requireAdmin, certHandler.Create)
		certs.POST("/import", requireAdmin, certHandler.Import)
		certs.PUT("/:id", requireAdmin, certHandler.Update)
		certs.DELETE("/:id", requireAdmin, certHandler.Delete)
		certs.POST("/:id/renew", requireAdmin, certHandler.Renew)
		certs.POST("/:id/sync", requireAdmin, certHandler.Sync)
		certs.GET("/:id/download", require("ssl:cert:download-key"), certHandler.Download)
	}

	// DNS Provider管理
	dnsHandler := NewDNSProviderHandler(dnsSvc)
	dnsProviders := router.Group("/dns-providers", require("_ssl_cert_ssl_cert_dns_providers"))
	{
		dnsProviders.GET("", dnsHandler.List)
		dnsProviders.GET("/all", dnsHandler.ListAll)
		dnsProviders.GET("/:id", dnsHandler.Get)
		dnsProviders.GET("/:id/detail", dnsHandler.GetDetail)
		dnsProviders.POST("", dnsHandler.Create)
		dnsProviders.PUT("/:id", dnsHandler.Update)
		dnsProviders.DELETE("/:id", dnsHandler.Delete)
		dnsProviders.POST("/:id/test", dnsHandler.Test)
	}

	// 部署配置管理
	deployHandler := NewDeployHandler(deploySvc)
	deployConfigs := router.Group("/deploy-configs", require("_ssl_cert_ssl_cert_deploy_configs"))
	{
		deployConfigs.GET("", deployHandler.List)
		deployConfigs.GET("/:id", deployHandler.Get)
		deployConfigs.POST("", deployHandler.Create)
		deployConfigs.PUT("/:id", deployHandler.Update)
		deployConfigs.DELETE("/:id", deployHandler.Delete)
		deployConfigs.POST("/:id/deploy", deployHandler.Deploy)
		deployConfigs.POST("/:id/test", deployHandler.Test)
	}

	// 任务管理
	taskHandler := NewTaskHandler(taskSvc)
	tasks := router.Group("/tasks", require("_ssl_cert_ssl_cert_tasks"))
	{
		tasks.GET("", taskHandler.List)
		tasks.GET("/:id", taskHandler.Get)
	}
}
