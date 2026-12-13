package asset

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	"github.com/ydcloud-dy/opshub/internal/conf"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

type HostInspectionService struct {
	useCase                *assetbiz.HostInspectionUseCase
	scheduleUseCase        *assetbiz.HostInspectionScheduleUseCase
	emailUseCase           *assetbiz.HostInspectionEmailUseCase
	assetPermissionUseCase *rbacbiz.AssetPermissionUseCase
	cfg                    conf.HostInspectionConfig
	worker                 *assetbiz.HostInspectionWorker
	scheduleScheduler      *assetbiz.HostInspectionScheduleScheduler
}

const (
	hostInspectionExportFormatDOCX = "docx"
	hostInspectionExportFormatXLSX = "xlsx"
	hostInspectionExportFormatPDF  = "pdf"

	docxContentType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	xlsxContentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	pdfContentType  = "application/pdf"
)

func NewHostInspectionService(
	useCase *assetbiz.HostInspectionUseCase,
	scheduleUseCase *assetbiz.HostInspectionScheduleUseCase,
	emailUseCase *assetbiz.HostInspectionEmailUseCase,
	assetPermissionUseCase *rbacbiz.AssetPermissionUseCase,
	cfg conf.HostInspectionConfig,
) *HostInspectionService {
	return &HostInspectionService{
		useCase:                useCase,
		scheduleUseCase:        scheduleUseCase,
		emailUseCase:           emailUseCase,
		assetPermissionUseCase: assetPermissionUseCase,
		cfg:                    cfg,
	}
}

func (s *HostInspectionService) StartWorker(ctx context.Context) {
	if s == nil {
		return
	}
	if s.useCase != nil && s.cfg.IsWorkerEnabled() && s.worker == nil {
		s.worker = assetbiz.NewHostInspectionWorker(s.useCase, time.Duration(s.cfg.GetWorkerIntervalSeconds())*time.Second)
		s.worker.Start(ctx)
	}
	if s.scheduleUseCase != nil && s.cfg.IsScheduleEnabled() && s.scheduleScheduler == nil {
		s.scheduleScheduler = assetbiz.NewHostInspectionScheduleScheduler(
			s.scheduleUseCase,
			time.Duration(s.cfg.GetScheduleScanIntervalSeconds())*time.Second,
			time.Duration(s.cfg.GetScheduleNotificationIntervalSeconds())*time.Second,
		)
		s.scheduleScheduler.Start(ctx)
	}
}

func (s *HostInspectionService) StopWorker(ctx context.Context) error {
	if s == nil {
		return nil
	}
	var firstErr error
	if s.scheduleScheduler != nil {
		if err := s.scheduleScheduler.Stop(ctx); err != nil {
			firstErr = err
		} else {
			s.scheduleScheduler = nil
		}
	}
	if s.worker != nil {
		if err := s.worker.Stop(ctx); err != nil && firstErr == nil {
			firstErr = err
		} else if err == nil {
			s.worker = nil
		}
	}
	return firstErr
}

func (s *HostInspectionService) RunHostInspection(c *gin.Context) {
	hostID, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	var req assetbiz.RunHostInspectionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	report, err := s.useCase.CreateHostInspection(c.Request.Context(), hostID, req, currentInspectionOperator(c))
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "创建巡检任务失败: "+err.Error())
		return
	}
	response.Success(c, gin.H{
		"reportId": report.ID,
		"reportNo": report.ReportNo,
		"status":   report.Status,
	})
}

