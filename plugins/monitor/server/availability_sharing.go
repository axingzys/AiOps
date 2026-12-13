package server

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	assetdata "github.com/ydcloud-dy/opshub/internal/data/asset"
	"github.com/ydcloud-dy/opshub/plugins/monitor/service"
)

func (h *AvailabilityHandler) Clone(c *gin.Context) {
	a, ok := h.actor(c)
	if !ok {
		return
	}
	m, ok := h.ensureMonitor(c, a, availabilityID(c), true)
	if !ok {
		return
	}
	if m.CredentialID != 0 || m.Options.ProxyCredentialID != 0 {
		allowed, e := h.menuChecker(c.Request.Context(), a.UserID, credentialBindPermission)
		if e != nil || !allowed {
			c.JSON(403, gin.H{"code": 403, "message": "缺少凭据绑定权限"})
			return
		}
	}
	in := service.AvailabilityInputFromMonitor(m)
	name := []rune(in.Name)
	for len(string(name))+len("（副本）") > 200 && len(name) > 0 {
		name = name[:len(name)-1]
	}
	in.Name = string(name) + "（副本）"
	in.Enabled = false
	in.Notify = false
	in.Revision = 0
	in.MaintenanceStart = nil
	in.MaintenanceEnd = nil
	if m.RequestCiphertext != "" {
		raw, e := assetdata.DecryptResourceSecret(c.Request.Context(), h.db, "availability_request", m.ID, m.RequestCiphertext)
		if e != nil {
			availabilityReply(c, nil, errors.New("请求配置无法读取"))
			return
		}
		var request service.AvailabilityRequest
		if json.Unmarshal([]byte(raw), &request) != nil {
			availabilityReply(c, nil, errors.New("请求配置无效"))
			return
		}
		in.Request = &request
	}
	if !h.ensureExecution(c, a, in) {
		return
	}
	out, e := h.svc.Save(c.Request.Context(), a, 0, in)
	if e != nil {
		availabilityReply(c, nil, e)
		return
	}
	availabilityReply(c, gin.H{"id": out.ID}, nil)
}
func (h *AvailabilityHandler) MetricsToken(c *gin.Context) {
	a, ok := h.actor(c)
	if !ok {
		return
	}
	if !a.Admin {
		c.JSON(403, gin.H{"code": 403, "message": "仅管理员可以管理指标令牌"})
		return
	}
	token, expires, e := h.svc.RotateMetricsToken(c.Request.Context())
	c.Header("Cache-Control", "no-store")
	availabilityReply(c, gin.H{"token": token, "expiresAt": expires, "endpoint": "/api/v1/public/availability/metrics"}, e)
}
func registerAvailabilitySharing(g *gin.RouterGroup, svc *service.AvailabilityService) {
	g.GET("/metrics", func(c *gin.Context) {
		token := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		if !svc.MetricsTokenAllowed(c.Request.Context(), token) {
			c.Header("WWW-Authenticate", "Bearer")
			c.Status(401)
			return
		}
		out, e := svc.Metrics(c.Request.Context())
		if e != nil {
			c.Status(500)
			return
		}
		c.Data(200, "text/plain; version=0.0.4; charset=utf-8", []byte(out))
	})
	g.GET("/status-domain", func(c *gin.Context) {
		out, e := svc.PublicPageByDomain(c.Request.Context(), c.Request.Host)
		if e != nil {
			c.JSON(404, gin.H{"code": 404, "message": "此域名未发布状态页"})
			return
		}
		availabilityReply(c, out, nil)
	})
	g.GET("/status/:slug/badge.svg", func(c *gin.Context) {
		out, e := svc.PublicPage(c.Request.Context(), c.Param("slug"))
		if e != nil {
			c.Status(404)
			return
		}
		key, _ := strconv.Atoi(c.Query("item"))
		svg := service.AvailabilityBadge(out, key)
		if svg == "" {
			c.Status(404)
			return
		}
		c.Header("X-Content-Type-Options", "nosniff")
		c.Data(200, "image/svg+xml; charset=utf-8", []byte(svg))
	})
	g.GET("/status/:slug/rss", func(c *gin.Context) {
		out, e := svc.PublicPage(c.Request.Context(), c.Param("slug"))
		if e != nil {
			c.Status(404)
			return
		}
		scheme := "http"
		if c.Request.TLS != nil || c.GetHeader("X-Forwarded-Proto") == "https" {
			scheme = "https"
		}
		raw, e := service.AvailabilityRSS(out, scheme+"://"+c.Request.Host+"/status/"+c.Param("slug"))
		if e != nil {
			c.Status(500)
			return
		}
		c.Data(200, "application/rss+xml; charset=utf-8", raw)
	})
}
