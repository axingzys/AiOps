package asset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
)

const (
	HostInspectionDeliveryPending     = "pending"
	HostInspectionDeliverySending     = "sending"
	HostInspectionDeliverySuccess     = "success"
	HostInspectionDeliveryFailed      = "failed"
	HostInspectionDeliveryNotify      = "notification"
	HostInspectionDeliveryEmailReport = "email_report"
	HostInspectionDeliveryMaxAttempts = 5
	HostInspectionDeliveryLease       = 2 * time.Minute
)

// Private snapshots contain the same channel configuration stored by the monitor
// subsystem. Never return them in API responses, logs or error messages.
type HostInspectionDelivery struct {
	gorm.Model
	BatchID        uint       `gorm:"not null;uniqueIndex:idx_inspection_delivery_target;index" json:"batchId"`
	ScheduleID     uint       `gorm:"index" json:"scheduleId"`
	OperatorID     uint       `gorm:"index" json:"-"`
	ChannelID      uint       `gorm:"not null;uniqueIndex:idx_inspection_delivery_target" json:"channelId"`
	ChannelName    string     `gorm:"type:varchar(100)" json:"channelName"`
	ChannelType    string     `gorm:"type:varchar(20)" json:"channelType"`
	Purpose        string     `gorm:"type:varchar(30);not null;uniqueIndex:idx_inspection_delivery_target" json:"purpose"`
	Status         string     `gorm:"type:varchar(20);not null;index:idx_inspection_delivery_due" json:"status"`
	Attempts       int        `gorm:"not null;default:0" json:"attempts"`
	MaxAttempts    int        `gorm:"not null;default:5" json:"-"`
	NextAttemptAt  *time.Time `gorm:"index:idx_inspection_delivery_due" json:"nextAttemptAt,omitempty"`
	LastAttemptAt  *time.Time `json:"lastAttemptAt,omitempty"`
	SentAt         *time.Time `json:"sentAt,omitempty"`
	LeaseUntil     *time.Time `gorm:"index" json:"-"`
	ClaimToken     string     `gorm:"type:varchar(64)" json:"-"`
	IdempotencyKey string     `gorm:"type:varchar(100);not null;uniqueIndex" json:"-"`
	PayloadJSON    string     `gorm:"type:longtext" json:"-"`
	ErrorMessage   string     `gorm:"type:varchar(1000)" json:"errorMessage"`
}

func (HostInspectionDelivery) TableName() string { return "asset_host_inspection_deliveries" }

type HostInspectionDeliveryQuery struct {
	Page, PageSize      int
	BatchID, OperatorID uint
	Status              string
}
type HostInspectionDeliveryVO struct {
	ID            uint   `json:"id"`
	BatchID       uint   `json:"batchId"`
	ScheduleID    uint   `json:"scheduleId"`
	ChannelID     uint   `json:"channelId"`
	ChannelName   string `json:"channelName"`
	ChannelType   string `json:"channelType"`
	Purpose       string `json:"purpose"`
	Status        string `json:"status"`
	Attempts      int    `json:"attempts"`
	NextAttemptAt string `json:"nextAttemptAt"`
	LastAttemptAt string `json:"lastAttemptAt"`
	SentAt        string `json:"sentAt"`
	ErrorMessage  string `json:"errorMessage"`
	CreatedAt     string `json:"createdAt"`
	Retryable     bool   `json:"retryable"`
}

type HostInspectionDeliveryRepo interface {
	ClaimDelivery(context.Context, time.Time) (*HostInspectionDelivery, bool, error)
	RenewDeliveryLease(context.Context, uint, string, time.Time) (bool, error)
	FinishDelivery(context.Context, uint, string, time.Time, string, *time.Time) (bool, error)
	ListDeliveries(context.Context, HostInspectionDeliveryQuery) ([]*HostInspectionDelivery, int64, error)
	GetDelivery(context.Context, uint) (*HostInspectionDelivery, error)
	RetryDelivery(context.Context, uint, uint, time.Time) (bool, error)
}

