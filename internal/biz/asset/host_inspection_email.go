package asset

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	appLogger "github.com/ydcloud-dy/opshub/pkg/logger"
	"go.uber.org/zap"
)

const hostInspectionEmailAttachmentMaxBytes = 20 * 1024 * 1024

type HostInspectionEmailUseCase struct {
	inspectionUC *HostInspectionUseCase
	dispatcher   HostInspectionAlertDispatcher
}

func NewHostInspectionEmailUseCase(inspectionUC *HostInspectionUseCase, dispatcher HostInspectionAlertDispatcher) *HostInspectionEmailUseCase {
	return &HostInspectionEmailUseCase{
		inspectionUC: inspectionUC,
		dispatcher:   dispatcher,
	}
}

func (uc *HostInspectionEmailUseCase) EmailReport(ctx context.Context, reportID uint, req HostInspectionEmailRequest) (*HostInspectionEmailResultVO, error) {
	if uc == nil || uc.inspectionUC == nil {
		return nil, errors.New("主机巡检用例未配置")
	}
	report, err := uc.inspectionUC.GetReportRaw(ctx, reportID)
	if err != nil {
		return nil, err
	}
	if report == nil || !isTerminalHostInspectionStatus(report.Status) {
		return nil, errors.New("巡检报告完成后才能发送邮件")
	}
	receivers, err := normalizeHostInspectionDirectEmails(req.ReceiverEmails)
	if err != nil {
		return nil, err
	}
	emailChannelIDs, err := uc.resolveManualEmailChannelIDs(req.ChannelIDs)
	if err != nil {
		return nil, err
	}
	format := normalizeHostInspectionEmailAttachmentFormat(req.Format)
	data, filename, err := uc.exportReport(ctx, reportID, format)
	if err != nil {
		return nil, err
	}
	if len(data) > hostInspectionEmailAttachmentMaxBytes {
		return nil, errors.New("附件超过大小限制")
	}
	body := strings.TrimSpace(req.Body)
	if body == "" {
		body = fmt.Sprintf("报告编号：%s\n主机：%s\n状态：%s", report.ReportNo, firstNonEmptyString(report.HostIPSnapshot, report.HostNameSnapshot), inspectionStatusText(report.Status))
	}
	subject := strings.TrimSpace(req.Subject)
	if subject == "" {
		subject = fmt.Sprintf("%s 主机巡检报告 - %s - %s", hostInspectionReportBrand, firstNonEmptyString(report.HostIPSnapshot, report.HostNameSnapshot), report.ReportNo)
	}
	attachments := []HostInspectionEmailAttachment{{
		Filename:    filename,
		ContentType: hostInspectionAttachmentContentType(format),
		Data:        data,
	}}
	message := HostInspectionScheduleAlertMessage{
		AlertType:      "host_inspection_report_email",
		ResourceType:   "host_inspection_report",
		ResourceID:     report.ID,
		ResourceName:   report.ReportNo,
		ResourceTarget: firstNonEmptyString(report.HostIPSnapshot, report.HostNameSnapshot),
		Metric:         "host_inspection_report_status",
		Severity:       hostInspectionScheduleSeverity(report.Status),
		Status:         report.Status,
		SubjectText:    subject,
		Message:        body,
		DirectEmails:   receivers,
		Timestamp:      time.Now().Format("2006-01-02 15:04:05"),
		Attachments:    attachments,
	}
	logReq := req
	logReq.ChannelIDs = emailChannelIDs
	emailLog, logErr := uc.createEmailLog(ctx, buildHostInspectionEmailLog(logReq, HostInspectionEmailLogTargetReport, report.ID, 0, 0, subject, receivers, attachments, HostInspectionEmailLogSourceManual, "single_report"))
	if logErr != nil {
		return nil, logErr
	}
	dispatchResult, err := uc.dispatcher.Dispatch(message, emailChannelIDs...)
	if err != nil {
		uc.finishEmailLog(ctx, emailLog, HostInspectionEmailLogStatusFailed, err)
		return nil, err
	}
	uc.finishEmailLog(ctx, emailLog, HostInspectionEmailLogStatusSuccess, nil)
	return &HostInspectionEmailResultVO{
		ChannelSummary: dispatchResult,
		ReceiverCount:  len(receivers),
		Filename:       filename,
		Format:         format,
		Message:        dispatchResult,
	}, nil
}

