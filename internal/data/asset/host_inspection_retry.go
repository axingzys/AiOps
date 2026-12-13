package asset

import (
	"context"
	"errors"
	"fmt"

	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (r *hostInspectionRepo) GetInspectionFollowupLink(ctx context.Context, reportID, batchID uint) (*asset.HostInspectionRetryLink, error) {
	if reportID == 0 && batchID == 0 {
		return nil, nil
	}
	db := r.db.WithContext(ctx)
	if reportID > 0 {
		db = db.Where("report_id = ?", reportID)
	} else {
		db = db.Where("batch_id = ?", batchID)
	}
	var link asset.HostInspectionRetryLink
	if err := db.First(&link).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &link, nil
}

func (r *hostInspectionRepo) CreateInspectionRecheck(ctx context.Context, issueID uint, report *asset.HostInspectionReport, link *asset.HostInspectionRetryLink, operator asset.HostInspectionOperator) (*asset.HostInspectionReport, error) {
	result := report
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var issue asset.HostInspectionIssue
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&issue, issueID).Error; err != nil {
			return err
		}
		if issue.HostID != report.HostID {
			return fmt.Errorf("复检主机与问题不匹配")
		}
		existing, err := inspectionRetryExisting(tx, link)
		if err != nil {
			return err
		}
		if existing != nil {
			var previous asset.HostInspectionReport
			if err := tx.First(&previous, existing.ReportID).Error; err != nil {
				return err
			}
			result = &previous
			return nil
		}
		if err := tx.Create(report).Error; err != nil {
			return err
		}
		link.ReportID = report.ID
		if err := tx.Create(link).Error; err != nil {
			return err
		}
		return tx.Create(&asset.HostInspectionIssueEvent{IssueID: issueID, ReportID: report.ID, Action: "recheck", FromStatus: issue.Status, ToStatus: issue.Status, ActorID: operator.ID, ActorName: operator.Username, Note: fmt.Sprintf("发起复检 %s，沿用原报告巡检配置", report.ReportNo)}).Error
	})
	return result, err
}

func (r *hostInspectionRepo) CreateInspectionBatchRetry(ctx context.Context, batch *asset.HostInspectionBatch, items []*asset.HostInspectionBatchItem, reports []*asset.HostInspectionReport, link *asset.HostInspectionRetryLink) (*asset.HostInspectionBatch, error) {
	result := batch
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var source asset.HostInspectionBatch
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&source, link.SourceBatchID).Error; err != nil {
			return err
		}
		if source.OperatorID != link.OperatorID {
			return fmt.Errorf("权限不足")
		}
		if source.Status == asset.HostInspectionStatusPending || source.Status == asset.HostInspectionStatusRunning {
			return fmt.Errorf("原批次仍在执行")
		}
		existing, err := inspectionRetryExisting(tx, link)
		if err != nil {
			return err
		}
		if existing != nil {
			var previous asset.HostInspectionBatch
			if err := tx.First(&previous, existing.BatchID).Error; err != nil {
				return err
			}
			result = &previous
			return nil
		}
		var sourceItems []*asset.HostInspectionBatchItem
		if err := tx.Where("batch_id = ?", source.ID).Find(&sourceItems).Error; err != nil {
			return err
		}
		eligible := make(map[uint]bool)
		for _, item := range sourceItems {
			if asset.IsHostInspectionRetryable(item.Status) {
				eligible[item.HostID] = true
			}
		}
		for _, item := range items {
			if !eligible[item.HostID] {
				return fmt.Errorf("原批次中没有对应的失败主机")
			}
		}
		txRepo := &hostInspectionRepo{db: tx}
		if err := txRepo.CreateBatch(ctx, batch, items, reports); err != nil {
			return err
		}
		link.BatchID = batch.ID
		return tx.Create(link).Error
	})
	return result, err
}
