// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
// THE SOFTWARE.

package asset

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"gorm.io/gorm"
)

const (
	aliyunBillOSSMaxImportObjects = 64
	aliyunBillOSSMaxZipEntries    = 64
	// Bound one selected object's complete read/parse/stage/apply flow below
	// the account-month lock lease. The lock is renewed before every object, so
	// a large selected batch remains protected without allowing one stalled
	// object to outlive its lease.
	aliyunBillOSSObjectImportTimeout = 15 * time.Minute
	// Parsing currently validates and stages a file in memory before writing it,
	// so keep limits below a value that could turn a user-selected ZIP into a
	// memory or database pressure event. Larger exports should be partitioned by
	// the billing subscription before import.
	aliyunBillOSSMaxUncompressedBytes  = 64 << 20
	aliyunBillOSSMaxRows               = 50000
	aliyunBillOSSMaxCSVRecordBytes     = 2 << 20
	aliyunBillOSSMaxSourceErrorSummary = 1000
)

// CreateAliyunBillOSSSource stores only source routing metadata. It does not
// create a bucket, grant RAM roles, create a bill subscription, or make any
// request to Alibaba Cloud.
func (uc *CloudBillingUseCase) CreateAliyunBillOSSSource(ctx context.Context, req AliyunBillOSSSourceRequest) (*AliyunBillOSSSource, error) {
	if uc == nil || uc.ossSourceRepo == nil {
		return nil, errors.New("阿里云 OSS 账单来源服务未初始化")
	}
	source, err := uc.newAliyunBillOSSSource(ctx, req)
	if err != nil {
		return nil, err
	}
	if err := uc.ossSourceRepo.Create(ctx, source); err != nil {
		return nil, fmt.Errorf("保存阿里云 OSS 账单来源失败: %w", err)
	}
	uc.fillAliyunBillOSSSourceAccountNames(ctx, []*AliyunBillOSSSource{source})
	return source, nil
}

func (uc *CloudBillingUseCase) UpdateAliyunBillOSSSource(ctx context.Context, id uint, req AliyunBillOSSSourceRequest) (*AliyunBillOSSSource, error) {
	if uc == nil || uc.ossSourceRepo == nil {
		return nil, errors.New("阿里云 OSS 账单来源服务未初始化")
	}
	if id == 0 {
		return nil, errors.New("阿里云 OSS 账单来源 ID 不能为空")
	}
	existing, err := uc.ossSourceRepo.GetByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("阿里云 OSS 账单来源不存在")
	}
	updated, err := uc.newAliyunBillOSSSource(ctx, req)
	if err != nil {
		return nil, err
	}
	existing.Name = updated.Name
	existing.ReaderCloudAccountID = updated.ReaderCloudAccountID
	existing.TargetCloudAccountID = updated.TargetCloudAccountID
	existing.ExpectedAccountUID = updated.ExpectedAccountUID
	existing.Bucket = updated.Bucket
	existing.Endpoint = updated.Endpoint
	existing.PathPrefix = updated.PathPrefix
	existing.FileFormat = updated.FileFormat
	existing.Enabled = updated.Enabled
	if err := uc.ossSourceRepo.Update(ctx, existing); err != nil {
		return nil, fmt.Errorf("更新阿里云 OSS 账单来源失败: %w", err)
	}
	uc.fillAliyunBillOSSSourceAccountNames(ctx, []*AliyunBillOSSSource{existing})
	return existing, nil
}

func (uc *CloudBillingUseCase) DeleteAliyunBillOSSSource(ctx context.Context, id uint) error {
	if uc == nil || uc.ossSourceRepo == nil {
		return errors.New("阿里云 OSS 账单来源服务未初始化")
	}
	if id == 0 {
		return errors.New("阿里云 OSS 账单来源 ID 不能为空")
	}
	if err := uc.ossSourceRepo.Delete(ctx, id); err != nil {
		return fmt.Errorf("删除阿里云 OSS 账单来源失败: %w", err)
	}
	return nil
}

func (uc *CloudBillingUseCase) ListAliyunBillOSSSources(ctx context.Context) ([]*AliyunBillOSSSource, error) {
	if uc == nil || uc.ossSourceRepo == nil {
		return nil, errors.New("阿里云 OSS 账单来源服务未初始化")
	}
	sources, err := uc.ossSourceRepo.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("查询阿里云 OSS 账单来源失败: %w", err)
	}
	uc.fillAliyunBillOSSSourceAccountNames(ctx, sources)
	return sources, nil
}

