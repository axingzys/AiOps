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
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-ldap/ldap/v3"
	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"github.com/ydcloud-dy/opshub/internal/biz/system"
	"github.com/ydcloud-dy/opshub/internal/conf"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

// ConfigService 系统配置服务
type ConfigService struct {
	configUseCase *system.ConfigUseCase
	uploadDir     string
}

const defaultPrometheusRetentionDays = 30

// NewConfigService 创建系统配置服务
func NewConfigService(configUseCase *system.ConfigUseCase, uploadDir string) *ConfigService {
	return &ConfigService{
		configUseCase: configUseCase,
		uploadDir:     uploadDir,
	}
}

// GetAllConfig 获取所有配置
// @Summary 获取所有系统配置
// @Description 获取基础配置和安全配置
// @Tags 系统配置
// @Accept json
// @Produce json
// @Security Bearer
// @Success 200 {object} response.Response{} "获取成功"
// @Router /api/v1/system/config [get]
func (s *ConfigService) GetAllConfig(c *gin.Context) {
	config, err := s.configUseCase.GetAllConfig(c.Request.Context())
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取配置失败: "+err.Error())
		return
	}
	if config.LDAP != nil {
		ldapConfig := *config.LDAP
		if ldapConfig.BindPassword != "" {
			ldapConfig.BindPassword = "******"
		}
		config.LDAP = &ldapConfig
	}
	response.Success(c, config)
}

// GetMFAPolicy exposes the login policy needed by the authenticated router.
func (s *ConfigService) GetMFAPolicy(c *gin.Context) {
	config, err := s.configUseCase.GetSecurityConfig(c.Request.Context())
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取多因素认证策略失败")
		return
	}
	response.Success(c, gin.H{"mfaEnforced": config.MFAEnforced})
}

// GetDatabaseRuntimePolicy returns the flags needed by the database workbench.
func (s *ConfigService) GetDatabaseRuntimePolicy(c *gin.Context) {
	config, err := s.configUseCase.GetDatabaseConfig(c.Request.Context())
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取数据库操作策略失败")
		return
	}
	response.Success(c, gin.H{
		"writeEnabled":               config.WriteEnabled,
		"writeExplainEnabled":        config.WriteExplainEnabled,
		"ddlEnabled":                 config.DDLEnabled,
		"ddlHighRiskRequiresConfirm": config.DDLHighRiskRequiresConfirm,
		"ddlReasonRequired":          config.DDLReasonRequired,
		"ddlRequireBackupHint":       config.DDLRequireBackupHint,
		"highRiskRequiresConfirm":    config.HighRiskRequiresConfirm,
		"operationReasonRequired":    config.OperationReasonRequired,
		"maxAffectedRows":            config.MaxAffectedRows,
		"instancePermissionMode":     config.InstancePermissionMode,
	})
}

// GetBasicConfig 获取基础配置
// @Summary 获取基础配置
// @Description 获取系统名称、Logo、描述等基础配置
// @Tags 系统配置
// @Accept json
// @Produce json
// @Security Bearer
// @Success 200 {object} response.Response{} "获取成功"
// @Router /api/v1/system/config/basic [get]
func (s *ConfigService) GetBasicConfig(c *gin.Context) {
	config, err := s.configUseCase.GetBasicConfig(c.Request.Context())
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取配置失败: "+err.Error())
		return
	}
	response.Success(c, config)
}

// SaveBasicConfigRequest 保存基础配置请求
type SaveBasicConfigRequest struct {
	SystemName        string `json:"systemName"`
	SystemLogo        string `json:"systemLogo"`
	SystemDescription string `json:"systemDescription"`
}

// SaveBasicConfig 保存基础配置
// @Summary 保存基础配置
// @Description 保存系统名称、Logo、描述等基础配置
// @Tags 系统配置
// @Accept json
// @Produce json
// @Security Bearer
// @Param body body SaveBasicConfigRequest true "基础配置"
// @Success 200 {object} response.Response "保存成功"
// @Router /api/v1/system/config/basic [put]
func (s *ConfigService) SaveBasicConfig(c *gin.Context) {
	var req SaveBasicConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	config := &system.BasicConfig{
		SystemName:        req.SystemName,
		SystemLogo:        req.SystemLogo,
		SystemDescription: req.SystemDescription,
	}

	if err := s.configUseCase.SaveBasicConfig(c.Request.Context(), config); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "保存配置失败: "+err.Error())
		return
	}

	response.SuccessWithMessage(c, "保存成功", nil)
}

