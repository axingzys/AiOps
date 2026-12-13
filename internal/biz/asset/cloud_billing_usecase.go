// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies
// of the Software, and to permit persons to whom the Software is furnished to do
// so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.

package asset

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
)

var cloudBillingURLQueryPattern = regexp.MustCompile(`https?://[^\s"'?]+\?[^\s"']+`)

// A manual browser request can run for up to 30 minutes. Keep its default
// account/month lease slightly longer; automatic tasks pass their own bounded
// timeout through CloudBillSyncRequest.LockLeaseTTL.
const cloudBillingSyncLockLeaseTTL = 35 * time.Minute

type CloudBillingUseCase struct {
	cloudRepo        CloudAccountRepo
	billingRepo      CloudBillingRepo
	detailStageRepo  AliyunBillDetailStageRepo
	ossSourceRepo    AliyunBillOSSSourceRepo
	hostRepo         HostRepo
	taskRepo         CloudBillingTaskRepo
	lockRepo         CloudBillingLockRepo
	providers        map[string]CloudBillingProvider
	ossReader        AliyunBillOSSReader
	amapSourceRepo   AmapBillingSourceRepo
	amapLockRepo     AmapBillingLockRepo
	amapUsageRepo    AmapServiceUsageRepo
	amapSecretSealer *amapBillingSecretSealer
	amapVerifier     AmapBillingSessionVerifier
	amapReader       AmapBillingReader
	now              func() time.Time
}

func NewCloudBillingUseCase(
	cloudRepo CloudAccountRepo,
	billingRepo CloudBillingRepo,
	hostRepo HostRepo,
	providers map[string]CloudBillingProvider,
) *CloudBillingUseCase {
	return newCloudBillingUseCase(cloudRepo, billingRepo, hostRepo, providers, nil, nil, nil, nil, nil)
}

// NewCloudBillingUseCaseWithAutomation adds durable automatic-sync task and
// account/month lock repositories. The original constructor remains available
// for focused callers and tests that only need manual synchronization.
func NewCloudBillingUseCaseWithAutomation(
	cloudRepo CloudAccountRepo,
	billingRepo CloudBillingRepo,
	hostRepo HostRepo,
	providers map[string]CloudBillingProvider,
	taskRepo CloudBillingTaskRepo,
	lockRepo CloudBillingLockRepo,
) *CloudBillingUseCase {
	return newCloudBillingUseCase(cloudRepo, billingRepo, hostRepo, providers, taskRepo, lockRepo, nil, nil, nil)
}

// NewCloudBillingUseCaseWithAutomationAndAliyunDetailStage adds the isolated
// detailed-bill staging repository. The ordinary daily/monthly scheduler still
// performs summary imports only; detailed data is fetched exclusively by an
// explicit manual action.
func NewCloudBillingUseCaseWithAutomationAndAliyunDetailStage(
	cloudRepo CloudAccountRepo,
	billingRepo CloudBillingRepo,
	hostRepo HostRepo,
	providers map[string]CloudBillingProvider,
	taskRepo CloudBillingTaskRepo,
	lockRepo CloudBillingLockRepo,
	detailStageRepo AliyunBillDetailStageRepo,
) *CloudBillingUseCase {
	return newCloudBillingUseCase(cloudRepo, billingRepo, hostRepo, providers, taskRepo, lockRepo, detailStageRepo, nil, nil)
}

// NewCloudBillingUseCaseWithAliyunOSSDetailSource adds a separately audited,
// read-only OSS bill-detail path. It intentionally does not alter the daily or
// monthly summary scheduler, and creating a source makes no Alibaba Cloud API
// call.
func NewCloudBillingUseCaseWithAliyunOSSDetailSource(
	cloudRepo CloudAccountRepo,
	billingRepo CloudBillingRepo,
	hostRepo HostRepo,
	providers map[string]CloudBillingProvider,
	taskRepo CloudBillingTaskRepo,
	lockRepo CloudBillingLockRepo,
	detailStageRepo AliyunBillDetailStageRepo,
	ossSourceRepo AliyunBillOSSSourceRepo,
	ossReader AliyunBillOSSReader,
) *CloudBillingUseCase {
	return newCloudBillingUseCase(cloudRepo, billingRepo, hostRepo, providers, taskRepo, lockRepo, detailStageRepo, ossSourceRepo, ossReader)
}

// NewCloudBillingUseCaseWithAliyunOSSDetailSourceAndAmapBillingSource keeps
// Amap's browser-session configuration separate from cloud account discovery.
// The generic cloud billing snapshot path remains unchanged until the Amap
// reader is enabled with a verified, authorized billing endpoint.
func NewCloudBillingUseCaseWithAliyunOSSDetailSourceAndAmapBillingSource(
	cloudRepo CloudAccountRepo,
	billingRepo CloudBillingRepo,
	hostRepo HostRepo,
	providers map[string]CloudBillingProvider,
	taskRepo CloudBillingTaskRepo,
	lockRepo CloudBillingLockRepo,
	detailStageRepo AliyunBillDetailStageRepo,
	ossSourceRepo AliyunBillOSSSourceRepo,
	ossReader AliyunBillOSSReader,
	amapSourceRepo AmapBillingSourceRepo,
	serverSecret []byte,
) *CloudBillingUseCase {
	useCase := newCloudBillingUseCase(cloudRepo, billingRepo, hostRepo, providers, taskRepo, lockRepo, detailStageRepo, ossSourceRepo, ossReader)
	useCase.amapSourceRepo = amapSourceRepo
	useCase.amapVerifier = NewAmapBillingSessionVerifier()
	if sealer, err := newAmapBillingSecretSealer(serverSecret); err == nil {
		useCase.amapSecretSealer = sealer
	}
	return useCase
}

// NewCloudBillingUseCaseWithAmapBillingCollector enables the deliberately
// separate Amap read-only collection flow. Its source/month lock and reader do
// not participate in cloud-account resource discovery, so an API/SaaS charge
// cannot be mistaken for an ECS/CVM asset bill.
func NewCloudBillingUseCaseWithAmapBillingCollector(
	cloudRepo CloudAccountRepo,
	billingRepo CloudBillingRepo,
	hostRepo HostRepo,
	providers map[string]CloudBillingProvider,
	taskRepo CloudBillingTaskRepo,
	lockRepo CloudBillingLockRepo,
	detailStageRepo AliyunBillDetailStageRepo,
	ossSourceRepo AliyunBillOSSSourceRepo,
	ossReader AliyunBillOSSReader,
	amapSourceRepo AmapBillingSourceRepo,
	amapLockRepo AmapBillingLockRepo,
	serverSecret []byte,
	amapReader AmapBillingReader,
) *CloudBillingUseCase {
	useCase := NewCloudBillingUseCaseWithAliyunOSSDetailSourceAndAmapBillingSource(
		cloudRepo,
		billingRepo,
		hostRepo,
		providers,
		taskRepo,
		lockRepo,
		detailStageRepo,
		ossSourceRepo,
		ossReader,
		amapSourceRepo,
		serverSecret,
	)
	useCase.amapLockRepo = amapLockRepo
	if amapReader == nil {
		amapReader = NewAmapBillingReader(0)
	}
	useCase.amapReader = amapReader
	return useCase
}

