package server

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
)

// CollectSourceLogsNow triggers a manual collect for one source.
func (h *Handler) CollectSourceLogsNow(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermCollectRun) {
		return
	}
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}

	source, err := h.repo.GetSourceByID(uint(id))
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}

	if !h.requireSourceAccess(c, source) {
		return
	}

	var collected int
	switch source.Type {
	case model.SourceTypeHost:
		collected, err = h.collectHostLogs(source, collectTriggerManual)
	case model.SourceTypeK8sIngress:
		collected, err = h.collectK8sIngressLogs(source, collectTriggerManual)
	default:
		response.ErrorCode(c, http.StatusBadRequest, "不支持的数据源类型")
		return
	}
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, err.Error())
		return
	}
	response.Success(c, gin.H{
		"sourceId":      source.ID,
		"logsCollected": collected,
	})
}

// GetSourceHealth returns the latest collect health for one source.
func (h *Handler) GetSourceHealth(c *gin.Context) {
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}

	source, err := h.repo.GetSourceByID(uint(id))
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}
	if !h.requireSourceReadAccess(c, source) {
		return
	}

	health := h.buildSourceHealthSnapshot(source)
	response.Success(c, health)
}

// ListCollectTasks returns collect batch records for the task page.
func (h *Handler) ListCollectTasks(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}

	query := h.db.Model(&model.NginxCollectBatch{})
	if allowedIDs, isAdmin, err := h.accessibleSourceIDs(c); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "校验数据源权限失败")
		return
	} else if !isAdmin {
		if len(allowedIDs) == 0 {
			response.Success(c, gin.H{"list": []gin.H{}, "total": 0, "page": page, "pageSize": pageSize})
			return
		}
		query = query.Where("source_id IN ?", allowedIDs)
	}
	if sourceID := c.Query("sourceId"); sourceID != "" {
		query = query.Where("source_id = ?", sourceID)
	}
	if status := c.Query("status"); status != "" {
		query = query.Where("status = ?", status)
	}
	if triggerType := c.Query("triggerType"); triggerType != "" {
		query = query.Where("trigger_type = ?", triggerType)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取采集任务数量失败")
		return
	}

	var batches []model.NginxCollectBatch
	if err := query.Order("started_at DESC, id DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&batches).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取采集任务失败")
		return
	}

	sourceNames := h.loadSourceNames(batches)
	list := make([]gin.H, 0, len(batches))
	for _, batch := range batches {
		list = append(list, collectTaskPayload(batch, sourceNames[batch.SourceID]))
	}

	response.Success(c, gin.H{
		"list":     list,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
	})
}

// GetCollectTask returns one collect batch with source name.
func (h *Handler) GetCollectTask(c *gin.Context) {
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}

	var batch model.NginxCollectBatch
	if err := h.db.First(&batch, id).Error; err != nil {
		response.ErrorCode(c, http.StatusNotFound, "采集任务不存在")
		return
	}

	sourceName := ""
	if source, err := h.repo.GetSourceByID(batch.SourceID); err == nil {
		sourceName = source.Name
	}
	response.Success(c, collectTaskPayload(batch, sourceName))
}

// RetryCollectTask retries a task by collecting its source again.
func (h *Handler) RetryCollectTask(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermCollectRun) {
		return
	}
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}

	var batch model.NginxCollectBatch
	if err := h.db.First(&batch, id).Error; err != nil {
		response.ErrorCode(c, http.StatusNotFound, "采集任务不存在")
		return
	}

	source, err := h.repo.GetSourceByID(batch.SourceID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}
	if !h.requireSourceAccess(c, source) {
		return
	}

	var collected int
	switch source.Type {
	case model.SourceTypeHost:
		collected, err = h.collectHostLogs(source, collectTriggerManual)
	case model.SourceTypeK8sIngress:
		collected, err = h.collectK8sIngressLogs(source, collectTriggerManual)
	default:
		response.ErrorCode(c, http.StatusBadRequest, "不支持的数据源类型")
		return
	}
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, err.Error())
		return
	}
	response.Success(c, gin.H{"sourceId": source.ID, "logsCollected": collected})
}

