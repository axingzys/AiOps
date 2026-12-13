// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies
// of the Software, and to permit persons to whom the Software is furnished to do
// so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.

package asset

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

type CloudBillingService struct {
	useCase *assetbiz.CloudBillingUseCase
}

func NewCloudBillingService(useCase *assetbiz.CloudBillingUseCase) *CloudBillingService {
	return &CloudBillingService{useCase: useCase}
}

func (s *CloudBillingService) StartAutoSync(ctx context.Context, opts assetbiz.CloudBillingAutoSyncOptions) *assetbiz.CloudBillingAutoSyncScheduler {
	if s == nil || s.useCase == nil {
		return nil
	}
	return s.useCase.StartAutoSyncScheduler(ctx, opts)
}

// GetOverview returns the selected account/provider/period total and its
// previous-month comparison.
func (s *CloudBillingService) GetOverview(c *gin.Context) {
	query, ok := parseCloudBillingQuery(c)
	if !ok {
		return
	}
	data, err := s.useCase.GetOverview(c.Request.Context(), query)
	if err != nil {
		writeCloudBillingError(c, "获取费用概览失败: ", err)
		return
	}
	response.Success(c, data)
}

// ListRecords returns normalized resource-level bills stored from the provider
// APIs. It never exposes an account's cloud credentials or raw source payload.
func (s *CloudBillingService) ListRecords(c *gin.Context) {
	query, ok := parseCloudBillingQuery(c)
	if !ok {
		return
	}
	items, total, err := s.useCase.ListRecords(c.Request.Context(), query)
	if err != nil {
		writeCloudBillingError(c, "查询资源账单失败: ", err)
		return
	}
	response.Success(c, gin.H{
		"list":     items,
		"total":    total,
		"page":     query.Page,
		"pageSize": query.PageSize,
	})
}

// ListBreakdown returns a cost aggregation by account, provider, product,
// region, or payment mode.
func (s *CloudBillingService) ListBreakdown(c *gin.Context) {
	query, ok := parseCloudBillingQuery(c)
	if !ok {
		return
	}
	dimension := strings.TrimSpace(c.DefaultQuery("dimension", "product"))
	limit, err := parseCloudBillingPositiveInt(c.Query("limit"), 20, 100, "数量上限")
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	items, err := s.useCase.ListBreakdown(c.Request.Context(), query, dimension, limit)
	if err != nil {
		writeCloudBillingError(c, "查询费用分布失败: ", err)
		return
	}
	response.Success(c, gin.H{"list": items, "dimension": dimension})
}

// ListSyncJobs returns the audit trail for both manual and scheduled imports.
func (s *CloudBillingService) ListSyncJobs(c *gin.Context) {
	page, err := parseCloudBillingPositiveInt(c.Query("page"), 1, 0, "页码")
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	pageSize, err := parseCloudBillingPositiveInt(c.Query("pageSize"), 20, 100, "每页数量")
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	accountID, ok := parseCloudBillingAccountID(c)
	if !ok {
		return
	}
	amapSourceID, err := parseCloudBillingOptionalUint(c.Query("amapSourceId"), "高德费用数据源 ID")
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	query := assetbiz.CloudBillSyncJobQuery{
		BillingMonth: c.Query("billingMonth"),
		AccountID:    accountID,
		AmapSourceID: amapSourceID,
		Status:       strings.TrimSpace(c.Query("status")),
		Page:         page,
		PageSize:     pageSize,
	}
	items, total, err := s.useCase.ListSyncJobs(c.Request.Context(), query)
	if err != nil {
		writeCloudBillingError(c, "查询同步记录失败: ", err)
		return
	}
	response.Success(c, gin.H{
		"list":     items,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
	})
}

// Sync triggers a synchronous provider refresh. Each account/month writes an
// independent audit job, so one failed cloud account does not discard another
// account's successful data.
func (s *CloudBillingService) Sync(c *gin.Context) {
	var req assetbiz.CloudBillSyncRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	result, err := s.useCase.Sync(c.Request.Context(), req, assetbiz.CloudBillSyncTriggerManual)
	if err != nil {
		writeCloudBillingError(c, "同步云费用失败: ", err)
		return
	}
	message := "云费用同步完成"
	if result != nil && result.FailedCount > 0 {
		message = "云费用同步完成，部分账号或账期失败"
	}
	response.SuccessWithMessage(c, message, result)
}