// NewCloudBillingUseCaseWithAmapBillingCollectorAndUsage adds the separate
// non-financial Amap service-usage snapshot repository. Keeping this as a
// companion constructor preserves callers of the earlier collector-only
// constructor while ensuring quota counters cannot enter CloudBillRecord CNY
// aggregates.
func NewCloudBillingUseCaseWithAmapBillingCollectorAndUsage(
	cloudRepo CloudAccountRepo,
	billingRepo CloudBillingRepo,
	hostRepo HostRepo,
	providers map[string]CloudBillingProvider,
	taskRepo CloudBillingTaskRepo,
	lockRepo CloudBillingLockRepo,
	detailStageRepo AliyunBillDetailStageRepo,
	ossSourceRepo AliyunBillOSSSourceRepo,
	ossReader AliyunBillOSSReader,
	amapSourceRepo AmapBillingSourceRepo,
	amapLockRepo AmapBillingLockRepo,
	amapUsageRepo AmapServiceUsageRepo,
	serverSecret []byte,
	amapReader AmapBillingReader,
) *CloudBillingUseCase {
	useCase := NewCloudBillingUseCaseWithAmapBillingCollector(
		cloudRepo,
		billingRepo,
		hostRepo,
		providers,
		taskRepo,
		lockRepo,
		detailStageRepo,
		ossSourceRepo,
		ossReader,
		amapSourceRepo,
		amapLockRepo,
		serverSecret,
		amapReader,
	)
	useCase.amapUsageRepo = amapUsageRepo
	return useCase
}

func newCloudBillingUseCase(
	cloudRepo CloudAccountRepo,
	billingRepo CloudBillingRepo,
	hostRepo HostRepo,
	providers map[string]CloudBillingProvider,
	taskRepo CloudBillingTaskRepo,
	lockRepo CloudBillingLockRepo,
	detailStageRepo AliyunBillDetailStageRepo,
	ossSourceRepo AliyunBillOSSSourceRepo,
	ossReader AliyunBillOSSReader,
) *CloudBillingUseCase {
	return &CloudBillingUseCase{
		cloudRepo:       cloudRepo,
		billingRepo:     billingRepo,
		detailStageRepo: detailStageRepo,
		ossSourceRepo:   ossSourceRepo,
		hostRepo:        hostRepo,
		taskRepo:        taskRepo,
		lockRepo:        lockRepo,
		providers:       providers,
		ossReader:       ossReader,
		now:             time.Now,
	}
}

// ListAmapBillingSources returns configuration and runtime state without ever
// exposing the browser session credential.
func (uc *CloudBillingUseCase) ListAmapBillingSources(ctx context.Context) ([]*AmapBillingSourceVO, error) {
	if err := uc.ensureAmapBillingSourceReady(); err != nil {
		return nil, err
	}
	items, err := uc.amapSourceRepo.List(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]*AmapBillingSourceVO, 0, len(items))
	for _, item := range items {
		if item != nil {
			result = append(result, toAmapBillingSourceVO(item))
		}
	}
	return result, nil
}

// CreateAmapBillingSource stores an explicitly authorized Amap session as an
// encrypted, read-only billing source. The raw session cookie is accepted only
// in this call and is intentionally never returned.
func (uc *CloudBillingUseCase) CreateAmapBillingSource(ctx context.Context, req AmapBillingSourceRequest) (*AmapBillingSourceVO, error) {
	if err := uc.ensureAmapBillingSourceReady(); err != nil {
		return nil, err
	}
	name, authorizationReference, projectName, costCenter, expiresAt, err := normalizeAmapBillingSourceRequest(req)
	if err != nil {
		return nil, err
	}
	cookie, err := normalizeAmapSessionCookie(req.SessionCookie)
	if err != nil {
		return nil, err
	}
	encryptedCookie, err := uc.amapSecretSealer.Seal(cookie)
	if err != nil {
		return nil, fmt.Errorf("加密高德授权 Cookie 失败")
	}
	now := uc.now()
	source := &AmapBillingSource{
		Name:                   name,
		AuthorizationReference: authorizationReference,
		EncryptedSessionCookie: encryptedCookie,
		CookieUpdatedAt:        &now,
		CookieExpiresAt:        expiresAt,
		DefaultProjectName:     projectName,
		DefaultCostCenter:      costCenter,
		Enabled:                req.Enabled,
		AutoSyncEnabled:        req.Enabled && req.AutoSyncEnabled,
	}
	if err := uc.amapSourceRepo.Create(ctx, source); err != nil {
		return nil, fmt.Errorf("保存高德费用数据源失败: %w", err)
	}
	return toAmapBillingSourceVO(source), nil
}

// UpdateAmapBillingSource updates administrative metadata and, only when a new
// session cookie is supplied, rotates the encrypted provider credential.
func (uc *CloudBillingUseCase) UpdateAmapBillingSource(ctx context.Context, id uint, req AmapBillingSourceRequest) (*AmapBillingSourceVO, error) {
	if err := uc.ensureAmapBillingSourceReady(); err != nil {
		return nil, err
	}
	if id == 0 {
		return nil, fmt.Errorf("高德费用数据源 ID 不能为空")
	}
	source, err := uc.amapSourceRepo.GetByID(ctx, id)
	if err != nil || source == nil {
		return nil, fmt.Errorf("高德费用数据源不存在")
	}
	name, authorizationReference, projectName, costCenter, expiresAt, err := normalizeAmapBillingSourceRequest(req)
	if err != nil {
		return nil, err
	}
	source.Name = name
	source.AuthorizationReference = authorizationReference
	source.CookieExpiresAt = expiresAt
	source.DefaultProjectName = projectName
	source.DefaultCostCenter = costCenter
	source.Enabled = req.Enabled
	source.AutoSyncEnabled = req.Enabled && req.AutoSyncEnabled

	if strings.TrimSpace(req.SessionCookie) != "" {
		cookie, err := normalizeAmapSessionCookie(req.SessionCookie)
		if err != nil {
			return nil, err
		}
		encryptedCookie, err := uc.amapSecretSealer.Seal(cookie)
		if err != nil {
			return nil, fmt.Errorf("加密高德授权 Cookie 失败")
		}
		now := uc.now()
		source.EncryptedSessionCookie = encryptedCookie
		source.CookieUpdatedAt = &now
		source.LastError = ""
	}
	if err := uc.amapSourceRepo.Update(ctx, source); err != nil {
		return nil, fmt.Errorf("更新高德费用数据源失败: %w", err)
	}
	return toAmapBillingSourceVO(source), nil
}

