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
	"github.com/ydcloud-dy/opshub/plugins/nginx/repository"
	"gorm.io/gorm"
)

const (
	factDomainHostExpr   = "COALESCE(NULLIF(COALESCE(u.host,f.legacy_host), ''), '(unknown)')"
	legacyDomainHostExpr = "COALESCE(NULLIF(host, ''), '(unknown)')"
)

func (h *Handler) GetTopDomains(c *gin.Context) {
	sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "10"))
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	startTime, endTime := parseDefaultTimeRange(c)
	scope := c.DefaultQuery("scope", "request")

	type domainRow struct {
		Host          string  `json:"host"`
		RequestCount  int64   `json:"requestCount"`
		PVCount       int64   `json:"pvCount"`
		Status4xx     int64   `json:"status4xx"`
		Status5xx     int64   `json:"status5xx"`
		AvgRequestSec float64 `json:"avgRequestSec"`
		Bandwidth     int64   `json:"bandwidth"`
	}
	var rows []domainRow
	if h.repo.TableExists("nginx_fact_access_logs") && h.repo.TableExists("nginx_dim_url") {
		query := h.db.Table("nginx_fact_history_v1 f").
			Select(`COALESCE(NULLIF(COALESCE(u.host,f.legacy_host), ''), '(unknown)') AS host,
				COUNT(*) AS request_count,
				SUM(CASE WHEN f.include_in_pv = 1 THEN 1 ELSE 0 END) AS pv_count,
				SUM(CASE WHEN f.status >= 400 AND f.status < 500 THEN 1 ELSE 0 END) AS status4xx,
				SUM(CASE WHEN f.status >= 500 AND f.status < 600 THEN 1 ELSE 0 END) AS status5xx,
				COALESCE(AVG(f.request_time), 0) AS avg_request_sec,
				COALESCE(SUM(f.body_bytes_sent), 0) AS bandwidth`).
			Joins("LEFT JOIN nginx_dim_url u ON f.url_id = u.id").
			Where("f.timestamp >= ? AND f.timestamp < ?", startTime, endTime)
		if sourceID > 0 {
			query = query.Where("f.source_id = ?", uint(sourceID))
		}
		if domain := strings.TrimSpace(c.Query("domain")); domain != "" {
			query = applyOverviewDomainFilter(query, "u", domain)
		}
		query = applyOverviewFactScope(query, "f", scope)
		if err := query.Group(factDomainHostExpr).Order("request_count DESC").Limit(limit).Scan(&rows).Error; err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "获取 Top 域名失败")
			return
		}
		if len(rows) > 0 {
			response.Success(c, rows)
			return
		}
	}
	query := h.db.Table(repository.AccessHistoryTable).
		Select(`COALESCE(NULLIF(host, ''), '(unknown)') AS host,
			COUNT(*) AS request_count,
			SUM(CASE WHEN status >= 200 AND status < 400 AND request_type = 'page' AND is_static_asset = 0 AND is_api_request = 0 AND is_health_check = 0 AND is_bot = 0 THEN 1 ELSE 0 END) AS pv_count,
			SUM(CASE WHEN status >= 400 AND status < 500 THEN 1 ELSE 0 END) AS status4xx,
			SUM(CASE WHEN status >= 500 AND status < 600 THEN 1 ELSE 0 END) AS status5xx,
			COALESCE(AVG(request_time), 0) AS avg_request_sec,
			COALESCE(SUM(body_bytes_sent), 0) AS bandwidth`).
		Where("timestamp >= ? AND timestamp < ?", startTime, endTime)
	if sourceID > 0 {
		query = query.Where("source_id = ?", uint(sourceID))
	}
	if domain := strings.TrimSpace(c.Query("domain")); domain != "" {
		query = applyOverviewDomainFilter(query, "", domain)
	}
	query = applyOverviewLegacyScope(query, scope)
	if err := query.Group(legacyDomainHostExpr).Order("request_count DESC").Limit(limit).Scan(&rows).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取 Top 域名失败")
		return
	}
	response.Success(c, rows)
}