// ScanAliyunBillOSSObjects is deliberately a bounded, month-specific scan; it
// is not a generic object-storage listing endpoint. The source's configured
// prefix is the only scope a caller can inspect.
func (uc *CloudBillingUseCase) ScanAliyunBillOSSObjects(ctx context.Context, sourceID uint, billingMonth string) ([]AliyunBillOSSObject, error) {
	if uc == nil || uc.ossSourceRepo == nil || uc.ossReader == nil {
		return nil, errors.New("阿里云 OSS 账单来源服务未初始化")
	}
	month, err := normalizeCloudBillingMonth(billingMonth, uc.now())
	if err != nil {
		return nil, err
	}
	source, readerAccount, _, err := uc.resolveAliyunBillOSSSource(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	objects, err := uc.ossReader.List(ctx, readerAccount, source, month)
	now := uc.now().UTC()
	if err != nil {
		lastError := sanitizeCloudBillingError(err.Error(), readerAccount)
		_ = uc.ossSourceRepo.UpdateRuntimeState(context.Background(), source.ID, &now, nil, lastError)
		return nil, fmt.Errorf("扫描阿里云 OSS 账单文件失败: %s", lastError)
	}
	if updateErr := uc.ossSourceRepo.UpdateRuntimeState(ctx, source.ID, &now, nil, ""); updateErr != nil {
		return nil, fmt.Errorf("更新 OSS 来源扫描状态失败: %w", updateErr)
	}
	return objects, nil
}

// ImportAliyunBillOSSDetails imports explicitly selected file objects from a
// previously configured source. It never accepts an arbitrary URL or bucket
// path from the request and never alters bill amounts, record membership, or
// account configuration.
func (uc *CloudBillingUseCase) ImportAliyunBillOSSDetails(ctx context.Context, req AliyunBillOSSImportRequest) (*AliyunBillOSSImportResult, error) {
	if uc == nil || uc.ossSourceRepo == nil || uc.ossReader == nil || uc.detailStageRepo == nil || uc.billingRepo == nil {
		return nil, errors.New("阿里云 OSS 账单导入服务未初始化")
	}
	if req.SourceID == 0 {
		return nil, errors.New("请选择阿里云 OSS 账单来源")
	}
	month, err := normalizeCloudBillingMonth(req.BillingMonth, uc.now())
	if err != nil {
		return nil, err
	}
	objectKeys, err := normalizeAliyunBillOSSImportObjectKeys(req.ObjectKeys)
	if err != nil {
		return nil, err
	}
	source, readerAccount, targetAccount, err := uc.resolveAliyunBillOSSSource(ctx, req.SourceID)
	if err != nil {
		return nil, err
	}
	// Use the same account/month lease as regular summary synchronization. A
	// detail import updates only non-financial fields, but without this lease a
	// concurrent ReplaceRecords call could replace the snapshot between matching
	// and writing those fields.
	var renewLease func() error
	if uc.lockRepo != nil {
		leaseToken := newCloudBillingLeaseToken()
		acquired, lockErr := uc.lockRepo.TryAcquire(ctx, targetAccount.ID, month, leaseToken, cloudBillingSyncLockLeaseTTL)
		if lockErr != nil {
			return nil, fmt.Errorf("获取云费用同步锁失败: %s", sanitizeCloudBillingError(lockErr.Error(), readerAccount))
		}
		if !acquired {
			return nil, errors.New("同一云账号和账期正在同步或导入详单，请稍后重试")
		}
		defer func() {
			releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = uc.lockRepo.Release(releaseCtx, targetAccount.ID, month, leaseToken)
		}()
		// The import may process several selected files. Refresh the same token
		// before each file so a slow batch cannot silently outlive the lease and
		// race a normal summary sync for this account/month.
		renewLease = func() error {
			renewed, renewErr := uc.lockRepo.TryAcquire(ctx, targetAccount.ID, month, leaseToken, cloudBillingSyncLockLeaseTTL)
			if renewErr != nil {
				return fmt.Errorf("续租云费用同步锁失败: %s", sanitizeCloudBillingError(renewErr.Error(), readerAccount))
			}
			if !renewed {
				return errors.New("云费用同步锁已失效，请重新导入")
			}
			return nil
		}
	}
	available, err := uc.ScanAliyunBillOSSObjects(ctx, source.ID, month)
	if err != nil {
		return nil, err
	}
	availableByKey := make(map[string]AliyunBillOSSObject, len(available))
	for _, object := range available {
		availableByKey[object.Key] = object
	}
	objects := make([]AliyunBillOSSObject, 0, len(objectKeys))
	for _, key := range objectKeys {
		object, exists := availableByKey[key]
		if !exists {
			return nil, fmt.Errorf("选择的 OSS 账单文件不在本账期扫描结果中")
		}
		objects = append(objects, object)
	}

	result := &AliyunBillOSSImportResult{Imports: make([]*AliyunBillOSSImport, 0, len(objects))}
	for _, object := range objects {
		if renewLease != nil {
			if err := renewLease(); err != nil {
				return nil, err
			}
		}
		objectCtx, cancelObject := context.WithTimeout(ctx, aliyunBillOSSObjectImportTimeout)
		item, outcome := uc.importAliyunBillOSSObject(objectCtx, source, readerAccount, targetAccount, month, object)
		cancelObject()
		if item != nil {
			result.Imports = append(result.Imports, item)
		}
		switch outcome {
		case AliyunBillOSSImportStatusSuccess:
			result.SuccessCount++
		case AliyunBillOSSImportStatusSkipped:
			result.SkippedCount++
		default:
			result.FailedCount++
		}
	}
	return result, nil
}

func (uc *CloudBillingUseCase) ListAliyunBillOSSImports(ctx context.Context, query AliyunBillOSSImportQuery) ([]*AliyunBillOSSImport, int64, error) {
	if uc == nil || uc.ossSourceRepo == nil {
		return nil, 0, errors.New("阿里云 OSS 账单来源服务未初始化")
	}
	if value := strings.TrimSpace(query.BillingMonth); value != "" {
		month, err := normalizeCloudBillingMonth(value, uc.now())
		if err != nil {
			return nil, 0, err
		}
		query.BillingMonth = month
	}
	items, total, err := uc.ossSourceRepo.ListImports(ctx, query)
	if err != nil {
		return nil, 0, fmt.Errorf("查询阿里云 OSS 账单导入记录失败: %w", err)
	}
	return items, total, nil
}

func (uc *CloudBillingUseCase) newAliyunBillOSSSource(ctx context.Context, req AliyunBillOSSSourceRequest) (*AliyunBillOSSSource, error) {
	if uc == nil || uc.cloudRepo == nil {
		return nil, errors.New("云账号服务未初始化")
	}
	if req.ReaderCloudAccountID == 0 || req.TargetCloudAccountID == 0 {
		return nil, errors.New("读取账号和目标云账号不能为空")
	}
	reader, err := uc.cloudRepo.GetByID(ctx, req.ReaderCloudAccountID)
	if err != nil || reader == nil || !strings.EqualFold(strings.TrimSpace(reader.Provider), CloudBillingProviderAliyun) || reader.Status != 1 {
		return nil, errors.New("OSS 读取账号必须是已启用的阿里云账号")
	}
	target, err := uc.cloudRepo.GetByID(ctx, req.TargetCloudAccountID)
	if err != nil || target == nil || !strings.EqualFold(strings.TrimSpace(target.Provider), CloudBillingProviderAliyun) || target.Status != 1 {
		return nil, errors.New("OSS 目标账号必须是已启用的阿里云账号")
	}
	expectedUID := strings.TrimSpace(req.ExpectedAccountUID)
	if !validAliyunBillOSSAccountUID(expectedUID) {
		return nil, errors.New("阿里云账号 UID 必须是 1 至 64 位数字")
	}
	bucket := strings.TrimSpace(req.Bucket)
	if !validAliyunBillOSSBucket(bucket) {
		return nil, errors.New("阿里云 OSS Bucket 名称无效")
	}
	fileFormat := strings.TrimSpace(req.FileFormat)
	if fileFormat != AliyunBillOSSFormatV2ConsumeDetail && fileFormat != AliyunBillOSSFormatLegacyInstanceDetail {
		return nil, errors.New("账单文件格式仅支持新版消费明细或旧版实例明细")
	}
	source := &AliyunBillOSSSource{
		Name:                 strings.TrimSpace(req.Name),
		ReaderCloudAccountID: req.ReaderCloudAccountID,
		TargetCloudAccountID: req.TargetCloudAccountID,
		ExpectedAccountUID:   expectedUID,
		Bucket:               bucket,
		Endpoint:             strings.TrimSpace(req.Endpoint),
		PathPrefix:           strings.TrimSpace(req.PathPrefix),
		FileFormat:           fileFormat,
		Enabled:              true,
	}
	if source.Name == "" {
		source.Name = target.Name + " · 阿里云账单详单"
	}
	if len([]rune(source.Name)) > 100 {
		return nil, errors.New("阿里云 OSS 账单来源名称不能超过 100 个字符")
	}
	if req.Enabled != nil {
		source.Enabled = *req.Enabled
	}
	endpoint, err := normalizeAliyunBillOSSEndpoint(source)
	if err != nil {
		return nil, err
	}
	prefix, err := normalizeAliyunBillOSSPrefix(source.PathPrefix)
	if err != nil {
		return nil, err
	}
	source.Endpoint = endpoint
	source.PathPrefix = prefix
	return source, nil
}

func (uc *CloudBillingUseCase) resolveAliyunBillOSSSource(ctx context.Context, sourceID uint) (*AliyunBillOSSSource, *CloudAccount, *CloudAccount, error) {
	if sourceID == 0 {
		return nil, nil, nil, errors.New("阿里云 OSS 账单来源 ID 不能为空")
	}
	source, err := uc.ossSourceRepo.GetByID(ctx, sourceID)
	if err != nil {
		return nil, nil, nil, errors.New("阿里云 OSS 账单来源不存在")
	}
	if !source.Enabled {
		return nil, nil, nil, errors.New("阿里云 OSS 账单来源已停用")
	}
	readerAccount, err := uc.cloudRepo.GetByID(ctx, source.ReaderCloudAccountID)
	if err != nil || readerAccount == nil || !strings.EqualFold(readerAccount.Provider, CloudBillingProviderAliyun) || readerAccount.Status != 1 {
		return nil, nil, nil, errors.New("阿里云 OSS 读取账号不可用")
	}
	targetAccount, err := uc.cloudRepo.GetByID(ctx, source.TargetCloudAccountID)
	if err != nil || targetAccount == nil || !strings.EqualFold(targetAccount.Provider, CloudBillingProviderAliyun) || targetAccount.Status != 1 {
		return nil, nil, nil, errors.New("阿里云 OSS 目标账号不可用")
	}
	return source, readerAccount, targetAccount, nil
}

func (uc *CloudBillingUseCase) fillAliyunBillOSSSourceAccountNames(ctx context.Context, sources []*AliyunBillOSSSource) {
	if uc == nil || uc.cloudRepo == nil || len(sources) == 0 {
		return
	}
	accounts, err := uc.cloudRepo.GetAll(ctx)
	if err != nil {
		return
	}
	names := make(map[uint]string, len(accounts))
	for _, account := range accounts {
		if account != nil {
			names[account.ID] = account.Name
		}
	}
	for _, source := range sources {
		if source == nil {
			continue
		}
		source.ReaderAccountName = names[source.ReaderCloudAccountID]
		source.TargetAccountName = names[source.TargetCloudAccountID]
	}
}

func (uc *CloudBillingUseCase) importAliyunBillOSSObject(
	ctx context.Context,
	source *AliyunBillOSSSource,
	readerAccount, targetAccount *CloudAccount,
	billingMonth string,
	object AliyunBillOSSObject,
) (*AliyunBillOSSImport, string) {
	content, err := uc.ossReader.Read(ctx, readerAccount, source, object)
	if err != nil {
		return uc.recordAliyunBillOSSReadFailure(ctx, source, targetAccount, billingMonth, object, readerAccount, err), AliyunBillOSSImportStatusFailed
	}
	contentSHA := sha256.Sum256(content)
	contentSHA256 := hex.EncodeToString(contentSHA[:])
	contentKey := aliyunBillOSSContentKey(source.ID, targetAccount.ID, billingMonth, object, contentSHA256)
	if previous, findErr := uc.ossSourceRepo.GetLatestImportByContentKey(ctx, contentKey); findErr == nil && previous != nil {
		if !aliyunBillOSSImportShouldRetry(previous) {
			return previous, AliyunBillOSSImportStatusSkipped
		}
	} else if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
		return &AliyunBillOSSImport{ObjectKey: object.Key, Status: AliyunBillOSSImportStatusFailed, ErrorMessage: "查询 OSS 文件导入记录失败"}, AliyunBillOSSImportStatusFailed
	}

	now := uc.now().UTC()
	item := &AliyunBillOSSImport{
		SourceID:        source.ID,
		CloudAccountID:  targetAccount.ID,
		BillingMonth:    billingMonth,
		ContentKey:      contentKey,
		ImportKey:       aliyunBillOSSImportAttemptKey(contentKey, now),
		ObjectKey:       object.Key,
		ObjectETag:      object.ETag,
		ObjectVersionID: object.VersionID,
		ContentSHA256:   contentSHA256,
		FileFormat:      source.FileFormat,
		Status:          AliyunBillOSSImportStatusRunning,
		StartedAt:       now,
	}
	if err := uc.ossSourceRepo.CreateImport(ctx, item); err != nil {
		return &AliyunBillOSSImport{ObjectKey: object.Key, Status: AliyunBillOSSImportStatusFailed, ErrorMessage: "创建 OSS 文件导入记录失败"}, AliyunBillOSSImportStatusFailed
	}
	finish := func(status, message string) (*AliyunBillOSSImport, string) {
		finishedAt := uc.now().UTC()
		item.Status = status
		item.FinishedAt = &finishedAt
		item.ErrorMessage = truncateAliyunBillOSSError(message)
		if err := uc.ossSourceRepo.UpdateImport(ctx, item); err != nil {
			item.Status = AliyunBillOSSImportStatusFailed
			item.ErrorMessage = "更新 OSS 文件导入记录失败"
			return item, AliyunBillOSSImportStatusFailed
		}
		if status == AliyunBillOSSImportStatusSuccess || status == AliyunBillOSSImportStatusSkipped {
			_ = uc.ossSourceRepo.UpdateRuntimeState(context.Background(), source.ID, nil, &finishedAt, "")
		} else {
			_ = uc.ossSourceRepo.UpdateRuntimeState(context.Background(), source.ID, nil, nil, item.ErrorMessage)
		}
		return item, status
	}

	parsed, fileCount, lineCount, err := parseAliyunBillOSSContent(content, source.FileFormat, contentSHA256)
	item.FileCount = fileCount
	item.LineCount = lineCount
	if err != nil {
		return finish(AliyunBillOSSImportStatusFailed, fmt.Sprintf("解析 OSS 账单文件失败: %v", err))
	}
	if len(parsed) == 0 {
		return finish(AliyunBillOSSImportStatusSkipped, "OSS 账单文件没有可解析的数据行")
	}

	validated := make([]*AliyunBillDetailStage, 0, len(parsed))
	importID := item.ID
	for _, detail := range parsed {
		if detail == nil {
			item.RejectedCount++
			continue
		}
		item.ParsedCount++
		if detail.BillingMonth != billingMonth {
			item.RejectedCount++
			continue
		}
		if strings.TrimSpace(detail.SourceAccountUID) != source.ExpectedAccountUID {
			// Shared finance files are common. Never retain or associate a line
			// from a different account in this target account's detail staging.
			item.RejectedCount++
			continue
		}
		if detail.Stage == nil {
			item.RejectedCount++
			continue
		}
		if strings.TrimSpace(detail.Stage.ResourceID) == "" || strings.TrimSpace(detail.Stage.ProductCode) == "" {
			// A header alone is not enough. Every accepted OSS row must carry the
			// resource/product pair that makes the later enrichment resource-level.
			item.RejectedCount++
			continue
		}
		detail.Stage.CloudAccountID = targetAccount.ID
		detail.Stage.OSSImportID = &importID
		detail.Stage.SourceObjectKey = object.Key
		detail.Stage.SourceObjectETag = object.ETag
		detail.Stage.SourceLineKey = aliyunBillOSSScopedLineKey(source.ID, object.Key, detail.Stage.SourceLineKey)
		detail.Stage.ObservedAt = uc.now().UTC()
		staged, stageErr := uc.detailStageRepo.StageAndValidate(ctx, detail.Stage)
		if stageErr != nil {
			return finish(AliyunBillOSSImportStatusFailed, fmt.Sprintf("暂存 OSS 账单详单失败: %v", stageErr))
		}
		item.StagedCount++
		if staged.ValidationStatus != AliyunBillDetailStageStatusValidated {
			item.RejectedCount++
			continue
		}
		item.ValidatedCount++
		validated = append(validated, staged)
	}
	if item.ValidatedCount == 0 {
		return finish(AliyunBillOSSImportStatusSkipped, "OSS 账单文件没有可安全关联的目标账号资源行")
	}
	details := make([]AliyunBillOSSDetailTimingEnrichment, 0, len(validated))
	for _, detail := range validated {
		details = append(details, aliyunBillOSSDetailTimingEnrichment(detail))
	}
	applyResult, err := uc.billingRepo.ApplyAliyunOSSDetailTimingEnrichments(ctx, targetAccount.ID, billingMonth, details)
	if err != nil {
		return finish(AliyunBillOSSImportStatusFailed, fmt.Sprintf("写入 OSS 账单时间字段失败: %v", sanitizeCloudBillingError(err.Error(), readerAccount)))
	}
	item.MatchedCount = applyResult.MatchedCount
	item.AppliedCount = applyResult.AppliedCount
	item.AlreadyPresentCount = applyResult.AlreadyPresentCount
	item.UnmatchedCount = applyResult.UnmatchedCount
	item.AmbiguousCount = applyResult.AmbiguousCount
	if item.AppliedCount == 0 && item.AlreadyPresentCount == 0 {
		return finish(AliyunBillOSSImportStatusSkipped, "OSS 账单详单已校验，但没有可唯一关联且可补全的资源账单")
	}
	return finish(AliyunBillOSSImportStatusSuccess, "")
}

