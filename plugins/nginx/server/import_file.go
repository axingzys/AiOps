package server

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"gorm.io/gorm"
)

const collectTriggerImportFile = "import_file"
const collectTriggerImportPath = "import_path"
const collectTriggerImportURL = "import_url"

type importPathRequest struct {
	FilePath           string `json:"filePath"`
	URL                string `json:"url"`
	StartTime          string `json:"startTime"`
	EndTime            string `json:"endTime"`
	DryRun             bool   `json:"dryRun"`
	RebuildAggregation bool   `json:"rebuildAggregation"`
}

type importReaderSource struct {
	importType string
	display    string
	fileSize   int64
	reader     io.Reader
	closeFn    func() error
}

// ImportAccessLogFile imports an uploaded local access log file without moving the live checkpoint.
func (h *Handler) ImportAccessLogFile(c *gin.Context) {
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

	file, header, err := c.Request.FormFile("file")
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "请上传 access log 文件")
		return
	}
	defer file.Close()

	dryRun := parseBoolForm(c, "dryRun")
	rebuildAggregation := parseBoolForm(c, "rebuildAggregation")
	startTime, err := parseOptionalFormTime(c.PostForm("startTime"))
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "startTime 格式错误")
		return
	}
	endTime, err := parseOptionalFormTime(c.PostForm("endTime"))
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "endTime 格式错误")
		return
	}
	if startTime != nil && endTime != nil && !endTime.After(*startTime) {
		response.ErrorCode(c, http.StatusBadRequest, "endTime 必须晚于 startTime")
		return
	}

	filename := strings.TrimSpace(header.Filename)
	if filename == "" {
		filename = "uploaded-access.log"
	}
	reader, closeFn, err := importFileReader(file, filename)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	if closeFn != nil {
		defer closeFn()
	}
	h.processImportReader(c, source, importReaderSource{
		importType: collectTriggerImportFile,
		display:    "upload://" + filepath.Base(filename),
		fileSize:   header.Size,
		reader:     reader,
	}, startTime, endTime, dryRun, rebuildAggregation)
}

// ImportAccessLogServerPath imports a server-local access log path.
func (h *Handler) ImportAccessLogServerPath(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermCollectRun) {
		return
	}
	rootPath := strings.TrimSpace(os.Getenv("OPSHUB_NGINX_IMPORT_DIRECTORY"))
	if rootPath == "" || !h.currentUserIsAdmin(c) {
		response.ErrorCode(c, http.StatusForbidden, "服务器路径导入仅向已配置导入目录的管理员开放")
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
	var req importPathRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	filePath := strings.TrimSpace(req.FilePath)
	if filePath == "" {
		response.ErrorCode(c, http.StatusBadRequest, "请填写服务器日志文件路径")
		return
	}
	file, err := openServerLogImport(rootPath, filePath)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "只能导入已配置目录下的普通日志文件")
		return
	}
	stat, _ := file.Stat()
	reader, closeGzip, err := importFileReader(file, filePath)
	if err != nil {
		_ = file.Close()
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	closeFn := func() error {
		if closeGzip != nil {
			_ = closeGzip()
		}
		return file.Close()
	}
	startTime, endTime, ok := parseImportRequestTime(c, req.StartTime, req.EndTime)
	if !ok {
		_ = closeFn()
		return
	}
	h.processImportReader(c, source, importReaderSource{
		importType: collectTriggerImportPath,
		display:    "server://" + filePath,
		fileSize:   statSize(stat),
		reader:     reader,
		closeFn:    closeFn,
	}, startTime, endTime, req.DryRun, req.RebuildAggregation)
}

