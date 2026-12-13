// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.

package asset

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	appLogger "github.com/ydcloud-dy/opshub/pkg/logger"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

const (
	defaultCloudBillingAutoSyncInterval     = 6 * time.Hour // legacy compatibility only
	defaultCloudBillingAutoSyncInitialDelay = 30 * time.Second
	defaultCloudBillingTimezone             = "Asia/Shanghai"
	defaultCloudBillingDailySyncAt          = "02:20"
	defaultCloudBillingMonthlyReconcileAt   = "03:10"
	defaultCloudBillingMonthlyReconcileDays = 7
	defaultCloudBillingWorkerScanInterval   = 30 * time.Second
	defaultCloudBillingWorkerConcurrency    = 3
	defaultCloudBillingTaskTimeout          = 10 * time.Minute
	defaultCloudBillingRetryMaxAttempts     = 4
	defaultCloudBillingRetryInitialDelay    = 15 * time.Minute
	defaultCloudBillingRetryMaxDelay        = 4 * time.Hour
	defaultCloudBillingMaxRecordsPerSync    = 200000
	cloudBillingTaskUpdateTimeout           = 5 * time.Second
	cloudBillingConcurrentSyncRetryDelay    = 15 * time.Minute
)

// CloudBillingAutoSyncOptions controls durable, provider-safe cloud billing
// collection. Tasks are planned by local calendar time and persisted before a
// worker calls any provider API, so retries survive a process restart.
type CloudBillingAutoSyncOptions struct {
	Enabled              bool
	Timezone             string
	DailySyncAt          string
	MonthlyReconcileAt   string
	MonthlyReconcileDays int
	WorkerScanInterval   time.Duration
	WorkerConcurrency    int
	TaskTimeout          time.Duration
	RetryMaxAttempts     int
	RetryInitialDelay    time.Duration
	RetryMaxDelay        time.Duration
	MaxRecordsPerSync    int

	// Deprecated compatibility fields. Calendar-based scheduling above is used
	// for all new automatic tasks; retain these so existing configuration files
	// remain valid during upgrades.
	Interval     time.Duration
	InitialDelay time.Duration
}

type CloudBillingAutoSyncScheduler struct {
	useCase  *CloudBillingUseCase
	opts     CloudBillingAutoSyncOptions
	location *time.Location
	cancel   context.CancelFunc
	done     chan struct{}

	slots   chan struct{}
	workers sync.WaitGroup
}

func (uc *CloudBillingUseCase) StartAutoSyncScheduler(ctx context.Context, opts CloudBillingAutoSyncOptions) *CloudBillingAutoSyncScheduler {
	opts = normalizeCloudBillingAutoSyncOptions(opts)
	if !opts.Enabled || uc == nil {
		appLogger.Info("云费用自动同步未启用")
		return nil
	}
	if uc.taskRepo == nil {
		appLogger.Error("云费用自动同步未启动：任务仓储未初始化")
		return nil
	}

	location, err := time.LoadLocation(opts.Timezone)
	if err != nil {
		location = time.FixedZone(defaultCloudBillingTimezone, 8*60*60)
		appLogger.Warn("云费用自动同步时区无效，已回退到 Asia/Shanghai", zap.String("timezone", opts.Timezone), zap.Error(err))
	}

	schedulerCtx, cancel := context.WithCancel(ctx)
	scheduler := &CloudBillingAutoSyncScheduler{
		useCase:  uc,
		opts:     opts,
		location: location,
		cancel:   cancel,
		done:     make(chan struct{}),
		slots:    make(chan struct{}, opts.WorkerConcurrency),
	}
	go scheduler.run(schedulerCtx)

	appLogger.Info("云费用自动同步已启动",
		zap.String("timezone", location.String()),
		zap.String("dailySyncAt", opts.DailySyncAt),
		zap.String("monthlyReconcileAt", opts.MonthlyReconcileAt),
		zap.Int("monthlyReconcileDays", opts.MonthlyReconcileDays),
		zap.Duration("workerScanInterval", opts.WorkerScanInterval),
		zap.Int("workerConcurrency", opts.WorkerConcurrency),
		zap.Int("retryMaxAttempts", opts.RetryMaxAttempts),
	)
	return scheduler
}

