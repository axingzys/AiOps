package database

import (
	"context"
	"database/sql"
	"time"

	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (r *instancePerformanceRepo) ArchivedTrend(ctx context.Context, instanceID uint, targetKey string, since, until time.Time) ([]dbbiz.InstancePerformanceMinute, []dbbiz.InstancePerformanceSample, error) {
	var minutes []dbbiz.InstancePerformanceMinute
	var raw []dbbiz.InstancePerformanceSample
	// Both reads need the same snapshot when retention moves raw rows to the archive.
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("instance_id = ? AND target_key = ? AND minute_at >= ? AND minute_at <= ?", instanceID, targetKey, since, until).
			Order("minute_at").Find(&minutes).Error; err != nil {
			return err
		}
		var err error
		raw, err = (&instancePerformanceRepo{db: tx}).Trend(ctx, instanceID, targetKey, since, until)
		return err
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return minutes, raw, err
}

type performanceMinuteKey struct {
	instanceID uint
	targetKey  string
	unixMinute int64
}

// ArchiveExpiredSamples moves a bounded batch under row locks, so only a
// committed batch can remove raw samples, and retries cannot count them twice.
func (r *instancePerformanceRepo) ArchiveExpiredSamples(ctx context.Context, cutoff, oldest time.Time, limit int) (bool, error) {
	var processed int
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var samples []dbbiz.InstancePerformanceSample
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "instance_id", "target_key", "sampled_at", "status", "metric_values", "break_before").
			Where("sampled_at < ?", cutoff).Order("sampled_at, id").Limit(limit).Find(&samples).Error; err != nil {
			return err
		}
		processed = len(samples)
		if processed == 0 {
			return nil
		}
		ids := make([]uint64, 0, processed)
		buckets := make(map[performanceMinuteKey]*dbbiz.InstancePerformanceMinute)
		var keys [][]any
		var records []*dbbiz.InstancePerformanceMinute
		for _, sample := range samples {
			ids = append(ids, sample.ID)
			at := sample.SampledAt.Truncate(time.Minute)
			if at.Before(oldest) {
				continue
			}
			key := performanceMinuteKey{sample.InstanceID, sample.TargetKey, at.Unix()}
			bucket := buckets[key]
			if bucket == nil {
				bucket = &dbbiz.InstancePerformanceMinute{InstanceID: sample.InstanceID, TargetKey: sample.TargetKey, MinuteAt: at}
				buckets[key] = bucket
				keys = append(keys, []any{bucket.InstanceID, bucket.TargetKey, bucket.MinuteAt})
				records = append(records, bucket)
			}
			if err := bucket.AddSample(sample); err != nil {
				return err
			}
		}
		if len(records) > 0 {
			var previous []dbbiz.InstancePerformanceMinute
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("(instance_id, target_key, minute_at) IN ?", keys).Find(&previous).Error; err != nil {
				return err
			}
			for _, row := range previous {
				buckets[performanceMinuteKey{row.InstanceID, row.TargetKey, row.MinuteAt.Unix()}].Merge(row)
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "instance_id"}, {Name: "target_key"}, {Name: "minute_at"}},
				DoUpdates: clause.AssignmentColumns([]string{"success_count", "failed_count", "break_before", "metrics"}),
			}).CreateInBatches(records, 200).Error; err != nil {
				return err
			}
		}
		return tx.Where("id IN ?", ids).Delete(&dbbiz.InstancePerformanceSample{}).Error
	})
	if err != nil {
		return false, err
	}
	result := r.db.WithContext(ctx).Where("minute_at < ?", oldest).Order("minute_at").Limit(limit).Delete(&dbbiz.InstancePerformanceMinute{})
	return processed >= limit || result.RowsAffected >= int64(limit), result.Error
}