// GetSecurityConfig 获取安全配置
// @Summary 获取安全配置
// @Description 获取密码策略、登录安全等配置
// @Tags 系统配置
// @Accept json
// @Produce json
// @Security Bearer
// @Success 200 {object} response.Response{} "获取成功"
// @Router /api/v1/system/config/security [get]
func (s *ConfigService) GetSecurityConfig(c *gin.Context) {
	config, err := s.configUseCase.GetSecurityConfig(c.Request.Context())
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取配置失败: "+err.Error())
		return
	}
	response.Success(c, config)
}

// GetMonitoringConfig 获取监控配置
// @Summary 获取监控配置
// @Description 获取 Prometheus 监控数据保留相关配置
// @Tags 系统配置
// @Accept json
// @Produce json
// @Security Bearer
// @Success 200 {object} response.Response{} "获取成功"
// @Router /api/v1/system/config/monitoring [get]
func (s *ConfigService) GetMonitoringConfig(c *gin.Context) {
	config, err := s.configUseCase.GetMonitoringConfig(c.Request.Context())
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取监控配置失败: "+err.Error())
		return
	}

	config.PrometheusBaseURL = s.getPrometheusBaseURL()
	config.CurrentPrometheusRetention = s.getCurrentPrometheusRetention(c.Request.Context())
	response.Success(c, config)
}

// GetAuditLogConfig 获取操作日志策略配置
// @Summary 获取操作日志策略配置
// @Description 获取操作日志记录、保留和排除路径策略
// @Tags 系统配置
// @Accept json
// @Produce json
// @Security Bearer
// @Success 200 {object} response.Response{} "获取成功"
// @Router /api/v1/system/config/audit-log [get]
func (s *ConfigService) GetAuditLogConfig(c *gin.Context) {
	config, err := s.configUseCase.GetAuditLogConfig(c.Request.Context())
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取日志策略失败: "+err.Error())
		return
	}
	response.Success(c, config)
}

// GetDatabaseConfig 获取数据库配置
// @Summary 获取数据库配置
// @Description 获取数据库写开关、确认策略和备份默认参数
// @Tags 系统配置
// @Accept json
// @Produce json
// @Security Bearer
// @Success 200 {object} response.Response{} "获取成功"
// @Router /api/v1/system/config/database [get]
func (s *ConfigService) GetDatabaseConfig(c *gin.Context) {
	config, err := s.configUseCase.GetDatabaseConfig(c.Request.Context())
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取数据库配置失败: "+err.Error())
		return
	}
	response.Success(c, config)
}

// SaveSecurityConfigRequest 保存安全配置请求
type SaveSecurityConfigRequest struct {
	PasswordMinLength int  `json:"passwordMinLength"`
	SessionTimeout    int  `json:"sessionTimeout"`
	EnableCaptcha     bool `json:"enableCaptcha"`
	MaxLoginAttempts  int  `json:"maxLoginAttempts"`
	LockoutDuration   int  `json:"lockoutDuration"`
	// MFA配置
	MFAEnabled      bool   `json:"mfaEnabled"`
	MFAEnforced     bool   `json:"mfaEnforced"`
	MFAType         string `json:"mfaType"`
	MFASkipDuration int    `json:"mfaSkipDuration"`
}

// SaveMonitoringConfigRequest 保存监控配置请求
type SaveMonitoringConfigRequest struct {
	PrometheusRetentionDays int `json:"prometheusRetentionDays"`
}

// SaveAuditLogConfigRequest 保存操作日志策略配置请求
type SaveAuditLogConfigRequest struct {
	Enabled                bool     `json:"enabled"`
	RetentionDays          int      `json:"retentionDays"`
	CriticalRetentionDays  *int     `json:"criticalRetentionDays"`
	TransportRetentionDays *int     `json:"transportRetentionDays"`
	AutoCleanupEnabled     bool     `json:"autoCleanupEnabled"`
	ExcludedPathPrefixes   []string `json:"excludedPathPrefixes"`
}

