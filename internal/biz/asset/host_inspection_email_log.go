package asset

import (
	"encoding/json"
	"strings"
	"time"

	"gorm.io/gorm"
)

const (
	HostInspectionEmailLogSourceManual   = "manual"
	HostInspectionEmailLogSourceSchedule = "schedule"

	HostInspectionEmailLogTargetReport = "report"
	HostInspectionEmailLogTargetBatch  = "batch"

	HostInspectionEmailLogStatusPending = "pending"
	HostInspectionEmailLogStatusSuccess = "success"
	HostInspectionEmailLogStatusFailed  = "failed"
)

type HostInspectionEmailLog struct {
	gorm.Model
	SourceType               string     `gorm:"column:source_type;type:varchar(20);not null;index" json:"sourceType"`
	TargetType               string     `gorm:"column:target_type;type:varchar(20);not null;index" json:"targetType"`
	ReportID                 uint       `gorm:"column:report_id;not null;default:0;index" json:"reportId"`
	BatchID                  uint       `gorm:"column:batch_id;not null;default:0;index" json:"batchId"`
	ScheduleID               uint       `gorm:"column:schedule_id;not null;default:0;index" json:"scheduleId"`
	Subject                  string     `gorm:"column:subject;type:varchar(255)" json:"subject"`
	ChannelIDsJSON           string     `gorm:"column:channel_ids_json;type:varchar(500)" json:"-"`
	ReceiverCount            int        `gorm:"column:receiver_count;not null;default:0" json:"receiverCount"`
	ReceiverEmailsMaskedJSON string     `gorm:"column:receiver_emails_masked_json;type:text" json:"-"`
	AttachmentFormat         string     `gorm:"column:attachment_format;type:varchar(20)" json:"attachmentFormat"`
	AttachmentScope          string     `gorm:"column:attachment_scope;type:varchar(40)" json:"attachmentScope"`
	AttachmentFilesJSON      string     `gorm:"column:attachment_files_json;type:text" json:"-"`
	Status                   string     `gorm:"column:status;type:varchar(20);not null;default:'pending';index" json:"status"`
	ErrorMessage             string     `gorm:"column:error_message;type:varchar(1000)" json:"errorMessage"`
	CreatedBy                uint       `gorm:"column:created_by;not null;default:0;index" json:"createdBy"`
	CreatedByName            string     `gorm:"column:created_by_name;type:varchar(100)" json:"createdByName"`
	SentAt                   *time.Time `gorm:"column:sent_at" json:"sentAt"`
}

func (HostInspectionEmailLog) TableName() string {
	return "asset_host_inspection_email_logs"
}

type HostInspectionEmailLogQuery struct {
	Page       int
	PageSize   int
	SourceType string
	TargetType string
	ReportID   uint
	BatchID    uint
	ScheduleID uint
	Status     string
}

type HostInspectionEmailLogVO struct {
	ID                   uint     `json:"id"`
	SourceType           string   `json:"sourceType"`
	TargetType           string   `json:"targetType"`
	ReportID             uint     `json:"reportId"`
	BatchID              uint     `json:"batchId"`
	ScheduleID           uint     `json:"scheduleId"`
	Subject              string   `json:"subject"`
	ChannelIDs           []uint   `json:"channelIds"`
	ReceiverCount        int      `json:"receiverCount"`
	ReceiverEmailsMasked []string `json:"receiverEmailsMasked"`
	AttachmentFormat     string   `json:"attachmentFormat"`
	AttachmentScope      string   `json:"attachmentScope"`
	AttachmentFiles      []string `json:"attachmentFiles"`
	Status               string   `json:"status"`
	ErrorMessage         string   `json:"errorMessage"`
	CreatedByName        string   `json:"createdByName"`
	SentAt               string   `json:"sentAt"`
	CreatedAt            string   `json:"createdAt"`
}

func maskHostInspectionEmail(email string) string {
	email = strings.TrimSpace(email)
	parts := strings.Split(email, "@")
	if len(parts) != 2 || parts[0] == "" {
		return email
	}
	name := parts[0]
	if len(name) <= 2 {
		return name[:1] + "***@" + parts[1]
	}
	return name[:2] + "***@" + parts[1]
}

func hostInspectionEmailLogJSON(value any) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func hostInspectionEmailLogVO(log *HostInspectionEmailLog) *HostInspectionEmailLogVO {
	if log == nil {
		return nil
	}
	var channelIDs []uint
	var receiverEmails []string
	var files []string
	_ = json.Unmarshal([]byte(log.ChannelIDsJSON), &channelIDs)
	_ = json.Unmarshal([]byte(log.ReceiverEmailsMaskedJSON), &receiverEmails)
	_ = json.Unmarshal([]byte(log.AttachmentFilesJSON), &files)
	return &HostInspectionEmailLogVO{
		ID:                   log.ID,
		SourceType:           log.SourceType,
		TargetType:           log.TargetType,
		ReportID:             log.ReportID,
		BatchID:              log.BatchID,
		ScheduleID:           log.ScheduleID,
		Subject:              log.Subject,
		ChannelIDs:           channelIDs,
		ReceiverCount:        log.ReceiverCount,
		ReceiverEmailsMasked: receiverEmails,
		AttachmentFormat:     log.AttachmentFormat,
		AttachmentScope:      log.AttachmentScope,
		AttachmentFiles:      files,
		Status:               log.Status,
		ErrorMessage:         log.ErrorMessage,
		CreatedByName:        log.CreatedByName,
		SentAt:               formatTimePtr(log.SentAt),
		CreatedAt:            formatInspectionTime(log.CreatedAt),
	}
}
