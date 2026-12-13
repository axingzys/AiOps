package server

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	defaultSessionTimeoutMinutes = 30
	defaultVisitorKeyStrategy    = "ip_ua"
	sessionHashSalt              = "opshub-nginx-session-v1"

	sessionRebuildStatusRunning = "running"
	sessionRebuildStatusSuccess = "success"
	sessionRebuildStatusFailed  = "failed"
)

type sessionFactInput struct {
	Fact            *model.NginxFactAccessLog
	RemoteAddr      string
	UserAgent       string
	VisitorKeyValue string
}

type sessionBuildResult struct {
	factRows    int64
	visitorRows int64
	sessionRows int64
}

type sessionVisitorState struct {
	visitor *model.NginxVisitor
}

type sessionRuntimeState struct {
	session *model.NginxSession
}

func (h *Handler) applySessionTracking(tx *gorm.DB, source *model.NginxSource, facts []model.NginxFactAccessLog, logsByRawHash map[string]model.NginxAccessLog) (sessionBuildResult, error) {
	inputs := make([]sessionFactInput, 0, len(facts))
	for i := range facts {
		log := logsByRawHash[facts[i].RawHash]
		inputs = append(inputs, sessionFactInput{
			Fact:            &facts[i],
			RemoteAddr:      log.RemoteAddr,
			UserAgent:       log.HTTPUserAgent,
			VisitorKeyValue: log.VisitorKeyValue,
		})
	}
	return h.sessionizeFacts(tx, source, inputs)
}

func (h *Handler) sessionizeFacts(tx *gorm.DB, source *model.NginxSource, inputs []sessionFactInput) (sessionBuildResult, error) {
	result := sessionBuildResult{}
	if source == nil || !source.SessionEnabled || len(inputs) == 0 {
		return result, nil
	}

	sort.SliceStable(inputs, func(i, j int) bool {
		left := inputs[i].Fact
		right := inputs[j].Fact
		if left.Timestamp.Equal(right.Timestamp) {
			if left.LineOffset == right.LineOffset {
				return left.RawHash < right.RawHash
			}
			return left.LineOffset < right.LineOffset
		}
		return left.Timestamp.Before(right.Timestamp)
	})

	timeout := time.Duration(sessionTimeoutMinutes(source)) * time.Minute
	strategy := visitorKeyStrategy(source)
	visitors := make(map[string]*sessionVisitorState)
	activeSessions := make(map[string]*sessionRuntimeState)
	dirtySessions := make(map[string]*model.NginxSession)
	now := time.Now()

	for _, input := range inputs {
		fact := input.Fact
		if fact == nil || !shouldTrackSessionFact(fact) {
			continue
		}

		visitorHash := buildVisitorKeyHash(source.ID, strategy, input.RemoteAddr, input.UserAgent, input.VisitorKeyValue, fact.IPID, fact.UAID)
		visitorState, err := loadSessionVisitor(tx, source.ID, visitorHash, strategy, fact, now)
		if err != nil {
			return result, err
		}
		visitors[visitorHash] = visitorState

		state := activeSessions[visitorHash]
		if state == nil || fact.Timestamp.Sub(state.session.LastSeenAt) > timeout {
			session, loaded, err := loadOrCreateSessionForFact(tx, source.ID, visitorHash, strategy, fact, timeout, now)
			if err != nil {
				return result, err
			}
			if !loaded {
				visitorState.visitor.SessionCount++
			}
			state = &sessionRuntimeState{session: session}
			activeSessions[visitorHash] = state
		}

		seq := int(state.session.RequestCount) + 1
		fact.SessionID = state.session.SessionKey
		fact.VisitorKeyHash = visitorHash
		fact.VisitorKeyType = strategy
		fact.SessionSeq = seq

		updateSessionWithFact(state.session, fact, now)
		updateVisitorWithFact(visitorState.visitor, state.session, fact, now)
		dirtySessions[state.session.SessionKey] = state.session
		result.factRows++
	}

	if len(dirtySessions) > 0 {
		sessions := make([]model.NginxSession, 0, len(dirtySessions))
		for _, session := range dirtySessions {
			sessions = append(sessions, *session)
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "source_id"}, {Name: "session_key"}},
			DoUpdates: clause.AssignmentColumns([]string{
				"visitor_key_hash", "visitor_key_type", "started_at", "last_seen_at", "duration_seconds",
				"request_count", "page_view_count", "entry_url_id", "exit_url_id", "referer_id",
				"ua_id", "ip_id", "status", "is_bounce", "is_bot", "first_fact_id", "last_fact_id", "updated_at",
			}),
		}).CreateInBatches(sessions, 500).Error; err != nil {
			return result, err
		}
		result.sessionRows = int64(len(sessions))
	}

	if len(visitors) > 0 {
		visitorRows := make([]model.NginxVisitor, 0, len(visitors))
		for _, state := range visitors {
			visitorRows = append(visitorRows, *state.visitor)
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "source_id"}, {Name: "visitor_key_hash"}},
			DoUpdates: clause.AssignmentColumns([]string{
				"visitor_key_type", "first_seen_at", "last_seen_at", "first_ip_id", "last_ip_id",
				"first_ua_id", "last_ua_id", "session_count", "request_count", "page_view_count",
				"is_bot", "last_session_key", "last_session_at", "updated_at",
			}),
		}).CreateInBatches(visitorRows, 500).Error; err != nil {
			return result, err
		}
		result.visitorRows = int64(len(visitorRows))
	}

	return result, nil
}