// SaveDatabaseConfigRequest 保存数据库配置请求
type SaveDatabaseConfigRequest struct {
	WriteEnabled                         bool   `json:"writeEnabled"`
	WriteExplainEnabled                  bool   `json:"writeExplainEnabled"`
	DDLEnabled                           bool   `json:"ddlEnabled"`
	DDLHighRiskRequiresConfirm           bool   `json:"ddlHighRiskRequiresConfirm"`
	DDLReasonRequired                    bool   `json:"ddlReasonRequired"`
	DDLRequireBackupHint                 bool   `json:"ddlRequireBackupHint"`
	HighRiskRequiresConfirm              bool   `json:"highRiskRequiresConfirm"`
	OperationReasonRequired              bool   `json:"operationReasonRequired"`
	MaxAffectedRows                      int    `json:"maxAffectedRows"`
	DefaultBackupRetentionDays           int    `json:"defaultBackupRetentionDays"`
	BackupStoragePath                    string `json:"backupStoragePath"`
	InstancePermissionMode               string `json:"instancePermissionMode"`
	ReplicationCheckCleanupEnabled       *bool  `json:"replicationCheckCleanupEnabled"`
	ReplicationCheckRoutineRetentionDays *int   `json:"replicationCheckRoutineRetentionDays"`
	ReplicationCheckCleanupBatchSize     *int   `json:"replicationCheckCleanupBatchSize"`
	ReplicationCheckCleanupMaxBatches    *int   `json:"replicationCheckCleanupMaxBatches"`
}

// SaveSecurityConfig 保存安全配置
// @Summary 保存安全配置
// @Description 保存密码策略、登录安全等配置
// @Tags 系统配置
// @Accept json
// @Produce json
// @Security Bearer
// @Param body body SaveSecurityConfigRequest true "安全配置"
// @Success 200 {object} response.Response "保存成功"
// @Router /api/v1/system/config/security [put]
func (s *ConfigService) SaveSecurityConfig(c *gin.Context) {
	var req SaveSecurityConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	// 验证参数
	if req.PasswordMinLength < 6 || req.PasswordMinLength > 20 {
		response.ErrorCode(c, http.StatusBadRequest, "密码最小长度必须在6-20之间")
		return
	}
	if req.MaxLoginAttempts < 3 || req.MaxLoginAttempts > 10 {
		response.ErrorCode(c, http.StatusBadRequest, "最大登录失败次数必须在3-10之间")
		return
	}

	config := &system.SecurityConfig{
		PasswordMinLength: req.PasswordMinLength,
		SessionTimeout:    req.SessionTimeout,
		EnableCaptcha:     req.EnableCaptcha,
		MaxLoginAttempts:  req.MaxLoginAttempts,
		LockoutDuration:   req.LockoutDuration,
		// MFA配置
		MFAEnabled:      req.MFAEnabled,
		MFAEnforced:     req.MFAEnforced,
		MFAType:         req.MFAType,
		MFASkipDuration: req.MFASkipDuration,
	}

	if err := s.configUseCase.SaveSecurityConfig(c.Request.Context(), config); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "保存配置失败: "+err.Error())
		return
	}

	response.SuccessWithMessage(c, "保存成功", nil)
}

// SaveMonitoringConfig 保存监控配置
// @Summary 保存监控配置
// @Description 保存 Prometheus 监控数据保留天数
// @Tags 系统配置
// @Accept json
// @Produce json
// @Security Bearer
// @Param body body SaveMonitoringConfigRequest true "监控配置"
// @Success 200 {object} response.Response "保存成功"
// @Router /api/v1/system/config/monitoring [put]
func (s *ConfigService) SaveMonitoringConfig(c *gin.Context) {
	var req SaveMonitoringConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	if req.PrometheusRetentionDays < 1 || req.PrometheusRetentionDays > 3650 {
		response.ErrorCode(c, http.StatusBadRequest, "监控数据保留天数必须在1-3650之间")
		return
	}

	config := &system.MonitoringConfig{
		PrometheusRetentionDays: req.PrometheusRetentionDays,
	}
	if err := s.configUseCase.SaveMonitoringConfig(c.Request.Context(), config); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "保存监控配置失败: "+err.Error())
		return
	}

	response.SuccessWithMessage(c, "监控配置保存成功，Prometheus 侧需同步应用后生效", nil)
}