// CancelCollectTask keeps the API contract explicit; current host collection is synchronous.
func (h *Handler) CancelCollectTask(c *gin.Context) {
	response.ErrorCode(c, http.StatusBadRequest, "当前采集任务暂不支持取消")
}

type parserTestRequest struct {
	SourceID         uint   `json:"sourceId"`
	LogFormat        string `json:"logFormat"`
	FormatText       string `json:"formatText"`
	JSONMapping      string `json:"jsonMapping"`
	VisitorKeyHeader string `json:"visitorKeyHeader"`
	VisitorKeyCookie string `json:"visitorKeyCookie"`
	Line             string `json:"line"`
}

// TestParser parses one sample log line and returns field mapping details.
func (h *Handler) TestParser(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermParserManage) {
		return
	}
	var req parserTestRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if req.Line == "" {
		response.ErrorCode(c, http.StatusBadRequest, "请填写示例日志")
		return
	}

	logFormat := req.LogFormat
	if req.SourceID > 0 {
		source, err := h.repo.GetSourceByID(req.SourceID)
		if err != nil {
			response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
			return
		}
		if !h.requireSourceAccess(c, source) {
			return
		}
		if logFormat == "" {
			logFormat = source.LogFormat
		}
	}
	if logFormat == "" || logFormat == "main" {
		logFormat = "combined"
	}

	runtimeConfig := strings.TrimSpace(req.FormatText)
	if logFormat == "json" {
		runtimeConfig = strings.TrimSpace(req.JSONMapping)
	}
	testSource := &model.NginxSource{
		ID:               req.SourceID,
		LogFormat:        logFormat,
		LogFormatConfig:  runtimeConfig,
		VisitorKeyHeader: strings.TrimSpace(req.VisitorKeyHeader),
		VisitorKeyCookie: strings.TrimSpace(req.VisitorKeyCookie),
	}
	if req.SourceID > 0 && req.FormatText == "" && req.JSONMapping == "" {
		if source, err := h.repo.GetSourceByID(req.SourceID); err == nil {
			testSource = source
			if logFormat != "" {
				testSource.LogFormat = logFormat
			}
		}
	}

	entry, err := parseNginxLogLineForSource(req.Line, testSource)
	if err != nil {
		response.Success(c, gin.H{
			"success":   false,
			"logFormat": logFormat,
			"error":     err.Error(),
		})
		return
	}

	ua := h.uaParser.Parse(entry.HTTPUserAgent)
	classification := classifyRequestLine(entry.Method, entry.URI, entry.Protocol, entry.Status, ua)
	response.Success(c, gin.H{
		"success":   true,
		"logFormat": logFormat,
		"fields": gin.H{
			"accessTime":      entry.Timestamp.Format(time.RFC3339),
			"remoteAddr":      entry.RemoteAddr,
			"remoteUser":      entry.RemoteUser,
			"request":         entry.Request,
			"method":          entry.Method,
			"uri":             entry.URI,
			"protocol":        entry.Protocol,
			"status":          entry.Status,
			"bodyBytesSent":   entry.BodyBytesSent,
			"httpReferer":     entry.HTTPReferer,
			"httpUserAgent":   entry.HTTPUserAgent,
			"requestTime":     entry.RequestTime,
			"host":            entry.Host,
			"visitorKeyValue": entry.VisitorKeyValue,
			"ingressName":     entry.IngressName,
			"serviceName":     entry.ServiceName,
			"podName":         entry.PodName,
		},
		"classification": gin.H{
			"requestType":   classification.RequestType,
			"isStaticAsset": classification.IsStaticAsset,
			"isApiRequest":  classification.IsAPIRequest,
			"isHealthCheck": classification.IsHealthCheck,
			"isBot":         classification.IsBot,
			"botName":       classification.BotName,
		},
		"userAgent": gin.H{
			"browser":        ua.Browser,
			"browserVersion": ua.BrowserVersion,
			"os":             ua.OS,
			"osVersion":      ua.OSVersion,
			"deviceType":     ua.DeviceType,
			"isBot":          ua.IsBot,
		},
	})
}

