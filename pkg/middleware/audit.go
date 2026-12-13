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

package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/biz/audit"
	"github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/agentlogs"
	appLogger "github.com/ydcloud-dy/opshub/pkg/logger"
	"github.com/ydcloud-dy/opshub/pkg/logpolicy"
	"github.com/ydcloud-dy/opshub/pkg/redact"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

const (
	auditLogConfigKeyEnabled              = "audit_log_enabled"
	auditLogConfigKeyRetentionDays        = "audit_log_retention_days"
	auditLogConfigKeyAutoCleanupEnabled   = "audit_log_auto_cleanup_enabled"
	auditLogConfigKeyExcludedPathPrefixes = "audit_log_excluded_path_prefixes"

	auditLogConfigCacheTTL = time.Minute
	auditLogCleanupBatch   = 5000
)

var hardSkipLogPathPrefixes = []string{
	"/health",
	"/swagger",
	"/uploads",
	"/assets",
	"/api/v1/captcha",
}

var defaultAuditLogExcludedPathPrefixes = []string{
	"/metrics",
	"/api/v1/public/agents/report",
	"/api/v1/public/agents/echo-ip",
	"/api/v1/public/databases/runner-agents/",
}

type auditLogRuntimeConfig struct {
	Enabled                bool
	RetentionDays          int
	CriticalRetentionDays  int
	TransportRetentionDays int
	AutoCleanupEnabled     bool
	ExcludedPathPrefixes   []string
}

type auditLogConfigCache struct {
	db *gorm.DB

	mu        sync.RWMutex
	cfg       auditLogRuntimeConfig
	expiresAt time.Time
}

type sysConfigRecord struct {
	Key   string `gorm:"column:key"`
	Value string `gorm:"column:value"`
}

// AuditLogOperation 操作审计日志中间件
func AuditLogOperation(db *gorm.DB) gin.HandlerFunc {
	configCache := newAuditLogConfigCache(db)
	machineLimiter := newMachineAuditLimiter()
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		// This exact infrastructure endpoint is not a user operation. A missing
		// scrape target belongs in Prometheus target health, not critical audit.
		if (c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead) && path == "/metrics" {
			c.Next()
			return
		}
		cfg := configCache.Get()
		hardCfg := cfg
		hardCfg.ExcludedPathPrefixes = nil
		if shouldSkipLog(path, hardCfg) {
			c.Next()
			return
		}

		// 开始时间
		start := time.Now()

		// 只缓存适合记录的结构化请求体。文件流不能被审计中间件整包读入
		// 内存，也不能进入审计日志；处理器解析 multipart 后仅记录安全元数据。
		routineStatus := agentlogs.RoutineResponseStatus(c.Request.Method, path)
		var bodyBytes []byte
		databaseOperation := strings.HasPrefix(path, "/api/v1/databases/")
		if routineStatus == 0 && !logpolicy.RoutineTransport(c.Request.Method, path, 200) && alertChannelTestAuditID(c.Request.Method, path) == 0 {
			bodyBytes = readAuditRequestBody(c.Request)
		}

		// 使用响应写入器包装器来捕获响应状态码
		writer := &responseWriter{
			ResponseWriter: c.Writer,
			status:         200,
			captureResult:  true,
		}
		c.Writer = writer

		// 处理请求
		c.Next()
		businessCode, businessFailure := writer.businessFailure()
		machineSummary := ""
		machineRecovered := false
		machineEvent := false
		if routineMachineAuditProtocol(c.Request.Method, path) {
			expectedStatus := http.StatusNoContent
			if path == "/api/v1/public/agents/report" || path == "/api/v1/public/agents/heartbeat" || databaseMonitorAuditProtocol(c.Request.Method, path) {
				expectedStatus = http.StatusOK
			}
			failed := writer.Status() != expectedStatus || businessFailure || len(c.Errors) > 0
			emit, suppressed, recovered := machineLimiter.observe(machineAuditIdentity(c), machineAuditSignature(writer.Status(), businessCode, c.Errors.String()+"\x00"+machineBusinessErrorKey(writer.responsePrefix)), failed, time.Now())
			if !emit {
				return
			}
			machineRecovered = recovered
			machineEvent = true
			if suppressed > 0 {
				machineSummary = fmt.Sprintf("；此前同一机器身份的重复错误已合并 %d 次", suppressed)
			}
		}
		if !machineEvent && len(c.Errors) == 0 && !businessFailure && (logpolicy.RoutineSuccess(c.Request.Method, path, writer.Status()) || (writer.Status() < 400 && shouldSkipLog(path, cfg))) {
			return
		}

		// 计算耗时
		costTime := time.Since(start).Milliseconds()

		// 获取用户信息
		userID, username, realName := getUserInfo(c)

		// 获取模块和操作类型
		module, action, description := getOperationInfo(path, c.Request.Method)

		// 获取请求参数
		params := ""
		if databaseOperation {
			params = databaseAuditParams(c.Request, bodyBytes)
		} else if routineStatus == 0 && !logpolicy.SiteGatewayTransport(c.Request.Method, path) {
			params = getRequestParams(c, bodyBytes)
		}

		// 构建操作日志
		log := &audit.SysOperationLog{
			UserID:         userID,
			Username:       username,
			RealName:       realName,
			Module:         module,
			Action:         action,
			Description:    description,
			Method:         c.Request.Method,
			Path:           path,
			Params:         logpolicy.BoundParams(params),
			RetentionClass: logpolicy.AuditClass(c.Request.Method, path, writer.Status()),
			Status:         writer.Status(),
			CostTime:       costTime,
			IP:             c.ClientIP(),
			UserAgent:      c.Request.UserAgent(),
		}

		// 如果有错误，记录错误信息
		if routineStatus != 0 {
			log.Status = writer.Status()
			log.ErrorMsg = "应用日志上报接口异常"
		} else if len(c.Errors) > 0 {
			log.ErrorMsg = c.Errors.String()
			if isKubernetesWriteAudit(c.Request) {
				log.ErrorMsg = "Kubernetes 操作失败，错误正文已隐藏"
			}
			if databaseOperation {
				log.ErrorMsg = "数据库操作失败，错误正文已隐藏"
			}
		}

		if businessFailure {
			log.RetentionClass = "critical"
			log.ErrorMsg = "接口返回业务错误，业务码 " + strconv.Itoa(businessCode) + "（HTTP " + strconv.Itoa(writer.Status()) + "）"
		}
		log.Description += machineSummary
		if machineRecovered {
			log.Action = "report_recovered"
			log.Description = "机器上报已恢复" + machineSummary
			log.ErrorMsg = ""
			log.RetentionClass = "standard"
		}

		// 异步保存日志
		go func() {
			if err := db.Create(log).Error; err != nil {
				appLogger.Error("保存操作日志失败",
					zap.Error(err),
					zap.String("path", path),
					zap.String("username", username),
				)
			}
		}()
	}
}