// ImportAccessLogURL imports a log file from a HTTP(S) URL. S3/CDN logs can use presigned URLs.
func (h *Handler) ImportAccessLogURL(c *gin.Context) {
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
	var req importPathRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	rawURL := strings.TrimSpace(firstNonEmptyString(req.URL, req.FilePath))
	parsed, err := url.Parse(rawURL)
	if err != nil || !validLogImportURL(parsed) {
		response.ErrorCode(c, http.StatusBadRequest, "请填写不含用户凭据的有效 HTTP(S) 日志 URL")
		return
	}
	startTime, endTime, ok := parseImportRequestTime(c, req.StartTime, req.EndTime)
	if !ok {
		return
	}
	httpReq, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, rawURL, nil)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "日志 URL 无效")
		return
	}
	resp, err := publicLogImportClient.Do(httpReq)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "无法从允许的公网地址下载日志")
		return
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = resp.Body.Close()
		response.ErrorCode(c, http.StatusBadRequest, "下载日志 URL 失败: HTTP "+resp.Status)
		return
	}
	reader, closeGzip, err := importFileReader(resp.Body, parsed.Path)
	if err != nil {
		_ = resp.Body.Close()
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	closeFn := func() error {
		if closeGzip != nil {
			_ = closeGzip()
		}
		return resp.Body.Close()
	}
	h.processImportReader(c, source, importReaderSource{
		importType: collectTriggerImportURL,
		display:    "url://" + parsed.Host + parsed.Path,
		fileSize:   resp.ContentLength,
		reader:     reader,
		closeFn:    closeFn,
	}, startTime, endTime, req.DryRun, req.RebuildAggregation)
}

// openServerLogImport confines the actual open to the configured import tree,
// including when a directory entry is a symbolic link.
func openServerLogImport(directory, filename string) (*os.File, error) {
	if !filepath.IsAbs(directory) || !filepath.IsAbs(filename) || filepath.Clean(directory) == string(filepath.Separator) {
		return nil, os.ErrPermission
	}
	relative, err := filepath.Rel(directory, filename)
	if err != nil || relative == "." || !filepath.IsLocal(relative) {
		return nil, os.ErrPermission
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Stat(relative)
	if err != nil || !info.Mode().IsRegular() {
		return nil, os.ErrPermission
	}
	file, err := root.Open(relative)
	if err != nil {
		return nil, err
	}
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, os.ErrPermission
	}
	return file, nil
}

func validLogImportURL(target *url.URL) bool {
	return target != nil && (target.Scheme == "http" || target.Scheme == "https") &&
		target.Hostname() != "" && target.User == nil && target.Opaque == ""
}

var blockedLogImportNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

var publicIPv6LogImportNetwork = netip.MustParsePrefix("2000::/3")

func isPublicLogImportAddress(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.Zone() != "" {
		return false
	}
	if addr.Is6() && !publicIPv6LogImportNetwork.Contains(addr) {
		return false
	}
	for _, network := range blockedLogImportNetworks {
		if network.Contains(addr) {
			return false
		}
	}
	return true
}

var publicLogImportClient = &http.Client{
	Timeout: 60 * time.Second,
	Transport: &http.Transport{
		DialContext:           dialPublicLogImportAddress,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		ForceAttemptHTTP2:     true,
	},
	CheckRedirect: func(req *http.Request, previous []*http.Request) error {
		if len(previous) >= 5 || !validLogImportURL(req.URL) {
			return fmt.Errorf("日志下载重定向不受支持")
		}
		return nil
	},
}

// Resolve once and dial the verified address. The HTTP layer still uses the
// original host for TLS verification and HTTP Host.
func dialPublicLogImportAddress(ctx context.Context, network, target string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(target)
	if err != nil {
		return nil, err
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addresses) == 0 {
		return nil, fmt.Errorf("无法确定日志地址")
	}
	for _, addr := range addresses {
		if !isPublicLogImportAddress(addr) {
			return nil, fmt.Errorf("日志地址不属于允许的公网范围")
		}
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	for _, addr := range addresses {
		conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(addr.String(), port))
		if dialErr == nil {
			return conn, nil
		}
		err = dialErr
	}
	return nil, err
}