func (s *HostInspectionService) CreateBatch(c *gin.Context) {
	var req assetbiz.BatchRunHostInspectionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if strings.EqualFold(req.Mode, assetbiz.HostInspectionModeLive) {
		response.ErrorCode(c, http.StatusBadRequest, "批量巡检 V1 只支持 quick 模式")
		return
	}
	candidateHostIDs := make([]uint, 0, len(req.HostIDs))
	var warnings []string
	if len(req.SiteGatewayIDs) > 0 {
		resolved, err := s.useCase.ResolveSiteGatewayTargets(c.Request.Context(), req.SiteGatewayIDs, req.IncludeGatewaySelf)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "解析站点网关主机失败: "+err.Error())
			return
		}
		if len(resolved.GatewayNames) == 0 && len(resolved.MissingGateways) > 0 && len(req.HostIDs) == 0 {
			response.ErrorCode(c, http.StatusBadRequest, "所选站点网关不存在")
			return
		}
		warnings = resolved.OfflineWarnings
		candidateHostIDs = append(candidateHostIDs, resolved.HostIDs...)
		if len(candidateHostIDs) == 0 && len(req.HostIDs) == 0 {
			response.ErrorCode(c, http.StatusBadRequest, "所选站点网关下暂无可巡检主机")
			return
		}
	}
	candidateHostIDs = append(candidateHostIDs, req.HostIDs...)

	userID := rbacService.GetUserID(c)
	authorizedHosts := make([]*assetbiz.Host, 0, len(candidateHostIDs))
	skipped := 0
	seen := make(map[uint]struct{}, len(candidateHostIDs))
	for _, hostID := range candidateHostIDs {
		if hostID == 0 {
			continue
		}
		if _, ok := seen[hostID]; ok {
			continue
		}
		seen[hostID] = struct{}{}
		allowed, err := s.assetPermissionUseCase.CheckHostOperationPermission(c.Request.Context(), userID, hostID, rbacbiz.PermissionCollect)
		if err != nil || !allowed {
			skipped++
			continue
		}
		host, err := s.useCase.GetHostRaw(c.Request.Context(), hostID)
		if err != nil {
			skipped++
			continue
		}
		authorizedHosts = append(authorizedHosts, host)
	}
	if len(authorizedHosts) == 0 {
		response.ErrorCode(c, http.StatusForbidden, "没有可执行巡检的主机")
		return
	}
	batch, err := s.useCase.CreateBatchInspection(c.Request.Context(), authorizedHosts, skipped, req, currentInspectionOperator(c))
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "创建批量巡检失败: "+err.Error())
		return
	}
	response.Success(c, gin.H{
		"batchId":           batch.ID,
		"batchNo":           batch.BatchNo,
		"status":            batch.Status,
		"acceptedHostCount": len(authorizedHosts),
		"skippedHostCount":  skipped,
		"warnings":          warnings,
	})
}

func (s *HostInspectionService) ListReports(c *gin.Context) {
	query := assetbiz.HostInspectionReportQuery{
		Page:        parseIntQuery(c, "page", 1),
		PageSize:    parseIntQuery(c, "pageSize", 10),
		Keyword:     c.Query("keyword"),
		Status:      c.Query("status"),
		RiskLevel:   c.Query("riskLevel"),
		ReportType:  c.Query("reportType"),
		CollectMode: c.Query("collectMode"),
	}
	if id := parseUintQuery(c, "hostId"); id > 0 {
		query.HostID = id
	}
	if id := parseUintQuery(c, "groupId"); id > 0 {
		query.GroupID = id
	}
	query.StartTime = parseTimeQuery(c.Query("startTime"))
	query.EndTime = parseTimeQuery(c.Query("endTime"))
	userID := rbacService.GetUserID(c)
	if userID > 0 {
		hostIDs, err := s.assetPermissionUseCase.GetUserAccessibleHostIDs(c.Request.Context(), userID)
		if err != nil {
			query.AccessibleHostIDs = []uint{}
		} else {
			query.AccessibleHostIDs = hostIDs
		}
	}
	list, total, err := s.useCase.ListReports(c.Request.Context(), query)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询巡检报告失败: "+err.Error())
		return
	}
	response.Success(c, gin.H{
		"list":     list,
		"total":    total,
		"page":     query.Page,
		"pageSize": query.PageSize,
	})
}