func (s *CloudBillingAutoSyncScheduler) Stop(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.cancel()
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *CloudBillingAutoSyncScheduler) run(ctx context.Context) {
	defer close(s.done)

	if s.opts.InitialDelay > 0 {
		timer := time.NewTimer(s.opts.InitialDelay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			s.workers.Wait()
			return
		}
	}

	s.scan(ctx)
	ticker := time.NewTicker(s.opts.WorkerScanInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			s.scan(ctx)
		case <-ctx.Done():
			s.workers.Wait()
			return
		}
	}
}

func (s *CloudBillingAutoSyncScheduler) scan(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	now := s.currentTime()
	s.planDueTasks(ctx, now)
	s.dispatchDueTasks(ctx)
}

// planDueTasks writes the daily current-month task after the configured time.
// It also refreshes the preceding month on days 1..N so later provider bill
// corrections are captured rather than silently leaving a month incomplete.
func (s *CloudBillingAutoSyncScheduler) planDueTasks(ctx context.Context, now time.Time) {
	accounts, err := s.useCase.resolveSyncAccounts(ctx, nil)
	if err != nil {
		appLogger.Error("云费用自动同步任务规划失败", zap.Error(err))
		return
	}
	amapSources, amapErr := s.resolveAutoAmapSources(ctx)
	if amapErr != nil {
		appLogger.Error("高德费用自动同步任务规划失败", zap.Error(amapErr))
	}
	if len(accounts) == 0 && len(amapSources) == 0 {
		return
	}

	created := 0
	localNow := now.In(s.location)
	dailyAt := cloudBillingScheduledTime(localNow, s.opts.DailySyncAt, s.location)
	if !localNow.Before(dailyAt) {
		created += s.enqueueTasks(ctx, accounts, CloudBillSyncTaskTypeDailyCurrent, localNow.Format("2006-01"), dailyAt)
		created += s.enqueueAmapTasks(ctx, amapSources, CloudBillSyncTaskTypeDailyCurrent, localNow.Format("2006-01"), dailyAt)
	}

	monthlyAt := cloudBillingScheduledTime(localNow, s.opts.MonthlyReconcileAt, s.location)
	if localNow.Day() <= s.opts.MonthlyReconcileDays && !localNow.Before(monthlyAt) {
		created += s.enqueueTasks(ctx, accounts, CloudBillSyncTaskTypeMonthlyReconcile, cloudBillingPreviousMonth(localNow.Format("2006-01")), monthlyAt)
		created += s.enqueueAmapTasks(ctx, amapSources, CloudBillSyncTaskTypeMonthlyReconcile, cloudBillingPreviousMonth(localNow.Format("2006-01")), monthlyAt)
	}

	if created > 0 {
		appLogger.Info("云费用自动同步任务已入队", zap.Int("taskCount", created))
	}
}

func (s *CloudBillingAutoSyncScheduler) resolveAutoAmapSources(ctx context.Context) ([]*AmapBillingSource, error) {
	if s == nil || s.useCase == nil || s.useCase.amapSourceRepo == nil || s.useCase.amapReader == nil {
		return nil, nil
	}
	sources, err := s.useCase.amapSourceRepo.ListEnabled(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]*AmapBillingSource, 0, len(sources))
	for _, source := range sources {
		if source != nil && source.ID > 0 && source.AutoSyncEnabled {
			result = append(result, source)
		}
	}
	return result, nil
}

func (s *CloudBillingAutoSyncScheduler) enqueueTasks(ctx context.Context, accounts []*CloudAccount, taskType, billingMonth string, scheduledAt time.Time) int {
	created := 0
	for _, account := range accounts {
		if account == nil || account.ID == 0 {
			continue
		}
		nextRunAt := scheduledAt
		task := &CloudBillSyncTask{
			RunKey:         cloudBillingTaskRunKey(taskType, s.location, scheduledAt, account.ID, billingMonth),
			CloudAccountID: account.ID,
			Provider:       strings.ToLower(strings.TrimSpace(account.Provider)),
			BillingMonth:   billingMonth,
			TaskType:       taskType,
			ScheduledAt:    scheduledAt,
			MaxAttempts:    s.opts.RetryMaxAttempts,
			NextRunAt:      &nextRunAt,
		}
		_, wasCreated, err := s.useCase.taskRepo.EnqueueIfAbsent(ctx, task)
		if err != nil {
			appLogger.Error("云费用自动同步任务入队失败", zap.Uint("cloudAccountID", account.ID), zap.String("billingMonth", billingMonth), zap.Error(err))
			continue
		}
		if wasCreated {
			created++
		}
	}
	return created
}

