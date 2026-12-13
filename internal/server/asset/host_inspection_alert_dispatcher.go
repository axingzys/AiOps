package asset

import (
	"context"
	"strings"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	monitormodel "github.com/ydcloud-dy/opshub/plugins/monitor/model"
	monitorservice "github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"gorm.io/gorm"
)

type hostInspectionScheduleAlertDispatcher struct {
	db *gorm.DB
}

func newHostInspectionScheduleAlertDispatcher(db *gorm.DB) assetbiz.HostInspectionAlertDispatcher {
	return &hostInspectionScheduleAlertDispatcher{db: db}
}

func (d *hostInspectionScheduleAlertDispatcher) SupportsEmail(channelIDs ...uint) (bool, error) {
	if d == nil || d.db == nil {
		return false, nil
	}
	query := d.emailChannelQuery(channelIDs...)
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func (d *hostInspectionScheduleAlertDispatcher) EmailChannelIDs(channelIDs ...uint) ([]uint, error) {
	if d == nil || d.db == nil {
		return nil, nil
	}
	var ids []uint
	if err := d.emailChannelQuery(channelIDs...).Order("id ASC").Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

func (d *hostInspectionScheduleAlertDispatcher) emailChannelQuery(channelIDs ...uint) *gorm.DB {
	query := d.db.Model(&monitormodel.AlertChannel{}).Where("enabled = ? AND channel_type = ?", true, "email")
	if len(channelIDs) > 0 {
		query = query.Where("id IN ?", channelIDs)
	}
	return query
}

func (d *hostInspectionScheduleAlertDispatcher) Dispatch(message assetbiz.HostInspectionScheduleAlertMessage, channelIDs ...uint) (string, error) {
	if d == nil || d.db == nil {
		return "", nil
	}

	converted := convertHostInspectionScheduleAlertMessage(message)

	channelSummary, err := monitorservice.NewAlertDispatcher(d.db).Dispatch(converted, channelIDs...)
	status := "success"
	errorMsg := ""
	if err != nil {
		status = "failed"
		errorMsg = err.Error()
	}
	if logErr := d.writeAlertLog(context.Background(), message, channelSummary, status, errorMsg); logErr != nil && err == nil {
		return channelSummary, logErr
	}
	return channelSummary, err
}

func convertHostInspectionScheduleAlertMessage(message assetbiz.HostInspectionScheduleAlertMessage) monitorservice.AlertMessage {
	return monitorservice.AlertMessage{
		AlertType:      message.AlertType,
		ResourceType:   message.ResourceType,
		ResourceID:     message.ResourceID,
		ResourceName:   message.ResourceName,
		ResourceTarget: message.ResourceTarget,
		Metric:         message.Metric,
		Severity:       message.Severity,
		CurrentValue:   message.CurrentValue,
		ThresholdValue: message.ThresholdValue,
		AlertRuleID:    message.AlertRuleID,
		Domain:         firstNonEmptyAlertField(message.Domain, message.ResourceTarget, message.ResourceName),
		Status:         message.Status,
		Message:        message.Message,
		ResponseTime:   message.ResponseTime,
		SSLExpiry:      message.SSLExpiry,
		Timestamp:      message.Timestamp,
		Inspection:     convertHostInspectionScheduleAlertCardData(message.Inspection),
		Attachments:    convertHostInspectionEmailAttachments(message.Attachments),
		SubjectText:    message.SubjectText,
		DirectEmails:   append([]string(nil), message.DirectEmails...),
	}
}

func convertHostInspectionScheduleAlertCardData(card *assetbiz.HostInspectionScheduleAlertCardData) *monitorservice.HostInspectionScheduleAlertCardData {
	if card == nil {
		return nil
	}
	converted := &monitorservice.HostInspectionScheduleAlertCardData{
		TaskName:             card.TaskName,
		BatchNo:              card.BatchNo,
		Result:               card.Result,
		MetricWindow:         card.MetricWindow,
		Duration:             card.Duration,
		FinishedAt:           card.FinishedAt,
		TotalHosts:           card.TotalHosts,
		SuccessCount:         card.SuccessCount,
		FailedCount:          card.FailedCount,
		RunningCount:         card.RunningCount,
		SkippedCount:         card.SkippedCount,
		HostIPs:              append([]string(nil), card.HostIPs...),
		CriticalCount:        card.CriticalCount,
		HighCount:            card.HighCount,
		WarningCount:         card.WarningCount,
		InfoCount:            card.InfoCount,
		PriorityFindingTotal: card.PriorityFindingTotal,
		FailedHostTotal:      card.FailedHostTotal,
	}
	for _, finding := range card.PriorityFindings {
		converted.PriorityFindings = append(converted.PriorityFindings, monitorservice.HostInspectionScheduleAlertFindingData{
			HostName: finding.HostName,
			HostIP:   finding.HostIP,
			Severity: finding.Severity,
			Title:    finding.Title,
		})
	}
	for _, failed := range card.FailedHosts {
		converted.FailedHosts = append(converted.FailedHosts, monitorservice.HostInspectionScheduleAlertFailedHostData{
			HostName: failed.HostName,
			HostIP:   failed.HostIP,
			Status:   failed.Status,
			Reason:   failed.Reason,
		})
	}
	return converted
}

func convertHostInspectionEmailAttachments(items []assetbiz.HostInspectionEmailAttachment) []monitorservice.EmailAttachment {
	converted := make([]monitorservice.EmailAttachment, 0, len(items))
	for _, item := range items {
		converted = append(converted, monitorservice.EmailAttachment{
			Filename:    item.Filename,
			ContentType: item.ContentType,
			Data:        append([]byte(nil), item.Data...),
		})
	}
	return converted
}

func (d *hostInspectionScheduleAlertDispatcher) writeAlertLog(ctx context.Context, message assetbiz.HostInspectionScheduleAlertMessage, channelSummary, status, errorMsg string) error {
	if d == nil || d.db == nil {
		return nil
	}
	sentAt := time.Now()
	alertLog := &monitormodel.AlertLog{
		AlertType:       message.AlertType,
		ResourceType:    firstNonEmptyAlertField(message.ResourceType, "host_inspection_schedule"),
		ResourceID:      message.ResourceID,
		ResourceName:    message.ResourceName,
		ResourceTarget:  message.ResourceTarget,
		Metric:          message.Metric,
		Severity:        message.Severity,
		CurrentValue:    message.CurrentValue,
		ThresholdValue:  message.ThresholdValue,
		AlertRuleID:     message.AlertRuleID,
		DomainMonitorID: 0,
		Domain:          firstNonEmptyAlertField(message.ResourceTarget, message.ResourceName),
		Status:          status,
		Message:         message.Message,
		ChannelType:     channelSummary,
		ErrorMsg:        errorMsg,
		SentAt:          sentAt,
	}
	return d.db.WithContext(ctx).Create(alertLog).Error
}

func firstNonEmptyAlertField(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
