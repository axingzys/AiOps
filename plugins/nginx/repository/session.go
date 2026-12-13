package repository

import (
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"gorm.io/gorm"
)

// GetSessionSummary returns real visitor/session metrics derived from nginx_sessions.
func (r *NginxRepository) GetSessionSummary(sourceID uint, start, end time.Time) (*model.NginxSessionSummary, error) {
	summary := &model.NginxSessionSummary{
		SourceID:  sourceID,
		StartTime: start,
		EndTime:   end,
	}

	if r.tableExists("nginx_sources") {
		_ = r.db.Model(&model.NginxSource{}).
			Where("session_enabled = ?", true).
			Count(&summary.SessionEnabledSourceCnt).Error
	}

	if !r.tableExists("nginx_sessions") {
		return summary, nil
	}

	base := r.db.Model(&model.NginxSession{}).
		Where("source_id = ? AND started_at >= ? AND started_at < ?", sourceID, start, end)

	if err := base.Count(&summary.SessionCount).Error; err != nil {
		return nil, err
	}
	if err := base.Distinct("visitor_key_hash").Count(&summary.VisitorCount).Error; err != nil {
		return nil, err
	}

	type aggResult struct {
		TotalSessionRequests int64
		TotalPageViews       int64
		BounceCount          int64
		AvgSessionDuration   float64
	}
	var agg aggResult
	if err := r.db.Model(&model.NginxSession{}).
		Select(`
			COALESCE(SUM(request_count), 0) AS total_session_requests,
			COALESCE(SUM(page_view_count), 0) AS total_page_views,
			COALESCE(SUM(CASE WHEN is_bounce = 1 THEN 1 ELSE 0 END), 0) AS bounce_count,
			COALESCE(AVG(duration_seconds), 0) AS avg_session_duration
		`).
		Where("source_id = ? AND started_at >= ? AND started_at < ?", sourceID, start, end).
		Scan(&agg).Error; err != nil {
		return nil, err
	}
	summary.TotalSessionRequests = agg.TotalSessionRequests
	summary.TotalPageViews = agg.TotalPageViews
	summary.BounceCount = agg.BounceCount
	summary.AvgSessionDuration = agg.AvgSessionDuration
	if summary.SessionCount > 0 {
		summary.BounceRate = float64(summary.BounceCount) / float64(summary.SessionCount) * 100
		summary.AvgPagesPerSession = float64(summary.TotalPageViews) / float64(summary.SessionCount)
	}

	if r.tableExists("nginx_visitors") {
		newQuery := r.db.Table("nginx_sessions s").
			Joins("INNER JOIN nginx_visitors v ON v.source_id = s.source_id AND v.visitor_key_hash = s.visitor_key_hash").
			Where("s.source_id = ? AND s.started_at >= ? AND s.started_at < ?", sourceID, start, end)

		if err := newQuery.
			Where("v.first_seen_at >= ? AND v.first_seen_at < ?", start, end).
			Distinct("s.visitor_key_hash").
			Count(&summary.NewVisitorCount).Error; err != nil {
			return nil, err
		}
		if err := r.db.Table("nginx_sessions s").
			Joins("INNER JOIN nginx_visitors v ON v.source_id = s.source_id AND v.visitor_key_hash = s.visitor_key_hash").
			Where("s.source_id = ? AND s.started_at >= ? AND s.started_at < ?", sourceID, start, end).
			Where("v.first_seen_at < ?", start).
			Distinct("s.visitor_key_hash").
			Count(&summary.ReturningVisitorCount).Error; err != nil {
			return nil, err
		}
		totalVisitors := summary.NewVisitorCount + summary.ReturningVisitorCount
		if totalVisitors > 0 {
			summary.NewVisitorRate = float64(summary.NewVisitorCount) / float64(totalVisitors) * 100
			summary.ReturningVisitorRate = float64(summary.ReturningVisitorCount) / float64(totalVisitors) * 100
		}
	}

	if r.tableExists("nginx_fact_access_logs") {
		if err := r.db.Table(FactHistoryTable).
			Where("source_id = ? AND timestamp >= ? AND timestamp < ? AND session_id <> ''", sourceID, start, end).
			Count(&summary.TrackedFactCount).Error; err != nil {
			return nil, err
		}
		var totalFacts int64
		if err := r.db.Table(FactHistoryTable).
			Where("source_id = ? AND timestamp >= ? AND timestamp < ?", sourceID, start, end).
			Count(&totalFacts).Error; err != nil {
			return nil, err
		}
		if totalFacts > summary.TrackedFactCount {
			summary.UntrackedFactCount = totalFacts - summary.TrackedFactCount
		}
	}

	return summary, nil
}

