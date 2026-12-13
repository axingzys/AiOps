package server

import (
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const collectTriggerSemanticBackfill = "semantic_backfill"

type semanticBackfillRequest struct {
	SourceID           uint   `json:"sourceId"`
	StartDate          string `json:"startDate"`
	EndDate            string `json:"endDate"`
	StartTime          string `json:"startTime"`
	EndTime            string `json:"endTime"`
	DryRun             bool   `json:"dryRun"`
	RebuildAggregation bool   `json:"rebuildAggregation"`
	RebuildSessions    bool   `json:"rebuildSessions"`
}

type semanticBackfillPlan struct {
	sourceID  uint
	startTime time.Time
	endTime   time.Time
}

type semanticBackfillResult struct {
	SourceID                  uint      `json:"sourceId"`
	StartTime                 time.Time `json:"startTime"`
	EndTime                   time.Time `json:"endTime"`
	FactRows                  int64     `json:"factRows"`
	ChangedRows               int64     `json:"changedRows"`
	IncludePVRows             int64     `json:"includePvRows"`
	IncludeSessionRows        int64     `json:"includeSessionRows"`
	IncludeSecurityRows       int64     `json:"includeSecurityRows"`
	IncludeErrorRows          int64     `json:"includeErrorRows"`
	SecurityEventRows         int64     `json:"securityEventRows"`
	SessionRebuildRecommended bool      `json:"sessionRebuildRecommended"`
	SessionRebuildRun         bool      `json:"sessionRebuildRun"`
	SessionRebuildJobID       uint64    `json:"sessionRebuildJobId,omitempty"`
	SessionRebuildError       string    `json:"sessionRebuildError,omitempty"`
	AggregationRun            bool      `json:"aggregationRun"`
	AggregationError          string    `json:"aggregationError,omitempty"`
}

type semanticFactRow struct {
	ID                     uint64
	SourceID               uint
	Timestamp              time.Time
	FilePath               string
	FileInode              uint64
	LineOffset             int64
	LineHash               string
	RawHash                string
	OriginalRemoteAddr     string
	RealIPSource           string
	IPID                   uint64
	URLID                  uint64
	RefererID              uint64
	UAID                   uint64
	Method                 string
	Protocol               string
	Status                 int
	BodyBytesSent          int64
	RequestTime            float64
	UpstreamTime           float64
	IngressName            string
	ServiceName            string
	PodName                string
	IsPV                   bool
	RequestType            string
	IsStaticAsset          bool
	IsAPIRequest           bool
	IsHealthCheck          bool
	IsBot                  bool
	BotName                string
	IncludeInPV            bool
	IncludeInSession       bool
	IncludeInSecurityStats bool
	IncludeInErrorStats    bool
	SecurityEventType      string
	URI                    string
	HTTPUserAgent          string
	RemoteAddr             string
}

type semanticFactUpdate struct {
	includeInPV            bool
	includeInSession       bool
	includeInSecurityStats bool
	includeInErrorStats    bool
	securityEventType      string
	changed                bool
}

// BackfillFactSemantics recalculates fact include flags and security event type for historical facts.
func (h *Handler) BackfillFactSemantics(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermParserManage) {
		return
	}
	var req semanticBackfillRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	plan, err := h.buildSemanticBackfillPlan(req)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	source, err := h.repo.GetSourceByID(plan.sourceID)
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}
	if req.DryRun {
		result, err := h.inspectSemanticBackfill(plan)
		if err != nil {
			response.ErrorCode(c, http.StatusInternalServerError, "口径回填预检查失败: "+err.Error())
			return
		}
		response.Success(c, gin.H{"dryRun": true, "result": result})
		return
	}

	batch, result, err := h.executeSemanticBackfill(plan)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "口径回填失败: "+err.Error())
		return
	}
	if req.RebuildSessions && result.FactRows > 0 {
		job, sessionErr := h.executeSessionRebuild(source, plan.startTime, plan.endTime)
		result.SessionRebuildRun = sessionErr == nil
		if job != nil {
			result.SessionRebuildJobID = job.ID
		}
		if sessionErr != nil {
			result.SessionRebuildError = sessionErr.Error()
		}
	}
	if req.RebuildAggregation && result.FactRows > 0 {
		_, _, aggErr := h.executeAggregationRebuild(aggregationRebuildPlan{
			sourceID:  plan.sourceID,
			startTime: plan.startTime,
			endTime:   plan.endTime,
		})
		result.AggregationRun = aggErr == nil
		if aggErr != nil {
			result.AggregationError = aggErr.Error()
		}
	}
	response.Success(c, gin.H{
		"dryRun": false,
		"task":   collectTaskPayload(*batch, source.Name),
		"result": result,
	})
}