type HostInspectionDeliveryChannel struct {
	ID       uint   `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Snapshot string `json:"snapshot"`
}

type HostInspectionSnapshotDispatcher interface {
	SnapshotChannels(channelIDs ...uint) ([]HostInspectionDeliveryChannel, error)
	DispatchSnapshot(message HostInspectionScheduleAlertMessage, snapshot, idempotencyKey string) (string, error)
}

type hostInspectionDeliverySnapshot struct {
	Schedule       HostInspectionSchedule          `json:"schedule"`
	NotifyStatuses string                          `json:"notifyStatuses"`
	EmailStatuses  string                          `json:"emailStatuses"`
	ReceiverEmails string                          `json:"receiverEmails"`
	Channels       []HostInspectionDeliveryChannel `json:"channels"`
}
type hostInspectionDeliveryContextKey struct{}

func HostInspectionDeliverySnapshotFromContext(ctx context.Context) string {
	value, _ := ctx.Value(hostInspectionDeliveryContextKey{}).(string)
	return value
}

func (uc *HostInspectionScheduleUseCase) snapshotDeliveryContext(ctx context.Context, schedule *HostInspectionSchedule) (context.Context, error) {
	if !schedule.NotifyEnabled && !hostInspectionScheduleEmailReportEnabled(schedule) {
		return ctx, nil
	}
	dispatcher, ok := uc.dispatcher.(HostInspectionSnapshotDispatcher)
	if !ok {
		// Compatibility for repositories/dispatchers that do not implement durable
		// delivery (principally isolated legacy tests). Production implements both.
		if _, durable := uc.repo.(HostInspectionDeliveryRepo); durable {
			return nil, errors.New("通知快照发送器未配置")
		}
		return ctx, nil
	}
	channels, err := dispatcher.SnapshotChannels(hostInspectionScheduleUintSlice(schedule.NotifyChannelIDsJSON)...)
	if err != nil {
		return nil, errors.New("无法保存通知通道快照，请检查通道配置")
	}
	if len(channels) == 0 {
		return nil, errors.New("未配置启用的告警通道")
	}
	if hostInspectionScheduleEmailReportEnabled(schedule) {
		hasEmail := false
		for _, channel := range channels {
			if channel.Type == "email" {
				hasEmail = true
			}
		}
		if !hasEmail {
			return nil, errors.New("自动邮件报告需要启用的邮件通道")
		}
	}
	snapshot := hostInspectionDeliverySnapshot{Schedule: *schedule, NotifyStatuses: schedule.NotifyStatusesJSON, EmailStatuses: schedule.NotifyEmailReportStatusesJSON, ReceiverEmails: schedule.NotifyEmailReceiverEmailsJSON, Channels: channels}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return context.WithValue(ctx, hostInspectionDeliveryContextKey{}, string(data)), nil
}

func decodeHostInspectionDeliverySnapshot(raw string) (*hostInspectionDeliverySnapshot, error) {
	var s hostInspectionDeliverySnapshot
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return nil, errors.New("通知快照无法读取")
	}
	s.Schedule.NotifyStatusesJSON = s.NotifyStatuses
	s.Schedule.NotifyEmailReportStatusesJSON = s.EmailStatuses
	s.Schedule.NotifyEmailReceiverEmailsJSON = s.ReceiverEmails
	return &s, nil
}

// BuildHostInspectionDeliveries runs inside the batch terminal transaction. The
// unique batch/channel/purpose key makes repeated finalization harmless.
func BuildHostInspectionDeliveries(batch *HostInspectionBatch, now time.Time) ([]*HostInspectionDelivery, error) {
	if batch == nil || batch.NotificationSnapshotJSON == "" || !isTerminalHostInspectionStatus(batch.Status) {
		return nil, nil
	}
	snapshot, err := decodeHostInspectionDeliverySnapshot(batch.NotificationSnapshotJSON)
	if err != nil {
		return nil, err
	}
	schedule := &snapshot.Schedule
	general := schedule.NotifyEnabled && hostInspectionScheduleShouldNotifyStatus(schedule, batch.Status)
	autoEmail := hostInspectionScheduleShouldAutoEmailReport(schedule, batch.Status)
	rows := make([]*HostInspectionDelivery, 0, len(snapshot.Channels))
	seen := map[uint]bool{}
	for _, channel := range snapshot.Channels {
		if seen[channel.ID] {
			continue
		}
		seen[channel.ID] = true
		purpose := HostInspectionDeliveryNotify
		if channel.Type == "email" && autoEmail {
			purpose = HostInspectionDeliveryEmailReport
		} else if !general {
			continue
		}
		payload := *snapshot
		payload.Channels = []HostInspectionDeliveryChannel{channel}
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		rows = append(rows, &HostInspectionDelivery{BatchID: batch.ID, ScheduleID: batch.ScheduleID, OperatorID: batch.OperatorID, ChannelID: channel.ID, ChannelName: channel.Name, ChannelType: channel.Type, Purpose: purpose, Status: HostInspectionDeliveryPending, MaxAttempts: HostInspectionDeliveryMaxAttempts, NextAttemptAt: &now, IdempotencyKey: fmt.Sprintf("inspection:%d:%d:%s", batch.ID, channel.ID, purpose), PayloadJSON: string(data)})
	}
	return rows, nil
}

func (uc *HostInspectionScheduleUseCase) ListDeliveries(ctx context.Context, query HostInspectionDeliveryQuery) ([]*HostInspectionDeliveryVO, int64, error) {
	repo, ok := uc.repo.(HostInspectionDeliveryRepo)
	if !ok {
		return nil, 0, errors.New("通知投递服务未配置")
	}
	if query.OperatorID == 0 {
		return nil, 0, errors.New("权限不足")
	}
	rows, total, err := repo.ListDeliveries(ctx, query)
	if err != nil {
		return nil, 0, err
	}
	result := make([]*HostInspectionDeliveryVO, 0, len(rows))
	for _, row := range rows {
		result = append(result, &HostInspectionDeliveryVO{ID: row.ID, BatchID: row.BatchID, ScheduleID: row.ScheduleID, ChannelID: row.ChannelID, ChannelName: row.ChannelName, ChannelType: row.ChannelType, Purpose: row.Purpose, Status: row.Status, Attempts: row.Attempts, NextAttemptAt: formatTimePtr(row.NextAttemptAt), LastAttemptAt: formatTimePtr(row.LastAttemptAt), SentAt: formatTimePtr(row.SentAt), ErrorMessage: row.ErrorMessage, CreatedAt: formatInspectionTime(row.CreatedAt), Retryable: row.Status == HostInspectionDeliveryFailed})
	}
	return result, total, nil
}

func (uc *HostInspectionScheduleUseCase) RetryDelivery(ctx context.Context, id, operatorID uint) error {
	repo, ok := uc.repo.(HostInspectionDeliveryRepo)
	if !ok {
		return errors.New("通知投递服务未配置")
	}
	if operatorID == 0 {
		return errors.New("权限不足")
	}
	retried, err := repo.RetryDelivery(ctx, id, operatorID, uc.currentTime().UTC())
	if err != nil {
		return err
	}
	if !retried {
		return errors.New("只能重试本人批次中失败的投递")
	}
	return nil
}

func hostInspectionDeliveryBackoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 7 {
		attempt = 7
	}
	return time.Minute * time.Duration(1<<(attempt-1))
}
