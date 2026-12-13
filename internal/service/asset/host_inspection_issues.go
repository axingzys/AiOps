package asset

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacService "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
)

func decodeInspectionFollowupRequest(c *gin.Context, target any) error {
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 {
		return fmt.Errorf("参数内容读取失败或超过长度限制")
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return fmt.Errorf("参数必须为单个JSON对象")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("参数错误: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("参数必须为单个JSON对象")
	}
	return nil
}

func parseInspectionOptionalID(c *gin.Context, key string) (uint, bool) {
	raw, present := c.GetQuery(key)
	if !present {
		return 0, true
	}
	value, err := strconv.ParseUint(raw, 10, strconv.IntSize)
	if err != nil || value == 0 {
		response.ErrorCode(c, http.StatusBadRequest, key+" 必须为正整数")
		return 0, false
	}
	return uint(value), true
}

func (s *HostInspectionService) issueAccess(c *gin.Context, write bool) (*assetbiz.HostInspectionIssue, bool) {
	if rbacService.GetUserID(c) == 0 || s.assetPermissionUseCase == nil {
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
		return nil, false
	}
	id, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return nil, false
	}
	issue, err := s.useCase.GetIssue(c.Request.Context(), id)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "巡检问题不存在")
		return nil, false
	}
	if !s.ensureHostViewPermission(c, issue.HostID) {
		return nil, false
	}
	if write {
		allowed, err := s.assetPermissionUseCase.CheckHostOperationPermission(c.Request.Context(), rbacService.GetUserID(c), issue.HostID, rbacbiz.PermissionCollect)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "权限检查失败")
			return nil, false
		}
		if !allowed {
			response.ErrorCode(c, http.StatusForbidden, "没有该主机的巡检操作权限")
			return nil, false
		}
	}
	return issue, true
}

func (s *HostInspectionService) ListIssues(c *gin.Context) {
	userID := rbacService.GetUserID(c)
	if userID == 0 || s.assetPermissionUseCase == nil {
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
		return
	}
	hostID, ok := parseInspectionOptionalID(c, "hostId")
	if !ok {
		return
	}
	query, err := assetbiz.NormalizeHostInspectionIssueQuery(assetbiz.HostInspectionIssueQuery{Page: parseIntQuery(c, "page", 1), PageSize: parseIntQuery(c, "pageSize", 20), HostID: hostID, Status: c.Query("status"), Severity: c.Query("severity"), Keyword: c.Query("keyword"), Assignee: c.Query("assignee"), OperatorID: userID})
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	query.AccessibleHostIDs, err = s.assetPermissionUseCase.GetUserAccessibleHostIDsWithPermission(c.Request.Context(), userID, rbacbiz.PermissionView)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询主机权限失败")
		return
	}
	list, total, err := s.useCase.ListIssues(c.Request.Context(), query)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询巡检问题失败")
		return
	}
	response.Success(c, gin.H{"list": list, "total": total, "page": query.Page, "pageSize": query.PageSize})
}

func (s *HostInspectionService) GetIssue(c *gin.Context) {
	issue, ok := s.issueAccess(c, false)
	if !ok {
		return
	}
	detail, err := s.useCase.GetIssueDetail(c.Request.Context(), issue.ID)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取巡检问题失败")
		return
	}
	response.Success(c, detail)
}

func (s *HostInspectionService) ListIssueEvents(c *gin.Context) {
	issue, ok := s.issueAccess(c, false)
	if !ok {
		return
	}
	query, _ := assetbiz.NormalizeHostInspectionIssueQuery(assetbiz.HostInspectionIssueQuery{Page: parseIntQuery(c, "page", 1), PageSize: parseIntQuery(c, "pageSize", 20)})
	list, total, err := s.useCase.ListIssueEvents(c.Request.Context(), issue.ID, query.Page, query.PageSize)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询处理记录失败")
		return
	}
	response.Success(c, gin.H{"list": list, "total": total, "page": query.Page, "pageSize": query.PageSize})
}

