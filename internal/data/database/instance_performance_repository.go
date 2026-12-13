package database

import (
	"context"
	"errors"
	"time"

	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type instancePerformanceRepo struct{ db *gorm.DB }

func NewInstancePerformanceRepo(db *gorm.DB) dbbiz.InstancePerformanceRepo {
	return &instancePerformanceRepo{db: db}
}

func (r *instancePerformanceRepo) GetConfig(ctx context.Context, instanceID uint) (*dbbiz.InstancePerformanceConfig, error) {
	var config dbbiz.InstancePerformanceConfig
	err := r.db.WithContext(ctx).Take(&config, "instance_id = ?", instanceID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &config, err
}

func (r *instancePerformanceRepo) UpdateConfig(ctx context.Context, initial dbbiz.InstancePerformanceConfig, apply func(*dbbiz.InstancePerformanceConfig) (bool, error)) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&initial).Error; err != nil {
			return err
		}
		var current dbbiz.InstancePerformanceConfig
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&current, "instance_id = ?", initial.InstanceID).Error; err != nil {
			return err
		}
		changed, err := apply(&current)
		if err != nil || !changed {
			return err
		}
		return tx.Save(&current).Error
	})
}

func (r *instancePerformanceRepo) ListAgentConfigs(ctx context.Context, hostID uint) ([]dbbiz.InstancePerformanceConfig, error) {
	var configs []dbbiz.InstancePerformanceConfig
	err := r.db.WithContext(ctx).Table("database_mysql_performance_configs AS config").Select("config.*").
		Joins("JOIN database_instances AS asset ON asset.id = config.instance_id").
		Where("asset.deleted_at IS NULL AND asset.status = ? AND asset.db_type = config.engine", dbbiz.DatabaseInstanceStatusEnabled).
		Where("(config.agent_host_id = ? AND config.collector = ? AND (config.enabled = ? OR config.agent_capacity_enabled = ?)) OR config.agent_trial_host_id = ?",
			hostID, dbbiz.PerformanceCollectorAgent, true, true, hostID).
		Order("config.instance_id").Find(&configs).Error
	return configs, err
}

func (r *instancePerformanceRepo) StoreAgentSample(ctx context.Context, hostID uint, revision string, sample *dbbiz.InstancePerformanceSample) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var config dbbiz.InstancePerformanceConfig
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&config, "instance_id = ?", sample.InstanceID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return dbbiz.ErrPerformanceAgentAssignment
		}
		if err != nil {
			return err
		}
		if !config.Enabled || config.Collector != dbbiz.PerformanceCollectorAgent || config.AgentHostID != hostID ||
			config.Engine != sample.Engine || config.Agent == nil || config.Agent.Revision != revision ||
			config.Agent.TargetKey != sample.TargetKey || sample.SampledAt.Before(config.ChangedAt) {
			return dbbiz.ErrPerformanceAgentAssignment
		}
		previous, err := (&instancePerformanceRepo{db: tx}).Latest(ctx, sample.InstanceID, sample.TargetKey, config.ChangedAt, false)
		if err != nil {
			return err
		}
		if previous != nil && !sample.SampledAt.After(previous.SampledAt) {
			return nil
		}
		dbbiz.PrepareAgentPerformanceSample(&config, sample, previous)
		return tx.Create(sample).Error
	})
}

func (r *instancePerformanceRepo) CompleteAgentCapacity(ctx context.Context, instanceID, hostID uint, targetKey, requestID string, sampledAt time.Time, apply func(*dbbiz.InstancePerformanceConfig) ([]*dbbiz.DatabaseCapacitySnapshot, error)) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var config dbbiz.InstancePerformanceConfig
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&config, "instance_id = ?", instanceID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return dbbiz.ErrPerformanceAgentAssignment
		}
		if err != nil {
			return err
		}
		job := config.AgentCapacityJob
		if config.Collector != dbbiz.PerformanceCollectorAgent || !config.AgentCapacityEnabled ||
			config.AgentHostID != hostID || config.Agent == nil || config.Agent.TargetKey != targetKey ||
			job == nil || job.ID != requestID || sampledAt.Before(job.RequestedAt) || !job.ExpiresAt.After(time.Now()) {
			return dbbiz.ErrPerformanceAgentAssignment
		}
		if job.Status != "pending" {
			return nil
		}
		items, err := apply(&config)
		if err != nil {
			return err
		}
		if len(items) > 0 {
			if err := tx.CreateInBatches(items, 500).Error; err != nil {
				return err
			}
		}
		return tx.Select("agent_capacity_job").Updates(&config).Error
	})
}

