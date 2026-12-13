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
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	assetdata "github.com/ydcloud-dy/opshub/internal/data/asset"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	nginxparser "github.com/ydcloud-dy/opshub/plugins/nginx/parser"
	"github.com/ydcloud-dy/opshub/plugins/nginx/repository"
	"github.com/ydcloud-dy/opshub/plugins/nginx/service"
	"golang.org/x/crypto/ssh"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// NginxLogEntry 解析后的日志条目
type NginxLogEntry struct {
	Timestamp       time.Time
	RemoteAddr      string
	RemoteUser      string
	Request         string
	Method          string
	URI             string
	Protocol        string
	Status          int
	BodyBytesSent   int64
	HTTPReferer     string
	HTTPUserAgent   string
	RequestTime     float64
	UpstreamTime    float64
	Host            string
	XForwardedFor   string
	XRealIP         string
	CFConnectingIP  string
	TrueClientIP    string
	XClientIP       string
	VisitorKeyValue string
	IngressName     string
	ServiceName     string
	PodName         string
}

const (
	collectTriggerManual = "manual_collect"
	collectTriggerAuto   = "auto_collect"

	collectBatchStatusRunning = "running"
	collectBatchStatusSuccess = "success"
	collectBatchStatusWarning = "warning"
	collectBatchStatusFailed  = "failed"

	sourceHealthHealthy = "healthy"
	sourceHealthWarning = "warning"
	sourceHealthFailed  = "failed"

	maxIncrementalChunkSize = 100 * 1024 * 1024
	maxInitialChunkSize     = 500 * 1024 * 1024
	maxParseFailureRatio    = 0.30

	// MySQL caps prepared statement placeholders at 65535. Keep duplicate
	// hash lookups comfortably below that because each query also has source_id.
	duplicateHashLookupBatchSize = 10000
)

type rawLogLine struct {
	Text        string
	OffsetStart int64
	OffsetEnd   int64
}

// CollectLogs 手动触发日志采集
// @Summary 手动触发日志采集
// @Description 立即采集指定数据源或所有数据源的Nginx日志
// @Tags Nginx统计-数据源
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int false "数据源ID（不指定则采集所有）"
// @Success 200 {object} response.Response "采集成功"
// @Router /nginx/collect [post]
func (h *Handler) CollectLogs(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermCollectRun) {
		return
	}
	sourceIDStr := c.Query("sourceId")

	var sources []model.NginxSource
	var err error

	if sourceIDStr != "" {
		// 采集指定数据源
		id, _ := strconv.ParseUint(sourceIDStr, 10, 32)
		source, err := h.repo.GetSourceByID(uint(id))
		if err != nil {
			response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
			return
		}
		sources = []model.NginxSource{*source}
	} else {
		// 采集所有活跃数据源
		sources, err = h.repo.GetActiveSources()
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "获取数据源列表失败")
			return
		}
	}

	if len(sources) == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "没有可采集的数据源")
		return
	}

	for i := range sources {
		if !h.requireSourceAccess(c, &sources[i]) {
			return
		}
	}

	// 采集结果
	results := make([]map[string]interface{}, 0)

	for _, source := range sources {
		result := map[string]interface{}{
			"sourceId":   source.ID,
			"sourceName": source.Name,
			"type":       source.Type,
		}

		switch source.Type {
		case model.SourceTypeHost:
			collected, parseErr := h.collectHostLogs(&source, collectTriggerManual)
			if parseErr != nil {
				result["status"] = "failed"
				result["error"] = parseErr.Error()
			} else {
				result["status"] = "success"
				result["logsCollected"] = collected
			}
		case model.SourceTypeK8sIngress:
			collected, parseErr := h.collectK8sIngressLogs(&source, collectTriggerManual)
			if parseErr != nil {
				result["status"] = "failed"
				result["error"] = parseErr.Error()
			} else {
				result["status"] = "success"
				result["logsCollected"] = collected
			}
		default:
			result["status"] = "skipped"
			result["error"] = "不支持的数据源类型"
		}

		results = append(results, result)
	}

	response.Success(c, gin.H{
		"message": "采集完成",
		"results": results,
	})
}

// CollectSourceLogs 采集单个数据源的日志（用于定时任务）
func (h *Handler) CollectSourceLogs(source *model.NginxSource) error {
	switch source.Type {
	case model.SourceTypeHost:
		_, err := h.collectHostLogs(source, collectTriggerAuto)
		return err
	case model.SourceTypeK8sIngress:
		_, err := h.collectK8sIngressLogs(source, collectTriggerAuto)
		return err
	default:
		return fmt.Errorf("不支持的数据源类型: %s", source.Type)
	}
}