// DeleteAmapBillingSource permanently removes the encrypted session
// configuration. It intentionally does not delete any already imported bill
// snapshots once the reader is enabled in a later phase.
func (uc *CloudBillingUseCase) DeleteAmapBillingSource(ctx context.Context, id uint) error {
	if err := uc.ensureAmapBillingSourceReady(); err != nil {
		return err
	}
	if id == 0 {
		return fmt.Errorf("高德费用数据源 ID 不能为空")
	}
	if _, err := uc.amapSourceRepo.GetByID(ctx, id); err != nil {
		return fmt.Errorf("高德费用数据源不存在")
	}
	if err := uc.amapSourceRepo.Delete(ctx, id); err != nil {
		return fmt.Errorf("删除高德费用数据源失败: %w", err)
	}
	return nil
}

// VerifyAmapBillingSource validates the stored browser session through a
// read-only Amap endpoint. No billing detail is persisted during verification.
func (uc *CloudBillingUseCase) VerifyAmapBillingSource(ctx context.Context, id uint) (*AmapBillingSourceVO, error) {
	if err := uc.ensureAmapBillingSourceReady(); err != nil {
		return nil, err
	}
	if id == 0 {
		return nil, fmt.Errorf("高德费用数据源 ID 不能为空")
	}
	source, err := uc.amapSourceRepo.GetByID(ctx, id)
	if err != nil || source == nil {
		return nil, fmt.Errorf("高德费用数据源不存在")
	}
	cookie, err := uc.amapSecretSealer.Open(source.EncryptedSessionCookie)
	if err != nil {
		message := sanitizeAmapBillingSourceError(err)
		_ = uc.amapSourceRepo.UpdateVerification(ctx, source.ID, source.LastVerifiedAt, message)
		return toAmapBillingSourceVO(source), fmt.Errorf("%s", message)
	}
	if err := uc.amapVerifier.Verify(ctx, cookie); err != nil {
		message := sanitizeAmapBillingSourceError(err)
		source.LastError = message
		_ = uc.amapSourceRepo.UpdateVerification(ctx, source.ID, source.LastVerifiedAt, message)
		return toAmapBillingSourceVO(source), fmt.Errorf("%s", message)
	}
	now := uc.now()
	source.LastVerifiedAt = &now
	source.LastError = ""
	if err := uc.amapSourceRepo.UpdateVerification(ctx, source.ID, source.LastVerifiedAt, ""); err != nil {
		return nil, fmt.Errorf("记录高德会话验证结果失败: %w", err)
	}
	return toAmapBillingSourceVO(source), nil
}

// ProbeAmapBillingSource reads the fixed Amap billing endpoint and retains
// only its safe field shape. It intentionally exposes no response values,
// Cookies, Key values, or raw console payload to the HTTP layer.
func (uc *CloudBillingUseCase) ProbeAmapBillingSource(ctx context.Context, id uint, billingMonth string) (*AmapBillingSourceVO, *AmapBillingProbeResult, error) {
	if err := uc.ensureAmapBillingCollectorReady(); err != nil {
		return nil, nil, err
	}
	if id == 0 {
		return nil, nil, fmt.Errorf("高德费用数据源 ID 不能为空")
	}
	month, err := normalizeCloudBillingMonth(billingMonth, uc.now())
	if err != nil {
		return nil, nil, err
	}
	source, err := uc.amapSourceRepo.GetByID(ctx, id)
	if err != nil || source == nil {
		return nil, nil, fmt.Errorf("高德费用数据源不存在")
	}
	if !source.Enabled {
		return toAmapBillingSourceVO(source), nil, fmt.Errorf("高德费用数据源已停用")
	}
	if err := uc.ensureAmapSourceCookieUsable(source); err != nil {
		message := sanitizeAmapBillingCollectorError(err, "")
		now := uc.now()
		source.LastError = message
		_ = uc.amapSourceRepo.UpdateRuntimeState(ctx, source.ID, nil, &now, "", message)
		return toAmapBillingSourceVO(source), nil, fmt.Errorf("%s", message)
	}
	cookie, err := uc.amapSecretSealer.Open(source.EncryptedSessionCookie)
	if err != nil {
		message := sanitizeAmapBillingCollectorError(err, "")
		now := uc.now()
		source.LastError = message
		_ = uc.amapSourceRepo.UpdateRuntimeState(ctx, source.ID, nil, &now, "", message)
		return toAmapBillingSourceVO(source), nil, fmt.Errorf("%s", message)
	}

	probe, probeErr := uc.amapReader.Probe(ctx, source, cookie, month)
	now := uc.now()
	summary := ""
	message := ""
	if probe != nil {
		summary = truncateAmapBillingText(probe.Summary, 1000)
	}
	if probeErr != nil {
		message = sanitizeAmapBillingCollectorError(probeErr, cookie)
	}
	source.LastProbedAt = &now
	source.LastProbeSummary = summary
	source.LastError = message
	if err := uc.amapSourceRepo.UpdateRuntimeState(ctx, source.ID, nil, &now, summary, message); err != nil {
		return nil, probe, fmt.Errorf("记录高德账单字段探测结果失败: %w", err)
	}
	if probeErr != nil {
		return toAmapBillingSourceVO(source), probe, fmt.Errorf("%s", message)
	}
	return toAmapBillingSourceVO(source), probe, nil
}

// ListAmapServiceUsage exposes the most recent normalized quota snapshot for
// each Amap service. It never reads a browser Cookie and is deliberately
// independent from the bill amount overview.
func (uc *CloudBillingUseCase) ListAmapServiceUsage(ctx context.Context, sourceID uint) ([]*AmapServiceUsageSnapshot, error) {
	if err := uc.ensureAmapServiceUsageReady(); err != nil {
		return nil, err
	}
	if sourceID > 0 {
		if _, err := uc.amapSourceRepo.GetByID(ctx, sourceID); err != nil {
			return nil, fmt.Errorf("高德费用数据源不存在")
		}
	}
	items, err := uc.amapUsageRepo.ListLatest(ctx, AmapServiceUsageQuery{AmapBillingSourceID: sourceID})
	if err != nil {
		return nil, fmt.Errorf("查询高德服务用量失败: %w", err)
	}
	sources, err := uc.amapSourceRepo.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("查询高德费用数据源失败: %w", err)
	}
	names := make(map[uint]string, len(sources))
	for _, source := range sources {
		if source != nil {
			names[source.ID] = source.Name
		}
	}
	for _, item := range items {
		if item != nil {
			item.SourceName = names[item.AmapBillingSourceID]
		}
	}
	return items, nil
}