func (s *HostInspectionService) ListBatches(c *gin.Context) {
	userID := rbacService.GetUserID(c)
	if userID == 0 {
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
		return
	}
	query := assetbiz.HostInspectionBatchQuery{
		Page:       parseIntQuery(c, "page", 1),
		PageSize:   parseIntQuery(c, "pageSize", 10),
		Keyword:    c.Query("keyword"),
		Status:     c.Query("status"),
		OperatorID: userID,
	}
	list, total, err := s.useCase.ListBatches(c.Request.Context(), query)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询巡检批次失败: "+err.Error())
		return
	}
	response.Success(c, gin.H{
		"list":     list,
		"total":    total,
		"page":     query.Page,
		"pageSize": query.PageSize,
	})
}

func (s *HostInspectionService) GetLatestReport(c *gin.Context) {
	hostID, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	report, err := s.useCase.GetLatestReport(c.Request.Context(), hostID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "暂无巡检报告")
		return
	}
	response.Success(c, report)
}

func (s *HostInspectionService) GetReport(c *gin.Context) {
	reportID, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	report, err := s.useCase.GetReportRaw(c.Request.Context(), reportID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "巡检报告不存在")
		return
	}
	if !s.ensureHostViewPermission(c, report.HostID) {
		return
	}
	detail, err := s.useCase.GetReportDetail(c.Request.Context(), reportID)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取巡检报告失败: "+err.Error())
		return
	}
	response.Success(c, detail)
}

func (s *HostInspectionService) GetBatch(c *gin.Context) {
	batchID, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	batch, err := s.useCase.GetBatchRaw(c.Request.Context(), batchID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "巡检批次不存在")
		return
	}
	if !s.ensureBatchViewPermission(c, batch) {
		return
	}
	vo, err := s.useCase.GetBatch(c.Request.Context(), batchID)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取巡检批次失败: "+err.Error())
		return
	}
	response.Success(c, vo)
}

func (s *HostInspectionService) ExportReport(c *gin.Context) {
	reportID, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	report, err := s.useCase.GetReportRaw(c.Request.Context(), reportID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "巡检报告不存在")
		return
	}
	if !s.ensureHostViewPermission(c, report.HostID) {
		return
	}
	format, ok := normalizeHostInspectionExportFormat(c.DefaultQuery("format", hostInspectionExportFormatDOCX))
	if !ok {
		response.ErrorCode(c, http.StatusBadRequest, "当前支持 pdf/docx/xlsx 导出")
		return
	}
	data, filename, contentType, err := s.exportReportData(c.Request.Context(), reportID, format)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "导出巡检报告失败: "+err.Error())
		return
	}
	writeInspectionDownload(c, filename, contentType, data)
}

func (s *HostInspectionService) EmailReport(c *gin.Context) {
	reportID, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	var req assetbiz.HostInspectionEmailRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	report, err := s.useCase.GetReportRaw(c.Request.Context(), reportID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "巡检报告不存在")
		return
	}
	if !s.ensureHostViewPermission(c, report.HostID) {
		return
	}
	if !s.ensureEmailUseCase(c) {
		return
	}
	req.OperatorID = rbacService.GetUserID(c)
	req.OperatorName = rbacService.GetUsername(c)
	result, err := s.emailUseCase.EmailReport(c.Request.Context(), reportID, req)
	if err != nil {
		writeHostInspectionEmailError(c, err, "发送巡检报告邮件")
		return
	}
	response.Success(c, result)
}

