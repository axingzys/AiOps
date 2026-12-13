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
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	lru "github.com/hashicorp/golang-lru/v2"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"github.com/ydcloud-dy/opshub/plugins/nginx/repository"
	"github.com/ydcloud-dy/opshub/plugins/nginx/service"
	"gorm.io/gorm"
)

// cacheItem 缓存项
type cacheItem struct {
	data      interface{}
	expiredAt time.Time
}

// overviewCache 概况数据缓存
type overviewCache struct {
	cache *lru.Cache[string, *cacheItem]
	mu    sync.RWMutex
}

// newOverviewCache 创建缓存
func newOverviewCache(size int) *overviewCache {
	cache, _ := lru.New[string, *cacheItem](size)
	return &overviewCache{cache: cache}
}

// get 获取缓存
func (c *overviewCache) get(key string) (interface{}, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	item, ok := c.cache.Get(key)
	if !ok {
		return nil, false
	}
	if time.Now().After(item.expiredAt) {
		c.cache.Remove(key)
		return nil, false
	}
	return item.data, true
}

// set 设置缓存
func (c *overviewCache) set(key string, data interface{}, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.cache.Add(key, &cacheItem{
		data:      data,
		expiredAt: time.Now().Add(ttl),
	})
}

type Handler struct {
	db       *gorm.DB
	repo     *repository.NginxRepository
	geoSvc   *service.GeolocationService
	uaParser *service.UAParser
	cache    *overviewCache // 概况数据缓存
}

func NewHandler(db *gorm.DB) *Handler {
	return &Handler{
		db:       db,
		repo:     repository.NewNginxRepository(db),
		geoSvc:   service.NewGeolocationService(),
		uaParser: service.NewUAParser(),
		cache:    newOverviewCache(100), // 最多缓存100个数据源的概况
	}
}

// ==================== 数据源管理 ====================

// ListSources 获取数据源列表
// @Summary 获取数据源列表
// @Description 分页获取Nginx数据源列表
// @Tags Nginx统计-数据源
// @Accept json
// @Produce json
// @Security Bearer
// @Param page query int false "页码" default(1)
// @Param pageSize query int false "每页数量" default(10)
// @Param type query string false "数据源类型"
// @Param status query int false "状态"
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/sources [get]
func (h *Handler) ListSources(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "10"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 10
	}
	sourceType := c.Query("type")
	statusStr := c.Query("status")
	namespace := c.Query("namespace")

	var status *int
	if statusStr != "" {
		s, _ := strconv.Atoi(statusStr)
		status = &s
	}
	var clusterID *uint
	if clusterIDStr := c.Query("clusterId"); clusterIDStr != "" {
		if id, err := strconv.ParseUint(clusterIDStr, 10, 32); err == nil && id > 0 {
			value := uint(id)
			clusterID = &value
		}
	}

	allowedIDs, isAdmin, err := h.accessibleSourceIDs(c)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "校验数据源权限失败")
		return
	}
	if !isAdmin {
		if len(allowedIDs) == 0 {
			response.Success(c, gin.H{
				"list":     []model.NginxSource{},
				"total":    0,
				"page":     page,
				"pageSize": pageSize,
			})
			return
		}
		var sources []model.NginxSource
		var total int64
		query := h.db.Model(&model.NginxSource{}).Where("id IN ?", allowedIDs)
		if sourceType != "" {
			query = query.Where("type = ?", sourceType)
		}
		if status != nil {
			query = query.Where("status = ?", *status)
		}
		if clusterID != nil && *clusterID > 0 {
			query = query.Where("cluster_id = ?", *clusterID)
		}
		if ns := strings.TrimSpace(namespace); ns != "" {
			query = query.Where("namespace = ?", ns)
		}
		if err := query.Count(&total).Error; err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "获取数据源列表失败")
			return
		}
		if err := query.Offset((page - 1) * pageSize).Limit(pageSize).Order("id DESC").Find(&sources).Error; err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "获取数据源列表失败")
			return
		}
		response.Success(c, gin.H{
			"list":     sources,
			"total":    total,
			"page":     page,
			"pageSize": pageSize,
		})
		return
	}

	sources, total, err := h.repo.ListSources(page, pageSize, sourceType, status, clusterID, namespace)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取数据源列表失败")
		return
	}

	response.Success(c, gin.H{
		"list":     sources,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
	})
}

// GetSource 获取数据源详情
// @Summary 获取数据源详情
// @Description 获取指定数据源的详细信息
// @Tags Nginx统计-数据源
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "数据源ID"
// @Success 200 {object} response.Response "获取成功"
// @Failure 404 {object} response.Response "数据源不存在"
// @Router /nginx/sources/{id} [get]
func (h *Handler) GetSource(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)
	source, err := h.repo.GetSourceByID(uint(id))
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}
	if !h.requireSourceReadAccess(c, source) {
		return
	}
	response.Success(c, source)
}

// CreateSource 创建数据源
// @Summary 创建数据源
// @Description 创建新的Nginx数据源
// @Tags Nginx统计-数据源
// @Accept json
// @Produce json
// @Security Bearer
// @Param body body model.NginxSource true "数据源信息"
// @Success 200 {object} response.Response "创建成功"
// @Failure 400 {object} response.Response "参数错误"
// @Router /nginx/sources [post]
func (h *Handler) CreateSource(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermSourceManage) {
		return
	}
	var source model.NginxSource
	if err := c.ShouldBindJSON(&source); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	if !h.requireSourceAccess(c, &source) {
		return
	}
	source.ID = 0
	if err := h.repo.CreateSource(&source); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "创建数据源失败: "+err.Error())
		return
	}
	response.Success(c, source)
}

// UpdateSource 更新数据源
// @Summary 更新数据源
// @Description 更新指定数据源的信息
// @Tags Nginx统计-数据源
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "数据源ID"
// @Param body body model.NginxSource true "数据源信息"
// @Success 200 {object} response.Response "更新成功"
// @Failure 404 {object} response.Response "数据源不存在"
// @Router /nginx/sources/{id} [put]
func (h *Handler) UpdateSource(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermSourceManage) {
		return
	}
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)
	source, err := h.repo.GetSourceByID(uint(id))
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}
	if !h.requireSourceAccess(c, source) {
		return
	}
	before := *source

	if err := c.ShouldBindJSON(source); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	source.ID = before.ID
	if !h.requireSourceAccess(c, source) {
		return
	}
	if err := h.repo.UpdateSource(source); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "更新数据源失败: "+err.Error())
		return
	}
	h.recordSourcePolicyAudits(c, &before, source)
	response.Success(c, source)
}

// DeleteSource 删除数据源
// @Summary 删除数据源
// @Description 删除指定的数据源
// @Tags Nginx统计-数据源
// @Accept json
// @Produce json
// @Security Bearer
// @Param id path int true "数据源ID"
// @Success 200 {object} response.Response "删除成功"
// @Router /nginx/sources/{id} [delete]
func (h *Handler) DeleteSource(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermSourceManage) {
		return
	}
	id, _ := strconv.ParseUint(c.Param("id"), 10, 32)
	source, err := h.repo.GetSourceByID(uint(id))
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}
	if !h.requireSourceAccess(c, source) {
		return
	}
	if err := h.repo.DeleteSource(uint(id)); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "删除数据源失败")
		return
	}
	response.Success(c, nil)
}

// ==================== 概况统计 ====================

// GetOverview 获取概况统计
// @Summary 获取概况统计
// @Description 获取今日概况统计数据
// @Tags Nginx统计-概况
// @Accept json
// @Produce json
// @Security Bearer
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/overview [get]
func (h *Handler) GetOverview(c *gin.Context) {
	overview, err := h.repo.GetTodayOverview()
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取概况失败")
		return
	}

	// 获取请求趋势（最近24小时）
	trend, err := h.repo.GetRequestsTrend(nil, 24)
	if err == nil {
		overview.RequestsTrend = trend
	}

	response.Success(c, overview)
}

// GetRequestsTrend 获取请求趋势
// @Summary 获取请求趋势
// @Description 获取指定时间范围的请求趋势数据
// @Tags Nginx统计-概况
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int false "数据源ID"
// @Param hours query int false "小时数" default(24)
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/overview/trend [get]
func (h *Handler) GetRequestsTrend(c *gin.Context) {
	hours, _ := strconv.Atoi(c.DefaultQuery("hours", "24"))
	sourceIDStr := c.Query("sourceId")

	var sourceID *uint
	if sourceIDStr != "" {
		id, _ := strconv.ParseUint(sourceIDStr, 10, 32)
		sid := uint(id)
		sourceID = &sid
	}

	trend, err := h.repo.GetRequestsTrend(sourceID, hours)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取趋势数据失败")
		return
	}
	response.Success(c, trend)
}

// ==================== 数据日报 ====================

// GetDailyReport 获取日报数据（从数据库读取已聚合的统计数据）
// @Summary 获取日报数据
// @Description 从数据库获取指定日期范围的Nginx统计日报
// @Tags Nginx统计-数据日报
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int true "数据源ID"
// @Param startDate query string false "开始日期"
// @Param endDate query string false "结束日期"
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/daily-report [get]
func (h *Handler) GetDailyReport(c *gin.Context) {
	sourceIDStr := c.Query("sourceId")
	startDateStr := c.Query("startDate")
	endDateStr := c.Query("endDate")
	hostFilter := strings.TrimSpace(c.Query("host"))

	// 必须选择数据源
	if sourceIDStr == "" {
		response.Success(c, []interface{}{})
		return
	}

	sourceID, _ := strconv.ParseUint(sourceIDStr, 10, 32)
	source, err := h.repo.GetSourceByID(uint(sourceID))
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}

	// 解析日期范围
	var startDate, endDate time.Time
	now := time.Now()

	if startDateStr != "" {
		startDate, _ = time.ParseInLocation("2006-01-02", startDateStr, time.Local)
	} else {
		startDate = now.AddDate(0, 0, -7) // 默认最近7天
	}

	if endDateStr != "" {
		endDate, _ = time.ParseInLocation("2006-01-02", endDateStr, time.Local)
	} else {
		endDate = now
	}
	if hostFilter != "" {
		result, err := h.queryDailyReportByHost(source, startDate, endDate, hostFilter)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "获取域名日报失败: "+err.Error())
			return
		}
		response.Success(c, result)
		return
	}
	requestTimingByDate, err := h.queryDailyRequestTimingSummary(uint(sourceID), startDate, endDate, "")
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取日报耗时状态失败: "+err.Error())
		return
	}

	// 从数据库查询已聚合的统计数据
	stats, err := h.repo.ListDailyStats(uint(sourceID), startDate, endDate)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取数据失败: "+err.Error())
		return
	}

	// 转换为前端期望的格式
	result := make([]map[string]interface{}, 0, len(stats))
	for _, s := range stats {
		dateKey := s.Date.Format("2006-01-02")
		timingSummary := requestTimingByDate[dateKey]
		avgResponseTime := s.AvgResponseTime
		if timingSummary.Observed {
			avgResponseTime = timingSummary.AvgResponseTime
		}
		result = append(result, map[string]interface{}{
			"date":                   dateKey,
			"totalRequests":          s.TotalRequests,
			"uniqueVisitors":         s.UniqueVisitors,
			"totalBandwidth":         s.TotalBandwidth,
			"avgResponseTime":        avgResponseTime,
			"requestTimingAvailable": timingSummary.Observed,
			"requestTimingObserved":  timingSummary.Observed,
			"status2xx":              s.Status2xx,
			"status3xx":              s.Status3xx,
			"status4xx":              s.Status4xx,
			"status5xx":              s.Status5xx,
		})
	}

	response.Success(c, result)
}

