package service

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
)

type AvailabilityStats struct {
	Uptime          *float64 `json:"uptime"`
	OnlineSeconds   float64  `json:"onlineSeconds"`
	OfflineSeconds  float64  `json:"offlineSeconds"`
	ObservedSeconds float64  `json:"observedSeconds"`
	AverageResponse *float64 `json:"averageResponse"`
	Alerts          int64    `json:"alerts"`
}
type AvailabilityBucket struct {
	Start        time.Time `json:"start"`
	End          time.Time `json:"end"`
	Status       string    `json:"status"`
	ResponseTime *float64  `json:"responseTime"`
}
type AvailabilityItem struct {
	model.AvailabilityMonitor
	Location            string               `json:"location"`
	SuppressedBy        []string             `json:"suppressedBy"`
	PushTokenConfigured bool                 `json:"pushTokenConfigured"`
	RequestConfigured   bool                 `json:"requestConfigured"`
	CanEdit             bool                 `json:"canEdit"`
	Stats               AvailabilityStats    `json:"stats"`
	Bars                []AvailabilityBucket `json:"bars"`
}
type AvailabilityDetail struct {
	Monitor       AvailabilityItem             `json:"monitor"`
	Start         time.Time                    `json:"start"`
	End           time.Time                    `json:"end"`
	Stats         AvailabilityStats            `json:"stats"`
	Trend         []AvailabilityBucket         `json:"trend"`
	Incidents     []model.AvailabilityIncident `json:"incidents"`
	Events        []model.AvailabilityEvent    `json:"events"`
	Checks        []model.AvailabilityCheck    `json:"checks"`
	CheckTotal    int64                        `json:"checkTotal"`
	IncidentTotal int64                        `json:"incidentTotal"`
}

