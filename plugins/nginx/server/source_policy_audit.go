package server

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
)

type policyFieldValue struct {
	name   string
	before string
	after  string
}

func (h *Handler) recordSourcePolicyAudits(c *gin.Context, before *model.NginxSource, after *model.NginxSource) {
	if before == nil || after == nil || before.ID == 0 {
		return
	}
	changes := sourcePolicyChanges(before, after)
	if len(changes) == 0 {
		return
	}
	now := time.Now()
	userID := rbac.GetUserID(c)
	audits := make([]model.NginxPolicyChangeAudit, 0, len(changes))
	for _, change := range changes {
		audits = append(audits, model.NginxPolicyChangeAudit{
			SourceID:  before.ID,
			UserID:    userID,
			Action:    "update_source_policy",
			Field:     truncateString(change.name, 100),
			Before:    truncateString(change.before, 4000),
			After:     truncateString(change.after, 4000),
			CreatedAt: now,
		})
	}
	_ = h.db.CreateInBatches(audits, 100).Error
}

func sourcePolicyChanges(before *model.NginxSource, after *model.NginxSource) []policyFieldValue {
	fields := []policyFieldValue{
		{name: "retentionDays", before: fmt.Sprint(before.RetentionDays), after: fmt.Sprint(after.RetentionDays)},
		{name: "securityRetentionDays", before: fmt.Sprint(before.SecurityRetentionDays), after: fmt.Sprint(after.SecurityRetentionDays)},
		{name: "securityHighRetentionDays", before: fmt.Sprint(before.SecurityHighRetentionDays), after: fmt.Sprint(after.SecurityHighRetentionDays)},
		{name: "sessionRetentionDays", before: fmt.Sprint(before.SessionRetentionDays), after: fmt.Sprint(after.SessionRetentionDays)},
		{name: "hourlyRetentionDays", before: fmt.Sprint(before.HourlyRetentionDays), after: fmt.Sprint(after.HourlyRetentionDays)},
		{name: "dailyRetentionDays", before: fmt.Sprint(before.DailyRetentionDays), after: fmt.Sprint(after.DailyRetentionDays)},
		{name: "taskRetentionDays", before: fmt.Sprint(before.TaskRetentionDays), after: fmt.Sprint(after.TaskRetentionDays)},
		{name: "parseFailureRetentionDays", before: fmt.Sprint(before.ParseFailureRetentionDays), after: fmt.Sprint(after.ParseFailureRetentionDays)},
		{name: "retentionAutoCleanupEnabled", before: fmt.Sprint(before.RetentionAutoCleanupEnabled), after: fmt.Sprint(after.RetentionAutoCleanupEnabled)},
		{name: "retentionCleanupIntervalHour", before: fmt.Sprint(before.RetentionCleanupIntervalHour), after: fmt.Sprint(after.RetentionCleanupIntervalHour)},
		{name: "excludeAgentLogSuccess", before: fmt.Sprint(before.ExcludeAgentLogSuccess), after: fmt.Sprint(after.ExcludeAgentLogSuccess)},
		{name: "maskIpEnabled", before: fmt.Sprint(before.MaskIPEnabled), after: fmt.Sprint(after.MaskIPEnabled)},
		{name: "maskQueryEnabled", before: fmt.Sprint(before.MaskQueryEnabled), after: fmt.Sprint(after.MaskQueryEnabled)},
		{name: "sensitiveQueryKeys", before: before.SensitiveQueryKeys, after: after.SensitiveQueryKeys},
		{name: "sessionEnabled", before: fmt.Sprint(before.SessionEnabled), after: fmt.Sprint(after.SessionEnabled)},
		{name: "sessionTimeoutMinutes", before: fmt.Sprint(before.SessionTimeoutMinutes), after: fmt.Sprint(after.SessionTimeoutMinutes)},
		{name: "visitorKeyStrategy", before: before.VisitorKeyStrategy, after: after.VisitorKeyStrategy},
		{name: "visitorKeyHeader", before: before.VisitorKeyHeader, after: after.VisitorKeyHeader},
		{name: "visitorKeyCookie", before: before.VisitorKeyCookie, after: after.VisitorKeyCookie},
		{name: "realIpEnabled", before: fmt.Sprint(before.RealIPEnabled), after: fmt.Sprint(after.RealIPEnabled)},
		{name: "realIpHeaderPriority", before: before.RealIPHeaderPriority, after: after.RealIPHeaderPriority},
		{name: "realIpXffMode", before: before.RealIPXFFMode, after: after.RealIPXFFMode},
		{name: "trustedProxyCidrs", before: before.TrustedProxyCIDRs, after: after.TrustedProxyCIDRs},
		{name: "parserConfigId", before: fmt.Sprint(optionalUint(before.ParserConfigID)), after: fmt.Sprint(optionalUint(after.ParserConfigID))},
		{name: "logFormat", before: before.LogFormat, after: after.LogFormat},
	}
	result := make([]policyFieldValue, 0, len(fields))
	for _, field := range fields {
		if strings.TrimSpace(field.before) != strings.TrimSpace(field.after) {
			result = append(result, field)
		}
	}
	return result
}

func optionalUint(value *uint) uint {
	if value == nil {
		return 0
	}
	return *value
}

func (h *Handler) ListPolicyChangeAudits(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}
	query := h.db.Model(&model.NginxPolicyChangeAudit{})
	if sourceID := strings.TrimSpace(c.Query("sourceId")); sourceID != "" {
		query = query.Where("source_id = ?", sourceID)
	}
	if field := strings.TrimSpace(c.Query("field")); field != "" {
		query = query.Where("field = ?", field)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取策略审计数量失败")
		return
	}
	var audits []model.NginxPolicyChangeAudit
	if err := query.Order("created_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&audits).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取策略审计失败")
		return
	}
	response.Success(c, gin.H{"list": audits, "total": total, "page": page, "pageSize": pageSize})
}