func (h *Handler) queryDailyReportByHost(source *model.NginxSource, startDate, endDate time.Time, host string) ([]map[string]interface{}, error) {
	start := time.Date(startDate.Year(), startDate.Month(), startDate.Day(), 0, 0, 0, 0, time.Local)
	end := time.Date(endDate.Year(), endDate.Month(), endDate.Day(), 0, 0, 0, 0, time.Local).Add(24 * time.Hour)
	type row struct {
		Date               string
		TotalRequests      int64
		UniqueVisitors     int64
		TotalBandwidth     int64
		AvgResponseTime    float64
		RequestTimingCount int64
		Status2xx          int64
		Status3xx          int64
		Status4xx          int64
		Status5xx          int64
	}
	sourceID := source.ID
	rows := make([]row, 0)
	if h.repo.TableExists("nginx_fact_access_logs") && h.repo.TableExists("nginx_dim_url") {
		query := h.db.Table("nginx_fact_history_v1 f").
			Select(`DATE(f.timestamp) AS date,
				COUNT(*) AS total_requests,
				COUNT(DISTINCT NULLIF(f.visitor_key_hash, '')) AS unique_visitors,
				COALESCE(SUM(f.body_bytes_sent), 0) AS total_bandwidth,
				COALESCE(AVG(NULLIF(f.request_time, 0)), 0) AS avg_response_time,
				SUM(CASE WHEN f.request_time > 0 THEN 1 ELSE 0 END) AS request_timing_count,
				SUM(CASE WHEN f.status >= 200 AND f.status < 300 THEN 1 ELSE 0 END) AS status2xx,
				SUM(CASE WHEN f.status >= 300 AND f.status < 400 THEN 1 ELSE 0 END) AS status3xx,
				SUM(CASE WHEN f.status >= 400 AND f.status < 500 THEN 1 ELSE 0 END) AS status4xx,
				SUM(CASE WHEN f.status >= 500 AND f.status < 600 THEN 1 ELSE 0 END) AS status5xx`).
			Joins("LEFT JOIN nginx_dim_url u ON f.url_id = u.id").
			Where("f.source_id = ? AND f.timestamp >= ? AND f.timestamp < ? AND COALESCE(u.host,f.legacy_host) = ?", sourceID, start, end, host).
			Group("DATE(f.timestamp)").Order("date DESC")
		if err := query.Scan(&rows).Error; err != nil {
			return nil, err
		}
	} else {
		query := h.db.Table(repository.AccessHistoryTable).
			Select(`DATE(timestamp) AS date,
				COUNT(*) AS total_requests,
				COUNT(DISTINCT remote_addr) AS unique_visitors,
				COALESCE(SUM(body_bytes_sent), 0) AS total_bandwidth,
				COALESCE(AVG(NULLIF(request_time, 0)), 0) AS avg_response_time,
				SUM(CASE WHEN request_time > 0 THEN 1 ELSE 0 END) AS request_timing_count,
				SUM(CASE WHEN status >= 200 AND status < 300 THEN 1 ELSE 0 END) AS status2xx,
				SUM(CASE WHEN status >= 300 AND status < 400 THEN 1 ELSE 0 END) AS status3xx,
				SUM(CASE WHEN status >= 400 AND status < 500 THEN 1 ELSE 0 END) AS status4xx,
				SUM(CASE WHEN status >= 500 AND status < 600 THEN 1 ELSE 0 END) AS status5xx`).
			Where("source_id = ? AND timestamp >= ? AND timestamp < ? AND host = ?", sourceID, start, end, host).
			Group("DATE(timestamp)").Order("date DESC")
		if err := query.Scan(&rows).Error; err != nil {
			return nil, err
		}
	}
	result := make([]map[string]interface{}, 0, len(rows))
	for _, item := range rows {
		requestTimingObserved := item.RequestTimingCount > 0
		result = append(result, map[string]interface{}{
			"date":                   item.Date,
			"host":                   host,
			"totalRequests":          item.TotalRequests,
			"uniqueVisitors":         item.UniqueVisitors,
			"totalBandwidth":         item.TotalBandwidth,
			"avgResponseTime":        item.AvgResponseTime,
			"requestTimingAvailable": requestTimingObserved,
			"requestTimingObserved":  requestTimingObserved,
			"status2xx":              item.Status2xx,
			"status3xx":              item.Status3xx,
			"status4xx":              item.Status4xx,
			"status5xx":              item.Status5xx,
		})
	}
	return result, nil
}

type dailyRequestTimingSummary struct {
	Observed        bool
	AvgResponseTime float64
}

func (h *Handler) queryDailyRequestTimingSummary(sourceID uint, startDate, endDate time.Time, host string) (map[string]dailyRequestTimingSummary, error) {
	start := time.Date(startDate.Year(), startDate.Month(), startDate.Day(), 0, 0, 0, 0, time.Local)
	end := time.Date(endDate.Year(), endDate.Month(), endDate.Day(), 0, 0, 0, 0, time.Local).Add(24 * time.Hour)
	type row struct {
		Date            string
		Count           int64
		AvgResponseTime float64
	}
	rows := make([]row, 0)
	if h.repo.TableExists("nginx_fact_access_logs") {
		query := h.db.Table("nginx_fact_history_v1 f").
			Select("DATE(f.timestamp) AS date, COUNT(*) AS count, COALESCE(AVG(f.request_time), 0) AS avg_response_time").
			Where("f.source_id = ? AND f.timestamp >= ? AND f.timestamp < ? AND f.request_time > 0", sourceID, start, end)
		if host != "" && h.repo.TableExists("nginx_dim_url") {
			query = query.Joins("LEFT JOIN nginx_dim_url u ON f.url_id = u.id").Where("COALESCE(u.host,f.legacy_host) = ?", host)
		}
		if err := query.Group("DATE(f.timestamp)").Scan(&rows).Error; err != nil {
			return nil, err
		}
	} else {
		query := h.db.Table(repository.AccessHistoryTable).
			Select("DATE(timestamp) AS date, COUNT(*) AS count, COALESCE(AVG(request_time), 0) AS avg_response_time").
			Where("source_id = ? AND timestamp >= ? AND timestamp < ? AND request_time > 0", sourceID, start, end)
		if host != "" {
			query = query.Where("host = ?", host)
		}
		if err := query.Group("DATE(timestamp)").Scan(&rows).Error; err != nil {
			return nil, err
		}
	}
	result := make(map[string]dailyRequestTimingSummary, len(rows))
	for _, item := range rows {
		result[item.Date] = dailyRequestTimingSummary{
			Observed:        item.Count > 0,
			AvgResponseTime: item.AvgResponseTime,
		}
	}
	return result, nil
}

// ==================== 访问明细 ====================

// ListAccessLogs 获取访问日志列表
// @Summary 获取访问日志列表
// @Description 分页获取访问日志列表
// @Tags Nginx统计-访问明细
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int true "数据源ID"
// @Param page query int false "页码" default(1)
// @Param pageSize query int false "每页数量" default(20)
// @Param startTime query string false "开始时间"
// @Param endTime query string false "结束时间"
// @Param remoteAddr query string false "客户端IP"
// @Param uri query string false "请求URI"
// @Param status query int false "状态码"
// @Param method query string false "请求方法"
// @Param host query string false "请求主机"
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/access-logs [get]
func (h *Handler) ListAccessLogs(c *gin.Context) {
	sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))

	if sourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}
	source, err := h.repo.GetSourceByID(uint(sourceID))
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}
	if !h.requireSourceReadAccess(c, source) {
		return
	}

	// 解析时间参数
	var startTime, endTime *time.Time
	if st := c.Query("startTime"); st != "" {
		if t, err := time.Parse("2006-01-02 15:04:05", st); err == nil {
			startTime = &t
		}
	}
	if et := c.Query("endTime"); et != "" {
		if t, err := time.Parse("2006-01-02 15:04:05", et); err == nil {
			endTime = &t
		}
	}

	// 构建过滤条件
	filters := make(map[string]interface{})
	if v := c.Query("remoteAddr"); v != "" {
		filters["remoteAddr"] = v
	}
	if v := c.Query("uri"); v != "" {
		filters["uri"] = v
	}
	if v := c.Query("status"); v != "" {
		if s, err := strconv.Atoi(v); err == nil {
			filters["status"] = s
		}
	}
	if v := c.Query("method"); v != "" {
		filters["method"] = v
	}
	if v := c.Query("host"); v != "" {
		filters["host"] = v
	}

	logs, total, requestTimingObserved, err := h.repo.ListAccessLogs(uint(sourceID), page, pageSize, startTime, endTime, filters)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取访问日志失败")
		return
	}
	maskAccessLogsForSource(source, logs)
	requestTimingAvailable := requestTimingObserved || sourceRequestTimingConfigured(source)

	response.Success(c, gin.H{
		"list":                   logs,
		"total":                  total,
		"page":                   page,
		"pageSize":               pageSize,
		"requestTimingAvailable": requestTimingAvailable,
		"requestTimingObserved":  requestTimingObserved,
	})
}

// GetTopURIs 获取 Top URI
// @Summary 获取 Top URI
// @Description 获取访问量最高的URI列表
// @Tags Nginx统计-访问明细
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int true "数据源ID"
// @Param startTime query string false "开始时间"
// @Param endTime query string false "结束时间"
// @Param limit query int false "数量限制" default(10)
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/access-logs/top-uris [get]
func (h *Handler) GetTopURIs(c *gin.Context) {
	sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "10"))
	scope := c.DefaultQuery("scope", "request")

	if sourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}

	// 默认最近24小时
	endTime := time.Now()
	startTime := endTime.Add(-24 * time.Hour)

	if st := c.Query("startTime"); st != "" {
		if t, err := time.Parse("2006-01-02 15:04:05", st); err == nil {
			startTime = t
		}
	}
	if et := c.Query("endTime"); et != "" {
		if t, err := time.Parse("2006-01-02 15:04:05", et); err == nil {
			endTime = t
		}
	}

	results, err := h.repo.GetTopURIs(uint(sourceID), startTime, endTime, limit, scope)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取Top URI失败")
		return
	}
	response.Success(c, results)
}