// SyncAliyunBillDetails explicitly fetches the Alibaba Cloud QueryBill detail
// stream for one month. It is separate from the normal snapshot sync because
// the provider has a different record granularity. The use case stages and
// validates the detailed result before it can fill any blank timing fields.
func (s *CloudBillingService) SyncAliyunBillDetails(c *gin.Context) {
	var req assetbiz.AliyunBillDetailSyncRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if strings.TrimSpace(req.BillingMonth) == "" {
		response.ErrorCode(c, http.StatusBadRequest, "阿里云详单补全必须指定账期")
		return
	}
	if len(req.AccountIDs) == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "阿里云详单补全必须选择至少一个云账号")
		return
	}
	result, err := s.useCase.SyncAliyunBillDetails(c.Request.Context(), req)
	if err != nil {
		writeCloudBillingError(c, "补全阿里云账单时间失败: ", err)
		return
	}
	message := "阿里云详单校验完成"
	if result != nil && result.FailedCount > 0 {
		message = "阿里云详单校验完成，部分账号未通过校验"
	}
	response.SuccessWithMessage(c, message, result)
}

// SyncAliyunBillDates fills date-level billing coverage through Alibaba Cloud's
// DAILY resource-bill API. It is intentionally distinct from the QueryBill and
// OSS detail workflows: it has day, not timestamp, granularity and never
// changes the monthly bill amounts.
func (s *CloudBillingService) SyncAliyunBillDates(c *gin.Context) {
	var req assetbiz.AliyunBillDateSyncRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if strings.TrimSpace(req.BillingMonth) == "" {
		response.ErrorCode(c, http.StatusBadRequest, "阿里云账单日补全必须指定账期")
		return
	}
	if len(req.AccountIDs) == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "阿里云账单日补全必须选择至少一个云账号")
		return
	}
	result, err := s.useCase.SyncAliyunBillDates(c.Request.Context(), req)
	if err != nil {
		writeCloudBillingError(c, "补全阿里云账单日失败: ", err)
		return
	}
	message := "阿里云账单日补全完成"
	if result != nil && result.FailedCount > 0 {
		message = "阿里云账单日补全完成，部分账号失败"
	}
	response.SuccessWithMessage(c, message, result)
}

// ListAmapBillingSources exposes only safe configuration metadata. Browser
// session cookies are deliberately excluded from all list and detail responses.
func (s *CloudBillingService) ListAmapBillingSources(c *gin.Context) {
	items, err := s.useCase.ListAmapBillingSources(c.Request.Context())
	if err != nil {
		writeCloudBillingError(c, "查询高德费用数据源失败: ", err)
		return
	}
	response.Success(c, gin.H{"list": items})
}

// CreateAmapBillingSource creates a read-only, authorized Amap billing source.
// The request may contain a session cookie, but neither the handler nor the
// use case returns or logs it.
func (s *CloudBillingService) CreateAmapBillingSource(c *gin.Context) {
	var req assetbiz.AmapBillingSourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	item, err := s.useCase.CreateAmapBillingSource(c.Request.Context(), req)
	if err != nil {
		writeCloudBillingError(c, "保存高德费用数据源失败: ", err)
		return
	}
	response.SuccessWithMessage(c, "高德费用数据源已保存；Cookie 已加密且不会回显", item)
}

func (s *CloudBillingService) UpdateAmapBillingSource(c *gin.Context) {
	id, ok := parseCloudBillingPathID(c, "高德费用数据源")
	if !ok {
		return
	}
	var req assetbiz.AmapBillingSourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	item, err := s.useCase.UpdateAmapBillingSource(c.Request.Context(), id, req)
	if err != nil {
		writeCloudBillingError(c, "更新高德费用数据源失败: ", err)
		return
	}
	response.Success(c, item)
}

func (s *CloudBillingService) DeleteAmapBillingSource(c *gin.Context) {
	id, ok := parseCloudBillingPathID(c, "高德费用数据源")
	if !ok {
		return
	}
	if err := s.useCase.DeleteAmapBillingSource(c.Request.Context(), id); err != nil {
		writeCloudBillingError(c, "删除高德费用数据源失败: ", err)
		return
	}
	response.SuccessWithMessage(c, "高德费用数据源已删除，已加密 Cookie 配置已永久移除", nil)
}

