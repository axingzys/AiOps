package asset

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/internal/conf"
	"gorm.io/gorm"
)

const (
	hostInspectionScheduleDefaultTimezone = "Asia/Shanghai"
	hostInspectionScheduleSkippedStatus   = "skipped"
	hostInspectionScheduleSkipError       = "上一轮定时巡检仍在执行，本次已跳过"

	hostInspectionScheduleNotificationHostLimit    = 10
	hostInspectionScheduleNotificationFindingLimit = 5
	hostInspectionScheduleNotificationFailedLimit  = 5
	hostInspectionReportBrand                      = "opscenter"
)

type HostInspectionScheduleUseCase struct {
	repo            HostInspectionRepo
	hostRepo        HostRepo
	siteGatewayRepo AgentSiteGatewayRepo
	inspectionUC    *HostInspectionUseCase
	cfg             conf.HostInspectionConfig
	dispatcher      HostInspectionAlertDispatcher
	authorizeHost   func(context.Context, uint, uint) bool
	now             func() time.Time
}

func (uc *HostInspectionScheduleUseCase) SetSiteGatewayRepo(repo AgentSiteGatewayRepo) {
	if uc != nil {
		uc.siteGatewayRepo = repo
	}
}

func (uc *HostInspectionScheduleUseCase) ResolveSiteGatewayTargets(ctx context.Context, gatewayIDs []uint, includeSelf *bool) (*SiteGatewayInspectionResolution, error) {
	if uc == nil {
		return nil, errors.New("定时巡检服务未配置")
	}
	return resolveSiteGatewayInspectionTargets(ctx, uc.siteGatewayRepo, uc.hostRepo, gatewayIDs, includeGatewaySelfDefault(includeSelf), uc.currentTime())
}

func (uc *HostInspectionScheduleUseCase) SetHostAuthorization(check func(context.Context, uint, uint) bool) {
	if uc != nil {
		uc.authorizeHost = check
	}
}

// This mirrors monitorservice.AlertMessage without importing monitor/service,
// because that package already imports internal/biz/asset.
type HostInspectionScheduleAlertMessage struct {
	AlertType      string                               `json:"alertType"`
	ResourceType   string                               `json:"resourceType"`
	ResourceID     uint                                 `json:"resourceId"`
	ResourceName   string                               `json:"resourceName"`
	ResourceTarget string                               `json:"resourceTarget"`
	Metric         string                               `json:"metric"`
	Severity       string                               `json:"severity"`
	CurrentValue   *float64                             `json:"currentValue"`
	ThresholdValue *float64                             `json:"thresholdValue"`
	AlertRuleID    *uint                                `json:"alertRuleId"`
	Domain         string                               `json:"domain"`
	Status         string                               `json:"status"`
	SubjectText    string                               `json:"subjectText,omitempty"`
	Message        string                               `json:"message"`
	DirectEmails   []string                             `json:"directEmails,omitempty"`
	ResponseTime   int                                  `json:"responseTime"`
	SSLExpiry      string                               `json:"sslExpiry"`
	Timestamp      string                               `json:"timestamp"`
	Inspection     *HostInspectionScheduleAlertCardData `json:"inspection,omitempty"`
	Attachments    []HostInspectionEmailAttachment      `json:"attachments,omitempty"`
}

type HostInspectionEmailAttachment struct {
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	Data        []byte `json:"-"`
}

type HostInspectionScheduleAlertCardData struct {
	TaskName             string                                      `json:"taskName"`
	BatchNo              string                                      `json:"batchNo"`
	Result               string                                      `json:"result"`
	MetricWindow         string                                      `json:"metricWindow"`
	Duration             string                                      `json:"duration"`
	FinishedAt           string                                      `json:"finishedAt"`
	TotalHosts           int                                         `json:"totalHosts"`
	SuccessCount         int                                         `json:"successCount"`
	FailedCount          int                                         `json:"failedCount"`
	RunningCount         int                                         `json:"runningCount"`
	SkippedCount         int                                         `json:"skippedCount"`
	HostIPs              []string                                    `json:"hostIps"`
	CriticalCount        int                                         `json:"criticalCount"`
	HighCount            int                                         `json:"highCount"`
	WarningCount         int                                         `json:"warningCount"`
	InfoCount            int                                         `json:"infoCount"`
	PriorityFindings     []HostInspectionScheduleAlertFindingData    `json:"priorityFindings"`
	FailedHosts          []HostInspectionScheduleAlertFailedHostData `json:"failedHosts"`
	PriorityFindingTotal int                                         `json:"priorityFindingTotal"`
	FailedHostTotal      int                                         `json:"failedHostTotal"`
}