func (s *HostInspectionService) ExportBatch(c *gin.Context) {
	batchID, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	batch, err := s.useCase.GetBatchRaw(c.Request.Context(), batchID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "巡检批次不存在")
		return
	}
	if !s.ensureBatchViewPermission(c, batch) {
		return
	}
	format, ok := normalizeHostInspectionExportFormat(c.DefaultQuery("format", hostInspectionExportFormatDOCX))
	if !ok {
		response.ErrorCode(c, http.StatusBadRequest, "当前支持 pdf/docx/xlsx 导出")
		return
	}
	scope := c.DefaultQuery("scope", assetbiz.HostInspectionEmailReportScopeBatchSummary)
	switch scope {
	case assetbiz.HostInspectionEmailReportScopeBatchSummary, assetbiz.HostInspectionEmailReportScopeSingleReportsZip, assetbiz.HostInspectionEmailReportScopeBatchSummaryAndSingleZip:
	default:
		response.ErrorCode(c, http.StatusBadRequest, "当前支持汇总报告、单机详细报告或全部报告导出")
		return
	}
	if !isTerminalInspectionExportStatus(batch.Status) {
		response.ErrorCode(c, http.StatusBadRequest, "批量巡检完成后才能导出报告")
		return
	}
	var data []byte
	var filename, contentType string
	if scope == assetbiz.HostInspectionEmailReportScopeBatchSummary {
		data, filename, contentType, err = s.exportBatchData(c.Request.Context(), batchID, format)
	} else {
		data, filename, err = s.useCase.ExportBatchArchive(c.Request.Context(), batchID, format, scope == assetbiz.HostInspectionEmailReportScopeBatchSummaryAndSingleZip)
		contentType = "application/zip"
	}
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "导出巡检批次失败: "+err.Error())
		return
	}
	writeInspectionDownload(c, filename, contentType, data)
}

func isTerminalInspectionExportStatus(status string) bool {
	switch status {
	case assetbiz.HostInspectionStatusSuccess, assetbiz.HostInspectionStatusPartialFailed, assetbiz.HostInspectionStatusFailed, assetbiz.HostInspectionStatusTimeout, assetbiz.HostInspectionStatusCanceled:
		return true
	default:
		return false
	}
}

func (s *HostInspectionService) EmailBatch(c *gin.Context) {
	batchID, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	var req assetbiz.HostInspectionEmailRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	batch, err := s.useCase.GetBatchRaw(c.Request.Context(), batchID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "巡检批次不存在")
		return
	}
	if !s.ensureBatchViewPermission(c, batch) {
		return
	}
	if !s.ensureEmailUseCase(c) {
		return
	}
	req.OperatorID = rbacService.GetUserID(c)
	req.OperatorName = rbacService.GetUsername(c)
	result, err := s.emailUseCase.EmailBatch(c.Request.Context(), batchID, req)
	if err != nil {
		writeHostInspectionEmailError(c, err, "发送巡检批次邮件")
		return
	}
	response.Success(c, result)
}

func (s *HostInspectionService) exportReportData(ctx context.Context, reportID uint, format string) ([]byte, string, string, error) {
	switch format {
	case hostInspectionExportFormatXLSX:
		data, filename, err := s.useCase.ExportReportXLSX(ctx, reportID)
		return data, filename, xlsxContentType, err
	case hostInspectionExportFormatPDF:
		data, filename, err := s.useCase.ExportReportPDF(ctx, reportID)
		return data, filename, pdfContentType, err
	default:
		data, filename, err := s.useCase.ExportReportDOCX(ctx, reportID)
		return data, filename, docxContentType, err
	}
}

func (s *HostInspectionService) exportBatchData(ctx context.Context, batchID uint, format string) ([]byte, string, string, error) {
	switch format {
	case hostInspectionExportFormatXLSX:
		data, filename, err := s.useCase.ExportBatchXLSX(ctx, batchID)
		return data, filename, xlsxContentType, err
	case hostInspectionExportFormatPDF:
		data, filename, err := s.useCase.ExportBatchPDF(ctx, batchID)
		return data, filename, pdfContentType, err
	default:
		data, filename, err := s.useCase.ExportBatchDOCX(ctx, batchID)
		return data, filename, docxContentType, err
	}
}

