package server

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	parseFailureStatusOpen     = "open"
	parseFailureStatusResolved = "resolved"
	collectTriggerParseReplay  = "parse_replay"
	maxStoredParseFailureLines = 200
	maxAutomaticSamplesPerDay  = 2000
)

func (h *Handler) ListParseFailureSamples(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermParserManage) {
		return
	}

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}

	query := h.db.Model(&model.NginxParseFailureSample{})
	if allowedIDs, isAdmin, err := h.accessibleSourceIDs(c); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "校验数据源权限失败")
		return
	} else if !isAdmin {
		if len(allowedIDs) == 0 {
			response.Success(c, gin.H{"list": []model.NginxParseFailureSample{}, "total": 0, "page": page, "pageSize": pageSize})
			return
		}
		query = query.Where("source_id IN ?", allowedIDs)
	}
	if sourceID := c.Query("sourceId"); sourceID != "" {
		query = query.Where("source_id = ?", sourceID)
	}
	if batchID := c.Query("collectBatchId"); batchID != "" {
		query = query.Where("collect_batch_id = ?", batchID)
	}
	if status := c.Query("status"); status != "" {
		query = query.Where("status = ?", status)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取解析失败样例数量失败")
		return
	}
	var samples []model.NginxParseFailureSample
	if err := query.Order("created_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&samples).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取解析失败样例失败")
		return
	}
	response.Success(c, gin.H{"list": samples, "total": total, "page": page, "pageSize": pageSize})
}

func (h *Handler) RetryParseFailureSample(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermParserManage) {
		return
	}
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}
	var sample model.NginxParseFailureSample
	if err := h.db.First(&sample, id).Error; err != nil {
		response.ErrorCode(c, http.StatusNotFound, "解析失败样例不存在")
		return
	}
	source, err := h.repo.GetSourceByID(sample.SourceID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}
	if !h.requireSourceAccess(c, source) {
		return
	}
	entry, err := parseNginxLogLineForSource(sample.RawLine, source)
	if err != nil {
		response.Success(c, gin.H{"success": false, "sampleId": sample.ID, "error": err.Error()})
		return
	}
	now := time.Now()
	if err := h.db.Model(&model.NginxParseFailureSample{}).Where("id = ?", sample.ID).Updates(map[string]interface{}{
		"status":                    parseFailureStatusResolved,
		"resolved_parser_config_id": source.ParserConfigID,
		"resolved_at":               now,
	}).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "更新失败样例状态失败")
		return
	}
	response.Success(c, gin.H{"success": true, "sampleId": sample.ID, "fields": parserEntryPreview(entry)})
}

type replayParseFailureRequest struct {
	SourceID           uint   `json:"sourceId"`
	CollectBatchID     uint64 `json:"collectBatchId"`
	Limit              int    `json:"limit"`
	DryRun             bool   `json:"dryRun"`
	RebuildAggregation bool   `json:"rebuildAggregation"`
}