// collectHostLogs 采集主机上的Nginx日志
func (h *Handler) collectHostLogs(source *model.NginxSource, triggerType string) (collected int, err error) {
	failureRecorded := false
	defer func() {
		if err != nil && !failureRecorded {
			_ = h.recordCollectFailure(source.ID, err.Error())
		}
	}()

	if source.HostID == nil {
		return 0, fmt.Errorf("数据源未关联主机")
	}

	lockOwner, err := h.acquireCollectLock(source.ID)
	if err != nil {
		return 0, err
	}
	defer h.releaseCollectLock(source.ID, lockOwner)

	// 获取主机信息
	var host assetbiz.Host
	if err := h.db.First(&host, *source.HostID).Error; err != nil {
		return 0, fmt.Errorf("获取主机信息失败: %w", err)
	}

	credential, err := resolveCredential(h.db, host.CredentialID)
	if err != nil {
		return 0, fmt.Errorf("解密凭证失败: %w", err)
	}

	// 创建SSH连接
	sshClient, err := createSSHClient(&host, credential)
	if err != nil {
		return 0, fmt.Errorf("SSH连接失败: %w", err)
	}
	defer sshClient.Close()

	// 读取日志文件
	logPath := source.LogPath
	if logPath == "" {
		logPath = "/var/log/nginx/access.log"
	}
	logPath = strings.TrimSpace(logPath)
	if err := validateRemoteLogPath(logPath); err != nil {
		return 0, err
	}
	quotedLogPath := shellQuote(logPath)

	// 1. 获取文件状态（大小、inode）
	session1, err := sshClient.NewSession()
	if err != nil {
		return 0, fmt.Errorf("创建SSH会话失败: %w", err)
	}
	statCmd := fmt.Sprintf("stat -c '%%s %%i' %s 2>/dev/null || stat -f '%%z %%i' %s 2>/dev/null", quotedLogPath, quotedLogPath)
	statOutput, err := session1.CombinedOutput(statCmd)
	session1.Close()
	if err != nil {
		return 0, fmt.Errorf("获取文件状态失败: %w", err)
	}

	var fileSize, fileInode int64
	if _, err := fmt.Sscanf(strings.TrimSpace(string(statOutput)), "%d %d", &fileSize, &fileInode); err != nil {
		return 0, fmt.Errorf("解析文件状态失败: %w", err)
	}

	checkpoint, err := h.getCollectCheckpoint(source, logPath)
	if err != nil {
		return 0, fmt.Errorf("获取采集 checkpoint 失败: %w", err)
	}

	// 2. 检测日志轮转并确定读取起始位置。
	startOffset, wasRotated := determineReadStart(fileSize, uint64(fileInode), checkpoint)

	// 如果没有新数据，直接返回
	if startOffset >= fileSize {
		noopOffset := checkpoint.LastOffset
		if wasRotated || fileSize < noopOffset {
			noopOffset = fileSize
		}
		if err := h.recordNoopCollect(source.ID, checkpoint, fileSize, noopOffset, uint64(fileInode), triggerType); err != nil {
			return 0, err
		}
		return 0, nil
	}

	// 计算要读取的字节数
	bytesToRead := fileSize - startOffset
	currentChunkSize := maxIncrementalChunkSize
	if wasRotated || checkpoint.LastOffset == 0 {
		currentChunkSize = maxInitialChunkSize
	}
	if bytesToRead > int64(currentChunkSize) {
		bytesToRead = int64(currentChunkSize)
	}

	// 4. 读取日志数据
	session2, err := sshClient.NewSession()
	if err != nil {
		return 0, fmt.Errorf("创建SSH会话失败: %w", err)
	}
	// 使用 tail + head 高效读取指定范围的数据
	// tail -c +N 从第N字节开始读取，head -c M 读取M字节
	readCmd := fmt.Sprintf("tail -c +%d %s 2>/dev/null | head -c %d", startOffset+1, quotedLogPath, bytesToRead)
	output, err := session2.CombinedOutput(readCmd)
	session2.Close()
	if err != nil {
		return 0, fmt.Errorf("读取日志文件失败: %w", err)
	}

	lines, safeOffset := splitCompleteLogLines(output, startOffset, startOffset > 0)
	if len(lines) == 0 {
		noopOffset := checkpoint.LastOffset
		if wasRotated || fileSize < noopOffset {
			noopOffset = startOffset
		}
		if err := h.recordNoopCollect(source.ID, checkpoint, fileSize, noopOffset, uint64(fileInode), triggerType); err != nil {
			return 0, err
		}
		return 0, nil
	}

	startedAt := time.Now()
	batch := &model.NginxCollectBatch{
		SourceID:    source.ID,
		TriggerType: triggerType,
		Status:      collectBatchStatusRunning,
		FilePath:    logPath,
		FileInode:   uint64(fileInode),
		FileSize:    fileSize,
		OffsetStart: startOffset,
		OffsetEnd:   safeOffset,
		BytesRead:   int64(len(output)),
		LineTotal:   int64(len(lines)),
		StartedAt:   startedAt,
	}

	// 5. 解析完整日志行并转换为数据库模型
	accessLogs := make([]model.NginxAccessLog, 0, len(lines))
	failedSamples := make([]model.NginxParseFailureSample, 0)
	parseFailed := int64(0)
	var failedSample string
	for _, rawLine := range lines {
		log, parseErr := parseNginxLogLineForSource(rawLine.Text, source)
		if parseErr != nil {
			parseFailed++
			if failedSample == "" {
				failedSample = truncateString(rawLine.Text, 300)
			}
			if len(failedSamples) < maxStoredParseFailureLines {
				failedSamples = append(failedSamples, h.newParseFailureSample(source, logPath, uint64(fileInode), rawLine.OffsetStart, rawLine.Text, parseErr))
			}
			continue
		}

		if excludeSuccessfulAgentLogRequest(source, log) {
			continue
		}

		originalRemoteAddr := strings.TrimSpace(log.RemoteAddr)
		realIP, realIPSource := resolveRealClientIP(source, log)
		log.RemoteAddr = realIP

		geoInfo, _ := h.geoSvc.Lookup(log.RemoteAddr)
		uaInfo := h.uaParser.Parse(log.HTTPUserAgent)
		classification := classifyRequestLine(log.Method, log.URI, log.Protocol, log.Status, uaInfo)

		accessLog := model.NginxAccessLog{
			SourceID:           source.ID,
			Timestamp:          log.Timestamp,
			FilePath:           truncateString(logPath, 500),
			FileInode:          uint64(fileInode),
			LineOffset:         rawLine.OffsetStart,
			LineHash:           sha256Hex(rawLine.Text),
			RawHash:            sha256Hex(fmt.Sprintf("%d:%d:%d:%s", source.ID, fileInode, rawLine.OffsetStart, rawLine.Text)),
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
	batch.LineParsed = batch.LineTotal - parseFailed
	batch.LineFailed = parseFailed

	parseFailureRatio := 0.0
	if len(lines) > 0 {
		parseFailureRatio = float64(parseFailed) / float64(len(lines))
	}
	if batch.LineParsed == 0 || parseFailureRatio > maxParseFailureRatio {
		msg := fmt.Sprintf("解析失败率过高: %d/%d", parseFailed, len(lines))
		if failedSample != "" {
			msg = fmt.Sprintf("%s，样例: %s", msg, failedSample)
		}
		if err := h.recordFailedCollectBatch(batch, msg, checkpoint, failedSamples); err != nil {
			return 0, err
		}
		failureRecorded = true
		_ = h.updateSourceFileState(source.ID, checkpoint.FileSize, checkpoint.LastOffset, checkpoint.FileInode, msg)
		return 0, fmt.Errorf("%s", msg)
	}

	insertedLogs := make([]model.NginxAccessLog, 0, len(accessLogs))
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		newLogs, duplicateCount, err := filterDuplicateAccessLogs(tx, source.ID, accessLogs)
		if err != nil {
			return err
		}
		if err := persistCollectBatch(tx, batch, len(newLogs), parseFailed > 0); err != nil {
			return err
		}
		if batch.ID > 0 {
			if err := h.recordParseFailureSamples(tx, batch, failedSamples); err != nil {
				return err
			}
		}
		for i := range newLogs {
			newLogs[i].CollectBatchID = batch.ID
		}
		if len(newLogs) > 0 {
			factLogs, err := h.buildFactAccessLogs(tx, newLogs)
			if err != nil {
				return err
			}
			newFacts, factDuplicateCount, err := filterDuplicateFactLogs(tx, source.ID, factLogs)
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
		insertedLogs = newLogs

		now := time.Now()
		statusMessage := ""
		if parseFailed > 0 {
			statusMessage = fmt.Sprintf("部分日志解析失败: %d/%d", parseFailed, len(lines))
		}
		batch.Status = collectBatchStatusSuccess
		if parseFailed > 0 {
			batch.Status = collectBatchStatusWarning
		}
		batch.LineInserted = int64(len(newLogs))
		batch.LineDuplicate = int64(duplicateCount)
		batch.ErrorMessage = statusMessage
		batch.FinishedAt = &now
		if batch.ID > 0 {
			if err := tx.Save(batch).Error; err != nil {
				return err
			}
		}
		healthStatus := sourceHealthHealthy
		if parseFailed > 0 {
			healthStatus = sourceHealthWarning
		}
		healthBatch := batch
		if batch.ID == 0 {
			healthBatch = nil
		}
		if err := h.saveCollectHealth(tx, source.ID, healthStatus, healthBatch, fileSize, safeOffset, uint64(fileInode), statusMessage, now); err != nil {
			return err
		}
		if err := h.saveCollectCheckpoint(tx, checkpoint, fileSize, safeOffset, uint64(fileInode), checkpointLineHash(lines), now); err != nil {
			return err
		}

		return tx.Model(&model.NginxSource{}).Where("id = ?", source.ID).Updates(map[string]interface{}{
			"last_collect_at":   now,
			"last_collect_logs": len(newLogs),
			"last_file_size":    fileSize,
			"last_file_offset":  safeOffset,
			"last_file_inode":   uint64(fileInode),
			"last_error":        statusMessage,
		}).Error
	}); err != nil {
		failMsg := fmt.Sprintf("保存日志或推进 offset 失败: %v", err)
		_ = h.recordFailedCollectBatch(batch, failMsg, checkpoint)
		failureRecorded = true
		_ = h.updateSourceFileState(source.ID, checkpoint.FileSize, checkpoint.LastOffset, checkpoint.FileInode, failMsg)
		return 0, fmt.Errorf("%s", failMsg)
	}

	// 采集主链路已经双写事实表，聚合按受影响小时/日期重建，避免增量相加导致重复。
	if err := h.rebuildAggregatesForInsertedLogs(source.ID, insertedLogs); err != nil {
		// 统计更新失败不影响日志采集
		fmt.Printf("更新统计数据失败: %v\n", err)
	}

	return len(insertedLogs), nil
}

func determineReadStart(fileSize int64, fileInode uint64, checkpoint *model.NginxCollectCheckpoint) (int64, bool) {
	var lastOffset int64
	var lastInode uint64
	if checkpoint != nil {
		lastOffset = checkpoint.LastOffset
		lastInode = checkpoint.FileInode
	}

	wasRotated := lastInode > 0 && (fileInode != lastInode || fileSize < lastOffset)
	if wasRotated || lastOffset == 0 {
		startOffset := fileSize - maxInitialChunkSize
		if startOffset < 0 {
			startOffset = 0
		}
		return startOffset, wasRotated
	}
	return lastOffset, false
}

func sourceCheckpointIdentity(source *model.NginxSource) string {
	if source == nil {
		return "source:0"
	}
	switch source.Type {
	case model.SourceTypeHost:
		if source.HostID != nil {
			return fmt.Sprintf("host:%d", *source.HostID)
		}
	case model.SourceTypeK8sIngress:
		clusterID := uint(0)
		if source.ClusterID != nil {
			clusterID = *source.ClusterID
		}
		return fmt.Sprintf("k8s:%d:%s:%s:%s", clusterID, source.Namespace, source.K8sPodSelector, source.K8sContainerName)
	}
	return fmt.Sprintf("source:%d", source.ID)
}

func checkpointIdentityHash(identity string) string {
	return sha256Hex(identity)
}

func checkpointFilePathHash(filePath string) string {
	return sha256Hex(filePath)
}

func prepareCollectCheckpointKey(checkpoint *model.NginxCollectCheckpoint) {
	if checkpoint == nil {
		return
	}
	checkpoint.SourceIdentityHash = checkpointIdentityHash(checkpoint.SourceIdentity)
	checkpoint.FilePathHash = checkpointFilePathHash(checkpoint.FilePath)
}

func (h *Handler) getCollectCheckpoint(source *model.NginxSource, logPath string) (*model.NginxCollectCheckpoint, error) {
	identity := sourceCheckpointIdentity(source)
	identityHash := checkpointIdentityHash(identity)
	filePathHash := checkpointFilePathHash(logPath)
	var checkpoint model.NginxCollectCheckpoint
	err := h.db.Where("source_id = ? AND source_identity_hash = ? AND file_path_hash = ?", source.ID, identityHash, filePathHash).First(&checkpoint).Error
	if err == nil {
		prepareCollectCheckpointKey(&checkpoint)
		return &checkpoint, nil
	}
	if err != gorm.ErrRecordNotFound {
		return nil, err
	}

	// Compatibility for deployments that already created checkpoint rows before
	// the hash columns existed.
	err = h.db.Where("source_id = ? AND source_identity = ? AND file_path = ?", source.ID, identity, logPath).First(&checkpoint).Error
	if err == nil {
		prepareCollectCheckpointKey(&checkpoint)
		return &checkpoint, nil
	}
	if err != gorm.ErrRecordNotFound {
		return nil, err
	}

	checkpoint = model.NginxCollectCheckpoint{
		SourceID:       source.ID,
		SourceIdentity: identity,
		FilePath:       logPath,
		FileInode:      source.LastFileInode,
		FileSize:       source.LastFileSize,
		LastOffset:     source.LastFileOffset,
		LastCollectAt:  source.LastCollectAt,
	}
	prepareCollectCheckpointKey(&checkpoint)
	return &checkpoint, nil
}

func (h *Handler) saveCollectCheckpoint(tx *gorm.DB, checkpoint *model.NginxCollectCheckpoint, fileSize, offset int64, inode uint64, lastLineHash string, at time.Time) error {
	if checkpoint == nil {
		return nil
	}
	if at.IsZero() {
		at = time.Now()
	}
	checkpoint.FileSize = fileSize
	checkpoint.LastOffset = offset
	checkpoint.FileInode = inode
	checkpoint.LastLineHash = lastLineHash
	checkpoint.LastCollectAt = &at
	prepareCollectCheckpointKey(checkpoint)

	if checkpoint.ID > 0 {
		return tx.Save(checkpoint).Error
	}
	return tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "source_id"},
			{Name: "source_identity_hash"},
			{Name: "file_path_hash"},
		},
		DoUpdates: clause.AssignmentColumns([]string{
			"file_inode",
			"file_size",
			"last_offset",
			"last_line_hash",
			"last_collect_at",
			"updated_at",
		}),
	}).Create(checkpoint).Error
}