// SyncAmapServiceUsage reads the fixed, authorized Amap product-usage routes
// and persists only normalized counters. A lack of service name plus quota
// fields is an error and therefore cannot create a misleading zero snapshot.
func (uc *CloudBillingUseCase) SyncAmapServiceUsage(ctx context.Context, sourceID uint) (*AmapServiceUsageSyncResult, error) {
	if err := uc.ensureAmapServiceUsageReady(); err != nil {
		return nil, err
	}
	if sourceID == 0 {
		return nil, fmt.Errorf("高德费用数据源 ID 不能为空")
	}
	source, err := uc.amapSourceRepo.GetByID(ctx, sourceID)
	if err != nil || source == nil {
		return nil, fmt.Errorf("高德费用数据源不存在")
	}
	if !source.Enabled {
		return nil, fmt.Errorf("高德费用数据源已停用")
	}
	if err := uc.ensureAmapSourceCookieUsable(source); err != nil {
		return nil, fmt.Errorf("%s", sanitizeAmapBillingCollectorError(err, ""))
	}
	cookie, err := uc.amapSecretSealer.Open(source.EncryptedSessionCookie)
	if err != nil {
		return nil, fmt.Errorf("%s", sanitizeAmapBillingCollectorError(err, ""))
	}
	fetched, err := uc.amapReader.FetchServiceUsage(ctx, source, cookie)
	if err != nil {
		return nil, fmt.Errorf("%s", sanitizeAmapBillingCollectorError(err, cookie))
	}
	if fetched == nil || len(fetched.Snapshots) == 0 {
		return nil, errAmapBillingSchemaUnrecognized
	}
	observedAt := uc.now()
	items := make([]*AmapServiceUsageSnapshot, 0, len(fetched.Snapshots))
	for _, item := range fetched.Snapshots {
		if item == nil || item.ServiceKey == "" || strings.TrimSpace(item.ServiceName) == "" {
			continue
		}
		item.AmapBillingSourceID = source.ID
		item.ObservedAt = observedAt
		item.ObservedDate = observedAt.Format("2006-01-02")
		item.SourceName = ""
		items = append(items, item)
	}
	if len(items) == 0 {
		return nil, errAmapBillingSchemaUnrecognized
	}
	if err := uc.amapUsageRepo.UpsertSnapshots(ctx, items); err != nil {
		return nil, fmt.Errorf("保存高德服务用量快照失败: %w", err)
	}
	summary := fetched.Summary
	if strings.TrimSpace(summary) == "" {
		summary = fmt.Sprintf("已同步 %d 项高德服务用量快照", len(items))
	}
	return &AmapServiceUsageSyncResult{
		SourceID:      source.ID,
		SourceName:    source.Name,
		SnapshotCount: len(items),
		ObservedAt:    observedAt.Format("2006-01-02 15:04:05"),
		Summary:       truncateAmapBillingText(summary, 500),
	}, nil
}

// SyncAmap imports only records the read-only Amap collector can normalize
// safely. A partial/latest response is upserted without a destructive month
// replacement; a complete snapshot is the only case allowed to replace rows.
func (uc *CloudBillingUseCase) SyncAmap(ctx context.Context, req AmapBillingSyncRequest, trigger string) (*CloudBillSyncResult, error) {
	if err := uc.ensureAmapBillingCollectorReady(); err != nil {
		return nil, err
	}
	if trigger == "" {
		trigger = CloudBillSyncTriggerManualAmap
	}
	months, err := cloudBillingSyncMonths(req.BillingMonth, req.BackfillMonths, uc.now())
	if err != nil {
		return nil, err
	}
	sources, err := uc.resolveAmapSyncSources(ctx, req.SourceIDs)
	if err != nil {
		return nil, err
	}
	if len(sources) == 0 {
		return nil, fmt.Errorf("没有可同步的已启用高德费用数据源")
	}

	result := &CloudBillSyncResult{Jobs: make([]*CloudBillSyncJob, 0, len(sources)*len(months))}
	for _, source := range sources {
		for _, month := range months {
			job, syncErr := uc.syncAmapSourceMonth(ctx, source, month, trigger, req.LockLeaseTTL)
			if job != nil {
				result.Jobs = append(result.Jobs, job)
				switch job.Status {
				case CloudBillSyncStatusSuccess:
					result.SuccessCount++
				case CloudBillSyncStatusSkipped:
					result.SkippedCount++
				default:
					result.FailedCount++
				}
			}
			if syncErr != nil && job == nil {
				return result, syncErr
			}
		}
	}
	return result, nil
}

