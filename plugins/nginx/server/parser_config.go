package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"gorm.io/gorm"
)

type parserConfigRequest struct {
	SourceID    uint   `json:"sourceId"`
	Name        string `json:"name"`
	ParserType  string `json:"parserType"`
	FormatText  string `json:"formatText"`
	JSONMapping string `json:"jsonMapping"`
	TestLine    string `json:"testLine"`
	Enabled     bool   `json:"enabled"`
}

func (h *Handler) ListParserConfigs(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}

	query := h.db.Model(&model.NginxParserConfig{})
	if allowedIDs, isAdmin, err := h.accessibleSourceIDs(c); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "校验数据源权限失败")
		return
	} else if !isAdmin {
		if len(allowedIDs) == 0 {
			response.Success(c, gin.H{"list": []model.NginxParserConfig{}, "total": 0, "page": page, "pageSize": pageSize})
			return
		}
		query = query.Where("source_id IN ?", allowedIDs)
	}
	if sourceID := c.Query("sourceId"); sourceID != "" {
		query = query.Where("source_id = ?", sourceID)
	}
	if enabled := c.Query("enabled"); enabled != "" {
		query = query.Where("enabled = ?", enabled == "true" || enabled == "1")
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取解析规则数量失败")
		return
	}

	var configs []model.NginxParserConfig
	if err := query.Order("source_id ASC, version DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&configs).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取解析规则失败")
		return
	}
	response.Success(c, gin.H{"list": configs, "total": total, "page": page, "pageSize": pageSize})
}

func (h *Handler) CreateParserConfig(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermParserManage) {
		return
	}
	var req parserConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	config, err := h.buildParserConfigFromRequest(req, 0, rbac.GetUserID(c))
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	source, err := h.repo.GetSourceByID(config.SourceID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}
	if !h.requireSourceAccess(c, source) {
		return
	}
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if req.Enabled {
			if err := tx.Model(&model.NginxParserConfig{}).Where("source_id = ?", config.SourceID).Update("enabled", false).Error; err != nil {
				return err
			}
		}
		if err := tx.Create(config).Error; err != nil {
			return err
		}
		if req.Enabled {
			return enableParserConfigTx(tx, config)
		}
		return nil
	}); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "创建解析规则失败: "+err.Error())
		return
	}
	response.Success(c, config)
}

func (h *Handler) UpdateParserConfig(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermParserManage) {
		return
	}
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}
	var existing model.NginxParserConfig
	if err := h.db.First(&existing, id).Error; err != nil {
		response.ErrorCode(c, http.StatusNotFound, "解析规则不存在")
		return
	}
	source, err := h.repo.GetSourceByID(existing.SourceID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}
	if !h.requireSourceAccess(c, source) {
		return
	}

	var req parserConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	req.SourceID = existing.SourceID
	config, err := h.buildParserConfigFromRequest(req, existing.ID, existing.CreatedBy)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	config.Version = existing.Version
	config.CreatedAt = existing.CreatedAt

	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if req.Enabled {
			if err := tx.Model(&model.NginxParserConfig{}).Where("source_id = ? AND id <> ?", config.SourceID, config.ID).Update("enabled", false).Error; err != nil {
				return err
			}
		}
		if err := tx.Save(config).Error; err != nil {
			return err
		}
		if req.Enabled {
			return enableParserConfigTx(tx, config)
		}
		return nil
	}); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "更新解析规则失败: "+err.Error())
		return
	}
	response.Success(c, config)
}

func (h *Handler) TestParserConfig(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermParserManage) {
		return
	}
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}
	var config model.NginxParserConfig
	if err := h.db.First(&config, id).Error; err != nil {
		response.ErrorCode(c, http.StatusNotFound, "解析规则不存在")
		return
	}
	if config.SourceID > 0 {
		source, err := h.repo.GetSourceByID(config.SourceID)
		if err != nil {
			response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
			return
		}
		if !h.requireSourceAccess(c, source) {
			return
		}
	}
	line := strings.TrimSpace(config.TestLine)
	if line == "" {
		var req parserTestRequest
		_ = c.ShouldBindJSON(&req)
		line = strings.TrimSpace(req.Line)
	}
	if line == "" {
		response.ErrorCode(c, http.StatusBadRequest, "请填写示例日志")
		return
	}
	result := h.testParserConfigLine(&config, line)
	now := time.Now()
	updates := map[string]interface{}{
		"test_line":    line,
		"test_status":  "success",
		"test_error":   "",
		"last_test_at": now,
	}
	if okVal, _ := result["success"].(bool); !okVal {
		updates["test_status"] = "failed"
		updates["test_error"] = fmt.Sprint(result["error"])
	}
	_ = h.db.Model(&model.NginxParserConfig{}).Where("id = ?", config.ID).Updates(updates).Error
	response.Success(c, result)
}