// SaveAuditLogConfig 保存操作日志策略配置
// @Summary 保存操作日志策略配置
// @Description 保存操作日志记录、保留和排除路径策略
// @Tags 系统配置
// @Accept json
// @Produce json
// @Security Bearer
// @Param body body SaveAuditLogConfigRequest true "操作日志策略配置"
// @Success 200 {object} response.Response "保存成功"
// @Router /api/v1/system/config/audit-log [put]
func (s *ConfigService) SaveAuditLogConfig(c *gin.Context) {
	var req SaveAuditLogConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	if req.RetentionDays < 1 || req.RetentionDays > 3650 {
		response.ErrorCode(c, http.StatusBadRequest, "操作日志保留天数必须在1-3650之间")
		return
	}
	current, err := s.configUseCase.GetAuditLogConfig(c.Request.Context())
	if err != nil {
		response.ErrorCode(c, 500, "读取审计策略失败")
		return
	}
	critical, transport := current.CriticalRetentionDays, current.TransportRetentionDays
	if req.CriticalRetentionDays != nil {
		critical = *req.CriticalRetentionDays
	}
	if req.TransportRetentionDays != nil {
		transport = *req.TransportRetentionDays
	}
	if critical < req.RetentionDays || critical > 3650 || transport < 1 || transport > 3650 {
		response.ErrorCode(c, 400, "关键审计保留期不能少于普通审计，保留天数须在1-3650之间")
		return
	}

	prefixes := make([]string, 0, len(req.ExcludedPathPrefixes))
	for _, prefix := range req.ExcludedPathPrefixes {
		item := strings.TrimSpace(prefix)
		if item == "" {
			continue
		}
		if !strings.HasPrefix(item, "/") {
			response.ErrorCode(c, http.StatusBadRequest, "排除路径前缀必须以 / 开头")
			return
		}
		if len(item) > 200 {
			response.ErrorCode(c, http.StatusBadRequest, "排除路径前缀长度不能超过200")
			return
		}
		prefixes = append(prefixes, item)
	}

	config := &system.AuditLogConfig{
		Enabled:               req.Enabled,
		RetentionDays:         req.RetentionDays,
		CriticalRetentionDays: critical, TransportRetentionDays: transport,
		AutoCleanupEnabled:   req.AutoCleanupEnabled,
		ExcludedPathPrefixes: prefixes,
	}
	if err := s.configUseCase.SaveAuditLogConfig(c.Request.Context(), config); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "保存日志策略失败: "+err.Error())
		return
	}

	response.SuccessWithMessage(c, "日志策略保存成功", nil)
}

// SaveDatabaseConfig 保存数据库配置
// @Summary 保存数据库配置
// @Description 保存数据库写开关、确认策略和备份默认参数
// @Tags 系统配置
// @Accept json
// @Produce json
// @Security Bearer
// @Param body body SaveDatabaseConfigRequest true "数据库配置"
// @Success 200 {object} response.Response "保存成功"
// @Router /api/v1/system/config/database [put]
func (s *ConfigService) SaveDatabaseConfig(c *gin.Context) {
	var req SaveDatabaseConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	if req.MaxAffectedRows < 1 || req.MaxAffectedRows > 1000000 {
		response.ErrorCode(c, http.StatusBadRequest, "最大影响行数必须在1-1000000之间")
		return
	}
	if req.DefaultBackupRetentionDays < 1 || req.DefaultBackupRetentionDays > 3650 {
		response.ErrorCode(c, http.StatusBadRequest, "默认备份保留天数必须在1-3650之间")
		return
	}
	current, err := s.configUseCase.GetDatabaseConfig(c.Request.Context())
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "读取数据库现有配置失败: "+err.Error())
		return
	}
	cleanupEnabled := current.ReplicationCheckCleanupEnabled
	routineRetentionDays := current.ReplicationCheckRoutineRetentionDays
	cleanupBatchSize := current.ReplicationCheckCleanupBatchSize
	cleanupMaxBatches := current.ReplicationCheckCleanupMaxBatches
	if req.ReplicationCheckCleanupEnabled != nil {
		cleanupEnabled = *req.ReplicationCheckCleanupEnabled
	}
	if req.ReplicationCheckRoutineRetentionDays != nil {
		routineRetentionDays = *req.ReplicationCheckRoutineRetentionDays
	}
	if req.ReplicationCheckCleanupBatchSize != nil {
		cleanupBatchSize = *req.ReplicationCheckCleanupBatchSize
	}
	if req.ReplicationCheckCleanupMaxBatches != nil {
		cleanupMaxBatches = *req.ReplicationCheckCleanupMaxBatches
	}
	if routineRetentionDays < 1 || routineRetentionDays > 365 {
		response.ErrorCode(c, http.StatusBadRequest, "复制状态正常采集记录保留天数必须在1-365之间")
		return
	}
	if cleanupBatchSize < 100 || cleanupBatchSize > 5000 {
		response.ErrorCode(c, http.StatusBadRequest, "复制状态清理批大小必须在100-5000之间")
		return
	}
	if cleanupMaxBatches < 1 || cleanupMaxBatches > 100 {
		response.ErrorCode(c, http.StatusBadRequest, "复制状态单轮清理批次数必须在1-100之间")
		return
	}
	// Legacy clients may still send the mode with the wider config form.
	// Persist mode changes independently through the admin-only route.
	if value := strings.TrimSpace(req.InstancePermissionMode); value != "" {
		mode, valid := dbbiz.ParseDatabasePermissionMode(value)
		if !valid || mode != current.InstancePermissionMode {
			response.ErrorCode(c, http.StatusBadRequest, "请在数据库权限预演中单独切换授权模式")
			return
		}
	}

	backupStoragePath := strings.TrimSpace(req.BackupStoragePath)
	if backupStoragePath == "" {
		backupStoragePath = "./data/database-backups"
	}

	config := &system.DatabaseConfig{
		WriteEnabled:                         req.WriteEnabled,
		WriteExplainEnabled:                  req.WriteExplainEnabled,
		DDLEnabled:                           req.DDLEnabled,
		DDLHighRiskRequiresConfirm:           req.DDLHighRiskRequiresConfirm,
		DDLReasonRequired:                    req.DDLReasonRequired,
		DDLRequireBackupHint:                 req.DDLRequireBackupHint,
		HighRiskRequiresConfirm:              req.HighRiskRequiresConfirm,
		OperationReasonRequired:              req.OperationReasonRequired,
		MaxAffectedRows:                      req.MaxAffectedRows,
		DefaultBackupRetentionDays:           req.DefaultBackupRetentionDays,
		BackupStoragePath:                    backupStoragePath,
		ReplicationCheckCleanupEnabled:       cleanupEnabled,
		ReplicationCheckRoutineRetentionDays: routineRetentionDays,
		ReplicationCheckCleanupBatchSize:     cleanupBatchSize,
		ReplicationCheckCleanupMaxBatches:    cleanupMaxBatches,
	}
	if err := s.configUseCase.SaveDatabaseConfig(c.Request.Context(), config); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "保存数据库配置失败: "+err.Error())
		return
	}

	response.SuccessWithMessage(c, "数据库配置保存成功", nil)
}

