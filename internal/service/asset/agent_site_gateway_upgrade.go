package asset

import (
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

type siteGatewayInstaller struct {
	Arch      string `json:"arch"`
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
}

func (s *AgentService) SiteGatewayInstallers(c *gin.Context) {
	dir := s.cfg.Agent.GetBundleDir()
	packages := []siteGatewayInstaller{{Arch: "windows-amd64"}, {Arch: "amd64"}, {Arch: "arm64"}}
	if file, release, err := agentgateway.OpenWindowsGatewayInstaller(dir); err == nil {
		file.Close()
		packages[0].Available = true
		packages[0].Version = release.Version
		packages[0].SHA256 = release.InstallerDigest
	}
	for index := 1; index < len(packages); index++ {
		info, err := os.Stat(filepath.Join(dir, "opshub-site-gateway-linux-"+packages[index].Arch))
		packages[index].Available = err == nil && info.Mode().IsRegular()
		if packages[index].Available {
			packages[index].Version = agentgateway.CurrentVersion
		}
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, packages)
}

func (s *AgentService) SiteGatewayUpgradeHistory(c *gin.Context) {
	id, ok := siteGatewayID(c)
	if !ok {
		return
	}
	jobs, err := s.useCase.ListSiteGatewayUpgradeHistory(c.Request.Context(), id)
	if err != nil {
		siteGatewayUpgradeError(c, err)
		return
	}
	response.Success(c, jobs)
}

func (s *AgentService) SiteGatewayStartUpgrade(c *gin.Context) {
	id, ok := siteGatewayID(c)
	if !ok {
		return
	}
	if !s.cfg.Agent.SiteGatewayWindowsOnlineUpgradeEnabled {
		siteProtocolError(c, http.StatusConflict, "请下载 Windows x64 网关包并手动升级")
		return
	}
	var req struct {
		Version string `json:"version"`
	}
	if c.ShouldBindJSON(&req) != nil || !agentgateway.ValidGatewayVersion(req.Version) {
		siteProtocolError(c, http.StatusBadRequest, "请选择有效的目标版本")
		return
	}
	release, _, key, err := agentgateway.ReadWindowsGatewayRelease(s.cfg.Agent.GetBundleDir())
	if err != nil || req.Version != release.Version {
		siteProtocolError(c, http.StatusConflict, "当前发布版本已变化或缺少已签名制品")
		return
	}
	if err := s.useCase.StartSiteGatewayUpgrade(c.Request.Context(), id, key, release); err != nil {
		siteGatewayUpgradeError(c, err)
		return
	}
	response.Success(c, nil)
}

func (s *AgentService) SiteGatewayClaimUpgrade(c *gin.Context) {
	gateway, ok := s.siteGatewayIdentity(c)
	if !ok {
		return
	}
	if !s.cfg.Agent.SiteGatewayWindowsOnlineUpgradeEnabled {
		response.Success(c, nil)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
	var claim agentgateway.GatewayUpgradeClaim
	if c.ShouldBindJSON(&claim) != nil || !agentgateway.ValidGatewayDigest(claim.Key) {
		siteProtocolError(c, http.StatusBadRequest, "升级领取请求格式无效")
		return
	}
	release, signed, key, err := agentgateway.ReadWindowsGatewayRelease(s.cfg.Agent.GetBundleDir())
	if err != nil || claim.Key != key {
		response.Success(c, nil)
		return
	}
	job, err := s.useCase.ClaimSiteGatewayUpgrade(c.Request.Context(), gateway, key, release, signed)
	if err != nil {
		siteGatewayUpgradeError(c, err)
		return
	}
	response.Success(c, job)
}

func (s *AgentService) SiteGatewayUpgradePackage(c *gin.Context) {
	gateway, ok := s.siteGatewayIdentity(c)
	if !ok {
		return
	}
	id, ok := gatewayUpgradeID(c)
	if !ok {
		return
	}
	dir := s.cfg.Agent.GetBundleDir()
	release, _, _, err := agentgateway.ReadWindowsGatewayRelease(dir)
	if err != nil {
		siteProtocolError(c, http.StatusNotFound, "网关升级制品不可用")
		return
	}
	allowed, err := s.useCase.AllowSiteGatewayUpgradePackage(c.Request.Context(), gateway, id, release.Digest)
	if err != nil {
		siteGatewayUpgradeError(c, err)
		return
	}
	if !allowed {
		siteGatewayUpgradeError(c, assetbiz.ErrGatewayUpgradeTask)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.Header("Content-Type", "application/octet-stream")
	c.File(filepath.Join(dir, agentgateway.WindowsGatewayBinaryFile))
}

func (s *AgentService) SiteGatewayReportUpgrade(c *gin.Context) {
	gateway, ok := s.siteGatewayIdentity(c)
	if !ok {
		return
	}
	id, ok := gatewayUpgradeID(c)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var report agentgateway.GatewayUpgradeReport
	if c.ShouldBindJSON(&report) != nil {
		siteProtocolError(c, http.StatusBadRequest, "升级进度格式无效")
		return
	}
	value, err := s.useCase.ReportSiteGatewayUpgrade(c.Request.Context(), gateway, id, report)
	if err != nil {
		siteGatewayUpgradeError(c, err)
		return
	}
	response.Success(c, value)
}

func gatewayUpgradeID(c *gin.Context) (string, bool) {
	id := c.Param("id")
	decoded, err := base64.RawURLEncoding.DecodeString(id)
	if err != nil || len(decoded) != 32 {
		siteProtocolError(c, http.StatusBadRequest, "无效的升级任务标识")
		return "", false
	}
	return id, true
}

func siteGatewayUpgradeError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, assetbiz.ErrGatewayUpgradeUnavailable), errors.Is(err, assetbiz.ErrGatewayUpgradeTask):
		siteProtocolError(c, http.StatusConflict, err.Error())
	case errors.Is(err, assetbiz.ErrSiteGatewayUnauthorized):
		siteProtocolError(c, http.StatusUnauthorized, "站点网关当前不可用")
	default:
		siteProtocolError(c, http.StatusServiceUnavailable, "暂时无法读取或保存网关升级任务")
	}
}