func (h *Handler) EnableParserConfig(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermParserManage) {
		return
	}
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}
	var config model.NginxParserConfig
	if err := h.db.First(&config, id).Error; err != nil {
		response.ErrorCode(c, http.StatusNotFound, "解析规则不存在")
		return
	}
	source, err := h.repo.GetSourceByID(config.SourceID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}
	if !h.requireSourceAccess(c, source) {
		return
	}
	if config.TestStatus != "success" {
		response.ErrorCode(c, http.StatusBadRequest, "解析规则启用前必须测试成功")
		return
	}
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.NginxParserConfig{}).Where("source_id = ?", config.SourceID).Update("enabled", false).Error; err != nil {
			return err
		}
		config.Enabled = true
		if err := tx.Save(&config).Error; err != nil {
			return err
		}
		return enableParserConfigTx(tx, &config)
	}); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "启用解析规则失败: "+err.Error())
		return
	}
	response.Success(c, config)
}

func (h *Handler) buildParserConfigFromRequest(req parserConfigRequest, id uint, createdBy uint) (*model.NginxParserConfig, error) {
	if req.SourceID == 0 {
		return nil, fmt.Errorf("请指定数据源")
	}
	if _, err := h.repo.GetSourceByID(req.SourceID); err != nil {
		return nil, fmt.Errorf("数据源不存在")
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		req.Name = "解析规则"
	}
	parserType := strings.ToLower(strings.TrimSpace(req.ParserType))
	if parserType == "" {
		parserType = "combined"
	}
	if parserType != "combined" && parserType != "json" && parserType != "custom" {
		return nil, fmt.Errorf("不支持的解析类型: %s", parserType)
	}
	if parserType == "json" && strings.TrimSpace(req.JSONMapping) != "" {
		if err := validateParserJSONMapping(req.JSONMapping); err != nil {
			return nil, err
		}
	}
	version := 1
	if id == 0 {
		var maxVersion int
		h.db.Model(&model.NginxParserConfig{}).Where("source_id = ?", req.SourceID).Select("COALESCE(MAX(version), 0)").Scan(&maxVersion)
		version = maxVersion + 1
	}
	return &model.NginxParserConfig{
		ID:          id,
		SourceID:    req.SourceID,
		Name:        truncateString(req.Name, 100),
		ParserType:  parserType,
		FormatText:  strings.TrimSpace(req.FormatText),
		JSONMapping: strings.TrimSpace(req.JSONMapping),
		Version:     version,
		Enabled:     req.Enabled,
		TestLine:    strings.TrimSpace(req.TestLine),
		CreatedBy:   createdBy,
	}, nil
}

func (h *Handler) testParserConfigLine(config *model.NginxParserConfig, line string) gin.H {
	source := &model.NginxSource{
		ID:              config.SourceID,
		LogFormat:       config.ParserType,
		LogFormatConfig: parserConfigRuntimeText(config),
	}
	entry, err := parseNginxLogLineForSource(line, source)
	if err != nil {
		return gin.H{"success": false, "error": err.Error()}
	}
	ua := h.uaParser.Parse(entry.HTTPUserAgent)
	classification := classifyRequestLine(entry.Method, entry.URI, entry.Protocol, entry.Status, ua)
	return gin.H{
		"success": true,
		"fields": gin.H{
			"accessTime":        entry.Timestamp.Format(time.RFC3339),
			"remoteAddr":        entry.RemoteAddr,
			"request":           entry.Request,
			"method":            entry.Method,
			"uri":               entry.URI,
			"protocol":          entry.Protocol,
			"status":            entry.Status,
			"bodyBytesSent":     entry.BodyBytesSent,
			"httpReferer":       entry.HTTPReferer,
			"httpUserAgent":     entry.HTTPUserAgent,
			"requestTime":       entry.RequestTime,
			"upstreamTime":      entry.UpstreamTime,
			"host":              entry.Host,
			"httpXForwardedFor": entry.XForwardedFor,
			"visitorKeyValue":   entry.VisitorKeyValue,
			"ingressName":       entry.IngressName,
			"serviceName":       entry.ServiceName,
			"podName":           entry.PodName,
		},
		"classification": gin.H{
			"requestType":   classification.RequestType,
			"isStaticAsset": classification.IsStaticAsset,
			"isApiRequest":  classification.IsAPIRequest,
			"isHealthCheck": classification.IsHealthCheck,
			"isBot":         classification.IsBot,
			"botName":       classification.BotName,
		},
	}
}

func enableParserConfigTx(tx *gorm.DB, config *model.NginxParserConfig) error {
	return tx.Model(&model.NginxSource{}).Where("id = ?", config.SourceID).Updates(map[string]interface{}{
		"log_format":        config.ParserType,
		"log_format_config": parserConfigRuntimeText(config),
		"parser_config_id":  config.ID,
	}).Error
}

func parserConfigRuntimeText(config *model.NginxParserConfig) string {
	if config == nil {
		return ""
	}
	if strings.TrimSpace(config.ParserType) == "json" {
		return strings.TrimSpace(config.JSONMapping)
	}
	return strings.TrimSpace(config.FormatText)
}

func validateParserJSONMapping(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var mapping map[string]string
	if err := json.Unmarshal([]byte(raw), &mapping); err != nil {
		return fmt.Errorf("JSON mapping 必须是对象格式: %w", err)
	}
	if len(mapping) == 0 {
		return fmt.Errorf("JSON mapping 不能为空对象")
	}
	for key, value := range mapping {
		if strings.TrimSpace(key) == "" || strings.TrimSpace(value) == "" {
			return fmt.Errorf("JSON mapping 不能包含空字段")
		}
	}
	return nil
}