func (s *ConfigService) SaveDatabasePermissionMode(c *gin.Context) {
	var req struct {
		Mode string `json:"mode" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "请选择数据库权限模式")
		return
	}
	mode, valid := dbbiz.ParseDatabasePermissionMode(req.Mode)
	if !valid {
		response.ErrorCode(c, http.StatusBadRequest, "无效的数据库权限模式")
		return
	}
	if err := s.configUseCase.SaveDatabasePermissionMode(c.Request.Context(), mode); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "数据库权限模式保存失败")
		return
	}
	response.Success(c, gin.H{"mode": mode})
}

// UploadLogo 上传系统Logo
// @Summary 上传系统Logo
// @Description 上传系统Logo图片
// @Tags 系统配置
// @Accept multipart/form-data
// @Produce json
// @Security Bearer
// @Param file formance file true "Logo图片文件"
// @Success 200 {object} response.Response{} "上传成功"
// @Router /api/v1/system/config/logo [post]
func (s *ConfigService) UploadLogo(c *gin.Context) {
	const maxLogoBytes = 2 * 1024 * 1024
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxLogoBytes+64*1024)

	file, header, err := c.Request.FormFile("file")
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "获取文件失败: "+err.Error())
		return
	}
	defer file.Close()

	// 验证文件类型（禁止上传可执行脚本的 SVG/HTML）
	ext := strings.ToLower(filepath.Ext(header.Filename))
	allowedExts := map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".ico": true}
	if !allowedExts[ext] {
		response.ErrorCode(c, http.StatusBadRequest, "不支持的文件格式，仅支持 png/jpg/jpeg/gif/webp/ico")
		return
	}

	// 验证文件大小 (最大2MB)
	if header.Size > maxLogoBytes {
		response.ErrorCode(c, http.StatusBadRequest, "文件大小不能超过2MB")
		return
	}

	head := make([]byte, 512)
	n, readErr := io.ReadFull(file, head)
	if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
		response.ErrorCode(c, http.StatusBadRequest, "读取图片内容失败")
		return
	}
	if n == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "图片内容不能为空")
		return
	}
	head = head[:n]
	mimeType := http.DetectContentType(head)
	validMagic := false
	switch ext {
	case ".png":
		validMagic = mimeType == "image/png"
	case ".jpg", ".jpeg":
		validMagic = mimeType == "image/jpeg"
	case ".gif":
		validMagic = mimeType == "image/gif"
	case ".webp":
		validMagic = mimeType == "image/webp"
	case ".ico":
		validMagic = mimeType == "image/x-icon" || mimeType == "image/vnd.microsoft.icon" ||
			(len(head) >= 4 && head[0] == 0x00 && head[1] == 0x00 && head[2] == 0x01 && head[3] == 0x00)
	}
	if !validMagic {
		response.ErrorCode(c, http.StatusBadRequest, "文件内容与图片格式不匹配")
		return
	}

	// 创建目录
	logoDir := filepath.Join(s.uploadDir, "logo")
	if err := os.MkdirAll(logoDir, 0755); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "创建目录失败")
		return
	}

	// 生成文件名
	filename := fmt.Sprintf("logo_%d%s", time.Now().UnixNano(), ext)
	filePath := filepath.Join(logoDir, filename)

	// 保存文件
	dst, err := os.Create(filePath)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "创建文件失败")
		return
	}
	defer dst.Close()

	written, err := io.Copy(dst, io.LimitReader(io.MultiReader(strings.NewReader(string(head)), file), maxLogoBytes+1))
	if err != nil || written > maxLogoBytes {
		_ = dst.Close()
		_ = os.Remove(filePath)
		if written > maxLogoBytes {
			response.ErrorCode(c, http.StatusBadRequest, "文件大小不能超过2MB")
			return
		}
		response.ErrorCode(c, http.StatusInternalServerError, "保存文件失败")
		return
	}

	// 返回文件路径
	logoURL := "/uploads/logo/" + filename

	// 保存到配置
	basicConfig := &system.BasicConfig{
		SystemLogo: logoURL,
	}
	// 只更新Logo字段
	if err := s.configUseCase.SaveBasicConfig(c.Request.Context(), basicConfig); err != nil {
		// 忽略错误，文件已经上传成功
	}

	response.Success(c, gin.H{
		"url": logoURL,
	})
}

// GetPublicConfig 获取公开配置（无需认证）
// @Summary 获取公开配置
// @Description 获取登录页面需要的配置（验证码开关等）
// @Tags 系统配置
// @Accept json
// @Produce json
// @Success 200 {object} response.Response{} "获取成功"
// @Router /api/v1/public/config [get]
func (s *ConfigService) GetPublicConfig(c *gin.Context) {
	// 获取基础配置
	basicConfig, _ := s.configUseCase.GetBasicConfig(c.Request.Context())
	if basicConfig == nil {
		basicConfig = &system.BasicConfig{
			SystemName:        "OpsHub",
			SystemLogo:        "",
			SystemDescription: "运维管理平台",
		}
	}

	// 获取安全配置
	securityConfig, _ := s.configUseCase.GetSecurityConfig(c.Request.Context())
	if securityConfig == nil {
		securityConfig = &system.SecurityConfig{
			EnableCaptcha: true,
		}
	}

	// 获取LDAP启用状态
	ldapEnabled := s.configUseCase.IsLDAPEnabled(c.Request.Context())

	response.Success(c, gin.H{
		"systemName":        basicConfig.SystemName,
		"systemLogo":        basicConfig.SystemLogo,
		"systemDescription": basicConfig.SystemDescription,
		"enableCaptcha":     securityConfig.EnableCaptcha,
		"ldapEnabled":       ldapEnabled,
	})
}

// GetConfigUseCase 获取配置用例（供其他服务使用）
func (s *ConfigService) GetConfigUseCase() *system.ConfigUseCase {
	return s.configUseCase
}

func (s *ConfigService) getPrometheusBaseURL() string {
	if cfg := conf.Get(); cfg != nil {
		return cfg.Monitoring.Prometheus.GetBaseURL()
	}
	return (&conf.PrometheusConfig{}).GetBaseURL()
}

func (s *ConfigService) getCurrentPrometheusRetention(ctx context.Context) string {
	baseURL := s.getPrometheusBaseURL()

	if retention, err := s.getPrometheusRuntimeRetention(ctx, baseURL); err == nil && retention != "" {
		return retention
	}
	retention, err := s.getPrometheusFlagsRetention(ctx, baseURL)
	if err != nil {
		return fmt.Sprintf("%dd（%s）", defaultPrometheusRetentionDays, err.Error())
	}
	return retention
}

func (s *ConfigService) getPrometheusRuntimeRetention(ctx context.Context, baseURL string) (string, error) {
	requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, baseURL+"/api/v1/status/runtimeinfo", nil)
	if err != nil {
		return "", fmt.Errorf("未能读取运行时状态")
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("未能连接 Prometheus")
	}
	defer resp.Body.Close()

	if resp.StatusCode >= http.StatusBadRequest {
		return "", fmt.Errorf("Prometheus 返回 %d", resp.StatusCode)
	}

	var payload struct {
		Status string `json:"status"`
		Data   struct {
			StorageRetention string `json:"storageRetention"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", fmt.Errorf("状态解析失败")
	}
	retention := strings.TrimSpace(payload.Data.StorageRetention)
	if retention == "" {
		return "", fmt.Errorf("运行时状态未返回 retention")
	}
	return retention, nil
}