func databaseAuditParams(req *http.Request, body []byte) string {
	var payload map[string]json.RawMessage
	_ = json.Unmarshal(body, &payload)
	metadata := make(map[string]any)
	for _, key := range []string{"instanceId", "roleId", "databaseName", "schemaName", "databaseScope", "permissions", "enabled", "intervalSeconds", "collector", "agentCapacityEnabled"} {
		if value := req.URL.Query().Get(key); value != "" {
			metadata[key] = value
			continue
		}
		var scalar any
		if value, ok := payload[key]; ok && json.Unmarshal(value, &scalar) == nil {
			switch scalar.(type) {
			case bool, float64, string:
				metadata[key] = scalar
			}
		}
	}
	if len(metadata) == 0 {
		return ""
	}
	encoded, _ := json.Marshal(metadata)
	return string(encoded)
}

// readAuditRequestBody reads and restores ordinary structured request bodies.
// Multipart and binary transfer requests remain streaming all the way to the
// handler so a large upload cannot be duplicated in memory by audit logging.
func readAuditRequestBody(req *http.Request) []byte {
	// HTTP monitor bodies/headers and imported configurations can contain
	// arbitrary secret names. Preserve the audit event without buffering them.
	if req != nil && req.URL != nil && strings.Contains(req.URL.Path, "/availability") {
		return nil
	}
	if req == nil || req.Body == nil || req.Method == http.MethodGet || req.Method == http.MethodHead {
		return nil
	}
	if isAuditFileTransferRequest(req) {
		return nil
	}
	bodyBytes, _ := io.ReadAll(req.Body)
	req.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))
	return bodyBytes
}