func (uc *CloudBillingUseCase) recordAliyunBillOSSReadFailure(ctx context.Context, source *AliyunBillOSSSource, targetAccount *CloudAccount, billingMonth string, object AliyunBillOSSObject, readerAccount *CloudAccount, readErr error) *AliyunBillOSSImport {
	now := uc.now().UTC()
	item := &AliyunBillOSSImport{
		SourceID:        source.ID,
		CloudAccountID:  targetAccount.ID,
		BillingMonth:    billingMonth,
		ContentKey:      aliyunBillOSSContentKey(source.ID, targetAccount.ID, billingMonth, object, "unreadable"),
		ImportKey:       aliyunBillOSSImportAttemptKey(aliyunBillOSSContentKey(source.ID, targetAccount.ID, billingMonth, object, "unreadable"), now),
		ObjectKey:       object.Key,
		ObjectETag:      object.ETag,
		ObjectVersionID: object.VersionID,
		FileFormat:      source.FileFormat,
		Status:          AliyunBillOSSImportStatusFailed,
		StartedAt:       now,
		FinishedAt:      &now,
		ErrorMessage:    truncateAliyunBillOSSError(sanitizeCloudBillingError(readErr.Error(), readerAccount)),
	}
	if err := uc.ossSourceRepo.CreateImport(ctx, item); err != nil {
		return &AliyunBillOSSImport{ObjectKey: object.Key, Status: AliyunBillOSSImportStatusFailed, ErrorMessage: "读取 OSS 账单文件失败"}
	}
	_ = uc.ossSourceRepo.UpdateRuntimeState(context.Background(), source.ID, nil, nil, item.ErrorMessage)
	return item
}