func (s *ConfigService) getPrometheusFlagsRetention(ctx context.Context, baseURL string) (string, error) {
	requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, baseURL+"/api/v1/status/flags", nil)
	if err != nil {
		return "", fmt.Errorf("未能读取运行时状态")
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("未能连接 Prometheus")
	}
	defer resp.Body.Close()

	if resp.StatusCode >= http.StatusBadRequest {
		return "", fmt.Errorf("Prometheus 返回 %d", resp.StatusCode)
	}

	var payload struct {
		Status string                 `json:"status"`
		Data   map[string]interface{} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", fmt.Errorf("状态解析失败")
	}

	retentionTime := strings.TrimSpace(fmt.Sprint(payload.Data["storage.tsdb.retention.time"]))
	retentionSize := strings.TrimSpace(fmt.Sprint(payload.Data["storage.tsdb.retention.size"]))
	if retentionTime == "" || retentionTime == "<nil>" {
		retentionTime = fmt.Sprintf("%dd", defaultPrometheusRetentionDays)
	}
	if retentionSize != "" && retentionSize != "<nil>" && retentionSize != "0B" && retentionSize != "0" {
		return fmt.Sprintf("%s（同时受 %s 限制）", retentionTime, retentionSize), nil
	}
	return retentionTime, nil
}