func isAuditFileTransferRequest(req *http.Request) bool {
	if req == nil {
		return false
	}
	if req.URL != nil && req.Method != http.MethodGet && req.Method != http.MethodHead && isAuditUploadPath(req.URL.Path) {
		return true
	}
	rawContentType := strings.ToLower(strings.TrimSpace(req.Header.Get("Content-Type")))
	if strings.HasPrefix(rawContentType, "multipart/") || strings.HasPrefix(rawContentType, "application/octet-stream") {
		return true
	}
	mediaType, _, err := mime.ParseMediaType(rawContentType)
	if err == nil {
		mediaType = strings.ToLower(strings.TrimSpace(mediaType))
		if strings.HasPrefix(mediaType, "multipart/") || mediaType == "application/octet-stream" {
			return true
		}
	}
	return strings.Contains(strings.ToLower(req.Header.Get("Content-Disposition")), "filename=")
}

func isAuditUploadPath(requestPath string) bool {
	trimmed := strings.TrimRight(requestPath, "/")
	if strings.HasSuffix(trimmed, "/recording/chunks") || strings.HasSuffix(trimmed, "/chunks") {
		return true
	}
	for _, segment := range strings.Split(strings.ToLower(strings.Trim(requestPath, "/")), "/") {
		if segment == "upload" || segment == "uploads" {
			return true
		}
	}
	return false
}

// shouldSkipLog 判断是否跳过记录日志
func shouldSkipLog(path string, cfg auditLogRuntimeConfig) bool {
	if !cfg.Enabled {
		return true
	}
	for _, skip := range hardSkipLogPathPrefixes {
		if strings.HasPrefix(path, skip) {
			return true
		}
	}
	for _, skip := range cfg.ExcludedPathPrefixes {
		if strings.HasPrefix(path, skip) {
			return true
		}
	}
	return false
}

func newAuditLogConfigCache(db *gorm.DB) *auditLogConfigCache {
	return &auditLogConfigCache{
		db:  db,
		cfg: defaultAuditLogRuntimeConfig(),
	}
}

func (c *auditLogConfigCache) Get() auditLogRuntimeConfig {
	if c == nil || c.db == nil {
		return defaultAuditLogRuntimeConfig()
	}
	now := time.Now()
	c.mu.RLock()
	if now.Before(c.expiresAt) {
		cfg := c.cfg
		c.mu.RUnlock()
		return cfg
	}
	c.mu.RUnlock()

	c.mu.Lock()
	defer c.mu.Unlock()
	if now.Before(c.expiresAt) {
		return c.cfg
	}
	cfg := loadAuditLogRuntimeConfig(c.db)
	c.cfg = cfg
	c.expiresAt = now.Add(auditLogConfigCacheTTL)
	return cfg
}

func defaultAuditLogRuntimeConfig() auditLogRuntimeConfig {
	return auditLogRuntimeConfig{
		Enabled:               true,
		RetentionDays:         30,
		CriticalRetentionDays: 90, TransportRetentionDays: 7,
		AutoCleanupEnabled:   true,
		ExcludedPathPrefixes: append([]string(nil), defaultAuditLogExcludedPathPrefixes...),
	}
}

func loadAuditLogRuntimeConfig(db *gorm.DB) auditLogRuntimeConfig {
	cfg := defaultAuditLogRuntimeConfig()
	if db == nil {
		return cfg
	}
	keys := []string{
		"audit_log_critical_retention_days", "audit_log_transport_retention_days",
		auditLogConfigKeyEnabled,
		auditLogConfigKeyRetentionDays,
		auditLogConfigKeyAutoCleanupEnabled,
		auditLogConfigKeyExcludedPathPrefixes,
	}
	var rows []sysConfigRecord
	if err := db.Table("sys_config").
		Select("`key`, `value`").
		Where("`key` IN ?", keys).
		Where("deleted_at IS NULL").
		Find(&rows).Error; err != nil {
		appLogger.Warn("读取操作日志策略失败，使用默认策略", zap.Error(err))
		return cfg
	}

	values := make(map[string]string, len(rows))
	for _, row := range rows {
		values[row.Key] = row.Value
	}
	if value, ok := values[auditLogConfigKeyEnabled]; ok {
		cfg.Enabled = parseAuditLogBool(value, true)
	}
	if value, ok := values[auditLogConfigKeyRetentionDays]; ok {
		cfg.RetentionDays = normalizeAuditLogRetentionDays(parseAuditLogInt(value, 30))
	}
	if value, ok := values[auditLogConfigKeyAutoCleanupEnabled]; ok {
		cfg.AutoCleanupEnabled = parseAuditLogBool(value, true)
	}
	if value, ok := values[auditLogConfigKeyExcludedPathPrefixes]; ok {
		cfg.ExcludedPathPrefixes = parseAuditLogPathPrefixes(value, defaultAuditLogExcludedPathPrefixes)
	}
	cfg.CriticalRetentionDays = normalizeAuditLogRetentionDays(parseAuditLogInt(values["audit_log_critical_retention_days"], 90))
	cfg.TransportRetentionDays = normalizeAuditLogRetentionDays(parseAuditLogInt(values["audit_log_transport_retention_days"], 7))

	return cfg
}