type HostInspectionScheduleAlertFindingData struct {
	HostName string `json:"hostName"`
	HostIP   string `json:"hostIp"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
}

type HostInspectionScheduleAlertFailedHostData struct {
	HostName string `json:"hostName"`
	HostIP   string `json:"hostIp"`
	Status   string `json:"status"`
	Reason   string `json:"reason"`
}

type HostInspectionAlertDispatcher interface {
	SupportsEmail(channelIDs ...uint) (bool, error)
	EmailChannelIDs(channelIDs ...uint) ([]uint, error)
	Dispatch(message HostInspectionScheduleAlertMessage, channelIDs ...uint) (string, error)
}

func NewHostInspectionScheduleUseCase(
	repo HostInspectionRepo,
	hostRepo HostRepo,
	inspectionUC *HostInspectionUseCase,
	cfg conf.HostInspectionConfig,
	dispatcher HostInspectionAlertDispatcher,
) *HostInspectionScheduleUseCase {
	return &HostInspectionScheduleUseCase{
		repo:         repo,
		hostRepo:     hostRepo,
		inspectionUC: inspectionUC,
		cfg:          cfg,
		dispatcher:   dispatcher,
		now:          time.Now,
	}
}

func (uc *HostInspectionScheduleUseCase) CreateSchedule(ctx context.Context, req HostInspectionScheduleRequest, operator HostInspectionOperator) (*HostInspectionScheduleVO, error) {
	window, err := uc.resolveScheduleWindow(ctx, req, operator.ID)
	if err != nil {
		return nil, err
	}
	req.MetricWindow = window
	schedule, err := uc.buildScheduleFromRequest(ctx, req, operator, nil)
	if err != nil {
		return nil, err
	}
	if err := uc.validateScheduleAutoEmailChannels(schedule); err != nil {
		return nil, err
	}
	if err := uc.repo.CreateSchedule(ctx, schedule); err != nil {
		return nil, err
	}
	return uc.enrichScheduleVO(ctx, schedule), nil
}

func (uc *HostInspectionScheduleUseCase) UpdateSchedule(ctx context.Context, id uint, req HostInspectionScheduleRequest, operator HostInspectionOperator) (*HostInspectionScheduleVO, error) {
	schedule, err := uc.repo.GetScheduleByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := authorizeHostInspectionSchedule(schedule, operator.ID); err != nil {
		return nil, err
	}
	window, err := uc.resolveScheduleWindow(ctx, req, operator.ID)
	if err != nil {
		return nil, err
	}
	req.MetricWindow = window
	updated, err := uc.buildScheduleFromRequest(ctx, req, operator, schedule)
	if err != nil {
		return nil, err
	}
	if err := uc.validateScheduleAutoEmailChannels(updated); err != nil {
		return nil, err
	}
	if err := uc.repo.UpdateSchedule(ctx, updated); err != nil {
		return nil, err
	}
	return uc.enrichScheduleVO(ctx, updated), nil
}

func (uc *HostInspectionScheduleUseCase) resolveScheduleWindow(ctx context.Context, req HostInspectionScheduleRequest, operatorID uint) (string, error) {
	snapshot := DefaultHostInspectionTemplateSnapshot()
	var err error
	if req.TemplateID > 0 {
		if uc.inspectionUC == nil {
			return "", fmt.Errorf("巡检模板服务未配置")
		}
		snapshot, err = uc.inspectionUC.resolveInspectionTemplate(ctx, req.TemplateID, operatorID, req.Categories)
	} else if strings.TrimSpace(req.MetricWindow) == "" && uc.inspectionUC != nil {
		snapshot, err = uc.inspectionUC.loadInspectionTemplateSnapshot(ctx, req.TemplateID, operatorID)
	}
	if err != nil {
		return "", err
	}
	return inspectionTaskWindow(req.MetricWindow, snapshot.ReportWindow), nil
}

func (uc *HostInspectionScheduleUseCase) validateScheduleAutoEmailChannels(schedule *HostInspectionSchedule) error {
	if !hostInspectionScheduleEmailReportEnabled(schedule) {
		return nil
	}
	channelIDs := normalizeHostInspectionScheduleChannelIDs(hostInspectionScheduleUintSlice(schedule.NotifyChannelIDsJSON))
	if len(channelIDs) == 0 {
		return errors.New("自动邮件报告需要选择启用的邮件通道")
	}
	if uc == nil || uc.dispatcher == nil {
		return errors.New("邮件发送器未配置")
	}
	emailChannelIDs, err := uc.dispatcher.EmailChannelIDs(channelIDs...)
	if err != nil {
		return err
	}
	emailChannelIDs = normalizeHostInspectionScheduleChannelIDs(emailChannelIDs)
	if len(emailChannelIDs) == 0 {
		return errors.New("自动邮件报告需要选择启用的邮件通道")
	}
	return nil
}

func (uc *HostInspectionScheduleUseCase) DeleteSchedule(ctx context.Context, id uint, operatorID uint) error {
	schedule, err := uc.repo.GetScheduleByID(ctx, id)
	if err != nil {
		return err
	}
	if err := authorizeHostInspectionSchedule(schedule, operatorID); err != nil {
		return err
	}
	return uc.repo.DeleteSchedule(ctx, id)
}

func (uc *HostInspectionScheduleUseCase) ToggleSchedule(ctx context.Context, id uint, enabled bool, operatorID uint) (*HostInspectionScheduleVO, error) {
	schedule, err := uc.repo.GetScheduleByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := authorizeHostInspectionSchedule(schedule, operatorID); err != nil {
		return nil, err
	}
	schedule.Enabled = enabled
	if enabled {
		nextRunAt, nextErr := NextHostInspectionScheduleRunAt(schedule, uc.currentTime())
		if nextErr != nil {
			return nil, nextErr
		}
		schedule.NextRunAt = &nextRunAt
	} else {
		schedule.NextRunAt = nil
	}
	if err := uc.repo.UpdateSchedule(ctx, schedule); err != nil {
		return nil, err
	}
	return uc.enrichScheduleVO(ctx, schedule), nil
}

func (uc *HostInspectionScheduleUseCase) GetSchedule(ctx context.Context, id uint, operatorID uint) (*HostInspectionScheduleVO, error) {
	schedule, err := uc.repo.GetScheduleByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := authorizeHostInspectionSchedule(schedule, operatorID); err != nil {
		return nil, err
	}
	return uc.enrichScheduleVO(ctx, schedule), nil
}

func (uc *HostInspectionScheduleUseCase) ListSchedules(ctx context.Context, query HostInspectionScheduleQuery) ([]*HostInspectionScheduleVO, int64, error) {
	schedules, total, err := uc.repo.ListSchedules(ctx, query)
	if err != nil {
		return nil, 0, err
	}
	items := make([]*HostInspectionScheduleVO, 0, len(schedules))
	for _, schedule := range schedules {
		items = append(items, uc.enrichScheduleVO(ctx, schedule))
	}
	return items, total, nil
}

func (uc *HostInspectionScheduleUseCase) RunScheduleNow(ctx context.Context, id uint, operator HostInspectionOperator) (*HostInspectionBatchVO, error) {
	schedule, err := uc.repo.GetScheduleByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := authorizeHostInspectionSchedule(schedule, operator.ID); err != nil {
		return nil, err
	}
	now := uc.currentTime().UTC()
	if schedule.LastBatchID > 0 {
		previous, previousErr := uc.repo.GetBatchByID(ctx, schedule.LastBatchID)
		if previousErr != nil && !errors.Is(previousErr, gorm.ErrRecordNotFound) {
			return nil, previousErr
		}
		if previous != nil && isActiveHostInspectionBatch(previous.Status) {
			_ = uc.repo.UpdateScheduleRunResult(ctx, schedule.ID, schedule.LastBatchID, now, schedule.NextRunAt, hostInspectionScheduleSkippedStatus, hostInspectionScheduleSkipError)
			return nil, errors.New(hostInspectionScheduleSkipError)
		}
	}
	batch, err := uc.createScheduleBatch(ctx, schedule, operator)
	if err != nil {
		return nil, err
	}
	if err := uc.repo.UpdateScheduleRunResult(ctx, schedule.ID, batch.ID, now, schedule.NextRunAt, batch.Status, ""); err != nil {
		return nil, err
	}
	return batch, nil
}

func (uc *HostInspectionScheduleUseCase) RunDueOnce(ctx context.Context) (bool, error) {
	now := uc.currentTime().UTC()
	schedule, claimed, err := uc.repo.ClaimDueSchedule(ctx, now)
	if err != nil || !claimed {
		return claimed, err
	}
	nextRunAt, nextErr := NextHostInspectionScheduleRunAt(schedule, now)
	if nextErr != nil {
		_ = uc.repo.UpdateScheduleRunResult(ctx, schedule.ID, schedule.LastBatchID, now, nil, HostInspectionStatusFailed, nextErr.Error())
		return true, nextErr
	}
	if schedule.LastBatchID > 0 {
		previous, previousErr := uc.repo.GetBatchByID(ctx, schedule.LastBatchID)
		if previousErr != nil && !errors.Is(previousErr, gorm.ErrRecordNotFound) {
			_ = uc.repo.UpdateScheduleRunResult(ctx, schedule.ID, schedule.LastBatchID, now, &nextRunAt, HostInspectionStatusFailed, previousErr.Error())
			return true, previousErr
		}
		if previous != nil && isActiveHostInspectionBatch(previous.Status) {
			_ = uc.repo.UpdateScheduleRunResult(ctx, schedule.ID, schedule.LastBatchID, now, &nextRunAt, hostInspectionScheduleSkippedStatus, hostInspectionScheduleSkipError)
			return true, nil
		}
	}
	batch, runErr := uc.createScheduleBatch(ctx, schedule, HostInspectionOperator{
		ID:       schedule.CreatedBy,
		Username: firstNonEmptyString(schedule.CreatedByName, "system-inspection-scheduler"),
	})
	if runErr != nil {
		_ = uc.repo.UpdateScheduleRunResult(ctx, schedule.ID, 0, now, &nextRunAt, HostInspectionStatusFailed, runErr.Error())
		return true, runErr
	}
	_ = uc.repo.UpdateScheduleRunResult(ctx, schedule.ID, batch.ID, now, &nextRunAt, batch.Status, "")
	return true, nil
}

func (uc *HostInspectionScheduleUseCase) DispatchCompletedNotificationsOnce(ctx context.Context) (bool, error) {
	if repo, ok := uc.repo.(HostInspectionDeliveryRepo); ok {
		return uc.dispatchDeliveryOnce(ctx, repo)
	}
	schedules, err := uc.repo.ListCompletedUnnotifiedSchedules(ctx, 1)
	if err != nil {
		return false, err
	}
	if len(schedules) == 0 || schedules[0] == nil {
		return false, nil
	}
	schedule := schedules[0]
	batch, err := uc.repo.GetBatchByID(ctx, schedule.LastBatchID)
	if err != nil {
		_ = uc.repo.UpdateScheduleNotifyResult(ctx, schedule.ID, schedule.LastBatchID, HostInspectionStatusFailed, err.Error())
		return true, err
	}
	if err := uc.syncScheduleFinalBatchStatus(ctx, schedule, batch); err != nil {
		return true, err
	}
	autoEmailDue := hostInspectionScheduleShouldAutoEmailReport(schedule, batch.Status)
	generalNotifyDue := schedule != nil && schedule.NotifyEnabled && hostInspectionScheduleShouldNotifyStatus(schedule, batch.Status)
	if !autoEmailDue && !generalNotifyDue {
		_ = uc.repo.UpdateScheduleNotifyResult(ctx, schedule.ID, batch.ID, HostInspectionStatusSuccess, hostInspectionScheduleSkippedStatus)
		return true, nil
	}
	if uc.inspectionUC == nil {
		err := fmt.Errorf("主机巡检用例未配置")
		_ = uc.repo.UpdateScheduleNotifyResult(ctx, schedule.ID, batch.ID, HostInspectionStatusFailed, err.Error())
		return true, err
	}
	summary, err := uc.inspectionUC.BuildBatchSummary(ctx, batch.ID)
	if err != nil {
		_ = uc.repo.UpdateScheduleNotifyResult(ctx, schedule.ID, batch.ID, HostInspectionStatusFailed, err.Error())
		return true, err
	}
	if uc.dispatcher == nil {
		err := fmt.Errorf("告警发送器未配置")
		_ = uc.repo.UpdateScheduleNotifyResult(ctx, schedule.ID, batch.ID, HostInspectionStatusFailed, err.Error())
		return true, err
	}
	channelIDs := hostInspectionScheduleUintSlice(schedule.NotifyChannelIDsJSON)
	emailChannelIDs := []uint(nil)
	message := uc.buildHostInspectionScheduleAlertMessage(schedule, batch, summary)
	attachmentScope := ""
	if autoEmailDue {
		message.SubjectText = buildHostInspectionScheduleEmailSubject(schedule, batch)
		if len(channelIDs) == 0 {
			err := fmt.Errorf("未配置启用的邮件通道")
			_ = uc.repo.UpdateScheduleNotifyResult(ctx, schedule.ID, batch.ID, HostInspectionStatusFailed, err.Error())
			return true, err
		}
		emailIDs, err := uc.dispatcher.EmailChannelIDs(channelIDs...)
		if err != nil {
			_ = uc.repo.UpdateScheduleNotifyResult(ctx, schedule.ID, batch.ID, HostInspectionStatusFailed, err.Error())
			return true, err
		}
		emailChannelIDs = emailIDs
		if len(emailChannelIDs) == 0 {
			err := fmt.Errorf("未配置启用的邮件通道")
			_ = uc.repo.UpdateScheduleNotifyResult(ctx, schedule.ID, batch.ID, HostInspectionStatusFailed, err.Error())
			return true, err
		}
		attachments, scope, err := uc.buildScheduleEmailReportAttachments(ctx, schedule, batch)
		if err != nil {
			_ = uc.repo.UpdateScheduleNotifyResult(ctx, schedule.ID, batch.ID, HostInspectionStatusFailed, err.Error())
			return true, err
		}
		message.Attachments = attachments
		message.DirectEmails = hostInspectionScheduleEmailReceivers(schedule)
		attachmentScope = scope
	} else {
		supportsEmail, err := uc.dispatcher.SupportsEmail(channelIDs...)
		if err != nil {
			_ = uc.repo.UpdateScheduleNotifyResult(ctx, schedule.ID, batch.ID, HostInspectionStatusFailed, err.Error())
			return true, err
		}
		if supportsEmail {
			attachments, err := uc.buildScheduleEmailAttachment(ctx, schedule, batch)
			if err != nil {
				_ = uc.repo.UpdateScheduleNotifyResult(ctx, schedule.ID, batch.ID, HostInspectionStatusFailed, err.Error())
				return true, err
			}
			message.Attachments = attachments
		}
	}
	dispatchChannelIDs := channelIDs
	if autoEmailDue && !generalNotifyDue {
		dispatchChannelIDs = emailChannelIDs
	}
	var emailLog *HostInspectionEmailLog
	if autoEmailDue {
		emailLog = buildHostInspectionScheduleEmailLog(schedule, batch, emailChannelIDs, message.SubjectText, message.DirectEmails, message.Attachments, attachmentScope)
		if err := uc.repo.CreateEmailLog(ctx, emailLog); err != nil {
			_ = uc.repo.UpdateScheduleNotifyResult(ctx, schedule.ID, batch.ID, HostInspectionStatusFailed, err.Error())
			return true, err
		}
	}
	if _, err := uc.dispatcher.Dispatch(message, dispatchChannelIDs...); err != nil {
		errorMessage := err.Error()
		if logErr := uc.finishScheduleEmailLog(ctx, emailLog, HostInspectionEmailLogStatusFailed, err); logErr != nil {
			errorMessage = fmt.Sprintf("%s；邮件日志更新失败：%s", errorMessage, logErr.Error())
		}
		_ = uc.repo.UpdateScheduleNotifyResult(ctx, schedule.ID, batch.ID, HostInspectionStatusFailed, errorMessage)
		return true, err
	}
	if err := uc.finishScheduleEmailLog(ctx, emailLog, HostInspectionEmailLogStatusSuccess, nil); err != nil {
		_ = uc.repo.UpdateScheduleNotifyResult(ctx, schedule.ID, batch.ID, HostInspectionStatusFailed, err.Error())
		return true, err
	}
	_ = uc.repo.UpdateScheduleNotifyResult(ctx, schedule.ID, batch.ID, HostInspectionStatusSuccess, "")
	return true, nil
}

func (uc *HostInspectionScheduleUseCase) syncScheduleFinalBatchStatus(ctx context.Context, schedule *HostInspectionSchedule, batch *HostInspectionBatch) error {
	if schedule == nil || batch == nil {
		return nil
	}
	lastRunAt := uc.currentTime().UTC()
	if schedule.LastRunAt != nil {
		lastRunAt = schedule.LastRunAt.UTC()
	} else if batch.FinishedAt != nil {
		lastRunAt = batch.FinishedAt.UTC()
	}
	return uc.repo.UpdateScheduleRunResult(ctx, schedule.ID, batch.ID, lastRunAt, schedule.NextRunAt, batch.Status, batch.ErrorMessage)
}

func (uc *HostInspectionScheduleUseCase) ListScheduleRuns(ctx context.Context, scheduleID uint, query HostInspectionBatchQuery, operatorID uint) ([]*HostInspectionBatchVO, int64, error) {
	schedule, err := uc.repo.GetScheduleByID(ctx, scheduleID)
	if err != nil {
		return nil, 0, err
	}
	if err := authorizeHostInspectionSchedule(schedule, operatorID); err != nil {
		return nil, 0, err
	}
	batches, total, err := uc.repo.ListBatchesByScheduleID(ctx, scheduleID, query)
	if err != nil {
		return nil, 0, err
	}
	items := make([]*HostInspectionBatchVO, 0, len(batches))
	for _, batch := range batches {
		items = append(items, toBatchVO(batch, nil))
	}
	return items, total, nil
}

func (uc *HostInspectionScheduleUseCase) buildScheduleFromRequest(ctx context.Context, req HostInspectionScheduleRequest, operator HostInspectionOperator, existing *HostInspectionSchedule) (*HostInspectionSchedule, error) {
	name := trimHostInspectionScheduleName(req.Name)
	if name == "" {
		return nil, fmt.Errorf("定时巡检名称不能为空")
	}
	siteGatewayIDs := normalizeSiteGatewayIDs(req.SiteGatewayIDs)
	targetType, err := normalizeScheduleTargetType(req.TargetType, siteGatewayIDs)
	if err != nil {
		return nil, err
	}
	includeGatewaySelf := includeGatewaySelfDefault(req.IncludeGatewaySelf)
	var hostIDs []uint
	effectiveHostCount := 0
	if targetType == HostInspectionScheduleTargetSiteGateways {
		if len(siteGatewayIDs) == 0 {
			return nil, fmt.Errorf("按站点网关巡检至少选择一个站点网关")
		}
		if uc.siteGatewayRepo != nil {
			resolved, resolveErr := resolveSiteGatewayInspectionTargets(ctx, uc.siteGatewayRepo, uc.hostRepo, siteGatewayIDs, includeGatewaySelf, uc.currentTime())
			if resolveErr != nil {
				return nil, resolveErr
			}
			if len(resolved.MissingGateways) > 0 {
				return nil, fmt.Errorf("所选站点网关不存在")
			}
			effectiveHostCount = len(resolved.HostIDs)
		}
	} else {
		hostIDs = normalizeHostInspectionScheduleHostIDs(req.HostIDs)
		if len(hostIDs) == 0 {
			return nil, fmt.Errorf("定时巡检至少选择一台主机")
		}
		effectiveHostCount = len(hostIDs)
	}
	window := normalizeInspectionWindow(req.MetricWindow, true)
	if isExtendedInspectionWindow(window) && effectiveHostCount > hostInspectionExtendedWindowMaxHosts {
		return nil, fmt.Errorf("批量巡检超过 %d 台时数据范围最多支持 24 小时", hostInspectionExtendedWindowMaxHosts)
	}
	concurrency := req.Concurrency
	if concurrency <= 0 {
		concurrency = uc.cfg.GetDefaultBatchConcurrency()
	}
	if maxConcurrency := uc.cfg.GetMaxBatchConcurrency(); concurrency > maxConcurrency {
		concurrency = maxConcurrency
	}
	timezone := strings.TrimSpace(req.Timezone)
	if timezone == "" {
		timezone = hostInspectionScheduleDefaultTimezone
	}
	req.ScheduleType = strings.TrimSpace(req.ScheduleType)
	req.ScheduleTime = strings.TrimSpace(req.ScheduleTime)
	req.CronExpr = strings.TrimSpace(req.CronExpr)
	cronExpr, err := BuildHostInspectionScheduleCronExpr(req)
	if err != nil {
		return nil, err
	}
	weekdays, err := hostInspectionScheduleWeekdaysForStorage(req)
	if err != nil {
		return nil, err
	}

	var previousEmailAttachmentEnabled *bool
	var previousEmailReportEnabled *bool
	var previousEmailReceiverEmailsJSON string
	schedule := existing
	if existing != nil {
		previousEmailAttachmentEnabled = existing.NotifyEmailAttachmentEnabled
		previousEmailReportEnabled = existing.NotifyEmailReportEnabled
		previousEmailReceiverEmailsJSON = existing.NotifyEmailReceiverEmailsJSON
	}
	if schedule == nil {
		schedule = &HostInspectionSchedule{
			CreatedBy:     operator.ID,
			CreatedByName: operator.Username,
		}
	}
	schedule.Name = name
	schedule.Enabled = req.Enabled
	schedule.TargetType = targetType
	if targetType == HostInspectionScheduleTargetSiteGateways {
		schedule.HostIDsJSON = "[]"
		schedule.TargetScopeJSON = encodeScheduleTargetScope(siteGatewayIDs, includeGatewaySelf)
	} else {
		schedule.HostIDsJSON = hostInspectionScheduleJSON(hostIDs)
		schedule.TargetScopeJSON = ""
	}
	if len(req.Categories) > 0 {
		if _, err := normalizeInspectionCategories(req.Categories, false); err != nil {
			return nil, err
		}
	}
	schedule.TemplateID = req.TemplateID
	schedule.CategoriesJSON = hostInspectionScheduleJSON(req.Categories)
	schedule.CollectMode = HostInspectionModeQuick
	schedule.MetricWindow = window
	schedule.Concurrency = concurrency
	schedule.ScheduleType = req.ScheduleType
	schedule.ScheduleTime = req.ScheduleTime
	schedule.WeekdaysJSON = hostInspectionScheduleJSON(weekdays)
	schedule.CronExpr = cronExpr
	schedule.Timezone = timezone
	schedule.OverlapPolicy = HostInspectionScheduleOverlapSkip
	schedule.Remark = strings.TrimSpace(req.Remark)
	schedule.NotifyEnabled = req.NotifyEnabled
	schedule.NotifyChannelIDsJSON = hostInspectionScheduleJSON(normalizeHostInspectionScheduleChannelIDs(req.NotifyChannelIDs))
	schedule.NotifyStatusesJSON = hostInspectionScheduleJSON(normalizeHostInspectionScheduleNotifyStatuses(req.NotifyStatuses))
	switch {
	case req.NotifyEmailAttachmentEnabled != nil:
		schedule.NotifyEmailAttachmentEnabled = hostInspectionBoolPtr(*req.NotifyEmailAttachmentEnabled)
	case existing == nil:
		schedule.NotifyEmailAttachmentEnabled = hostInspectionBoolPtr(true)
	default:
		schedule.NotifyEmailAttachmentEnabled = previousEmailAttachmentEnabled
	}
	switch {
	case req.NotifyEmailAttachmentFormat != nil:
		schedule.NotifyEmailAttachmentFormat = normalizeHostInspectionEmailAttachmentFormat(*req.NotifyEmailAttachmentFormat)
	case existing != nil:
		schedule.NotifyEmailAttachmentFormat = normalizeHostInspectionEmailAttachmentFormat(existing.NotifyEmailAttachmentFormat)
	default:
		schedule.NotifyEmailAttachmentFormat = normalizeHostInspectionEmailAttachmentFormat("")
	}
	switch {
	case req.NotifyEmailReportEnabled != nil:
		schedule.NotifyEmailReportEnabled = hostInspectionBoolPtr(*req.NotifyEmailReportEnabled)
	case existing == nil:
		schedule.NotifyEmailReportEnabled = hostInspectionBoolPtr(false)
	default:
		schedule.NotifyEmailReportEnabled = previousEmailReportEnabled
	}
	switch {
	case len(req.NotifyEmailReportStatuses) > 0:
		schedule.NotifyEmailReportStatusesJSON = hostInspectionScheduleJSON(normalizeHostInspectionEmailReportStatuses(req.NotifyEmailReportStatuses))
	case existing != nil && len(hostInspectionScheduleRawStringSlice(existing.NotifyEmailReportStatusesJSON)) > 0:
		schedule.NotifyEmailReportStatusesJSON = hostInspectionScheduleJSON(normalizeHostInspectionEmailReportStatuses(hostInspectionScheduleRawStringSlice(existing.NotifyEmailReportStatusesJSON)))
	default:
		schedule.NotifyEmailReportStatusesJSON = hostInspectionScheduleJSON(normalizeHostInspectionEmailReportStatuses(nil))
	}
	switch {
	case req.NotifyEmailReportScope != nil:
		schedule.NotifyEmailReportScope = normalizeHostInspectionEmailReportScope(*req.NotifyEmailReportScope)
	case existing != nil:
		schedule.NotifyEmailReportScope = normalizeHostInspectionEmailReportScope(existing.NotifyEmailReportScope)
	default:
		schedule.NotifyEmailReportScope = normalizeHostInspectionEmailReportScope("")
	}
	switch {
	case req.NotifyEmailReceiverEmails != nil:
		receivers, err := normalizeHostInspectionDirectEmails(req.NotifyEmailReceiverEmails)
		if err != nil {
			return nil, err
		}
		schedule.NotifyEmailReceiverEmailsJSON = hostInspectionScheduleJSON(receivers)
	case existing != nil:
		schedule.NotifyEmailReceiverEmailsJSON = previousEmailReceiverEmailsJSON
	default:
		schedule.NotifyEmailReceiverEmailsJSON = hostInspectionScheduleJSON([]string{})
	}
	if !schedule.Enabled {
		schedule.NextRunAt = nil
		return schedule, nil
	}
	nextRunAt, err := NextHostInspectionScheduleRunAt(schedule, uc.currentTime())
	if err != nil {
		return nil, err
	}
	schedule.NextRunAt = &nextRunAt
	return schedule, nil
}

func (uc *HostInspectionScheduleUseCase) createScheduleBatch(ctx context.Context, schedule *HostInspectionSchedule, operator HostInspectionOperator) (*HostInspectionBatchVO, error) {
	if schedule == nil {
		return nil, fmt.Errorf("定时巡检任务为空")
	}
	if uc.inspectionUC == nil {
		return nil, fmt.Errorf("主机巡检用例未配置")
	}
	var hostIDs []uint
	var err error
	var siteGatewayIDs []uint
	var includeGatewaySelf *bool
	var siteNames []string
	if schedule.TargetType == HostInspectionScheduleTargetSiteGateways {
		scope := decodeScheduleTargetScope(schedule.TargetScopeJSON)
		siteGatewayIDs = scope.SiteGatewayIDs
		includeGatewaySelf = scope.IncludeGatewaySelf
		resolved, resolveErr := resolveSiteGatewayInspectionTargets(ctx, uc.siteGatewayRepo, uc.hostRepo, siteGatewayIDs, includeGatewaySelfDefault(includeGatewaySelf), uc.currentTime())
		if resolveErr != nil {
			return nil, resolveErr
		}
		hostIDs = resolved.HostIDs
		siteNames = resolved.GatewayNames
	} else {
		hostIDs, err = decodeHostInspectionScheduleHostIDs(schedule.HostIDsJSON)
		if err != nil {
			return nil, err
		}
	}
	hosts := make([]*Host, 0, len(hostIDs))
	skippedCount := 0
	deniedCount := 0
	for _, hostID := range hostIDs {
		if hostID == 0 {
			skippedCount++
			continue
		}
		if uc.authorizeHost != nil && !uc.authorizeHost(ctx, operator.ID, hostID) {
			skippedCount++
			deniedCount++
			continue
		}
		host, hostErr := uc.hostRepo.GetByID(ctx, hostID)
		if hostErr != nil || host == nil || host.DeletedAt.Valid {
			skippedCount++
			continue
		}
		hosts = append(hosts, host)
	}
	if len(hosts) == 0 {
		if deniedCount > 0 {
			return nil, errors.New("创建人账号已停用或已失去目标主机的巡检权限")
		}
		if schedule.TargetType == HostInspectionScheduleTargetSiteGateways {
			return nil, errors.New("所选站点网关下暂无可执行巡检的主机")
		}
	}
	ctx, err = uc.snapshotDeliveryContext(ctx, schedule)
	if err != nil {
		return nil, err
	}
	metricWindow := schedule.MetricWindow
	remark := fmt.Sprintf("定时巡检：%s", schedule.Name)
	if len(siteNames) > 0 && !strings.Contains(schedule.Name, siteNames[0]) {
		remark = fmt.Sprintf("定时巡检：%s（%s）", schedule.Name, strings.Join(siteNames, "、"))
	}
	if schedule.TargetType == HostInspectionScheduleTargetSiteGateways && isExtendedInspectionWindow(metricWindow) && len(hosts) > hostInspectionExtendedWindowMaxHosts {
		metricWindow = "24h"
		remark += "（站点主机超过10台，统计周期自动调整为24小时）"
	}
	return uc.inspectionUC.CreateScheduledBatchInspection(ctx, schedule.ID, hosts, skippedCount, BatchRunHostInspectionRequest{
		TemplateID:         schedule.TemplateID,
		Categories:         hostInspectionScheduleRawStringSlice(schedule.CategoriesJSON),
		HostIDs:            hostIDs,
		SiteGatewayIDs:     siteGatewayIDs,
		IncludeGatewaySelf: includeGatewaySelf,
		Mode:               HostInspectionModeQuick,
		MetricWindow:       metricWindow,
		Concurrency:        schedule.Concurrency,
		Remark:             remark,
	}, operator)
}

func (uc *HostInspectionScheduleUseCase) buildHostInspectionScheduleAlertMessage(schedule *HostInspectionSchedule, batch *HostInspectionBatch, summary *HostInspectionBatchSummaryVO) HostInspectionScheduleAlertMessage {
	if schedule == nil {
		schedule = &HostInspectionSchedule{}
	}
	if batch == nil {
		batch = &HostInspectionBatch{}
	}
	resourceTarget := buildHostInspectionScheduleResourceTarget(summary)
	if strings.TrimSpace(resourceTarget) == "" {
		resourceTarget = schedule.Name
	}
	return HostInspectionScheduleAlertMessage{
		AlertType:      "host_inspection_schedule_completed",
		ResourceType:   "host_inspection_schedule",
		ResourceID:     schedule.ID,
		ResourceName:   schedule.Name,
		ResourceTarget: resourceTarget,
		Metric:         "host_inspection_batch_status",
		Severity:       hostInspectionScheduleSeverity(batch.Status),
		Status:         batch.Status,
		Message:        buildHostInspectionScheduleMessage(schedule, batch, summary),
		Timestamp:      uc.currentTime().Format("2006-01-02 15:04:05"),
		Inspection:     buildHostInspectionScheduleAlertCardData(schedule, batch, summary),
	}
}

func (uc *HostInspectionScheduleUseCase) buildScheduleEmailAttachment(ctx context.Context, schedule *HostInspectionSchedule, batch *HostInspectionBatch) ([]HostInspectionEmailAttachment, error) {
	if schedule == nil || batch == nil || !hostInspectionScheduleEmailAttachmentEnabled(schedule) || !isTerminalHostInspectionStatus(batch.Status) {
		return nil, nil
	}
	return uc.buildScheduleBatchSummaryEmailAttachment(ctx, schedule, batch)
}

func (uc *HostInspectionScheduleUseCase) buildScheduleEmailReportAttachments(ctx context.Context, schedule *HostInspectionSchedule, batch *HostInspectionBatch) ([]HostInspectionEmailAttachment, string, error) {
	if schedule == nil || batch == nil || !isTerminalHostInspectionStatus(batch.Status) {
		return nil, normalizeHostInspectionEmailReportScope(""), nil
	}
	scope := normalizeHostInspectionEmailReportScope(schedule.NotifyEmailReportScope)
	attachments := make([]HostInspectionEmailAttachment, 0, 2)
	switch scope {
	case HostInspectionEmailReportScopeBatchSummary:
		summaryAttachments, err := uc.buildScheduleBatchSummaryEmailAttachment(ctx, schedule, batch)
		if err != nil {
			return nil, scope, err
		}
		attachments = append(attachments, summaryAttachments...)
	case HostInspectionEmailReportScopeSingleReportsZip:
		zipAttachment, err := NewHostInspectionEmailUseCase(uc.inspectionUC, uc.dispatcher).buildBatchSingleReportZipAttachment(ctx, batch, schedule.NotifyEmailAttachmentFormat)
		if err != nil {
			return nil, scope, err
		}
		attachments = append(attachments, zipAttachment)
	default:
		summaryAttachments, err := uc.buildScheduleBatchSummaryEmailAttachment(ctx, schedule, batch)
		if err != nil {
			return nil, scope, err
		}
		attachments = append(attachments, summaryAttachments...)
		zipAttachment, err := NewHostInspectionEmailUseCase(uc.inspectionUC, uc.dispatcher).buildBatchSingleReportZipAttachment(ctx, batch, schedule.NotifyEmailAttachmentFormat)
		if err != nil {
			return nil, scope, err
		}
		attachments = append(attachments, zipAttachment)
	}
	return attachments, scope, nil
}

func (uc *HostInspectionScheduleUseCase) buildScheduleBatchSummaryEmailAttachment(ctx context.Context, schedule *HostInspectionSchedule, batch *HostInspectionBatch) ([]HostInspectionEmailAttachment, error) {
	if schedule == nil || batch == nil || !isTerminalHostInspectionStatus(batch.Status) {
		return nil, nil
	}
	if uc == nil || uc.inspectionUC == nil {
		return nil, fmt.Errorf("主机巡检用例未配置")
	}
	format := normalizeHostInspectionEmailAttachmentFormat(schedule.NotifyEmailAttachmentFormat)
	var (
		data     []byte
		filename string
		err      error
	)
	switch format {
	case "xlsx":
		data, filename, err = uc.inspectionUC.ExportBatchXLSX(ctx, batch.ID)
	case "pdf":
		data, filename, err = uc.inspectionUC.ExportBatchPDF(ctx, batch.ID)
	default:
		data, filename, err = uc.inspectionUC.ExportBatchDOCX(ctx, batch.ID)
	}
	if err != nil {
		return nil, err
	}
	return []HostInspectionEmailAttachment{{
		Filename:    filename,
		ContentType: hostInspectionAttachmentContentType(format),
		Data:        data,
	}}, nil
}

func buildHostInspectionScheduleEmailLog(schedule *HostInspectionSchedule, batch *HostInspectionBatch, channelIDs []uint, subject string, receivers []string, attachments []HostInspectionEmailAttachment, scope string) *HostInspectionEmailLog {
	if schedule == nil {
		schedule = &HostInspectionSchedule{}
	}
	if batch == nil {
		batch = &HostInspectionBatch{}
	}
	files := make([]string, 0, len(attachments))
	for _, item := range attachments {
		files = append(files, item.Filename)
	}
	maskedReceivers := make([]string, 0, len(receivers))
	for _, email := range receivers {
		maskedReceivers = append(maskedReceivers, maskHostInspectionEmail(email))
	}
	subject = strings.TrimSpace(subject)
	if subject == "" {
		subject = buildHostInspectionScheduleEmailSubject(schedule, batch)
	}
	return &HostInspectionEmailLog{
		SourceType:               HostInspectionEmailLogSourceSchedule,
		TargetType:               HostInspectionEmailLogTargetBatch,
		BatchID:                  batch.ID,
		ScheduleID:               schedule.ID,
		Subject:                  subject,
		ChannelIDsJSON:           hostInspectionEmailLogJSON(channelIDs),
		ReceiverCount:            len(receivers),
		ReceiverEmailsMaskedJSON: hostInspectionEmailLogJSON(maskedReceivers),
		AttachmentScope:          normalizeHostInspectionEmailReportScope(scope),
		AttachmentFormat:         normalizeHostInspectionEmailAttachmentFormat(schedule.NotifyEmailAttachmentFormat),
		AttachmentFilesJSON:      hostInspectionEmailLogJSON(files),
		Status:                   HostInspectionEmailLogStatusPending,
		CreatedBy:                schedule.CreatedBy,
		CreatedByName:            schedule.CreatedByName,
	}
}

func buildHostInspectionScheduleEmailSubject(schedule *HostInspectionSchedule, batch *HostInspectionBatch) string {
	if schedule == nil {
		schedule = &HostInspectionSchedule{}
	}
	if batch == nil {
		batch = &HostInspectionBatch{}
	}
	name := firstNonEmptyString(schedule.Name, "-")
	if siteLabel := extractSiteBatchTitleSuffix(batch.BatchName); siteLabel != "" && !strings.Contains(name, siteLabel) {
		name = fmt.Sprintf("%s（%s）", name, siteLabel)
	}
	return fmt.Sprintf("%s 定时主机巡检报告 - %s - %s", hostInspectionReportBrand, name, firstNonEmptyString(batch.BatchNo, "-"))
}

func (uc *HostInspectionScheduleUseCase) finishScheduleEmailLog(ctx context.Context, log *HostInspectionEmailLog, status string, err error) error {
	if log == nil || uc == nil || uc.repo == nil {
		return nil
	}
	now := time.Now()
	log.Status = status
	log.SentAt = &now
	if err != nil {
		log.ErrorMessage = err.Error()
	} else {
		log.ErrorMessage = ""
	}
	updateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return uc.repo.UpdateEmailLog(updateCtx, log)
}

func (uc *HostInspectionScheduleUseCase) currentTime() time.Time {
	if uc != nil && uc.now != nil {
		return uc.now()
	}
	return time.Now()
}

func hostInspectionScheduleSeverity(status string) string {
	switch status {
	case HostInspectionStatusSuccess:
		return HostInspectionSeverityInfo
	case HostInspectionStatusPartialFailed:
		return HostInspectionSeverityWarning
	case HostInspectionStatusFailed, HostInspectionStatusTimeout, HostInspectionStatusCanceled:
		return HostInspectionSeverityCritical
	default:
		return HostInspectionSeverityWarning
	}
}

func isTerminalHostInspectionStatus(status string) bool {
	switch status {
	case HostInspectionStatusSuccess, HostInspectionStatusPartialFailed, HostInspectionStatusFailed, HostInspectionStatusTimeout, HostInspectionStatusCanceled:
		return true
	default:
		return false
	}
}

func hostInspectionAttachmentContentType(format string) string {
	switch normalizeHostInspectionEmailAttachmentFormat(format) {
	case "xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case "pdf":
		return "application/pdf"
	default:
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	}
}

func buildHostInspectionScheduleMessage(schedule *HostInspectionSchedule, batch *HostInspectionBatch, summary *HostInspectionBatchSummaryVO) string {
	if schedule == nil {
		schedule = &HostInspectionSchedule{}
	}
	if batch == nil {
		batch = &HostInspectionBatch{}
	}
	lines := []string{fmt.Sprintf("巡检计划：%s", schedule.Name), fmt.Sprintf("报告编号：%s", batch.BatchNo), fmt.Sprintf("执行状态：%s", inspectionStatusText(batch.Status)), fmt.Sprintf("主机数量：%d", batch.TotalHosts)}
	if summary != nil {
		if len(summary.SiteGatewayNames) > 0 {
			lines = append(lines, "站点网关："+strings.Join(summary.SiteGatewayNames, "、"))
		}
		lines = append(lines, "统计周期："+reportHistoryPeriod(summary.AlertHistory), reportCoverageSummary(&summary.Coverage), reportHistorySummary(summary.AlertHistory))
	}
	card := buildHostInspectionScheduleAlertCardData(schedule, batch, summary)
	lines = append(lines,
		"数据范围："+card.MetricWindow,
		"耗时："+card.Duration,
		fmt.Sprintf("主机结果：总数 %d，成功 %d，失败 %d，运行中 %d，跳过 %d", card.TotalHosts, card.SuccessCount, card.FailedCount, card.RunningCount, card.SkippedCount),
		"巡检主机："+formatHostInspectionScheduleHostList(summary),
		fmt.Sprintf("风险统计：严重 %d，高危 %d，警告 %d，信息 %d", card.CriticalCount, card.HighCount, card.WarningCount, card.InfoCount),
	)
	lines = append(lines, formatHostInspectionSchedulePriorityFindings(summary)...)
	lines = append(lines, formatHostInspectionScheduleFailedHosts(summary)...)
	lines = append(lines, fmt.Sprintf("完成时间：%s", reportTimeText(formatTimePtr(batch.FinishedAt))))

	return strings.Join(lines, "\n")
}

func buildHostInspectionScheduleAlertCardData(schedule *HostInspectionSchedule, batch *HostInspectionBatch, summary *HostInspectionBatchSummaryVO) *HostInspectionScheduleAlertCardData {
	if schedule == nil {
		schedule = &HostInspectionSchedule{}
	}
	if batch == nil {
		batch = &HostInspectionBatch{}
	}
	criticalCount := 0
	highCount := 0
	warningCount := 0
	if summary != nil {
		criticalCount = summary.CriticalCount
		highCount = summary.HighCount
		warningCount = summary.WarningCount
	}
	window := firstNonEmptyString(batch.MetricWindow, schedule.MetricWindow)
	card := &HostInspectionScheduleAlertCardData{
		TaskName:      firstNonEmptyString(schedule.Name, "-"),
		BatchNo:       firstNonEmptyString(batch.BatchNo, "-"),
		Result:        inspectionStatusText(batch.Status),
		MetricWindow:  "最近 " + formatHostInspectionScheduleMetricWindow(window),
		Duration:      formatHostInspectionScheduleDuration(batch.DurationMS),
		FinishedAt:    firstNonEmptyString(formatTimePtr(batch.FinishedAt), "-"),
		TotalHosts:    batch.TotalHosts,
		SuccessCount:  batch.SuccessCount,
		FailedCount:   batch.FailedCount,
		RunningCount:  batch.RunningCount,
		SkippedCount:  batch.SkippedCount,
		HostIPs:       hostInspectionScheduleDisplayIPs(summary, hostInspectionScheduleNotificationHostLimit),
		CriticalCount: criticalCount,
		HighCount:     highCount,
		WarningCount:  warningCount,
		InfoCount:     0,
	}
	if summary != nil {
		card.PriorityFindingTotal = hostInspectionSchedulePriorityTotal(summary)
		card.FailedHostTotal = hostInspectionScheduleFailedTotal(summary)
		for _, finding := range summary.PriorityFindings {
			if finding == nil {
				continue
			}
			if len(card.PriorityFindings) >= hostInspectionScheduleNotificationFindingLimit {
				continue
			}
			card.PriorityFindings = append(card.PriorityFindings, HostInspectionScheduleAlertFindingData{
				HostName: firstNonEmptyString(finding.HostName, "-"),
				HostIP:   firstNonEmptyString(finding.HostIP, "-"),
				Severity: hostInspectionScheduleSeverityText(finding.Severity),
				Title:    firstNonEmptyString(finding.Title, "-"),
			})
		}
		for _, item := range summary.FailedItems {
			if item == nil {
				continue
			}
			if len(card.FailedHosts) >= hostInspectionScheduleNotificationFailedLimit {
				continue
			}
			card.FailedHosts = append(card.FailedHosts, HostInspectionScheduleAlertFailedHostData{
				HostName: firstNonEmptyString(item.HostName, "-"),
				HostIP:   firstNonEmptyString(item.HostIP, "-"),
				Status:   inspectionStatusText(item.Status),
				Reason:   firstNonEmptyString(item.ErrorMessage, inspectionStatusText(item.Status)),
			})
		}
	}
	return card
}

func buildHostInspectionScheduleResourceTarget(summary *HostInspectionBatchSummaryVO) string {
	ips := hostInspectionScheduleDisplayIPs(summary, hostInspectionScheduleNotificationHostLimit)
	if len(ips) == 0 {
		return ""
	}
	return strings.Join(ips, ", ")
}

func hostInspectionScheduleDisplayIPs(summary *HostInspectionBatchSummaryVO, limit int) []string {
	if limit <= 0 {
		limit = hostInspectionScheduleNotificationHostLimit
	}
	seen := make(map[string]struct{})
	result := make([]string, 0, limit)
	add := func(ip string) {
		ip = strings.TrimSpace(ip)
		if ip == "" {
			return
		}
		if _, ok := seen[ip]; ok {
			return
		}
		seen[ip] = struct{}{}
		result = append(result, ip)
	}
	if summary == nil {
		return result
	}
	for _, item := range summary.FailedItems {
		if item == nil {
			continue
		}
		add(item.HostIP)
		if len(result) >= limit {
			return result
		}
	}
	for _, finding := range summary.PriorityFindings {
		if finding == nil {
			continue
		}
		add(finding.HostIP)
		if len(result) >= limit {
			return result
		}
	}
	for _, host := range summary.Hosts {
		if host == nil {
			continue
		}
		add(host.HostIP)
		if len(result) >= limit {
			return result
		}
	}
	return result
}

func formatHostInspectionScheduleHostList(summary *HostInspectionBatchSummaryVO) string {
	if summary == nil {
		return "-"
	}
	ips := hostInspectionScheduleDisplayIPs(summary, hostInspectionScheduleNotificationHostLimit)
	if len(ips) == 0 {
		return "-"
	}
	text := strings.Join(ips, "、")
	total := max(summary.TotalHosts, len(summary.Hosts))
	if len(ips) >= hostInspectionScheduleNotificationHostLimit && total > len(ips) {
		text += fmt.Sprintf(" 等 %d 台", total)
	}
	return text
}

func formatHostInspectionSchedulePriorityFindings(summary *HostInspectionBatchSummaryVO) []string {
	total := hostInspectionSchedulePriorityTotal(summary)
	if total == 0 {
		return []string{"重点风险：无"}
	}
	lines := []string{"重点风险："}
	count := 0
	for _, finding := range summary.PriorityFindings {
		if finding == nil {
			continue
		}
		count++
		if count <= hostInspectionScheduleNotificationFindingLimit {
			lines = append(lines, fmt.Sprintf("%d. %s / %s：%s（%s）",
				count,
				firstNonEmptyString(finding.HostIP, "-"),
				firstNonEmptyString(finding.HostName, "-"),
				firstNonEmptyString(finding.Title, "-"),
				hostInspectionScheduleSeverityText(finding.Severity),
			))
		}
	}
	if count == 0 {
		return []string{fmt.Sprintf("重点风险：%d 条，明细请查看巡检报告", total)}
	}
	if remaining := total - min(count, hostInspectionScheduleNotificationFindingLimit); remaining > 0 {
		lines = append(lines, fmt.Sprintf("另有 %d 条重点风险", remaining))
	}
	return lines
}

func formatHostInspectionScheduleFailedHosts(summary *HostInspectionBatchSummaryVO) []string {
	total := hostInspectionScheduleFailedTotal(summary)
	if total == 0 {
		return nil
	}
	lines := []string{"失败主机："}
	count := 0
	for _, item := range summary.FailedItems {
		if item == nil {
			continue
		}
		count++
		if count <= hostInspectionScheduleNotificationFailedLimit {
			lines = append(lines, fmt.Sprintf("%d. %s / %s：%s",
				count,
				firstNonEmptyString(item.HostIP, "-"),
				firstNonEmptyString(item.HostName, "-"),
				firstNonEmptyString(item.ErrorMessage, inspectionStatusText(item.Status)),
			))
		}
	}
	if count == 0 {
		return []string{fmt.Sprintf("失败主机：%d 台，明细请查看巡检报告", total)}
	}
	if remaining := total - min(count, hostInspectionScheduleNotificationFailedLimit); remaining > 0 {
		lines = append(lines, fmt.Sprintf("另有 %d 台失败主机", remaining))
	}
	return lines
}

func hostInspectionSchedulePriorityTotal(summary *HostInspectionBatchSummaryVO) int {
	if summary == nil {
		return 0
	}
	count := 0
	for _, finding := range summary.PriorityFindings {
		if finding != nil {
			count++
		}
	}
	// The batch summary already limits its representative findings to 20.
	// Preserve the actual critical/high count before applying the notice limit.
	return max(count, summary.CriticalCount+summary.HighCount)
}

func hostInspectionScheduleFailedTotal(summary *HostInspectionBatchSummaryVO) int {
	if summary == nil {
		return 0
	}
	count := 0
	for _, item := range summary.FailedItems {
		if item != nil {
			count++
		}
	}
	return max(count, summary.FailedHosts+summary.TimeoutHosts+summary.CanceledHosts)
}

func hostInspectionScheduleSeverityText(severity string) string {
	switch severity {
	case HostInspectionSeverityCritical:
		return "严重"
	case HostInspectionSeverityHigh:
		return "高危"
	case HostInspectionSeverityWarning:
		return "警告"
	case HostInspectionSeverityInfo:
		return "信息"
	default:
		return firstNonEmptyString(severity, "-")
	}
}

func hostInspectionScheduleShouldNotifyStatus(schedule *HostInspectionSchedule, status string) bool {
	statuses := defaultHostInspectionScheduleNotifyStatuses()
	if schedule != nil && strings.TrimSpace(schedule.NotifyStatusesJSON) != "" {
		decoded := hostInspectionScheduleStringSlice(schedule.NotifyStatusesJSON)
		if len(decoded) > 0 {
			statuses = decoded
		}
	}
	status = strings.TrimSpace(status)
	for _, item := range statuses {
		if item == status {
			return true
		}
	}
	return false
}

func hostInspectionScheduleVO(schedule *HostInspectionSchedule) *HostInspectionScheduleVO {
	if schedule == nil {
		return nil
	}
	hostIDs := hostInspectionScheduleUintSlice(schedule.HostIDsJSON)
	scope := decodeScheduleTargetScope(schedule.TargetScopeJSON)
	targetType := strings.TrimSpace(schedule.TargetType)
	if targetType == "" {
		targetType = HostInspectionScheduleTargetSelectedHosts
	}
	includeGatewaySelf := includeGatewaySelfDefault(scope.IncludeGatewaySelf)
	return &HostInspectionScheduleVO{
		TemplateID:                   schedule.TemplateID,
		Categories:                   hostInspectionScheduleRawStringSlice(schedule.CategoriesJSON),
		ID:                           schedule.ID,
		Name:                         schedule.Name,
		Enabled:                      schedule.Enabled,
		TargetType:                   targetType,
		HostIDs:                      hostIDs,
		SiteGatewayIDs:               scope.SiteGatewayIDs,
		SiteGatewayNames:             []string{},
		IncludeGatewaySelf:           includeGatewaySelf,
		HostCount:                    len(hostIDs),
		CollectMode:                  schedule.CollectMode,
		MetricWindow:                 schedule.MetricWindow,
		Concurrency:                  schedule.Concurrency,
		ScheduleType:                 schedule.ScheduleType,
		ScheduleTime:                 schedule.ScheduleTime,
		Weekdays:                     hostInspectionScheduleIntSlice(schedule.WeekdaysJSON),
		CronExpr:                     schedule.CronExpr,
		Timezone:                     schedule.Timezone,
		OverlapPolicy:                schedule.OverlapPolicy,
		NextRunAt:                    formatTimePtr(schedule.NextRunAt),
		LastRunAt:                    formatTimePtr(schedule.LastRunAt),
		LastBatchID:                  schedule.LastBatchID,
		LastStatus:                   schedule.LastStatus,
		LastError:                    schedule.LastError,
		NotifyEnabled:                schedule.NotifyEnabled,
		NotifyChannelIDs:             hostInspectionScheduleUintSlice(schedule.NotifyChannelIDsJSON),
		NotifyStatuses:               hostInspectionScheduleStringSlice(schedule.NotifyStatusesJSON),
		NotifyEmailAttachmentEnabled: hostInspectionScheduleEmailAttachmentEnabled(schedule),
		NotifyEmailAttachmentFormat:  normalizeHostInspectionEmailAttachmentFormat(schedule.NotifyEmailAttachmentFormat),
		NotifyEmailReportEnabled:     hostInspectionScheduleEmailReportEnabled(schedule),
		NotifyEmailReportStatuses:    normalizeHostInspectionEmailReportStatuses(hostInspectionScheduleRawStringSlice(schedule.NotifyEmailReportStatusesJSON)),
		NotifyEmailReportScope:       normalizeHostInspectionEmailReportScope(schedule.NotifyEmailReportScope),
		NotifyEmailReceiverEmails:    hostInspectionScheduleEmailReceivers(schedule),
		LastNotifiedBatchID:          schedule.LastNotifiedBatchID,
		LastNotifyStatus:             schedule.LastNotifyStatus,
		LastNotifyError:              schedule.LastNotifyError,
		Remark:                       schedule.Remark,
		CreatedByName:                schedule.CreatedByName,
		CreatedAt:                    formatInspectionTime(schedule.CreatedAt),
		UpdatedAt:                    formatInspectionTime(schedule.UpdatedAt),
	}
}

func (uc *HostInspectionScheduleUseCase) enrichScheduleVO(ctx context.Context, schedule *HostInspectionSchedule) *HostInspectionScheduleVO {
	vo := hostInspectionScheduleVO(schedule)
	if vo == nil || vo.TargetType != HostInspectionScheduleTargetSiteGateways || len(vo.SiteGatewayIDs) == 0 || uc == nil || uc.siteGatewayRepo == nil {
		return vo
	}
	resolved, err := resolveSiteGatewayInspectionTargets(ctx, uc.siteGatewayRepo, uc.hostRepo, vo.SiteGatewayIDs, vo.IncludeGatewaySelf, uc.currentTime())
	if err != nil || resolved == nil {
		return vo
	}
	vo.SiteGatewayNames = resolved.GatewayNames
	vo.HostCount = len(resolved.HostIDs)
	return vo
}

func authorizeHostInspectionSchedule(schedule *HostInspectionSchedule, operatorID uint) error {
	if schedule == nil || operatorID == 0 || schedule.CreatedBy == 0 || schedule.CreatedBy == operatorID {
		return nil
	}
	return fmt.Errorf("无权访问定时巡检任务")
}

func trimHostInspectionScheduleName(name string) string {
	name = strings.TrimSpace(name)
	runes := []rune(name)
	if len(runes) > 120 {
		return string(runes[:120])
	}
	return name
}

func normalizeHostInspectionScheduleHostIDs(values []uint) []uint {
	seen := make(map[uint]struct{}, len(values))
	result := make([]uint, 0, len(values))
	for _, value := range values {
		if value == 0 {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func normalizeHostInspectionScheduleChannelIDs(values []uint) []uint {
	return normalizeHostInspectionScheduleHostIDs(values)
}

func normalizeHostInspectionScheduleNotifyStatuses(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	allowed := map[string]struct{}{
		HostInspectionStatusSuccess:       {},
		HostInspectionStatusPartialFailed: {},
		HostInspectionStatusFailed:        {},
		HostInspectionStatusTimeout:       {},
		HostInspectionStatusCanceled:      {},
	}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := allowed[value]; !ok {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	if len(result) == 0 {
		return defaultHostInspectionScheduleNotifyStatuses()
	}
	return result
}

func normalizeHostInspectionEmailReportScope(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case HostInspectionEmailReportScopeBatchSummary:
		return HostInspectionEmailReportScopeBatchSummary
	case HostInspectionEmailReportScopeSingleReportsZip:
		return HostInspectionEmailReportScopeSingleReportsZip
	default:
		return HostInspectionEmailReportScopeBatchSummaryAndSingleZip
	}
}

func normalizeHostInspectionEmailReportStatuses(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	allowed := map[string]struct{}{
		HostInspectionStatusSuccess:       {},
		HostInspectionStatusPartialFailed: {},
		HostInspectionStatusFailed:        {},
		HostInspectionStatusTimeout:       {},
		HostInspectionStatusCanceled:      {},
	}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := allowed[value]; !ok {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	if len(result) == 0 {
		return []string{HostInspectionStatusSuccess}
	}
	return result
}

func normalizeHostInspectionEmailAttachmentFormat(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "xlsx", "excel":
		return "xlsx"
	case "pdf":
		return "pdf"
	default:
		return "docx"
	}
}

func hostInspectionBoolPtr(value bool) *bool {
	return &value
}

func hostInspectionScheduleEmailAttachmentEnabled(schedule *HostInspectionSchedule) bool {
	if schedule == nil || schedule.NotifyEmailAttachmentEnabled == nil {
		return true
	}
	return *schedule.NotifyEmailAttachmentEnabled
}

func hostInspectionScheduleEmailReportEnabled(schedule *HostInspectionSchedule) bool {
	if schedule == nil || schedule.NotifyEmailReportEnabled == nil {
		return false
	}
	return *schedule.NotifyEmailReportEnabled
}

func hostInspectionScheduleShouldAutoEmailReport(schedule *HostInspectionSchedule, status string) bool {
	if !hostInspectionScheduleEmailReportEnabled(schedule) {
		return false
	}
	statuses := normalizeHostInspectionEmailReportStatuses(hostInspectionScheduleRawStringSlice(schedule.NotifyEmailReportStatusesJSON))
	status = strings.TrimSpace(status)
	for _, item := range statuses {
		if item == status {
			return true
		}
	}
	return false
}

func defaultHostInspectionScheduleNotifyStatuses() []string {
	return []string{
		HostInspectionStatusSuccess,
		HostInspectionStatusPartialFailed,
		HostInspectionStatusFailed,
		HostInspectionStatusTimeout,
	}
}

func hostInspectionScheduleWeekdaysForStorage(req HostInspectionScheduleRequest) ([]int, error) {
	if strings.TrimSpace(req.ScheduleType) != HostInspectionScheduleTypeWeekly {
		return nil, nil
	}
	return normalizeHostInspectionWeekdays(req.Weekdays)
}

func decodeHostInspectionScheduleHostIDs(raw string) ([]uint, error) {
	var values []uint
	if strings.TrimSpace(raw) == "" {
		return values, nil
	}
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return nil, fmt.Errorf("定时巡检主机配置无效: %w", err)
	}
	return normalizeHostInspectionScheduleHostIDs(values), nil
}

func hostInspectionScheduleJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return "[]"
	}
	return string(data)
}

func hostInspectionScheduleUintSlice(raw string) []uint {
	var values []uint
	if strings.TrimSpace(raw) == "" {
		return values
	}
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return nil
	}
	return normalizeHostInspectionScheduleHostIDs(values)
}

func hostInspectionScheduleStringSlice(raw string) []string {
	var values []string
	if strings.TrimSpace(raw) == "" {
		return values
	}
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return nil
	}
	return normalizeHostInspectionScheduleNotifyStatuses(values)
}

func hostInspectionScheduleRawStringSlice(raw string) []string {
	var values []string
	if strings.TrimSpace(raw) == "" {
		return values
	}
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return nil
	}
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		result = append(result, value)
	}
	return result
}

func hostInspectionScheduleEmailReceivers(schedule *HostInspectionSchedule) []string {
	if schedule == nil {
		return nil
	}
	receivers, err := normalizeHostInspectionDirectEmails(hostInspectionScheduleRawStringSlice(schedule.NotifyEmailReceiverEmailsJSON))
	if err != nil {
		return nil
	}
	return receivers
}

func hostInspectionScheduleIntSlice(raw string) []int {
	var values []int
	if strings.TrimSpace(raw) == "" {
		return values
	}
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return nil
	}
	return values
}

func isActiveHostInspectionBatch(status string) bool {
	return status == HostInspectionStatusPending || status == HostInspectionStatusRunning
}

func formatHostInspectionScheduleMetricWindow(window string) string {
	switch strings.TrimSpace(strings.ToLower(window)) {
	case "1h":
		return "1 小时"
	case "24h":
		return "24 小时"
	case "7d":
		return "7 天"
	case "15d":
		return "15 天"
	case "30d":
		return "30 天"
	default:
		return firstNonEmptyString(window, "-")
	}
}

func formatHostInspectionScheduleDuration(durationMS int64) string {
	if durationMS <= 0 {
		return "-"
	}
	duration := time.Duration(durationMS) * time.Millisecond
	hours := int(duration / time.Hour)
	duration -= time.Duration(hours) * time.Hour
	minutes := int(duration / time.Minute)
	duration -= time.Duration(minutes) * time.Minute
	seconds := int(duration / time.Second)
	if hours > 0 {
		return fmt.Sprintf("%d小时%d分%d秒", hours, minutes, seconds)
	}
	if minutes > 0 {
		return fmt.Sprintf("%d分%d秒", minutes, seconds)
	}
	if seconds > 0 {
		return fmt.Sprintf("%d秒", seconds)
	}
	return fmt.Sprintf("%d毫秒", durationMS)
}