// GetLDAPConfig 获取LDAP配置
// @Summary 获取LDAP配置
// @Description 获取LDAP认证配置
// @Tags 系统配置
// @Accept json
// @Produce json
// @Security Bearer
// @Success 200 {object} response.Response{} "获取成功"
// @Router /api/v1/system/config/ldap [get]
func (s *ConfigService) GetLDAPConfig(c *gin.Context) {
	config, err := s.configUseCase.GetLDAPConfig(c.Request.Context())
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取LDAP配置失败: "+err.Error())
		return
	}
	// 返回时隐藏密码
	safeCfg := *config
	if safeCfg.BindPassword != "" {
		safeCfg.BindPassword = "******"
	}
	response.Success(c, safeCfg)
}

// A masked password may only be reused with the saved bind identity and
// transport. Changing the destination requires the caller to enter a password.
func (s *ConfigService) resolveSavedLDAPPassword(ctx context.Context, target *system.LDAPConfig) error {
	if target.BindPassword != "******" {
		return nil
	}
	saved, err := s.configUseCase.GetLDAPConfig(ctx)
	if err != nil || saved == nil || saved.BindPassword == "" {
		return fmt.Errorf("没有可用的已保存 LDAP 密码，请重新输入")
	}
	if !strings.EqualFold(strings.TrimSpace(saved.Host), strings.TrimSpace(target.Host)) ||
		saved.Port != target.Port || saved.BindDN != target.BindDN ||
		saved.UseTLS != target.UseTLS || saved.StartTLS != target.StartTLS ||
		saved.SkipVerify != target.SkipVerify {
		return fmt.Errorf("LDAP 连接目标或认证设置已变化，请重新输入 Bind 密码")
	}
	target.BindPassword = saved.BindPassword
	return nil
}