func (s *CloudBillingAutoSyncScheduler) enqueueAmapTasks(ctx context.Context, sources []*AmapBillingSource, taskType, billingMonth string, scheduledAt time.Time) int {
	created := 0
	for _, source := range sources {
		if source == nil || source.ID == 0 {
			continue
		}
		nextRunAt := scheduledAt
		task := &CloudBillSyncTask{
			RunKey:              amapBillingTaskRunKey(taskType, s.location, scheduledAt, source.ID, billingMonth),
			CloudAccountID:      0,
			AmapBillingSourceID: source.ID,
			Provider:            CloudBillingProviderAmap,
			BillingMonth:        billingMonth,
			TaskType:            taskType,
			ScheduledAt:         scheduledAt,
			MaxAttempts:         s.opts.RetryMaxAttempts,
			NextRunAt:           &nextRunAt,
		}
		_, wasCreated, err := s.useCase.taskRepo.EnqueueIfAbsent(ctx, task)
		if err != nil {
			appLogger.Error("高德费用自动同步任务入队失败", zap.Uint("amapBillingSourceID", source.ID), zap.String("billingMonth", billingMonth), zap.Error(err))
			continue
		}
		if wasCreated {
			created++
		}
	}
	return created
}

func (s *CloudBillingAutoSyncScheduler) dispatchDueTasks(ctx context.Context) {
	for {
		select {
		case s.slots <- struct{}{}:
		case <-ctx.Done():
			return
		default:
			return
		}

		leaseToken := newCloudBillingLeaseToken()
		tasks, err := s.useCase.taskRepo.ClaimDue(ctx, s.currentTime(), leaseToken, s.opts.TaskTimeout+time.Minute, 1)
		if err != nil {
			<-s.slots
			appLogger.Error("云费用自动同步任务领取失败", zap.Error(err))
			return
		}
		if len(tasks) == 0 {
			<-s.slots
			return
		}

		task := tasks[0]
		if task == nil {
			<-s.slots
			continue
		}
		s.workers.Add(1)
		go func(task *CloudBillSyncTask, leaseToken string) {
			defer func() {
				<-s.slots
				s.workers.Done()
			}()
			s.executeTask(ctx, task, leaseToken)
		}(task, leaseToken)
	}
}

func (s *CloudBillingAutoSyncScheduler) executeTask(ctx context.Context, task *CloudBillSyncTask, leaseToken string) {
	if task == nil {
		return
	}
	if strings.EqualFold(strings.TrimSpace(task.Provider), CloudBillingProviderAmap) {
		s.executeAmapTask(ctx, task, leaseToken)
		return
	}

	account, err := s.useCase.cloudRepo.GetByID(ctx, task.CloudAccountID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			s.markTaskSkipped(task, leaseToken, "云账号已删除")
			return
		}
		s.finishTaskFailure(task, leaseToken, nil, "读取云账号失败: "+err.Error())
		return
	}
	if account == nil || account.Status != 1 {
		s.markTaskSkipped(task, leaseToken, "云账号已禁用")
		return
	}
	if _, ok := s.useCase.providers[strings.ToLower(strings.TrimSpace(account.Provider))]; !ok {
		s.markTaskSkipped(task, leaseToken, "该云账号暂不支持费用同步")
		return
	}

	syncCtx, cancel := context.WithTimeout(ctx, s.opts.TaskTimeout)
	result, syncErr := s.useCase.Sync(syncCtx, CloudBillSyncRequest{
		AccountIDs:   []uint{task.CloudAccountID},
		BillingMonth: task.BillingMonth,
		LockLeaseTTL: s.opts.TaskTimeout + time.Minute,
	}, cloudBillingTaskTrigger(task.TaskType))
	cancel()

	job := cloudBillingTaskLastJob(result)
	jobID := cloudBillingTaskJobID(job)
	if job != nil && job.Status == CloudBillSyncStatusSuccess {
		s.markTaskSuccess(task, leaseToken, jobID)
		return
	}
	if job != nil && job.Status == CloudBillSyncStatusSkipped {
		message := strings.TrimSpace(job.ErrorMessage)
		if message == "" {
			message = "同一云账号和账期正在同步"
		}
		s.markTaskRetry(task, leaseToken, jobID, CloudBillSyncTaskErrorConcurrentSync, message, cloudBillingConcurrentSyncRetryDelay)
		return
	}

	message := cloudBillingTaskFailureMessage(syncErr, job, account)
	s.finishTaskFailure(task, leaseToken, jobID, message)
}