func shouldTrackSessionFact(fact *model.NginxFactAccessLog) bool {
	return includeFactInSession(fact)
}

func sessionTimeoutMinutes(source *model.NginxSource) int {
	if source == nil || source.SessionTimeoutMinutes <= 0 {
		return defaultSessionTimeoutMinutes
	}
	if source.SessionTimeoutMinutes < 5 {
		return 5
	}
	if source.SessionTimeoutMinutes > 1440 {
		return 1440
	}
	return source.SessionTimeoutMinutes
}

func visitorKeyStrategy(source *model.NginxSource) string {
	if source == nil || strings.TrimSpace(source.VisitorKeyStrategy) == "" {
		return defaultVisitorKeyStrategy
	}
	return strings.TrimSpace(source.VisitorKeyStrategy)
}

func buildVisitorKeyHash(sourceID uint, strategy, remoteAddr, userAgent, visitorKeyValue string, ipID, uaID uint64) string {
	remoteAddr = strings.TrimSpace(remoteAddr)
	userAgent = strings.TrimSpace(userAgent)
	visitorKeyValue = strings.TrimSpace(visitorKeyValue)
	if remoteAddr == "" {
		remoteAddr = fmt.Sprintf("ip:%d", ipID)
	}
	if userAgent == "" {
		userAgent = fmt.Sprintf("ua:%d", uaID)
	}
	var rawValue string
	switch strings.TrimSpace(strategy) {
	case "ip":
		rawValue = remoteAddr
	case "header", "cookie", "custom":
		if visitorKeyValue != "" {
			rawValue = visitorKeyValue
		} else {
			rawValue = remoteAddr + ":" + userAgent
		}
	default:
		rawValue = remoteAddr + ":" + userAgent
	}
	raw := fmt.Sprintf("%s:%d:%s:%s", sessionHashSalt, sourceID, strategy, rawValue)
	return sha256Hex(raw)
}

func loadSessionVisitor(tx *gorm.DB, sourceID uint, visitorHash, strategy string, fact *model.NginxFactAccessLog, now time.Time) (*sessionVisitorState, error) {
	var visitor model.NginxVisitor
	err := tx.Where("source_id = ? AND visitor_key_hash = ?", sourceID, visitorHash).First(&visitor).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}
	if err == gorm.ErrRecordNotFound {
		visitor = model.NginxVisitor{
			SourceID:       sourceID,
			VisitorKeyHash: visitorHash,
			VisitorKeyType: strategy,
			FirstSeenAt:    fact.Timestamp,
			LastSeenAt:     fact.Timestamp,
			FirstIPID:      fact.IPID,
			LastIPID:       fact.IPID,
			FirstUAID:      fact.UAID,
			LastUAID:       fact.UAID,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
	}
	return &sessionVisitorState{visitor: &visitor}, nil
}

