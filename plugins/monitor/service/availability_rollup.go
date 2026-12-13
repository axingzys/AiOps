package service

import (
	"context"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm/clause"
)

func (s *AvailabilityService) rollups(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := availabilityNow()
			var ids []uint
			if s.db.WithContext(ctx).Model(&model.AvailabilityMonitor{}).Pluck("id", &ids).Error != nil {
				continue
			}
			for _, id := range ids {
				if ctx.Err() != nil {
					return
				}
				s.aggregateMonitor(ctx, id, now)
			}
		}
	}
}
func (s *AvailabilityService) aggregateMonitor(ctx context.Context, id uint, now time.Time) {
	var last model.AvailabilityRollup
	result := s.db.WithContext(ctx).Where("monitor_id = ?", id).Order("hour DESC").Limit(1).Find(&last)
	if result.Error != nil {
		return
	}
	var cursor time.Time
	if last.ID != 0 {
		cursor = last.Hour.Add(time.Hour)
	} else {
		var first model.AvailabilityCheck
		if s.db.WithContext(ctx).Where("monitor_id = ?", id).Order("checked_at,id").Limit(1).Find(&first).Error != nil || first.ID == 0 {
			return
		}
		cursor = first.CheckedAt.UTC().Truncate(time.Hour)
	}
	settled := now.Add(-5 * time.Minute).UTC().Truncate(time.Hour)
	// Bounded catch-up prevents old imports from blocking the scheduler.
	for i := 0; i < 24 && cursor.Before(settled); i++ {
		end := cursor.Add(time.Hour)
		checks, err := s.checksBetween(ctx, id, cursor, end)
		if err != nil {
			return
		}
		stats, _ := availabilitySummarize(checks, cursor, end, 1)
		rollup := model.AvailabilityRollup{MonitorID: id, Hour: cursor, OnlineSeconds: stats.OnlineSeconds, OfflineSeconds: stats.OfflineSeconds}
		for _, c := range checks {
			if c.ResponseTime != nil && !c.CheckedAt.Before(cursor) && c.CheckedAt.Before(end) {
				rollup.ResponseSum += *c.ResponseTime
				rollup.ResponseCount++
			}
		}
		if s.db.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "monitor_id"}, {Name: "hour"}}, DoUpdates: clause.AssignmentColumns([]string{"online_seconds", "offline_seconds", "response_sum", "response_count"})}).Create(&rollup).Error != nil {
			return
		}
		cursor = end
	}
	// Keep an extra day for exact partial-hour boundaries of a rolling 30-day
	// report. Never prune raw samples until their complete hour is aggregated.
	retention := s.Retention(ctx)
	cutoff := now.Add(-time.Duration(retention.RawDays) * 24 * time.Hour)
	if cursor.Before(cutoff) {
		cutoff = cursor
	}
	_ = s.db.WithContext(ctx).Where("monitor_id = ? AND valid_until < ?", id, cutoff).Delete(&model.AvailabilityCheck{}).Error
	_ = s.db.WithContext(ctx).Where("monitor_id = ? AND hour < ?", id, now.Add(-time.Duration(retention.RollupDays)*24*time.Hour)).Delete(&model.AvailabilityRollup{}).Error
}
