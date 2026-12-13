package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"github.com/ydcloud-dy/opshub/plugins/nginx/repository"
	"gorm.io/gorm"
)

const collectTriggerRebuildAggregation = "rebuild_aggregation"

type aggregationRebuildRequest struct {
	SourceID  uint   `json:"sourceId"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
	StartTime string `json:"startTime"`
	EndTime   string `json:"endTime"`
	DryRun    bool   `json:"dryRun"`
}

type aggregationRebuildPlan struct {
	sourceID  uint
	startTime time.Time
	endTime   time.Time
}

type aggregationRebuildResult struct {
	SourceID            uint      `json:"sourceId"`
	StartTime           time.Time `json:"startTime"`
	EndTime             time.Time `json:"endTime"`
	SourceTable         string    `json:"sourceTable"`
	SourceRows          int64     `json:"sourceRows"`
	FactRows            int64     `json:"factRows"`
	LegacyRows          int64     `json:"legacyRows"`
	ExistingHourlyRows  int64     `json:"existingHourlyRows"`
	ExistingDailyRows   int64     `json:"existingDailyRows"`
	RebuiltHourlyRows   int       `json:"rebuiltHourlyRows"`
	RebuiltDailyRows    int       `json:"rebuiltDailyRows"`
	RebuiltLegacyHourly int       `json:"rebuiltLegacyHourlyRows"`
	RebuiltLegacyDaily  int       `json:"rebuiltLegacyDailyRows"`
	AffectedHourBuckets int       `json:"affectedHourBuckets"`
	AffectedDateBuckets int       `json:"affectedDateBuckets"`
}

type aggBucket struct {
	sourceID          uint
	bucketTime        time.Time
	totalRequests     int64
	pvCount           int64
	totalBandwidth    int64
	totalResponseTime float64
	maxResponseTime   float64
	minResponseTime   float64
	status2xx         int64
	status3xx         int64
	status4xx         int64
	status5xx         int64
	uniqueIPs         map[string]struct{}
	methods           map[string]int64
	urls              map[string]int64
	ips               map[string]int64
	referers          map[string]int64
	countries         map[string]int64
	browsers          map[string]int64
	devices           map[string]int64
	hourlyTraffic     map[string]int64
}

type aggregationAccumulator struct {
	hourly      map[string]*aggBucket
	daily       map[string]*aggBucket
	total       int64
	sourceTable string
	factRows    int64
	legacyRows  int64
}

type aggregationSourceChoice struct {
	table      string
	sourceRows int64
	factRows   int64
	legacyRows int64
}

// RebuildAggregation rebuilds hourly and daily aggregates from access logs.
func (h *Handler) RebuildAggregation(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermAggregationRun) {
		return
	}
	var req aggregationRebuildRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}

	plan, err := h.buildAggregationRebuildPlan(req)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}

	source, err := h.repo.GetSourceByID(plan.sourceID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}
	if !h.requireSourceAccess(c, source) {
		return
	}

	if req.DryRun {
		result, err := h.inspectAggregationRebuild(plan)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "聚合重算预检查失败: "+err.Error())
			return
		}
		response.Success(c, gin.H{"dryRun": true, "result": result})
		return
	}

	batch, result, err := h.executeAggregationRebuild(plan)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "聚合重算失败: "+err.Error())
		return
	}

	sourceName := ""
	if source, err := h.repo.GetSourceByID(plan.sourceID); err == nil {
		sourceName = source.Name
	}
	response.Success(c, gin.H{
		"dryRun": false,
		"task":   collectTaskPayload(*batch, sourceName),
		"result": result,
	})
}

// ListAggregationRebuildTasks lists only aggregation rebuild task records.
func (h *Handler) ListAggregationRebuildTasks(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}

	query := h.db.Model(&model.NginxCollectBatch{}).Where("trigger_type = ?", collectTriggerRebuildAggregation)
	if allowedIDs, isAdmin, err := h.accessibleSourceIDs(c); err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "校验数据源权限失败")
		return
	} else if !isAdmin {
		if len(allowedIDs) == 0 {
			response.Success(c, gin.H{"list": []gin.H{}, "total": 0, "page": page, "pageSize": pageSize})
			return
		}
		query = query.Where("source_id IN ?", allowedIDs)
	}
	if sourceID := c.Query("sourceId"); sourceID != "" {
		query = query.Where("source_id = ?", sourceID)
	}
	if status := c.Query("status"); status != "" {
		query = query.Where("status = ?", status)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取聚合重算任务数量失败")
		return
	}

	var batches []model.NginxCollectBatch
	if err := query.Order("started_at DESC, id DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&batches).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取聚合重算任务失败")
		return
	}

	sourceNames := h.loadSourceNames(batches)
	list := make([]gin.H, 0, len(batches))
	for _, batch := range batches {
		list = append(list, collectTaskPayload(batch, sourceNames[batch.SourceID]))
	}

	response.Success(c, gin.H{
		"list":     list,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
	})
}

func (h *Handler) buildAggregationRebuildPlan(req aggregationRebuildRequest) (aggregationRebuildPlan, error) {
	if req.SourceID == 0 {
		return aggregationRebuildPlan{}, fmt.Errorf("请指定数据源")
	}

	start, end, err := parseAggregationRange(req)
	if err != nil {
		return aggregationRebuildPlan{}, err
	}
	if !end.After(start) {
		return aggregationRebuildPlan{}, fmt.Errorf("结束时间必须晚于开始时间")
	}
	if end.Sub(start) > 366*24*time.Hour {
		return aggregationRebuildPlan{}, fmt.Errorf("单次聚合重算范围不能超过 366 天")
	}

	return aggregationRebuildPlan{
		sourceID:  req.SourceID,
		startTime: start,
		endTime:   end,
	}, nil
}

func parseAggregationRange(req aggregationRebuildRequest) (time.Time, time.Time, error) {
	if req.StartTime != "" || req.EndTime != "" {
		start, err := parseFlexibleTime(req.StartTime)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("开始时间格式错误")
		}
		end, err := parseFlexibleTime(req.EndTime)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("结束时间格式错误")
		}
		return start, end, nil
	}

	now := time.Now()
	startDate := req.StartDate
	endDate := req.EndDate
	if startDate == "" {
		startDate = now.Format("2006-01-02")
	}
	if endDate == "" {
		endDate = startDate
	}

	start, err := time.ParseInLocation("2006-01-02", startDate, time.Local)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("开始日期格式错误")
	}
	end, err := time.ParseInLocation("2006-01-02", endDate, time.Local)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("结束日期格式错误")
	}
	return start, end.Add(24 * time.Hour), nil
}

func parseFlexibleTime(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, fmt.Errorf("empty time")
	}
	formats := []string{
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02",
	}
	var lastErr error
	for _, format := range formats {
		var t time.Time
		var err error
		if format == time.RFC3339 {
			t, err = time.Parse(format, value)
			if err == nil {
				return t.Local(), nil
			}
		} else {
			t, err = time.ParseInLocation(format, value, time.Local)
			if err == nil {
				if format == "2006-01-02" {
					return t, nil
				}
				return t, nil
			}
		}
		lastErr = err
	}
	return time.Time{}, lastErr
}

func (h *Handler) inspectAggregationRebuild(plan aggregationRebuildPlan) (*aggregationRebuildResult, error) {
	result := &aggregationRebuildResult{
		SourceID:            plan.sourceID,
		StartTime:           plan.startTime,
		EndTime:             plan.endTime,
		AffectedHourBuckets: countHourBuckets(plan.startTime, plan.endTime),
		AffectedDateBuckets: countDateBuckets(plan.startTime, plan.endTime),
	}
	sourceChoice, err := h.chooseAggregationSource(plan)
	if err != nil {
		return nil, err
	}
	result.SourceTable = sourceChoice.table
	result.SourceRows = sourceChoice.sourceRows
	result.FactRows = sourceChoice.factRows
	result.LegacyRows = sourceChoice.legacyRows
	if err := h.db.Model(&model.NginxAggHourly{}).
		Where("source_id = ? AND hour >= ? AND hour < ?", plan.sourceID, truncateToHour(plan.startTime), plan.endTime).
		Count(&result.ExistingHourlyRows).Error; err != nil {
		return nil, err
	}
	dailyStart, dailyEnd := dailyDeleteRange(plan.startTime, plan.endTime)
	if err := h.db.Model(&model.NginxAggDaily{}).
		Where("source_id = ? AND date >= ? AND date < ?", plan.sourceID, dailyStart, dailyEnd).
		Count(&result.ExistingDailyRows).Error; err != nil {
		return nil, err
	}
	return result, nil
}

func (h *Handler) executeAggregationRebuild(plan aggregationRebuildPlan) (*model.NginxCollectBatch, *aggregationRebuildResult, error) {
	startedAt := time.Now()
	batch := &model.NginxCollectBatch{
		SourceID:    plan.sourceID,
		TriggerType: collectTriggerRebuildAggregation,
		Status:      collectBatchStatusRunning,
		FilePath:    "nginx_access_logs",
		OffsetStart: plan.startTime.Unix(),
		OffsetEnd:   plan.endTime.Unix(),
		StartedAt:   startedAt,
	}
	if err := h.db.Create(batch).Error; err != nil {
		return nil, nil, err
	}

	acc, err := h.aggregateAccessLogs(plan)
	if err != nil {
		h.markAggregationBatchFailed(batch, err.Error())
		return batch, nil, err
	}

	result := &aggregationRebuildResult{
		SourceID:            plan.sourceID,
		StartTime:           plan.startTime,
		EndTime:             plan.endTime,
		SourceTable:         acc.sourceTable,
		SourceRows:          acc.total,
		FactRows:            acc.factRows,
		LegacyRows:          acc.legacyRows,
		RebuiltHourlyRows:   len(acc.hourly),
		RebuiltDailyRows:    len(acc.daily),
		RebuiltLegacyHourly: len(acc.hourly),
		RebuiltLegacyDaily:  len(acc.daily),
		AffectedHourBuckets: countHourBuckets(plan.startTime, plan.endTime),
		AffectedDateBuckets: countDateBuckets(plan.startTime, plan.endTime),
	}

	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := replaceAggregates(tx, plan, acc); err != nil {
			return err
		}

		now := time.Now()
		batch.Status = collectBatchStatusSuccess
		batch.LineTotal = acc.total
		batch.LineParsed = acc.total
		batch.LineInserted = int64(len(acc.hourly) + len(acc.daily))
		batch.ErrorMessage = fmt.Sprintf("重建小时聚合 %d 条，日聚合 %d 条", len(acc.hourly), len(acc.daily))
		batch.FinishedAt = &now
		return tx.Save(batch).Error
	}); err != nil {
		h.markAggregationBatchFailed(batch, err.Error())
		return batch, nil, err
	}

	return batch, result, nil
}

func (h *Handler) markAggregationBatchFailed(batch *model.NginxCollectBatch, message string) {
	now := time.Now()
	batch.Status = collectBatchStatusFailed
	batch.ErrorMessage = truncateString(message, 1000)
	batch.FinishedAt = &now
	_ = h.db.Save(batch).Error
}

func (h *Handler) aggregateAccessLogs(plan aggregationRebuildPlan) (*aggregationAccumulator, error) {
	sourceChoice, err := h.chooseAggregationSource(plan)
	if err != nil {
		return nil, err
	}

	acc := &aggregationAccumulator{
		hourly:      make(map[string]*aggBucket),
		daily:       make(map[string]*aggBucket),
		sourceTable: sourceChoice.table,
		factRows:    sourceChoice.factRows,
		legacyRows:  sourceChoice.legacyRows,
	}
	if sourceChoice.table == "nginx_fact_access_logs" {
		return h.aggregateFactAccessLogs(plan, acc)
	}
	return h.aggregateLegacyAccessLogs(plan, acc)
}

func (h *Handler) aggregateLegacyAccessLogs(plan aggregationRebuildPlan, acc *aggregationAccumulator) (*aggregationAccumulator, error) {
	var logs []model.NginxAccessLog
	err := h.db.Table(repository.AccessHistoryTable).
		Select("timestamp, remote_addr, uri, method, status, body_bytes_sent, request_time, http_referer, country, browser, device_type, request_type").
		Where("source_id = ? AND timestamp >= ? AND timestamp < ?", plan.sourceID, plan.startTime, plan.endTime).
		FindInBatches(&logs, 5000, func(tx *gorm.DB, batch int) error {
			for _, log := range logs {
				acc.add(plan.sourceID, log)
			}
			return nil
		}).Error
	if err != nil {
		return nil, err
	}
	return acc, nil
}

func (h *Handler) aggregateFactAccessLogs(plan aggregationRebuildPlan, acc *aggregationAccumulator) (*aggregationAccumulator, error) {
	type historyRow struct {
		model.NginxAccessLog
		LegacyOrigin int
	}
	var lastID uint64
	lastOrigin := -1
	for {
		var logs []historyRow
		query := h.db.Table("nginx_fact_history_v1 f").Select(`f.id,f.legacy_origin,f.timestamp,
			COALESCE(i.ip_address,f.legacy_remote_addr) AS remote_addr,
			COALESCE(u.url_path,f.legacy_uri) AS uri,
			f.method,
			f.status,
			f.body_bytes_sent,
			f.request_time,
			COALESCE(ref.referer_url,f.legacy_referer) AS http_referer,
			COALESCE(i.country,f.legacy_country) AS country,
			COALESCE(ua.browser,f.legacy_browser) AS browser,
			COALESCE(ua.device_type,f.legacy_device_type) AS device_type,
			CASE
				WHEN f.include_in_pv = 1 THEN 'page'
				ELSE 'other'
			END AS request_type`).
			Joins("LEFT JOIN nginx_dim_ip i ON f.ip_id=i.id").Joins("LEFT JOIN nginx_dim_url u ON f.url_id=u.id").Joins("LEFT JOIN nginx_dim_referer ref ON f.referer_id=ref.id").Joins("LEFT JOIN nginx_dim_user_agent ua ON f.ua_id=ua.id").
			Where("f.source_id=? AND f.timestamp>=? AND f.timestamp<?", plan.sourceID, plan.startTime, plan.endTime).
			Where("(f.id>? OR (f.id=? AND f.legacy_origin>?))", lastID, lastID, lastOrigin).Order("f.id ASC,f.legacy_origin ASC").Limit(5000)
		if err := query.Find(&logs).Error; err != nil {
			return nil, err
		}
		if len(logs) == 0 {
			return acc, nil
		}
		for _, log := range logs {
			acc.add(plan.sourceID, log.NginxAccessLog)
		}
		last := logs[len(logs)-1]
		lastID = last.ID
		lastOrigin = last.LegacyOrigin
	}
}

func (h *Handler) chooseAggregationSource(plan aggregationRebuildPlan) (aggregationSourceChoice, error) {
	var count int64
	if err := h.db.Table(repository.FactHistoryTable).Where("source_id = ? AND timestamp >= ? AND timestamp < ?", plan.sourceID, plan.startTime, plan.endTime).Count(&count).Error; err != nil {
		return aggregationSourceChoice{}, err
	}
	return aggregationSourceChoice{table: "nginx_fact_access_logs", sourceRows: count, factRows: count}, nil
}

func chooseAggregationSourceTable(factRows, legacyRows int64) string {
	if factRows > 0 && factRows >= legacyRows {
		return "nginx_fact_access_logs"
	}
	return "nginx_access_logs"
}

func (a *aggregationAccumulator) add(sourceID uint, log model.NginxAccessLog) {
	a.total++
	localTime := log.Timestamp.Local()
	hour := truncateToHour(localTime)
	day := truncateToDay(localTime)

	hourKey := hour.Format("2006-01-02 15:04:05")
	dayKey := day.Format("2006-01-02")
	a.addToBucket(a.getBucket(a.hourly, sourceID, hourKey, hour), log)
	dailyBucket := a.getBucket(a.daily, sourceID, dayKey, day)
	a.addToBucket(dailyBucket, log)
	dailyBucket.hourlyTraffic[hour.Format("15:00")]++
}

func (a *aggregationAccumulator) getBucket(buckets map[string]*aggBucket, sourceID uint, key string, bucketTime time.Time) *aggBucket {
	if bucket, ok := buckets[key]; ok {
		return bucket
	}
	bucket := &aggBucket{
		sourceID:      sourceID,
		bucketTime:    bucketTime,
		uniqueIPs:     make(map[string]struct{}),
		methods:       make(map[string]int64),
		urls:          make(map[string]int64),
		ips:           make(map[string]int64),
		referers:      make(map[string]int64),
		countries:     make(map[string]int64),
		browsers:      make(map[string]int64),
		devices:       make(map[string]int64),
		hourlyTraffic: make(map[string]int64),
	}
	buckets[key] = bucket
	return bucket
}

func (a *aggregationAccumulator) addToBucket(bucket *aggBucket, log model.NginxAccessLog) {
	bucket.totalRequests++
	bucket.totalBandwidth += log.BodyBytesSent
	bucket.totalResponseTime += log.RequestTime
	if log.RequestTime > bucket.maxResponseTime {
		bucket.maxResponseTime = log.RequestTime
	}
	if bucket.minResponseTime == 0 || (log.RequestTime > 0 && log.RequestTime < bucket.minResponseTime) {
		bucket.minResponseTime = log.RequestTime
	}

	if isPageAccess(log) {
		bucket.pvCount++
	}
	if log.RemoteAddr != "" {
		bucket.uniqueIPs[log.RemoteAddr] = struct{}{}
		bucket.ips[log.RemoteAddr]++
	}
	incrementCounter(bucket.methods, valueOrUnknown(log.Method))
	incrementCounter(bucket.urls, valueOrUnknown(log.URI))
	incrementCounter(bucket.referers, valueOrDefault(log.HTTPReferer, "direct"))
	incrementCounter(bucket.countries, valueOrUnknown(log.Country))
	incrementCounter(bucket.browsers, valueOrUnknown(log.Browser))
	incrementCounter(bucket.devices, valueOrUnknown(log.DeviceType))

	switch {
	case log.Status >= 200 && log.Status < 300:
		bucket.status2xx++
	case log.Status >= 300 && log.Status < 400:
		bucket.status3xx++
	case log.Status >= 400 && log.Status < 500:
		bucket.status4xx++
	case log.Status >= 500:
		bucket.status5xx++
	}
}

func isPageAccess(log model.NginxAccessLog) bool {
	return includeAccessLogInPV(log)
}

func (h *Handler) rebuildAggregatesForInsertedLogs(sourceID uint, logs []model.NginxAccessLog) error {
	if len(logs) == 0 {
		return nil
	}
	start := logs[0].Timestamp
	end := logs[0].Timestamp
	for _, log := range logs[1:] {
		if log.Timestamp.Before(start) {
			start = log.Timestamp
		}
		if log.Timestamp.After(end) {
			end = log.Timestamp
		}
	}
	hourPlan := aggregationRebuildPlan{
		sourceID:  sourceID,
		startTime: truncateToHour(start),
		endTime:   truncateToHour(end).Add(time.Hour),
	}
	hourAcc, err := h.aggregateAccessLogs(hourPlan)
	if err != nil {
		return err
	}
	dailyPlan := dailyRebuildPlanForHourlyPlan(hourPlan)
	dailyAcc, err := h.aggregateAccessLogs(dailyPlan)
	if err != nil {
		return err
	}
	return h.db.Transaction(func(tx *gorm.DB) error {
		if err := replaceHourlyAggregates(tx, hourPlan, hourAcc); err != nil {
			return err
		}
		return replaceDailyAggregates(tx, dailyPlan, dailyAcc)
	})
}

func replaceAggregates(tx *gorm.DB, plan aggregationRebuildPlan, acc *aggregationAccumulator) error {
	if err := replaceHourlyAggregates(tx, plan, acc); err != nil {
		return err
	}
	return replaceDailyAggregates(tx, plan, acc)
}

func replaceHourlyAggregates(tx *gorm.DB, plan aggregationRebuildPlan, acc *aggregationAccumulator) error {
	hourStart := truncateToHour(plan.startTime)
	if err := tx.Where("source_id = ? AND hour >= ? AND hour < ?", plan.sourceID, hourStart, plan.endTime).Delete(&model.NginxAggHourly{}).Error; err != nil {
		return err
	}

	if acc == nil || len(acc.hourly) == 0 {
		return nil
	}
	return insertHourlyAggregates(tx, acc.hourly)
}

func replaceDailyAggregates(tx *gorm.DB, plan aggregationRebuildPlan, acc *aggregationAccumulator) error {
	dailyStart, dailyEnd := dailyDeleteRange(plan.startTime, plan.endTime)
	if err := tx.Where("source_id = ? AND date >= ? AND date < ?", plan.sourceID, dailyStart, dailyEnd).Delete(&model.NginxAggDaily{}).Error; err != nil {
		return err
	}

	if acc == nil || len(acc.daily) == 0 {
		return nil
	}
	return insertDailyAggregates(tx, acc.daily)
}

func dailyRebuildPlanForHourlyPlan(plan aggregationRebuildPlan) aggregationRebuildPlan {
	dailyStart, dailyEnd := dailyDeleteRange(plan.startTime, plan.endTime)
	return aggregationRebuildPlan{
		sourceID:  plan.sourceID,
		startTime: dailyStart,
		endTime:   dailyEnd,
	}
}

func insertHourlyAggregates(tx *gorm.DB, buckets map[string]*aggBucket) error {
	hourly := make([]model.NginxAggHourly, 0, len(buckets))
	for _, bucket := range sortedBuckets(buckets) {
		avg := averageResponseTime(bucket)
		methodsJSON := marshalCounter(bucket.methods)
		hourly = append(hourly, model.NginxAggHourly{
			SourceID:           bucket.sourceID,
			Hour:               bucket.bucketTime,
			TotalRequests:      bucket.totalRequests,
			PVCount:            bucket.pvCount,
			UniqueIPs:          int64(len(bucket.uniqueIPs)),
			TotalBandwidth:     bucket.totalBandwidth,
			AvgResponseTime:    avg,
			MaxResponseTime:    bucket.maxResponseTime,
			MinResponseTime:    bucket.minResponseTime,
			Status2xx:          bucket.status2xx,
			Status3xx:          bucket.status3xx,
			Status4xx:          bucket.status4xx,
			Status5xx:          bucket.status5xx,
			MethodDistribution: methodsJSON,
			CreatedAt:          time.Now(),
			UpdatedAt:          time.Now(),
		})
	}
	if len(hourly) > 0 {
		if err := tx.CreateInBatches(hourly, 500).Error; err != nil {
			return err
		}
	}
	return nil
}

func insertDailyAggregates(tx *gorm.DB, buckets map[string]*aggBucket) error {
	daily := make([]model.NginxAggDaily, 0, len(buckets))
	for _, bucket := range sortedBuckets(buckets) {
		avg := averageResponseTime(bucket)
		daily = append(daily, model.NginxAggDaily{
			SourceID:           bucket.sourceID,
			Date:               bucket.bucketTime,
			TotalRequests:      bucket.totalRequests,
			PVCount:            bucket.pvCount,
			UniqueIPs:          int64(len(bucket.uniqueIPs)),
			TotalBandwidth:     bucket.totalBandwidth,
			AvgResponseTime:    avg,
			MaxResponseTime:    bucket.maxResponseTime,
			MinResponseTime:    bucket.minResponseTime,
			Status2xx:          bucket.status2xx,
			Status3xx:          bucket.status3xx,
			Status4xx:          bucket.status4xx,
			Status5xx:          bucket.status5xx,
			TopURLs:            marshalTopCounter(bucket.urls, "uri", 10),
			TopIPs:             marshalTopCounter(bucket.ips, "ip", 10),
			TopReferers:        marshalTopCounter(bucket.referers, "referer", 10),
			TopCountries:       marshalTopCounter(bucket.countries, "country", 10),
			TopBrowsers:        marshalTopCounter(bucket.browsers, "browser", 10),
			TopDevices:         marshalTopCounter(bucket.devices, "deviceType", 10),
			HourlyTraffic:      marshalTopCounter(bucket.hourlyTraffic, "hour", 24),
			MethodDistribution: marshalCounter(bucket.methods),
			CreatedAt:          time.Now(),
			UpdatedAt:          time.Now(),
		})
	}
	if len(daily) > 0 {
		if err := tx.CreateInBatches(daily, 500).Error; err != nil {
			return err
		}
	}
	return nil
}

func sortedBuckets(buckets map[string]*aggBucket) []*aggBucket {
	keys := make([]string, 0, len(buckets))
	for key := range buckets {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]*aggBucket, 0, len(keys))
	for _, key := range keys {
		result = append(result, buckets[key])
	}
	return result
}

func averageResponseTime(bucket *aggBucket) float64 {
	if bucket.totalRequests == 0 {
		return 0
	}
	return bucket.totalResponseTime / float64(bucket.totalRequests)
}

func truncateToHour(t time.Time) time.Time {
	local := t.Local()
	return time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), 0, 0, 0, local.Location())
}

func truncateToDay(t time.Time) time.Time {
	local := t.Local()
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, local.Location())
}

func dailyDeleteRange(start, end time.Time) (time.Time, time.Time) {
	dailyStart := truncateToDay(start)
	dailyEnd := truncateToDay(end)
	if end.After(dailyEnd) {
		dailyEnd = dailyEnd.Add(24 * time.Hour)
	}
	return dailyStart, dailyEnd
}

func countHourBuckets(start, end time.Time) int {
	if !end.After(start) {
		return 0
	}
	startHour := truncateToHour(start)
	endHour := truncateToHour(end)
	if end.After(endHour) {
		endHour = endHour.Add(time.Hour)
	}
	return int(endHour.Sub(startHour) / time.Hour)
}

func countDateBuckets(start, end time.Time) int {
	if !end.After(start) {
		return 0
	}
	startDay, endDay := dailyDeleteRange(start, end)
	return int(endDay.Sub(startDay) / (24 * time.Hour))
}

func incrementCounter(counter map[string]int64, value string) {
	counter[value]++
}

func valueOrUnknown(value string) string {
	return valueOrDefault(value, "unknown")
}

func valueOrDefault(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" || value == "-" {
		return fallback
	}
	return value
}

func marshalCounter(counter map[string]int64) string {
	data, _ := json.Marshal(counter)
	return string(data)
}

func marshalTopCounter(counter map[string]int64, keyName string, limit int) string {
	if limit <= 0 {
		limit = 10
	}
	type topPair struct {
		Key   string
		Count int64
	}
	pairs := make([]topPair, 0, len(counter))
	for key, count := range counter {
		pairs = append(pairs, topPair{Key: key, Count: count})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].Count == pairs[j].Count {
			return pairs[i].Key < pairs[j].Key
		}
		return pairs[i].Count > pairs[j].Count
	})
	if len(pairs) > limit {
		pairs = pairs[:limit]
	}

	items := make([]map[string]interface{}, 0, len(pairs))
	for _, pair := range pairs {
		items = append(items, map[string]interface{}{
			keyName: pair.Key,
			"count": pair.Count,
		})
	}
	data, _ := json.Marshal(items)
	return string(data)
}