func (h *Handler) GetDomainTrend(c *gin.Context) {
	sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	startTime, endTime := parseDefaultTimeRange(c)
	interval := strings.ToLower(strings.TrimSpace(c.DefaultQuery("interval", "day")))
	if interval != "hour" {
		interval = "day"
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "5"))
	if limit <= 0 || limit > 20 {
		limit = 5
	}
	scope := c.DefaultQuery("scope", "request")
	domains := splitCSV(c.Query("domains"))
	if len(domains) == 0 {
		topDomains := h.loadTopDomainNames(uint(sourceID), startTime, endTime, limit, scope)
		domains = topDomains
	}
	type row struct {
		Time          string  `json:"time"`
		Host          string  `json:"host"`
		RequestCount  int64   `json:"requestCount"`
		PVCount       int64   `json:"pvCount"`
		Status4xx     int64   `json:"status4xx"`
		Status5xx     int64   `json:"status5xx"`
		AvgRequestSec float64 `json:"avgRequestSec"`
	}
	rows := make([]row, 0)
	timeExpr := "DATE_FORMAT(f.timestamp, '%Y-%m-%d')"
	if interval == "hour" {
		timeExpr = "DATE_FORMAT(f.timestamp, '%Y-%m-%d %H:00:00')"
	}
	if h.repo.TableExists("nginx_fact_access_logs") && h.repo.TableExists("nginx_dim_url") {
		query := h.db.Table("nginx_fact_history_v1 f").
			Select(timeExpr+` AS time,
				COALESCE(NULLIF(COALESCE(u.host,f.legacy_host), ''), '(unknown)') AS host,
				COUNT(*) AS request_count,
				SUM(CASE WHEN f.include_in_pv = 1 THEN 1 ELSE 0 END) AS pv_count,
				SUM(CASE WHEN f.status >= 400 AND f.status < 500 THEN 1 ELSE 0 END) AS status4xx,
				SUM(CASE WHEN f.status >= 500 AND f.status < 600 THEN 1 ELSE 0 END) AS status5xx,
				COALESCE(AVG(f.request_time), 0) AS avg_request_sec`).
			Joins("LEFT JOIN nginx_dim_url u ON f.url_id = u.id").
			Where("f.timestamp >= ? AND f.timestamp < ?", startTime, endTime)
		if sourceID > 0 {
			query = query.Where("f.source_id = ?", uint(sourceID))
		}
		if len(domains) > 0 {
			query = query.Where("COALESCE(NULLIF(COALESCE(u.host,f.legacy_host), ''), '(unknown)') IN ?", domains)
		}
		query = applyOverviewFactScope(query, "f", scope)
		if err := query.Group("time, " + factDomainHostExpr).Order("time ASC, request_count DESC").Scan(&rows).Error; err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "获取域名趋势失败")
			return
		}
		response.Success(c, rows)
		return
	}
	legacyExpr := strings.ReplaceAll(timeExpr, "f.timestamp", "timestamp")
	query := h.db.Table(repository.AccessHistoryTable).
		Select(legacyExpr+` AS time,
			COALESCE(NULLIF(host, ''), '(unknown)') AS host,
			COUNT(*) AS request_count,
			SUM(CASE WHEN status >= 200 AND status < 400 AND request_type = 'page' AND is_static_asset = 0 AND is_api_request = 0 AND is_health_check = 0 AND is_bot = 0 THEN 1 ELSE 0 END) AS pv_count,
			SUM(CASE WHEN status >= 400 AND status < 500 THEN 1 ELSE 0 END) AS status4xx,
			SUM(CASE WHEN status >= 500 AND status < 600 THEN 1 ELSE 0 END) AS status5xx,
			COALESCE(AVG(request_time), 0) AS avg_request_sec`).
		Where("timestamp >= ? AND timestamp < ?", startTime, endTime)
	if sourceID > 0 {
		query = query.Where("source_id = ?", uint(sourceID))
	}
	if len(domains) > 0 {
		query = query.Where("COALESCE(NULLIF(host, ''), '(unknown)') IN ?", domains)
	}
	query = applyOverviewLegacyScope(query, scope)
	if err := query.Group("time, " + legacyDomainHostExpr).Order("time ASC, request_count DESC").Scan(&rows).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取域名趋势失败")
		return
	}
	response.Success(c, rows)
}

type domainAggregateRebuildRequest struct {
	SourceID  uint   `json:"sourceId"`
	StartTime string `json:"startTime"`
	EndTime   string `json:"endTime"`
	DryRun    bool   `json:"dryRun"`
}