func (h *Handler) buildSemanticBackfillPlan(req semanticBackfillRequest) (semanticBackfillPlan, error) {
	if req.SourceID == 0 {
		return semanticBackfillPlan{}, fmt.Errorf("请指定数据源")
	}
	start, end, err := parseAggregationRange(aggregationRebuildRequest{
		SourceID:  req.SourceID,
		StartDate: req.StartDate,
		EndDate:   req.EndDate,
		StartTime: req.StartTime,
		EndTime:   req.EndTime,
	})
	if err != nil {
		return semanticBackfillPlan{}, err
	}
	if !end.After(start) {
		return semanticBackfillPlan{}, fmt.Errorf("结束时间必须晚于开始时间")
	}
	if end.Sub(start) > 366*24*time.Hour {
		return semanticBackfillPlan{}, fmt.Errorf("单次口径回填范围不能超过 366 天")
	}
	return semanticBackfillPlan{sourceID: req.SourceID, startTime: start, endTime: end}, nil
}

func (h *Handler) inspectSemanticBackfill(plan semanticBackfillPlan) (*semanticBackfillResult, error) {
	result := &semanticBackfillResult{
		SourceID:  plan.sourceID,
		StartTime: plan.startTime,
		EndTime:   plan.endTime,
	}
	return result, h.scanSemanticFacts(h.db, plan, result, false)
}

func (h *Handler) executeSemanticBackfill(plan semanticBackfillPlan) (*model.NginxCollectBatch, *semanticBackfillResult, error) {
	startedAt := time.Now()
	batch := &model.NginxCollectBatch{
		SourceID:    plan.sourceID,
		TriggerType: collectTriggerSemanticBackfill,
		Status:      collectBatchStatusRunning,
		FilePath:    "fact-semantic-backfill",
		StartedAt:   startedAt,
	}
	result := &semanticBackfillResult{
		SourceID:  plan.sourceID,
		StartTime: plan.startTime,
		EndTime:   plan.endTime,
	}
	err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(batch).Error; err != nil {
			return err
		}
		if err := h.scanSemanticFacts(tx, plan, result, true); err != nil {
			return err
		}
		now := time.Now()
		batch.Status = collectBatchStatusSuccess
		batch.LineTotal = result.FactRows
		batch.LineParsed = result.FactRows
		batch.LineInserted = result.ChangedRows
		batch.FinishedAt = &now
		return tx.Save(batch).Error
	})
	if err != nil {
		return nil, nil, err
	}
	return batch, result, nil
}

func (h *Handler) scanSemanticFacts(tx *gorm.DB, plan semanticBackfillPlan, result *semanticBackfillResult, apply bool) error {
	var rows []semanticFactRow
	query := tx.Table("nginx_fact_access_logs AS f").
		Select(`f.id,
			f.source_id,
			f.timestamp,
			f.file_path,
			f.file_inode,
			f.line_offset,
			f.line_hash,
			f.raw_hash,
			f.original_remote_addr,
			f.real_ip_source,
			f.ip_id,
			f.url_id,
			f.referer_id,
			f.ua_id,
			f.method,
			f.protocol,
			f.status,
			f.body_bytes_sent,
			f.request_time,
			f.upstream_time,
			f.ingress_name,
			f.service_name,
			f.pod_name,
			f.is_pv,
			f.request_type,
			f.is_static_asset,
			f.is_api_request,
			f.is_health_check,
			f.is_bot,
			f.bot_name,
			f.include_in_pv,
			f.include_in_session,
			f.include_in_security_stats,
			f.include_in_error_stats,
			COALESCE(f.security_event_type, '') AS security_event_type,
			COALESCE(u.url_path, '') AS uri,
			COALESCE(ua.user_agent, '') AS http_user_agent,
			COALESCE(i.ip_address, '') AS remote_addr`).
		Joins("LEFT JOIN nginx_dim_url AS u ON u.id = f.url_id").
		Joins("LEFT JOIN nginx_dim_user_agent AS ua ON ua.id = f.ua_id").
		Joins("LEFT JOIN nginx_dim_ip AS i ON i.id = f.ip_id").
		Where("f.source_id = ? AND f.timestamp >= ? AND f.timestamp < ?", plan.sourceID, plan.startTime, plan.endTime).
		Order("f.id ASC")

	err := query.FindInBatches(&rows, 1000, func(batchTx *gorm.DB, batch int) error {
		for _, row := range rows {
			result.FactRows++
			update := evaluateSemanticFact(row)
			if update.includeInPV {
				result.IncludePVRows++
			}
			if update.includeInSession {
				result.IncludeSessionRows++
			}
			if update.includeInSecurityStats {
				result.IncludeSecurityRows++
			}
			if update.includeInErrorStats {
				result.IncludeErrorRows++
			}
			if update.securityEventType != "" {
				result.SecurityEventRows++
			}
			if !update.changed {
				if apply && update.securityEventType != "" {
					event := securityEventFromSemanticRow(row, update.securityEventType)
					if err := batchTx.Clauses(clause.OnConflict{DoNothing: true}).Create(&event).Error; err != nil {
						return err
					}
				}
				continue
			}
			result.ChangedRows++
			if !apply {
				continue
			}
			if err := batchTx.Model(&model.NginxFactAccessLog{}).
				Where("id = ?", row.ID).
				Updates(map[string]interface{}{
					"include_in_pv":             update.includeInPV,
					"include_in_session":        update.includeInSession,
					"include_in_security_stats": update.includeInSecurityStats,
					"include_in_error_stats":    update.includeInErrorStats,
					"security_event_type":       update.securityEventType,
				}).Error; err != nil {
				return err
			}
			if update.securityEventType != "" {
				event := securityEventFromSemanticRow(row, update.securityEventType)
				if err := batchTx.Clauses(clause.OnConflict{DoNothing: true}).Create(&event).Error; err != nil {
					return err
				}
			}
		}
		return nil
	}).Error
	result.SessionRebuildRecommended = result.ChangedRows > 0 && result.IncludeSessionRows > 0
	return err
}