// GetTopIPs 获取 Top IP
// @Summary 获取 Top IP
// @Description 获取访问量最高的IP列表
// @Tags Nginx统计-访问明细
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int true "数据源ID"
// @Param startTime query string false "开始时间"
// @Param endTime query string false "结束时间"
// @Param limit query int false "数量限制" default(10)
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/access-logs/top-ips [get]
func (h *Handler) GetTopIPs(c *gin.Context) {
	sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "10"))
	scope := c.DefaultQuery("scope", "request")

	if sourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}

	// 默认最近24小时
	endTime := time.Now()
	startTime := endTime.Add(-24 * time.Hour)

	if st := c.Query("startTime"); st != "" {
		if t, err := time.Parse("2006-01-02 15:04:05", st); err == nil {
			startTime = t
		}
	}
	if et := c.Query("endTime"); et != "" {
		if t, err := time.Parse("2006-01-02 15:04:05", et); err == nil {
			endTime = t
		}
	}

	results, err := h.repo.GetTopIPs(uint(sourceID), startTime, endTime, limit, scope)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取Top IP失败")
		return
	}
	response.Success(c, results)
}

// fetchNginxStatsFromHost 实时从主机获取Nginx统计数据
func (h *Handler) fetchNginxStatsFromHost(source *model.NginxSource, startDate, endDate time.Time) ([]map[string]interface{}, error) {
	if source.HostID == nil {
		return nil, fmt.Errorf("数据源未关联主机")
	}

	// 获取主机信息
	var host assetbiz.Host
	if err := h.db.First(&host, *source.HostID).Error; err != nil {
		return nil, fmt.Errorf("获取主机信息失败: %w", err)
	}

	credential, err := resolveCredential(h.db, host.CredentialID)
	if err != nil {
		return nil, fmt.Errorf("解密凭证失败: %w", err)
	}

	// 创建SSH连接
	sshClient, err := createSSHClient(&host, credential)
	if err != nil {
		return nil, fmt.Errorf("SSH连接失败: %w", err)
	}
	defer sshClient.Close()

	// 获取日志路径
	logPath := source.LogPath
	if logPath == "" {
		logPath = "/var/log/nginx/access.log"
	}
	logPath = strings.TrimSpace(logPath)
	if err := validateRemoteLogPath(logPath); err != nil {
		return nil, err
	}

	// 读取日志文件
	session, err := sshClient.NewSession()
	if err != nil {
		return nil, fmt.Errorf("创建SSH会话失败: %w", err)
	}
	defer session.Close()

	// 读取整个日志文件
	output, err := session.CombinedOutput(fmt.Sprintf("cat %s 2>&1", shellQuote(logPath)))
	if err != nil {
		return nil, fmt.Errorf("读取日志文件失败: %s", string(output))
	}

	logContent := string(output)
	if len(logContent) == 0 {
		return nil, fmt.Errorf("日志文件为空: %s", logPath)
	}

	// 解析日志并按日期分组统计
	dailyStats := make(map[string]*DailyStatsData)
	lineCount := 0
	parsedCount := 0
	matchedCount := 0

	scanner := bufio.NewScanner(strings.NewReader(logContent))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		lineCount++

		// 根据日志格式选择解析方式
		var entry *LogEntry
		var err error
		if source.LogFormat == "json" {
			entry, err = parseJSONLogLine(line)
		} else {
			entry, err = parseLogLine(line)
		}
		if err != nil {
			continue
		}
		parsedCount++

		// 检查是否在日期范围内
		if entry.Timestamp.Before(startDate) || entry.Timestamp.After(endDate) {
			continue
		}
		matchedCount++

		// 按日期分组
		dateKey := entry.Timestamp.Format("2006-01-02")
		if _, ok := dailyStats[dateKey]; !ok {
			dailyStats[dateKey] = &DailyStatsData{
				Date:      dateKey,
				UniqueIPs: make(map[string]bool),
			}
		}

		stats := dailyStats[dateKey]
		stats.TotalRequests++
		stats.TotalBandwidth += entry.BodyBytesSent
		stats.UniqueIPs[entry.RemoteAddr] = true

		switch {
		case entry.Status >= 200 && entry.Status < 300:
			stats.Status2xx++
		case entry.Status >= 300 && entry.Status < 400:
			stats.Status3xx++
		case entry.Status >= 400 && entry.Status < 500:
			stats.Status4xx++
		case entry.Status >= 500:
			stats.Status5xx++
		}

		stats.TotalResponseTime += entry.RequestTime
	}

	// 如果没有匹配的数据，返回空数组（不再返回错误）
	if matchedCount == 0 {
		return make([]map[string]interface{}, 0), nil
	}

	// 转换为返回格式 - 使用 make 确保返回空数组而不是 null
	result := make([]map[string]interface{}, 0)
	for dateKey, stats := range dailyStats {
		avgResponseTime := float64(0)
		if stats.TotalRequests > 0 {
			avgResponseTime = stats.TotalResponseTime / float64(stats.TotalRequests)
		}

		result = append(result, map[string]interface{}{
			"date":            dateKey,
			"totalRequests":   stats.TotalRequests,
			"uniqueVisitors":  len(stats.UniqueIPs),
			"totalBandwidth":  stats.TotalBandwidth,
			"avgResponseTime": avgResponseTime,
			"status2xx":       stats.Status2xx,
			"status3xx":       stats.Status3xx,
			"status4xx":       stats.Status4xx,
			"status5xx":       stats.Status5xx,
		})
	}

	// 按日期倒序排序
	sort.Slice(result, func(i, j int) bool {
		return result[i]["date"].(string) > result[j]["date"].(string)
	})

	return result, nil
}

// DailyStatsData 每日统计数据
type DailyStatsData struct {
	Date              string
	TotalRequests     int64
	UniqueIPs         map[string]bool
	TotalBandwidth    int64
	TotalResponseTime float64
	Status2xx         int64
	Status3xx         int64
	Status4xx         int64
	Status5xx         int64
}

// parseLogLine 解析单行Nginx日志 (combined 格式)
func parseLogLine(line string) (*LogEntry, error) {
	// combined 格式: $remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent"
	pattern := regexp.MustCompile(`^(\S+)\s+-\s+(\S+)\s+\[([^\]]+)\]\s+"([^"]+)"\s+(\d+)\s+(\d+)\s+"([^"]*)"\s+"([^"]*)"(?:\s+(\S+))?`)

	matches := pattern.FindStringSubmatch(line)
	if matches == nil {
		return nil, fmt.Errorf("无法解析日志行")
	}

	entry := &LogEntry{
		RemoteAddr: matches[1],
	}

	// 解析时间
	timeStr := matches[3]
	// 先尝试带时区的格式
	t, err := time.Parse("02/Jan/2006:15:04:05 -0700", timeStr)
	if err != nil {
		// 不带时区，使用本地时区解析（Nginx日志通常是服务器本地时间）
		t, err = time.ParseInLocation("02/Jan/2006:15:04:05", timeStr, time.Local)
		if err != nil {
			return nil, fmt.Errorf("解析时间失败")
		}
	}
	entry.Timestamp = t

	// 状态码
	entry.Status, _ = strconv.Atoi(matches[5])

	// 响应体大小
	entry.BodyBytesSent, _ = strconv.ParseInt(matches[6], 10, 64)

	// 请求时间 (可选)
	if len(matches) > 9 && matches[9] != "" && matches[9] != "-" {
		entry.RequestTime, _ = strconv.ParseFloat(matches[9], 64)
	}

	return entry, nil
}

// NginxJSONLog JSON格式的Nginx日志结构
type NginxJSONLog struct {
	TimeLocal     string `json:"time_local"`
	Time          string `json:"time"`       // 备用时间字段
	Timestamp     string `json:"@timestamp"` // 备用时间字段
	RemoteAddr    string `json:"remote_addr"`
	ClientIP      string `json:"client_ip"` // 备用 IP 字段
	Request       string `json:"request"`
	Status        int    `json:"status"`
	StatusStr     string `json:"status_code"` // 备用状态码字段（字符串）
	Bytes         int64  `json:"bytes"`
	BodyBytes     int64  `json:"body_bytes_sent"` // 兼容另一种字段名
	BytesSent     int64  `json:"bytes_sent"`      // 备用字节字段
	RequestTime   string `json:"request_time"`
	UpstreamTime  string `json:"upstream_time"`
	UserAgent     string `json:"user_agent"`
	HTTPUserAgent string `json:"http_user_agent"` // 备用 UA 字段
	Referer       string `json:"referer"`
	HTTPReferer   string `json:"http_referer"` // 备用 referer 字段
	Host          string `json:"host"`
	ServerName    string `json:"server_name"` // 备用 host 字段
	XForwarded    string `json:"x_forwarded"`
	XForwardedFor string `json:"x_forwarded_for"`
}

// parseJSONLogLine 解析JSON格式的Nginx日志
func parseJSONLogLine(line string) (*LogEntry, error) {
	var jsonLog NginxJSONLog
	if err := json.Unmarshal([]byte(line), &jsonLog); err != nil {
		return nil, fmt.Errorf("JSON解析失败: %w", err)
	}

	entry := &LogEntry{
		RemoteAddr: jsonLog.RemoteAddr,
		Status:     jsonLog.Status,
	}

	// 备用 IP 字段
	if entry.RemoteAddr == "" {
		entry.RemoteAddr = jsonLog.ClientIP
	}
	// 处理 X-Forwarded-For
	if entry.RemoteAddr == "" || strings.HasPrefix(entry.RemoteAddr, "10.") || strings.HasPrefix(entry.RemoteAddr, "192.168.") || strings.HasPrefix(entry.RemoteAddr, "172.") {
		xff := jsonLog.XForwarded
		if xff == "" {
			xff = jsonLog.XForwardedFor
		}
		if xff != "" && xff != "-" {
			parts := strings.Split(xff, ",")
			if len(parts) > 0 {
				realIP := strings.TrimSpace(parts[0])
				if realIP != "" && realIP != "-" {
					entry.RemoteAddr = realIP
				}
			}
		}
	}

	// 备用状态码
	if entry.Status == 0 && jsonLog.StatusStr != "" {
		entry.Status, _ = strconv.Atoi(jsonLog.StatusStr)
	}

	// 响应体大小
	if jsonLog.Bytes > 0 {
		entry.BodyBytesSent = jsonLog.Bytes
	} else if jsonLog.BodyBytes > 0 {
		entry.BodyBytesSent = jsonLog.BodyBytes
	} else {
		entry.BodyBytesSent = jsonLog.BytesSent
	}

	// 解析时间 - 支持多种字段和格式
	timeStr := jsonLog.TimeLocal
	if timeStr == "" {
		timeStr = jsonLog.Time
	}
	if timeStr == "" {
		timeStr = jsonLog.Timestamp
	}

	if timeStr == "" {
		return nil, fmt.Errorf("缺少时间字段")
	}

	// 尝试多种时间格式
	var t time.Time
	var parseErr error
	parsed := false

	// 先尝试带时区的格式
	formatsWithTZ := []string{
		"02/Jan/2006:15:04:05 -0700",
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02T15:04:05+08:00",
		"2006-01-02T15:04:05-07:00",
	}
	for _, f := range formatsWithTZ {
		t, parseErr = time.Parse(f, timeStr)
		if parseErr == nil {
			parsed = true
			break
		}
	}

	// 不带时区的格式，使用本地时区解析（Nginx日志通常是服务器本地时间）
	if !parsed {
		formatsWithoutTZ := []string{
			"02/Jan/2006:15:04:05",
			"2006-01-02T15:04:05.000Z",
			"2006-01-02T15:04:05",
			"2006-01-02 15:04:05",
		}
		for _, f := range formatsWithoutTZ {
			t, parseErr = time.ParseInLocation(f, timeStr, time.Local)
			if parseErr == nil {
				parsed = true
				break
			}
		}
	}

	if !parsed {
		return nil, fmt.Errorf("解析时间失败: %s", timeStr)
	}
	entry.Timestamp = t

	// 请求时间
	if jsonLog.RequestTime != "" && jsonLog.RequestTime != "-" {
		entry.RequestTime, _ = strconv.ParseFloat(jsonLog.RequestTime, 64)
	}

	return entry, nil
}