func checkpointLineHash(lines []rawLogLine) string {
	if len(lines) == 0 {
		return ""
	}
	return sha256Hex(lines[len(lines)-1].Text)
}

func (h *Handler) buildFactAccessLogs(tx *gorm.DB, logs []model.NginxAccessLog) ([]model.NginxFactAccessLog, error) {
	facts := make([]model.NginxFactAccessLog, 0, len(logs))
	for _, log := range logs {
		ipID, err := getOrCreateFactIP(tx, log)
		if err != nil {
			return nil, err
		}
		urlID, err := getOrCreateFactURL(tx, log)
		if err != nil {
			return nil, err
		}
		refererID, err := getOrCreateFactReferer(tx, log)
		if err != nil {
			return nil, err
		}
		uaID, err := getOrCreateFactUserAgent(tx, log)
		if err != nil {
			return nil, err
		}

		fact := model.NginxFactAccessLog{
			SourceID:   log.SourceID,
			RemoteUser: log.RemoteUser, Request: log.Request,
			Timestamp:          log.Timestamp,
			CollectBatchID:     log.CollectBatchID,
			FilePath:           log.FilePath,
			FileInode:          log.FileInode,
			LineOffset:         log.LineOffset,
			LineHash:           log.LineHash,
			RawHash:            log.RawHash,
			OriginalRemoteAddr: log.OriginalRemoteAddr,
			RealIPSource:       log.RealIPSource,
			IPID:               ipID,
			URLID:              urlID,
			RefererID:          refererID,
			UAID:               uaID,
			Method:             log.Method,
			Protocol:           log.Protocol,
			Status:             log.Status,
			BodyBytesSent:      log.BodyBytesSent,
			RequestTime:        log.RequestTime,
			UpstreamTime:       log.UpstreamTime,
			IngressName:        log.IngressName,
			ServiceName:        log.ServiceName,
			PodName:            log.PodName,
			IsPV:               isPageAccess(log),
			RequestType:        log.RequestType,
			IsStaticAsset:      log.IsStaticAsset,
			IsAPIRequest:       log.IsAPIRequest,
			IsHealthCheck:      log.IsHealthCheck,
			IsBot:              log.IsBot,
			BotName:            log.BotName,
			CreatedAt:          log.CreatedAt,
		}
		fact.SecurityEventType = securityEventTypeForAccessLog(log)
		fact.IncludeInPV = includeFactInPV(&fact)
		fact.IncludeInSession = includeFactInSession(&fact)
		fact.IncludeInSecurityStats = includeFactInSecurityStats(&fact)
		fact.IncludeInErrorStats = includeFactInErrorStats(&fact)
		facts = append(facts, fact)
	}
	return facts, nil
}

func getOrCreateFactIP(tx *gorm.DB, log model.NginxAccessLog) (uint64, error) {
	ip := strings.TrimSpace(log.RemoteAddr)
	if ip == "" {
		return 0, nil
	}
	var dim model.NginxDimIP
	err := tx.Where("ip_address = ?", ip).First(&dim).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return 0, err
	}
	if err == gorm.ErrRecordNotFound {
		dim = model.NginxDimIP{
			IPAddress: ip,
			Country:   truncateString(log.Country, 50),
			Province:  truncateString(log.Province, 50),
			City:      truncateString(log.City, 50),
			ISP:       truncateString(log.ISP, 100),
			IsBot:     log.IsBot,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "ip_address"}},
			DoNothing: true,
		}).Create(&dim).Error; err != nil {
			return 0, err
		}
		if dim.ID == 0 {
			if err := tx.Where("ip_address = ?", ip).First(&dim).Error; err != nil {
				return 0, err
			}
		}
		return dim.ID, nil
	}

	updates := map[string]interface{}{}
	if dim.Country == "" && log.Country != "" {
		updates["country"] = truncateString(log.Country, 50)
	}
	if dim.Province == "" && log.Province != "" {
		updates["province"] = truncateString(log.Province, 50)
	}
	if dim.City == "" && log.City != "" {
		updates["city"] = truncateString(log.City, 50)
	}
	if dim.ISP == "" && log.ISP != "" {
		updates["isp"] = truncateString(log.ISP, 100)
	}
	if log.IsBot && !dim.IsBot {
		updates["is_bot"] = true
	}
	if len(updates) > 0 {
		updates["updated_at"] = time.Now()
		if err := tx.Model(&model.NginxDimIP{}).Where("id = ?", dim.ID).Updates(updates).Error; err != nil {
			return 0, err
		}
	}
	return dim.ID, nil
}

func getOrCreateFactURL(tx *gorm.DB, log model.NginxAccessLog) (uint64, error) {
	uri := strings.TrimSpace(log.URI)
	if uri == "" {
		return 0, nil
	}
	host := truncateString(log.Host, 255)
	urlHash := service.HashString(uri + "|" + host)
	var dim model.NginxDimURL
	err := tx.Where("url_hash = ?", urlHash).First(&dim).Error
	if err == nil {
		return dim.ID, nil
	}
	if err != gorm.ErrRecordNotFound {
		return 0, err
	}
	dim = model.NginxDimURL{
		URLHash:       urlHash,
		URLPath:       truncateString(uri, 2000),
		URLNormalized: truncateString(service.NormalizeURL(uri), 500),
		Host:          host,
		CreatedAt:     time.Now(),
	}
	if err := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "url_hash"}},
		DoNothing: true,
	}).Create(&dim).Error; err != nil {
		return 0, err
	}
	if dim.ID == 0 {
		if err := tx.Where("url_hash = ?", urlHash).First(&dim).Error; err != nil {
			return 0, err
		}
	}
	return dim.ID, nil
}

func getOrCreateFactReferer(tx *gorm.DB, log model.NginxAccessLog) (uint64, error) {
	referer := strings.TrimSpace(log.HTTPReferer)
	if referer == "" || referer == "-" {
		return 0, nil
	}
	refererHash := service.HashString(referer)
	var dim model.NginxDimReferer
	err := tx.Where("referer_hash = ?", refererHash).First(&dim).Error
	if err == nil {
		return dim.ID, nil
	}
	if err != gorm.ErrRecordNotFound {
		return 0, err
	}
	dim = model.NginxDimReferer{
		RefererHash:   refererHash,
		RefererURL:    truncateString(referer, 2000),
		RefererDomain: truncateString(service.ExtractRefererDomain(referer), 255),
		RefererType:   service.ClassifyReferer(referer),
		CreatedAt:     time.Now(),
	}
	if err := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "referer_hash"}},
		DoNothing: true,
	}).Create(&dim).Error; err != nil {
		return 0, err
	}
	if dim.ID == 0 {
		if err := tx.Where("referer_hash = ?", refererHash).First(&dim).Error; err != nil {
			return 0, err
		}
	}
	return dim.ID, nil
}

func getOrCreateFactUserAgent(tx *gorm.DB, log model.NginxAccessLog) (uint64, error) {
	userAgent := strings.TrimSpace(log.HTTPUserAgent)
	if userAgent == "" || userAgent == "-" {
		return 0, nil
	}
	uaHash := service.HashString(userAgent)
	var dim model.NginxDimUserAgent
	err := tx.Where("ua_hash = ?", uaHash).First(&dim).Error
	if err == nil {
		return dim.ID, nil
	}
	if err != gorm.ErrRecordNotFound {
		return 0, err
	}
	dim = model.NginxDimUserAgent{
		UAHash:         uaHash,
		UserAgent:      truncateString(userAgent, 500),
		Browser:        truncateString(log.Browser, 50),
		BrowserVersion: truncateString(log.BrowserVersion, 20),
		OS:             truncateString(log.OS, 50),
		OSVersion:      truncateString(log.OSVersion, 20),
		DeviceType:     truncateString(log.DeviceType, 20),
		IsBot:          log.IsBot,
		CreatedAt:      time.Now(),
	}
	if err := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "ua_hash"}},
		DoNothing: true,
	}).Create(&dim).Error; err != nil {
		return 0, err
	}
	if dim.ID == 0 {
		if err := tx.Where("ua_hash = ?", uaHash).First(&dim).Error; err != nil {
			return 0, err
		}
	}
	return dim.ID, nil
}

func (h *Handler) recordNoopCollect(sourceID uint, checkpoint *model.NginxCollectCheckpoint, fileSize, offset int64, inode uint64, trigger ...string) error {
	now := time.Now()
	return h.db.Transaction(func(tx *gorm.DB) error {
		lastLineHash := ""
		if checkpoint != nil && checkpoint.FileInode == inode && checkpoint.LastOffset == offset {
			lastLineHash = checkpoint.LastLineHash
		}
		if err := h.saveCollectCheckpoint(tx, checkpoint, fileSize, offset, inode, lastLineHash, now); err != nil {
			return err
		}
		if err := tx.Model(&model.NginxSource{}).Where("id = ?", sourceID).Updates(map[string]interface{}{
			"last_collect_at":   now,
			"last_collect_logs": 0,
			"last_file_size":    fileSize,
			"last_file_offset":  offset,
			"last_file_inode":   inode,
			"last_error":        "",
		}).Error; err != nil {
			return err
		}
		var batch *model.NginxCollectBatch
		if len(trigger) > 0 && trigger[0] == collectTriggerManual {
			batch = &model.NginxCollectBatch{SourceID: sourceID, TriggerType: collectTriggerManual, Status: collectBatchStatusSuccess, FileInode: inode, FileSize: fileSize, OffsetStart: offset, OffsetEnd: offset, StartedAt: now, FinishedAt: &now}
			if err := tx.Create(batch).Error; err != nil {
				return err
			}
		}
		return h.saveCollectHealth(tx, sourceID, sourceHealthHealthy, batch, fileSize, offset, inode, "", now)
	})
}