func (s *CloudBillingAutoSyncScheduler) executeAmapTask(ctx context.Context, task *CloudBillSyncTask, leaseToken string) {
	if s == nil || s.useCase == nil || s.useCase.amapSourceRepo == nil {
		s.markTaskSkipped(task, leaseToken, "高德费用数据源服务未初始化")
		return
	}
	if task.AmapBillingSourceID == 0 {
		s.markTaskSkipped(task, leaseToken, "高德费用数据源不存在")
		return
	}
	source, err := s.useCase.amapSourceRepo.GetByID(ctx, task.AmapBillingSourceID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			s.markTaskSkipped(task, leaseToken, "高德费用数据源已删除")
			return
		}
		s.finishTaskFailure(task, leaseToken, nil, "读取高德费用数据源失败: "+err.Error())
		return
	}
	if source == nil || !source.Enabled || !source.AutoSyncEnabled {
		s.markTaskSkipped(task, leaseToken, "高德费用数据源已停用自动同步")
		return
	}

	syncCtx, cancel := context.WithTimeout(ctx, s.opts.TaskTimeout)
	result, syncErr := s.useCase.SyncAmap(syncCtx, AmapBillingSyncRequest{
		SourceIDs:    []uint{source.ID},
		BillingMonth: task.BillingMonth,
		LockLeaseTTL: s.opts.TaskTimeout + time.Minute,
	}, cloudBillingTaskTrigger(task.TaskType))
	cancel()

	job := cloudBillingTaskLastJob(result)
	jobID := cloudBillingTaskJobID(job)
	if job != nil && job.Status == CloudBillSyncStatusSuccess {
		s.markTaskSuccess(task, leaseToken, jobID)
		return
	}
	if job != nil && job.Status == CloudBillSyncStatusSkipped {
		message := strings.TrimSpace(job.ErrorMessage)
		if message == "" {
			message = "同一高德费用数据源和账期正在同步"
		}
		s.markTaskRetry(task, leaseToken, jobID, CloudBillSyncTaskErrorConcurrentSync, message, cloudBillingConcurrentSyncRetryDelay)
		return
	}

	message := cloudBillingTaskFailureMessage(syncErr, job, nil)
	s.finishTaskFailure(task, leaseToken, jobID, message)
}

func (s *CloudBillingAutoSyncScheduler) markTaskSuccess(task *CloudBillSyncTask, leaseToken string, jobID *uint) {
	ctx, cancel := cloudBillingTaskUpdateContext()
	defer cancel()
	updated, err := s.useCase.taskRepo.MarkSuccess(ctx, task.ID, leaseToken, jobID, s.currentTime())
	if err != nil {
		appLogger.Error("云费用自动同步任务完成状态更新失败", zap.Uint("taskID", task.ID), zap.Error(err))
		return
	}
	if updated {
		appLogger.Info("云费用自动同步任务完成", zap.Uint("taskID", task.ID), zap.Uint("cloudAccountID", task.CloudAccountID), zap.String("billingMonth", task.BillingMonth))
	}
}

func (s *CloudBillingAutoSyncScheduler) markTaskSkipped(task *CloudBillSyncTask, leaseToken, reason string) {
	ctx, cancel := cloudBillingTaskUpdateContext()
	defer cancel()
	updated, err := s.useCase.taskRepo.MarkSkipped(ctx, task.ID, leaseToken, reason, s.currentTime())
	if err != nil {
		appLogger.Error("云费用自动同步任务跳过状态更新失败", zap.Uint("taskID", task.ID), zap.Error(err))
		return
	}
	if updated {
		appLogger.Info("云费用自动同步任务已跳过", zap.Uint("taskID", task.ID), zap.String("reason", reason))
	}
}

func (s *CloudBillingAutoSyncScheduler) finishTaskFailure(task *CloudBillSyncTask, leaseToken string, jobID *uint, message string) {
	class, retryable := cloudBillingTaskFailureClass(message)
	if !retryable {
		ctx, cancel := cloudBillingTaskUpdateContext()
		defer cancel()
		updated, err := s.useCase.taskRepo.MarkFailed(ctx, task.ID, leaseToken, jobID, class, message, s.currentTime())
		if err != nil {
			appLogger.Error("云费用自动同步任务失败状态更新失败", zap.Uint("taskID", task.ID), zap.Error(err))
			return
		}
		if updated {
			appLogger.Warn("云费用自动同步任务不可重试", zap.Uint("taskID", task.ID), zap.String("errorClass", class))
		}
		return
	}

	s.markTaskRetry(task, leaseToken, jobID, class, message, cloudBillingRetryDelay(task.Attempt, s.opts.RetryInitialDelay, s.opts.RetryMaxDelay))
}