type domainAggregateRebuildResult struct {
	SourceID     uint      `json:"sourceId"`
	StartTime    time.Time `json:"startTime"`
	EndTime      time.Time `json:"endTime"`
	SourceRows   int64     `json:"sourceRows"`
	ExistingRows int64     `json:"existingRows"`
	RebuiltRows  int64     `json:"rebuiltRows"`
}

// RebuildDomainAggregates rebuilds domain-level daily aggregates from fact logs.
func (h *Handler) RebuildDomainAggregates(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermAggregationRun) {
		return
	}
	var req domainAggregateRebuildRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if req.SourceID == 0 {
		if !h.currentUserIsAdmin(c) {
			response.ErrorCode(c, http.StatusForbidden, "全量域名聚合重算仅限管理员")
			return
		}
	} else {
		source, err := h.repo.GetSourceByID(req.SourceID)
		if err != nil {
			response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
			return
		}
		if !h.requireSourceAccess(c, source) {
			return
		}
	}
	startTime, endTime, err := parseDomainRebuildRange(req.StartTime, req.EndTime)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	result, err := h.rebuildDomainDailyAggregates(req.SourceID, startTime, endTime, req.DryRun)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "重算域名聚合失败: "+err.Error())
		return
	}
	response.Success(c, gin.H{"dryRun": req.DryRun, "result": result})
}

// GetDomainCompare compares domain metrics across data sources.
func (h *Handler) GetDomainCompare(c *gin.Context) {
	startTime, endTime := parseDefaultTimeRange(c)
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	sourceIDs := parseUintCSV(c.Query("sourceIds"))
	if sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32); sourceID > 0 {
		sourceIDs = append(sourceIDs, uint(sourceID))
	}
	domains := splitCSV(c.Query("domains"))
	scope := c.DefaultQuery("scope", "request")

	type compareRow struct {
		SourceID      uint    `json:"sourceId"`
		SourceName    string  `json:"sourceName"`
		Host          string  `json:"host"`
		RequestCount  int64   `json:"requestCount"`
		PVCount       int64   `json:"pvCount"`
		UniqueIPs     int64   `json:"uniqueIps"`
		Status4xx     int64   `json:"status4xx"`
		Status5xx     int64   `json:"status5xx"`
		Bandwidth     int64   `json:"bandwidth"`
		AvgRequestSec float64 `json:"avgRequestSec"`
	}
	rows := make([]compareRow, 0)
	if h.repo.TableExists("nginx_agg_domain_daily") && normalizeOverviewMetricScope(scope) == "request" {
		query := h.db.Table("nginx_agg_domain_daily d").
			Select(`d.source_id, COALESCE(s.name, '') AS source_name, d.host,
				SUM(d.request_count) AS request_count,
				SUM(d.pv_count) AS pv_count,
				SUM(d.unique_ips) AS unique_ips,
				SUM(d.status_4xx) AS status4xx,
				SUM(d.status_5xx) AS status5xx,
				SUM(d.total_bandwidth) AS bandwidth,
				COALESCE(AVG(d.avg_request_time), 0) AS avg_request_sec`).
			Joins("LEFT JOIN nginx_sources s ON d.source_id = s.id").
			Where("d.date >= ? AND d.date < ?", truncateToDate(startTime), truncateToDate(endTime.Add(24*time.Hour)))
		if len(sourceIDs) > 0 {
			query = query.Where("d.source_id IN ?", sourceIDs)
		}
		if len(domains) > 0 {
			query = query.Where("d.host IN ?", domains)
		}
		if err := query.Group("d.source_id, source_name, d.host").Order("request_count DESC").Limit(limit).Scan(&rows).Error; err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "获取域名对比失败")
			return
		}
		if len(rows) > 0 {
			response.Success(c, rows)
			return
		}
	}

	query := h.db.Table("nginx_fact_history_v1 f").
		Select(`f.source_id, COALESCE(s.name, '') AS source_name, COALESCE(NULLIF(COALESCE(u.host,f.legacy_host), ''), '(unknown)') AS host,
			COUNT(*) AS request_count,
			SUM(CASE WHEN f.include_in_pv = 1 THEN 1 ELSE 0 END) AS pv_count,
			COUNT(DISTINCT f.ip_id) AS unique_ips,
			SUM(CASE WHEN f.status >= 400 AND f.status < 500 THEN 1 ELSE 0 END) AS status4xx,
			SUM(CASE WHEN f.status >= 500 AND f.status < 600 THEN 1 ELSE 0 END) AS status5xx,
			COALESCE(SUM(f.body_bytes_sent), 0) AS bandwidth,
			COALESCE(AVG(f.request_time), 0) AS avg_request_sec`).
		Joins("LEFT JOIN nginx_dim_url u ON f.url_id = u.id").
		Joins("LEFT JOIN nginx_sources s ON f.source_id = s.id").
		Where("f.timestamp >= ? AND f.timestamp < ?", startTime, endTime)
	if len(sourceIDs) > 0 {
		query = query.Where("f.source_id IN ?", sourceIDs)
	}
	if len(domains) > 0 {
		query = query.Where("COALESCE(NULLIF(COALESCE(u.host,f.legacy_host), ''), '(unknown)') IN ?", domains)
	}
	query = applyOverviewFactScope(query, "f", scope)
	if err := query.Group("f.source_id, COALESCE(s.name, ''), " + factDomainHostExpr).Order("request_count DESC").Limit(limit).Scan(&rows).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取域名对比失败")
		return
	}
	response.Success(c, rows)
}