// SaveLDAPConfig 保存LDAP配置
// @Summary 保存LDAP配置
// @Description 保存LDAP认证配置
// @Tags 系统配置
// @Accept json
// @Produce json
// @Security Bearer
// @Param body body system.LDAPConfig true "LDAP配置"
// @Success 200 {object} response.Response "保存成功"
// @Router /api/v1/system/config/ldap [put]
func (s *ConfigService) SaveLDAPConfig(c *gin.Context) {
	var req system.LDAPConfig
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	// 参数验证
	if req.Enabled {
		if req.Host == "" {
			response.ErrorCode(c, http.StatusBadRequest, "启用LDAP时服务器地址不能为空")
			return
		}
		if req.BindDN == "" {
			response.ErrorCode(c, http.StatusBadRequest, "启用LDAP时Bind DN不能为空")
			return
		}
		if req.BaseDN == "" {
			response.ErrorCode(c, http.StatusBadRequest, "启用LDAP时Base DN不能为空")
			return
		}
	}

	// 设置默认值
	if req.Port == 0 {
		if req.UseTLS {
			req.Port = 636
		} else {
			req.Port = 389
		}
	}
	if err := s.resolveSavedLDAPPassword(c.Request.Context(), &req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	if req.UserFilter == "" {
		req.UserFilter = "(uid=%s)"
	}
	if req.AttrUsername == "" {
		req.AttrUsername = "uid"
	}
	if req.AttrEmail == "" {
		req.AttrEmail = "mail"
	}
	if req.AttrRealName == "" {
		req.AttrRealName = "cn"
	}
	if req.AttrPhone == "" {
		req.AttrPhone = "telephoneNumber"
	}

	if err := s.configUseCase.SaveLDAPConfig(c.Request.Context(), &req); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "保存LDAP配置失败: "+err.Error())
		return
	}

	response.SuccessWithMessage(c, "LDAP配置保存成功", nil)
}

// TestLDAPConnection 测试LDAP连接
// @Summary 测试LDAP连接
// @Description 使用提供的配置测试LDAP服务器连接
// @Tags 系统配置
// @Accept json
// @Produce json
// @Security Bearer
// @Param body body system.LDAPConfig true "LDAP配置"
// @Success 200 {object} response.Response "连接成功"
// @Router /api/v1/system/config/ldap/test [post]
func (s *ConfigService) TestLDAPConnection(c *gin.Context) {
	var req system.LDAPConfig
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	if req.Host == "" || req.BindDN == "" || req.BaseDN == "" {
		response.ErrorCode(c, http.StatusBadRequest, "服务器地址、Bind DN、Base DN不能为空")
		return
	}

	if req.Port == 0 {
		if req.UseTLS {
			req.Port = 636
		} else {
			req.Port = 389
		}
	}
	if err := s.resolveSavedLDAPPassword(c.Request.Context(), &req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}

	// 测试连接
	address := fmt.Sprintf("%s:%d", req.Host, req.Port)
	var conn *ldap.Conn
	var err error

	if req.UseTLS {
		tlsConfig := &tls.Config{InsecureSkipVerify: req.SkipVerify}
		conn, err = ldap.DialTLS("tcp", address, tlsConfig)
	} else {
		conn, err = ldap.Dial("tcp", address)
		if err == nil && req.StartTLS {
			tlsConfig := &tls.Config{InsecureSkipVerify: req.SkipVerify}
			err = conn.StartTLS(tlsConfig)
		}
	}

	if err != nil {
		if conn != nil {
			conn.Close()
		}
		response.ErrorCode(c, http.StatusBadRequest, "连接LDAP服务器失败，请检查服务器地址和TLS设置")
		return
	}
	defer conn.Close()

	// 测试绑定
	if err := conn.Bind(req.BindDN, req.BindPassword); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "LDAP绑定失败，请检查Bind DN和密码")
		return
	}

	// 测试搜索BaseDN
	searchReq := ldap.NewSearchRequest(
		req.BaseDN,
		ldap.ScopeBaseObject,
		ldap.NeverDerefAliases,
		1, 10, false,
		"(objectClass=*)",
		[]string{"dn"},
		nil,
	)
	if _, err := conn.Search(searchReq); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "Base DN搜索失败，请检查Base DN")
		return
	}

	// 统计用户数
	userFilter := req.UserFilter
	if userFilter == "" {
		userFilter = "(uid=%s)"
	}
	userFilter = strings.Replace(userFilter, "%s", "*", -1)
	userSearchReq := ldap.NewSearchRequest(
		req.BaseDN,
		ldap.ScopeWholeSubtree,
		ldap.NeverDerefAliases,
		0, 10, false,
		userFilter,
		[]string{"dn"},
		nil,
	)
	userResult, err := conn.Search(userSearchReq)
	userCount := 0
	if err == nil {
		userCount = len(userResult.Entries)
	}

	response.Success(c, gin.H{
		"message":   "LDAP连接测试成功",
		"userCount": userCount,
	})
}
