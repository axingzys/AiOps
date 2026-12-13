package server

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"golang.org/x/crypto/ssh"
	"gorm.io/gorm"
)

const (
	collectTriggerBackfill = "backfill"
	maxBackfillReadBytes   = 500 * 1024 * 1024
)

type backfillRequest struct {
	FilePath           string `json:"filePath"`
	StartOffset        *int64 `json:"startOffset"`
	EndOffset          *int64 `json:"endOffset"`
	StartTime          string `json:"startTime"`
	EndTime            string `json:"endTime"`
	DryRun             bool   `json:"dryRun"`
	RebuildAggregation bool   `json:"rebuildAggregation"`
}

type backfillPlan struct {
	source             *model.NginxSource
	triggerType        string
	filePath           string
	fileSize           int64
	fileInode          uint64
	startOffset        int64
	endOffset          int64
	startTime          *time.Time
	endTime            *time.Time
	isGzip             bool
	rebuildAggregation bool
}

type backfillResult struct {
	SourceID       uint       `json:"sourceId"`
	FilePath       string     `json:"filePath"`
	FileSize       int64      `json:"fileSize"`
	FileInode      uint64     `json:"fileInode"`
	StartOffset    int64      `json:"startOffset"`
	EndOffset      int64      `json:"endOffset"`
	BytesRead      int64      `json:"bytesRead"`
	LineTotal      int64      `json:"lineTotal"`
	LineParsed     int64      `json:"lineParsed"`
	LineMatched    int64      `json:"lineMatched"`
	LineInserted   int64      `json:"lineInserted"`
	LineDuplicate  int64      `json:"lineDuplicate"`
	LineFailed     int64      `json:"lineFailed"`
	AggregationRun bool       `json:"aggregationRun"`
	StartTime      *time.Time `json:"startTime,omitempty"`
	EndTime        *time.Time `json:"endTime,omitempty"`
}

// BackfillSourceLogs imports a historical file range without moving the live checkpoint.
func (h *Handler) BackfillSourceLogs(c *gin.Context) {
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
	if source.Type != model.SourceTypeHost {
		response.ErrorCode(c, http.StatusBadRequest, "当前仅支持主机 Nginx 数据源补采")
		return
	}

	if !h.requireSourceAccess(c, source) {
		return
	}

	var req backfillRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	plan, err := h.buildBackfillPlan(source, req)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}

	rawLines, bytesRead, err := h.readBackfillRange(plan)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "读取补采日志失败: "+err.Error())
		return
	}
	result, accessLogs, failedSamples, failedSample := h.parseBackfillLines(plan, rawLines, bytesRead)
	if result.LineParsed == 0 || parseFailureRatio(result.LineFailed, result.LineTotal) > maxParseFailureRatio {
		msg := fmt.Sprintf("解析失败率过高: %d/%d", result.LineFailed, result.LineTotal)
		if failedSample != "" {
			msg = fmt.Sprintf("%s，样例: %s", msg, failedSample)
		}
		if req.DryRun {
			response.Success(c, gin.H{"dryRun": true, "result": result, "warning": msg})
			return
		}
		if _, err := h.recordFailedBackfillBatch(plan, result, failedSamples, msg); err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "记录失败补采任务失败: "+err.Error())
			return
		}
		response.ErrorCode(c, http.StatusBadRequest, msg)
		return
	}

	if req.DryRun {
		response.Success(c, gin.H{"dryRun": true, "result": result})
		return
	}

	batch, err := h.executeBackfill(plan, result, accessLogs, failedSamples)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "执行补采失败: "+err.Error())
		return
	}
	sourceName := source.Name
	response.Success(c, gin.H{
		"dryRun": false,
		"task":   collectTaskPayload(*batch, sourceName),
		"result": result,
	})
}