func parseAuditLogBool(value string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off":
		return false
	default:
		return fallback
	}
}

func parseAuditLogInt(value string, fallback int) int {
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return fallback
	}
	return parsed
}

func normalizeAuditLogRetentionDays(days int) int {
	if days < 1 {
		return 30
	}
	if days > 3650 {
		return 3650
	}
	return days
}

func parseAuditLogPathPrefixes(value string, fallback []string) []string {
	raw := strings.TrimSpace(value)
	if raw == "" {
		return normalizeAuditLogPathPrefixes(fallback)
	}
	var items []string
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		items = strings.FieldsFunc(raw, func(r rune) bool {
			return r == '\n' || r == '\r' || r == ','
		})
	}
	return normalizeAuditLogPathPrefixes(items)
}

func normalizeAuditLogPathPrefixes(items []string) []string {
	seen := make(map[string]struct{})
	result := make([]string, 0, len(items))
	for _, item := range items {
		prefix := strings.TrimSpace(item)
		if prefix == "" {
			continue
		}
		prefix = "/" + strings.TrimLeft(prefix, "/")
		if _, ok := seen[prefix]; ok {
			continue
		}
		seen[prefix] = struct{}{}
		result = append(result, prefix)
	}
	return result
}

// StartAuditLogCleanup 启动操作日志清理任务。
func StartAuditLogCleanup(ctx context.Context, db *gorm.DB) {
	if db == nil {
		return
	}
	go func() {
		timer := time.NewTimer(2 * time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				runAuditLogCleanup(ctx, db)
				timer.Reset(24 * time.Hour)
			}
		}
	}()
}