func aliyunBillOSSDetailTimingEnrichment(detail *AliyunBillDetailStage) AliyunBillOSSDetailTimingEnrichment {
	if detail == nil {
		return AliyunBillOSSDetailTimingEnrichment{}
	}
	return AliyunBillOSSDetailTimingEnrichment{
		SourceLineKey:     detail.SourceLineKey,
		ProviderRecordID:  detail.ProviderRecordID,
		SubOrderID:        detail.SubOrderID,
		ResourceID:        detail.ResourceID,
		ProductCode:       detail.ProductCode,
		ProductType:       detail.ProductType,
		BillingItem:       detail.BillingItem,
		BillingItemCode:   detail.BillingItemCode,
		PaymentMode:       detail.PaymentMode,
		PaymentTime:       detail.PaymentTime,
		UsageStartTime:    detail.UsageStartTime,
		UsageEndTime:      detail.UsageEndTime,
		ServicePeriod:     detail.ServicePeriod,
		ServicePeriodUnit: detail.ServicePeriodUnit,
	}
}

func normalizeAliyunBillOSSImportObjectKeys(values []string) ([]string, error) {
	if len(values) == 0 {
		return nil, errors.New("请选择至少一个已扫描的 OSS 账单文件")
	}
	if len(values) > aliyunBillOSSMaxImportObjects {
		return nil, fmt.Errorf("单次最多导入 %d 个 OSS 账单文件", aliyunBillOSSMaxImportObjects)
	}
	unique := make(map[string]struct{}, len(values))
	keys := make([]string, 0, len(values))
	for _, raw := range values {
		key := strings.Trim(strings.TrimSpace(raw), "/")
		if key == "" || strings.Contains(key, "..") || strings.Contains(key, "\\") {
			return nil, errors.New("OSS 账单文件名无效")
		}
		if _, exists := unique[key]; exists {
			continue
		}
		unique[key] = struct{}{}
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return nil, errors.New("请选择至少一个已扫描的 OSS 账单文件")
	}
	return keys, nil
}