func (h *Handler) ReplayParseFailureSamples(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermParserManage) {
		return
	}
	var req replayParseFailureRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if req.SourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源")
		return
	}
	source, err := h.repo.GetSourceByID(req.SourceID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}
	if !h.requireSourceAccess(c, source) {
		return
	}
	limit := req.Limit
	if limit <= 0 || limit > 1000 {
		limit = 200
	}

	query := h.db.Where("source_id = ? AND status = ?", source.ID, parseFailureStatusOpen)
	if req.CollectBatchID > 0 {
		query = query.Where("collect_batch_id = ?", req.CollectBatchID)
	}
	var samples []model.NginxParseFailureSample
	if err := query.Order("created_at ASC, id ASC").Limit(limit).Find(&samples).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取待重跑失败样例失败")
		return
	}
	if len(samples) == 0 {
		response.Success(c, gin.H{"sourceId": source.ID, "dryRun": req.DryRun, "lineTotal": 0, "lineParsed": 0, "lineFailed": 0})
		return
	}

	logs := make([]model.NginxAccessLog, 0, len(samples))
	parsedSampleIDs := make([]uint64, 0, len(samples))
	failed := int64(0)
	var firstErr string
	for _, sample := range samples {
		entry, parseErr := parseNginxLogLineForSource(sample.RawLine, source)
		if parseErr != nil {
			failed++
			if firstErr == "" {
				firstErr = parseErr.Error()
			}
			continue
		}
		logs = append(logs, h.buildAccessLogFromEntry(source, entry, sample.FilePath, sample.FileInode, sample.LineOffset, sample.RawLine, "replay"))
		parsedSampleIDs = append(parsedSampleIDs, sample.ID)
	}

	if req.DryRun {
		newLogs, duplicateCount, err := filterDuplicateAccessLogs(h.db, source.ID, logs)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "预检查失败样例回放失败: "+err.Error())
			return
		}
		response.Success(c, gin.H{
			"sourceId":           source.ID,
			"dryRun":             true,
			"lineTotal":          len(samples),
			"lineParsed":         len(logs),
			"lineFailed":         failed,
			"lineDuplicate":      duplicateCount,
			"wouldInsert":        len(newLogs),
			"wouldSkipDuplicate": duplicateCount,
			"stillFailed":        failed,
			"resolvedCount":      0,
			"firstError":         firstErr,
			"rebuildAggregation": false,
		})
		return
	}

	startedAt := time.Now()
	batch := &model.NginxCollectBatch{
		SourceID:    source.ID,
		TriggerType: collectTriggerParseReplay,
		Status:      collectBatchStatusRunning,
		FilePath:    "parse-failure-replay",
		LineTotal:   int64(len(samples)),
		LineParsed:  int64(len(logs)),
		LineFailed:  failed,
		StartedAt:   startedAt,
	}
	insertedLogs := make([]model.NginxAccessLog, 0, len(logs))
	duplicateTotal := 0
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(batch).Error; err != nil {
			return err
		}
		newLogs, duplicateCount, err := filterDuplicateAccessLogs(tx, source.ID, logs)
		if err != nil {
			return err
		}
		for i := range newLogs {
			newLogs[i].CollectBatchID = batch.ID
		}
		if len(newLogs) > 0 {
			facts, err := h.buildFactAccessLogs(tx, newLogs)
			if err != nil {
				return err
			}
			newFacts, factDuplicateCount, err := filterDuplicateFactLogs(tx, source.ID, facts)
			if err != nil {
				return err
			}
			if len(newFacts) > 0 {
				logsByRawHash := make(map[string]model.NginxAccessLog, len(newLogs))
				for _, log := range newLogs {
					logsByRawHash[log.RawHash] = log
				}
				if source.SessionEnabled {
					if _, err := h.applySessionTracking(tx, source, newFacts, logsByRawHash); err != nil {
						return err
					}
				}
				if err := tx.CreateInBatches(newFacts, 1000).Error; err != nil {
					return err
				}
				if err := h.recordSecurityEvents(tx, newFacts, logsByRawHash); err != nil {
					return err
				}
			}
			duplicateCount += factDuplicateCount
		}
		duplicateTotal = duplicateCount
		insertedLogs = newLogs

		now := time.Now()
		batch.Status = collectBatchStatusSuccess
		if failed > 0 {
			batch.Status = collectBatchStatusWarning
			batch.ErrorMessage = truncateString("部分失败样例仍无法解析: "+firstErr, 1000)
		}
		batch.LineInserted = int64(len(newLogs))
		batch.LineDuplicate = int64(duplicateCount)
		batch.FinishedAt = &now
		if err := tx.Save(batch).Error; err != nil {
			return err
		}
		if len(parsedSampleIDs) > 0 {
			updates := map[string]interface{}{
				"status":                    parseFailureStatusResolved,
				"resolved_parser_config_id": source.ParserConfigID,
				"resolved_at":               now,
			}
			if err := tx.Model(&model.NginxParseFailureSample{}).Where("id IN ?", parsedSampleIDs).Updates(updates).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "重跑失败样例失败: "+err.Error())
		return
	}
	if req.RebuildAggregation && len(insertedLogs) > 0 {
		if err := h.rebuildAggregatesForInsertedLogs(source.ID, insertedLogs); err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "重算聚合失败: "+err.Error())
			return
		}
	}
	response.Success(c, gin.H{
		"sourceId":      source.ID,
		"task":          collectTaskPayload(*batch, source.Name),
		"lineTotal":     len(samples),
		"lineParsed":    len(logs),
		"lineInserted":  len(insertedLogs),
		"lineDuplicate": duplicateTotal,
		"lineFailed":    failed,
		"resolvedCount": len(parsedSampleIDs),
	})
}