func (s *CloudBillingAutoSyncScheduler) markTaskRetry(task *CloudBillSyncTask, leaseToken string, jobID *uint, errorClass, message string, delay time.Duration) {
	if delay <= 0 {
		delay = s.opts.RetryInitialDelay
	}
	now := s.currentTime()
	ctx, cancel := cloudBillingTaskUpdateContext()
	defer cancel()
	updatedTask, updated, err := s.useCase.taskRepo.MarkRetry(ctx, task.ID, leaseToken, jobID, now.Add(delay), errorClass, message, now)
	if err != nil {
		appLogger.Error("云费用自动同步任务重试状态更新失败", zap.Uint("taskID", task.ID), zap.Error(err))
		return
	}
	if !updated {
		return
	}
	if updatedTask != nil && updatedTask.Status == CloudBillSyncTaskStatusFailed {
		appLogger.Warn("云费用自动同步任务已达到最大重试次数", zap.Uint("taskID", task.ID), zap.String("errorClass", errorClass))
		return
	}
	appLogger.Warn("云费用自动同步任务等待重试", zap.Uint("taskID", task.ID), zap.String("errorClass", errorClass), zap.Duration("retryAfter", delay))
}

func (s *CloudBillingAutoSyncScheduler) currentTime() time.Time {
	now := time.Now()
	if s.useCase != nil && s.useCase.now != nil {
		now = s.useCase.now()
	}
	if s.location == nil {
		return now
	}
	return now.In(s.location)
}

func cloudBillingTaskUpdateContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), cloudBillingTaskUpdateTimeout)
}

func cloudBillingTaskLastJob(result *CloudBillSyncResult) *CloudBillSyncJob {
	if result == nil || len(result.Jobs) == 0 {
		return nil
	}
	return result.Jobs[len(result.Jobs)-1]
}

func cloudBillingTaskJobID(job *CloudBillSyncJob) *uint {
	if job == nil || job.ID == 0 {
		return nil
	}
	id := job.ID
	return &id
}

func cloudBillingTaskFailureMessage(syncErr error, job *CloudBillSyncJob, account *CloudAccount) string {
	if job != nil && strings.TrimSpace(job.ErrorMessage) != "" {
		return job.ErrorMessage
	}
	if syncErr != nil {
		return sanitizeCloudBillingError(syncErr.Error(), account)
	}
	return "云费用同步未返回可用的结果"
}

func cloudBillingTaskTrigger(taskType string) string {
	if taskType == CloudBillSyncTaskTypeMonthlyReconcile {
		return CloudBillSyncTriggerScheduledMonthly
	}
	return CloudBillSyncTriggerScheduledDaily
}

func cloudBillingTaskRunKey(taskType string, location *time.Location, scheduledAt time.Time, accountID uint, billingMonth string) string {
	if location == nil {
		location = time.FixedZone(defaultCloudBillingTimezone, 8*60*60)
	}
	timezone := location.String()
	return fmt.Sprintf("%s:%s:%s:%d:%s", taskType, timezone, scheduledAt.In(location).Format("2006-01-02"), accountID, billingMonth)
}

func amapBillingTaskRunKey(taskType string, location *time.Location, scheduledAt time.Time, sourceID uint, billingMonth string) string {
	return "amap:" + cloudBillingTaskRunKey(taskType, location, scheduledAt, sourceID, billingMonth)
}

func cloudBillingScheduledTime(day time.Time, scheduleAt string, location *time.Location) time.Time {
	if location == nil {
		location = time.FixedZone(defaultCloudBillingTimezone, 8*60*60)
	}
	parsed, _ := time.Parse("15:04", normalizeCloudBillingScheduleAt(scheduleAt, defaultCloudBillingDailySyncAt))
	localDay := day.In(location)
	return time.Date(localDay.Year(), localDay.Month(), localDay.Day(), parsed.Hour(), parsed.Minute(), 0, 0, location)
}

func cloudBillingRetryDelay(attempt int, initialDelay, maxDelay time.Duration) time.Duration {
	if initialDelay <= 0 {
		initialDelay = defaultCloudBillingRetryInitialDelay
	}
	if maxDelay <= 0 {
		maxDelay = defaultCloudBillingRetryMaxDelay
	}
	if maxDelay < initialDelay {
		return maxDelay
	}
	if attempt <= 1 {
		return initialDelay
	}

	delay := initialDelay
	for retry := 1; retry < attempt; retry++ {
		if delay >= maxDelay/4 {
			return maxDelay
		}
		delay *= 4
	}
	return delay
}