func validAliyunBillOSSAccountUID(value string) bool {
	if len(value) == 0 || len(value) > 64 {
		return false
	}
	for _, character := range value {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}

func validAliyunBillOSSBucket(value string) bool {
	if len(value) < 3 || len(value) > 63 {
		return false
	}
	for _, character := range value {
		if (character >= 'a' && character <= 'z') || (character >= '0' && character <= '9') || character == '-' {
			continue
		}
		return false
	}
	return value[0] != '-' && value[len(value)-1] != '-'
}

func aliyunBillOSSContentKey(sourceID, cloudAccountID uint, billingMonth string, object AliyunBillOSSObject, contentSHA256 string) string {
	parts := []string{
		fmt.Sprintf("%d", sourceID),
		fmt.Sprintf("%d", cloudAccountID),
		strings.TrimSpace(billingMonth),
		strings.TrimSpace(object.Key),
		strings.TrimSpace(object.ETag),
		strings.TrimSpace(object.VersionID),
		strings.TrimSpace(contentSHA256),
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(sum[:])
}

func aliyunBillOSSImportAttemptKey(contentKey string, startedAt time.Time) string {
	parts := []string{
		strings.TrimSpace(contentKey),
		startedAt.UTC().Format(time.RFC3339Nano),
		newCloudBillingLeaseToken(),
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(sum[:])
}

// aliyunBillOSSImportShouldRetry keeps a clean, successful import idempotent
// but permits explicit retry after a parse/read failure, an unmatched snapshot,
// or an ambiguity that a later ordinary sync may resolve.
func aliyunBillOSSImportShouldRetry(item *AliyunBillOSSImport) bool {
	if item == nil || item.Status != AliyunBillOSSImportStatusSuccess {
		return true
	}
	return item.UnmatchedCount > 0 || item.AmbiguousCount > 0
}

func truncateAliyunBillOSSError(message string) string {
	message = strings.TrimSpace(message)
	if len([]rune(message)) <= aliyunBillOSSMaxSourceErrorSummary {
		return message
	}
	return string([]rune(message)[:aliyunBillOSSMaxSourceErrorSummary])
}

type aliyunBillOSSParsedLine struct {
	BillingMonth     string
	SourceAccountUID string
	Stage            *AliyunBillDetailStage
}

func parseAliyunBillOSSContent(content []byte, fileFormat, contentSHA256 string) ([]*aliyunBillOSSParsedLine, int, int, error) {
	if len(content) == 0 {
		return nil, 0, 0, errors.New("文件为空")
	}
	if len(content) > aliyunBillOSSMaxObjectBytes {
		return nil, 0, 0, fmt.Errorf("文件超过 %d MiB 安全上限", aliyunBillOSSMaxObjectBytes>>20)
	}
	if isAliyunBillOSSZip(content) {
		return parseAliyunBillOSSZip(content, fileFormat, contentSHA256)
	}
	lines, lineCount, err := parseAliyunBillOSSCSV(content, fileFormat, contentSHA256, "")
	return lines, 1, lineCount, err
}

func parseAliyunBillOSSZip(content []byte, fileFormat, contentSHA256 string) ([]*aliyunBillOSSParsedLine, int, int, error) {
	reader, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		return nil, 0, 0, err
	}
	if len(reader.File) == 0 || len(reader.File) > aliyunBillOSSMaxZipEntries {
		return nil, 0, 0, fmt.Errorf("ZIP 内 CSV 文件数必须在 1 到 %d 之间", aliyunBillOSSMaxZipEntries)
	}
	allLines := make([]*aliyunBillOSSParsedLine, 0)
	fileCount := 0
	lineCount := 0
	var uncompressed uint64
	for _, entry := range reader.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		if !strings.HasSuffix(strings.ToLower(strings.TrimSpace(entry.Name)), ".csv") {
			return nil, 0, 0, errors.New("ZIP 中包含非 CSV 文件")
		}
		uncompressed += entry.UncompressedSize64
		if uncompressed > aliyunBillOSSMaxUncompressedBytes {
			return nil, 0, 0, fmt.Errorf("ZIP 解压后内容超过 %d MiB 安全上限", aliyunBillOSSMaxUncompressedBytes>>20)
		}
		input, err := entry.Open()
		if err != nil {
			return nil, 0, 0, err
		}
		data, readErr := io.ReadAll(io.LimitReader(input, aliyunBillOSSMaxUncompressedBytes+1))
		closeErr := input.Close()
		if readErr != nil {
			return nil, 0, 0, readErr
		}
		if closeErr != nil {
			return nil, 0, 0, closeErr
		}
		if len(data) > aliyunBillOSSMaxUncompressedBytes {
			return nil, 0, 0, fmt.Errorf("ZIP 内 CSV 内容超过 %d MiB 安全上限", aliyunBillOSSMaxUncompressedBytes>>20)
		}
		lines, parsedLineCount, err := parseAliyunBillOSSCSV(data, fileFormat, contentSHA256, entry.Name)
		if err != nil {
			return nil, 0, 0, fmt.Errorf("解析 ZIP 内 %s 失败: %w", entry.Name, err)
		}
		allLines = append(allLines, lines...)
		fileCount++
		lineCount += parsedLineCount
		if lineCount > aliyunBillOSSMaxRows {
			return nil, 0, 0, fmt.Errorf("CSV 数据行超过 %d 条安全上限", aliyunBillOSSMaxRows)
		}
	}
	if fileCount == 0 {
		return nil, 0, 0, errors.New("ZIP 中没有 CSV 文件")
	}
	return allLines, fileCount, lineCount, nil
}

func parseAliyunBillOSSCSV(content []byte, fileFormat, contentSHA256, nestedName string) ([]*aliyunBillOSSParsedLine, int, error) {
	reader := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(content, []byte{0xEF, 0xBB, 0xBF})))
	reader.FieldsPerRecord = -1
	reader.TrimLeadingSpace = true
	header, err := reader.Read()
	if err != nil {
		return nil, 0, fmt.Errorf("读取 CSV 表头失败: %w", err)
	}
	index, err := aliyunBillOSSHeaderIndex(header)
	if err != nil {
		return nil, 0, err
	}
	if err := validateAliyunBillOSSHeaders(fileFormat, index); err != nil {
		return nil, 0, err
	}
	lines := make([]*aliyunBillOSSParsedLine, 0)
	lineCount := 0
	for rowNumber := 2; ; rowNumber++ {
		row, readErr := reader.Read()
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, lineCount, fmt.Errorf("读取 CSV 第 %d 行失败: %w", rowNumber, readErr)
		}
		lineCount++
		if lineCount > aliyunBillOSSMaxRows {
			return nil, lineCount, fmt.Errorf("CSV 数据行超过 %d 条安全上限", aliyunBillOSSMaxRows)
		}
		for _, value := range row {
			if len(value) > aliyunBillOSSMaxCSVRecordBytes {
				return nil, lineCount, fmt.Errorf("CSV 第 %d 行字段超过安全上限", rowNumber)
			}
		}
		values := make(map[string]string, len(header))
		raw := make(map[string]string, len(header))
		for column, name := range header {
			value := ""
			if column < len(row) {
				value = strings.TrimSpace(row[column])
			}
			values[normalizeAliyunBillOSSHeader(name)] = value
			raw[strings.TrimSpace(name)] = value
		}
		parsed, err := newAliyunBillOSSParsedLine(fileFormat, values, raw, contentSHA256, nestedName, rowNumber)
		if err != nil {
			return nil, lineCount, fmt.Errorf("解析 CSV 第 %d 行失败: %w", rowNumber, err)
		}
		lines = append(lines, parsed)
	}
	return lines, lineCount, nil
}