// ListSessions returns paginated session rows with denormalized dimensions for UI tables.
func (r *NginxRepository) ListSessions(sourceID uint, start, end *time.Time, page, pageSize int, visitorHash, ip, entryURL, exitURL string, isBounce, isBot *bool) ([]model.NginxSessionListItem, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 200 {
		pageSize = 200
	}
	if !r.tableExists("nginx_sessions") {
		return []model.NginxSessionListItem{}, 0, nil
	}

	buildQuery := func() *gorm.DB {
		base := r.db.Table("nginx_sessions s").
			Joins("LEFT JOIN nginx_sources src ON src.id = s.source_id").
			Joins("LEFT JOIN nginx_dim_url entry ON entry.id = s.entry_url_id").
			Joins("LEFT JOIN nginx_dim_url exit_url ON exit_url.id = s.exit_url_id").
			Joins("LEFT JOIN nginx_dim_referer ref ON ref.id = s.referer_id").
			Joins("LEFT JOIN nginx_dim_ip ip ON ip.id = s.ip_id").
			Joins("LEFT JOIN nginx_dim_user_agent ua ON ua.id = s.ua_id")

		if sourceID > 0 {
			base = base.Where("s.source_id = ?", sourceID)
		}
		if start != nil {
			base = base.Where("s.started_at >= ?", *start)
		}
		if end != nil {
			base = base.Where("s.started_at < ?", *end)
		}
		if visitorHash != "" {
			base = base.Where("s.visitor_key_hash = ?", visitorHash)
		}
		if ip != "" {
			base = base.Where("ip.ip_address = ?", ip)
		}
		if entryURL != "" {
			base = base.Where("entry.url_normalized LIKE ?", "%"+entryURL+"%")
		}
		if exitURL != "" {
			base = base.Where("exit_url.url_normalized LIKE ?", "%"+exitURL+"%")
		}
		if isBounce != nil {
			base = base.Where("s.is_bounce = ?", *isBounce)
		}
		if isBot != nil {
			base = base.Where("s.is_bot = ?", *isBot)
		}
		return base
	}

	var total int64
	if err := buildQuery().Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var items []model.NginxSessionListItem
	err := buildQuery().Select(`
			s.id,
			s.source_id,
			src.name AS source_name,
			s.session_key,
			s.visitor_key_hash,
			s.visitor_key_type,
			s.started_at,
			s.last_seen_at,
			s.duration_seconds,
			s.request_count,
			s.page_view_count,
			COALESCE(entry.url_normalized, entry.url_path, '') AS entry_url,
			COALESCE(exit_url.url_normalized, exit_url.url_path, '') AS exit_url,
			COALESCE(ref.referer_url, ref.referer_domain, '') AS referer,
			COALESCE(ip.ip_address, '') AS ip,
			COALESCE(ua.user_agent, '') AS user_agent,
			COALESCE(ua.device_type, '') AS device_type,
			s.status,
			s.is_bounce,
			s.is_bot
		`).
		Order("s.started_at DESC, s.id DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Scan(&items).Error
	if err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// GetSessionDetail returns one session by numeric ID or business session key.
func (r *NginxRepository) GetSessionDetail(idOrKey string) (*model.NginxSessionListItem, error) {
	items, err := r.querySessionDetail(idOrKey)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, nil
	}
	return &items[0], nil
}

func (r *NginxRepository) querySessionDetail(idOrKey string) ([]model.NginxSessionListItem, error) {
	if !r.tableExists("nginx_sessions") {
		return []model.NginxSessionListItem{}, nil
	}
	db := r.db.Table("nginx_sessions s").
		Joins("LEFT JOIN nginx_sources src ON src.id = s.source_id").
		Joins("LEFT JOIN nginx_dim_url entry ON entry.id = s.entry_url_id").
		Joins("LEFT JOIN nginx_dim_url exit_url ON exit_url.id = s.exit_url_id").
		Joins("LEFT JOIN nginx_dim_referer ref ON ref.id = s.referer_id").
		Joins("LEFT JOIN nginx_dim_ip ip ON ip.id = s.ip_id").
		Joins("LEFT JOIN nginx_dim_user_agent ua ON ua.id = s.ua_id")

	if id, err := strconv.ParseUint(idOrKey, 10, 64); err == nil {
		db = db.Where("s.id = ?", id)
	} else {
		db = db.Where("s.session_key = ?", idOrKey)
	}

	var items []model.NginxSessionListItem
	err := db.Select(`
			s.id,
			s.source_id,
			src.name AS source_name,
			s.session_key,
			s.visitor_key_hash,
			s.visitor_key_type,
			s.started_at,
			s.last_seen_at,
			s.duration_seconds,
			s.request_count,
			s.page_view_count,
			COALESCE(entry.url_normalized, entry.url_path, '') AS entry_url,
			COALESCE(exit_url.url_normalized, exit_url.url_path, '') AS exit_url,
			COALESCE(ref.referer_url, ref.referer_domain, '') AS referer,
			COALESCE(ip.ip_address, '') AS ip,
			COALESCE(ua.user_agent, '') AS user_agent,
			COALESCE(ua.device_type, '') AS device_type,
			s.status,
			s.is_bounce,
			s.is_bot
		`).
		Limit(1).
		Scan(&items).Error
	return items, err
}

// GetSessionPath returns ordered access-log facts for one session key.
func (r *NginxRepository) GetSessionPath(sourceID uint, sessionKey string) ([]model.NginxSessionPathItem, error) {
	if !r.tableExists("nginx_fact_access_logs") {
		return []model.NginxSessionPathItem{}, nil
	}
	var items []model.NginxSessionPathItem
	err := r.db.Table("nginx_fact_history_v1 f").
		Select(`
			f.session_seq AS seq,
			f.timestamp AS time,
			f.method,
			COALESCE(COALESCE(u.url_path,f.legacy_uri), COALESCE(u.url_normalized,f.legacy_uri), '') AS url,
			f.status,
			f.request_time,
			f.body_bytes_sent,
			COALESCE(COALESCE(ref.referer_url,f.legacy_referer), '') AS referer,
			f.request_type,
			f.is_pv,
			f.is_static_asset,
			f.is_api_request,
			f.is_health_check,
			f.is_bot,
			f.collect_batch_id,
			f.id AS fact_id
		`).
		Joins("LEFT JOIN nginx_dim_url u ON u.id = f.url_id").
		Joins("LEFT JOIN nginx_dim_referer ref ON ref.id = f.referer_id").
		Where("f.source_id = ? AND f.session_id = ? AND f.include_in_session = ?", sourceID, sessionKey, true).
		Order("f.session_seq ASC, f.timestamp ASC, f.id ASC").
		Scan(&items).Error
	return items, err
}

// ListSessionRebuildJobs returns paginated session rebuild jobs.
func (r *NginxRepository) ListSessionRebuildJobs(sourceID uint, status string, page, pageSize int) ([]model.NginxSessionRebuildJob, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if !r.tableExists("nginx_session_rebuild_jobs") {
		return []model.NginxSessionRebuildJob{}, 0, nil
	}
	db := r.db.Model(&model.NginxSessionRebuildJob{})
	if sourceID > 0 {
		db = db.Where("source_id = ?", sourceID)
	}
	if strings.TrimSpace(status) != "" {
		db = db.Where("status = ?", strings.TrimSpace(status))
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var jobs []model.NginxSessionRebuildJob
	err := db.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&jobs).Error
	return jobs, total, err
}