func (h *Handler) recordParseFailureSamples(tx *gorm.DB, batch *model.NginxCollectBatch, samples []model.NginxParseFailureSample) error {
	if len(samples) == 0 {
		return nil
	}
	if len(samples) > maxStoredParseFailureLines {
		samples = samples[:maxStoredParseFailureLines]
	}
	if batch.TriggerType == collectTriggerAuto {
		var recent []model.NginxParseFailureSample
		if err := tx.Select("file_path", "file_inode", "line_hash").
			Where("source_id = ? AND created_at >= ?", batch.SourceID, batch.StartedAt.Add(-24*time.Hour)).
			Order("created_at DESC, id DESC").Limit(maxAutomaticSamplesPerDay).Find(&recent).Error; err != nil {
			return err
		}
		samples = newParseFailureSamples(samples, recent, maxAutomaticSamplesPerDay-len(recent))
	}
	if len(samples) == 0 {
		return nil
	}
	for i := range samples {
		samples[i].CollectBatchID = batch.ID
		if samples[i].Status == "" {
			samples[i].Status = parseFailureStatusOpen
		}
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(samples, 200).Error
}

func newParseFailureSamples(samples, recent []model.NginxParseFailureSample, remaining int) []model.NginxParseFailureSample {
	if remaining <= 0 {
		return nil
	}
	type streamLine struct {
		path, hash string
		inode      uint64
	}
	seen := make(map[streamLine]struct{}, len(recent)+len(samples))
	for _, sample := range recent {
		seen[streamLine{sample.FilePath, sample.LineHash, sample.FileInode}] = struct{}{}
	}
	selected := make([]model.NginxParseFailureSample, 0, min(len(samples), remaining))
	for _, sample := range samples {
		key := streamLine{sample.FilePath, sample.LineHash, sample.FileInode}
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		selected = append(selected, sample)
		if len(selected) == remaining {
			break
		}
	}
	return selected
}

func (h *Handler) newParseFailureSample(source *model.NginxSource, filePath string, fileInode uint64, offset int64, rawLine string, err error) model.NginxParseFailureSample {
	var parserVersion int
	if source != nil && source.ParserConfigID != nil {
		var config model.NginxParserConfig
		if dbErr := h.db.Select("version").First(&config, *source.ParserConfigID).Error; dbErr == nil {
			parserVersion = config.Version
		}
	}
	sample := model.NginxParseFailureSample{
		FilePath:            truncateString(filePath, 500),
		FileInode:           fileInode,
		LineOffset:          offset,
		LineHash:            sha256Hex(rawLine),
		RawLine:             rawLine,
		FailureReason:       truncateString(err.Error(), 1000),
		Status:              parseFailureStatusOpen,
		ParserConfigVersion: parserVersion,
	}
	if source != nil {
		sample.SourceID = source.ID
		sample.ParserConfigID = source.ParserConfigID
	}
	return sample
}

func (h *Handler) buildAccessLogFromEntry(source *model.NginxSource, entry NginxLogEntry, filePath string, fileInode uint64, offset int64, rawLine string, hashScope string) model.NginxAccessLog {
	originalRemoteAddr := strings.TrimSpace(entry.RemoteAddr)
	realIP, realIPSource := resolveRealClientIP(source, entry)
	entry.RemoteAddr = realIP
	geoInfo, _ := h.geoSvc.Lookup(entry.RemoteAddr)
	uaInfo := h.uaParser.Parse(entry.HTTPUserAgent)
	classification := classifyRequestLine(entry.Method, entry.URI, entry.Protocol, entry.Status, uaInfo)
	rawHash := sha256Hex(fmt.Sprintf("%d:%d:%d:%s", source.ID, fileInode, offset, rawLine))
	if hashScope != "" {
		rawHash = sha256Hex(fmt.Sprintf("%s:%d:%s:%d:%s", hashScope, source.ID, filePath, offset, rawLine))
	}
	accessLog := model.NginxAccessLog{
		SourceID:           source.ID,
		Timestamp:          entry.Timestamp,
		FilePath:           truncateString(filePath, 500),
		FileInode:          fileInode,
		LineOffset:         offset,
		LineHash:           sha256Hex(rawLine),
		RawHash:            rawHash,
		RemoteAddr:         truncateString(entry.RemoteAddr, 50),
		OriginalRemoteAddr: truncateString(originalRemoteAddr, 50),
		RealIPSource:       truncateString(realIPSource, 80),
		RemoteUser:         truncateString(entry.RemoteUser, 100),
		Request:            truncateString(entry.Request, 2000),
		Method:             truncateString(entry.Method, 20),
		URI:                truncateString(entry.URI, 1000),
		Protocol:           truncateString(entry.Protocol, 50),
		Status:             entry.Status,
		BodyBytesSent:      entry.BodyBytesSent,
		HTTPReferer:        truncateString(entry.HTTPReferer, 1000),
		HTTPUserAgent:      truncateString(entry.HTTPUserAgent, 500),
		VisitorKeyValue:    truncateString(entry.VisitorKeyValue, 500),
		RequestTime:        entry.RequestTime,
		UpstreamTime:       entry.UpstreamTime,
		Host:               truncateString(entry.Host, 255),
		DeviceType:         truncateString(uaInfo.DeviceType, 20),
		RequestType:        classification.RequestType,
		IsStaticAsset:      classification.IsStaticAsset,
		IsAPIRequest:       classification.IsAPIRequest,
		IsHealthCheck:      classification.IsHealthCheck,
		IsBot:              classification.IsBot,
		BotName:            truncateString(classification.BotName, 100),
		IngressName:        truncateString(entry.IngressName, 100),
		ServiceName:        truncateString(entry.ServiceName, 100),
		PodName:            truncateString(entry.PodName, 100),
		CreatedAt:          time.Now(),
	}
	if geoInfo != nil {
		accessLog.Country = truncateString(geoInfo.Country, 50)
		accessLog.Province = truncateString(geoInfo.Province, 50)
		accessLog.City = truncateString(geoInfo.City, 50)
		accessLog.ISP = truncateString(geoInfo.ISP, 100)
	}
	accessLog.Browser = truncateString(uaInfo.Browser, 50)
	accessLog.BrowserVersion = truncateString(uaInfo.BrowserVersion, 20)
	accessLog.OS = truncateString(uaInfo.OS, 50)
	accessLog.OSVersion = truncateString(uaInfo.OSVersion, 20)
	return accessLog
}

func parserEntryPreview(entry NginxLogEntry) gin.H {
	return gin.H{
		"accessTime":        entry.Timestamp.Format(time.RFC3339),
		"remoteAddr":        entry.RemoteAddr,
		"request":           entry.Request,
		"method":            entry.Method,
		"uri":               entry.URI,
		"status":            entry.Status,
		"bodyBytesSent":     entry.BodyBytesSent,
		"httpReferer":       entry.HTTPReferer,
		"httpUserAgent":     entry.HTTPUserAgent,
		"requestTime":       entry.RequestTime,
		"upstreamTime":      entry.UpstreamTime,
		"host":              entry.Host,
		"httpXForwardedFor": entry.XForwardedFor,
	}
}
