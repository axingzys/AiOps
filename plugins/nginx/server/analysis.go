package server

import (
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
)

type analysisLogRow struct {
	SourceID               uint
	Timestamp              time.Time
	RemoteAddr             string
	URI                    string
	Host                   string
	Status                 int
	Method                 string
	RequestType            string
	RequestTime            float64
	UpstreamTime           float64
	HTTPUserAgent          string
	Country                string
	IncludeInSecurityStats bool
	SecurityEventType      string
}

type latencyBucket struct {
	requests  int64
	slow      int64
	total     float64
	max       float64
	durations []float64
}

type uriLatencyBucket struct {
	host string
	latencyBucket
}

type securityIPBucket struct {
	ip        string
	country   string
	requests  int64
	status4xx int64
	status5xx int64
	features  map[string]bool
	firstSeen time.Time
	lastSeen  time.Time
}

type securityPathBucket struct {
	uri      string
	requests int64
	features map[string]bool
}

// GetPerformanceSummary returns latency-oriented diagnostics for existing Nginx logs.
func (h *Handler) GetPerformanceSummary(c *gin.Context) {
	sourceID := parseAnalysisSourceID(c)
	startTime, endTime, err := parseAnalysisTimeRange(c, 24*time.Hour)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}

	slowThreshold := parseFloatQuery(c, "slowThreshold", 1)
	if slowThreshold <= 0 {
		slowThreshold = 1
	}

	rows, sourceTable, err := h.loadAnalysisRows(sourceID, startTime, endTime)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取性能分析数据失败")
		return
	}

	all := latencyBucket{}
	byURI := map[string]*uriLatencyBucket{}
	byStatus := map[string]*latencyBucket{}
	byHour := map[time.Time]*latencyBucket{}
	upstreamSlowCount := int64(0)

	for _, row := range rows {
		rt := normalizeDuration(row.RequestTime)
		all.add(rt, slowThreshold)
		if row.UpstreamTime >= slowThreshold {
			upstreamSlowCount++
		}

		uriKey := normalizeAnalysisURI(row.URI)
		if uriKey == "" {
			uriKey = "(unknown)"
		}
		if _, ok := byURI[uriKey]; !ok {
			byURI[uriKey] = &uriLatencyBucket{host: row.Host}
		}
		byURI[uriKey].add(rt, slowThreshold)

		sg := statusGroup(row.Status)
		if _, ok := byStatus[sg]; !ok {
			byStatus[sg] = &latencyBucket{}
		}
		byStatus[sg].add(rt, slowThreshold)

		hour := row.Timestamp.Truncate(time.Hour)
		if _, ok := byHour[hour]; !ok {
			byHour[hour] = &latencyBucket{}
		}
		byHour[hour].add(rt, slowThreshold)
	}

	topSlowURIs := buildTopSlowURIs(byURI, slowThreshold, 20)
	statusLatency := buildStatusLatency(byStatus)
	trend := buildLatencyTrend(byHour)

	response.Success(c, gin.H{
		"sourceTable":       sourceTable,
		"startTime":         startTime,
		"endTime":           endTime,
		"totalRequests":     all.requests,
		"avgResponseTime":   all.avg(),
		"p50ResponseTime":   percentile(all.durations, 0.50),
		"p90ResponseTime":   percentile(all.durations, 0.90),
		"p95ResponseTime":   percentile(all.durations, 0.95),
		"p99ResponseTime":   percentile(all.durations, 0.99),
		"maxResponseTime":   all.max,
		"slowThreshold":     slowThreshold,
		"slowRequestCount":  all.slow,
		"slowRequestRate":   percent(all.slow, all.requests),
		"upstreamSlowCount": upstreamSlowCount,
		"topSlowUris":       topSlowURIs,
		"statusLatency":     statusLatency,
		"trend":             trend,
	})
}