func (s *AvailabilityService) List(ctx context.Context, actor AvailabilityActor) ([]AvailabilityItem, error) {
	monitors := []model.AvailabilityMonitor{}
	if err := availabilityScope(s.db.WithContext(ctx), actor).Order("group_id,name,id").Limit(500).Find(&monitors).Error; err != nil {
		return nil, err
	}
	out := make([]AvailabilityItem, 0, len(monitors))
	end := availabilityNow()
	start := end.Add(-24 * time.Hour)
	for _, m := range monitors {
		item, err := s.item(ctx, actor, m, start, end, 48)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, nil
}
func (s *AvailabilityService) item(ctx context.Context, actor AvailabilityActor, m model.AvailabilityMonitor, start, end time.Time, buckets int) (AvailabilityItem, error) {
	checks, err := s.checksBetween(ctx, m.ID, start, end)
	if err != nil {
		return AvailabilityItem{}, err
	}
	stats, trend := availabilitySummarize(checks, start, end, buckets)
	if err := s.db.WithContext(ctx).Model(&model.AvailabilityIncident{}).Where("monitor_id = ? AND started_at < ? AND (ended_at IS NULL OR ended_at > ?)", m.ID, end, start).Count(&stats.Alerts).Error; err != nil {
		return AvailabilityItem{}, err
	}
	location := s.availabilityLocation(ctx, m)
	blocked, err := s.suppressed(ctx, s.db, &m, end)
	if err != nil {
		return AvailabilityItem{}, err
	}
	m.Status = AvailabilityDisplayStatus(&m, end)
	return AvailabilityItem{Location: location, SuppressedBy: blocked, PushTokenConfigured: m.PushTokenHash != nil, AvailabilityMonitor: m, RequestConfigured: m.RequestCiphertext != "", CanEdit: actor.Admin || m.OwnerID == actor.UserID, Stats: stats, Bars: trend}, nil
}

func (s *AvailabilityService) availabilityLocation(ctx context.Context, m model.AvailabilityMonitor) string {
	location := "OpsHub 服务端"
	if m.Type == "manual" {
		location = "人工设置"
	} else if m.Type == "group" {
		location = "服务聚合"
	} else if m.Type == "push" {
		location = "主动上报"
	} else if m.ProbeNodeID != 0 {
		var node model.AvailabilityProbeNode
		if s.db.WithContext(ctx).First(&node, m.ProbeNodeID).Error == nil {
			location = node.Name
			if node.Location != "" {
				location += " · " + node.Location
			}
		} else {
			location = "节点已删除"
		}
	}
	return location
}
func (s *AvailabilityService) checksBetween(ctx context.Context, id uint, start, end time.Time) ([]model.AvailabilityCheck, error) {
	out := []model.AvailabilityCheck{}
	err := s.db.WithContext(ctx).Where("monitor_id = ? AND checked_at < ? AND valid_until > ?", id, end, start).Order("checked_at,id").Find(&out).Error
	return out, err
}
func availabilitySummarize(checks []model.AvailabilityCheck, start, end time.Time, count int) (AvailabilityStats, []AvailabilityBucket) {
	stats := AvailabilityStats{}
	if count < 1 {
		count = 1
	}
	width := end.Sub(start) / time.Duration(count)
	if width <= 0 {
		return stats, []AvailabilityBucket{}
	}
	buckets := make([]AvailabilityBucket, count)
	sums := make([]float64, count)
	ns := make([]int, count)
	latencySum := 0.0
	latencyCount := 0
	for i := range buckets {
		buckets[i] = AvailabilityBucket{Start: start.Add(time.Duration(i) * width), End: start.Add(time.Duration(i+1) * width), Status: "unknown"}
	}
	buckets[len(buckets)-1].End = end
	for _, c := range checks {
		from, to := c.CheckedAt, c.ValidUntil
		if from.Before(start) {
			from = start
		}
		if to.After(end) {
			to = end
		}
		if !to.After(from) {
			continue
		}
		seconds := to.Sub(from).Seconds()
		if c.Status == "normal" {
			stats.OnlineSeconds += seconds
		}
		if c.Status == "abnormal" {
			stats.OfflineSeconds += seconds
		}
		if c.ResponseTime != nil {
			latencySum += *c.ResponseTime
			latencyCount++
		}
		left := max(0, int(from.Sub(start)/width))
		right := min(count-1, int(to.Add(-time.Nanosecond).Sub(start)/width))
		for i := left; i <= right; i++ {
			if c.Status == "abnormal" {
				buckets[i].Status = "abnormal"
			} else if c.Status == "normal" && buckets[i].Status != "abnormal" {
				buckets[i].Status = "normal"
			}
			if c.ResponseTime != nil {
				sums[i] += *c.ResponseTime
				ns[i]++
			}
		}
	}
	stats.ObservedSeconds = stats.OnlineSeconds + stats.OfflineSeconds
	if stats.ObservedSeconds > 0 {
		v := math.Round(10000*stats.OnlineSeconds/stats.ObservedSeconds) / 100
		stats.Uptime = &v
	}
	if latencyCount > 0 {
		v := latencySum / float64(latencyCount)
		stats.AverageResponse = &v
	}
	for i := range buckets {
		if ns[i] > 0 {
			v := sums[i] / float64(ns[i])
			buckets[i].ResponseTime = &v
		}
	}
	return stats, buckets
}
func (s *AvailabilityService) Detail(ctx context.Context, actor AvailabilityActor, id uint, window string, page int) (*AvailabilityDetail, error) {
	m, err := s.Get(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	duration := 24 * time.Hour
	switch window {
	case "", "24h":
	case "7d":
		duration = 7 * 24 * time.Hour
	case "30d":
		duration = 30 * 24 * time.Hour
	default:
		return nil, errors.New("统计周期支持 24h、7d、30d")
	}
	end := availabilityNow()
	start := end.Add(-duration)
	item, err := s.item(ctx, actor, *m, start, end, 120)
	if err != nil {
		return nil, err
	}
	if page < 1 {
		page = 1
	}
	if page > 10000 {
		return nil, errors.New("页码超出范围")
	}
	out := &AvailabilityDetail{Monitor: item, Start: start, End: end, Stats: item.Stats, Trend: item.Bars, Incidents: []model.AvailabilityIncident{}, Events: []model.AvailabilityEvent{}, Checks: []model.AvailabilityCheck{}}
	query := s.db.WithContext(ctx).Model(&model.AvailabilityIncident{}).Where("monitor_id = ? AND started_at < ? AND (ended_at IS NULL OR ended_at > ?)", id, end, start)
	if err := query.Count(&out.IncidentTotal).Error; err != nil {
		return nil, err
	}
	if err := query.Order("started_at DESC,id DESC").Limit(100).Find(&out.Incidents).Error; err != nil {
		return nil, err
	}
	for i := range out.Incidents {
		incident := &out.Incidents[i]
		until := end
		if incident.EndedAt != nil && incident.EndedAt.Before(until) {
			until = *incident.EndedAt
		}
		incident.DurationSeconds = max(0, int64(until.Sub(incident.StartedAt).Seconds()))
	}
	if err := s.db.WithContext(ctx).Where("monitor_id = ? AND occurred_at >= ? AND occurred_at <= ?", id, start, end).Order("occurred_at DESC,id DESC").Limit(100).Find(&out.Events).Error; err != nil {
		return nil, err
	}
	checks := s.db.WithContext(ctx).Model(&model.AvailabilityCheck{}).Where("monitor_id = ? AND checked_at >= ? AND checked_at < ?", id, start, end)
	if err := checks.Count(&out.CheckTotal).Error; err != nil {
		return nil, err
	}
	if err := checks.Order("checked_at DESC,id DESC").Offset((page - 1) * 30).Limit(30).Find(&out.Checks).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// Legacy configuration is mapped once; existing records are not overwritten on
// startup. Explicit writes through the old API call SyncLegacyDomain instead.
func (s *AvailabilityService) MigrateLegacyDomains(ctx context.Context) error {
	var legacy []model.DomainMonitor
	if err := s.db.WithContext(ctx).Find(&legacy).Error; err != nil {
		return err
	}
	for _, d := range legacy {
		var n int64
		if err := s.db.WithContext(ctx).Unscoped().Model(&model.AvailabilityMonitor{}).Where("legacy_domain_id = ?", d.ID).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		if err := s.SyncLegacyDomain(ctx, d.ID); err != nil {
			return err
		}
	}
	return nil
}
func (s *AvailabilityService) SyncLegacyDomain(ctx context.Context, id uint) error {
	var d model.DomainMonitor
	if err := s.db.WithContext(ctx).First(&d, id).Error; err != nil {
		return err
	}
	target := strings.TrimSpace(d.Domain)
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		target = "https://" + target
	}
	actor := AvailabilityActor{Admin: true}
	var m model.AvailabilityMonitor
	found := s.db.WithContext(ctx).Where("legacy_domain_id = ?", id).First(&m).Error
	if found != nil && !errors.Is(found, gorm.ErrRecordNotFound) {
		return found
	}
	in := AvailabilityInput{Name: d.Domain, Type: "http", Target: target, Enabled: d.Status != "paused", Interval: max(10, d.CheckInterval), Timeout: min(10, max(1, d.CheckInterval)), FailureThreshold: 1, RecoveryThreshold: 1, RepeatInterval: 600, Notify: d.EnableAlert, NotifyRecovery: true, Method: "GET", AcceptedCodes: "200-399", VerifyTLS: d.EnableSSL, Revision: m.Revision}
	if d.ResponseThreshold != nil {
		in.ResponseThreshold = *d.ResponseThreshold
	}
	if d.SSLExpiryDays != nil {
		in.SSLWarningDays = *d.SSLExpiryDays
	}
	if found == nil {
		old := AvailabilityInputFromMonitor(&m)
		old.Target, old.Enabled, old.Interval, old.Notify, old.ResponseThreshold, old.SSLWarningDays, old.VerifyTLS = in.Target, in.Enabled, in.Interval, in.Notify, in.ResponseThreshold, in.SSLWarningDays, in.VerifyTLS
		in = old
	}
	if in.Notify {
		var ids []uint
		if err := s.db.WithContext(ctx).Model(&model.AlertChannel{}).Where("enabled = ?", true).Pluck("id", &ids).Error; err != nil {
			return err
		}
		in.ChannelIDs = ids
		if len(ids) == 0 {
			in.Notify = false
		}
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		created, err := NewAvailabilityService(tx).Save(ctx, actor, m.ID, in)
		if err != nil {
			return err
		}
		if found == nil {
			return nil
		}
		if err := tx.Model(created).Updates(map[string]any{"legacy_domain_id": id, "created_at": d.CreatedAt}).Error; err != nil {
			return err
		}
		var history []model.DomainCheckHistory
		if err := tx.Where("domain_id = ?", id).Order("checked_at,id").Find(&history).Error; err != nil {
			return err
		}
		for i, h := range history {
			until := h.CheckedAt.Add(time.Duration(in.Interval) * time.Second)
			if i+1 < len(history) && history[i+1].CheckedAt.Before(until) {
				until = history[i+1].CheckedAt
			}
			status := h.Status
			if status != "normal" && status != "abnormal" {
				continue
			}
			var latency *float64
			if h.ResponseTime > 0 {
				v := float64(h.ResponseTime)
				latency = &v
			}
			row := model.AvailabilityCheck{MonitorID: created.ID, Revision: 1, RunKey: fmtLegacyRunKey(id, h.ID), Status: status, ResponseTime: latency, StatusCode: h.StatusCode, Message: "迁入的域名检测记录", SSLExpiry: h.SSLExpiry, CheckedAt: h.CheckedAt, ValidUntil: until}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
func fmtLegacyRunKey(domainID, historyID uint) string {
	return "legacy:" + strconvUint(domainID) + ":" + strconvUint(historyID)
}
func strconvUint(v uint) string { return strconv.FormatUint(uint64(v), 10) }