// LogEntry 日志条目
type LogEntry struct {
	Timestamp     time.Time
	RemoteAddr    string
	Status        int
	BodyBytesSent int64
	RequestTime   float64
}

// ==================== 新增统计接口 ====================

// GetTimeSeries 获取时间序列数据
// @Summary 获取时间序列数据
// @Description 获取指定时间范围的时间序列统计数据
// @Tags Nginx统计-分析
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int false "数据源ID"
// @Param startTime query string false "开始时间"
// @Param endTime query string false "结束时间"
// @Param interval query string false "间隔" default(hour)
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/stats/timeseries [get]
func (h *Handler) GetTimeSeries(c *gin.Context) {
	sourceIDStr := c.Query("sourceId")
	interval := c.DefaultQuery("interval", "hour")

	var sourceID *uint
	if sourceIDStr != "" {
		id, _ := strconv.ParseUint(sourceIDStr, 10, 32)
		sid := uint(id)
		sourceID = &sid
	}

	// 默认时间范围
	endTime := time.Now()
	startTime := endTime.Add(-24 * time.Hour)
	if interval == "day" {
		startTime = endTime.AddDate(0, 0, -30)
	}

	if st := c.Query("startTime"); st != "" {
		if t, err := time.Parse("2006-01-02 15:04:05", st); err == nil {
			startTime = t
		} else if t, err := time.Parse("2006-01-02", st); err == nil {
			startTime = t
		}
	}
	if et := c.Query("endTime"); et != "" {
		if t, err := time.Parse("2006-01-02 15:04:05", et); err == nil {
			endTime = t
		} else if t, err := time.Parse("2006-01-02", et); err == nil {
			endTime = t.Add(24*time.Hour - time.Second)
		}
	}

	results, err := h.repo.GetTimeSeries(sourceID, startTime, endTime, interval)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取时间序列数据失败")
		return
	}
	response.Success(c, results)
}

// GetGeoDistribution 获取地理分布统计
// @Summary 获取地理分布统计
// @Description 获取访问者地理位置分布统计
// @Tags Nginx统计-分析
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int false "数据源ID"
// @Param startTime query string false "开始时间"
// @Param endTime query string false "结束时间"
// @Param level query string false "统计级别 country/province/city" default(country)
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/stats/geo [get]
func (h *Handler) GetGeoDistribution(c *gin.Context) {
	sourceIDStr := c.Query("sourceId")
	level := c.DefaultQuery("level", "country")

	var sourceID *uint
	if sourceIDStr != "" {
		id, _ := strconv.ParseUint(sourceIDStr, 10, 32)
		sid := uint(id)
		sourceID = &sid
	}

	// 默认最近7天
	endTime := time.Now()
	startTime := endTime.AddDate(0, 0, -7)

	if st := c.Query("startTime"); st != "" {
		if t, err := time.Parse("2006-01-02 15:04:05", st); err == nil {
			startTime = t
		} else if t, err := time.Parse("2006-01-02", st); err == nil {
			startTime = t
		}
	}
	if et := c.Query("endTime"); et != "" {
		if t, err := time.Parse("2006-01-02 15:04:05", et); err == nil {
			endTime = t
		} else if t, err := time.Parse("2006-01-02", et); err == nil {
			endTime = t.Add(24*time.Hour - time.Second)
		}
	}

	results, err := h.repo.GetGeoDistribution(sourceID, startTime, endTime, level)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取地理分布数据失败")
		return
	}
	response.Success(c, results)
}

// GetBrowserDistribution 获取浏览器分布统计
// @Summary 获取浏览器分布统计
// @Description 获取访问者浏览器分布统计
// @Tags Nginx统计-分析
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int false "数据源ID"
// @Param startTime query string false "开始时间"
// @Param endTime query string false "结束时间"
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/stats/browsers [get]
func (h *Handler) GetBrowserDistribution(c *gin.Context) {
	sourceIDStr := c.Query("sourceId")

	var sourceID *uint
	if sourceIDStr != "" {
		id, _ := strconv.ParseUint(sourceIDStr, 10, 32)
		sid := uint(id)
		sourceID = &sid
	}

	// 默认最近7天
	endTime := time.Now()
	startTime := endTime.AddDate(0, 0, -7)

	if st := c.Query("startTime"); st != "" {
		if t, err := time.Parse("2006-01-02 15:04:05", st); err == nil {
			startTime = t
		} else if t, err := time.Parse("2006-01-02", st); err == nil {
			startTime = t
		}
	}
	if et := c.Query("endTime"); et != "" {
		if t, err := time.Parse("2006-01-02 15:04:05", et); err == nil {
			endTime = t
		} else if t, err := time.Parse("2006-01-02", et); err == nil {
			endTime = t.Add(24*time.Hour - time.Second)
		}
	}

	results, err := h.repo.GetBrowserDistribution(sourceID, startTime, endTime)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取浏览器分布数据失败")
		return
	}
	response.Success(c, results)
}

// GetDeviceDistribution 获取设备分布统计
// @Summary 获取设备分布统计
// @Description 获取访问者设备类型分布统计
// @Tags Nginx统计-分析
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int false "数据源ID"
// @Param startTime query string false "开始时间"
// @Param endTime query string false "结束时间"
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/stats/devices [get]
func (h *Handler) GetDeviceDistribution(c *gin.Context) {
	sourceIDStr := c.Query("sourceId")

	var sourceID *uint
	if sourceIDStr != "" {
		id, _ := strconv.ParseUint(sourceIDStr, 10, 32)
		sid := uint(id)
		sourceID = &sid
	}

	// 默认最近7天
	endTime := time.Now()
	startTime := endTime.AddDate(0, 0, -7)

	if st := c.Query("startTime"); st != "" {
		if t, err := time.Parse("2006-01-02 15:04:05", st); err == nil {
			startTime = t
		} else if t, err := time.Parse("2006-01-02", st); err == nil {
			startTime = t
		}
	}
	if et := c.Query("endTime"); et != "" {
		if t, err := time.Parse("2006-01-02 15:04:05", et); err == nil {
			endTime = t
		} else if t, err := time.Parse("2006-01-02", et); err == nil {
			endTime = t.Add(24*time.Hour - time.Second)
		}
	}

	results, err := h.repo.GetDeviceDistribution(sourceID, startTime, endTime)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取设备分布数据失败")
		return
	}
	response.Success(c, results)
}

// GetTopIPsWithGeo 获取带地理信息的 Top IP
// @Summary 获取带地理信息的 Top IP
// @Description 获取访问量最高的IP列表，包含地理位置信息
// @Tags Nginx统计-分析
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int true "数据源ID"
// @Param startTime query string false "开始时间"
// @Param endTime query string false "结束时间"
// @Param limit query int false "数量限制" default(10)
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/stats/top-ips [get]
func (h *Handler) GetTopIPsWithGeo(c *gin.Context) {
	sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "10"))
	scope := c.DefaultQuery("scope", "request")

	if sourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}

	// 默认最近24小时
	endTime := time.Now()
	startTime := endTime.Add(-24 * time.Hour)

	if st := c.Query("startTime"); st != "" {
		if t, err := time.Parse("2006-01-02 15:04:05", st); err == nil {
			startTime = t
		}
	}
	if et := c.Query("endTime"); et != "" {
		if t, err := time.Parse("2006-01-02 15:04:05", et); err == nil {
			endTime = t
		}
	}

	results, err := h.repo.GetTopIPsWithGeo(uint(sourceID), startTime, endTime, limit, scope)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取Top IP失败")
		return
	}
	response.Success(c, results)
}

// ListAccessLogsWithDimensions 获取带维度信息的访问日志
// @Summary 获取带维度信息的访问日志
// @Description 获取带地理位置、浏览器等维度信息的访问日志
// @Tags Nginx统计-访问明细
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int true "数据源ID"
// @Param page query int false "页码" default(1)
// @Param pageSize query int false "每页数量" default(20)
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/logs [get]
func (h *Handler) ListAccessLogsWithDimensions(c *gin.Context) {
	sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))

	if sourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}
	source, err := h.repo.GetSourceByID(uint(sourceID))
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}
	if !h.requireSourceReadAccess(c, source) {
		return
	}

	// 解析时间参数
	var startTime, endTime *time.Time
	if st := c.Query("startTime"); st != "" {
		if t, err := time.Parse("2006-01-02 15:04:05", st); err == nil {
			startTime = &t
		}
	}
	if et := c.Query("endTime"); et != "" {
		if t, err := time.Parse("2006-01-02 15:04:05", et); err == nil {
			endTime = &t
		}
	}

	// 构建过滤条件
	filters := make(map[string]interface{})
	if v := c.Query("remoteAddr"); v != "" {
		filters["remoteAddr"] = v
	}
	if v := c.Query("uri"); v != "" {
		filters["uri"] = v
	}
	if v := c.Query("status"); v != "" {
		if s, err := strconv.Atoi(v); err == nil {
			filters["status"] = s
		}
	}
	if v := c.Query("method"); v != "" {
		filters["method"] = v
	}
	if v := c.Query("host"); v != "" {
		filters["host"] = v
	}

	logs, total, requestTimingObserved, err := h.repo.ListFactAccessLogsWithDimensions(uint(sourceID), page, pageSize, startTime, endTime, filters)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取访问日志失败")
		return
	}
	maskAccessLogViewsForSource(source, logs)
	requestTimingAvailable := requestTimingObserved || sourceRequestTimingConfigured(source)

	response.Success(c, gin.H{
		"list":                   logs,
		"total":                  total,
		"page":                   page,
		"pageSize":               pageSize,
		"requestTimingAvailable": requestTimingAvailable,
		"requestTimingObserved":  requestTimingObserved,
	})
}

