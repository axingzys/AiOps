package database

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	appLogger "github.com/ydcloud-dy/opshub/pkg/logger"
	"go.uber.org/zap"
)

const (
	instancePerformanceWorkers = 4
	instancePerformanceLease   = 20 * time.Second
)

// The scheduler is owned by HTTPServer's background lifecycle. Each due
// instance is claimed in the database before any connection to a target.
func (uc *UseCase) RunInstancePerformanceScheduler(ctx context.Context) {
	repo := uc.instancePerformanceRepo
	if repo == nil {
		return
	}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	var workers sync.WaitGroup
	defer workers.Wait()
	slots := make(chan struct{}, instancePerformanceWorkers)
	var nextCleanup time.Time
	for {
		if ctx.Err() != nil {
			return
		}
		now := time.Now().Truncate(time.Millisecond)
		if now.After(nextCleanup) {
			cleanupCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			more, err := repo.ArchiveExpiredSamples(cleanupCtx, now.Add(-instancePerformanceRetention).Truncate(time.Minute), now.Add(-instancePerformanceArchiveRetention).Truncate(time.Minute), 2000)
			cancel()
			nextCleanup = now.Add(time.Minute)
			if err == nil && more {
				nextCleanup = now.Add(10 * time.Second)
			}
			if err != nil && ctx.Err() == nil {
				appLogger.Warn("归档数据库性能采样失败", zap.Error(err))
			}
		}
		if available := cap(slots) - len(slots); available > 0 {
			listCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			jobs, err := repo.ListDue(listCtx, now, available)
			cancel()
			if err != nil && ctx.Err() == nil {
				appLogger.Warn("读取数据库性能采样任务失败", zap.Error(err))
			}
			for _, job := range jobs {
				slots <- struct{}{}
				workers.Go(func() {
					defer func() { <-slots }()
					if err := uc.runInstancePerformanceSample(ctx, job); err != nil && ctx.Err() == nil {
						appLogger.Warn("保存数据库性能采样失败", zap.Uint("instanceID", job.InstanceID), zap.Error(err))
					}
				})
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (uc *UseCase) runInstancePerformanceSample(ctx context.Context, job InstancePerformanceConfig) error {
	repo := uc.instancePerformanceRepo
	started := time.Now().Truncate(time.Millisecond)
	workCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	token := uuid.NewString()
	claimed, err := repo.Claim(workCtx, job, token, started, started.Add(instancePerformanceLease))
	if err != nil || !claimed {
		return err
	}
	instance, err := uc.performanceInstance(workCtx, job.InstanceID, job.Engine)
	if err != nil {
		return err
	}
	if instance.Status != DatabaseInstanceStatusEnabled {
		return nil
	}
	sample := &InstancePerformanceSample{InstanceID: instance.ID, TargetKey: instancePerformanceTargetKey(instance)}
	probeCtx, stop := context.WithTimeout(workCtx, 5*time.Second)
	interval := time.Duration(job.IntervalSeconds) * time.Second
	sample.Status = uc.collectInstancePerformance(probeCtx, instance, sample, started, interval)
	stop()
	if sample.SampledAt.IsZero() {
		sample.SampledAt = time.Now().Truncate(time.Millisecond)
	}

	failures := 0
	next := started.Add(interval)
	if sample.Status == InstancePerformanceOK {
		previous, err := repo.Latest(workCtx, instance.ID, sample.TargetKey, started.Add(-instancePerformanceRetention), false)
		if err != nil {
			return err
		}
		deriveInstancePerformanceValues(job.Engine, sample, previous, job)
	} else {
		failures = min(job.ConsecutiveFailures+1, 6)
		delay := min(interval*time.Duration(1<<(failures-1)), 5*time.Minute)
		next = started.Add(delay)
	}
	return repo.Complete(workCtx, job.InstanceID, token, sample, next, failures)
}

func (uc *UseCase) collectInstancePerformance(ctx context.Context, instance *DatabaseInstance, sample *InstancePerformanceSample, started time.Time, interval time.Duration) string {
	credential, err := uc.resolveDiagnosableCredential(ctx, instance)
	if err != nil || credential == nil {
		return performancePermissionDenied
	}
	switch normalizeDBType(instance.DBType) {
	case DBTypeMySQL:
		return collectMySQLPerformance(ctx, instance, credential, sample)
	case DBTypePostgreSQL:
		return uc.collectPostgreSQLPerformance(ctx, instance, credential, sample, started, interval)
	case DBTypeRedis:
		return collectRedisPerformance(ctx, instance, credential, sample)
	default:
		return performanceSampleFailed
	}
}