// cloudBillingTaskFailureClass separates failures worth retrying from
// configuration/authentication failures that require an operator to act.
func cloudBillingTaskFailureClass(message string) (string, bool) {
	value := strings.ToLower(strings.TrimSpace(message))
	if value == "" {
		return "unknown", true
	}
	for _, token := range []string{
		"accessdenied", "access denied", "unauthorized", "not authorized",
		"permission denied", "nopermission", "forbidden", "authfailure",
		"signaturedoesnotmatch", "signaturefailure", "invalidaccesskey",
		"invalid access key", "invalidsecretid", "authentication failed",
		"invalidparameter", "invalid parameter", "missingparameter", "missing parameter",
		"cookie", "会话未授权", "已过期", "账单字段", "未识别到",
	} {
		if strings.Contains(value, token) {
			return "authorization_or_configuration", false
		}
	}
	for _, token := range []string{"requestlimitexceeded", "throttl", "rate limit", "too many requests"} {
		if strings.Contains(value, token) {
			return "rate_limited", true
		}
	}
	for _, token := range []string{"summarydatanotready", "summary data not ready", "bill data not ready"} {
		if strings.Contains(value, token) {
			return "bill_not_ready", true
		}
	}
	for _, token := range []string{
		"deadline exceeded", "timeout", "i/o timeout", "dial tcp", "connection reset",
		"connection refused", "no such host", "temporary", "service unavailable",
		"bad gateway", "gateway timeout", "internalerror", "internal error", "http 5",
	} {
		if strings.Contains(value, token) {
			return "transient", true
		}
	}
	return "provider_error", true
}

func normalizeCloudBillingAutoSyncOptions(opts CloudBillingAutoSyncOptions) CloudBillingAutoSyncOptions {
	if strings.TrimSpace(opts.Timezone) == "" {
		opts.Timezone = defaultCloudBillingTimezone
	} else if _, err := time.LoadLocation(opts.Timezone); err != nil {
		opts.Timezone = defaultCloudBillingTimezone
	}
	opts.DailySyncAt = normalizeCloudBillingScheduleAt(opts.DailySyncAt, defaultCloudBillingDailySyncAt)
	opts.MonthlyReconcileAt = normalizeCloudBillingScheduleAt(opts.MonthlyReconcileAt, defaultCloudBillingMonthlyReconcileAt)
	if opts.MonthlyReconcileDays <= 0 {
		opts.MonthlyReconcileDays = defaultCloudBillingMonthlyReconcileDays
	}
	if opts.MonthlyReconcileDays > 31 {
		opts.MonthlyReconcileDays = 31
	}
	if opts.WorkerScanInterval <= 0 {
		opts.WorkerScanInterval = defaultCloudBillingWorkerScanInterval
	}
	if opts.WorkerConcurrency <= 0 {
		opts.WorkerConcurrency = defaultCloudBillingWorkerConcurrency
	}
	if opts.TaskTimeout <= 0 {
		opts.TaskTimeout = defaultCloudBillingTaskTimeout
	}
	if opts.RetryMaxAttempts <= 0 {
		opts.RetryMaxAttempts = defaultCloudBillingRetryMaxAttempts
	}
	if opts.RetryInitialDelay <= 0 {
		opts.RetryInitialDelay = defaultCloudBillingRetryInitialDelay
	}
	if opts.RetryMaxDelay <= 0 {
		opts.RetryMaxDelay = defaultCloudBillingRetryMaxDelay
	}
	if opts.RetryMaxDelay < opts.RetryInitialDelay {
		opts.RetryMaxDelay = opts.RetryInitialDelay
	}
	if opts.MaxRecordsPerSync <= 0 {
		opts.MaxRecordsPerSync = defaultCloudBillingMaxRecordsPerSync
	}
	if opts.Interval <= 0 {
		opts.Interval = defaultCloudBillingAutoSyncInterval
	}
	if opts.InitialDelay < 0 {
		opts.InitialDelay = defaultCloudBillingAutoSyncInitialDelay
	}
	return opts
}

func normalizeCloudBillingScheduleAt(value, fallback string) string {
	value = strings.TrimSpace(value)
	if parsed, err := time.Parse("15:04", value); err == nil && parsed.Format("15:04") == value {
		return value
	}
	return fallback
}