func sourceRequestTimingConfigured(source *model.NginxSource) bool {
	if source == nil {
		return false
	}
	config := strings.ToLower(source.LogFormatConfig)
	return strings.Contains(config, "request_time") ||
		strings.Contains(config, "upstream_response_time") ||
		strings.Contains(config, "upstream_time") ||
		strings.Contains(config, "duration") ||
		strings.Contains(config, "latency")
}

// BackfillGeoData 回填地理位置数据
// @Summary 回填地理位置数据
// @Description 为现有的访问日志回填地理位置信息
// @Tags Nginx统计-数据源
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int false "数据源ID（不指定则处理所有）"
// @Param batchSize query int false "批量处理数量" default(1000)
// @Success 200 {object} response.Response "回填成功"
// @Router /nginx/backfill-geo [post]
func (h *Handler) BackfillGeoData(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermAggregationRun) {
		return
	}
	sourceIDStr := c.Query("sourceId")
	batchSize, _ := strconv.Atoi(c.DefaultQuery("batchSize", "1000"))
	if batchSize <= 0 || batchSize > 5000 {
		batchSize = 1000
	}

	var totalUpdated int64
	var lastID uint64 = 0

	// 分批处理，使用 ID 分页避免重复处理
	for {
		var logs []model.NginxAccessLog

		// 构建查询条件：country 为空或为 "-" 的日志，按 ID 分页
		query := h.db.Table(repository.AccessHistoryTable).
			Where("(country = '' OR country = '-' OR country IS NULL)").
			Where("id > ?", lastID).
			Order("id ASC").
			Limit(batchSize)

		if sourceIDStr != "" {
			sourceID, _ := strconv.ParseUint(sourceIDStr, 10, 32)
			query = query.Where("source_id = ?", sourceID)
		}

		if err := query.Find(&logs).Error; err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "查询日志失败: "+err.Error())
			return
		}

		if len(logs) == 0 {
			break
		}

		// 更新 lastID 用于下一批
		lastID = logs[len(logs)-1].ID

		// 更新每条日志的地理位置信息
		for _, log := range logs {
			geoInfo, _ := h.geoSvc.Lookup(log.RemoteAddr)
			uaInfo := h.uaParser.Parse(log.HTTPUserAgent)

			updates := map[string]interface{}{}

			// 地理位置信息
			if geoInfo != nil {
				if geoInfo.Country != "" {
					updates["country"] = geoInfo.Country
				}
				if geoInfo.Province != "" {
					updates["province"] = geoInfo.Province
				}
				if geoInfo.City != "" {
					updates["city"] = geoInfo.City
				}
				if geoInfo.ISP != "" {
					updates["isp"] = geoInfo.ISP
				}
			}

			// UA 信息（如果为空也一起更新）
			if log.Browser == "" || log.Browser == "-" {
				if uaInfo.Browser != "" {
					updates["browser"] = uaInfo.Browser
				}
				if uaInfo.BrowserVersion != "" {
					updates["browser_version"] = uaInfo.BrowserVersion
				}
				if uaInfo.OS != "" {
					updates["os"] = uaInfo.OS
				}
				if uaInfo.OSVersion != "" {
					updates["os_version"] = uaInfo.OSVersion
				}
				if uaInfo.DeviceType != "" {
					updates["device_type"] = uaInfo.DeviceType
				}
			}

			if len(updates) > 0 {
				if err := h.db.Table(repository.AccessHistoryTable).Where("id = ?", log.ID).Updates(updates).Error; err != nil {
					fmt.Printf("更新日志 %d 失败: %v\n", log.ID, err)
					continue
				}
				totalUpdated++
			}
		}
	}

	response.Success(c, gin.H{
		"message":      "回填完成",
		"totalUpdated": totalUpdated,
	})
}

// ==================== 概况页面接口 ====================

// GetActiveVisitors 获取活跃访客数
// @Summary 获取活跃访客数
// @Description 获取指定站点最近15分钟的活跃访客数
// @Tags Nginx统计-概况
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int true "数据源ID"
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/overview/active-visitors [get]
func (h *Handler) GetActiveVisitors(c *gin.Context) {
	sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	if sourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}

	count, err := h.getOverviewActiveVisitors(uint(sourceID), c.DefaultQuery("scope", "request"), c.Query("domain"), 15)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取活跃访客失败")
		return
	}
	response.Success(c, gin.H{"count": count})
}

// GetCoreMetrics 获取核心指标
// @Summary 获取核心指标
// @Description 获取今日/昨日/预计今日/昨日此时的核心指标
// @Tags Nginx统计-概况
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int true "数据源ID"
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/overview/core-metrics [get]
func (h *Handler) GetCoreMetrics(c *gin.Context) {
	sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	if sourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}

	metrics, err := h.getOverviewCoreMetrics(uint(sourceID), c.DefaultQuery("scope", "request"), c.Query("domain"))
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取核心指标失败")
		return
	}
	response.Success(c, metrics)
}

// GetOverviewTrend 获取概况趋势（UV+PV）
// @Summary 获取概况趋势
// @Description 获取按时/按天的UV和PV趋势数据
// @Tags Nginx统计-概况
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int true "数据源ID"
// @Param mode query string false "模式: hour 或 day" default(hour)
// @Param date query string false "日期(hour模式下指定)" default(今天)
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/overview/overview-trend [get]
func (h *Handler) GetOverviewTrend(c *gin.Context) {
	sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	if sourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}

	mode := c.DefaultQuery("mode", "hour")
	date := c.DefaultQuery("date", time.Now().Local().Format("2006-01-02"))

	points, err := h.getOverviewTrendPoints(uint(sourceID), mode, date, c.DefaultQuery("scope", "request"), c.Query("domain"))
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取趋势数据失败")
		return
	}
	response.Success(c, points)
}

// GetNewVsReturning 获取新老访客对比
// @Summary 获取新老访客对比
// @Description 获取今日和昨日的新老访客对比数据
// @Tags Nginx统计-概况
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int true "数据源ID"
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/overview/new-vs-returning [get]
func (h *Handler) GetNewVsReturning(c *gin.Context) {
	sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	if sourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}

	vc, err := h.getOverviewVisitorComparison(uint(sourceID), c.DefaultQuery("scope", "request"), c.Query("domain"))
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取新老访客数据失败")
		return
	}
	response.Success(c, vc)
}

// GetTopReferers 获取来路排行
// @Summary 获取来路排行
// @Description 获取访客来路域名排行
// @Tags Nginx统计-概况
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int true "数据源ID"
// @Param limit query int false "数量限制" default(10)
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/overview/top-referers [get]
func (h *Handler) GetTopReferers(c *gin.Context) {
	sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "10"))
	if sourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}

	// 默认今日
	now := time.Now().Local()
	start, _ := time.ParseInLocation("2006-01-02", now.Format("2006-01-02"), time.Local)
	end := start.Add(24 * time.Hour)

	items, err := h.getOverviewTopReferers(uint(sourceID), start, end, limit, c.DefaultQuery("scope", "request"), c.Query("domain"))
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取来路排行失败")
		return
	}
	response.Success(c, items)
}

// GetTopPages 获取受访页面排行
// @Summary 获取受访页面排行
// @Description 获取访问量最高的页面排行
// @Tags Nginx统计-概况
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int true "数据源ID"
// @Param limit query int false "数量限制" default(10)
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/overview/top-pages [get]
func (h *Handler) GetTopPages(c *gin.Context) {
	sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "10"))
	if sourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}

	now := time.Now().Local()
	start, _ := time.ParseInLocation("2006-01-02", now.Format("2006-01-02"), time.Local)
	end := start.Add(24 * time.Hour)

	items, err := h.getOverviewTopPages(uint(sourceID), start, end, limit, c.DefaultQuery("scope", "request"), c.Query("domain"))
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取受访页面排行失败")
		return
	}
	response.Success(c, items)
}

// GetTopEntryPages 获取入口页面排行
// @Summary 获取入口页面排行
// @Description 获取用户首次访问的入口页面排行
// @Tags Nginx统计-概况
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int true "数据源ID"
// @Param limit query int false "数量限制" default(10)
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/overview/top-entry-pages [get]
func (h *Handler) GetTopEntryPages(c *gin.Context) {
	sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "10"))
	if sourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}

	now := time.Now().Local()
	start, _ := time.ParseInLocation("2006-01-02", now.Format("2006-01-02"), time.Local)
	end := start.Add(24 * time.Hour)

	items, err := h.getOverviewTopEntryPages(uint(sourceID), start, end, limit, c.DefaultQuery("scope", "request"), c.Query("domain"))
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取入口页面排行失败")
		return
	}
	response.Success(c, items)
}

// GetOverviewGeo 获取概况页地域分布
// @Summary 获取概况页地域分布
// @Description 获取指定站点的地域分布数据
// @Tags Nginx统计-概况
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int true "数据源ID"
// @Param scope query string false "范围: domestic 或 global" default(domestic)
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/overview/geo [get]
func (h *Handler) GetOverviewGeo(c *gin.Context) {
	sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	scope := c.DefaultQuery("scope", "domestic")
	if sourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}

	now := time.Now().Local()
	start, _ := time.ParseInLocation("2006-01-02", now.Format("2006-01-02"), time.Local)
	end := start.Add(24 * time.Hour)

	stats, err := h.getOverviewGeoStats(uint(sourceID), start, end, scope, c.DefaultQuery("metricScope", "request"), c.Query("domain"))
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取地域分布失败")
		return
	}
	response.Success(c, stats)
}

// GetOverviewDevices 获取概况页终端设备分布
// @Summary 获取概况页终端设备分布
// @Description 获取指定站点的终端设备类型分布
// @Tags Nginx统计-概况
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int true "数据源ID"
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/overview/devices [get]
func (h *Handler) GetOverviewDevices(c *gin.Context) {
	sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	if sourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}

	now := time.Now().Local()
	start, _ := time.ParseInLocation("2006-01-02", now.Format("2006-01-02"), time.Local)
	end := start.Add(24 * time.Hour)

	stats, err := h.getOverviewDeviceStats(uint(sourceID), start, end, c.DefaultQuery("metricScope", "request"), c.Query("domain"))
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取终端设备分布失败")
		return
	}
	response.Success(c, stats)
}