func (h *Handler) rebuildDomainDailyAggregates(sourceID uint, startTime, endTime time.Time, dryRun bool) (*domainAggregateRebuildResult, error) {
	result := &domainAggregateRebuildResult{SourceID: sourceID, StartTime: startTime, EndTime: endTime}
	query := h.db.Table("nginx_fact_history_v1 f").Joins("LEFT JOIN nginx_dim_url u ON f.url_id = u.id").Where("f.timestamp >= ? AND f.timestamp < ?", startTime, endTime)
	if sourceID > 0 {
		query = query.Where("f.source_id = ?", sourceID)
	}
	if err := query.Count(&result.SourceRows).Error; err != nil {
		return nil, err
	}
	deleteQuery := h.db.Model(&model.NginxAggDomainDaily{}).Where("date >= ? AND date < ?", truncateToDate(startTime), truncateToDate(endTime.Add(24*time.Hour)))
	if sourceID > 0 {
		deleteQuery = deleteQuery.Where("source_id = ?", sourceID)
	}
	if err := deleteQuery.Count(&result.ExistingRows).Error; err != nil {
		return nil, err
	}
	type aggRow struct {
		SourceID       uint
		Date           time.Time
		Host           string
		RequestCount   int64
		PVCount        int64
		UniqueIPs      int64
		Status4xx      int64
		Status5xx      int64
		TotalBandwidth int64
		AvgRequestTime float64
	}
	rows := make([]aggRow, 0)
	selectQuery := h.db.Table("nginx_fact_history_v1 f").
		Select(`f.source_id,
			DATE(f.timestamp) AS date,
			COALESCE(NULLIF(COALESCE(u.host,f.legacy_host), ''), '(unknown)') AS host,
			COUNT(*) AS request_count,
			SUM(CASE WHEN f.include_in_pv = 1 THEN 1 ELSE 0 END) AS pv_count,
			COUNT(DISTINCT f.ip_id) AS unique_ips,
			SUM(CASE WHEN f.status >= 400 AND f.status < 500 THEN 1 ELSE 0 END) AS status4xx,
			SUM(CASE WHEN f.status >= 500 AND f.status < 600 THEN 1 ELSE 0 END) AS status5xx,
			COALESCE(SUM(f.body_bytes_sent), 0) AS total_bandwidth,
			COALESCE(AVG(f.request_time), 0) AS avg_request_time`).
		Joins("LEFT JOIN nginx_dim_url u ON f.url_id = u.id").
		Where("f.timestamp >= ? AND f.timestamp < ?", startTime, endTime)
	if sourceID > 0 {
		selectQuery = selectQuery.Where("f.source_id = ?", sourceID)
	}
	if err := selectQuery.Group("f.source_id, date, host").Scan(&rows).Error; err != nil {
		return nil, err
	}
	result.RebuiltRows = int64(len(rows))
	if dryRun {
		return result, nil
	}
	err := h.db.Transaction(func(tx *gorm.DB) error {
		deleteTx := tx.Where("date >= ? AND date < ?", truncateToDate(startTime), truncateToDate(endTime.Add(24*time.Hour)))
		if sourceID > 0 {
			deleteTx = deleteTx.Where("source_id = ?", sourceID)
		}
		if err := deleteTx.Delete(&model.NginxAggDomainDaily{}).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		aggs := make([]model.NginxAggDomainDaily, 0, len(rows))
		now := time.Now()
		for _, row := range rows {
			aggs = append(aggs, model.NginxAggDomainDaily{
				SourceID:       row.SourceID,
				Date:           truncateToDate(row.Date),
				Host:           truncateString(row.Host, 255),
				RequestCount:   row.RequestCount,
				PVCount:        row.PVCount,
				UniqueIPs:      row.UniqueIPs,
				Status4xx:      row.Status4xx,
				Status5xx:      row.Status5xx,
				TotalBandwidth: row.TotalBandwidth,
				AvgRequestTime: row.AvgRequestTime,
				CreatedAt:      now,
				UpdatedAt:      now,
			})
		}
		return tx.CreateInBatches(aggs, 500).Error
	})
	return result, err
}