func (uc *HostInspectionEmailUseCase) EmailBatch(ctx context.Context, batchID uint, req HostInspectionEmailRequest) (*HostInspectionEmailResultVO, error) {
	if uc == nil || uc.inspectionUC == nil {
		return nil, errors.New("主机巡检用例未配置")
	}
	batch, err := uc.inspectionUC.GetBatchRaw(ctx, batchID)
	if err != nil {
		return nil, err
	}
	if batch == nil || !isTerminalHostInspectionStatus(batch.Status) {
		return nil, errors.New("批量巡检完成后才能发送邮件")
	}
	receivers, err := normalizeHostInspectionDirectEmails(req.ReceiverEmails)
	if err != nil {
		return nil, err
	}
	emailChannelIDs, err := uc.resolveManualEmailChannelIDs(req.ChannelIDs)
	if err != nil {
		return nil, err
	}
	format := normalizeHostInspectionEmailAttachmentFormat(req.Format)
	scope := firstNonEmptyString(req.ReportScope, HostInspectionEmailReportScopeBatchSummary)
	var data []byte
	var filename string
	contentType := hostInspectionAttachmentContentType(format)
	switch scope {
	case HostInspectionEmailReportScopeBatchSummary:
		data, filename, err = uc.exportBatch(ctx, batchID, format)
	case HostInspectionEmailReportScopeSingleReportsZip, HostInspectionEmailReportScopeBatchSummaryAndSingleZip:
		data, filename, err = uc.inspectionUC.ExportBatchArchive(ctx, batchID, format, scope == HostInspectionEmailReportScopeBatchSummaryAndSingleZip)
		contentType = "application/zip"
	default:
		return nil, errors.New("当前支持汇总报告、单机详细报告或全部报告")
	}
	if err != nil {
		return nil, err
	}
	if len(data) > hostInspectionEmailAttachmentMaxBytes {
		return nil, errors.New("附件超过大小限制")
	}
	siteLabel := extractSiteBatchTitleSuffix(batch.BatchName)
	if siteLabel == "" && uc.inspectionUC.repo != nil {
		if batchItems, itemErr := uc.inspectionUC.repo.GetBatchItems(ctx, batchID); itemErr == nil {
			siteLabel = formatSiteGatewaySummaryLabel(collectBatchItemModelSiteGatewayNames(batchItems))
		}
	}
	body := strings.TrimSpace(req.Body)
	if body == "" {
		if siteLabel != "" {
			body = fmt.Sprintf("批次编号：%s\n站点网关：%s\n状态：%s\n主机总数：%d", batch.BatchNo, siteLabel, inspectionStatusText(batch.Status), batch.TotalHosts)
		} else {
			body = fmt.Sprintf("批次编号：%s\n状态：%s\n主机总数：%d", batch.BatchNo, inspectionStatusText(batch.Status), batch.TotalHosts)
		}
	}
	subject := strings.TrimSpace(req.Subject)
	if subject == "" {
		if siteLabel != "" {
			subject = fmt.Sprintf("%s 主机巡检汇总报告（%s）- %s", hostInspectionReportBrand, siteLabel, batch.BatchNo)
		} else {
			subject = fmt.Sprintf("%s 主机巡检汇总报告 - %s", hostInspectionReportBrand, batch.BatchNo)
		}
	}
	attachments := []HostInspectionEmailAttachment{{
		Filename:    filename,
		ContentType: contentType,
		Data:        data,
	}}
	message := HostInspectionScheduleAlertMessage{
		AlertType:      "host_inspection_batch_email",
		ResourceType:   "host_inspection_batch",
		ResourceID:     batch.ID,
		ResourceName:   batch.BatchNo,
		ResourceTarget: batch.BatchNo,
		Metric:         "host_inspection_batch_status",
		Severity:       hostInspectionScheduleSeverity(batch.Status),
		Status:         batch.Status,
		SubjectText:    subject,
		Message:        body,
		DirectEmails:   receivers,
		Timestamp:      time.Now().Format("2006-01-02 15:04:05"),
		Attachments:    attachments,
	}
	logReq := req
	logReq.ChannelIDs = emailChannelIDs
	emailLog, logErr := uc.createEmailLog(ctx, buildHostInspectionEmailLog(logReq, HostInspectionEmailLogTargetBatch, 0, batch.ID, 0, subject, receivers, attachments, HostInspectionEmailLogSourceManual, scope))
	if logErr != nil {
		return nil, logErr
	}
	dispatchResult, err := uc.dispatcher.Dispatch(message, emailChannelIDs...)
	if err != nil {
		uc.finishEmailLog(ctx, emailLog, HostInspectionEmailLogStatusFailed, err)
		return nil, err
	}
	uc.finishEmailLog(ctx, emailLog, HostInspectionEmailLogStatusSuccess, nil)
	return &HostInspectionEmailResultVO{
		ChannelSummary: dispatchResult,
		ReceiverCount:  len(receivers),
		Filename:       filename,
		Format:         format,
		Message:        dispatchResult,
	}, nil
}