func loadOrCreateSessionForFact(tx *gorm.DB, sourceID uint, visitorHash, strategy string, fact *model.NginxFactAccessLog, timeout time.Duration, now time.Time) (*model.NginxSession, bool, error) {
	var session model.NginxSession
	err := tx.Where("source_id = ? AND visitor_key_hash = ? AND last_seen_at >= ? AND started_at <= ?", sourceID, visitorHash, fact.Timestamp.Add(-timeout), fact.Timestamp).
		Order("last_seen_at DESC, id DESC").
		First(&session).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return nil, false, err
	}
	if err == nil {
		return &session, true, nil
	}

	seed := fact.LineOffset
	if seed <= 0 {
		seed = int64(fact.ID)
	}
	session = model.NginxSession{
		SourceID:       sourceID,
		SessionKey:     buildSessionKey(sourceID, visitorHash, fact.Timestamp, seed),
		VisitorKeyHash: visitorHash,
		VisitorKeyType: strategy,
		StartedAt:      fact.Timestamp,
		LastSeenAt:     fact.Timestamp,
		Status:         "active",
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	return &session, false, nil
}

func buildSessionKey(sourceID uint, visitorHash string, startedAt time.Time, seed int64) string {
	if len(visitorHash) > 16 {
		visitorHash = visitorHash[:16]
	}
	if seed < 0 {
		seed = -seed
	}
	return fmt.Sprintf("sess_%d_%s_%d_%d", sourceID, visitorHash, startedAt.Unix(), seed)
}

func updateSessionWithFact(session *model.NginxSession, fact *model.NginxFactAccessLog, now time.Time) {
	isPV := includeFactInPV(fact)
	if session.EntryURLID == 0 || (isPV && session.PageViewCount == 0) {
		session.EntryURLID = fact.URLID
	}
	session.ExitURLID = fact.URLID
	if session.RefererID == 0 {
		session.RefererID = fact.RefererID
	}
	if session.IPID == 0 {
		session.IPID = fact.IPID
	}
	if session.UAID == 0 {
		session.UAID = fact.UAID
	}
	if session.FirstFactID == 0 && fact.ID > 0 {
		session.FirstFactID = fact.ID
	}
	if fact.ID > 0 {
		session.LastFactID = fact.ID
	}
	if fact.Timestamp.Before(session.StartedAt) {
		session.StartedAt = fact.Timestamp
	}
	if fact.Timestamp.After(session.LastSeenAt) {
		session.LastSeenAt = fact.Timestamp
	}
	session.RequestCount++
	if isPV {
		session.PageViewCount++
	}
	session.DurationSeconds = int64(session.LastSeenAt.Sub(session.StartedAt).Seconds())
	if session.DurationSeconds < 0 {
		session.DurationSeconds = 0
	}
	session.IsBounce = session.PageViewCount == 1
	session.IsBot = session.IsBot || fact.IsBot
	session.UpdatedAt = now
}

func updateVisitorWithFact(visitor *model.NginxVisitor, session *model.NginxSession, fact *model.NginxFactAccessLog, now time.Time) {
	isPV := includeFactInPV(fact)
	if fact.Timestamp.Before(visitor.FirstSeenAt) {
		visitor.FirstSeenAt = fact.Timestamp
		visitor.FirstIPID = fact.IPID
		visitor.FirstUAID = fact.UAID
	}
	if fact.Timestamp.After(visitor.LastSeenAt) || visitor.LastSeenAt.IsZero() {
		visitor.LastSeenAt = fact.Timestamp
		visitor.LastIPID = fact.IPID
		visitor.LastUAID = fact.UAID
	}
	if visitor.FirstIPID == 0 {
		visitor.FirstIPID = fact.IPID
	}
	if visitor.FirstUAID == 0 {
		visitor.FirstUAID = fact.UAID
	}
	visitor.LastIPID = fact.IPID
	visitor.LastUAID = fact.UAID
	visitor.RequestCount++
	if isPV {
		visitor.PageViewCount++
	}
	visitor.IsBot = visitor.IsBot || fact.IsBot
	visitor.LastSessionKey = session.SessionKey
	lastSessionAt := session.LastSeenAt
	visitor.LastSessionAt = &lastSessionAt
	visitor.UpdatedAt = now
}