func (uc *CloudBillingUseCase) resolveAmapSyncSources(ctx context.Context, sourceIDs []uint) ([]*AmapBillingSource, error) {
	if len(sourceIDs) == 0 {
		items, err := uc.amapSourceRepo.ListEnabled(ctx)
		if err != nil {
			return nil, err
		}
		return items, nil
	}
	result := make([]*AmapBillingSource, 0, len(sourceIDs))
	seen := make(map[uint]struct{}, len(sourceIDs))
	for _, id := range sourceIDs {
		if id == 0 {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		source, err := uc.amapSourceRepo.GetByID(ctx, id)
		if err != nil || source == nil {
			return nil, fmt.Errorf("高德费用数据源 %d 不存在", id)
		}
		if source.Enabled {
			result = append(result, source)
		}
	}
	return result, nil
}

func (uc *CloudBillingUseCase) syncAmapSourceMonth(ctx context.Context, source *AmapBillingSource, billingMonth, trigger string, lockLeaseTTL time.Duration) (*CloudBillSyncJob, error) {
	if source == nil || source.ID == 0 {
		return nil, fmt.Errorf("高德费用数据源不存在")
	}
	startedAt := uc.now()
	job := &CloudBillSyncJob{
		AmapBillingSourceID: source.ID,
		Provider:            CloudBillingProviderAmap,
		BillingMonth:        billingMonth,
		TriggerType:         trigger,
		Status:              CloudBillSyncStatusRunning,
		StartedAt:           startedAt,
		AccountName:         source.Name,
	}
	if err := uc.billingRepo.CreateSyncJob(ctx, job); err != nil {
		return nil, fmt.Errorf("创建高德费用同步任务失败: %w", err)
	}

	var cookie string
	var fetchResult *AmapBillingFetchResult
	var syncErr error
	if !source.Enabled {
		syncErr = fmt.Errorf("高德费用数据源已停用")
	} else if err := uc.ensureAmapSourceCookieUsable(source); err != nil {
		syncErr = err
	} else {
		cookie, syncErr = uc.amapSecretSealer.Open(source.EncryptedSessionCookie)
	}

	leaseToken := ""
	if syncErr == nil && uc.amapLockRepo != nil {
		leaseToken = newCloudBillingLeaseToken()
		if lockLeaseTTL <= 0 {
			lockLeaseTTL = cloudBillingSyncLockLeaseTTL
		}
		acquired, lockErr := uc.amapLockRepo.TryAcquire(ctx, source.ID, billingMonth, leaseToken, lockLeaseTTL)
		if lockErr != nil {
			syncErr = lockErr
		} else if !acquired {
			finishedAt := uc.now()
			job.FinishedAt = &finishedAt
			job.Status = CloudBillSyncStatusSkipped
			job.ErrorMessage = "同一高德费用数据源和账期正在同步，请稍后重试"
			if err := uc.billingRepo.UpdateSyncJob(ctx, job); err != nil {
				return job, fmt.Errorf("更新高德费用同步任务失败: %w", err)
			}
			return job, nil
		}
		if acquired {
			defer func() {
				releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = uc.amapLockRepo.Release(releaseCtx, source.ID, billingMonth, leaseToken)
			}()
		}
	}

	if syncErr == nil {
		fetchResult, syncErr = uc.amapReader.Fetch(ctx, source, cookie, billingMonth)
		if syncErr == nil && fetchResult == nil {
			syncErr = fmt.Errorf("高德账单接口未返回数据")
		}
	}
	if syncErr == nil {
		syncedAt := uc.now()
		records := make([]*CloudBillRecord, 0, len(fetchResult.Records))
		for _, record := range fetchResult.Records {
			if record == nil {
				continue
			}
			record.CloudAccountID = 0
			record.AmapBillingSourceID = source.ID
			record.Provider = CloudBillingProviderAmap
			record.BillingMonth = billingMonth
			record.ProjectName = cloudBillingFirstNonEmpty(record.ProjectName, source.DefaultProjectName)
			record.CostCenter = cloudBillingFirstNonEmpty(record.CostCenter, source.DefaultCostCenter)
			record.Currency = normalizeCloudBillCurrency(record.Currency)
			record.SyncedAt = syncedAt
			record.HostID = nil
			record.RecordKey = amapBillingRecordKey(record)
			records = append(records, record)
		}
		// Never let an adapter regression turn a supposedly complete response
		// into an empty destructive replacement. A reader must provide at least
		// one normalized line before this month can be altered.
		if len(records) == 0 && fetchResult.NoRecordsForBillingMonth {
			// The fixed order-list endpoint was fully read and safely proved that
			// the requested month has no orders. This is a successful zero-record
			// run; it must not erase a previous snapshot or leave a false failure.
			job.Status = CloudBillSyncStatusSuccess
			job.RecordCount = 0
			job.RequestID = fetchResult.RequestID
		} else if len(records) == 0 {
			syncErr = fmt.Errorf("高德账单接口未返回可安全写入的明细记录")
		} else if fetchResult.CompleteMonthlySnapshot {
			syncErr = uc.billingRepo.ReplaceAmapRecords(ctx, source.ID, billingMonth, records)
		} else {
			syncErr = uc.billingRepo.UpsertAmapRecords(ctx, records)
		}
		if syncErr == nil {
			job.Status = CloudBillSyncStatusSuccess
			job.RecordCount = int64(len(records))
			job.RequestID = fetchResult.RequestID
		}
	}

	finishedAt := uc.now()
	job.FinishedAt = &finishedAt
	probeSummary := ""
	if fetchResult != nil && fetchResult.Probe != nil {
		probeSummary = truncateAmapBillingText(fetchResult.Probe.Summary, 1000)
	}
	if syncErr != nil {
		job.Status = CloudBillSyncStatusFailed
		job.ErrorMessage = sanitizeAmapBillingCollectorError(syncErr, cookie)
	}
	if err := uc.billingRepo.UpdateSyncJob(ctx, job); err != nil {
		return job, fmt.Errorf("更新高德费用同步任务失败: %w", err)
	}
	if syncErr == nil {
		source.LastSyncAt = &finishedAt
		source.LastError = ""
		if err := uc.amapSourceRepo.UpdateRuntimeState(ctx, source.ID, &finishedAt, &finishedAt, probeSummary, ""); err != nil {
			return job, fmt.Errorf("记录高德账单同步状态失败: %w", err)
		}
	} else {
		source.LastError = job.ErrorMessage
		_ = uc.amapSourceRepo.UpdateRuntimeState(ctx, source.ID, nil, nil, "", job.ErrorMessage)
	}
	return job, syncErr
}

func (uc *CloudBillingUseCase) ensureAmapSourceCookieUsable(source *AmapBillingSource) error {
	if source == nil || strings.TrimSpace(source.EncryptedSessionCookie) == "" {
		return fmt.Errorf("高德授权 Cookie 未配置")
	}
	if source.CookieExpiresAt != nil && !source.CookieExpiresAt.IsZero() && !source.CookieExpiresAt.After(uc.now()) {
		return fmt.Errorf("高德授权 Cookie 已到预计失效时间，请更新后再同步")
	}
	return nil
}

func (uc *CloudBillingUseCase) ensureAmapBillingCollectorReady() error {
	if err := uc.ensureAmapBillingSourceReady(); err != nil {
		return err
	}
	if uc.amapReader == nil {
		return fmt.Errorf("高德账单读取器未初始化")
	}
	return nil
}

func (uc *CloudBillingUseCase) ensureAmapServiceUsageReady() error {
	if err := uc.ensureAmapBillingCollectorReady(); err != nil {
		return err
	}
	if uc.amapUsageRepo == nil {
		return fmt.Errorf("高德服务用量仓储未初始化")
	}
	return nil
}

func (uc *CloudBillingUseCase) ensureAmapBillingSourceReady() error {
	if uc == nil || uc.amapSourceRepo == nil || uc.amapSecretSealer == nil || uc.amapVerifier == nil {
		return fmt.Errorf("高德费用数据源服务未初始化")
	}
	return nil
}

func normalizeAmapBillingSourceRequest(req AmapBillingSourceRequest) (name, authorizationReference, projectName, costCenter string, expiresAt *time.Time, err error) {
	name = strings.TrimSpace(req.Name)
	authorizationReference = strings.TrimSpace(req.AuthorizationReference)
	projectName = strings.TrimSpace(req.DefaultProjectName)
	costCenter = strings.TrimSpace(req.DefaultCostCenter)
	if name == "" {
		return "", "", "", "", nil, fmt.Errorf("请填写高德费用账户名称")
	}
	if len([]rune(name)) > 100 {
		return "", "", "", "", nil, fmt.Errorf("高德费用账户名称不能超过 100 个字符")
	}
	if authorizationReference == "" {
		return "", "", "", "", nil, fmt.Errorf("请填写高德授权/工单编号")
	}
	if len([]rune(authorizationReference)) > 255 || len([]rune(projectName)) > 255 || len([]rune(costCenter)) > 255 {
		return "", "", "", "", nil, fmt.Errorf("高德费用数据源字段长度超限")
	}
	expiresAt, err = parseAmapCookieExpiry(req.CookieExpiresAt)
	if err != nil {
		return "", "", "", "", nil, err
	}
	return name, authorizationReference, projectName, costCenter, expiresAt, nil
}

func sanitizeAmapBillingSourceError(err error) string {
	if err == nil {
		return ""
	}
	message := strings.TrimSpace(err.Error())
	if message == "" {
		message = "高德会话验证失败"
	}
	if len(message) > 1000 {
		return message[:1000]
	}
	return message
}

func sanitizeAmapBillingCollectorError(err error, sessionCookie string) string {
	message := sanitizeAmapBillingSourceError(err)
	if cookie := strings.TrimSpace(sessionCookie); cookie != "" {
		message = strings.ReplaceAll(message, cookie, "***")
	}
	// Never retain a response/request URL query string in source runtime state.
	message = cloudBillingURLQueryPattern.ReplaceAllStringFunc(message, func(rawURL string) string {
		return rawURL[:strings.IndexByte(rawURL, '?')+1] + "***"
	})
	return truncateAmapBillingText(message, 1000)
}

// Sync imports one or more months for selected accounts. A failed account/month
// produces a failed job and leaves its previously stored snapshot untouched;
// successful account/month pairs continue independently.
func (uc *CloudBillingUseCase) Sync(ctx context.Context, req CloudBillSyncRequest, trigger string) (*CloudBillSyncResult, error) {
	if uc == nil || uc.cloudRepo == nil || uc.billingRepo == nil {
		return nil, fmt.Errorf("云费用服务未初始化")
	}
	if trigger == "" {
		trigger = CloudBillSyncTriggerManual
	}
	months, err := cloudBillingSyncMonths(req.BillingMonth, req.BackfillMonths, uc.now())
	if err != nil {
		return nil, err
	}
	accounts, err := uc.resolveSyncAccounts(ctx, req.AccountIDs)
	if err != nil {
		return nil, err
	}
	if len(accounts) == 0 {
		return nil, fmt.Errorf("没有可同步的已启用阿里云或腾讯云账号")
	}

	result := &CloudBillSyncResult{Jobs: make([]*CloudBillSyncJob, 0, len(accounts)*len(months))}
	for _, account := range accounts {
		for _, month := range months {
			job, syncErr := uc.syncAccountMonth(ctx, account, month, trigger, req.LockLeaseTTL)
			if job != nil {
				result.Jobs = append(result.Jobs, job)
				switch job.Status {
				case CloudBillSyncStatusSuccess:
					result.SuccessCount++
				case CloudBillSyncStatusSkipped:
					result.SkippedCount++
				default:
					result.FailedCount++
				}
			}
			if syncErr != nil && job == nil {
				return nil, syncErr
			}
		}
	}
	return result, nil
}

func (uc *CloudBillingUseCase) SyncCurrentMonth(ctx context.Context) (*CloudBillSyncResult, error) {
	return uc.Sync(ctx, CloudBillSyncRequest{BackfillMonths: 1}, CloudBillSyncTriggerScheduledDaily)
}

func (uc *CloudBillingUseCase) GetOverview(ctx context.Context, query CloudBillQuery) (*CloudBillOverviewVO, error) {
	if uc == nil || uc.billingRepo == nil {
		return nil, fmt.Errorf("云费用服务未初始化")
	}
	month, err := normalizeCloudBillingMonth(query.BillingMonth, uc.now())
	if err != nil {
		return nil, err
	}
	query.BillingMonth = month
	current, err := uc.billingRepo.GetOverview(ctx, query)
	if err != nil {
		return nil, err
	}

	previousQuery := query
	previousQuery.BillingMonth = cloudBillingPreviousMonth(month)
	previous, err := uc.billingRepo.GetOverview(ctx, previousQuery)
	if err != nil {
		return nil, err
	}

	result := &CloudBillOverviewVO{
		BillingMonth:         month,
		Currency:             "CNY",
		TotalAmount:          current.TotalAmount,
		OriginalAmount:       current.OriginalAmount,
		DiscountAmount:       current.DiscountAmount,
		CashAmount:           current.CashAmount,
		PreviousAmount:       previous.TotalAmount,
		RecordCount:          current.RecordCount,
		AccountCount:         current.AccountCount,
		MatchedRecordCount:   current.MatchedRecordCount,
		MatchedAmount:        current.MatchedAmount,
		UnmatchedRecordCount: current.RecordCount - current.MatchedRecordCount,
		UnmatchedAmount:      current.TotalAmount - current.MatchedAmount,
	}
	if previous.TotalAmount != 0 {
		result.MonthOverMonth = (current.TotalAmount - previous.TotalAmount) / math.Abs(previous.TotalAmount) * 100
	}
	if current.LatestSyncedAt != nil {
		result.LatestSyncedAt = current.LatestSyncedAt.Format("2006-01-02 15:04:05")
	}
	return result, nil
}

func (uc *CloudBillingUseCase) ListRecords(ctx context.Context, query CloudBillQuery) ([]*CloudBillRecord, int64, error) {
	if uc == nil || uc.billingRepo == nil {
		return nil, 0, fmt.Errorf("云费用服务未初始化")
	}
	month, err := normalizeCloudBillingMonth(query.BillingMonth, uc.now())
	if err != nil {
		return nil, 0, err
	}
	query.BillingMonth = month
	records, total, err := uc.billingRepo.ListRecords(ctx, query)
	if err != nil {
		return nil, 0, err
	}
	uc.fillRecordNames(ctx, records)
	return records, total, nil
}

func (uc *CloudBillingUseCase) ListBreakdown(ctx context.Context, query CloudBillQuery, dimension string, limit int) ([]*CloudBillBreakdown, error) {
	if uc == nil || uc.billingRepo == nil {
		return nil, fmt.Errorf("云费用服务未初始化")
	}
	month, err := normalizeCloudBillingMonth(query.BillingMonth, uc.now())
	if err != nil {
		return nil, err
	}
	query.BillingMonth = month
	items, err := uc.billingRepo.ListBreakdown(ctx, query, dimension, limit)
	if err != nil {
		return nil, err
	}
	if dimension == "account" {
		accountNames := uc.cloudAccountNames(ctx)
		amapSourceNames := uc.amapBillingSourceNames(ctx)
		for _, item := range items {
			if name := amapSourceNames[item.Key]; name != "" {
				item.Name = name
			} else if name := accountNames[item.Key]; name != "" {
				item.Name = name
			}
		}
	}
	for _, item := range items {
		if strings.TrimSpace(item.Name) == "" {
			item.Name = "未标记"
		}
	}
	return items, nil
}

func (uc *CloudBillingUseCase) ListSyncJobs(ctx context.Context, query CloudBillSyncJobQuery) ([]*CloudBillSyncJob, int64, error) {
	if uc == nil || uc.billingRepo == nil {
		return nil, 0, fmt.Errorf("云费用服务未初始化")
	}
	if query.BillingMonth != "" {
		month, err := normalizeCloudBillingMonth(query.BillingMonth, uc.now())
		if err != nil {
			return nil, 0, err
		}
		query.BillingMonth = month
	}
	jobs, total, err := uc.billingRepo.ListSyncJobs(ctx, query)
	if err != nil {
		return nil, 0, err
	}
	accountNames := uc.cloudAccountNames(ctx)
	amapSourceNames := uc.amapBillingSourceNames(ctx)
	for _, job := range jobs {
		if strings.EqualFold(strings.TrimSpace(job.Provider), CloudBillingProviderAmap) && job.AmapBillingSourceID > 0 {
			job.AccountName = amapSourceNames[fmt.Sprintf("amap:%d", job.AmapBillingSourceID)]
			if job.AccountName == "" {
				job.AccountName = fmt.Sprintf("高德费用源 #%d", job.AmapBillingSourceID)
			}
		} else {
			job.AccountName = accountNames[fmt.Sprintf("%d", job.CloudAccountID)]
		}
	}
	return jobs, total, nil
}

func (uc *CloudBillingUseCase) resolveSyncAccounts(ctx context.Context, accountIDs []uint) ([]*CloudAccount, error) {
	if len(accountIDs) > 0 {
		accounts := make([]*CloudAccount, 0, len(accountIDs))
		seen := make(map[uint]struct{}, len(accountIDs))
		for _, id := range accountIDs {
			if id == 0 {
				continue
			}
			if _, exists := seen[id]; exists {
				continue
			}
			seen[id] = struct{}{}
			account, err := uc.cloudRepo.GetByID(ctx, id)
			if err != nil {
				return nil, fmt.Errorf("云账号 %d 不存在", id)
			}
			if account.Status != 1 {
				return nil, fmt.Errorf("云账号 %s 已禁用", account.Name)
			}
			accounts = append(accounts, account)
		}
		return uc.filterSupportedAccounts(accounts), nil
	}

	accounts, err := uc.cloudRepo.GetAll(ctx)
	if err != nil {
		return nil, err
	}
	activeAccounts := make([]*CloudAccount, 0, len(accounts))
	for _, account := range accounts {
		if account != nil && account.Status == 1 {
			activeAccounts = append(activeAccounts, account)
		}
	}
	return uc.filterSupportedAccounts(activeAccounts), nil
}

func (uc *CloudBillingUseCase) filterSupportedAccounts(accounts []*CloudAccount) []*CloudAccount {
	filtered := make([]*CloudAccount, 0, len(accounts))
	for _, account := range accounts {
		if account == nil {
			continue
		}
		if _, ok := uc.providers[strings.ToLower(strings.TrimSpace(account.Provider))]; ok {
			filtered = append(filtered, account)
		}
	}
	return filtered
}

func (uc *CloudBillingUseCase) syncAccountMonth(ctx context.Context, account *CloudAccount, billingMonth, trigger string, lockLeaseTTL time.Duration) (*CloudBillSyncJob, error) {
	provider := uc.providers[strings.ToLower(strings.TrimSpace(account.Provider))]
	if provider == nil {
		return nil, fmt.Errorf("云账号 %s 暂不支持账单同步", account.Name)
	}

	startedAt := uc.now()
	job := &CloudBillSyncJob{
		CloudAccountID: account.ID,
		Provider:       account.Provider,
		BillingMonth:   billingMonth,
		TriggerType:    trigger,
		Status:         CloudBillSyncStatusRunning,
		StartedAt:      startedAt,
		AccountName:    account.Name,
	}
	if err := uc.billingRepo.CreateSyncJob(ctx, job); err != nil {
		return nil, fmt.Errorf("创建云费用同步任务失败: %w", err)
	}

	if uc.lockRepo != nil {
		leaseToken := newCloudBillingLeaseToken()
		if lockLeaseTTL <= 0 {
			lockLeaseTTL = cloudBillingSyncLockLeaseTTL
		}
		acquired, lockErr := uc.lockRepo.TryAcquire(ctx, account.ID, billingMonth, leaseToken, lockLeaseTTL)
		if lockErr != nil {
			finishedAt := uc.now()
			job.FinishedAt = &finishedAt
			job.Status = CloudBillSyncStatusFailed
			job.ErrorMessage = sanitizeCloudBillingError(lockErr.Error(), account)
			if updateErr := uc.billingRepo.UpdateSyncJob(ctx, job); updateErr != nil {
				return job, fmt.Errorf("更新云费用同步任务失败: %w", updateErr)
			}
			return job, lockErr
		}
		if !acquired {
			finishedAt := uc.now()
			job.FinishedAt = &finishedAt
			job.Status = CloudBillSyncStatusSkipped
			job.ErrorMessage = "同一云账号和账期正在同步，请稍后重试"
			if updateErr := uc.billingRepo.UpdateSyncJob(ctx, job); updateErr != nil {
				return job, fmt.Errorf("更新云费用同步任务失败: %w", updateErr)
			}
			return job, nil
		}
		defer func() {
			releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = uc.lockRepo.Release(releaseCtx, account.ID, billingMonth, leaseToken)
		}()
	}

	result, err := provider.Fetch(ctx, account, billingMonth)
	if err == nil && result == nil {
		err = fmt.Errorf("云厂商账单接口未返回数据")
	}
	if err == nil {
		syncedAt := uc.now()
		records := make([]*CloudBillRecord, 0, len(result.Records))
		for _, record := range result.Records {
			if record == nil {
				continue
			}
			record.CloudAccountID = account.ID
			record.Provider = strings.ToLower(strings.TrimSpace(account.Provider))
			record.BillingMonth = billingMonth
			record.Currency = normalizeCloudBillCurrency(record.Currency)
			record.SyncedAt = syncedAt
			if record.RecordKey == "" {
				record.RecordKey = cloudBillRecordKey(record)
			}
			uc.matchRecordHost(ctx, record, account)
			records = append(records, record)
		}
		err = uc.billingRepo.ReplaceRecords(ctx, account.ID, billingMonth, records)
		if err == nil {
			job.Status = CloudBillSyncStatusSuccess
			job.RecordCount = int64(len(records))
			job.RequestID = result.RequestID
		}
	}

	finishedAt := uc.now()
	job.FinishedAt = &finishedAt
	if err != nil {
		job.Status = CloudBillSyncStatusFailed
		job.ErrorMessage = sanitizeCloudBillingError(err.Error(), account)
	}
	if updateErr := uc.billingRepo.UpdateSyncJob(ctx, job); updateErr != nil {
		return job, fmt.Errorf("更新云费用同步任务失败: %w", updateErr)
	}
	return job, err
}

func (uc *CloudBillingUseCase) matchRecordHost(ctx context.Context, record *CloudBillRecord, account *CloudAccount) {
	if uc.hostRepo == nil || record == nil || account == nil || strings.TrimSpace(record.ResourceID) == "" {
		return
	}
	host, err := uc.hostRepo.GetByCloudInstanceID(ctx, record.ResourceID)
	if err != nil || host == nil || host.CloudAccountID != account.ID {
		return
	}
	id := host.ID
	record.HostID = &id
	record.HostName = host.Name
}

func (uc *CloudBillingUseCase) fillRecordNames(ctx context.Context, records []*CloudBillRecord) {
	accountNames := uc.cloudAccountNames(ctx)
	amapSourceNames := uc.amapBillingSourceNames(ctx)
	for _, record := range records {
		if record == nil {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(record.Provider), CloudBillingProviderAmap) && record.AmapBillingSourceID > 0 {
			record.AccountName = amapSourceNames[fmt.Sprintf("amap:%d", record.AmapBillingSourceID)]
			if record.AccountName == "" {
				record.AccountName = fmt.Sprintf("高德费用源 #%d", record.AmapBillingSourceID)
			}
		} else {
			record.AccountName = accountNames[fmt.Sprintf("%d", record.CloudAccountID)]
		}
		if record.HostID == nil || uc.hostRepo == nil {
			continue
		}
		host, err := uc.hostRepo.GetByID(ctx, *record.HostID)
		if err == nil && host != nil {
			record.HostName = host.Name
		}
	}
}

func (uc *CloudBillingUseCase) amapBillingSourceNames(ctx context.Context) map[string]string {
	result := make(map[string]string)
	if uc == nil || uc.amapSourceRepo == nil {
		return result
	}
	sources, err := uc.amapSourceRepo.List(ctx)
	if err != nil {
		return result
	}
	for _, source := range sources {
		if source != nil && source.ID > 0 {
			result[fmt.Sprintf("amap:%d", source.ID)] = source.Name
		}
	}
	return result
}

func (uc *CloudBillingUseCase) cloudAccountNames(ctx context.Context) map[string]string {
	result := make(map[string]string)
	if uc.cloudRepo == nil {
		return result
	}
	accounts, err := uc.cloudRepo.GetAll(ctx)
	if err != nil {
		return result
	}
	for _, account := range accounts {
		if account != nil {
			result[fmt.Sprintf("%d", account.ID)] = account.Name
		}
	}
	return result
}

func normalizeCloudBillingMonth(value string, now time.Time) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return now.Format("2006-01"), nil
	}
	parsed, err := time.Parse("2006-01", value)
	if err != nil || parsed.Format("2006-01") != value {
		return "", fmt.Errorf("账期格式应为 YYYY-MM")
	}
	// A billing cycle has month granularity. YYYY-MM is normalized above, so
	// compare calendar keys instead of instants; this remains correct across
	// time zones such as Asia/Shanghai where time.Parse defaults to UTC.
	if value > now.Format("2006-01") {
		return "", fmt.Errorf("账期不能晚于当前月份")
	}
	return value, nil
}