func runAuditLogCleanup(ctx context.Context, db *gorm.DB) {
	cfg := loadAuditLogRuntimeConfig(db)
	if !cfg.AutoCleanupEnabled || cfg.RetentionDays < 1 || !logpolicy.DeletionEnabled(db) {
		return
	}
	buckets := logpolicy.AuditBuckets(logpolicy.AuditRetention{StandardDays: cfg.RetentionDays, CriticalDays: cfg.CriticalRetentionDays, TransportDays: cfg.TransportRetentionDays}, time.Now())
	for _, bucket := range buckets {
		cutoff := bucket.Cutoff
		deadline := time.Now().Add(20 * time.Second)
		total := int64(0)
		for batch := 0; batch < 10; batch++ {
			if !logpolicy.DeletionEnabled(db) || time.Now().After(deadline) {
				return
			}
			select {
			case <-ctx.Done():
				return
			default:
			}

			var ids []uint
			if err := db.WithContext(ctx).
				Table("sys_operation_log").
				Select("id").
				Where("created_at < ? AND "+logpolicy.AuditClassSQL+" = ?", cutoff, bucket.Class).
				Order("created_at ASC, id ASC").
				Limit(auditLogCleanupBatch).
				Pluck("id", &ids).Error; err != nil {
				appLogger.Warn("查询待清理操作日志失败", zap.Error(err))
				return
			}
			if len(ids) == 0 {
				if total > 0 {
					appLogger.Info("操作日志清理完成", zap.Int64("deleted", total), zap.Time("cutoff", cutoff))
				}
				break
			}
			res := db.WithContext(ctx).Exec("DELETE FROM sys_operation_log WHERE id IN ?", ids)
			if res.Error != nil {
				appLogger.Warn("清理操作日志失败", zap.Error(res.Error))
				return
			}
			total += res.RowsAffected
			if len(ids) < auditLogCleanupBatch {
				appLogger.Info("操作日志清理完成", zap.Int64("deleted", total), zap.Time("cutoff", cutoff))
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
}

// getUserInfo 从上下文中获取用户信息
func getUserInfo(c *gin.Context) (uint, string, string) {
	// 使用 rbac 包中定义的常量键名（与认证中间件一致）
	if userID, exists := c.Get(rbac.UserIdKey); exists {
		if uid, ok := userID.(uint); ok {
			if username, exists := c.Get(rbac.UsernameKey); exists {
				if uname, ok := username.(string); ok {
					// 尝试获取真实姓名
					realName := ""
					if realNameVal, exists := c.Get("realName"); exists {
						if rname, ok := realNameVal.(string); ok {
							realName = rname
						}
					}
					return uid, uname, realName
				}
			}
		}
	}

	// 如果没有认证信息，返回默认值
	return 0, "", ""
}

func alertChannelTestAuditID(method, path string) uint64 {
	if method != http.MethodPost {
		return 0
	}
	remainder, ok := strings.CutPrefix(path, "/api/v1/plugins/monitor/alerts/channels/")
	if !ok {
		return 0
	}
	id, ok := strings.CutSuffix(remainder, "/test")
	if !ok {
		return 0
	}
	channelID, err := strconv.ParseUint(id, 10, 32)
	if err != nil {
		return 0
	}
	return channelID
}

// getOperationInfo 根据路径和请求方法获取操作信息
func getOperationInfo(path string, method string) (module, action, description string) {
	// 根据路径前缀确定模块（按照菜单结构）
	switch {
	case alertChannelTestAuditID(method, path) > 0:
		return "监控中心", "测试", "发送告警通道测试通知"
	// 系统管理 - 用户管理
	case strings.HasPrefix(path, "/api/v1/users"):
		module = "系统管理"
		switch method {
		case "POST":
			action = "创建"
			description = "创建用户"
		case "PUT":
			action = "更新"
			description = "更新用户信息"
		case "DELETE":
			action = "删除"
			description = "删除用户"
		default:
			action = "查询"
			description = "查询用户列表"
		}
	// 系统管理 - 角色管理
	case strings.HasPrefix(path, "/api/v1/roles"):
		module = "系统管理"
		switch method {
		case "POST":
			action = "创建"
			description = "创建角色"
		case "PUT":
			action = "更新"
			description = "更新角色信息"
		case "DELETE":
			action = "删除"
			description = "删除角色"
		default:
			action = "查询"
			description = "查询角色列表"
		}
	// 系统管理 - 部门管理
	case strings.HasPrefix(path, "/api/v1/departments"):
		module = "系统管理"
		switch method {
		case "POST":
			action = "创建"
			description = "创建部门"
		case "PUT":
			action = "更新"
			description = "更新部门信息"
		case "DELETE":
			action = "删除"
			description = "删除部门"
		default:
			action = "查询"
			description = "查询部门树"
		}
	// 系统管理 - 菜单管理
	case strings.HasPrefix(path, "/api/v1/menus"):
		module = "系统管理"
		switch method {
		case "POST":
			action = "创建"
			description = "创建菜单"
		case "PUT":
			action = "更新"
			description = "更新菜单信息"
		case "DELETE":
			action = "删除"
			description = "删除菜单"
		default:
			action = "查询"
			description = "查询菜单树"
		}
	// 系统管理 - 岗位管理
	case strings.HasPrefix(path, "/api/v1/positions"):
		module = "系统管理"
		switch method {
		case "POST":
			action = "创建"
			description = "创建岗位"
		case "PUT":
			action = "更新"
			description = "更新岗位信息"
		case "DELETE":
			action = "删除"
			description = "删除岗位"
		default:
			action = "查询"
			description = "查询岗位列表"
		}
	// 个人信息
	case path == "/api/v1/profile" || strings.HasPrefix(path, "/api/v1/profile"):
		module = "个人信息"
		switch method {
		case "PUT":
			action = "更新"
			if strings.Contains(path, "/password") {
				description = "修改密码"
			} else if strings.Contains(path, "/avatar") {
				description = "更新头像"
			} else {
				description = "更新个人信息"
			}
		default:
			action = "查询"
			description = "查询个人信息"
		}
	// 操作审计
	case strings.HasPrefix(path, "/api/v1/audit"):
		module = "操作审计"
		switch {
		case strings.Contains(path, "/operation-logs"):
			description = "操作日志管理"
		case strings.Contains(path, "/login-logs"):
			description = "登录日志管理"
		case strings.Contains(path, "/data-logs"):
			description = "数据日志管理"
		default:
			description = "操作审计"
		}
		action = getActionFromMethod(method)
	// 容器管理
	case strings.HasPrefix(path, "/api/v1/plugins/kubernetes"):
		module = "容器管理"
		action = getActionFromMethod(method)
		description = getK8sOperationDescription(path, method)
	// 任务中心
	case strings.HasPrefix(path, "/api/v1/plugins/task") || strings.HasPrefix(path, "/api/v1/plugins/jobs") || strings.HasPrefix(path, "/api/v1/plugins/templates") || strings.HasPrefix(path, "/api/v1/plugins/ansible"):
		module = "任务中心"
		action = getActionFromMethod(method)
		description = getTaskOperationDescription(path, method)
	// 监控中心
	case strings.HasPrefix(path, "/api/v1/plugins/monitor"):
		module = "监控中心"
		action = getActionFromMethod(method)
		description = getMonitorOperationDescription(path, method)
	case path == "/api/v1/network-device-monitoring" || strings.HasPrefix(path, "/api/v1/network-device-monitoring/"):
		module = "网络设备监控"
		action = getActionFromMethod(method)
		description = method + " " + path
	// 资产管理
	case strings.HasPrefix(path, "/api/v1/cloud-billing"):
		module = "费用管理"
		action = getActionFromMethod(method)
		description = getCloudBillingOperationDescription(path, method)
	case strings.HasPrefix(path, "/api/v1/databases/"):
		module = "数据库管理"
		action = getActionFromMethod(method)
		description = method + " " + path
	case strings.HasPrefix(path, "/api/v1/hosts") || strings.HasPrefix(path, "/api/v1/asset") || strings.HasPrefix(path, "/api/v1/public/asset/terminal") || strings.HasPrefix(path, "/api/v1/terminal") || strings.HasPrefix(path, "/api/v1/cloud-accounts") || strings.HasPrefix(path, "/api/v1/credentials"):
		module = "资产管理"
		action = getActionFromMethod(method)
		description = getAssetOperationDescription(path, method)
	// 登录接口
	case path == "/api/v1/public/login":
		module = "系统管理"
		action = "登录"
		description = "用户登录"
	default:
		module = "系统"
		action = method
		description = method + " " + path
	}

	return module, action, description
}

// getActionFromMethod 根据请求方法获取操作类型
func getActionFromMethod(method string) string {
	switch method {
	case "GET":
		return "查询"
	case "POST":
		return "创建"
	case "PUT", "PATCH":
		return "更新"
	case "DELETE":
		return "删除"
	default:
		return method
	}
}

// getK8sOperationDescription 获取K8s操作描述
func getK8sOperationDescription(path string, method string) string {
	if strings.Contains(path, "/clusters") {
		return "集群管理操作"
	}
	if strings.Contains(path, "/deployments") || strings.Contains(path, "/workloads") {
		return "工作负载操作"
	}
	if strings.Contains(path, "/pods") {
		return "Pod管理操作"
	}
	if strings.Contains(path, "/services") {
		return "服务管理操作"
	}
	if strings.Contains(path, "/ingresses") {
		return "Ingress管理操作"
	}
	if strings.Contains(path, "/configmaps") || strings.Contains(path, "/secrets") {
		return "配置管理操作"
	}
	if strings.Contains(path, "/pv") || strings.Contains(path, "/pvc") || strings.Contains(path, "/storage") {
		return "存储管理操作"
	}
	if strings.Contains(path, "/namespaces") {
		return "命名空间管理"
	}
	if strings.Contains(path, "/nodes") {
		return "节点管理"
	}
	if strings.Contains(path, "/terminal") {
		return "终端操作"
	}
	if strings.Contains(path, "/files") {
		return "文件操作"
	}
	if strings.Contains(path, "/network") {
		return "网络管理操作"
	}
	if strings.Contains(path, "/access") {
		return "访问控制管理"
	}
	return "容器管理操作"
}

// getMonitorOperationDescription 获取监控中心操作描述
func getMonitorOperationDescription(path string, method string) string {
	if strings.Contains(path, "/domains") {
		return "域名监控操作"
	}
	return "监控中心操作"
}

// getTaskOperationDescription 获取任务操作描述
func getTaskOperationDescription(path string, method string) string {
	if strings.Contains(path, "/ansible") {
		return "Ansible任务操作"
	}
	if strings.Contains(path, "/jobs") {
		return "任务管理操作"
	}
	return "任务中心操作"
}

// getAssetOperationDescription 获取资产操作描述
func getAssetOperationDescription(path string, method string) string {
	if strings.Contains(path, "/hosts") {
		return "主机管理操作"
	}
	if strings.Contains(path, "/terminal") {
		return "终端操作"
	}
	if strings.Contains(path, "/asset") {
		return "资产管理操作"
	}
	return "资产管理操作"
}

func getCloudBillingOperationDescription(path string, method string) string {
	switch {
	case strings.Contains(path, "/amap-sources/") && strings.HasSuffix(path, "/probe"):
		return "高德账单字段探测"
	case strings.HasSuffix(path, "/amap-sources/sync"):
		return "高德费用账单同步"
	case strings.Contains(path, "/amap-sources"):
		return "高德费用数据源配置"
	case strings.Contains(path, "/aliyun-oss-sources"):
		return "阿里云 OSS 账单来源配置"
	case strings.Contains(path, "/aliyun-oss-imports"):
		return "阿里云 OSS 账单详单导入"
	case strings.Contains(path, "/aliyun-details"):
		return "阿里云账单详单校验"
	case strings.Contains(path, "/aliyun-bill-dates"):
		return "阿里云账单日补全"
	case strings.HasSuffix(path, "/sync"):
		return "费用账单同步"
	case strings.Contains(path, "/sync-jobs"):
		return "费用同步记录查询"
	default:
		return "费用账单查询"
	}
}

// getRequestParams 获取请求参数
func getRequestParams(c *gin.Context, bodyBytes []byte) string {
	if id := alertChannelTestAuditID(c.Request.Method, c.Request.URL.Path); id > 0 {
		return fmt.Sprintf(`{"channelId":%d}`, id)
	}
	if metadata, ok := c.Get(fileTransferAuditKey); ok {
		if encoded, ok := metadata.(string); ok {
			return encoded
		}
	}
	// 对于GET请求，记录查询参数
	if c.Request.Method == "GET" {
		return sanitizeAuditQuery(c.Request.URL.Query()).Encode()
	}
	if isAuditFileTransferRequest(c.Request) {
		return getFileTransferAuditParams(c.Request)
	}

	if isKubernetesWriteAudit(c.Request) {
		return `{"bodyRedacted":true,"reason":"kubernetes-sensitive-payload"}`
	}
	if strings.Contains(c.Request.URL.Path, "/availability") {
		return `{"bodyRedacted":true,"reason":"monitor-request-configuration"}`
	}
	path := c.Request.URL.Path
	if strings.HasPrefix(path, "/api/v1/mfa/") || strings.HasPrefix(path, "/api/v1/public/auth/mfa/") {
		return `{"bodyRedacted":true,"reason":"mfa-authentication"}`
	}
	if path == "/api/v1/plugins/monitor/alerts/channels" ||
		strings.HasPrefix(path, "/api/v1/plugins/monitor/alerts/channels/") ||
		strings.HasPrefix(path, "/api/v1/plugins/monitor/alerts/receiver-channels/") {
		return `{"bodyRedacted":true,"reason":"monitor-alert-channel-configuration"}`
	}

	// 对于POST/PUT/DELETE请求，记录请求体（但过滤敏感信息）
	if len(bodyBytes) > 0 {
		var params map[string]interface{}
		if err := json.Unmarshal(bodyBytes, &params); err == nil {
			// 过滤敏感字段
			filterSensitiveFields(params)
			if filtered, err := json.Marshal(params); err == nil {
				return string(filtered)
			}
		}
		return redact.MaskSensitive(string(bodyBytes))
	}

	return ""
}

type auditFileMetadata struct {
	Field       string `json:"field"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	ContentType string `json:"contentType,omitempty"`
}

type auditFileTransferMetadata struct {
	ContentType   string                 `json:"contentType,omitempty"`
	ContentLength int64                  `json:"contentLength,omitempty"`
	Fields        map[string]interface{} `json:"fields,omitempty"`
	Files         []auditFileMetadata    `json:"files,omitempty"`
}

// getFileTransferAuditParams deliberately reads only metadata already parsed
// by the downstream handler. It must never open a multipart.FileHeader or read
// request body bytes.
func getFileTransferAuditParams(req *http.Request) string {
	if req == nil {
		return ""
	}
	metadata := auditFileTransferMetadata{
		ContentType:   sanitizeAuditMetadataText(req.Header.Get("Content-Type"), 256),
		ContentLength: req.ContentLength,
	}

	if form := req.MultipartForm; form != nil {
		if len(form.Value) > 0 {
			fields := make(map[string]interface{}, len(form.Value))
			for key, values := range form.Value {
				copied := make([]interface{}, 0, len(values))
				for _, value := range values {
					copied = append(copied, sanitizeAuditMetadataText(value, 1024))
				}
				fields[key] = copied
			}
			filterSensitiveFields(fields)
			metadata.Fields = fields
		}

		fileFields := make([]string, 0, len(form.File))
		for field := range form.File {
			fileFields = append(fileFields, field)
		}
		sort.Strings(fileFields)
		for _, field := range fileFields {
			for _, header := range form.File[field] {
				if header == nil {
					continue
				}
				metadata.Files = append(metadata.Files, auditFileMetadata{
					Field:       sanitizeAuditMetadataText(field, 128),
					Name:        sanitizeAuditMetadataText(header.Filename, 255),
					Size:        header.Size,
					ContentType: sanitizeAuditMetadataText(header.Header.Get("Content-Type"), 128),
				})
			}
		}
	}

	encoded, err := json.Marshal(metadata)
	if err != nil {
		return ""
	}
	return string(encoded)
}

func sanitizeAuditMetadataText(value string, maxLength int) string {
	value = strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ", "\x00", "").Replace(value))
	if maxLength > 0 && len(value) > maxLength {
		value = value[:maxLength]
	}
	return redact.MaskSensitive(value)
}

func sanitizeAuditQuery(values url.Values) url.Values {
	sanitized := make(url.Values, len(values))
	for key, items := range values {
		copied := make([]string, len(items))
		for i, item := range items {
			if isSensitiveAuditField(key) {
				copied[i] = "******"
			} else {
				copied[i] = redact.MaskSensitive(item)
			}
		}
		sanitized[key] = copied
	}
	return sanitized
}

// filterSensitiveFields 过滤敏感字段
func filterSensitiveFields(params map[string]interface{}) {
	if params["kind"] == "Secret" {
		for key := range params {
			if key != "kind" && key != "apiVersion" {
				params[key] = "******"
			}
		}
		return
	}
	for key, value := range params {
		if isSensitiveAuditField(key) {
			params[key] = "******"
			continue
		}
		params[key] = filterSensitiveAuditValue(value)
	}
}

func filterSensitiveAuditValue(value interface{}) interface{} {
	switch v := value.(type) {
	case string:
		return redact.MaskSensitive(v)
	case map[string]interface{}:
		filterSensitiveFields(v)
		return v
	case []interface{}:
		for i := range v {
			v[i] = filterSensitiveAuditValue(v[i])
		}
		return v
	default:
		return value
	}
}

func isSensitiveAuditField(field string) bool {
	normalized := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(field), "_", ""), "-", ""))
	if normalized == "" {
		return false
	}
	sensitiveParts := []string{
		"password",
		"passwd",
		"pwd",
		"token",
		"secret",
		"apikey",
		"accesskey",
		"secretkey",
		"authorization",
		"cookie",
		"privatekey",
		"passphrase",
		"ticket",
	}
	for _, part := range sensitiveParts {
		if strings.Contains(normalized, part) {
			return true
		}
	}
	return false
}

// responseWriter 响应写入器包装器，用于捕获状态码
type responseWriter struct {
	gin.ResponseWriter
	status         int
	captureResult  bool
	responsePrefix []byte
}

// Unwrap lets net/http enforce write deadlines on long-lived event streams.
func (w *responseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *responseWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// Write implements the io.Writer interface
func (w *responseWriter) Write(data []byte) (int, error) {
	w.capturePrefix(data)
	return w.ResponseWriter.Write(data)
}

// WriteString implements the gin.ResponseWriter interface
func (w *responseWriter) WriteString(str string) (int, error) {
	if w.captureResult && len(w.responsePrefix) < 512 {
		w.capturePrefix([]byte(str[:min(len(str), 512-len(w.responsePrefix))]))
	}
	return w.ResponseWriter.WriteString(str)
}

// ErrorCode responses in this project can carry an error code in HTTP 200.
// Inspect only bounded envelope metadata, never retain the response payload.
func (w *responseWriter) capturePrefix(data []byte) {
	if w.captureResult && len(w.responsePrefix) < 512 {
		n := min(len(data), 512-len(w.responsePrefix))
		w.responsePrefix = append(w.responsePrefix, data[:n]...)
	}
}
func (w *responseWriter) businessFailure() (int, bool) {
	if !w.captureResult {
		return 0, false
	}
	decoder := json.NewDecoder(bytes.NewReader(w.responsePrefix))
	first, err := decoder.Token()
	if err != nil || first != json.Delim('{') {
		return 0, false
	}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return 0, false
		}
		if key == "code" {
			var code int
			if err := decoder.Decode(&code); err != nil {
				return 0, false
			}
			return code, code != 0 && (code < 200 || code >= 300)
		}
		var ignored json.RawMessage
		if err := decoder.Decode(&ignored); err != nil {
			return 0, false
		}
	}
	return 0, false
}