func (h *Handler) buildBackfillPlan(source *model.NginxSource, req backfillRequest) (*backfillPlan, error) {
	filePath := strings.TrimSpace(req.FilePath)
	if filePath == "" {
		filePath = source.LogPath
	}
	if filePath == "" {
		filePath = "/var/log/nginx/access.log"
	}
	if err := validateRemoteLogPath(filePath); err != nil {
		return nil, err
	}

	fileSize, fileInode, err := h.statRemoteLogFile(source, filePath)
	if err != nil {
		return nil, err
	}
	startOffset := int64(0)
	if req.StartOffset != nil && *req.StartOffset > 0 {
		startOffset = *req.StartOffset
	}
	endOffset := fileSize
	if req.EndOffset != nil && *req.EndOffset > 0 {
		endOffset = *req.EndOffset
	}
	if endOffset > fileSize {
		endOffset = fileSize
	}
	if endOffset <= startOffset {
		return nil, fmt.Errorf("补采结束 offset 必须大于开始 offset")
	}
	if endOffset-startOffset > maxBackfillReadBytes {
		return nil, fmt.Errorf("单次补采读取范围不能超过 %d MB", maxBackfillReadBytes/1024/1024)
	}

	var startTimePtr *time.Time
	var endTimePtr *time.Time
	if strings.TrimSpace(req.StartTime) != "" {
		start, err := parseFlexibleTime(req.StartTime)
		if err != nil {
			return nil, fmt.Errorf("开始时间格式错误")
		}
		startTimePtr = &start
	}
	if strings.TrimSpace(req.EndTime) != "" {
		end, err := parseFlexibleTime(req.EndTime)
		if err != nil {
			return nil, fmt.Errorf("结束时间格式错误")
		}
		endTimePtr = &end
	}
	if startTimePtr != nil && endTimePtr != nil && !endTimePtr.After(*startTimePtr) {
		return nil, fmt.Errorf("结束时间必须晚于开始时间")
	}

	return &backfillPlan{
		source:             source,
		triggerType:        collectTriggerBackfill,
		filePath:           filePath,
		fileSize:           fileSize,
		fileInode:          uint64(fileInode),
		startOffset:        startOffset,
		endOffset:          endOffset,
		startTime:          startTimePtr,
		endTime:            endTimePtr,
		isGzip:             strings.HasSuffix(strings.ToLower(filePath), ".gz"),
		rebuildAggregation: req.RebuildAggregation,
	}, nil
}

func (h *Handler) statRemoteLogFile(source *model.NginxSource, filePath string) (int64, int64, error) {
	sshClient, err := h.openSourceSSHClient(source)
	if err != nil {
		return 0, 0, err
	}
	defer sshClient.Close()
	session, err := sshClient.NewSession()
	if err != nil {
		return 0, 0, fmt.Errorf("创建SSH会话失败: %w", err)
	}
	quoted := shellQuote(filePath)
	statCmd := fmt.Sprintf("stat -c '%%s %%i' %s 2>/dev/null || stat -f '%%z %%i' %s 2>/dev/null", quoted, quoted)
	output, err := session.CombinedOutput(statCmd)
	session.Close()
	if err != nil {
		return 0, 0, fmt.Errorf("获取文件状态失败: %w", err)
	}
	var fileSize, fileInode int64
	if _, err := fmt.Sscanf(strings.TrimSpace(string(output)), "%d %d", &fileSize, &fileInode); err != nil {
		return 0, 0, fmt.Errorf("解析文件状态失败: %w", err)
	}
	return fileSize, fileInode, nil
}

func (h *Handler) readBackfillRange(plan *backfillPlan) ([]rawLogLine, int64, error) {
	sshClient, err := h.openSourceSSHClient(plan.source)
	if err != nil {
		return nil, 0, err
	}
	defer sshClient.Close()
	session, err := sshClient.NewSession()
	if err != nil {
		return nil, 0, fmt.Errorf("创建SSH会话失败: %w", err)
	}
	quoted := shellQuote(plan.filePath)
	bytesToRead := plan.endOffset - plan.startOffset
	var cmd string
	if plan.isGzip {
		cmd = fmt.Sprintf("gzip -dc %s 2>/dev/null | head -c %d", quoted, bytesToRead)
	} else {
		cmd = fmt.Sprintf("tail -c +%d %s 2>/dev/null | head -c %d", plan.startOffset+1, quoted, bytesToRead)
	}
	output, err := session.CombinedOutput(cmd)
	session.Close()
	if err != nil {
		return nil, 0, fmt.Errorf("读取日志文件失败: %w", err)
	}
	lines, _ := splitCompleteLogLines(output, plan.startOffset, plan.startOffset > 0)
	return lines, int64(len(output)), nil
}

func (h *Handler) openSourceSSHClient(source *model.NginxSource) (*ssh.Client, error) {
	if source.HostID == nil {
		return nil, fmt.Errorf("数据源未关联主机")
	}
	var host assetbiz.Host
	if err := h.db.First(&host, *source.HostID).Error; err != nil {
		return nil, fmt.Errorf("获取主机信息失败: %w", err)
	}
	credential, err := resolveCredential(h.db, host.CredentialID)
	if err != nil {
		return nil, fmt.Errorf("解密凭证失败: %w", err)
	}
	return createSSHClient(&host, credential)
}