func (h *Handler) recordCollectFailure(sourceID uint, message string) error {
	now := time.Now()
	if err := h.saveCollectHealth(h.db, sourceID, sourceHealthFailed, nil, 0, 0, 0, message, now); err != nil {
		return err
	}
	return h.db.Model(&model.NginxSource{}).Where("id = ?", sourceID).Updates(map[string]interface{}{
		"last_collect_at": now,
		"last_error":      truncateString(message, 500),
	}).Error
}

func (h *Handler) saveCollectHealth(tx *gorm.DB, sourceID uint, status string, batch *model.NginxCollectBatch, fileSize, offset int64, inode uint64, message string, at time.Time) error {
	if at.IsZero() {
		at = time.Now()
	}

	var health model.NginxSourceHealth
	err := tx.Where("source_id = ?", sourceID).First(&health).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return err
	}
	if err == gorm.ErrRecordNotFound {
		health = model.NginxSourceHealth{SourceID: sourceID}
	}

	health.Status = status
	health.LastCollectAt = &at
	if status == sourceHealthFailed {
		health.LastFailureAt = &at
		health.ConsecutiveFailures++
	} else {
		health.LastSuccessAt = &at
		health.ConsecutiveFailures = 0
	}
	if batch != nil {
		health.LastBatchID = batch.ID
		health.LastBytesRead = batch.BytesRead
		health.LastLineTotal = batch.LineTotal
		health.LastLineParsed = batch.LineParsed
		health.LastLineInserted = batch.LineInserted
		health.LastLineDuplicate = batch.LineDuplicate
		health.LastLineFailed = batch.LineFailed
		if batch.LineTotal > 0 {
			health.ParseFailureRate = float64(batch.LineFailed) / float64(batch.LineTotal)
		} else {
			health.ParseFailureRate = 0
		}
	} else if status == sourceHealthFailed {
		health.LastBytesRead = 0
		health.LastLineTotal = 0
		health.LastLineParsed = 0
		health.LastLineInserted = 0
		health.LastLineDuplicate = 0
		health.LastLineFailed = 0
		health.ParseFailureRate = 0
	}
	if batch != nil || status != sourceHealthFailed || fileSize > 0 || offset > 0 || inode > 0 {
		health.LogFileSize = fileSize
		health.CurrentOffset = offset
		health.CurrentInode = inode
	}
	health.LastError = truncateString(message, 1000)
	health.CollectDelaySeconds = 0

	return tx.Save(&health).Error
}

func (h *Handler) acquireCollectLock(sourceID uint) (string, error) {
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "opshub"
	}
	owner := fmt.Sprintf("%s:%d:%d", hostname, os.Getpid(), time.Now().UnixNano())
	now := time.Now()
	lock := &model.NginxCollectLock{
		SourceID:    sourceID,
		LockOwner:   owner,
		LockedAt:    now,
		ExpiresAt:   now.Add(30 * time.Minute),
		HeartbeatAt: now,
	}

	if err := h.db.Create(lock).Error; err == nil {
		return owner, nil
	}

	res := h.db.Model(&model.NginxCollectLock{}).
		Where("source_id = ? AND expires_at < ?", sourceID, now).
		Updates(map[string]interface{}{
			"lock_owner":   owner,
			"locked_at":    now,
			"expires_at":   lock.ExpiresAt,
			"heartbeat_at": now,
		})
	if res.Error != nil {
		return "", fmt.Errorf("获取采集锁失败: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return "", fmt.Errorf("数据源 %d 正在采集中，请稍后再试", sourceID)
	}
	return owner, nil
}

func (h *Handler) releaseCollectLock(sourceID uint, owner string) {
	h.db.Where("source_id = ? AND lock_owner = ?", sourceID, owner).Delete(&model.NginxCollectLock{})
}

func validateRemoteLogPath(path string) error {
	if path == "" {
		return fmt.Errorf("日志路径不能为空")
	}
	if !strings.HasPrefix(path, "/") {
		return fmt.Errorf("日志路径必须是绝对路径")
	}
	if strings.Contains(path, "\x00") || strings.ContainsAny(path, "\r\n") {
		return fmt.Errorf("日志路径不能包含控制字符")
	}
	for _, part := range strings.Split(path, "/") {
		if part == ".." {
			return fmt.Errorf("日志路径不能包含 ..")
		}
	}
	if strings.ContainsAny(path, ";|&<>") {
		return fmt.Errorf("日志路径不能包含 shell 控制符")
	}
	if strings.Contains(path, "$(") || strings.Contains(path, "`") {
		return fmt.Errorf("日志路径不能包含 shell 执行结构")
	}
	return nil
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func splitCompleteLogLines(data []byte, startOffset int64, dropFirstPartial bool) ([]rawLogLine, int64) {
	lines := make([]rawLogLine, 0)
	pos := 0
	nextOffset := startOffset

	if dropFirstPartial {
		firstNewline := -1
		for i, b := range data {
			if b == '\n' {
				firstNewline = i
				break
			}
		}
		if firstNewline < 0 {
			return lines, nextOffset
		}
		pos = firstNewline + 1
		nextOffset = startOffset + int64(pos)
	}

	for pos < len(data) {
		lineStart := pos
		newline := -1
		for i := pos; i < len(data); i++ {
			if data[i] == '\n' {
				newline = i
				break
			}
		}
		if newline < 0 {
			break
		}

		lineBytes := data[lineStart:newline]
		if len(lineBytes) > 0 && lineBytes[len(lineBytes)-1] == '\r' {
			lineBytes = lineBytes[:len(lineBytes)-1]
		}
		lineOffsetStart := startOffset + int64(lineStart)
		lineOffsetEnd := startOffset + int64(newline) + 1
		if strings.TrimSpace(string(lineBytes)) != "" {
			lines = append(lines, rawLogLine{
				Text:        string(lineBytes),
				OffsetStart: lineOffsetStart,
				OffsetEnd:   lineOffsetEnd,
			})
		}
		nextOffset = lineOffsetEnd
		pos = newline + 1
	}

	return lines, nextOffset
}

func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func filterDuplicateAccessLogs(tx *gorm.DB, sourceID uint, logs []model.NginxAccessLog) ([]model.NginxAccessLog, int, error) {
	if len(logs) == 0 {
		return logs, 0, nil
	}

	hashes := make([]string, 0, len(logs))
	for _, log := range logs {
		if log.RawHash != "" {
			hashes = append(hashes, log.RawHash)
		}
	}
	if len(hashes) == 0 {
		return logs, 0, nil
	}

	existing, err := pluckExistingRawHashes(tx, &model.NginxFactAccessLog{}, sourceID, hashes)
	if err != nil {
		return nil, 0, err
	}
	legacyEnabled, err := repository.LegacyHistoryReadable(tx)
	if err != nil {
		return nil, 0, err
	}
	if legacyEnabled {
		legacy, err := pluckExistingRawHashes(tx, &model.NginxAccessLog{}, sourceID, hashes)
		if err != nil {
			return nil, 0, err
		}
		existing = append(existing, legacy...)
	}

	existingSet := make(map[string]struct{}, len(existing))
	for _, hash := range existing {
		existingSet[hash] = struct{}{}
	}

	newLogs := make([]model.NginxAccessLog, 0, len(logs))
	duplicateCount := 0
	seenInBatch := make(map[string]struct{}, len(logs))
	for _, log := range logs {
		if _, ok := existingSet[log.RawHash]; ok {
			duplicateCount++
			continue
		}
		if log.RawHash != "" {
			if _, ok := seenInBatch[log.RawHash]; ok {
				duplicateCount++
				continue
			}
			seenInBatch[log.RawHash] = struct{}{}
		}
		newLogs = append(newLogs, log)
	}

	return newLogs, duplicateCount, nil
}

func filterDuplicateFactLogs(tx *gorm.DB, sourceID uint, logs []model.NginxFactAccessLog) ([]model.NginxFactAccessLog, int, error) {
	if len(logs) == 0 {
		return logs, 0, nil
	}

	hashes := make([]string, 0, len(logs))
	for _, log := range logs {
		if log.RawHash != "" {
			hashes = append(hashes, log.RawHash)
		}
	}
	if len(hashes) == 0 {
		return logs, 0, nil
	}

	existing, err := pluckExistingRawHashes(tx, &model.NginxFactAccessLog{}, sourceID, hashes)
	if err != nil {
		return nil, 0, err
	}

	existingSet := make(map[string]struct{}, len(existing))
	for _, hash := range existing {
		existingSet[hash] = struct{}{}
	}

	newLogs := make([]model.NginxFactAccessLog, 0, len(logs))
	duplicateCount := 0
	seenInBatch := make(map[string]struct{}, len(logs))
	for _, log := range logs {
		if _, ok := existingSet[log.RawHash]; ok {
			duplicateCount++
			continue
		}
		if log.RawHash != "" {
			if _, ok := seenInBatch[log.RawHash]; ok {
				duplicateCount++
				continue
			}
			seenInBatch[log.RawHash] = struct{}{}
		}
		newLogs = append(newLogs, log)
	}
	return newLogs, duplicateCount, nil
}

func pluckExistingRawHashes(tx *gorm.DB, tableModel any, sourceID uint, hashes []string) ([]string, error) {
	existing := make([]string, 0)
	for _, chunk := range chunkDuplicateHashLookup(hashes) {
		var chunkExisting []string
		if err := tx.Model(tableModel).
			Where("source_id = ? AND raw_hash IN ?", sourceID, chunk).
			Pluck("raw_hash", &chunkExisting).Error; err != nil {
			return nil, err
		}
		existing = append(existing, chunkExisting...)
	}
	return existing, nil
}

func chunkDuplicateHashLookup(hashes []string) [][]string {
	if len(hashes) == 0 {
		return nil
	}
	chunkSize := duplicateHashLookupBatchSize
	if chunkSize <= 0 {
		chunkSize = 10000
	}

	chunks := make([][]string, 0, (len(hashes)+chunkSize-1)/chunkSize)
	for start := 0; start < len(hashes); start += chunkSize {
		end := start + chunkSize
		if end > len(hashes) {
			end = len(hashes)
		}
		chunks = append(chunks, hashes[start:end])
	}
	return chunks
}

func (h *Handler) recordFailedCollectBatch(batch *model.NginxCollectBatch, message string, checkpoint *model.NginxCollectCheckpoint, samples ...[]model.NginxParseFailureSample) error {
	now := time.Now()
	failedBatch := *batch
	failedBatch.ID = 0
	failedBatch.Status = collectBatchStatusFailed
	failedBatch.ErrorMessage = truncateString(message, 1000)
	failedBatch.FinishedAt = &now
	healthFileSize := failedBatch.FileSize
	healthOffset := failedBatch.OffsetStart
	healthInode := failedBatch.FileInode
	if checkpoint != nil {
		healthFileSize = checkpoint.FileSize
		healthOffset = checkpoint.LastOffset
		healthInode = checkpoint.FileInode
	}
	return h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&failedBatch).Error; err != nil {
			return err
		}
		if len(samples) > 0 {
			if err := h.recordParseFailureSamples(tx, &failedBatch, samples[0]); err != nil {
				return err
			}
		}
		return h.saveCollectHealth(tx, failedBatch.SourceID, sourceHealthFailed, &failedBatch, healthFileSize, healthOffset, healthInode, message, now)
	})
}

