package asset

import (
	"context"
	"fmt"

	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// FinalizeReport commits the result, findings and batch progress together. A
// timeout reconciler and a late worker may race; only the first terminal result
// is accepted, so a completed report can never become successful again later.
func (r *hostInspectionRepo) FinalizeReport(ctx context.Context, report *asset.HostInspectionReport, findings []*asset.HostInspectionFinding) (bool, error) {
	if report == nil || report.ID == 0 {
		return false, fmt.Errorf("巡检报告不能为空")
	}
	switch report.Status {
	case asset.HostInspectionStatusSuccess, asset.HostInspectionStatusPartialFailed,
		asset.HostInspectionStatusFailed, asset.HostInspectionStatusTimeout, asset.HostInspectionStatusCanceled:
	default:
		return false, fmt.Errorf("巡检报告必须以终态完成")
	}
	finalized := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Claim and finalization share the same lock order: batch, then report.
		if report.BatchID > 0 {
			var batch asset.HostInspectionBatch
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&batch, report.BatchID).Error; err != nil {
				return err
			}
		}
		var current asset.HostInspectionReport
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&current, report.ID).Error; err != nil {
			return err
		}
		if current.Status != asset.HostInspectionStatusRunning {
			return nil
		}
		if current.BatchID != report.BatchID {
			return fmt.Errorf("巡检报告批次发生变化")
		}
		if current.StartedAt == nil || report.StartedAt == nil || !current.StartedAt.Equal(*report.StartedAt) {
			return nil
		}
		if err := tx.Where("report_id = ?", report.ID).Delete(&asset.HostInspectionFinding{}).Error; err != nil {
			return err
		}
		if len(findings) > 0 {
			if err := tx.Create(&findings).Error; err != nil {
				return err
			}
		}
		if err := tx.Save(report).Error; err != nil {
			return err
		}
		if report.BatchID > 0 {
			txRepo := &hostInspectionRepo{db: tx}
			if err := txRepo.UpdateBatchItemByReport(ctx, report); err != nil {
				return err
			}
			if _, err := txRepo.refreshBatchStatus(ctx, report.BatchID); err != nil {
				return err
			}
		}
		finalized = true
		return nil
	})
	return finalized && err == nil, err
}