func (h *Handler) parseBackfillLines(plan *backfillPlan, lines []rawLogLine, bytesRead int64) (*backfillResult, []model.NginxAccessLog, []model.NginxParseFailureSample, string) {
	result := &backfillResult{
		SourceID:       plan.source.ID,
		FilePath:       plan.filePath,
		FileSize:       plan.fileSize,
		FileInode:      plan.fileInode,
		StartOffset:    plan.startOffset,
		EndOffset:      plan.endOffset,
		BytesRead:      bytesRead,
		LineTotal:      int64(len(lines)),
		StartTime:      plan.startTime,
		EndTime:        plan.endTime,
		AggregationRun: plan.rebuildAggregation,
	}
	accessLogs := make([]model.NginxAccessLog, 0, len(lines))
	failedSamples := make([]model.NginxParseFailureSample, 0)
	var failedSample string
	for _, rawLine := range lines {
		log, err := parseNginxLogLineForSource(rawLine.Text, plan.source)
		if err != nil {
			result.LineFailed++
			if failedSample == "" {
				failedSample = truncateString(rawLine.Text, 300)
			}
			if len(failedSamples) < maxStoredParseFailureLines {
				failedSamples = append(failedSamples, h.newParseFailureSample(plan.source, plan.filePath, plan.fileInode, rawLine.OffsetStart, rawLine.Text, err))
			}
			continue
		}
		result.LineParsed++
		if excludeSuccessfulAgentLogRequest(plan.source, log) {
			continue
		}
		if plan.startTime != nil && log.Timestamp.Before(*plan.startTime) {
			continue
		}
		if plan.endTime != nil && !log.Timestamp.Before(*plan.endTime) {
			continue
		}
		result.LineMatched++

		originalRemoteAddr := strings.TrimSpace(log.RemoteAddr)
		realIP, realIPSource := resolveRealClientIP(plan.source, log)
		log.RemoteAddr = realIP
		geoInfo, _ := h.geoSvc.Lookup(log.RemoteAddr)
		uaInfo := h.uaParser.Parse(log.HTTPUserAgent)
		classification := classifyRequestLine(log.Method, log.URI, log.Protocol, log.Status, uaInfo)
		accessLog := model.NginxAccessLog{
			SourceID:           plan.source.ID,
			Timestamp:          log.Timestamp,
			FilePath:           truncateString(plan.filePath, 500),
			FileInode:          plan.fileInode,
			LineOffset:         rawLine.OffsetStart,
			LineHash:           sha256Hex(rawLine.Text),
			RawHash:            sha256Hex(fmt.Sprintf("%d:%d:%d:%s", plan.source.ID, plan.fileInode, rawLine.OffsetStart, rawLine.Text)),
			RemoteAddr:         truncateString(log.RemoteAddr, 50),
			OriginalRemoteAddr: truncateString(originalRemoteAddr, 50),
			RealIPSource:       truncateString(realIPSource, 80),
			RemoteUser:         truncateString(log.RemoteUser, 100),
			Request:            truncateString(log.Request, 2000),
			Method:             truncateString(log.Method, 20),
			URI:                truncateString(log.URI, 1000),
			Protocol:           truncateString(log.Protocol, 50),
			Status:             log.Status,
			BodyBytesSent:      log.BodyBytesSent,
			HTTPReferer:        truncateString(log.HTTPReferer, 1000),
			HTTPUserAgent:      truncateString(log.HTTPUserAgent, 500),
			VisitorKeyValue:    truncateString(log.VisitorKeyValue, 500),
			RequestTime:        log.RequestTime,
			UpstreamTime:       log.UpstreamTime,
			Host:               truncateString(log.Host, 255),
			DeviceType:         truncateString(uaInfo.DeviceType, 20),
			RequestType:        classification.RequestType,
			IsStaticAsset:      classification.IsStaticAsset,
			IsAPIRequest:       classification.IsAPIRequest,
			IsHealthCheck:      classification.IsHealthCheck,
			IsBot:              classification.IsBot,
			BotName:            truncateString(classification.BotName, 100),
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
		accessLogs = append(accessLogs, accessLog)
	}
	return result, accessLogs, failedSamples, failedSample
}

func (h *Handler) executeBackfill(plan *backfillPlan, result *backfillResult, accessLogs []model.NginxAccessLog, failedSamples []model.NginxParseFailureSample) (*model.NginxCollectBatch, error) {
	startedAt := time.Now()
	triggerType := plan.triggerType
	if triggerType == "" {
		triggerType = collectTriggerBackfill
	}
	batch := &model.NginxCollectBatch{
		SourceID:    plan.source.ID,
		TriggerType: triggerType,
		Status:      collectBatchStatusRunning,
		FilePath:    plan.filePath,
		FileInode:   plan.fileInode,
		FileSize:    plan.fileSize,
		OffsetStart: plan.startOffset,
		OffsetEnd:   plan.endOffset,
		BytesRead:   result.BytesRead,
		LineTotal:   result.LineTotal,
		LineParsed:  result.LineParsed,
		LineFailed:  result.LineFailed,
		StartedAt:   startedAt,
	}
	insertedLogs := make([]model.NginxAccessLog, 0, len(accessLogs))
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(batch).Error; err != nil {
			return err
		}
		if err := h.recordParseFailureSamples(tx, batch, failedSamples); err != nil {
			return err
		}
		newLogs, duplicateCount, err := filterDuplicateAccessLogs(tx, plan.source.ID, accessLogs)
		if err != nil {
			return err
		}
		for i := range newLogs {
			newLogs[i].CollectBatchID = batch.ID
		}
		if len(newLogs) > 0 {
			factLogs, err := h.buildFactAccessLogs(tx, newLogs)
			if err != nil {
				return err
			}
			newFacts, factDuplicateCount, err := filterDuplicateFactLogs(tx, plan.source.ID, factLogs)
			if err != nil {
				return err
			}
			if len(newFacts) > 0 {
				logsByRawHash := make(map[string]model.NginxAccessLog, len(newLogs))
				for _, log := range newLogs {
					logsByRawHash[log.RawHash] = log
				}
				if plan.source.SessionEnabled {
					if _, err := h.applySessionTracking(tx, plan.source, newFacts, logsByRawHash); err != nil {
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
		insertedLogs = newLogs
		result.LineInserted = int64(len(newLogs))
		result.LineDuplicate = int64(duplicateCount)

		now := time.Now()
		batch.Status = collectBatchStatusSuccess
		if result.LineFailed > 0 {
			batch.Status = collectBatchStatusWarning
			batch.ErrorMessage = fmt.Sprintf("补采部分日志解析失败: %d/%d", result.LineFailed, result.LineTotal)
		}
		batch.LineInserted = result.LineInserted
		batch.LineDuplicate = result.LineDuplicate
		batch.FinishedAt = &now
		return tx.Save(batch).Error
	}); err != nil {
		now := time.Now()
		batch.Status = collectBatchStatusFailed
		batch.ErrorMessage = truncateString(err.Error(), 1000)
		batch.FinishedAt = &now
		_ = h.db.Save(batch).Error
		return batch, err
	}
	if plan.rebuildAggregation && len(insertedLogs) > 0 {
		if err := h.rebuildAggregatesForInsertedLogs(plan.source.ID, insertedLogs); err != nil {
			return batch, err
		}
	}
	return batch, nil
}

func (h *Handler) recordFailedBackfillBatch(plan *backfillPlan, result *backfillResult, failedSamples []model.NginxParseFailureSample, message string) (*model.NginxCollectBatch, error) {
	startedAt := time.Now()
	finishedAt := startedAt
	batch := &model.NginxCollectBatch{
		SourceID:     plan.source.ID,
		TriggerType:  collectTriggerBackfill,
		Status:       collectBatchStatusFailed,
		FilePath:     plan.filePath,
		FileInode:    plan.fileInode,
		FileSize:     plan.fileSize,
		OffsetStart:  plan.startOffset,
		OffsetEnd:    plan.endOffset,
		BytesRead:    result.BytesRead,
		LineTotal:    result.LineTotal,
		LineParsed:   result.LineParsed,
		LineFailed:   result.LineFailed,
		ErrorMessage: truncateString(message, 1000),
		StartedAt:    startedAt,
		FinishedAt:   &finishedAt,
	}
	return batch, h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(batch).Error; err != nil {
			return err
		}
		return h.recordParseFailureSamples(tx, batch, failedSamples)
	})
}

func parseFailureRatio(failed, total int64) float64 {
	if total <= 0 {
		return 0
	}
	return float64(failed) / float64(total)
}
