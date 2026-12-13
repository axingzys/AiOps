package asset

import (
	"context"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
)

func (r *hostInspectionRepo) CreateEmailLog(ctx context.Context, log *assetbiz.HostInspectionEmailLog) error {
	return r.db.WithContext(ctx).Create(log).Error
}

func (r *hostInspectionRepo) UpdateEmailLog(ctx context.Context, log *assetbiz.HostInspectionEmailLog) error {
	return r.db.WithContext(ctx).Save(log).Error
}

func (r *hostInspectionRepo) ListEmailLogs(ctx context.Context, query assetbiz.HostInspectionEmailLogQuery) ([]*assetbiz.HostInspectionEmailLog, int64, error) {
	db := r.db.WithContext(ctx).Model(&assetbiz.HostInspectionEmailLog{})
	if query.SourceType != "" {
		db = db.Where("source_type = ?", query.SourceType)
	}
	if query.TargetType != "" {
		db = db.Where("target_type = ?", query.TargetType)
	}
	if query.ReportID > 0 {
		db = db.Where("report_id = ?", query.ReportID)
	}
	if query.BatchID > 0 {
		db = db.Where("batch_id = ?", query.BatchID)
	}
	if query.ScheduleID > 0 {
		db = db.Where("schedule_id = ?", query.ScheduleID)
	}
	if query.Status != "" {
		db = db.Where("status = ?", query.Status)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, pageSize := normalizeEmailLogPagination(query.Page, query.PageSize)
	var items []*assetbiz.HostInspectionEmailLog
	err := db.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error
	return items, total, err
}

func normalizeEmailLogPagination(page, pageSize int) (int, int) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 10 {
		pageSize = 10
	}
	return page, pageSize
}
