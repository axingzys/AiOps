package asset

import (
	"context"
	"strconv"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/biz/inspection"
)

func (r *hostInspectionRepo) ListInspectionMonitorSpans(ctx context.Context, hostID uint, start, end time.Time) ([]asset.HostInspectionMonitorSpan, error) {
	rows := []asset.HostInspectionMonitorSpan{}
	err := r.db.WithContext(ctx).Table("host_alert_monitor_spans").Where("host_id = ? AND started_at <= ? AND (ended_at IS NULL OR ended_at >= ?)", hostID, end, start).Order("started_at, id").Find(&rows).Error
	return rows, err
}

func (r *hostInspectionRepo) ListInspectionRuleEvents(ctx context.Context, hostID uint, end time.Time) ([]inspection.RuleEvent, error) {
	var rows []struct {
		ID, RuleID                   uint
		Action                       string
		OccurredAt                   time.Time
		BeforeSnapshot, RuleSnapshot string
	}
	if err := r.db.WithContext(ctx).Table("host_alert_rule_events").Where("occurred_at <= ?", end).Order("occurred_at, id").Find(&rows).Error; err != nil {
		return nil, err
	}
	resource := inspection.Resource{Type: "host", ID: strconv.FormatUint(uint64(hostID), 10)}
	all := []inspection.RuleEvent{}
	relevant := map[uint]bool{}
	for _, row := range rows {
		event, err := inspection.DecodeRuleEvent(row.ID, row.RuleID, row.Action, row.OccurredAt, row.BeforeSnapshot, row.RuleSnapshot)
		if err != nil {
			return nil, err
		}
		all = append(all, event)
		if event.After != nil && event.After.AppliesTo(resource) || event.Before != nil && event.Before.AppliesTo(resource) {
			relevant[event.RuleID] = true
		}
	}
	result := []inspection.RuleEvent{}
	for _, event := range all {
		if relevant[event.RuleID] {
			result = append(result, event)
		}
	}
	return result, nil
}

func (r *hostInspectionRepo) ListInspectionMonitorRecordingStarts(ctx context.Context, hostID uint) (map[uint]time.Time, error) {
	// The first record distinguishes an unrecorded past from a later interruption.
	var starts []struct {
		RuleID             uint
		RecordingStartedAt time.Time
	}
	if err := r.db.WithContext(ctx).Table("host_alert_monitor_spans").Select("rule_id, MIN(started_at) AS recording_started_at").Where("host_id = ?", hostID).Group("rule_id").Find(&starts).Error; err != nil {
		return nil, err
	}
	byRule := map[uint]time.Time{}
	for _, row := range starts {
		byRule[row.RuleID] = row.RecordingStartedAt
	}
	return byRule, nil
}