// GetSecuritySummary returns suspicious access diagnostics for existing Nginx logs.
func (h *Handler) GetSecuritySummary(c *gin.Context) {
	sourceID := parseAnalysisSourceID(c)
	startTime, endTime, err := parseAnalysisTimeRange(c, 24*time.Hour)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}

	high404Threshold := parseIntQuery(c, "high404Threshold", 20)
	if high404Threshold <= 0 {
		high404Threshold = 20
	}

	rows, sourceTable, err := h.loadAnalysisRows(sourceID, startTime, endTime)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取安全分析数据失败")
		return
	}
	actionRules := h.loadActiveSecurityActionRules(sourceID)
	ruleMatcher := newSecurityActionMatcher(actionRules)

	ipBuckets := map[string]*securityIPBucket{}
	pathBuckets := map[string]*securityPathBucket{}
	featureCounts := map[string]int64{}
	eventCounts := map[string]int64{}
	hourCounts := map[time.Time]int64{}
	status404ByIP := map[string]int64{}

	var suspiciousRequests int64
	var badRequestCount int64
	var probeCount int64
	var sensitivePathHits int64
	var scannerUAHits int64
	var overseasRequests int64

	for _, row := range rows {
		if row.Status == http.StatusNotFound && row.RemoteAddr != "" {
			status404ByIP[row.RemoteAddr]++
		}
		if isOverseasCountry(row.Country) {
			overseasRequests++
		}

		if ruleMatcher.matches("ignore", "ip", row.RemoteAddr) || ruleMatcher.matches("ignore", "uri", normalizeAnalysisURI(row.URI)) {
			continue
		}

		features := detectSecurityFeatures(row)
		features = ruleMatcher.filterFeatures(features)
		if len(features) == 0 {
			continue
		}

		suspiciousRequests++
		hourCounts[row.Timestamp.Truncate(time.Hour)]++
		rowBadRequest := false
		rowProbe := false
		rowSensitivePath := false
		rowScannerUA := false
		for _, feature := range features {
			featureCounts[feature]++
			if isSecurityEventFeature(feature) {
				eventCounts[feature]++
			}
			if feature == "bad_request" || feature == "empty_request" {
				rowBadRequest = true
			}
			if strings.Contains(feature, "probe") || strings.Contains(feature, "scan") {
				rowProbe = true
			}
			if feature == "sensitive_path" || feature == "sensitive_path_probe" {
				rowSensitivePath = true
			}
			if feature == "scanner_user_agent" || feature == "abnormal_user_agent" {
				rowScannerUA = true
			}
		}
		if rowBadRequest {
			badRequestCount++
		}
		if rowProbe {
			probeCount++
		}
		if rowSensitivePath {
			sensitivePathHits++
		}
		if rowScannerUA {
			scannerUAHits++
		}

		ip := row.RemoteAddr
		if ip == "" {
			ip = "(unknown)"
		}
		if _, ok := ipBuckets[ip]; !ok {
			ipBuckets[ip] = &securityIPBucket{
				ip:        ip,
				country:   row.Country,
				features:  map[string]bool{},
				firstSeen: row.Timestamp,
				lastSeen:  row.Timestamp,
			}
		}
		ipBucket := ipBuckets[ip]
		ipBucket.requests++
		if row.Status >= 400 && row.Status < 500 {
			ipBucket.status4xx++
		}
		if row.Status >= 500 {
			ipBucket.status5xx++
		}
		if row.Timestamp.Before(ipBucket.firstSeen) {
			ipBucket.firstSeen = row.Timestamp
		}
		if row.Timestamp.After(ipBucket.lastSeen) {
			ipBucket.lastSeen = row.Timestamp
		}
		for _, feature := range features {
			ipBucket.features[feature] = true
		}

		path := normalizeAnalysisURI(row.URI)
		if path == "" {
			path = "(unknown)"
		}
		if _, ok := pathBuckets[path]; !ok {
			pathBuckets[path] = &securityPathBucket{uri: path, features: map[string]bool{}}
		}
		pathBuckets[path].requests++
		for _, feature := range features {
			pathBuckets[path].features[feature] = true
		}
	}

	high404IPCount := int64(0)
	for ip, count := range status404ByIP {
		if count < int64(high404Threshold) {
			continue
		}
		high404IPCount++
		if bucket, ok := ipBuckets[ip]; ok {
			bucket.features["high_404"] = true
		}
	}

	response.Success(c, gin.H{
		"sourceTable":               sourceTable,
		"startTime":                 startTime,
		"endTime":                   endTime,
		"totalRequests":             int64(len(rows)),
		"suspiciousRequests":        suspiciousRequests,
		"suspiciousRate":            percent(suspiciousRequests, int64(len(rows))),
		"attackIpCount":             int64(len(ipBuckets)),
		"badRequestCount":           badRequestCount,
		"probeCount":                probeCount,
		"sensitivePathHits":         sensitivePathHits,
		"high404IpCount":            high404IPCount,
		"scannerUaHits":             scannerUAHits,
		"overseasRequests":          overseasRequests,
		"featureDistribution":       buildFeatureDistribution(featureCounts),
		"securityEventDistribution": buildFeatureDistribution(eventCounts),
		"topAttackIps":              buildTopAttackIPs(ipBuckets, 20),
		"topAttackPaths":            buildTopAttackPaths(pathBuckets, 20),
		"timeDistribution":          buildSecurityTrend(hourCounts),
		"persistedEventWindows":     h.loadSecurityEventWindows(sourceID, startTime, endTime),
		"actionRules":               actionRules,
		"blacklistRules":            filterSecurityActionRules(actionRules, "blacklist"),
		"ignoredRules":              filterSecurityActionRules(actionRules, "ignore"),
	})
}