// GetOverviewAll 获取概况页所有数据（组合接口，提升性能）
// @Summary 获取概况页所有数据
// @Description 一次性获取概况页所有统计数据，避免多次API调用
// @Tags Nginx统计-概况
// @Accept json
// @Produce json
// @Security Bearer
// @Param sourceId query int true "数据源ID"
// @Param trendMode query string false "趋势模式: hour 或 day" default(hour)
// @Param trendDate query string false "趋势日期(hour模式下指定)" default(今天)
// @Param refresh query bool false "强制刷新缓存" default(false)
// @Success 200 {object} response.Response "获取成功"
// @Router /nginx/overview/all [get]
func (h *Handler) GetOverviewAll(c *gin.Context) {
	sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	if sourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}

	trendMode := c.DefaultQuery("trendMode", "hour")
	trendDate := c.DefaultQuery("trendDate", time.Now().Local().Format("2006-01-02"))
	scope := c.DefaultQuery("scope", "request")
	domain := strings.TrimSpace(c.Query("domain"))
	forceRefresh := c.Query("refresh") == "true"

	// 缓存键
	cacheKey := fmt.Sprintf("overview:%d:%s:%s:%s:%s", sourceID, trendMode, trendDate, scope, domain)

	// 尝试从缓存获取（非强制刷新时）
	if !forceRefresh {
		if cached, ok := h.cache.get(cacheKey); ok {
			response.Success(c, cached)
			return
		}
	}

	// 今日时间范围
	now := time.Now().Local()
	todayStart, _ := time.ParseInLocation("2006-01-02", now.Format("2006-01-02"), time.Local)
	todayEnd := todayStart.Add(24 * time.Hour)

	// 使用 channel 收集结果
	type result struct {
		key   string
		value interface{}
		err   error
	}
	results := make(chan result, 11)

	// 并行查询所有数据
	go func() {
		count, err := h.getOverviewActiveVisitors(uint(sourceID), scope, domain, 15)
		results <- result{"activeVisitors", count, err}
	}()

	go func() {
		metrics, err := h.getOverviewCoreMetrics(uint(sourceID), scope, domain)
		results <- result{"coreMetrics", metrics, err}
	}()

	go func() {
		trend, err := h.getOverviewTrendPoints(uint(sourceID), trendMode, trendDate, scope, domain)
		results <- result{"trend", trend, err}
	}()

	go func() {
		visitors, err := h.getOverviewVisitorComparison(uint(sourceID), scope, domain)
		results <- result{"visitors", visitors, err}
	}()

	go func() {
		referers, err := h.getOverviewTopReferers(uint(sourceID), todayStart, todayEnd, 10, scope, domain)
		results <- result{"topReferers", referers, err}
	}()

	go func() {
		pages, err := h.getOverviewTopPages(uint(sourceID), todayStart, todayEnd, 10, scope, domain)
		results <- result{"topPages", pages, err}
	}()

	go func() {
		entryPages, err := h.getOverviewTopEntryPages(uint(sourceID), todayStart, todayEnd, 10, scope, domain)
		results <- result{"topEntryPages", entryPages, err}
	}()

	go func() {
		geo, err := h.getOverviewGeoStats(uint(sourceID), todayStart, todayEnd, "global", scope, domain)
		results <- result{"geo", geo, err}
	}()

	go func() {
		devices, err := h.getOverviewDeviceStats(uint(sourceID), todayStart, todayEnd, scope, domain)
		results <- result{"devices", devices, err}
	}()

	go func() {
		summary, err := h.getOverviewSessionSummary(uint(sourceID), todayStart, todayEnd, scope, domain)
		results <- result{"sessionSummary", summary, err}
	}()

	go func() {
		metrics, err := h.getOverviewScopeMetrics(uint(sourceID), todayStart, todayEnd, domain)
		results <- result{"scopeMetrics", metrics, err}
	}()

	// 收集所有结果
	data := make(map[string]interface{})
	for i := 0; i < 11; i++ {
		r := <-results
		if r.err != nil {
			// 某个查询失败不影响其他数据，记录空值
			data[r.key] = nil
		} else {
			data[r.key] = r.value
		}
	}

	// 缓存结果（TTL: 30秒，平衡数据实时性和性能）
	h.cache.set(cacheKey, data, 30*time.Second)

	response.Success(c, data)
}

func (h *Handler) getOverviewScopeMetrics(sourceID uint, start, end time.Time, domain string) (gin.H, error) {
	if !h.repo.TableExists("nginx_fact_access_logs") {
		return gin.H{}, nil
	}
	base := h.overviewFactQuery(overviewQueryFilter{
		sourceID: sourceID,
		start:    start,
		end:      end,
		domain:   domain,
	}, false)
	countWhere := func(condition string, args ...interface{}) (int64, error) {
		var count int64
		query := base.Session(&gorm.Session{})
		if condition != "" {
			query = query.Where(condition, args...)
		}
		if err := query.Count(&count).Error; err != nil {
			return 0, err
		}
		return count, nil
	}
	total, err := countWhere("")
	if err != nil {
		return nil, err
	}
	pv, _ := countWhere("f.include_in_pv = ?", true)
	api, _ := countWhere("f.is_api_request = ?", true)
	staticAssets, _ := countWhere("f.is_static_asset = ?", true)
	bot, _ := countWhere("f.is_bot = ?", true)
	security, _ := countWhere("f.include_in_security_stats = ?", true)
	errors, _ := countWhere("f.include_in_error_stats = ?", true)
	return gin.H{
		"request":  total,
		"page":     pv,
		"api":      api,
		"static":   staticAssets,
		"bot":      bot,
		"security": security,
		"errors":   errors,
	}, nil
}

type overviewQueryFilter struct {
	sourceID uint
	start    time.Time
	end      time.Time
	scope    string
	domain   string
}

func normalizeOverviewMetricScope(scope string) string {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "page", "pv":
		return "page"
	case "session":
		return "session"
	case "security":
		return "security"
	case "error", "errors":
		return "error"
	case "api":
		return "api"
	case "static":
		return "static"
	case "bot":
		return "bot"
	default:
		return "request"
	}
}

func applyOverviewFactScope(query *gorm.DB, alias, scope string) *gorm.DB {
	scope = normalizeOverviewMetricScope(scope)
	prefix := ""
	if alias != "" {
		prefix = alias + "."
	}
	switch scope {
	case "page":
		return query.Where(prefix+"include_in_pv = ?", true)
	case "session":
		return query.Where(prefix+"include_in_session = ?", true)
	case "security":
		return query.Where(prefix+"include_in_security_stats = ?", true)
	case "error":
		return query.Where(prefix+"include_in_error_stats = ?", true)
	case "api":
		return query.Where(prefix+"is_api_request = ?", true)
	case "static":
		return query.Where(prefix+"is_static_asset = ?", true)
	case "bot":
		return query.Where(prefix+"is_bot = ?", true)
	default:
		return query
	}
}

func applyOverviewLegacyScope(query *gorm.DB, scope string) *gorm.DB {
	switch normalizeOverviewMetricScope(scope) {
	case "page":
		return query.Where("status >= ? AND status < ? AND request_type = ? AND is_static_asset = ? AND is_api_request = ? AND is_health_check = ? AND is_bot = ?", 200, 400, "page", false, false, false, false)
	case "api":
		return query.Where("is_api_request = ?", true)
	case "static":
		return query.Where("is_static_asset = ?", true)
	case "bot":
		return query.Where("is_bot = ?", true)
	case "error":
		return query.Where("status >= ?", 400)
	default:
		return query
	}
}

func applyOverviewDomainFilter(query *gorm.DB, alias, domain string) *gorm.DB {
	domain = strings.TrimSpace(domain)
	if domain == "" {
		return query
	}
	hostExpr := "host"
	if alias != "" {
		hostExpr = "COALESCE(" + alias + ".host,f.legacy_host)"
	}
	if isUnknownOverviewDomain(domain) {
		return query.Where("(" + hostExpr + " IS NULL OR " + hostExpr + " = '')")
	}
	return query.Where(hostExpr+" = ?", domain)
}

func isUnknownOverviewDomain(domain string) bool {
	value := strings.ToLower(strings.TrimSpace(domain))
	return value == "(unknown)" || value == "__unknown__" || value == "unknown"
}

func (h *Handler) overviewFactQuery(filter overviewQueryFilter, joinURL bool) *gorm.DB {
	filter.scope = normalizeOverviewMetricScope(filter.scope)
	query := h.db.Table("nginx_fact_history_v1 f").
		Where("f.source_id = ? AND f.timestamp >= ? AND f.timestamp < ?", filter.sourceID, filter.start, filter.end)

	needsURLJoin := joinURL || strings.TrimSpace(filter.domain) != ""
	if needsURLJoin {
		if h.repo.TableExists("nginx_dim_url") {
			query = query.Joins("LEFT JOIN nginx_dim_url u ON f.url_id = u.id")
		} else if strings.TrimSpace(filter.domain) != "" {
			query = query.Where("1 = 0")
		}
	}
	query = applyOverviewFactScope(query, "f", filter.scope)
	if strings.TrimSpace(filter.domain) != "" && h.repo.TableExists("nginx_dim_url") {
		query = applyOverviewDomainFilter(query, "u", filter.domain)
	}
	return query
}

func (h *Handler) overviewLegacyQuery(filter overviewQueryFilter) *gorm.DB {
	query := h.db.Table(repository.AccessHistoryTable).
		Where("source_id = ? AND timestamp >= ? AND timestamp < ?", filter.sourceID, filter.start, filter.end)
	if strings.TrimSpace(filter.domain) != "" {
		query = applyOverviewDomainFilter(query, "", filter.domain)
	}
	return applyOverviewLegacyScope(query, filter.scope)
}

func (h *Handler) getOverviewActiveVisitors(sourceID uint, scope, domain string, minutes int) (int64, error) {
	since := time.Now().Add(-time.Duration(minutes) * time.Minute)
	filter := overviewQueryFilter{
		sourceID: sourceID,
		start:    since,
		end:      time.Now(),
		scope:    scope,
		domain:   domain,
	}
	if h.repo.TableExists("nginx_fact_access_logs") {
		var count int64
		err := h.overviewFactQuery(filter, false).
			Where("f.ip_id <> 0").
			Distinct("f.ip_id").
			Count(&count).Error
		return count, err
	}
	if strings.TrimSpace(domain) == "" && normalizeOverviewMetricScope(scope) == "request" {
		return h.repo.GetActiveVisitors(sourceID, minutes)
	}
	var count int64
	err := h.overviewLegacyQuery(filter).
		Where("remote_addr <> ''").
		Distinct("remote_addr").
		Count(&count).Error
	return count, err
}