func securityEventFromSemanticRow(row semanticFactRow, eventType string) model.NginxSecurityEvent {
	return model.NginxSecurityEvent{
		SourceID:       row.SourceID,
		FactID:         row.ID,
		CollectBatchID: 0,
		EventType:      truncateString(eventType, 50),
		Severity:       securityEventSeverity(eventType, row.Status),
		ClientIP:       truncateString(row.RemoteAddr, 50),
		Method:         truncateString(row.Method, 20),
		URI:            truncateString(row.URI, 1000),
		Status:         row.Status,
		UserAgent:      truncateString(row.HTTPUserAgent, 500),
		Reason:         truncateString(securityEventReason(eventType), 500),
		DetectedAt:     row.Timestamp,
		CreatedAt:      time.Now(),
	}
}

func evaluateSemanticFact(row semanticFactRow) semanticFactUpdate {
	fact := model.NginxFactAccessLog{
		ID:                     row.ID,
		SourceID:               row.SourceID,
		Timestamp:              row.Timestamp,
		FilePath:               row.FilePath,
		FileInode:              row.FileInode,
		LineOffset:             row.LineOffset,
		LineHash:               row.LineHash,
		RawHash:                row.RawHash,
		OriginalRemoteAddr:     row.OriginalRemoteAddr,
		RealIPSource:           row.RealIPSource,
		IPID:                   row.IPID,
		URLID:                  row.URLID,
		RefererID:              row.RefererID,
		UAID:                   row.UAID,
		Method:                 row.Method,
		Protocol:               row.Protocol,
		Status:                 row.Status,
		BodyBytesSent:          row.BodyBytesSent,
		RequestTime:            row.RequestTime,
		UpstreamTime:           row.UpstreamTime,
		IngressName:            row.IngressName,
		ServiceName:            row.ServiceName,
		PodName:                row.PodName,
		IsPV:                   row.IsPV,
		RequestType:            row.RequestType,
		IsStaticAsset:          row.IsStaticAsset,
		IsAPIRequest:           row.IsAPIRequest,
		IsHealthCheck:          row.IsHealthCheck,
		IsBot:                  row.IsBot,
		BotName:                row.BotName,
		IncludeInPV:            false,
		IncludeInSession:       false,
		IncludeInSecurityStats: false,
		IncludeInErrorStats:    false,
		SecurityEventType:      "",
	}
	accessLog := model.NginxAccessLog{
		SourceID:      row.SourceID,
		Timestamp:     row.Timestamp,
		Method:        row.Method,
		URI:           row.URI,
		Protocol:      row.Protocol,
		Status:        row.Status,
		BodyBytesSent: row.BodyBytesSent,
		HTTPUserAgent: row.HTTPUserAgent,
		RequestTime:   row.RequestTime,
		UpstreamTime:  row.UpstreamTime,
		RequestType:   row.RequestType,
		IsStaticAsset: row.IsStaticAsset,
		IsAPIRequest:  row.IsAPIRequest,
		IsHealthCheck: row.IsHealthCheck,
		IsBot:         row.IsBot,
		BotName:       row.BotName,
	}
	fact.SecurityEventType = securityEventTypeForAccessLog(accessLog)
	update := semanticFactUpdate{
		includeInPV:            includeFactInPV(&fact),
		includeInSession:       includeFactInSession(&fact),
		includeInSecurityStats: includeFactInSecurityStats(&fact),
		includeInErrorStats:    includeFactInErrorStats(&fact),
		securityEventType:      fact.SecurityEventType,
	}
	update.changed = row.IncludeInPV != update.includeInPV ||
		row.IncludeInSession != update.includeInSession ||
		row.IncludeInSecurityStats != update.includeInSecurityStats ||
		row.IncludeInErrorStats != update.includeInErrorStats ||
		row.SecurityEventType != update.securityEventType
	return update
}