func parseDomainRebuildRange(startRaw, endRaw string) (time.Time, time.Time, error) {
	if strings.TrimSpace(startRaw) == "" || strings.TrimSpace(endRaw) == "" {
		return time.Time{}, time.Time{}, fmt.Errorf("请填写 startTime 和 endTime")
	}
	start, err := parseFlexibleTime(startRaw)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("startTime 格式错误")
	}
	end, err := parseFlexibleTime(endRaw)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("endTime 格式错误")
	}
	if !end.After(start) {
		return time.Time{}, time.Time{}, fmt.Errorf("endTime 必须晚于 startTime")
	}
	return start, end, nil
}

func (h *Handler) loadTopDomainNames(sourceID uint, startTime, endTime time.Time, limit int, scope string) []string {
	type row struct {
		Host string
	}
	rows := make([]row, 0, limit)
	if h.repo.TableExists("nginx_fact_access_logs") && h.repo.TableExists("nginx_dim_url") {
		query := h.db.Table("nginx_fact_history_v1 f").
			Select("COALESCE(NULLIF(COALESCE(u.host,f.legacy_host), ''), '(unknown)') AS host").
			Joins("LEFT JOIN nginx_dim_url u ON f.url_id = u.id").
			Where("f.timestamp >= ? AND f.timestamp < ?", startTime, endTime)
		if sourceID > 0 {
			query = query.Where("f.source_id = ?", sourceID)
		}
		query = applyOverviewFactScope(query, "f", scope)
		_ = query.Group(factDomainHostExpr).Order("COUNT(*) DESC").Limit(limit).Scan(&rows).Error
	} else {
		query := h.db.Table(repository.AccessHistoryTable).
			Select("COALESCE(NULLIF(host, ''), '(unknown)') AS host").
			Where("timestamp >= ? AND timestamp < ?", startTime, endTime)
		if sourceID > 0 {
			query = query.Where("source_id = ?", sourceID)
		}
		query = applyOverviewLegacyScope(query, scope)
		_ = query.Group(legacyDomainHostExpr).Order("COUNT(*) DESC").Limit(limit).Scan(&rows).Error
	}
	result := make([]string, 0, len(rows))
	for _, item := range rows {
		result = append(result, item.Host)
	}
	return result
}

func parseUintCSV(raw string) []uint {
	parts := splitCSV(raw)
	result := make([]uint, 0, len(parts))
	seen := map[uint]struct{}{}
	for _, part := range parts {
		parsed, err := strconv.ParseUint(part, 10, 32)
		if err != nil || parsed == 0 {
			continue
		}
		value := uint(parsed)
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func truncateToDate(value time.Time) time.Time {
	return time.Date(value.Year(), value.Month(), value.Day(), 0, 0, 0, 0, value.Location())
}

func splitCSV(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r'
	})
	result := make([]string, 0, len(parts))
	seen := map[string]struct{}{}
	for _, part := range parts {
		value := strings.TrimSpace(part)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func parseDefaultTimeRange(c *gin.Context) (time.Time, time.Time) {
	endTime := time.Now()
	startTime := endTime.Add(-24 * time.Hour)
	for _, name := range []string{"startTime", "start"} {
		if value := strings.TrimSpace(c.Query(name)); value != "" {
			if parsed, err := parseFlexibleTime(value); err == nil {
				startTime = parsed
				break
			}
		}
	}
	for _, name := range []string{"endTime", "end"} {
		if value := strings.TrimSpace(c.Query(name)); value != "" {
			if parsed, err := parseFlexibleTime(value); err == nil {
				endTime = parsed
				break
			}
		}
	}
	return startTime, endTime
}