func (r *instancePerformanceRepo) ListDue(ctx context.Context, now time.Time, limit int) ([]dbbiz.InstancePerformanceConfig, error) {
	var jobs []dbbiz.InstancePerformanceConfig
	err := r.db.WithContext(ctx).Table("database_mysql_performance_configs AS config").
		Select("config.*").
		Joins("JOIN database_instances AS asset ON asset.id = config.instance_id").
		Where("config.collector = ? AND config.enabled = ? AND config.next_sample_at <= ?", dbbiz.PerformanceCollectorServer, true, now).
		Where("asset.deleted_at IS NULL AND asset.status = ? AND asset.db_type = config.engine", dbbiz.DatabaseInstanceStatusEnabled).
		Where("config.engine IN ?", []string{dbbiz.DBTypeMySQL, dbbiz.DBTypePostgreSQL, dbbiz.DBTypeRedis}).
		Order("config.next_sample_at, config.instance_id").
		Limit(limit).Find(&jobs).Error
	return jobs, err
}

func (r *instancePerformanceRepo) Claim(ctx context.Context, job dbbiz.InstancePerformanceConfig, token string, now, until time.Time) (bool, error) {
	result := r.db.WithContext(ctx).Model(&dbbiz.InstancePerformanceConfig{}).
		Where("instance_id = ? AND engine = ? AND collector = ? AND enabled = ? AND changed_at = ? AND next_sample_at <= ?",
			job.InstanceID, job.Engine, dbbiz.PerformanceCollectorServer, true, job.ChangedAt, now).
		Updates(map[string]any{"claim_token": token, "next_sample_at": until})
	return result.RowsAffected == 1, result.Error
}

func (r *instancePerformanceRepo) Complete(ctx context.Context, instanceID uint, token string, sample *dbbiz.InstancePerformanceSample, nextAt time.Time, failures int) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&dbbiz.InstancePerformanceConfig{}).
			Where("instance_id = ? AND collector = ? AND enabled = ? AND claim_token = ?", instanceID, dbbiz.PerformanceCollectorServer, true, token).
			Updates(map[string]any{"claim_token": "", "next_sample_at": nextAt, "consecutive_failures": failures})
		if result.Error != nil || result.RowsAffected != 1 {
			return result.Error
		}
		return tx.Create(sample).Error
	})
}

func (r *instancePerformanceRepo) Latest(ctx context.Context, instanceID uint, targetKey string, since time.Time, successfulOnly bool) (*dbbiz.InstancePerformanceSample, error) {
	var sample dbbiz.InstancePerformanceSample
	query := r.db.WithContext(ctx).Where("instance_id = ? AND target_key = ? AND sampled_at >= ?", instanceID, targetKey, since)
	if successfulOnly {
		query = query.Where("status = ?", dbbiz.InstancePerformanceOK)
	}
	err := query.Order("sampled_at DESC, id DESC").Take(&sample).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &sample, err
}

func (r *instancePerformanceRepo) Trend(ctx context.Context, instanceID uint, targetKey string, since, until time.Time) ([]dbbiz.InstancePerformanceSample, error) {
	var samples []dbbiz.InstancePerformanceSample
	err := r.db.WithContext(ctx).Select("sampled_at", "status", "metric_values", "break_before").
		Where("instance_id = ? AND target_key = ? AND sampled_at >= ? AND sampled_at <= ?", instanceID, targetKey, since, until).
		Order("sampled_at, id").Find(&samples).Error
	return samples, err
}