// VerifyAmapBillingSource performs a read-only authorization check. It does
// not fetch or persist bill records, so operators can safely validate a rotated
// browser session before enabling the collector in the next phase.
func (s *CloudBillingService) VerifyAmapBillingSource(c *gin.Context) {
	id, ok := parseCloudBillingPathID(c, "高德费用数据源")
	if !ok {
		return
	}
	item, err := s.useCase.VerifyAmapBillingSource(c.Request.Context(), id)
	if err != nil {
		writeCloudBillingError(c, "验证高德授权 Cookie 失败: ", err)
		return
	}
	response.SuccessWithMessage(c, "高德授权 Cookie 验证成功", item)
}

// ProbeAmapBillingSource performs a read-only field-shape probe against the
// fixed billing endpoint. It does not persist a raw response or write bill
// rows; the reply contains only safe field paths and import readiness.
func (s *CloudBillingService) ProbeAmapBillingSource(c *gin.Context) {
	id, ok := parseCloudBillingPathID(c, "高德费用数据源")
	if !ok {
		return
	}
	var req struct {
		BillingMonth string `json:"billingMonth"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	source, probe, err := s.useCase.ProbeAmapBillingSource(c.Request.Context(), id, req.BillingMonth)
	if err != nil {
		writeCloudBillingError(c, "探测高德账单字段失败: ", err)
		return
	}
	message := "高德账单字段探测完成"
	if probe != nil && !probe.CanImport {
		message = "高德账单字段探测完成，当前响应不会写入费用数据"
	}
	response.SuccessWithMessage(c, message, gin.H{"source": source, "probe": probe})
}

// SyncAmap triggers the approved, read-only Amap collector. A partial/latest
// charge response is upserted only; the collector is forbidden to wipe a
// month unless the provider response proved complete coverage.
func (s *CloudBillingService) SyncAmap(c *gin.Context) {
	var req assetbiz.AmapBillingSyncRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	result, err := s.useCase.SyncAmap(c.Request.Context(), req, assetbiz.CloudBillSyncTriggerManualAmap)
	if err != nil {
		writeCloudBillingError(c, "同步高德费用失败: ", err)
		return
	}
	message := "高德费用同步完成"
	if result != nil && result.FailedCount > 0 {
		message = "高德费用同步完成，部分数据源或账期失败"
	}
	response.SuccessWithMessage(c, message, result)
}

// ListAmapServiceUsage returns the latest non-financial quota snapshot per
// service. It deliberately has its own endpoint so usage counters cannot be
// mistaken for bill amounts by the resource-bill UI.
func (s *CloudBillingService) ListAmapServiceUsage(c *gin.Context) {
	sourceID, err := parseCloudBillingOptionalUint(c.Query("sourceId"), "高德费用数据源 ID")
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	items, err := s.useCase.ListAmapServiceUsage(c.Request.Context(), sourceID)
	if err != nil {
		writeCloudBillingError(c, "查询高德服务用量失败: ", err)
		return
	}
	response.Success(c, gin.H{"list": items})
}

// SyncAmapServiceUsage fetches only the fixed, read-only Amap product
// usage routes. It does not invoke the billing importer and does not save a
// Cookie or upstream response body.
func (s *CloudBillingService) SyncAmapServiceUsage(c *gin.Context) {
	id, ok := parseCloudBillingPathID(c, "高德费用数据源")
	if !ok {
		return
	}
	result, err := s.useCase.SyncAmapServiceUsage(c.Request.Context(), id)
	if err != nil {
		writeCloudBillingError(c, "同步高德服务用量失败: ", err)
		return
	}
	response.SuccessWithMessage(c, "高德服务用量同步完成", result)
}

func (s *CloudBillingService) ListAliyunBillOSSSources(c *gin.Context) {
	items, err := s.useCase.ListAliyunBillOSSSources(c.Request.Context())
	if err != nil {
		writeCloudBillingError(c, "查询阿里云 OSS 账单来源失败: ", err)
		return
	}
	response.Success(c, gin.H{"list": items})
}

func (s *CloudBillingService) CreateAliyunBillOSSSource(c *gin.Context) {
	var req assetbiz.AliyunBillOSSSourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	item, err := s.useCase.CreateAliyunBillOSSSource(c.Request.Context(), req)
	if err != nil {
		writeCloudBillingError(c, "保存阿里云 OSS 账单来源失败: ", err)
		return
	}
	response.SuccessWithMessage(c, "阿里云 OSS 账单来源已保存；尚未创建或修改阿里云账单订阅", item)
}

func (s *CloudBillingService) UpdateAliyunBillOSSSource(c *gin.Context) {
	id, ok := parseCloudBillingPathID(c, "阿里云 OSS 账单来源")
	if !ok {
		return
	}
	var req assetbiz.AliyunBillOSSSourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	item, err := s.useCase.UpdateAliyunBillOSSSource(c.Request.Context(), id, req)
	if err != nil {
		writeCloudBillingError(c, "更新阿里云 OSS 账单来源失败: ", err)
		return
	}
	response.Success(c, item)
}

func (s *CloudBillingService) DeleteAliyunBillOSSSource(c *gin.Context) {
	id, ok := parseCloudBillingPathID(c, "阿里云 OSS 账单来源")
	if !ok {
		return
	}
	if err := s.useCase.DeleteAliyunBillOSSSource(c.Request.Context(), id); err != nil {
		writeCloudBillingError(c, "删除阿里云 OSS 账单来源失败: ", err)
		return
	}
	response.SuccessWithMessage(c, "阿里云 OSS 账单来源已删除；不会删除 OSS 文件或阿里云订阅", nil)
}

func (s *CloudBillingService) ScanAliyunBillOSSObjects(c *gin.Context) {
	id, ok := parseCloudBillingPathID(c, "阿里云 OSS 账单来源")
	if !ok {
		return
	}
	var req struct {
		BillingMonth string `json:"billingMonth"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if strings.TrimSpace(req.BillingMonth) == "" {
		response.ErrorCode(c, http.StatusBadRequest, "扫描 OSS 账单文件必须指定账期")
		return
	}
	items, err := s.useCase.ScanAliyunBillOSSObjects(c.Request.Context(), id, req.BillingMonth)
	if err != nil {
		writeCloudBillingError(c, "扫描阿里云 OSS 账单文件失败: ", err)
		return
	}
	response.Success(c, gin.H{"list": items})
}

func (s *CloudBillingService) ListAliyunBillOSSImports(c *gin.Context) {
	page, err := parseCloudBillingPositiveInt(c.Query("page"), 1, 0, "页码")
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	pageSize, err := parseCloudBillingPositiveInt(c.Query("pageSize"), 20, 200, "每页数量")
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	sourceID, err := parseCloudBillingOptionalUint(c.Query("sourceId"), "阿里云 OSS 账单来源 ID")
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	items, total, err := s.useCase.ListAliyunBillOSSImports(c.Request.Context(), assetbiz.AliyunBillOSSImportQuery{
		SourceID:     sourceID,
		BillingMonth: strings.TrimSpace(c.Query("billingMonth")),
		Page:         page,
		PageSize:     pageSize,
	})
	if err != nil {
		writeCloudBillingError(c, "查询阿里云 OSS 账单导入记录失败: ", err)
		return
	}
	response.Success(c, gin.H{"list": items, "total": total, "page": page, "pageSize": pageSize})
}

func (s *CloudBillingService) ImportAliyunBillOSSDetails(c *gin.Context) {
	var req assetbiz.AliyunBillOSSImportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	result, err := s.useCase.ImportAliyunBillOSSDetails(c.Request.Context(), req)
	if err != nil {
		writeCloudBillingError(c, "导入阿里云 OSS 账单详单失败: ", err)
		return
	}
	message := "阿里云 OSS 账单详单导入完成"
	if result != nil && (result.FailedCount > 0 || result.SkippedCount > 0) {
		message = "阿里云 OSS 账单详单导入完成，部分文件未回填"
	}
	response.SuccessWithMessage(c, message, result)
}

func parseCloudBillingQuery(c *gin.Context) (assetbiz.CloudBillQuery, bool) {
	page, err := parseCloudBillingPositiveInt(c.Query("page"), 1, 0, "页码")
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return assetbiz.CloudBillQuery{}, false
	}
	pageSize, err := parseCloudBillingPositiveInt(c.Query("pageSize"), 20, 200, "每页数量")
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return assetbiz.CloudBillQuery{}, false
	}
	accountID, ok := parseCloudBillingAccountID(c)
	if !ok {
		return assetbiz.CloudBillQuery{}, false
	}
	amapSourceID, err := parseCloudBillingOptionalUint(c.Query("amapSourceId"), "高德费用数据源 ID")
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return assetbiz.CloudBillQuery{}, false
	}
	matchStatus := strings.TrimSpace(c.Query("matchStatus"))
	if matchStatus == "" {
		matchStatus = "all"
	}
	if matchStatus != "all" && matchStatus != "matched" && matchStatus != "unmatched" {
		response.ErrorCode(c, http.StatusBadRequest, "关联状态仅支持 all、matched 或 unmatched")
		return assetbiz.CloudBillQuery{}, false
	}
	provider := strings.ToLower(strings.TrimSpace(c.Query("provider")))
	if provider != "" && provider != assetbiz.CloudBillingProviderAliyun && provider != assetbiz.CloudBillingProviderTencent && provider != assetbiz.CloudBillingProviderAmap {
		response.ErrorCode(c, http.StatusBadRequest, "供应商仅支持 aliyun、tencent 或 amap")
		return assetbiz.CloudBillQuery{}, false
	}
	includeTencentZero := false
	if raw, exists := c.GetQuery("includeTencentZero"); exists && strings.TrimSpace(raw) != "" {
		value, err := strconv.ParseBool(strings.TrimSpace(raw))
		if err != nil {
			response.ErrorCode(c, http.StatusBadRequest, "是否显示腾讯云 0 元账单仅支持 true 或 false")
			return assetbiz.CloudBillQuery{}, false
		}
		includeTencentZero = value
	}
	return assetbiz.CloudBillQuery{
		BillingMonth:       strings.TrimSpace(c.Query("billingMonth")),
		Provider:           provider,
		AccountID:          accountID,
		AmapSourceID:       amapSourceID,
		Product:            strings.TrimSpace(c.Query("product")),
		Region:             strings.TrimSpace(c.Query("region")),
		Keyword:            strings.TrimSpace(c.Query("keyword")),
		MatchStatus:        matchStatus,
		IncludeTencentZero: includeTencentZero,
		Page:               page,
		PageSize:           pageSize,
	}, true
}