func parseUintPath(c *gin.Context, name string) (uint64, bool) {
	id, err := strconv.ParseUint(c.Param(name), 10, 32)
	if err != nil || id == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的ID")
		return 0, false
	}
	return id, true
}

func (h *Handler) buildSourceHealthSnapshot(source *model.NginxSource) gin.H {
	now := time.Now()
	var health model.NginxSourceHealth
	hasHealth := h.db.Where("source_id = ?", source.ID).First(&health).Error == nil
	if !hasHealth {
		health = model.NginxSourceHealth{
			SourceID:         source.ID,
			Status:           sourceHealthHealthy,
			LastCollectAt:    source.LastCollectAt,
			LastBytesRead:    0,
			LastLineInserted: source.LastCollectLogs,
			CurrentOffset:    source.LastFileOffset,
			CurrentInode:     source.LastFileInode,
			LogFileSize:      source.LastFileSize,
			LastError:        source.LastError,
		}
	}

	locked := false
	var lock model.NginxCollectLock
	if err := h.db.Where("source_id = ? AND expires_at > ?", source.ID, now).First(&lock).Error; err == nil {
		locked = true
	}

	effectiveStatus := health.Status
	if source.Status == 0 {
		effectiveStatus = "disabled"
	} else if locked {
		effectiveStatus = "running"
	} else if health.LastCollectAt == nil {
		effectiveStatus = "stale"
	} else {
		delay := int64(now.Sub(*health.LastCollectAt).Seconds())
		interval := source.CollectInterval
		if interval <= 0 {
			interval = 60
		}
		if health.Status == sourceHealthFailed || health.ConsecutiveFailures > 0 {
			effectiveStatus = sourceHealthFailed
		} else if delay > int64(interval*2) {
			effectiveStatus = "stale"
		} else if health.ParseFailureRate > 0.05 || health.LastError != "" {
			effectiveStatus = sourceHealthWarning
		} else {
			effectiveStatus = sourceHealthHealthy
		}
		health.CollectDelaySeconds = delay
	}

	var nextCollectAt *time.Time
	if source.LastCollectAt != nil && source.Status == 1 {
		interval := source.CollectInterval
		if interval <= 0 {
			interval = 60
		}
		next := source.LastCollectAt.Add(time.Duration(interval) * time.Second)
		nextCollectAt = &next
	}

	var lastBatch *model.NginxCollectBatch
	var batch model.NginxCollectBatch
	if err := h.db.Where("source_id = ?", source.ID).Order("started_at DESC, id DESC").First(&batch).Error; err == nil {
		lastBatch = &batch
	}

	payload := gin.H{
		"sourceId":            source.ID,
		"sourceName":          source.Name,
		"status":              effectiveStatus,
		"storedStatus":        health.Status,
		"isLocked":            locked,
		"collectInterval":     source.CollectInterval,
		"nextCollectAt":       nextCollectAt,
		"lastBatchId":         health.LastBatchID,
		"lastCollectAt":       health.LastCollectAt,
		"lastSuccessAt":       health.LastSuccessAt,
		"lastFailureAt":       health.LastFailureAt,
		"consecutiveFailures": health.ConsecutiveFailures,
		"lastBytesRead":       health.LastBytesRead,
		"lastLineTotal":       health.LastLineTotal,
		"lastLineParsed":      health.LastLineParsed,
		"lastLineInserted":    health.LastLineInserted,
		"lastLineDuplicate":   health.LastLineDuplicate,
		"lastLineFailed":      health.LastLineFailed,
		"currentOffset":       health.CurrentOffset,
		"currentInode":        health.CurrentInode,
		"logFileSize":         health.LogFileSize,
		"collectDelaySeconds": health.CollectDelaySeconds,
		"parseFailureRate":    health.ParseFailureRate,
		"lastError":           health.LastError,
	}
	if locked {
		payload["lockOwner"] = lock.LockOwner
		payload["lockExpiresAt"] = lock.ExpiresAt
	}
	if lastBatch != nil {
		payload["lastBatch"] = collectTaskPayload(*lastBatch, source.Name)
	}
	payload["checkpoints"] = h.loadSourceCheckpointPayloads(source.ID)
	return payload
}

