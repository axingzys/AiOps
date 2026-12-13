package server

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/nginx/repository"
)

func (h *Handler) GetSessionPathAggregation(c *gin.Context) {
	sourceID64, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	if sourceID64 == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	start, end, err := parseQueryTimeRange(c)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}

	type pathRow struct {
		SessionID  string
		SessionSeq int
		Timestamp  string
		URLPath    string
	}
	var rows []pathRow
	if err := h.db.Table("nginx_fact_history_v1 AS f").
		Select("f.session_id, f.session_seq, f.timestamp, COALESCE(COALESCE(u.url_path,f.legacy_uri), '') AS url_path").
		Joins("LEFT JOIN nginx_dim_url AS u ON u.id = f.url_id").
		Where("f.source_id = ? AND f.timestamp >= ? AND f.timestamp < ? AND f.session_id <> '' AND f.include_in_session = ?", uint(sourceID64), start, end, true).
		Order("f.session_id ASC, f.session_seq ASC, f.timestamp ASC, f.id ASC").
		Limit(20000).
		Scan(&rows).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取会话路径聚合失败: "+err.Error())
		return
	}

	pathsBySession := map[string][]string{}
	for _, row := range rows {
		path := normalizeAnalysisURI(row.URLPath)
		if path == "" {
			path = "(unknown)"
		}
		items := pathsBySession[row.SessionID]
		if len(items) == 0 || items[len(items)-1] != path {
			if len(items) < 8 {
				items = append(items, path)
			}
		}
		pathsBySession[row.SessionID] = items
	}

	type agg struct {
		Path         string `json:"path"`
		SessionCount int64  `json:"sessionCount"`
		StepCount    int    `json:"stepCount"`
	}
	counts := map[string]*agg{}
	for _, paths := range pathsBySession {
		if len(paths) == 0 {
			continue
		}
		key := strings.Join(paths, " -> ")
		if counts[key] == nil {
			counts[key] = &agg{Path: key, StepCount: len(paths)}
		}
		counts[key].SessionCount++
	}
	result := make([]agg, 0, len(counts))
	for _, item := range counts {
		result = append(result, *item)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].SessionCount == result[j].SessionCount {
			return result[i].StepCount > result[j].StepCount
		}
		return result[i].SessionCount > result[j].SessionCount
	})
	if len(result) > limit {
		result = result[:limit]
	}
	response.Success(c, gin.H{"list": result, "sourceId": uint(sourceID64), "sessionSample": len(pathsBySession)})
}

func (h *Handler) GetAnomalySessions(c *gin.Context) {
	sourceID64, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	if sourceID64 == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}
	start, end, err := parseQueryTimeRange(c)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	requestThreshold, _ := strconv.Atoi(c.DefaultQuery("requestThreshold", "100"))
	if requestThreshold <= 0 {
		requestThreshold = 100
	}
	slowThreshold, _ := strconv.ParseFloat(c.DefaultQuery("slowThreshold", "1.0"), 64)
	if slowThreshold <= 0 {
		slowThreshold = 1.0
	}

	type anomalyRow struct {
		SessionID     string    `json:"sessionId"`
		RequestCount  int64     `json:"requestCount"`
		Status4xx     int64     `json:"status4xx"`
		Status5xx     int64     `json:"status5xx"`
		SlowCount     int64     `json:"slowCount"`
		MaxRequestSec float64   `json:"maxRequestSec"`
		FirstSeenAt   time.Time `json:"firstSeenAt"`
		LastSeenAt    time.Time `json:"lastSeenAt"`
	}
	var rows []anomalyRow
	if err := h.db.Table(repository.FactHistoryTable).
		Select(`session_id,
			COUNT(*) AS request_count,
			SUM(CASE WHEN status >= 400 AND status < 500 THEN 1 ELSE 0 END) AS status4xx,
			SUM(CASE WHEN status >= 500 AND status < 600 THEN 1 ELSE 0 END) AS status5xx,
			SUM(CASE WHEN request_time >= ? THEN 1 ELSE 0 END) AS slow_count,
			COALESCE(MAX(request_time), 0) AS max_request_sec,
			MIN(timestamp) AS first_seen_at,
			MAX(timestamp) AS last_seen_at`, slowThreshold).
		Where("source_id = ? AND timestamp >= ? AND timestamp < ? AND session_id <> ''", uint(sourceID64), start, end).
		Group("session_id").
		Having("request_count >= ? OR status4xx >= ? OR status5xx > 0 OR slow_count > 0", requestThreshold, 20).
		Order("request_count DESC, status5xx DESC, status4xx DESC").
		Limit(100).
		Scan(&rows).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取异常会话失败: "+err.Error())
		return
	}
	response.Success(c, gin.H{"list": rows, "sourceId": uint(sourceID64), "requestThreshold": requestThreshold, "slowThreshold": slowThreshold})
}