func parseCloudBillingAccountID(c *gin.Context) (uint, bool) {
	raw := strings.TrimSpace(c.Query("accountId"))
	if raw == "" {
		return 0, true
	}
	value, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || value == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的云账号ID")
		return 0, false
	}
	return uint(value), true
}

func parseCloudBillingPathID(c *gin.Context, name string) (uint, bool) {
	value, err := parseCloudBillingOptionalUint(c.Param("id"), name+" ID")
	if err != nil || value == 0 {
		message := "无效的" + name + " ID"
		if err != nil {
			message = err.Error()
		}
		response.ErrorCode(c, http.StatusBadRequest, message)
		return 0, false
	}
	return value, true
}

func parseCloudBillingOptionalUint(raw, name string) (uint, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	value, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || value == 0 {
		return 0, fmt.Errorf("无效的%s", name)
	}
	return uint(value), nil
}

func parseCloudBillingPositiveInt(raw string, defaultValue, max int, name string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultValue, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 || (max > 0 && value > max) {
		if max > 0 {
			return 0, fmt.Errorf("%s必须是 1 到 %d 之间的整数", name, max)
		}
		return 0, fmt.Errorf("%s必须是正整数", name)
	}
	return value, nil
}

func writeCloudBillingError(c *gin.Context, prefix string, err error) {
	status := http.StatusInternalServerError
	message := err.Error()
	if strings.Contains(message, "不存在") {
		status = http.StatusNotFound
	} else if strings.Contains(message, "账期") ||
		strings.Contains(message, "最多回溯") ||
		strings.Contains(message, "没有可同步") ||
		strings.Contains(message, "云账号") ||
		strings.Contains(message, "Cookie") ||
		strings.Contains(message, "授权") ||
		strings.Contains(message, "会话未授权") ||
		strings.Contains(message, "已过期") ||
		strings.Contains(message, "格式") ||
		strings.Contains(message, "字段长度") ||
		strings.Contains(message, "不能为空") ||
		strings.Contains(message, "OSS") ||
		strings.Contains(message, "请选择") ||
		strings.Contains(message, "必须") ||
		strings.Contains(message, "不支持的费用汇总维度") {
		status = http.StatusBadRequest
	}
	response.ErrorCode(c, status, prefix+message)
}