func (uc *HostInspectionEmailUseCase) createEmailLog(ctx context.Context, log *HostInspectionEmailLog) (*HostInspectionEmailLog, error) {
	if uc == nil || uc.inspectionUC == nil || uc.inspectionUC.repo == nil || log == nil {
		return log, nil
	}
	if err := uc.inspectionUC.repo.CreateEmailLog(ctx, log); err != nil {
		return nil, err
	}
	return log, nil
}

func (uc *HostInspectionEmailUseCase) finishEmailLog(ctx context.Context, log *HostInspectionEmailLog, status string, err error) {
	if log == nil || uc == nil || uc.inspectionUC == nil || uc.inspectionUC.repo == nil {
		return
	}
	now := time.Now()
	log.Status = status
	log.SentAt = &now
	if err != nil {
		log.ErrorMessage = err.Error()
	}
	updateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if updateErr := uc.inspectionUC.repo.UpdateEmailLog(updateCtx, log); updateErr != nil {
		appLogger.Warn("更新主机巡检邮件发送记录失败", zap.Error(updateErr))
	}
}

func buildHostInspectionEmailLog(req HostInspectionEmailRequest, targetType string, reportID, batchID, scheduleID uint, subject string, receivers []string, attachments []HostInspectionEmailAttachment, source string, scope string) *HostInspectionEmailLog {
	files := make([]string, 0, len(attachments))
	for _, item := range attachments {
		files = append(files, item.Filename)
	}
	masked := make([]string, 0, len(receivers))
	for _, email := range receivers {
		masked = append(masked, maskHostInspectionEmail(email))
	}
	return &HostInspectionEmailLog{
		SourceType:               source,
		TargetType:               targetType,
		ReportID:                 reportID,
		BatchID:                  batchID,
		ScheduleID:               scheduleID,
		Subject:                  subject,
		ChannelIDsJSON:           hostInspectionEmailLogJSON(req.ChannelIDs),
		ReceiverCount:            len(receivers),
		ReceiverEmailsMaskedJSON: hostInspectionEmailLogJSON(masked),
		AttachmentFormat:         normalizeHostInspectionEmailAttachmentFormat(req.Format),
		AttachmentScope:          scope,
		AttachmentFilesJSON:      hostInspectionEmailLogJSON(files),
		Status:                   HostInspectionEmailLogStatusPending,
		CreatedBy:                req.OperatorID,
		CreatedByName:            req.OperatorName,
	}
}

func (uc *HostInspectionEmailUseCase) exportReport(ctx context.Context, reportID uint, format string) ([]byte, string, error) {
	switch normalizeHostInspectionEmailAttachmentFormat(format) {
	case "xlsx":
		return uc.inspectionUC.ExportReportXLSX(ctx, reportID)
	case "pdf":
		return uc.inspectionUC.ExportReportPDF(ctx, reportID)
	default:
		return uc.inspectionUC.ExportReportDOCX(ctx, reportID)
	}
}

func (uc *HostInspectionEmailUseCase) exportBatch(ctx context.Context, batchID uint, format string) ([]byte, string, error) {
	switch normalizeHostInspectionEmailAttachmentFormat(format) {
	case "xlsx":
		return uc.inspectionUC.ExportBatchXLSX(ctx, batchID)
	case "pdf":
		return uc.inspectionUC.ExportBatchPDF(ctx, batchID)
	default:
		return uc.inspectionUC.ExportBatchDOCX(ctx, batchID)
	}
}