func (s *HostInspectionService) ensureBatchViewPermission(c *gin.Context, batch *assetbiz.HostInspectionBatch) bool {
	userID := rbacService.GetUserID(c)
	if userID == 0 || batch == nil {
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
		return false
	}
	var admin bool
	if s.assetPermissionUseCase != nil {
		isAdmin, err := s.assetPermissionUseCase.IsAdmin(c.Request.Context(), userID)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "权限检查失败")
			return false
		}
		admin = isAdmin
	}
	if !admin && batch.OperatorID != userID {
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
		return false
	}
	if admin {
		return true
	}
	hostIDs, err := s.useCase.GetBatchHostIDs(c.Request.Context(), batch.ID)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "权限检查失败")
		return false
	}
	for _, hostID := range hostIDs {
		if !s.ensureHostViewPermission(c, hostID) {
			return false
		}
	}
	return true
}

func (s *HostInspectionService) ensureHostViewPermission(c *gin.Context, hostID uint) bool {
	userID := rbacService.GetUserID(c)
	allowed, err := s.assetPermissionUseCase.CheckHostOperationPermission(c.Request.Context(), userID, hostID, rbacbiz.PermissionView)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "权限检查失败")
		return false
	}
	if !allowed {
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
		return false
	}
	return true
}

func (s *HostInspectionService) ensureEmailUseCase(c *gin.Context) bool {
	if s.emailUseCase == nil {
		response.ErrorCode(c, http.StatusServiceUnavailable, "主机巡检邮件发送服务未配置")
		return false
	}
	return true
}

func writeHostInspectionEmailError(c *gin.Context, err error, action string) {
	if err == nil {
		return
	}
	message := err.Error()
	switch {
	case strings.Contains(message, "不存在"), strings.Contains(message, "record not found"):
		if strings.Contains(action, "批次") {
			response.ErrorCode(c, http.StatusNotFound, "巡检批次不存在")
		} else {
			response.ErrorCode(c, http.StatusNotFound, "巡检报告不存在")
		}
	case strings.Contains(message, "才能发送"),
		strings.Contains(message, "邮箱地址"),
		strings.Contains(message, "邮件通道"),
		strings.Contains(message, "附件超过"),
		strings.Contains(message, "支持"):
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+message)
	default:
		response.ErrorCode(c, http.StatusInternalServerError, action+"失败: "+message)
	}
}

func currentInspectionOperator(c *gin.Context) assetbiz.HostInspectionOperator {
	return assetbiz.HostInspectionOperator{
		ID:       rbacService.GetUserID(c),
		Username: rbacService.GetUsername(c),
	}
}

func parseInspectionUintParam(c *gin.Context, name string) (uint, bool) {
	value, err := strconv.ParseUint(c.Param(name), 10, 32)
	if err != nil || value == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的ID")
		return 0, false
	}
	return uint(value), true
}

func parseUintQuery(c *gin.Context, name string) uint {
	value := strings.TrimSpace(c.Query(name))
	if value == "" {
		return 0
	}
	id, err := strconv.ParseUint(value, 10, 32)
	if err != nil {
		return 0
	}
	return uint(id)
}

func parseIntQuery(c *gin.Context, name string, defaultValue int) int {
	value, err := strconv.Atoi(c.DefaultQuery(name, strconv.Itoa(defaultValue)))
	if err != nil || value <= 0 {
		return defaultValue
	}
	return value
}

func parseTimeQuery(value string) *time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	layouts := []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			return &t
		}
	}
	return nil
}

func normalizeHostInspectionExportFormat(format string) (string, bool) {
	format = strings.ToLower(strings.TrimSpace(format))
	switch format {
	case "", "docx":
		return hostInspectionExportFormatDOCX, true
	case "xlsx", "excel":
		return hostInspectionExportFormatXLSX, true
	case "pdf":
		return hostInspectionExportFormatPDF, true
	default:
		return "", false
	}
}

func writeInspectionDownload(c *gin.Context, filename string, contentType string, data []byte) {
	if strings.TrimSpace(filename) == "" {
		filename = "host-inspection"
	}
	if strings.TrimSpace(contentType) == "" {
		contentType = "application/octet-stream"
	}
	c.Header("Content-Type", contentType)
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", url.QueryEscape(filename)))
	c.Data(http.StatusOK, contentType, data)
}