func (h *Handler) updateSourceFileState(sourceID uint, fileSize, offset int64, inode uint64, lastError string) error {
	now := time.Now()
	return h.db.Model(&model.NginxSource{}).Where("id = ?", sourceID).Updates(map[string]interface{}{
		"last_collect_at":  now,
		"last_file_size":   fileSize,
		"last_file_offset": offset,
		"last_file_inode":  inode,
		"last_error":       truncateString(lastError, 500),
	}).Error
}

type requestClassification struct {
	RequestType   string
	IsStaticAsset bool
	IsAPIRequest  bool
	IsHealthCheck bool
	IsBot         bool
	BotName       string
}

func classifyRequest(uri string, status int, uaInfo service.UAInfo) requestClassification {
	return classifyRequestLine("", uri, "", status, uaInfo)
}

func classifyRequestLine(method, uri, protocol string, status int, uaInfo service.UAInfo) requestClassification {
	method = strings.ToUpper(strings.TrimSpace(strings.ToValidUTF8(method, "")))
	protocol = strings.TrimSpace(strings.ToValidUTF8(protocol, ""))
	uriLower := strings.ToLower(strings.TrimSpace(strings.ToValidUTF8(uri, "")))
	classification := requestClassification{
		RequestType: "page",
		IsBot:       uaInfo.IsBot,
	}

	if isMalformedRequestLine(method, uriLower, protocol) {
		if status >= 400 {
			classification.RequestType = "bad_request"
		} else {
			classification.RequestType = "other"
		}
		if uaInfo.IsBot {
			classification.IsBot = true
			classification.BotName = uaInfo.Browser
		}
		return classification
	}

	if uriLower == "" {
		if status >= 400 {
			classification.RequestType = "bad_request"
		} else {
			classification.RequestType = "other"
		}
		return classification
	}

	if uaInfo.IsBot {
		classification.RequestType = "bot"
		classification.BotName = uaInfo.Browser
	}

	staticExtensions := []string{".css", ".js", ".png", ".jpg", ".jpeg", ".gif", ".ico", ".svg", ".woff", ".woff2", ".ttf", ".eot", ".map", ".mp4", ".webp"}
	for _, ext := range staticExtensions {
		if strings.HasSuffix(uriLower, ext) {
			classification.IsStaticAsset = true
			if !classification.IsBot {
				classification.RequestType = "static"
			}
			return classification
		}
	}

	if strings.HasPrefix(uriLower, "/api") || strings.Contains(uriLower, "/api/") || strings.HasPrefix(uriLower, "/openapi") {
		classification.IsAPIRequest = true
		if !classification.IsBot {
			classification.RequestType = "api"
		}
		return classification
	}

	healthPaths := []string{"/health", "/ping", "/ready", "/live", "/metrics", "/status"}
	for _, hp := range healthPaths {
		if strings.HasPrefix(uriLower, hp) {
			classification.IsHealthCheck = true
			if !classification.IsBot {
				classification.RequestType = "healthcheck"
			}
			return classification
		}
	}

	if status == 400 {
		classification.RequestType = "bad_request"
	} else if status < 200 || status >= 400 {
		classification.RequestType = "other"
	}
	return classification
}

func isMalformedRequestLine(method, uri, protocol string) bool {
	if method == "" && uri == "" && protocol == "" {
		return false
	}
	if uri == "*" {
		return true
	}
	if strings.HasPrefix(uri, "http://") || strings.HasPrefix(uri, "https://") {
		return true
	}
	if method == "PRI" {
		return true
	}
	if method == "CONNECT" {
		return true
	}
	if method != "" && !isKnownHTTPMethod(method) {
		return true
	}
	if protocol != "" && !strings.HasPrefix(protocol, "HTTP/") {
		return true
	}
	return false
}

func isKnownHTTPMethod(method string) bool {
	switch method {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "TRACE":
		return true
	default:
		return false
	}
}

// updateStats 更新统计数据
// parseNginxLogs 解析Nginx日志
func parseNginxLogs(logContent string, format string) []NginxLogEntry {
	var logs []NginxLogEntry

	scanner := bufio.NewScanner(strings.NewReader(logContent))
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		entry, err := parseNginxLogLine(line, format)
		if err != nil {
			// 解析失败，跳过这行
			continue
		}

		logs = append(logs, entry)
	}

	return logs
}

// parseNginxLogLine 解析单行Nginx日志
func parseNginxLogLine(line string, format string) (NginxLogEntry, error) {
	entry, err := nginxparser.ParseLine(line, nginxparser.Config{Format: format})
	if err != nil {
		return NginxLogEntry{}, err
	}
	return nginxParserEntryToServerEntry(entry), nil
}

func parseNginxLogLineForSource(line string, source *model.NginxSource) (NginxLogEntry, error) {
	if source == nil {
		return parseNginxLogLine(line, "combined")
	}
	format := strings.TrimSpace(source.LogFormat)
	if format == "" {
		format = "combined"
	}
	entry, err := nginxparser.ParseLine(line, nginxparser.Config{
		Format:           format,
		FormatText:       parserFormatText(source),
		JSONMapping:      parserJSONMapping(source),
		VisitorKeyHeader: strings.TrimSpace(source.VisitorKeyHeader),
		VisitorKeyCookie: strings.TrimSpace(source.VisitorKeyCookie),
	})
	if err != nil {
		return NginxLogEntry{}, err
	}
	return nginxParserEntryToServerEntry(entry), nil
}

func nginxParserEntryToServerEntry(entry nginxparser.Entry) NginxLogEntry {
	return NginxLogEntry{
		Timestamp:       entry.Timestamp,
		RemoteAddr:      entry.RemoteAddr,
		RemoteUser:      entry.RemoteUser,
		Request:         entry.Request,
		Method:          entry.Method,
		URI:             entry.URI,
		Protocol:        entry.Protocol,
		Status:          entry.Status,
		BodyBytesSent:   entry.BodyBytesSent,
		HTTPReferer:     entry.HTTPReferer,
		HTTPUserAgent:   entry.HTTPUserAgent,
		RequestTime:     entry.RequestTime,
		UpstreamTime:    entry.UpstreamTime,
		Host:            entry.Host,
		XForwardedFor:   entry.XForwardedFor,
		XRealIP:         entry.XRealIP,
		CFConnectingIP:  entry.CFConnectingIP,
		TrueClientIP:    entry.TrueClientIP,
		XClientIP:       entry.XClientIP,
		VisitorKeyValue: entry.VisitorKeyValue,
		IngressName:     entry.IngressName,
		ServiceName:     entry.ServiceName,
		PodName:         entry.PodName,
	}
}

func parserFormatText(source *model.NginxSource) string {
	if source == nil || strings.ToLower(strings.TrimSpace(source.LogFormat)) == "json" {
		return ""
	}
	return strings.TrimSpace(source.LogFormatConfig)
}

func parserJSONMapping(source *model.NginxSource) string {
	if source == nil || strings.ToLower(strings.TrimSpace(source.LogFormat)) != "json" {
		return ""
	}
	return strings.TrimSpace(source.LogFormatConfig)
}

func parseCustomLogFormatLine(line string, formatText string) (NginxLogEntry, error) {
	body := extractNginxLogFormatBody(formatText)
	if body == "" {
		return NginxLogEntry{}, fmt.Errorf("自定义 log_format 为空")
	}
	pattern, err := compileNginxLogFormatPattern(body)
	if err != nil {
		return NginxLogEntry{}, err
	}
	matches := pattern.FindStringSubmatch(line)
	if matches == nil {
		return NginxLogEntry{}, fmt.Errorf("自定义 log_format 无法匹配样例日志")
	}
	values := map[string]string{}
	for i, name := range pattern.SubexpNames() {
		if i == 0 || name == "" || i >= len(matches) {
			continue
		}
		values[name] = matches[i]
	}
	return buildEntryFromCustomValues(values)
}