func (h *Handler) getOverviewCoreMetrics(sourceID uint, scope, domain string) (*model.CoreMetrics, error) {
	if !h.repo.TableExists("nginx_fact_access_logs") {
		return h.repo.GetCoreMetrics(sourceID)
	}

	now := time.Now().Local()
	todayStart := truncateToDay(now)
	tomorrowStart := todayStart.Add(24 * time.Hour)
	yesterdayStart := todayStart.AddDate(0, 0, -1)
	yesterdayNowEnd := yesterdayStart.Add(now.Sub(todayStart))
	if yesterdayNowEnd.After(todayStart) {
		yesterdayNowEnd = todayStart
	}

	today, err := h.getOverviewMetricSet(overviewQueryFilter{sourceID: sourceID, start: todayStart, end: tomorrowStart, scope: scope, domain: domain})
	if err != nil {
		return nil, err
	}
	yesterday, err := h.getOverviewMetricSet(overviewQueryFilter{sourceID: sourceID, start: yesterdayStart, end: todayStart, scope: scope, domain: domain})
	if err != nil {
		return nil, err
	}
	yesterdayNow, err := h.getOverviewMetricSet(overviewQueryFilter{sourceID: sourceID, start: yesterdayStart, end: yesterdayNowEnd, scope: scope, domain: domain})
	if err != nil {
		return nil, err
	}

	realtime, err := h.getOverviewCount(overviewQueryFilter{sourceID: sourceID, start: now.Add(-time.Minute), end: now, scope: scope, domain: domain})
	if err != nil {
		return nil, err
	}
	today.RealtimeOps = float64(realtime) / 60.0

	peakToday, err := h.getOverviewPeakOps(overviewQueryFilter{sourceID: sourceID, start: todayStart, end: tomorrowStart, scope: scope, domain: domain})
	if err != nil {
		return nil, err
	}
	today.PeakOps = peakToday
	peakYesterday, err := h.getOverviewPeakOps(overviewQueryFilter{sourceID: sourceID, start: yesterdayStart, end: todayStart, scope: scope, domain: domain})
	if err != nil {
		return nil, err
	}
	yesterday.PeakOps = peakYesterday

	elapsedSeconds := now.Sub(todayStart).Seconds()
	if elapsedSeconds < 3600 {
		elapsedSeconds = 3600
	}
	factor := (24 * 3600) / elapsedSeconds
	predictToday := model.MetricSet{
		StatusHits:  int64(float64(today.StatusHits) * factor),
		PV:          int64(float64(today.PV) * factor),
		UV:          int64(float64(today.UV) * factor),
		RealtimeOps: today.RealtimeOps,
		PeakOps:     today.PeakOps,
		Status2xx:   int64(float64(today.Status2xx) * factor),
		Status3xx:   int64(float64(today.Status3xx) * factor),
		Status4xx:   int64(float64(today.Status4xx) * factor),
		Status5xx:   int64(float64(today.Status5xx) * factor),
	}

	return &model.CoreMetrics{
		Today:        today,
		Yesterday:    yesterday,
		PredictToday: predictToday,
		YesterdayNow: yesterdayNow,
	}, nil
}

func (h *Handler) getOverviewMetricSet(filter overviewQueryFilter) (model.MetricSet, error) {
	type row struct {
		StatusHits int64
		UV         int64
		Status2xx  int64
		Status3xx  int64
		Status4xx  int64
		Status5xx  int64
	}
	var result row
	err := h.overviewFactQuery(filter, false).
		Select(`COUNT(*) AS status_hits,
			COUNT(DISTINCT NULLIF(f.ip_id, 0)) AS uv,
			SUM(CASE WHEN f.status >= 200 AND f.status < 300 THEN 1 ELSE 0 END) AS status2xx,
			SUM(CASE WHEN f.status >= 300 AND f.status < 400 THEN 1 ELSE 0 END) AS status3xx,
			SUM(CASE WHEN f.status >= 400 AND f.status < 500 THEN 1 ELSE 0 END) AS status4xx,
			SUM(CASE WHEN f.status >= 500 THEN 1 ELSE 0 END) AS status5xx`).
		Scan(&result).Error
	if err != nil {
		return model.MetricSet{}, err
	}
	return model.MetricSet{
		StatusHits: result.StatusHits,
		PV:         result.StatusHits,
		UV:         result.UV,
		Status2xx:  result.Status2xx,
		Status3xx:  result.Status3xx,
		Status4xx:  result.Status4xx,
		Status5xx:  result.Status5xx,
	}, nil
}

func (h *Handler) getOverviewCount(filter overviewQueryFilter) (int64, error) {
	var count int64
	err := h.overviewFactQuery(filter, false).Count(&count).Error
	return count, err
}

func (h *Handler) getOverviewPeakOps(filter overviewQueryFilter) (float64, error) {
	type row struct {
		Requests int64
	}
	var rows []row
	err := h.overviewFactQuery(filter, false).
		Select("COUNT(*) AS requests").
		Group("DATE_FORMAT(f.timestamp, '%Y-%m-%d %H:00:00')").
		Order("requests DESC").
		Limit(1).
		Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	return float64(rows[0].Requests) / 3600.0, nil
}

func (h *Handler) getOverviewTrendPoints(sourceID uint, mode, date, scope, domain string) ([]model.OverviewTrendPoint, error) {
	if !h.repo.TableExists("nginx_fact_access_logs") {
		return h.repo.GetOverviewTrend(sourceID, mode, date)
	}

	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != "day" {
		mode = "hour"
	}

	if mode == "hour" {
		dateTime, err := time.ParseInLocation("2006-01-02", date, time.Local)
		if err != nil {
			dateTime = truncateToDay(time.Now().Local())
		}
		endTime := dateTime.Add(24 * time.Hour)
		filter := overviewQueryFilter{sourceID: sourceID, start: dateTime, end: endTime, scope: scope, domain: domain}
		type trendRow struct {
			Time string
			PV   int64
			UV   int64
		}
		var rows []trendRow
		if err := h.overviewFactQuery(filter, false).
			Select("DATE_FORMAT(f.timestamp, '%H:00') AS time, COUNT(*) AS pv, COUNT(DISTINCT NULLIF(f.ip_id, 0)) AS uv").
			Group("time").
			Order("time ASC").
			Scan(&rows).Error; err != nil {
			return nil, err
		}
		data := make(map[string]model.OverviewTrendPoint, len(rows))
		for _, item := range rows {
			data[item.Time] = model.OverviewTrendPoint{Time: item.Time, PV: item.PV, UV: item.UV}
		}
		now := time.Now().Local()
		maxHour := 23
		if dateTime.Format("2006-01-02") == now.Format("2006-01-02") {
			maxHour = now.Hour()
		}
		points := make([]model.OverviewTrendPoint, 0, maxHour+1)
		for hour := 0; hour <= maxHour; hour++ {
			key := fmt.Sprintf("%02d:00", hour)
			if point, ok := data[key]; ok {
				points = append(points, point)
				continue
			}
			points = append(points, model.OverviewTrendPoint{Time: key})
		}
		return points, nil
	}

	end := truncateToDay(time.Now().Local()).Add(24 * time.Hour)
	start := truncateToDay(time.Now().Local().AddDate(0, 0, -30))
	filter := overviewQueryFilter{sourceID: sourceID, start: start, end: end, scope: scope, domain: domain}
	type trendRow struct {
		Time string
		PV   int64
		UV   int64
	}
	var rows []trendRow
	if err := h.overviewFactQuery(filter, false).
		Select("DATE_FORMAT(f.timestamp, '%m-%d') AS time, COUNT(*) AS pv, COUNT(DISTINCT NULLIF(f.ip_id, 0)) AS uv").
		Group("time").
		Order("MIN(f.timestamp) ASC").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	points := make([]model.OverviewTrendPoint, 0, len(rows))
	for _, item := range rows {
		points = append(points, model.OverviewTrendPoint{Time: item.Time, PV: item.PV, UV: item.UV})
	}
	return points, nil
}

func (h *Handler) getOverviewVisitorComparison(sourceID uint, scope, domain string) (*model.VisitorComparison, error) {
	if !h.repo.TableExists("nginx_fact_access_logs") {
		return h.repo.GetNewVsReturningVisitors(sourceID)
	}
	now := time.Now().Local()
	todayStart := truncateToDay(now)
	todayEnd := todayStart.Add(24 * time.Hour)
	yesterdayStart := todayStart.AddDate(0, 0, -1)

	todayNew, todayReturning, err := h.getOverviewNewReturningCounts(sourceID, todayStart, todayEnd, scope, domain)
	if err != nil {
		return nil, err
	}
	yestNew, yestReturning, err := h.getOverviewNewReturningCounts(sourceID, yesterdayStart, todayStart, scope, domain)
	if err != nil {
		return nil, err
	}
	vc := &model.VisitorComparison{
		TodayNew:       todayNew,
		TodayReturning: todayReturning,
		YestNew:        yestNew,
		YestReturning:  yestReturning,
	}
	if total := todayNew + todayReturning; total > 0 {
		vc.TodayNewPct = float64(todayNew) / float64(total) * 100
		vc.TodayRetPct = float64(todayReturning) / float64(total) * 100
	}
	if total := yestNew + yestReturning; total > 0 {
		vc.YestNewPct = float64(yestNew) / float64(total) * 100
		vc.YestRetPct = float64(yestReturning) / float64(total) * 100
	}
	return vc, nil
}

func (h *Handler) getOverviewNewReturningCounts(sourceID uint, start, end time.Time, scope, domain string) (int64, int64, error) {
	filter := overviewQueryFilter{sourceID: sourceID, start: start, end: end, scope: scope, domain: domain}
	var ipIDs []uint64
	if err := h.overviewFactQuery(filter, false).
		Where("f.ip_id <> 0").
		Distinct("f.ip_id").
		Pluck("f.ip_id", &ipIDs).Error; err != nil {
		return 0, 0, err
	}
	total := int64(len(ipIDs))
	if total == 0 {
		return 0, 0, nil
	}
	prevQuery := h.db.Table("nginx_fact_history_v1 f").
		Where("f.source_id = ? AND f.timestamp < ? AND f.ip_id IN ?", sourceID, start, ipIDs)
	if strings.TrimSpace(domain) != "" {
		if h.repo.TableExists("nginx_dim_url") {
			prevQuery = prevQuery.Joins("LEFT JOIN nginx_dim_url u ON f.url_id = u.id")
			prevQuery = applyOverviewDomainFilter(prevQuery, "u", domain)
		} else {
			prevQuery = prevQuery.Where("1 = 0")
		}
	}
	prevQuery = applyOverviewFactScope(prevQuery, "f", scope)
	var returning int64
	if err := prevQuery.Distinct("f.ip_id").Count(&returning).Error; err != nil {
		return 0, 0, err
	}
	return total - returning, returning, nil
}

