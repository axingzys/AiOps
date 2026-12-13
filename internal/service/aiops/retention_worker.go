package aiops

import (
	"context"
	"time"

	biz "github.com/ydcloud-dy/opshub/internal/biz/aiops"
	"gorm.io/gorm"
)

const retentionBatchLimit = 500
const retentionMaxBatches = 20

// RunRetentionWorker periodically purges expired SceneSnapshots and DiagnosisRuns
// in small bounded batches so AIOps storage remains strictly bounded over years of operation.
func RunRetentionWorker(ctx context.Context, db *gorm.DB) {
	if db == nil {
		return
	}
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()

	runOnce := func() {
		cleanCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cfg := biz.LoadConfig(cleanCtx, db)

		snapCutoff := time.Now().AddDate(0, 0, -cfg.SnapshotRetentionDays)
		for i := 0; i < retentionMaxBatches; i++ {
			var ids []uint64
			if err := db.WithContext(cleanCtx).Model(&biz.SceneSnapshot{}).
				Where("created_at < ?", snapCutoff).
				Order("id ASC").
				Limit(retentionBatchLimit).
				Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
				break
			}
			if err := db.WithContext(cleanCtx).Where("id IN ?", ids).Delete(&biz.SceneSnapshot{}).Error; err != nil {
				break
			}
			if len(ids) < retentionBatchLimit {
				break
			}
		}

		runCutoff := time.Now().AddDate(0, 0, -cfg.RunAuditRetentionDays)
		purgeByCutoff := func(model any) {
			for i := 0; i < retentionMaxBatches; i++ {
				var ids []uint64
				if err := db.WithContext(cleanCtx).Model(model).
					Where("created_at < ?", runCutoff).
					Order("id ASC").
					Limit(retentionBatchLimit).
					Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
					break
				}
				if err := db.WithContext(cleanCtx).Where("id IN ?", ids).Delete(model).Error; err != nil {
					break
				}
				if len(ids) < retentionBatchLimit {
					break
				}
			}
		}
		purgeByCutoff(&biz.DiagnosisRun{})
		purgeByCutoff(&biz.HostCommandAudit{})
		purgeByCutoff(&biz.ChatMessage{})
		purgeByCutoff(&biz.ChatSession{})
	}

	// Initial delayed pass after startup settles
	select {
	case <-ctx.Done():
		return
	case <-time.After(90 * time.Second):
		runOnce()
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runOnce()
		}
	}
}