func isAliyunBillOSSZip(content []byte) bool {
	return len(content) >= 4 && bytes.Equal(content[:4], []byte{'P', 'K', 3, 4})
}

func aliyunBillOSSHeaderIndex(header []string) (map[string]int, error) {
	index := make(map[string]int, len(header))
	for position, value := range header {
		key := normalizeAliyunBillOSSHeader(value)
		if key == "" {
			return nil, fmt.Errorf("CSV 表头第 %d 列为空", position+1)
		}
		if _, exists := index[key]; exists {
			return nil, fmt.Errorf("CSV 表头存在重复字段: %s", strings.TrimSpace(value))
		}
		index[key] = position
	}
	return index, nil
}

func normalizeAliyunBillOSSHeader(value string) string {
	value = strings.TrimSpace(strings.TrimPrefix(value, "\ufeff"))
	value = strings.ToLower(value)
	replacer := strings.NewReplacer(" ", "", "_", "", "-", "")
	return replacer.Replace(value)
}

func validateAliyunBillOSSHeaders(fileFormat string, index map[string]int) error {
	var required [][]string
	switch fileFormat {
	case AliyunBillOSSFormatV2ConsumeDetail:
		required = [][]string{
			{"billingdetails/billingmonth", "billingmonth", "账单月份"},
			{"identitydetails/resourcepurchaseaccountid", "resourcepurchaseaccountid", "资源购买账号id"},
			{"productdetails/productcode", "productcode", "产品code"},
			{"resourcedetails/resourceid", "resourceid", "resourcedetails/instanceid", "instanceid", "资源id", "实例id"},
		}
	case AliyunBillOSSFormatLegacyInstanceDetail:
		required = [][]string{
			{"billingcycle", "账期"},
			{"accountid", "账号id"},
			{"productcode", "产品code"},
			{"instanceid", "资源实例id", "实例id"},
		}
	default:
		return errors.New("不支持的 OSS 账单文件格式")
	}
	for _, aliases := range required {
		found := false
		for _, alias := range aliases {
			if _, exists := index[normalizeAliyunBillOSSHeader(alias)]; exists {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("CSV 缺少必需字段: %s", aliases[0])
		}
	}
	return nil
}

func newAliyunBillOSSParsedLine(fileFormat string, values, raw map[string]string, contentSHA256, nestedName string, rowNumber int) (*aliyunBillOSSParsedLine, error) {
	value := func(aliases ...string) string {
		for _, alias := range aliases {
			if candidate := strings.TrimSpace(values[normalizeAliyunBillOSSHeader(alias)]); candidate != "" {
				return candidate
			}
		}
		return ""
	}
	var (
		billingMonth      string
		accountUID        string
		lineItemID        string
		orderID           string
		providerRecordID  string
		resourceID        string
		productCode       string
		productType       string
		billingItem       string
		billingItemCode   string
		paymentMode       string
		paymentTime       string
		usageStartTime    string
		usageEndTime      string
		servicePeriod     string
		servicePeriodUnit string
	)
	switch fileFormat {
	case AliyunBillOSSFormatV2ConsumeDetail:
		billingMonth = value("BillingDetails/BillingMonth", "BillingMonth", "账单月份")
		accountUID = value("IdentityDetails/ResourcePurchaseAccountId", "ResourcePurchaseAccountId", "资源购买账号ID")
		lineItemID = value("LineItemDetails/LineItemId", "LineItemId", "账单明细ID")
		orderID = value("LineItemDetails/OrderId", "OrderId", "订单号")
		// V2 OrderId identifies the purchase order, not QueryInstanceBill's
		// record identity. Keep it for provenance but never use it as a direct
		// summary-row matcher.
		providerRecordID = ""
		resourceID = value("ResourceDetails/ResourceId", "ResourceId", "资源ID", "ResourceDetails/InstanceId", "InstanceId", "实例ID")
		productCode = value("ProductDetails/ProductCode", "ProductCode", "产品Code")
		// CommodityCode and the old API's ProductType have different semantics.
		// Leave ProductType blank rather than narrowing a resource match with an
		// incomparable field.
		productType = ""
		billingItem = value("ProductDetails/BillingItemName", "BillingItemName", "计费项名称")
		billingItemCode = value("ProductDetails/BillingItemCode", "BillingItemCode", "计费项Code")
		paymentTime = value("BillingDetails/ConsumedTime", "ConsumedTime", "消费时间")
		usageStartTime = value("BillingDetails/ServiceStartTime", "ServiceStartTime", "服务开始时间")
		usageEndTime = value("BillingDetails/ServiceEndTime", "ServiceEndTime", "服务结束时间")
		servicePeriod = value("DurationDetails/ChargeDuration", "ChargeDuration", "时长")
		servicePeriodUnit = value("DurationDetails/ChargeDurationUnit", "ChargeDurationUnit", "时长单位")
	case AliyunBillOSSFormatLegacyInstanceDetail:
		billingMonth = value("BillingCycle", "账期")
		accountUID = value("AccountID", "账号ID")
		providerRecordID = value("RecordID", "订单号/账单号")
		orderID = providerRecordID
		resourceID = value("InstanceID", "实例ID", "资源实例ID")
		productCode = value("ProductCode", "产品Code")
		productType = value("ProductType", "产品类型")
		billingItem = value("BillingItem", "计费项")
		billingItemCode = value("BillingItemCode", "计费项Code")
		paymentMode = value("SubscriptionType", "订阅类型")
		paymentTime = value("PaymentTime", "订单消费时间")
		usageStartTime = value("UsageStartTime", "账单开始时间")
		usageEndTime = value("UsageEndTime", "账单结束时间")
		servicePeriod = value("ServicePeriod", "服务时长")
		servicePeriodUnit = value("ServicePeriodUnit", "服务时长单位")
	default:
		return nil, errors.New("不支持的 OSS 账单文件格式")
	}
	normalizedMonth, err := normalizeAliyunBillOSSMonth(billingMonth)
	if err != nil {
		return nil, err
	}
	rawPayload, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	sourceLineKey := aliyunBillOSSLineKey(contentSHA256, nestedName, rowNumber, lineItemID)
	return &aliyunBillOSSParsedLine{
		BillingMonth:     normalizedMonth,
		SourceAccountUID: accountUID,
		Stage: &AliyunBillDetailStage{
			BillingMonth:      normalizedMonth,
			SourceType:        AliyunBillDetailSourceOSSDetailFile,
			ProviderRecordID:  providerRecordID,
			OrderID:           orderID,
			ResourceID:        resourceID,
			ProductCode:       productCode,
			ProductType:       productType,
			BillingItem:       billingItem,
			BillingItemCode:   billingItemCode,
			PaymentMode:       paymentMode,
			PeriodKind:        AliyunBillDetailPeriodBillingUsage,
			PaymentTime:       paymentTime,
			UsageStartTime:    usageStartTime,
			UsageEndTime:      usageEndTime,
			ServicePeriod:     servicePeriod,
			ServicePeriodUnit: servicePeriodUnit,
			SourceLineNumber:  rowNumber,
			SourceLineKey:     sourceLineKey,
			SourceAccountUID:  accountUID,
			RawPayload:        string(rawPayload),
			ValidationStatus:  AliyunBillDetailStageStatusStaged,
		},
	}, nil
}

func normalizeAliyunBillOSSMonth(value string) (string, error) {
	value = strings.TrimSpace(value)
	if len(value) == len("200601") {
		parsed, err := time.Parse("200601", value)
		if err == nil && parsed.Format("200601") == value {
			return parsed.Format("2006-01"), nil
		}
	}
	parsed, err := time.Parse("2006-01", value)
	if err != nil || parsed.Format("2006-01") != value {
		return "", fmt.Errorf("账期格式无效: %s", value)
	}
	return value, nil
}

func aliyunBillOSSLineKey(contentSHA256, nestedName string, rowNumber int, lineItemID string) string {
	parts := []string{strings.TrimSpace(contentSHA256), strings.TrimSpace(nestedName)}
	if id := strings.TrimSpace(lineItemID); id != "" {
		parts = append(parts, "line-item", id)
	} else {
		parts = append(parts, "line", fmt.Sprintf("%d", rowNumber))
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(sum[:])
}

// aliyunBillOSSScopedLineKey prevents two configured sources or two object
// paths carrying byte-identical CSV content from sharing one staged provenance
// row. The parsed line key still supplies intra-file stability; source/object
// scope supplies the audit boundary.
func aliyunBillOSSScopedLineKey(sourceID uint, objectKey, lineKey string) string {
	parts := []string{
		fmt.Sprintf("%d", sourceID),
		strings.Trim(strings.TrimSpace(objectKey), "/"),
		strings.TrimSpace(lineKey),
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(sum[:])
}