func (h *Handler) getOverviewTopReferers(sourceID uint, start, end time.Time, limit int, scope, domain string) ([]model.RefererItem, error) {
	if !h.repo.TableExists("nginx_fact_access_logs") || !h.repo.TableExists("nginx_dim_referer") {
		return h.repo.GetTopReferersByVisitors(sourceID, start, end, limit)
	}
	type row struct {
		RefererDomain string
		Visitors      int64
	}
	var rows []row
	err := h.overviewFactQuery(overviewQueryFilter{sourceID: sourceID, start: start, end: end, scope: scope, domain: domain}, false).
		Select("COALESCE(ref.referer_domain,SUBSTRING_INDEX(SUBSTRING_INDEX(f.legacy_referer,'://',-1),'/',1)) AS referer_domain, COUNT(DISTINCT NULLIF(f.ip_id, 0)) AS visitors").
		Joins("LEFT JOIN nginx_dim_referer ref ON f.referer_id = ref.id").
		Where("COALESCE(ref.referer_domain,f.legacy_referer) NOT IN ('','-')").
		Group("COALESCE(ref.referer_domain,SUBSTRING_INDEX(SUBSTRING_INDEX(f.legacy_referer,'://',-1),'/',1))").
		Order("visitors DESC").
		Limit(limit).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	items := make([]model.RefererItem, 0, len(rows))
	for _, item := range rows {
		items = append(items, model.RefererItem{Domain: item.RefererDomain, Visitors: item.Visitors})
	}
	return items, nil
}

func (h *Handler) getOverviewTopPages(sourceID uint, start, end time.Time, limit int, scope, domain string) ([]model.PageItem, error) {
	if !h.repo.TableExists("nginx_fact_access_logs") || !h.repo.TableExists("nginx_dim_url") {
		return h.repo.GetTopVisitedPages(sourceID, start, end, limit)
	}
	type row struct {
		URLNormalized string
		Count         int64
	}
	var rows []row
	pageExpr := "COALESCE(NULLIF(COALESCE(u.url_normalized,f.legacy_uri), ''), COALESCE(u.url_path,f.legacy_uri), '')"
	err := h.overviewFactQuery(overviewQueryFilter{sourceID: sourceID, start: start, end: end, scope: scope, domain: domain}, true).
		Select(pageExpr + " AS url_normalized, COUNT(*) AS count").
		Where(pageExpr + " <> ''").
		Group(pageExpr).
		Order("count DESC").
		Limit(limit).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	items := make([]model.PageItem, 0, len(rows))
	for _, item := range rows {
		items = append(items, model.PageItem{Path: item.URLNormalized, Count: item.Count})
	}
	return items, nil
}

func (h *Handler) getOverviewTopEntryPages(sourceID uint, start, end time.Time, limit int, scope, domain string) ([]model.PageItem, error) {
	if !h.repo.TableExists("nginx_fact_access_logs") || !h.repo.TableExists("nginx_dim_url") {
		return h.repo.GetTopEntryPages(sourceID, start, end, limit)
	}
	filter := overviewQueryFilter{sourceID: sourceID, start: start, end: end, scope: scope, domain: domain}
	subQuery := h.overviewFactQuery(filter, false).
		Select("f.ip_id, MIN(f.timestamp) AS min_ts").
		Where("f.ip_id <> 0").
		Group("f.ip_id")

	pageExpr := "COALESCE(NULLIF(COALESCE(u.url_normalized,f.legacy_uri), ''), COALESCE(u.url_path,f.legacy_uri), '')"
	query := h.db.Table("nginx_fact_history_v1 f").
		Select(pageExpr+" AS url_normalized, COUNT(*) AS count").
		Joins("INNER JOIN (?) first_req ON f.ip_id = first_req.ip_id AND f.timestamp = first_req.min_ts", subQuery).
		Joins("LEFT JOIN nginx_dim_url u ON f.url_id = u.id").
		Where("f.source_id = ?", sourceID).
		Where(pageExpr + " <> ''")
	query = applyOverviewFactScope(query, "f", scope)
	if strings.TrimSpace(domain) != "" {
		query = applyOverviewDomainFilter(query, "u", domain)
	}

	type row struct {
		URLNormalized string
		Count         int64
	}
	var rows []row
	if err := query.Group(pageExpr).Order("count DESC").Limit(limit).Scan(&rows).Error; err != nil {
		return nil, err
	}
	items := make([]model.PageItem, 0, len(rows))
	for _, item := range rows {
		items = append(items, model.PageItem{Path: item.URLNormalized, Count: item.Count})
	}
	return items, nil
}

func (h *Handler) getOverviewGeoStats(sourceID uint, start, end time.Time, geoScope, metricScope, domain string) ([]model.GeoStats, error) {
	if !h.repo.TableExists("nginx_fact_access_logs") || !h.repo.TableExists("nginx_dim_ip") {
		return h.repo.GetOverviewGeo(sourceID, start, end, geoScope)
	}
	selectField := "COALESCE(i.country,f.legacy_country) AS country, COALESCE(i.province,f.legacy_province) AS province"
	groupField := "COALESCE(i.country,f.legacy_country), COALESCE(i.province,f.legacy_province)"
	if geoScope == "global" {
		selectField = "COALESCE(i.country,f.legacy_country) AS country"
		groupField = "COALESCE(i.country,f.legacy_country)"
	}
	type row struct {
		Country  string
		Province string
		Count    int64
	}
	var rows []row
	if err := h.overviewFactQuery(overviewQueryFilter{sourceID: sourceID, start: start, end: end, scope: metricScope, domain: domain}, false).
		Select(selectField + ", COUNT(DISTINCT NULLIF(f.ip_id, 0)) AS count").
		Joins("LEFT JOIN nginx_dim_ip i ON f.ip_id = i.id").
		Where("COALESCE(i.country,f.legacy_country) != '' AND COALESCE(i.country,f.legacy_country) IS NOT NULL").
		Group(groupField).
		Order("count DESC").
		Limit(50).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	total := int64(0)
	for _, item := range rows {
		total += item.Count
	}
	stats := make([]model.GeoStats, 0, len(rows))
	for _, item := range rows {
		percent := 0.0
		if total > 0 {
			percent = float64(item.Count) / float64(total) * 100
		}
		stats = append(stats, model.GeoStats{
			Country:  item.Country,
			Province: item.Province,
			Count:    item.Count,
			Percent:  percent,
		})
	}
	return stats, nil
}

func (h *Handler) getOverviewDeviceStats(sourceID uint, start, end time.Time, scope, domain string) ([]model.DeviceStats, error) {
	if !h.repo.TableExists("nginx_fact_access_logs") || !h.repo.TableExists("nginx_dim_user_agent") {
		return h.repo.GetOverviewDevices(sourceID, start, end)
	}
	type row struct {
		DeviceType string
		Count      int64
	}
	var rows []row
	deviceExpr := "COALESCE(NULLIF(COALESCE(ua.device_type,f.legacy_device_type), ''), 'unknown')"
	if err := h.overviewFactQuery(overviewQueryFilter{sourceID: sourceID, start: start, end: end, scope: scope, domain: domain}, false).
		Select(deviceExpr + " AS device_type, COUNT(DISTINCT NULLIF(f.ip_id, 0)) AS count").
		Joins("LEFT JOIN nginx_dim_user_agent ua ON f.ua_id = ua.id").
		Group(deviceExpr).
		Order("count DESC").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	total := int64(0)
	for _, item := range rows {
		total += item.Count
	}
	stats := make([]model.DeviceStats, 0, len(rows))
	for _, item := range rows {
		percent := 0.0
		if total > 0 {
			percent = float64(item.Count) / float64(total) * 100
		}
		stats = append(stats, model.DeviceStats{DeviceType: item.DeviceType, Count: item.Count, Percent: percent})
	}
	return stats, nil
}

func (h *Handler) getOverviewSessionSummary(sourceID uint, start, end time.Time, scope, domain string) (*model.NginxSessionSummary, error) {
	if !h.repo.TableExists("nginx_fact_access_logs") {
		return h.repo.GetSessionSummary(sourceID, start, end)
	}
	filter := overviewQueryFilter{sourceID: sourceID, start: start, end: end, scope: scope, domain: domain}
	type row struct {
		SessionCount       int64
		BounceCount        int64
		AvgSessionDuration float64
		AvgPagesPerSession float64
		TotalPageViews     int64
		TotalRequests      int64
	}
	sessionSubQuery := h.overviewFactQuery(filter, false).
		Select(`COALESCE(NULLIF(f.session_id, ''), CONCAT('ip:', f.ip_id)) AS session_key,
			TIMESTAMPDIFF(SECOND, MIN(f.timestamp), MAX(f.timestamp)) AS duration_sec,
			SUM(CASE WHEN f.include_in_pv = 1 THEN 1 ELSE 0 END) AS pv_count,
			COUNT(*) AS request_count`).
		Group("session_key")
	var aggregate row
	if err := h.db.Table("(?) AS sessions", sessionSubQuery).
		Select(`COUNT(*) AS session_count,
			SUM(CASE WHEN sessions.pv_count <= 1 THEN 1 ELSE 0 END) AS bounce_count,
			COALESCE(AVG(sessions.duration_sec), 0) AS avg_session_duration,
			COALESCE(AVG(sessions.pv_count), 0) AS avg_pages_per_session,
			COALESCE(SUM(sessions.pv_count), 0) AS total_page_views,
			COALESCE(SUM(sessions.request_count), 0) AS total_requests`).
		Scan(&aggregate).Error; err != nil {
		return nil, err
	}

	newVisitors, returningVisitors, err := h.getOverviewNewReturningCounts(sourceID, start, end, scope, domain)
	if err != nil {
		return nil, err
	}
	visitorCount := newVisitors + returningVisitors
	if visitorCount == 0 {
		if err := h.overviewFactQuery(filter, false).
			Where("f.ip_id <> 0").
			Distinct("f.ip_id").
			Count(&visitorCount).Error; err != nil {
			return nil, err
		}
	}
	summary := &model.NginxSessionSummary{
		SourceID:              sourceID,
		StartTime:             start,
		EndTime:               end,
		SessionCount:          aggregate.SessionCount,
		VisitorCount:          visitorCount,
		NewVisitorCount:       newVisitors,
		ReturningVisitorCount: returningVisitors,
		BounceCount:           aggregate.BounceCount,
		AvgSessionDuration:    aggregate.AvgSessionDuration,
		AvgPagesPerSession:    aggregate.AvgPagesPerSession,
		TotalPageViews:        aggregate.TotalPageViews,
		TotalSessionRequests:  aggregate.TotalRequests,
		TrackedFactCount:      aggregate.TotalRequests,
	}
	if summary.SessionCount > 0 {
		summary.BounceRate = float64(summary.BounceCount) / float64(summary.SessionCount) * 100
	}
	if visitorCount > 0 {
		summary.NewVisitorRate = float64(newVisitors) / float64(visitorCount) * 100
		summary.ReturningVisitorRate = float64(returningVisitors) / float64(visitorCount) * 100
	}
	return summary, nil
}