func (h *Handler) processImportReader(c *gin.Context, source *model.NginxSource, input importReaderSource, startTime, endTime *time.Time, dryRun bool, rebuildAggregation bool) {
	if input.closeFn != nil {
		defer input.closeFn()
	}
	audit := h.startImportAudit(c, source.ID, input.importType, input.display, input.fileSize, dryRun)
	rawLines, bytesRead, fileHash, err := readUploadedLogLinesWithHash(input.reader, maxBackfillReadBytes)
	if err != nil {
		h.finishImportAudit(audit, nil, 0, "", collectBatchStatusFailed, err.Error())
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}

	plan := &backfillPlan{
		source:             source,
		triggerType:        input.importType,
		filePath:           input.display,
		fileSize:           firstPositiveInt64(input.fileSize, bytesRead),
		fileInode:          0,
		startOffset:        0,
		endOffset:          bytesRead,
		startTime:          startTime,
		endTime:            endTime,
		isGzip:             strings.HasSuffix(strings.ToLower(input.display), ".gz"),
		rebuildAggregation: rebuildAggregation,
	}
	result, accessLogs, failedSamples, failedSample := h.parseBackfillLines(plan, rawLines, bytesRead)
	if result.LineParsed == 0 || parseFailureRatio(result.LineFailed, result.LineTotal) > maxParseFailureRatio {
		msg := fmt.Sprintf("解析失败率过高: %d/%d", result.LineFailed, result.LineTotal)
		if failedSample != "" {
			msg = fmt.Sprintf("%s，样例: %s", msg, failedSample)
		}
		if dryRun {
			h.finishImportAudit(audit, result, 0, fileHash, collectBatchStatusWarning, msg)
			response.Success(c, gin.H{"dryRun": true, "result": result, "warning": msg})
			return
		}
		if _, err := h.recordFailedImportBatch(plan, result, failedSamples, msg); err != nil {
			h.finishImportAudit(audit, result, 0, fileHash, collectBatchStatusFailed, err.Error())
			response.ErrorCode(c, http.StatusInternalServerError, "记录失败导入任务失败: "+err.Error())
			return
		}
		h.finishImportAudit(audit, result, 0, fileHash, collectBatchStatusFailed, msg)
		response.ErrorCode(c, http.StatusBadRequest, msg)
		return
	}

	if dryRun {
		h.finishImportAudit(audit, result, 0, fileHash, collectBatchStatusSuccess, "")
		response.Success(c, gin.H{"dryRun": true, "result": result})
		return
	}
	batch, err := h.executeBackfill(plan, result, accessLogs, failedSamples)
	if err != nil {
		h.finishImportAudit(audit, result, 0, fileHash, collectBatchStatusFailed, err.Error())
		response.ErrorCode(c, http.StatusInternalServerError, "导入日志文件失败: "+err.Error())
		return
	}
	h.finishImportAudit(audit, result, batch.ID, fileHash, batch.Status, batch.ErrorMessage)
	response.Success(c, gin.H{
		"dryRun": false,
		"task":   collectTaskPayload(*batch, source.Name),
		"result": result,
	})
}

func importFileReader(file io.Reader, filename string) (io.Reader, func() error, error) {
	if !strings.HasSuffix(strings.ToLower(filename), ".gz") {
		return file, nil, nil
	}
	gzipReader, err := gzip.NewReader(file)
	if err != nil {
		return nil, nil, fmt.Errorf("读取 gzip 文件失败: %w", err)
	}
	return gzipReader, gzipReader.Close, nil
}

func readUploadedLogLines(reader io.Reader, maxBytes int64) ([]rawLogLine, int64, error) {
	lines, bytesRead, _, err := readUploadedLogLinesWithHash(reader, maxBytes)
	return lines, bytesRead, err
}

func readUploadedLogLinesWithHash(reader io.Reader, maxBytes int64) ([]rawLogLine, int64, string, error) {
	limited := io.LimitReader(reader, maxBytes+1)
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 64*1024), 10*1024*1024)
	lines := make([]rawLogLine, 0)
	hasher := sha256.New()
	var offset int64
	for scanner.Scan() {
		text := scanner.Text()
		lineBytes := int64(len(scanner.Bytes()))
		if offset+lineBytes > maxBytes {
			return nil, offset, "", fmt.Errorf("上传文件超过单次导入限制 %d MB", maxBytes/1024/1024)
		}
		hasher.Write(scanner.Bytes())
		hasher.Write([]byte{'\n'})
		lines = append(lines, rawLogLine{
			Text:        text,
			OffsetStart: offset,
			OffsetEnd:   offset + lineBytes,
		})
		offset += lineBytes + 1
		if offset > maxBytes {
			return nil, offset, "", fmt.Errorf("上传文件超过单次导入限制 %d MB", maxBytes/1024/1024)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, offset, "", err
	}
	return lines, offset, hex.EncodeToString(hasher.Sum(nil)), nil
}