func extractNginxLogFormatBody(formatText string) string {
	text := strings.TrimSpace(formatText)
	if text == "" {
		return ""
	}
	text = strings.TrimSuffix(text, ";")
	extractedFromStatement := false
	if strings.HasPrefix(text, "log_format") {
		firstQuote := strings.IndexAny(text, "'\"")
		lastQuote := strings.LastIndexAny(text, "'\"")
		if firstQuote >= 0 && lastQuote > firstQuote {
			text = text[firstQuote+1 : lastQuote]
			extractedFromStatement = true
		}
	}
	if !extractedFromStatement {
		text = strings.Trim(text, "'\"")
	}
	return strings.TrimSpace(text)
}

func compileNginxLogFormatPattern(formatText string) (*regexp.Regexp, error) {
	var pattern strings.Builder
	pattern.WriteString("^")
	varName := regexp.MustCompile(`^\$[A-Za-z0-9_]+`)
	for i := 0; i < len(formatText); {
		remaining := formatText[i:]
		if match := varName.FindString(remaining); match != "" {
			name := strings.TrimPrefix(match, "$")
			pattern.WriteString(customLogVarPattern(name))
			i += len(match)
			continue
		}
		ch := formatText[i]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			for i < len(formatText) && (formatText[i] == ' ' || formatText[i] == '\t' || formatText[i] == '\n' || formatText[i] == '\r') {
				i++
			}
			pattern.WriteString(`\s+`)
			continue
		}
		pattern.WriteString(regexp.QuoteMeta(string(ch)))
		i++
	}
	pattern.WriteString("$")
	compiled, err := regexp.Compile(pattern.String())
	if err != nil {
		return nil, fmt.Errorf("编译自定义 log_format 失败: %w", err)
	}
	return compiled, nil
}

func customLogVarPattern(name string) string {
	if strings.HasPrefix(name, "http_") || strings.HasPrefix(name, "cookie_") {
		return fmt.Sprintf(`(?P<%s>[^"]*)`, name)
	}
	switch name {
	case "time_local":
		return `(?P<time_local>[^\]]+)`
	case "request":
		return `(?P<request>[^"]*)`
	case "status":
		return `(?P<status>\d{3})`
	case "body_bytes_sent", "bytes_sent", "bytes":
		return fmt.Sprintf(`(?P<%s>\d+|-)`, name)
	case "request_time":
		return fmt.Sprintf(`(?P<%s>[\d.]+|-)`, name)
	case "upstream_response_time":
		return fmt.Sprintf(`(?P<%s>[\d.,:]+|-)`, name)
	case "http_referer", "http_user_agent", "http_x_forwarded_for", "http_x_real_ip", "http_cf_connecting_ip", "http_true_client_ip", "http_x_client_ip":
		return fmt.Sprintf(`(?P<%s>[^"]*)`, name)
	case "remote_addr", "remote_user", "host", "server_name", "request_method", "request_uri", "server_protocol":
		return fmt.Sprintf(`(?P<%s>\S+)`, name)
	default:
		return fmt.Sprintf(`(?P<%s>\S+|-)`, name)
	}
}

func buildEntryFromCustomValues(values map[string]string) (NginxLogEntry, error) {
	entry := NginxLogEntry{}
	timeStr := firstNonEmpty(values["time_local"], values["time"], values["@timestamp"])
	if timeStr == "" {
		return entry, fmt.Errorf("自定义 log_format 缺少时间字段")
	}
	var parseErr error
	for _, layout := range []string{
		"02/Jan/2006:15:04:05 -0700",
		"02/Jan/2006:15:04:05",
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02 15:04:05",
	} {
		var parsed time.Time
		if strings.Contains(layout, "-0700") || strings.Contains(layout, "Z07:00") {
			parsed, parseErr = time.Parse(layout, timeStr)
			if parseErr == nil {
				entry.Timestamp = parsed.Local()
				break
			}
		} else {
			parsed, parseErr = time.ParseInLocation(layout, timeStr, time.Local)
			if parseErr == nil {
				entry.Timestamp = parsed
				break
			}
		}
	}
	if entry.Timestamp.IsZero() {
		return entry, fmt.Errorf("解析时间失败: %w", parseErr)
	}

	entry.RemoteAddr = cleanLogValue(values["remote_addr"])
	entry.RemoteUser = cleanLogValue(values["remote_user"])
	entry.Request = cleanLogValue(values["request"])
	if entry.Request != "" {
		parts := strings.SplitN(entry.Request, " ", 3)
		if len(parts) >= 2 {
			entry.Method = parts[0]
			entry.URI = parts[1]
			if len(parts) >= 3 {
				entry.Protocol = parts[2]
			}
		}
	} else {
		entry.Method = cleanLogValue(values["request_method"])
		entry.URI = cleanLogValue(values["request_uri"])
		entry.Protocol = cleanLogValue(values["server_protocol"])
		entry.Request = strings.TrimSpace(entry.Method + " " + entry.URI + " " + entry.Protocol)
	}
	entry.Status, _ = strconv.Atoi(cleanLogValue(values["status"]))
	entry.BodyBytesSent = parseLogInt64(firstNonEmpty(values["body_bytes_sent"], values["bytes_sent"], values["bytes"]))
	entry.HTTPReferer = cleanLogValue(values["http_referer"])
	entry.HTTPUserAgent = cleanLogValue(values["http_user_agent"])
	entry.XForwardedFor = cleanLogValue(values["http_x_forwarded_for"])
	entry.XRealIP = cleanLogValue(values["http_x_real_ip"])
	entry.CFConnectingIP = cleanLogValue(values["http_cf_connecting_ip"])
	entry.TrueClientIP = cleanLogValue(values["http_true_client_ip"])
	entry.XClientIP = cleanLogValue(values["http_x_client_ip"])
	entry.VisitorKeyValue = firstNonEmpty(
		cleanLogValue(values["visitor_key"]),
		cleanLogValue(values["http_x_visitor_id"]),
		cleanLogValue(values["http_x_session_id"]),
		cleanLogValue(values["http_x_user_id"]),
		cleanLogValue(values["cookie_visitor_id"]),
		cleanLogValue(values["cookie_session"]),
		cleanLogValue(values["cookie_sid"]),
		extractCookieValue(cleanLogValue(values["http_cookie"]), "visitor_id"),
		extractCookieValue(cleanLogValue(values["http_cookie"]), "session"),
		extractCookieValue(cleanLogValue(values["http_cookie"]), "sid"),
	)
	entry.RequestTime = parseLogFloat(values["request_time"])
	entry.UpstreamTime = parseLogFloatMax(values["upstream_response_time"])
	entry.Host = firstNonEmpty(cleanLogValue(values["host"]), cleanLogValue(values["server_name"]), extractHost(entry.URI, entry.HTTPReferer))
	if entry.RemoteAddr == "" || entry.Status == 0 || (entry.URI == "" && entry.Status < 400) {
		return entry, fmt.Errorf("自定义 log_format 缺少 remote_addr/status/request_uri 等必要字段")
	}
	return entry, nil
}

func cleanLogValue(value string) string {
	value = strings.TrimSpace(value)
	value = strings.Trim(value, `"`)
	if value == "-" {
		return ""
	}
	return value
}

func parseLogInt64(value string) int64 {
	value = cleanLogValue(value)
	if value == "" {
		return 0
	}
	parsed, _ := strconv.ParseInt(value, 10, 64)
	return parsed
}

func parseLogFloat(value string) float64 {
	return parseLogFloatValue(value, false)
}

func parseLogFloatMax(value string) float64 {
	return parseLogFloatValue(value, true)
}

func parseLogFloatValue(value string, useMax bool) float64 {
	value = cleanLogValue(value)
	if value == "" {
		return 0
	}
	parts := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ':' || r == ' ' || r == '\t'
	})
	var result float64
	found := false
	for _, part := range parts {
		part = cleanLogValue(part)
		if part == "" {
			continue
		}
		parsed, err := strconv.ParseFloat(part, 64)
		if err != nil {
			continue
		}
		if !useMax {
			return parsed
		}
		if !found || parsed > result {
			result = parsed
			found = true
		}
	}
	return result
}

func firstNonNil(values ...any) any {
	for _, value := range values {
		if value == nil {
			continue
		}
		if cleanLogValue(jsonString(value)) == "" {
			continue
		}
		return value
	}
	return nil
}

func jsonString(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case json.Number:
		return v.String()
	default:
		return fmt.Sprint(v)
	}
}

func jsonInt(value any) int {
	parsed, _ := strconv.Atoi(cleanLogValue(jsonString(value)))
	return parsed
}

func jsonInt64(value any) int64 {
	return parseLogInt64(jsonString(value))
}

func jsonFloat(value any) float64 {
	return parseLogFloat(jsonString(value))
}

func jsonFloatMax(value any) float64 {
	return parseLogFloatMax(jsonString(value))
}

func extractCookieValue(cookieHeader string, name string) string {
	cookieHeader = strings.TrimSpace(cookieHeader)
	name = strings.TrimSpace(name)
	if cookieHeader == "" || name == "" {
		return ""
	}
	parts := strings.Split(cookieHeader, ";")
	for _, part := range parts {
		pair := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(pair) != 2 {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(pair[0]), name) {
			return strings.TrimSpace(pair[1])
		}
	}
	return ""
}

