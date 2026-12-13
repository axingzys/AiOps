package asset

import (
	"context"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/asset"
)

func (r *hostInspectionRepo) ListInspectionAlertHistory(ctx context.Context, hostID uint, start, end time.Time) ([]asset.HostInspectionAlertRecord, *time.Time, error) {
	rows := []asset.HostInspectionAlertRecord{}
	if !r.db.Migrator().HasTable("host_alert_occurrences") {
		return rows, nil, asset.ErrInspectionAlertSourceUnavailable
	}
	err := r.db.WithContext(ctx).Table("host_alert_occurrences").Where("host_id = ?", hostID).Where("(starts_at < ? OR (starts_at IS NULL AND created_at < ?))", end, end).Where("(ends_at IS NULL OR ends_at > ?)", start).Order("starts_at DESC, id DESC").Find(&rows).Error
	if err != nil {
		return rows, nil, err
	}
	var state struct{ RecordingStartedAt *time.Time }
	err = r.db.WithContext(ctx).Table("host_alert_history_state").Where("id = ?", 1).Take(&state).Error
	return rows, state.RecordingStartedAt, err
}
func (r *hostInspectionRepo) GetInspectionAlertRecords(ctx context.Context, hostID uint, ids []uint) ([]asset.HostInspectionAlertRecord, error) {
	rows := []asset.HostInspectionAlertRecord{}
	if len(ids) == 0 {
		return rows, nil
	}
	err := r.db.WithContext(ctx).Table("host_alert_occurrences").Where("host_id = ? AND id IN ?", hostID, ids).Find(&rows).Error
	return rows, err
}