func (h *Handler) loadFactInputsForSessionRebuild(tx *gorm.DB, sourceID uint, start, end time.Time) ([]sessionFactInput, error) {
	var facts []model.NginxFactAccessLog
	if err := tx.Where("source_id = ? AND timestamp >= ? AND timestamp < ?", sourceID, start, end).
		Order("timestamp ASC, id ASC").
		Find(&facts).Error; err != nil {
		return nil, err
	}
	if len(facts) == 0 {
		return []sessionFactInput{}, nil
	}

	ipIDs := make([]uint64, 0)
	uaIDs := make([]uint64, 0)
	seenIP := make(map[uint64]bool)
	seenUA := make(map[uint64]bool)
	for _, fact := range facts {
		if fact.IPID > 0 && !seenIP[fact.IPID] {
			ipIDs = append(ipIDs, fact.IPID)
			seenIP[fact.IPID] = true
		}
		if fact.UAID > 0 && !seenUA[fact.UAID] {
			uaIDs = append(uaIDs, fact.UAID)
			seenUA[fact.UAID] = true
		}
	}

	ipMap := make(map[uint64]string)
	if len(ipIDs) > 0 {
		var ips []model.NginxDimIP
		if err := tx.Where("id IN ?", ipIDs).Find(&ips).Error; err != nil {
			return nil, err
		}
		for _, ip := range ips {
			ipMap[ip.ID] = ip.IPAddress
		}
	}

	uaMap := make(map[uint64]string)
	if len(uaIDs) > 0 {
		var uas []model.NginxDimUserAgent
		if err := tx.Where("id IN ?", uaIDs).Find(&uas).Error; err != nil {
			return nil, err
		}
		for _, ua := range uas {
			uaMap[ua.ID] = ua.UserAgent
		}
	}

	inputs := make([]sessionFactInput, 0, len(facts))
	for i := range facts {
		inputs = append(inputs, sessionFactInput{
			Fact:       &facts[i],
			RemoteAddr: ipMap[facts[i].IPID],
			UserAgent:  uaMap[facts[i].UAID],
		})
	}
	return inputs, nil
}

func (h *Handler) recalculateVisitorsForSource(tx *gorm.DB, sourceID uint) (int64, error) {
	var sessions []model.NginxSession
	if err := tx.Where("source_id = ?", sourceID).Order("visitor_key_hash ASC, started_at ASC, id ASC").Find(&sessions).Error; err != nil {
		return 0, err
	}
	if err := tx.Where("source_id = ?", sourceID).Delete(&model.NginxVisitor{}).Error; err != nil {
		return 0, err
	}
	if len(sessions) == 0 {
		return 0, nil
	}

	now := time.Now()
	visitors := make(map[string]*model.NginxVisitor)
	for _, session := range sessions {
		visitor := visitors[session.VisitorKeyHash]
		if visitor == nil {
			visitor = &model.NginxVisitor{
				SourceID:       sourceID,
				VisitorKeyHash: session.VisitorKeyHash,
				VisitorKeyType: session.VisitorKeyType,
				FirstSeenAt:    session.StartedAt,
				LastSeenAt:     session.LastSeenAt,
				FirstIPID:      session.IPID,
				LastIPID:       session.IPID,
				FirstUAID:      session.UAID,
				LastUAID:       session.UAID,
				CreatedAt:      now,
				UpdatedAt:      now,
			}
			visitors[session.VisitorKeyHash] = visitor
		}
		if session.StartedAt.Before(visitor.FirstSeenAt) {
			visitor.FirstSeenAt = session.StartedAt
			visitor.FirstIPID = session.IPID
			visitor.FirstUAID = session.UAID
		}
		if session.LastSeenAt.After(visitor.LastSeenAt) {
			visitor.LastSeenAt = session.LastSeenAt
			visitor.LastIPID = session.IPID
			visitor.LastUAID = session.UAID
		}
		visitor.SessionCount++
		visitor.RequestCount += session.RequestCount
		visitor.PageViewCount += session.PageViewCount
		visitor.IsBot = visitor.IsBot || session.IsBot
		visitor.LastSessionKey = session.SessionKey
		lastSessionAt := session.LastSeenAt
		visitor.LastSessionAt = &lastSessionAt
		visitor.UpdatedAt = now
	}

	rows := make([]model.NginxVisitor, 0, len(visitors))
	for _, visitor := range visitors {
		rows = append(rows, *visitor)
	}
	if err := tx.CreateInBatches(rows, 500).Error; err != nil {
		return 0, err
	}
	return int64(len(rows)), nil
}