type securityActionMatcher struct {
	rules []model.NginxSecurityActionRule
}

func newSecurityActionMatcher(rules []model.NginxSecurityActionRule) securityActionMatcher {
	return securityActionMatcher{rules: rules}
}

func (m securityActionMatcher) matches(action, scope, value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	for _, rule := range m.rules {
		if rule.Action != action || rule.Scope != scope || !rule.Enabled {
			continue
		}
		if rule.ExpiresAt != nil && rule.ExpiresAt.Before(time.Now()) {
			continue
		}
		if scope == "uri" {
			if strings.Contains(value, rule.Value) || strings.EqualFold(value, rule.Value) {
				return true
			}
			continue
		}
		if strings.EqualFold(value, rule.Value) {
			return true
		}
	}
	return false
}

func (m securityActionMatcher) filterFeatures(features []string) []string {
	result := make([]string, 0, len(features))
	for _, feature := range features {
		if !m.matches("ignore", "feature", feature) {
			result = append(result, feature)
		}
	}
	return result
}

func (h *Handler) loadActiveSecurityActionRules(sourceID *uint) []model.NginxSecurityActionRule {
	if !h.repo.TableExists("nginx_security_action_rules") {
		return []model.NginxSecurityActionRule{}
	}
	now := time.Now()
	query := h.db.Model(&model.NginxSecurityActionRule{}).
		Where("enabled = ? AND (expires_at IS NULL OR expires_at > ?)", true, now)
	if sourceID != nil {
		query = query.Where("source_id = ? OR source_id IS NULL", *sourceID)
	} else {
		query = query.Where("source_id IS NULL")
	}
	var rules []model.NginxSecurityActionRule
	if err := query.Order("id DESC").Limit(500).Find(&rules).Error; err != nil {
		return []model.NginxSecurityActionRule{}
	}
	return rules
}

func filterSecurityActionRules(rules []model.NginxSecurityActionRule, action string) []model.NginxSecurityActionRule {
	result := make([]model.NginxSecurityActionRule, 0)
	for _, rule := range rules {
		if rule.Action == action {
			result = append(result, rule)
		}
	}
	return result
}

func (h *Handler) loadSecurityEventWindows(sourceID *uint, startTime, endTime time.Time) []gin.H {
	if !h.repo.TableExists("nginx_security_events") {
		return []gin.H{}
	}
	type row struct {
		Hour      string
		EventType string
		Count     int64
	}
	query := h.db.Model(&model.NginxSecurityEvent{}).
		Select("DATE_FORMAT(detected_at, '%Y-%m-%d %H:00:00') AS hour, event_type, COUNT(*) AS count").
		Where("detected_at >= ? AND detected_at < ?", startTime, endTime)
	if sourceID != nil {
		query = query.Where("source_id = ?", *sourceID)
	}
	var rows []row
	if err := query.Group("hour, event_type").Order("hour ASC, count DESC").Scan(&rows).Error; err != nil {
		return []gin.H{}
	}
	items := make([]gin.H, 0, len(rows))
	for _, item := range rows {
		items = append(items, gin.H{
			"hour":      item.Hour,
			"eventType": item.EventType,
			"count":     item.Count,
		})
	}
	return items
}

func (h *Handler) loadAnalysisRows(sourceID *uint, startTime, endTime time.Time) ([]analysisLogRow, string, error) {
	// The history view handles upgrades; an empty result is still a valid fact
	// query and must not fall through to a retired physical table.
	rows, err := h.loadFactAnalysisRows(sourceID, startTime, endTime)
	return rows, "nginx_fact_access_logs", err
}