func cloudBillingSyncMonths(billingMonth string, backfillMonths int, now time.Time) ([]string, error) {
	month, err := normalizeCloudBillingMonth(billingMonth, now)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(billingMonth) != "" {
		return []string{month}, nil
	}
	if backfillMonths <= 0 {
		backfillMonths = 1
	}
	if backfillMonths > 18 {
		return nil, fmt.Errorf("最多回溯 18 个账期")
	}
	parsed, _ := time.Parse("2006-01", month)
	months := make([]string, 0, backfillMonths)
	for offset := 0; offset < backfillMonths; offset++ {
		months = append(months, parsed.AddDate(0, -offset, 0).Format("2006-01"))
	}
	return months, nil
}

func cloudBillingPreviousMonth(month string) string {
	parsed, err := time.Parse("2006-01", month)
	if err != nil {
		return ""
	}
	return parsed.AddDate(0, -1, 0).Format("2006-01")
}

func sanitizeCloudBillingError(message string, account *CloudAccount) string {
	message = strings.TrimSpace(message)
	if account != nil {
		if accessKey := strings.TrimSpace(account.AccessKey); accessKey != "" {
			message = strings.ReplaceAll(message, accessKey, "***")
		}
		if secretKey := strings.TrimSpace(account.SecretKey); secretKey != "" {
			message = strings.ReplaceAll(message, secretKey, "***")
		}
	}
	// SDK transport errors can include a fully signed request URL. Retain the
	// endpoint for diagnostics but never store or display any query parameters.
	message = cloudBillingURLQueryPattern.ReplaceAllStringFunc(message, func(rawURL string) string {
		return rawURL[:strings.IndexByte(rawURL, '?')+1] + "***"
	})
	if len(message) > 1000 {
		return message[:1000]
	}
	return message
}

func newCloudBillingLeaseToken() string {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err == nil {
		return hex.EncodeToString(bytes)
	}
	// The fallback is only used when the operating system random source is
	// unavailable. It is a lease ownership marker, never a credential.
	return fmt.Sprintf("billing-%d", time.Now().UnixNano())
}