func (uc *HostInspectionEmailUseCase) buildBatchSingleReportZipAttachment(ctx context.Context, batch *HostInspectionBatch, format string) (HostInspectionEmailAttachment, error) {
	if uc == nil || uc.inspectionUC == nil || uc.inspectionUC.repo == nil {
		return HostInspectionEmailAttachment{}, errors.New("主机巡检用例未配置")
	}
	if batch == nil || batch.ID == 0 {
		return HostInspectionEmailAttachment{}, errors.New("巡检批次不存在")
	}
	data, filename, err := uc.inspectionUC.ExportBatchArchive(ctx, batch.ID, format, false)
	if err != nil {
		return HostInspectionEmailAttachment{}, err
	}
	if len(data) > hostInspectionEmailAttachmentMaxBytes {
		return HostInspectionEmailAttachment{}, errors.New("附件超过大小限制")
	}
	return HostInspectionEmailAttachment{
		Filename:    filename,
		ContentType: "application/zip",
		Data:        data,
	}, nil
}

func hostInspectionSingleReportZipEntryName(item *HostInspectionBatchItem, filename string, format string) string {
	reportFilename := sanitizeArchivePathSegment(filename)
	if reportFilename == "" {
		reportFilename = fmt.Sprintf("report-%d.%s", item.ReportID, normalizeHostInspectionEmailAttachmentFormat(format))
	}
	hostPrefix := sanitizeArchivePathSegment(firstNonEmptyString(item.HostIPSnapshot, item.HostNameSnapshot))
	if hostPrefix == "" {
		return reportFilename
	}
	return fmt.Sprintf("%s-%s", hostPrefix, reportFilename)
}

func uniqueHostInspectionZipEntryName(name string, seen map[string]struct{}) string {
	if name == "" {
		name = "report"
	}
	for suffix := 1; ; suffix++ {
		candidate := name
		if suffix > 1 {
			dot := strings.LastIndex(name, ".")
			if dot <= 0 {
				candidate = fmt.Sprintf("%s-%d", name, suffix)
			} else {
				candidate = fmt.Sprintf("%s-%d%s", name[:dot], suffix, name[dot:])
			}
		}
		if _, ok := seen[candidate]; ok {
			continue
		}
		seen[candidate] = struct{}{}
		return candidate
	}
}

func normalizeHostInspectionDirectEmails(values []string) ([]string, error) {
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		address, err := mail.ParseAddress(value)
		if err != nil || address == nil || strings.TrimSpace(address.Address) == "" {
			return nil, errors.New("邮箱地址格式不正确")
		}
		email := strings.ToLower(strings.TrimSpace(address.Address))
		if _, ok := seen[email]; ok {
			continue
		}
		seen[email] = struct{}{}
		result = append(result, email)
	}
	if len(result) == 0 {
		return nil, nil
	}
	return result, nil
}

func (uc *HostInspectionEmailUseCase) resolveManualEmailChannelIDs(channelIDs []uint) ([]uint, error) {
	selectedIDs := normalizeHostInspectionScheduleChannelIDs(channelIDs)
	if len(selectedIDs) == 0 {
		return nil, errors.New("请至少选择一个邮件通道")
	}
	if uc.dispatcher == nil {
		return nil, errors.New("邮件发送器未配置")
	}
	emailChannelIDs, err := uc.dispatcher.EmailChannelIDs(selectedIDs...)
	if err != nil {
		return nil, err
	}
	emailChannelIDs = normalizeHostInspectionScheduleChannelIDs(emailChannelIDs)
	if len(emailChannelIDs) == 0 || !sameHostInspectionUintSet(selectedIDs, emailChannelIDs) {
		return nil, errors.New("请选择启用的邮件通道")
	}
	return emailChannelIDs, nil
}

func sameHostInspectionUintSet(left, right []uint) bool {
	if len(left) != len(right) {
		return false
	}
	rightSet := make(map[uint]struct{}, len(right))
	for _, id := range right {
		rightSet[id] = struct{}{}
	}
	for _, id := range left {
		if _, ok := rightSet[id]; !ok {
			return false
		}
	}
	return true
}