func (h *Handler) loadFactAnalysisRows(sourceID *uint, startTime, endTime time.Time) ([]analysisLogRow, error) {
	query := h.db.Table("nginx_fact_history_v1 f").
		Select(`f.source_id,
			f.timestamp,
			COALESCE(COALESCE(i.ip_address,f.legacy_remote_addr), '') AS remote_addr,
			COALESCE(COALESCE(u.url_path,f.legacy_uri), '') AS uri,
			COALESCE(COALESCE(u.host,f.legacy_host), '') AS host,
			f.status,
			f.method,
			f.request_type,
			f.request_time,
			f.upstream_time,
			COALESCE(COALESCE(ua.user_agent,f.legacy_user_agent), '') AS http_user_agent,
			COALESCE(COALESCE(i.country,f.legacy_country), '') AS country,
			f.include_in_security_stats,
			COALESCE(f.security_event_type, '') AS security_event_type`).
		Joins("LEFT JOIN nginx_dim_ip i ON f.ip_id = i.id").
		Joins("LEFT JOIN nginx_dim_url u ON f.url_id = u.id").
		Joins("LEFT JOIN nginx_dim_user_agent ua ON f.ua_id = ua.id").
		Where("f.timestamp >= ? AND f.timestamp < ?", startTime, endTime).
		Order("f.timestamp ASC")
	if sourceID != nil {
		query = query.Where("f.source_id = ?", *sourceID)
	}

	var rows []analysisLogRow
	if err := query.Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func parseAnalysisSourceID(c *gin.Context) *uint {
	raw := strings.TrimSpace(c.Query("sourceId"))
	if raw == "" {
		return nil
	}
	id, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || id == 0 {
		return nil
	}
	sourceID := uint(id)
	return &sourceID
}

func parseAnalysisTimeRange(c *gin.Context, defaultDuration time.Duration) (time.Time, time.Time, error) {
	endTime := time.Now()
	startTime := endTime.Add(-defaultDuration)
	if raw := c.Query("startTime"); strings.TrimSpace(raw) != "" {
		parsed, err := parseFlexibleTime(raw)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
		startTime = parsed
	}
	if raw := c.Query("endTime"); strings.TrimSpace(raw) != "" {
		parsed, err := parseFlexibleTime(raw)
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
		if len(strings.TrimSpace(raw)) == len("2006-01-02") {
			parsed = parsed.Add(24 * time.Hour)
		}
		endTime = parsed
	}
	if !startTime.Before(endTime) {
		return time.Time{}, time.Time{}, errInvalidTimeRange()
	}
	return startTime, endTime, nil
}

func errInvalidTimeRange() error {
	return &analysisError{message: "开始时间必须早于结束时间"}
}

type analysisError struct {
	message string
}

func (e *analysisError) Error() string {
	return e.message
}

func parseFloatQuery(c *gin.Context, name string, fallback float64) float64 {
	raw := strings.TrimSpace(c.Query(name))
	if raw == "" {
		return fallback
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return fallback
	}
	return value
}

func parseIntQuery(c *gin.Context, name string, fallback int) int {
	raw := strings.TrimSpace(c.Query(name))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return value
}

func normalizeDuration(value float64) float64 {
	if value < 0 || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	return value
}

func (b *latencyBucket) add(duration float64, slowThreshold float64) {
	b.requests++
	b.total += duration
	if duration > b.max {
		b.max = duration
	}
	if duration >= slowThreshold {
		b.slow++
	}
	b.durations = append(b.durations, duration)
}

func (b *latencyBucket) avg() float64 {
	if b.requests == 0 {
		return 0
	}
	return roundFloat(b.total/float64(b.requests), 4)
}

func percentile(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	copied := append([]float64(nil), values...)
	sort.Float64s(copied)
	if len(copied) == 1 {
		return roundFloat(copied[0], 4)
	}
	if p <= 0 {
		return roundFloat(copied[0], 4)
	}
	if p >= 1 {
		return roundFloat(copied[len(copied)-1], 4)
	}
	position := p * float64(len(copied)-1)
	lower := int(math.Floor(position))
	upper := int(math.Ceil(position))
	if lower == upper {
		return roundFloat(copied[lower], 4)
	}
	weight := position - float64(lower)
	return roundFloat(copied[lower]*(1-weight)+copied[upper]*weight, 4)
}

func roundFloat(value float64, precision int) float64 {
	if precision < 0 {
		precision = 0
	}
	base := math.Pow10(precision)
	return math.Round(value*base) / base
}

func percent(part, total int64) float64 {
	if total == 0 {
		return 0
	}
	return roundFloat(float64(part)*100/float64(total), 2)
}

func statusGroup(status int) string {
	switch {
	case status >= 200 && status < 300:
		return "2xx"
	case status >= 300 && status < 400:
		return "3xx"
	case status >= 400 && status < 500:
		return "4xx"
	case status >= 500:
		return "5xx"
	default:
		return "other"
	}
}

func normalizeAnalysisURI(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "-" {
		return ""
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		parsed, err := url.Parse(raw)
		if err == nil && parsed.Path != "" {
			return parsed.Path
		}
	}
	if idx := strings.Index(raw, "?"); idx >= 0 {
		raw = raw[:idx]
	}
	return raw
}

func buildTopSlowURIs(source map[string]*uriLatencyBucket, slowThreshold float64, limit int) []gin.H {
	items := make([]gin.H, 0, len(source))
	for uri, bucket := range source {
		if bucket.requests == 0 {
			continue
		}
		items = append(items, gin.H{
			"uri":             uri,
			"host":            bucket.host,
			"requests":        bucket.requests,
			"slowRequests":    bucket.slow,
			"slowRate":        percent(bucket.slow, bucket.requests),
			"avgResponseTime": bucket.avg(),
			"p95ResponseTime": percentile(bucket.durations, 0.95),
			"maxResponseTime": roundFloat(bucket.max, 4),
			"slowThreshold":   slowThreshold,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i]["p95ResponseTime"].(float64) == items[j]["p95ResponseTime"].(float64) {
			return items[i]["requests"].(int64) > items[j]["requests"].(int64)
		}
		return items[i]["p95ResponseTime"].(float64) > items[j]["p95ResponseTime"].(float64)
	})
	if len(items) > limit {
		return items[:limit]
	}
	return items
}

func buildStatusLatency(source map[string]*latencyBucket) []gin.H {
	order := []string{"2xx", "3xx", "4xx", "5xx", "other"}
	items := make([]gin.H, 0, len(order))
	for _, key := range order {
		bucket, ok := source[key]
		if !ok {
			continue
		}
		items = append(items, gin.H{
			"statusGroup":     key,
			"requests":        bucket.requests,
			"slowRequests":    bucket.slow,
			"avgResponseTime": bucket.avg(),
			"p95ResponseTime": percentile(bucket.durations, 0.95),
			"maxResponseTime": roundFloat(bucket.max, 4),
		})
	}
	return items
}

func buildLatencyTrend(source map[time.Time]*latencyBucket) []gin.H {
	times := make([]time.Time, 0, len(source))
	for t := range source {
		times = append(times, t)
	}
	sort.Slice(times, func(i, j int) bool { return times[i].Before(times[j]) })

	items := make([]gin.H, 0, len(times))
	for _, t := range times {
		bucket := source[t]
		items = append(items, gin.H{
			"time":            t.Format("2006-01-02 15:04:05"),
			"requests":        bucket.requests,
			"slowRequests":    bucket.slow,
			"avgResponseTime": bucket.avg(),
			"p95ResponseTime": percentile(bucket.durations, 0.95),
		})
	}
	return items
}

func detectSecurityFeatures(row analysisLogRow) []string {
	rawURI := row.URI
	status := row.Status
	uri := strings.ToLower(rawURI)
	if decoded, err := url.QueryUnescape(uri); err == nil {
		uri += " " + strings.ToLower(decoded)
	}
	ua := strings.ToLower(strings.TrimSpace(row.HTTPUserAgent))
	method := strings.ToUpper(strings.TrimSpace(row.Method))

	features := map[string]bool{}
	if row.SecurityEventType != "" {
		features[row.SecurityEventType] = true
	}
	if row.IncludeInSecurityStats && row.SecurityEventType == "" {
		features["security_relevant"] = true
	}
	if row.RequestType == "bad_request" {
		if strings.TrimSpace(rawURI) == "" {
			features["empty_request"] = true
		} else {
			features["bad_request"] = true
		}
	}
	if method == "CONNECT" {
		features["connect_tunnel_probe"] = true
	}
	if strings.HasPrefix(strings.TrimSpace(strings.ToLower(rawURI)), "http://") || strings.HasPrefix(strings.TrimSpace(strings.ToLower(rawURI)), "https://") {
		features["absolute_uri_proxy_scan"] = true
	}
	if containsAny(uri, []string{"/.env", "/.git", "/admin", "/wp-admin", "/phpmyadmin", "/config", "/actuator"}) && !expectedPlatformConfigRequest(method, rawURI, status) {
		features["sensitive_path"] = true
		features["sensitive_path_probe"] = true
	}
	if containsAny(uri, []string{"union select", "union%20select", "information_schema", " or 1=1", "' or '1'='1", "sleep(", "benchmark(", "select%20"}) {
		features["sql_injection"] = true
	}
	if containsAny(uri, []string{"<script", "%3cscript", "javascript:", "onerror=", "onload="}) {
		features["xss"] = true
	}
	if containsAny(uri, []string{"../", "..%2f", "%2e%2e", "..\\"}) {
		features["path_traversal"] = true
	}
	if containsAny(uri, []string{";cat ", ";wget ", ";curl ", "|", "&&", "$(", "`"}) {
		features["command_injection"] = true
	}
	if len(rawURI) > 2048 {
		features["long_uri"] = true
	}
	if containsAny(ua, []string{"sqlmap", "nikto", "nmap", "masscan", "zgrab", "acunetix", "nessus", "wpscan", "dirbuster", "gobuster"}) {
		features["scanner_user_agent"] = true
	}
	if ua == "" || ua == "-" {
		features["abnormal_user_agent"] = true
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		features["auth_probe"] = true
	}
	switch status {
	case 400:
		features["bad_request"] = true
	case 404:
		features["not_found_probe"] = true
	case 429:
		features["rate_limited"] = true
	case 444:
		features["nginx_closed_connection"] = true
	case 499:
		features["client_closed_request"] = true
	}
	if status >= 500 {
		features["server_error"] = true
	}

	result := make([]string, 0, len(features))
	for feature := range features {
		result = append(result, feature)
	}
	sort.Strings(result)
	return result
}

func isSecurityEventFeature(feature string) bool {
	switch feature {
	case "empty_request", "bad_request", "connect_tunnel_probe", "absolute_uri_proxy_scan",
		"sensitive_path_probe", "path_traversal", "scanner_user_agent", "auth_probe",
		"not_found_probe", "rate_limited", "nginx_closed_connection", "client_closed_request",
		"server_error", "security_relevant":
		return true
	default:
		return strings.Contains(feature, "probe") || strings.Contains(feature, "scan")
	}
}

func containsAny(value string, needles []string) bool {
	for _, needle := range needles {
		if strings.Contains(value, needle) {
			return true
		}
	}
	return false
}

func isOverseasCountry(country string) bool {
	country = strings.TrimSpace(strings.ToLower(country))
	if country == "" || country == "-" || country == "unknown" || country == "未知" {
		return false
	}
	return country != "china" && country != "cn" && country != "中国" && country != "中华人民共和国"
}

func buildFeatureDistribution(source map[string]int64) []gin.H {
	items := make([]gin.H, 0, len(source))
	for feature, count := range source {
		items = append(items, gin.H{"feature": feature, "count": count})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i]["count"].(int64) > items[j]["count"].(int64)
	})
	return items
}