type sessionRebuildRequest struct {
	SourceID  uint   `json:"sourceId"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
	StartTime string `json:"startTime"`
	EndTime   string `json:"endTime"`
	DryRun    bool   `json:"dryRun"`
}

func parseSessionRange(req sessionRebuildRequest) (time.Time, time.Time, error) {
	if req.StartTime != "" || req.EndTime != "" {
		if req.StartTime == "" || req.EndTime == "" {
			return time.Time{}, time.Time{}, fmt.Errorf("startTime 和 endTime 必须同时提供")
		}
		start, err := time.ParseInLocation("2006-01-02 15:04:05", req.StartTime, time.Local)
		if err != nil {
			start, err = time.Parse(time.RFC3339, req.StartTime)
			if err != nil {
				return time.Time{}, time.Time{}, fmt.Errorf("startTime 格式错误")
			}
		}
		end, err := time.ParseInLocation("2006-01-02 15:04:05", req.EndTime, time.Local)
		if err != nil {
			end, err = time.Parse(time.RFC3339, req.EndTime)
			if err != nil {
				return time.Time{}, time.Time{}, fmt.Errorf("endTime 格式错误")
			}
		}
		if !end.After(start) {
			return time.Time{}, time.Time{}, fmt.Errorf("endTime 必须晚于 startTime")
		}
		return start, end, nil
	}

	now := time.Now().Local()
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
		return time.Time{}, time.Time{}, fmt.Errorf("startDate 格式错误")
	}
	end, err := time.ParseInLocation("2006-01-02", endDate, time.Local)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("endDate 格式错误")
	}
	end = end.Add(24 * time.Hour)
	if !end.After(start) {
		return time.Time{}, time.Time{}, fmt.Errorf("结束日期必须晚于开始日期")
	}
	return start, end, nil
}

func parseQueryTimeRange(c *gin.Context) (time.Time, time.Time, error) {
	req := sessionRebuildRequest{
		StartDate: c.Query("startDate"),
		EndDate:   c.Query("endDate"),
		StartTime: c.Query("startTime"),
		EndTime:   c.Query("endTime"),
	}
	return parseSessionRange(req)
}

func (h *Handler) GetSessionSummary(c *gin.Context) {
	sourceID, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	if sourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}
	start, end, err := parseQueryTimeRange(c)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	summary, err := h.repo.GetSessionSummary(uint(sourceID), start, end)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取会话摘要失败: "+err.Error())
		return
	}
	response.Success(c, summary)
}

func (h *Handler) ListSessions(c *gin.Context) {
	sourceID64, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	var startPtr, endPtr *time.Time
	if c.Query("startTime") != "" || c.Query("startDate") != "" {
		start, end, err := parseQueryTimeRange(c)
		if err != nil {
			response.ErrorCode(c, http.StatusBadRequest, err.Error())
			return
		}
		startPtr = &start
		endPtr = &end
	}
	var isBounce, isBot *bool
	if value := c.Query("isBounce"); value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			response.ErrorCode(c, http.StatusBadRequest, "isBounce 参数错误")
			return
		}
		isBounce = &parsed
	}
	if value := c.Query("isBot"); value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			response.ErrorCode(c, http.StatusBadRequest, "isBot 参数错误")
			return
		}
		isBot = &parsed
	}
	items, total, err := h.repo.ListSessions(uint(sourceID64), startPtr, endPtr, page, pageSize, c.Query("visitorKeyHash"), c.Query("ip"), c.Query("entryUrl"), c.Query("exitUrl"), isBounce, isBot)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取会话列表失败: "+err.Error())
		return
	}
	if sourceID64 > 0 {
		if source, err := h.repo.GetSourceByID(uint(sourceID64)); err == nil {
			maskSessionItemsForSource(source, items)
		}
	}
	response.Success(c, gin.H{"list": items, "total": total, "page": page, "pageSize": pageSize})
}

func (h *Handler) GetSessionDetail(c *gin.Context) {
	item, err := h.repo.GetSessionDetail(c.Param("id"))
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取会话详情失败: "+err.Error())
		return
	}
	if item == nil {
		response.ErrorCode(c, http.StatusNotFound, "会话不存在")
		return
	}
	if source, err := h.repo.GetSourceByID(item.SourceID); err == nil {
		items := []model.NginxSessionListItem{*item}
		maskSessionItemsForSource(source, items)
		*item = items[0]
	}
	response.Success(c, item)
}

func (h *Handler) GetSessionPath(c *gin.Context) {
	item, err := h.repo.GetSessionDetail(c.Param("id"))
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取会话详情失败: "+err.Error())
		return
	}
	if item == nil {
		response.ErrorCode(c, http.StatusNotFound, "会话不存在")
		return
	}
	path, err := h.repo.GetSessionPath(item.SourceID, item.SessionKey)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取会话路径失败: "+err.Error())
		return
	}
	if source, err := h.repo.GetSourceByID(item.SourceID); err == nil {
		maskSessionPathForSource(source, path)
	}
	response.Success(c, path)
}

func (h *Handler) RebuildSessions(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermAggregationRun) {
		return
	}
	var req sessionRebuildRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	if req.SourceID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "请指定数据源ID")
		return
	}
	source, err := h.repo.GetSourceByID(req.SourceID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}
	if !h.requireSourceAccess(c, source) {
		return
	}

	start, end, err := parseSessionRange(req)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	timeoutMinutes := sessionTimeoutMinutes(source)
	scanStart := start.Add(-time.Duration(timeoutMinutes) * time.Minute)

	var factRows int64
	if err := h.db.Model(&model.NginxFactAccessLog{}).
		Where("source_id = ? AND timestamp >= ? AND timestamp < ?", source.ID, scanStart, end).
		Count(&factRows).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "统计待重算日志失败: "+err.Error())
		return
	}
	if req.DryRun {
		response.Success(c, gin.H{
			"dryRun":         true,
			"sourceId":       source.ID,
			"startTime":      start,
			"endTime":        end,
			"scanStartTime":  scanStart,
			"timeoutMinutes": timeoutMinutes,
			"factRows":       factRows,
		})
		return
	}

	job := model.NginxSessionRebuildJob{
		SourceID:       source.ID,
		Status:         sessionRebuildStatusRunning,
		StartTime:      start,
		EndTime:        end,
		ScanStartTime:  scanStart,
		TimeoutMinutes: timeoutMinutes,
		FactRows:       factRows,
		StartedAt:      time.Now(),
	}
	if err := h.db.Create(&job).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "创建会话重算任务失败: "+err.Error())
		return
	}

	err = h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("source_id = ? AND started_at >= ? AND started_at < ?", source.ID, scanStart, end).
			Delete(&model.NginxSession{}).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.NginxFactAccessLog{}).
			Where("source_id = ? AND timestamp >= ? AND timestamp < ?", source.ID, scanStart, end).
			Updates(map[string]interface{}{
				"session_id":       "",
				"visitor_key_hash": "",
				"visitor_key_type": "",
				"session_seq":      0,
			}).Error; err != nil {
			return err
		}

		inputs, err := h.loadFactInputsForSessionRebuild(tx, source.ID, scanStart, end)
		if err != nil {
			return err
		}
		buildResult, err := h.sessionizeFacts(tx, source, inputs)
		if err != nil {
			return err
		}
		var updatedFacts int64
		for _, input := range inputs {
			if input.Fact == nil || input.Fact.SessionID == "" {
				continue
			}
			res := tx.Model(&model.NginxFactAccessLog{}).
				Where("id = ?", input.Fact.ID).
				Updates(map[string]interface{}{
					"session_id":       input.Fact.SessionID,
					"visitor_key_hash": input.Fact.VisitorKeyHash,
					"visitor_key_type": input.Fact.VisitorKeyType,
					"session_seq":      input.Fact.SessionSeq,
				})
			if res.Error != nil {
				return res.Error
			}
			updatedFacts += res.RowsAffected
		}
		visitorRows, err := h.recalculateVisitorsForSource(tx, source.ID)
		if err != nil {
			return err
		}
		job.UpdatedFactRows = updatedFacts
		job.SessionRows = buildResult.sessionRows
		job.VisitorRows = visitorRows
		return nil
	})

	finishedAt := time.Now()
	if err != nil {
		job.Status = sessionRebuildStatusFailed
		job.ErrorMessage = truncateString(err.Error(), 1000)
		job.FinishedAt = &finishedAt
		_ = h.db.Save(&job).Error
		response.ErrorCode(c, http.StatusInternalServerError, "会话重算失败: "+err.Error())
		return
	}
	job.Status = sessionRebuildStatusSuccess
	job.FinishedAt = &finishedAt
	if err := h.db.Save(&job).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "保存会话重算任务失败: "+err.Error())
		return
	}
	response.Success(c, gin.H{"dryRun": false, "job": job})
}

func (h *Handler) executeSessionRebuild(source *model.NginxSource, start, end time.Time) (*model.NginxSessionRebuildJob, error) {
	if source == nil {
		return nil, fmt.Errorf("数据源不存在")
	}
	timeoutMinutes := sessionTimeoutMinutes(source)
	scanStart := start.Add(-time.Duration(timeoutMinutes) * time.Minute)

	var factRows int64
	if err := h.db.Model(&model.NginxFactAccessLog{}).
		Where("source_id = ? AND timestamp >= ? AND timestamp < ?", source.ID, scanStart, end).
		Count(&factRows).Error; err != nil {
		return nil, fmt.Errorf("统计待重算日志失败: %w", err)
	}

	job := &model.NginxSessionRebuildJob{
		SourceID:       source.ID,
		Status:         sessionRebuildStatusRunning,
		StartTime:      start,
		EndTime:        end,
		ScanStartTime:  scanStart,
		TimeoutMinutes: timeoutMinutes,
		FactRows:       factRows,
		StartedAt:      time.Now(),
	}
	if err := h.db.Create(job).Error; err != nil {
		return nil, fmt.Errorf("创建会话重算任务失败: %w", err)
	}

	err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("source_id = ? AND started_at >= ? AND started_at < ?", source.ID, scanStart, end).
			Delete(&model.NginxSession{}).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.NginxFactAccessLog{}).
			Where("source_id = ? AND timestamp >= ? AND timestamp < ?", source.ID, scanStart, end).
			Updates(map[string]interface{}{
				"session_id":       "",
				"visitor_key_hash": "",
				"visitor_key_type": "",
				"session_seq":      0,
			}).Error; err != nil {
			return err
		}

		inputs, err := h.loadFactInputsForSessionRebuild(tx, source.ID, scanStart, end)
		if err != nil {
			return err
		}
		buildResult, err := h.sessionizeFacts(tx, source, inputs)
		if err != nil {
			return err
		}
		var updatedFacts int64
		for _, input := range inputs {
			if input.Fact == nil || input.Fact.SessionID == "" {
				continue
			}
			res := tx.Model(&model.NginxFactAccessLog{}).
				Where("id = ?", input.Fact.ID).
				Updates(map[string]interface{}{
					"session_id":       input.Fact.SessionID,
					"visitor_key_hash": input.Fact.VisitorKeyHash,
					"visitor_key_type": input.Fact.VisitorKeyType,
					"session_seq":      input.Fact.SessionSeq,
				})
			if res.Error != nil {
				return res.Error
			}
			updatedFacts += res.RowsAffected
		}
		visitorRows, err := h.recalculateVisitorsForSource(tx, source.ID)
		if err != nil {
			return err
		}
		job.UpdatedFactRows = updatedFacts
		job.SessionRows = buildResult.sessionRows
		job.VisitorRows = visitorRows
		return nil
	})

	finishedAt := time.Now()
	if err != nil {
		job.Status = sessionRebuildStatusFailed
		job.ErrorMessage = truncateString(err.Error(), 1000)
		job.FinishedAt = &finishedAt
		_ = h.db.Save(job).Error
		return job, err
	}
	job.Status = sessionRebuildStatusSuccess
	job.FinishedAt = &finishedAt
	if err := h.db.Save(job).Error; err != nil {
		return job, fmt.Errorf("保存会话重算任务失败: %w", err)
	}
	return job, nil
}

func (h *Handler) ListSessionRebuildJobs(c *gin.Context) {
	sourceID64, _ := strconv.ParseUint(c.Query("sourceId"), 10, 32)
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "20"))
	jobs, total, err := h.repo.ListSessionRebuildJobs(uint(sourceID64), c.Query("status"), page, pageSize)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取会话重算任务失败: "+err.Error())
		return
	}
	response.Success(c, gin.H{"list": jobs, "total": total, "page": page, "pageSize": pageSize})
}

func (h *Handler) GetSessionRebuildJob(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	if id == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "任务ID错误")
		return
	}
	var job model.NginxSessionRebuildJob
	if err := h.db.First(&job, id).Error; err != nil {
		response.ErrorCode(c, http.StatusNotFound, "任务不存在")
		return
	}
	response.Success(c, job)
}