func parseBoolForm(c *gin.Context, name string) bool {
	value := strings.TrimSpace(strings.ToLower(c.PostForm(name)))
	return value == "1" || value == "true" || value == "yes" || value == "on"
}

func parseOptionalFormTime(value string) (*time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339, "2006-01-02"} {
		parsed, err := time.ParseInLocation(layout, value, time.Local)
		if err == nil {
			if layout == "2006-01-02" {
				parsed = time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 0, 0, 0, 0, time.Local)
			}
			return &parsed, nil
		}
	}
	return nil, fmt.Errorf("invalid time")
}

func parseImportRequestTime(c *gin.Context, startRaw, endRaw string) (*time.Time, *time.Time, bool) {
	startTime, err := parseOptionalFormTime(startRaw)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "startTime 格式错误")
		return nil, nil, false
	}
	endTime, err := parseOptionalFormTime(endRaw)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "endTime 格式错误")
		return nil, nil, false
	}
	if startTime != nil && endTime != nil && !endTime.After(*startTime) {
		response.ErrorCode(c, http.StatusBadRequest, "endTime 必须晚于 startTime")
		return nil, nil, false
	}
	return startTime, endTime, true
}

func statSize(stat os.FileInfo) int64 {
	if stat == nil {
		return 0
	}
	return stat.Size()
}

func firstPositiveInt64(values ...int64) int64 {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func (h *Handler) startImportAudit(c *gin.Context, sourceID uint, importType string, filePath string, fileSize int64, dryRun bool) *model.NginxImportAudit {
	audit := &model.NginxImportAudit{
		SourceID:   sourceID,
		UserID:     rbac.GetUserID(c),
		ImportType: truncateString(importType, 30),
		FilePath:   truncateString(filePath, 1000),
		FileSize:   fileSize,
		DryRun:     dryRun,
		Status:     collectBatchStatusRunning,
		StartedAt:  time.Now(),
	}
	if err := h.db.Create(audit).Error; err != nil {
		return nil
	}
	return audit
}

func (h *Handler) finishImportAudit(audit *model.NginxImportAudit, result *backfillResult, collectBatchID uint64, fileHash string, status string, message string) {
	if audit == nil || audit.ID == 0 {
		return
	}
	now := time.Now()
	audit.Status = truncateString(status, 30)
	audit.CollectBatchID = collectBatchID
	audit.FileHash = truncateString(fileHash, 64)
	audit.ErrorMessage = truncateString(message, 1000)
	if result != nil {
		audit.FileSize = result.FileSize
		audit.LineTotal = result.LineTotal
		audit.LineParsed = result.LineParsed
		audit.LineInserted = result.LineInserted
		audit.LineDuplicate = result.LineDuplicate
		audit.LineFailed = result.LineFailed
	}
	audit.FinishedAt = &now
	_ = h.db.Save(audit).Error
}

func (h *Handler) ListImportAudits(c *gin.Context) {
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
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}
	query := h.db.Model(&model.NginxImportAudit{}).Where("source_id = ?", id)
	if status := strings.TrimSpace(c.Query("status")); status != "" {
		query = query.Where("status = ?", status)
	}
	if importType := strings.TrimSpace(c.Query("importType")); importType != "" {
		query = query.Where("import_type = ?", importType)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取导入审计数量失败")
		return
	}
	var audits []model.NginxImportAudit
	if err := query.Order("started_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&audits).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取导入审计失败")
		return
	}
	response.Success(c, gin.H{"list": audits, "total": total, "page": page, "pageSize": pageSize})
}

func (h *Handler) recordFailedImportBatch(plan *backfillPlan, result *backfillResult, failedSamples []model.NginxParseFailureSample, message string) (*model.NginxCollectBatch, error) {
	startedAt := time.Now()
	finishedAt := startedAt
	batch := &model.NginxCollectBatch{
		SourceID:     plan.source.ID,
		TriggerType:  plan.triggerType,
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