func buildTopAttackIPs(source map[string]*securityIPBucket, limit int) []gin.H {
	items := make([]gin.H, 0, len(source))
	for _, bucket := range source {
		items = append(items, gin.H{
			"ip":        bucket.ip,
			"country":   bucket.country,
			"requests":  bucket.requests,
			"status4xx": bucket.status4xx,
			"status5xx": bucket.status5xx,
			"features":  sortedFeatureKeys(bucket.features),
			"firstSeen": bucket.firstSeen,
			"lastSeen":  bucket.lastSeen,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i]["requests"].(int64) > items[j]["requests"].(int64)
	})
	if len(items) > limit {
		return items[:limit]
	}
	return items
}

func buildTopAttackPaths(source map[string]*securityPathBucket, limit int) []gin.H {
	items := make([]gin.H, 0, len(source))
	for _, bucket := range source {
		items = append(items, gin.H{
			"uri":      bucket.uri,
			"requests": bucket.requests,
			"features": sortedFeatureKeys(bucket.features),
		})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i]["requests"].(int64) > items[j]["requests"].(int64)
	})
	if len(items) > limit {
		return items[:limit]
	}
	return items
}

func buildSecurityTrend(source map[time.Time]int64) []gin.H {
	times := make([]time.Time, 0, len(source))
	for t := range source {
		times = append(times, t)
	}
	sort.Slice(times, func(i, j int) bool { return times[i].Before(times[j]) })

	items := make([]gin.H, 0, len(times))
	for _, t := range times {
		items = append(items, gin.H{
			"time":  t.Format("2006-01-02 15:04:05"),
			"count": source[t],
		})
	}
	return items
}

func sortedFeatureKeys(source map[string]bool) []string {
	keys := make([]string, 0, len(source))
	for key := range source {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