// parseJSONLogEntry 解析 JSON 格式的 Nginx 日志
func parseJSONLogEntry(line string) (NginxLogEntry, error) {
	var entry NginxLogEntry

	// JSON 日志结构（支持常见的 JSON 日志格式）
	type JSONLog struct {
		TimeLocal          string `json:"time_local"`
		Time               string `json:"time"`       // 备用时间字段
		Timestamp          string `json:"@timestamp"` // 备用时间字段
		RemoteAddr         string `json:"remote_addr"`
		ClientIP           string `json:"client_ip"` // 备用 IP 字段
		RemoteUser         string `json:"remote_user"`
		Request            string `json:"request"`
		RequestMethod      string `json:"request_method"` // 备用方法字段
		RequestURI         string `json:"request_uri"`    // 备用 URI 字段
		Status             any    `json:"status"`
		StatusStr          any    `json:"status_code"` // 备用状态码字段（字符串）
		Bytes              any    `json:"bytes"`
		BodyBytes          any    `json:"body_bytes_sent"`
		BytesSent          any    `json:"bytes_sent"` // 备用字节字段
		Referer            string `json:"referer"`
		HTTPReferer        string `json:"http_referer"` // 备用 referer 字段
		UserAgent          string `json:"user_agent"`
		HTTPUserAgent      string `json:"http_user_agent"` // 备用 UA 字段
		RequestTime        any    `json:"request_time"`
		UpstreamTime       any    `json:"upstream_time"`
		UpstreamRespTime   any    `json:"upstream_response_time"`
		Host               string `json:"host"`
		ServerName         string `json:"server_name"` // 备用 host 字段
		XForwarded         string `json:"x_forwarded"`
		XForwardedFor      string `json:"x_forwarded_for"`
		HTTPXForwardedFor  string `json:"http_x_forwarded_for"`
		XFF                string `json:"xff"`
		XRealIP            string `json:"x_real_ip"`
		HTTPXRealIP        string `json:"http_x_real_ip"`
		CFConnectingIP     string `json:"cf_connecting_ip"`
		HTTPCFConnectingIP string `json:"http_cf_connecting_ip"`
		TrueClientIP       string `json:"true_client_ip"`
		HTTPTrueClientIP   string `json:"http_true_client_ip"`
		XClientIP          string `json:"x_client_ip"`
		HTTPXClientIP      string `json:"http_x_client_ip"`
		VisitorKey         string `json:"visitor_key"`
		HTTPXVisitorID     string `json:"http_x_visitor_id"`
		HTTPXSessionID     string `json:"http_x_session_id"`
		CookieVisitorID    string `json:"cookie_visitor_id"`
		CookieSession      string `json:"cookie_session"`
		CookieSID          string `json:"cookie_sid"`
		HTTPCookie         string `json:"http_cookie"`
		Cookie             string `json:"cookie"`
		Protocol           string `json:"protocol"`
		ServerProtocol     string `json:"server_protocol"`
	}

	var jlog JSONLog
	if err := json.Unmarshal([]byte(line), &jlog); err != nil {
		return entry, fmt.Errorf("JSON解析失败: %w", err)
	}

	// 解析时间（支持多种格式）
	timeStr := jlog.TimeLocal
	if timeStr == "" {
		timeStr = jlog.Time
	}
	if timeStr == "" {
		timeStr = jlog.Timestamp
	}
	if timeStr != "" {
		// 尝试多种时间格式
		// 带时区的格式使用 time.Parse
		formatsWithTZ := []string{
			"02/Jan/2006:15:04:05 -0700",
			"2006-01-02T15:04:05Z07:00",
			"2006-01-02T15:04:05Z",
			"2006-01-02T15:04:05.000Z",
		}
		// 不带时区的格式使用 time.ParseInLocation（假定为本地时区）
		formatsNoTZ := []string{
			"02/Jan/2006:15:04:05",
			"2006-01-02 15:04:05",
			"2006-01-02T15:04:05",
		}

		// 先尝试带时区的格式
		for _, f := range formatsWithTZ {
			if t, err := time.Parse(f, timeStr); err == nil {
				entry.Timestamp = t.Local() // 转换为本地时区
				break
			}
		}
		// 再尝试不带时区的格式（使用本地时区解析）
		if entry.Timestamp.IsZero() {
			for _, f := range formatsNoTZ {
				if t, err := time.ParseInLocation(f, timeStr, time.Local); err == nil {
					entry.Timestamp = t
					break
				}
			}
		}
	}
	if entry.Timestamp.IsZero() {
		return entry, fmt.Errorf("无法解析时间: %s", timeStr)
	}

	// 解析 IP
	entry.RemoteAddr = jlog.RemoteAddr
	if entry.RemoteAddr == "" {
		entry.RemoteAddr = jlog.ClientIP
	}
	entry.XForwardedFor = firstNonEmpty(jlog.HTTPXForwardedFor, jlog.XForwardedFor, jlog.XForwarded, jlog.XFF)
	entry.XRealIP = firstNonEmpty(jlog.HTTPXRealIP, jlog.XRealIP)
	entry.CFConnectingIP = firstNonEmpty(jlog.HTTPCFConnectingIP, jlog.CFConnectingIP)
	entry.TrueClientIP = firstNonEmpty(jlog.HTTPTrueClientIP, jlog.TrueClientIP)
	entry.XClientIP = firstNonEmpty(jlog.HTTPXClientIP, jlog.XClientIP)
	if entry.RemoteAddr == "" {
		entry.RemoteAddr = firstValidIP(entry.CFConnectingIP, entry.TrueClientIP, entry.XRealIP, entry.XClientIP, firstIPFromList(entry.XForwardedFor))
	}

	entry.RemoteUser = jlog.RemoteUser
	if entry.RemoteUser == "-" {
		entry.RemoteUser = ""
	}

	// 解析请求
	entry.Request = jlog.Request
	if entry.Request != "" {
		parts := strings.SplitN(entry.Request, " ", 3)
		if len(parts) >= 2 {
			entry.Method = parts[0]
			entry.URI = parts[1]
			if len(parts) >= 3 {
				entry.Protocol = parts[2]
			}
		}
	} else {
		// 使用备用字段
		entry.Method = jlog.RequestMethod
		entry.URI = jlog.RequestURI
		entry.Protocol = jlog.Protocol
		if entry.Protocol == "" {
			entry.Protocol = jlog.ServerProtocol
		}
		entry.Request = entry.Method + " " + entry.URI + " " + entry.Protocol
	}

	// 状态码
	entry.Status = jsonInt(jlog.Status)
	if entry.Status == 0 {
		entry.Status = jsonInt(jlog.StatusStr)
	}

	// 响应体大小
	entry.BodyBytesSent = jsonInt64(jlog.Bytes)
	if entry.BodyBytesSent == 0 {
		entry.BodyBytesSent = jsonInt64(jlog.BodyBytes)
	}
	if entry.BodyBytesSent == 0 {
		entry.BodyBytesSent = jsonInt64(jlog.BytesSent)
	}

	// Referer
	entry.HTTPReferer = jlog.Referer
	if entry.HTTPReferer == "" {
		entry.HTTPReferer = jlog.HTTPReferer
	}
	if entry.HTTPReferer == "-" {
		entry.HTTPReferer = ""
	}

	// User-Agent
	entry.HTTPUserAgent = jlog.UserAgent
	if entry.HTTPUserAgent == "" {
		entry.HTTPUserAgent = jlog.HTTPUserAgent
	}
	if entry.HTTPUserAgent == "-" {
		entry.HTTPUserAgent = ""
	}

	entry.VisitorKeyValue = firstNonEmpty(
		jlog.VisitorKey,
		jlog.HTTPXVisitorID,
		jlog.HTTPXSessionID,
		jlog.CookieVisitorID,
		jlog.CookieSession,
		jlog.CookieSID,
		extractCookieValue(firstNonEmpty(jlog.HTTPCookie, jlog.Cookie), "visitor_id"),
		extractCookieValue(firstNonEmpty(jlog.HTTPCookie, jlog.Cookie), "session"),
		extractCookieValue(firstNonEmpty(jlog.HTTPCookie, jlog.Cookie), "sid"),
	)

	// 请求时间
	entry.RequestTime = jsonFloat(jlog.RequestTime)
	entry.UpstreamTime = jsonFloatMax(firstNonNil(jlog.UpstreamRespTime, jlog.UpstreamTime))

	// Host
	entry.Host = jlog.Host
	if entry.Host == "" {
		entry.Host = jlog.ServerName
	}
	if entry.Host == "" {
		entry.Host = extractHost(entry.URI, entry.HTTPReferer)
	}

	return entry, nil
}