func (h *Handler) loadSourceCheckpointPayloads(sourceID uint) []gin.H {
	var checkpoints []model.NginxCollectCheckpoint
	if err := h.db.Where("source_id = ?", sourceID).
		Order("updated_at DESC, id DESC").
		Limit(20).
		Find(&checkpoints).Error; err != nil {
		return []gin.H{}
	}
	items := make([]gin.H, 0, len(checkpoints))
	for _, checkpoint := range checkpoints {
		items = append(items, gin.H{
			"id":             checkpoint.ID,
			"sourceId":       checkpoint.SourceID,
			"sourceIdentity": checkpoint.SourceIdentity,
			"filePath":       checkpoint.FilePath,
			"fileInode":      checkpoint.FileInode,
			"fileSize":       checkpoint.FileSize,
			"lastOffset":     checkpoint.LastOffset,
			"lastLineHash":   checkpoint.LastLineHash,
			"lastCollectAt":  checkpoint.LastCollectAt,
			"updatedAt":      checkpoint.UpdatedAt,
		})
	}
	return items
}

func (h *Handler) loadSourceNames(batches []model.NginxCollectBatch) map[uint]string {
	sourceIDs := make([]uint, 0, len(batches))
	seen := make(map[uint]struct{}, len(batches))
	for _, batch := range batches {
		if _, ok := seen[batch.SourceID]; ok {
			continue
		}
		seen[batch.SourceID] = struct{}{}
		sourceIDs = append(sourceIDs, batch.SourceID)
	}

	var sources []model.NginxSource
	if len(sourceIDs) > 0 {
		h.db.Where("id IN ?", sourceIDs).Find(&sources)
	}
	names := make(map[uint]string, len(sources))
	for _, source := range sources {
		names[source.ID] = source.Name
	}
	return names
}

func collectTaskPayload(batch model.NginxCollectBatch, sourceName string) gin.H {
	durationSeconds := int64(0)
	if batch.FinishedAt != nil {
		durationSeconds = int64(batch.FinishedAt.Sub(batch.StartedAt).Seconds())
	} else if !batch.StartedAt.IsZero() {
		durationSeconds = int64(time.Since(batch.StartedAt).Seconds())
	}
	progress := 0.0
	if batch.LineTotal > 0 {
		progress = float64(batch.LineParsed+batch.LineFailed) / float64(batch.LineTotal) * 100
		if progress > 100 {
			progress = 100
		}
	}
	return gin.H{
		"id":              batch.ID,
		"sourceId":        batch.SourceID,
		"sourceName":      sourceName,
		"triggerType":     batch.TriggerType,
		"status":          batch.Status,
		"progress":        progress,
		"filePath":        batch.FilePath,
		"fileInode":       batch.FileInode,
		"fileSize":        batch.FileSize,
		"offsetStart":     batch.OffsetStart,
		"offsetEnd":       batch.OffsetEnd,
		"bytesRead":       batch.BytesRead,
		"lineTotal":       batch.LineTotal,
		"lineParsed":      batch.LineParsed,
		"lineInserted":    batch.LineInserted,
		"lineDuplicate":   batch.LineDuplicate,
		"lineFailed":      batch.LineFailed,
		"errorMessage":    batch.ErrorMessage,
		"startedAt":       batch.StartedAt,
		"finishedAt":      batch.FinishedAt,
		"durationSeconds": durationSeconds,
	}
}