func (s *HostInspectionService) ApplyIssueAction(c *gin.Context) {
	issue, ok := s.issueAccess(c, true)
	if !ok {
		return
	}
	var req assetbiz.HostInspectionIssueAction
	if err := decodeInspectionFollowupRequest(c, &req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := s.useCase.ApplyIssueAction(c.Request.Context(), issue.ID, req, currentInspectionOperator(c))
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, assetbiz.ErrHostInspectionIssueConflict) {
			status = http.StatusConflict
		}
		response.ErrorCode(c, status, err.Error())
		return
	}
	response.Success(c, updated)
}

func (s *HostInspectionService) RecheckIssue(c *gin.Context) {
	issue, ok := s.issueAccess(c, true)
	if !ok {
		return
	}
	var req assetbiz.HostInspectionRetryRequest
	if err := decodeInspectionFollowupRequest(c, &req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	report, err := s.useCase.RecheckIssue(c.Request.Context(), issue.ID, req, currentInspectionOperator(c))
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	response.Success(c, gin.H{"issueId": issue.ID, "reportId": report.ID, "reportNo": report.ReportNo, "status": report.Status})
}

func (s *HostInspectionService) CompareReport(c *gin.Context) {
	id, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	if rbacService.GetUserID(c) == 0 || s.assetPermissionUseCase == nil {
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
		return
	}
	report, err := s.useCase.GetReportRaw(c.Request.Context(), id)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "巡检报告不存在")
		return
	}
	if !s.ensureHostViewPermission(c, report.HostID) {
		return
	}
	baselineID, ok := parseInspectionOptionalID(c, "baselineReportId")
	if !ok {
		return
	}
	comparison, err := s.useCase.CompareReport(c.Request.Context(), id, baselineID)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	response.Success(c, comparison)
}

func (s *HostInspectionService) RetryFailedBatch(c *gin.Context) {
	id, ok := parseInspectionUintParam(c, "id")
	if !ok {
		return
	}
	userID := rbacService.GetUserID(c)
	if userID == 0 || s.assetPermissionUseCase == nil {
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
		return
	}
	source, err := s.useCase.GetBatchRaw(c.Request.Context(), id)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "巡检批次不存在")
		return
	}
	if source.OperatorID != userID {
		response.ErrorCode(c, http.StatusForbidden, "权限不足")
		return
	}
	if source.Status == assetbiz.HostInspectionStatusPending || source.Status == assetbiz.HostInspectionStatusRunning {
		response.ErrorCode(c, http.StatusBadRequest, "原批次仍在执行，请等待结束后重试失败项")
		return
	}
	var req assetbiz.HostInspectionRetryRequest
	if err := decodeInspectionFollowupRequest(c, &req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	batch, err := s.useCase.GetBatch(c.Request.Context(), id)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询批次失败项失败")
		return
	}
	hosts := make([]*assetbiz.Host, 0)
	skipped := 0
	seen := make(map[uint]bool)
	for _, item := range batch.Items {
		if !assetbiz.IsHostInspectionRetryable(item.Status) || seen[item.HostID] {
			continue
		}
		seen[item.HostID] = true
		allowed, err := s.assetPermissionUseCase.CheckHostOperationPermission(c.Request.Context(), userID, item.HostID, rbacbiz.PermissionCollect)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "重新检查主机权限失败")
			return
		}
		if !allowed {
			skipped++
			continue
		}
		host, err := s.useCase.GetHostRaw(c.Request.Context(), item.HostID)
		if err != nil {
			skipped++
			continue
		}
		hosts = append(hosts, host)
	}
	if len(hosts) == 0 {
		response.ErrorCode(c, http.StatusForbidden, "没有当前有权限重试的失败主机")
		return
	}
	created, err := s.useCase.RetryFailedBatch(c.Request.Context(), id, hosts, skipped, req, currentInspectionOperator(c))
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	response.Success(c, gin.H{"batchId": created.ID, "batchNo": created.BatchNo, "status": created.Status, "sourceBatchId": id, "acceptedHostCount": created.TotalHosts, "skippedHostCount": created.SkippedCount})
}