// parseCombinedLogLine 解析 combined 格式的 Nginx 日志
func parseCombinedLogLine(line string) (NginxLogEntry, error) {
	var entry NginxLogEntry

	// 支持 combined 和 main 格式
	// combined 格式: $remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent"
	// main 格式 (带 $request_time): $remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time

	// 正则表达式匹配 combined 格式
	combinedPattern := regexp.MustCompile(`^(\S+)\s+-\s+(\S+)\s+\[([^\]]+)\]\s+"([^"]*)"\s+(\d{3})\s+(\d+|-)\s+"([^"]*)"\s+"([^"]*)"(?:\s+(\S+))?(?:\s+(\S+))?(?:\s+(\S+))?`)

	matches := combinedPattern.FindStringSubmatch(line)
	if matches == nil {
		return entry, fmt.Errorf("无法解析日志行")
	}

	entry.RemoteAddr = matches[1]
	entry.RemoteUser = matches[2]
	if entry.RemoteUser == "-" {
		entry.RemoteUser = ""
	}

	// 解析时间
	timeStr := matches[3]
	t, err := time.Parse("02/Jan/2006:15:04:05 -0700", timeStr)
	if err != nil {
		// 尝试不带时区（使用本地时区解析）
		t, err = time.ParseInLocation("02/Jan/2006:15:04:05", timeStr, time.Local)
		if err != nil {
			return entry, fmt.Errorf("解析时间失败: %w", err)
		}
	} else {
		// 带时区的时间转换为本地时区
		t = t.Local()
	}
	entry.Timestamp = t

	// 解析请求行
	request := strings.TrimSpace(matches[4])
	entry.Request = request
	if request != "" {
		parts := strings.SplitN(request, " ", 3)
		if len(parts) >= 2 {
			entry.Method = parts[0]
			entry.URI = parts[1]
			if len(parts) >= 3 {
				entry.Protocol = parts[2]
			}
		}
	}

	// 状态码
	entry.Status, _ = strconv.Atoi(matches[5])

	// 响应体大小
	entry.BodyBytesSent = parseLogInt64(matches[6])

	// Referer
	entry.HTTPReferer = matches[7]
	if entry.HTTPReferer == "-" {
		entry.HTTPReferer = ""
	}

	// User-Agent
	entry.HTTPUserAgent = matches[8]
	if entry.HTTPUserAgent == "-" {
		entry.HTTPUserAgent = ""
	}

	// 请求时间 (可选)
	if len(matches) > 9 {
		entry.RequestTime = parseLogFloat(matches[9])
	}
	if len(matches) > 10 {
		entry.UpstreamTime = parseLogFloatMax(matches[10])
	}
	if len(matches) > 11 {
		entry.Host = cleanLogValue(matches[11])
	}

	// 从 Host header 或 URI 提取 host
	if entry.Host == "" {
		entry.Host = extractHost(entry.URI, entry.HTTPReferer)
	}

	return entry, nil
}

func resolveRealClientIP(source *model.NginxSource, entry NginxLogEntry) (string, string) {
	remoteAddr := strings.TrimSpace(entry.RemoteAddr)
	if source == nil || !source.RealIPEnabled {
		return remoteAddr, "remote_addr"
	}

	headers := map[string]string{
		"cfconnectingip": entry.CFConnectingIP,
		"trueclientip":   entry.TrueClientIP,
		"xrealip":        entry.XRealIP,
		"xclientip":      entry.XClientIP,
		"xforwardedfor":  entry.XForwardedFor,
		"remoteaddr":     remoteAddr,
	}
	priorities := parseRealIPHeaderPriority(source.RealIPHeaderPriority)
	trustedCIDRs := parseTrustedProxyCIDRs(source.TrustedProxyCIDRs)
	for _, name := range priorities {
		normalized := normalizeHeaderName(name)
		if normalized == "xforwardedfor" {
			if ip := resolveXForwardedFor(entry.XForwardedFor, source.RealIPXFFMode, trustedCIDRs); ip != "" {
				return ip, "X-Forwarded-For"
			}
			continue
		}
		if ip := firstValidIP(headers[normalized]); ip != "" {
			return ip, canonicalRealIPSource(name)
		}
	}
	if ip := firstValidIP(remoteAddr); ip != "" {
		return ip, "remote_addr"
	}
	return remoteAddr, "remote_addr"
}

func parseRealIPHeaderPriority(config string) []string {
	config = strings.TrimSpace(config)
	if config == "" {
		return []string{"CF-Connecting-IP", "True-Client-IP", "X-Real-IP", "X-Client-IP", "X-Forwarded-For", "remote_addr"}
	}
	parts := strings.FieldsFunc(config, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r' || r == ';'
	})
	priorities := make([]string, 0, len(parts))
	for _, part := range parts {
		if p := strings.TrimSpace(part); p != "" {
			priorities = append(priorities, p)
		}
	}
	if len(priorities) == 0 {
		return parseRealIPHeaderPriority("")
	}
	return priorities
}

func resolveXForwardedFor(value, mode string, trustedCIDRs []*net.IPNet) string {
	ips := validIPsFromList(value)
	if len(ips) == 0 {
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(mode), "first") || len(trustedCIDRs) == 0 {
		return ips[0]
	}
	for i := len(ips) - 1; i >= 0; i-- {
		if !isTrustedProxyIP(ips[i], trustedCIDRs) {
			return ips[i]
		}
	}
	return ips[0]
}

func validIPsFromList(value string) []string {
	parts := strings.Split(value, ",")
	ips := make([]string, 0, len(parts))
	for _, part := range parts {
		if ip := firstValidIP(part); ip != "" {
			ips = append(ips, ip)
		}
	}
	return ips
}

func firstIPFromList(value string) string {
	ips := validIPsFromList(value)
	if len(ips) == 0 {
		return ""
	}
	return ips[0]
}

func firstValidIP(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || value == "-" {
			continue
		}
		if strings.Contains(value, ",") {
			if ip := firstIPFromList(value); ip != "" {
				return ip
			}
			continue
		}
		if host, _, err := net.SplitHostPort(value); err == nil {
			value = host
		}
		trimmed := strings.Trim(value, "[]")
		if parsed := net.ParseIP(trimmed); parsed != nil {
			return trimmed
		}
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && value != "-" {
			return value
		}
	}
	return ""
}

func parseTrustedProxyCIDRs(config string) []*net.IPNet {
	parts := strings.FieldsFunc(config, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r' || r == ';' || r == ' '
	})
	cidrs := make([]*net.IPNet, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "/") {
			if net.ParseIP(part) == nil {
				continue
			}
			if strings.Contains(part, ":") {
				part += "/128"
			} else {
				part += "/32"
			}
		}
		if _, cidr, err := net.ParseCIDR(part); err == nil {
			cidrs = append(cidrs, cidr)
		}
	}
	return cidrs
}

func isTrustedProxyIP(value string, cidrs []*net.IPNet) bool {
	ip := net.ParseIP(strings.Trim(value, "[]"))
	if ip == nil {
		return false
	}
	for _, cidr := range cidrs {
		if cidr.Contains(ip) {
			return true
		}
	}
	return false
}

func normalizeHeaderName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	name = strings.TrimPrefix(name, "http_")
	name = strings.ReplaceAll(name, "-", "")
	name = strings.ReplaceAll(name, "_", "")
	return name
}

func canonicalRealIPSource(name string) string {
	switch normalizeHeaderName(name) {
	case "cfconnectingip":
		return "CF-Connecting-IP"
	case "trueclientip":
		return "True-Client-IP"
	case "xrealip":
		return "X-Real-IP"
	case "xclientip":
		return "X-Client-IP"
	case "xforwardedfor":
		return "X-Forwarded-For"
	case "remoteaddr":
		return "remote_addr"
	default:
		return strings.TrimSpace(name)
	}
}

// truncateString normalizes text before persisting it to MySQL varchar/text
// fields. Access logs can contain arbitrary bytes in quoted request parts; MySQL
// utf8mb4 columns reject invalid UTF-8 and would otherwise block checkpoint
// advancement for the whole batch.
func truncateString(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	s = strings.ToValidUTF8(s, "")
	s = strings.ReplaceAll(s, "\x00", "")
	if len(s) <= maxLen {
		return s
	}
	end := 0
	for idx := range s {
		if idx > maxLen {
			break
		}
		end = idx
	}
	if end == 0 {
		_, size := utf8.DecodeRuneInString(s)
		if size <= maxLen {
			end = size
		}
	}
	if end == 0 {
		return ""
	}
	return s[:end]
}

// extractHost 从URI或Referer提取主机名
func extractHost(uri, referer string) string {
	// 尝试从 referer 提取
	if referer != "" && referer != "-" {
		if strings.HasPrefix(referer, "http://") || strings.HasPrefix(referer, "https://") {
			parts := strings.SplitN(strings.TrimPrefix(strings.TrimPrefix(referer, "https://"), "http://"), "/", 2)
			if len(parts) > 0 && parts[0] != "" {
				return strings.Split(parts[0], ":")[0]
			}
		}
	}
	return ""
}

// createSSHClient 创建SSH客户端
func createSSHClient(host *assetbiz.Host, credential *assetbiz.Credential) (*ssh.Client, error) {
	var authMethods []ssh.AuthMethod

	switch credential.Type {
	case "password":
		authMethods = append(authMethods, ssh.Password(credential.Password))
	case "key", "private_key":
		signer, err := ssh.ParsePrivateKey([]byte(credential.PrivateKey))
		if err != nil {
			return nil, fmt.Errorf("解析私钥失败: %w", err)
		}
		authMethods = append(authMethods, ssh.PublicKeys(signer))
	default:
		return nil, fmt.Errorf("不支持的凭证类型: %s", credential.Type)
	}

	config := &ssh.ClientConfig{
		User:            credential.Username,
		Auth:            authMethods,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         30 * time.Second,
	}

	addr := fmt.Sprintf("%s:%d", host.IP, host.Port)
	return ssh.Dial("tcp", addr, config)
}

// resolveCredential 统一复用凭据中心的 V2 envelope/keyring 解析，并保留旧
// AES-GCM 密文兼容；停用或过期凭据会在仓库层被拒绝。
func resolveCredential(db *gorm.DB, credentialID uint) (*assetbiz.Credential, error) {
	if credentialID == 0 {
		return nil, fmt.Errorf("主机未配置凭据")
	}
	return assetdata.NewCredentialRepo(db).GetByIDDecrypted(context.Background(), credentialID)
}

// Empty automatic polls still update checkpoints and source health in the same
// transaction. Human requests and any parse/read failure retain a batch.
func persistCollectBatch(tx *gorm.DB, batch *model.NginxCollectBatch, newRows int, warning bool) error {
	if batch.TriggerType == collectTriggerAuto && newRows == 0 && !warning {
		return nil
	}
	return tx.Create(batch).Error
}
