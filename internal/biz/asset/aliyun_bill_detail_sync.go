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
	"context"
	"fmt"
	"math"
	"strings"
	"time"
)

const aliyunBillDetailAmountTolerance = 0.01

// AliyunBillDetailSyncRequest intentionally accepts one accounting month only.
// Detailed queries are more expensive than the normal summary synchronizer and
// must remain an explicit, controlled operation.
type AliyunBillDetailSyncRequest struct {
	AccountIDs   []uint `json:"accountIds"`
	BillingMonth string `json:"billingMonth"`
}

// AliyunBillDetailAccountResult makes the integrity decision visible to the
// caller. Record counts are reported rather than required to be equal because
// QueryBill and QueryInstanceBill legitimately use different granularities.
type AliyunBillDetailAccountResult struct {
	CloudAccountID     uint                         `json:"cloudAccountId"`
	AccountName        string                       `json:"accountName"`
	BillingMonth       string                       `json:"billingMonth"`
	SyncJobID          uint                         `json:"syncJobId,omitempty"`
	Status             string                       `json:"status"`
	SummaryRecordCount int64                        `json:"summaryRecordCount"`
	SummaryAmount      float64                      `json:"summaryAmount"`
	DetailRecordCount  int                          `json:"detailRecordCount"`
	DetailAmount       float64                      `json:"detailAmount"`
	AmountDelta        float64                      `json:"amountDelta"`
	StagedCount        int                          `json:"stagedCount"`
	ValidatedCount     int                          `json:"validatedCount"`
	RejectedCount      int                          `json:"rejectedCount"`
	TimingApplyResult  *AliyunBillTimingApplyResult `json:"timingApplyResult,omitempty"`
	ProviderRequestID  string                       `json:"providerRequestId,omitempty"`
	ErrorMessage       string                       `json:"errorMessage,omitempty"`
}

type AliyunBillDetailSyncResult struct {
	Results      []*AliyunBillDetailAccountResult `json:"results"`
	SuccessCount int                              `json:"successCount"`
	FailedCount  int                              `json:"failedCount"`
	SkippedCount int                              `json:"skippedCount"`
}

// SyncAliyunBillDetails fetches a single month from QueryBill, stages raw
// provider responses, validates their identifiers and timing fields, and only
// fills blank timing fields in the existing summary snapshot after the detail
// and summary amounts reconcile. It never changes bill amounts or rows.
//
// It is intentionally not used by the automated daily/monthly scheduler.
func (uc *CloudBillingUseCase) SyncAliyunBillDetails(ctx context.Context, req AliyunBillDetailSyncRequest) (*AliyunBillDetailSyncResult, error) {
	if uc == nil || uc.cloudRepo == nil || uc.billingRepo == nil || uc.detailStageRepo == nil {
		return nil, fmt.Errorf("阿里云详单补全服务未初始化")
	}
	if len(req.AccountIDs) == 0 {
		// Do not let an internal caller accidentally turn a controlled detail
		// query into an all-account operation. The HTTP handler enforces this
		// too, but the use case is an independent safety boundary.
		return nil, fmt.Errorf("阿里云详单补全必须选择至少一个云账号")
	}
	month, err := normalizeCloudBillingMonth(req.BillingMonth, uc.now())
	if err != nil {
		return nil, err
	}
	accounts, err := uc.resolveSyncAccounts(ctx, req.AccountIDs)
	if err != nil {
		return nil, err
	}
	aliyunAccounts := make([]*CloudAccount, 0, len(accounts))
	for _, account := range accounts {
		if account == nil {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(account.Provider), CloudBillingProviderAliyun) {
			return nil, fmt.Errorf("阿里云详单补全只能选择阿里云账号：%s", account.Name)
		}
		aliyunAccounts = append(aliyunAccounts, account)
	}
	if len(aliyunAccounts) == 0 {
		return nil, fmt.Errorf("没有可补全详单的已启用阿里云账号")
	}

	provider, ok := uc.providers[CloudBillingProviderAliyun].(AliyunCloudBillingDetailProvider)
	if !ok || provider == nil {
		return nil, fmt.Errorf("阿里云详细账单接口未初始化")
	}

	result := &AliyunBillDetailSyncResult{Results: make([]*AliyunBillDetailAccountResult, 0, len(aliyunAccounts))}
	for _, account := range aliyunAccounts {
		item := uc.syncAliyunBillDetailsForAccount(ctx, provider, account, month)
		result.Results = append(result.Results, item)
		switch item.Status {
		case CloudBillSyncStatusSuccess:
			result.SuccessCount++
		case CloudBillSyncStatusSkipped:
			result.SkippedCount++
		default:
			result.FailedCount++
		}
	}
	return result, nil
}

func (uc *CloudBillingUseCase) syncAliyunBillDetailsForAccount(
	ctx context.Context,
	provider AliyunCloudBillingDetailProvider,
	account *CloudAccount,
	billingMonth string,
) *AliyunBillDetailAccountResult {
	result := &AliyunBillDetailAccountResult{
		BillingMonth: billingMonth,
		Status:       CloudBillSyncStatusFailed,
	}
	if account == nil {
		result.ErrorMessage = "阿里云账号不能为空"
		return result
	}
	result.CloudAccountID = account.ID
	result.AccountName = account.Name
	job := &CloudBillSyncJob{
		CloudAccountID: account.ID,
		Provider:       CloudBillingProviderAliyun,
		BillingMonth:   billingMonth,
		TriggerType:    CloudBillSyncTriggerManualAliyunDetail,
		Status:         CloudBillSyncStatusRunning,
		StartedAt:      uc.now(),
		AccountName:    account.Name,
	}
	if err := uc.billingRepo.CreateSyncJob(ctx, job); err != nil {
		result.ErrorMessage = fmt.Sprintf("创建阿里云详单校验记录失败: %v", sanitizeCloudBillingError(err.Error(), account))
		return result
	}
	result.SyncJobID = job.ID
	defer func() {
		finishedAt := uc.now()
		job.FinishedAt = &finishedAt
		job.Status = result.Status
		job.RecordCount = int64(result.DetailRecordCount)
		job.RequestID = result.ProviderRequestID
		job.ErrorMessage = result.ErrorMessage
		if err := uc.billingRepo.UpdateSyncJob(ctx, job); err != nil && result.Status == CloudBillSyncStatusSuccess {
			result.Status = CloudBillSyncStatusFailed
			result.ErrorMessage = fmt.Sprintf("更新阿里云详单校验记录失败: %v", sanitizeCloudBillingError(err.Error(), account))
		}
	}()

	if uc.lockRepo != nil {
		leaseToken := newCloudBillingLeaseToken()
		acquired, err := uc.lockRepo.TryAcquire(ctx, account.ID, billingMonth, leaseToken, cloudBillingSyncLockLeaseTTL)
		if err != nil {
			result.ErrorMessage = sanitizeCloudBillingError(err.Error(), account)
			return result
		}
		if !acquired {
			result.Status = CloudBillSyncStatusSkipped
			result.ErrorMessage = "同一云账号和账期正在同步，请稍后重试"
			return result
		}
		defer func() {
			releaseCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = uc.lockRepo.Release(releaseCtx, account.ID, billingMonth, leaseToken)
		}()
	}

	summary, err := uc.billingRepo.GetOverview(ctx, CloudBillQuery{
		BillingMonth: billingMonth,
		Provider:     CloudBillingProviderAliyun,
		AccountID:    account.ID,
	})
	if err != nil {
		result.ErrorMessage = fmt.Sprintf("读取本地阿里云汇总账单失败: %v", sanitizeCloudBillingError(err.Error(), account))
		return result
	}
	if summary != nil {
		result.SummaryRecordCount = summary.RecordCount
		result.SummaryAmount = summary.TotalAmount
	}
	if result.SummaryRecordCount == 0 {
		result.ErrorMessage = "本地没有该账期的阿里云汇总账单，请先执行普通账单同步后再补全时间"
		return result
	}

	fetched, err := provider.FetchDetails(ctx, account, billingMonth)
	if err != nil {
		result.ErrorMessage = sanitizeCloudBillingError(err.Error(), account)
		return result
	}
	if fetched == nil {
		result.ErrorMessage = "查询阿里云详细账单失败: 返回为空"
		return result
	}
	result.ProviderRequestID = fetched.RequestID
	result.DetailRecordCount = len(fetched.Details)
	result.DetailAmount = fetched.TotalAmount
	result.AmountDelta = fetched.TotalAmount - result.SummaryAmount

	validatedDetails, stageError := uc.stageAliyunBillDetails(ctx, account, billingMonth, fetched, result)
	if stageError != nil {
		result.ErrorMessage = stageError.Error()
		return result
	}

	if !aliyunBillDetailAmountsMatch(result.SummaryAmount, result.DetailAmount) {
		result.ErrorMessage = fmt.Sprintf("阿里云详单金额校验未通过：汇总 %.2f，详单 %.2f，差额 %.2f；已保留暂存数据但未写入时间字段", result.SummaryAmount, result.DetailAmount, result.AmountDelta)
		return result
	}

	enrichments := make([]AliyunBillTimingEnrichment, 0, len(validatedDetails))
	for _, detail := range validatedDetails {
		if detail == nil {
			continue
		}
		enrichments = append(enrichments, aliyunBillTimingEnrichment(detail))
	}
	applyResult, err := uc.billingRepo.ApplyAliyunTimingEnrichments(ctx, account.ID, billingMonth, enrichments)
	if err != nil {
		result.ErrorMessage = fmt.Sprintf("写入阿里云账单时间字段失败: %v", sanitizeCloudBillingError(err.Error(), account))
		return result
	}
	result.TimingApplyResult = applyResult
	// Fetching and staging a QueryBill response can succeed while none of its
	// timing values can be associated with the resource-level snapshot. Report
	// that outcome explicitly instead of presenting it as a successful fill.
	// The staged detail remains available for later diagnosis, but no summary
	// row has been changed.
	if aliyunBillDetailTimingWasNotApplied(applyResult) {
		result.Status = CloudBillSyncStatusSkipped
		result.ErrorMessage = "阿里云详单已校验，但没有可安全关联的资源账单；已保留详单，未写入时间字段"
		return result
	}
	result.Status = CloudBillSyncStatusSuccess
	return result
}

func aliyunBillDetailTimingWasNotApplied(result *AliyunBillTimingApplyResult) bool {
	if result == nil || result.AppliedCount > 0 || result.AlreadyPresentCount > 0 {
		return false
	}
	return result.UnmatchedCount > 0 || result.AmbiguousCount > 0 || result.NoTimingCount > 0
}

func (uc *CloudBillingUseCase) stageAliyunBillDetails(
	ctx context.Context,
	account *CloudAccount,
	billingMonth string,
	fetched *AliyunCloudBillingDetailFetchResult,
	result *AliyunBillDetailAccountResult,
) ([]*AliyunBillDetailStage, error) {
	if fetched == nil || result == nil {
		return nil, fmt.Errorf("阿里云详细账单结果不能为空")
	}
	validated := make([]*AliyunBillDetailStage, 0, len(fetched.Details))
	for _, detail := range fetched.Details {
		if detail == nil {
			result.RejectedCount++
			continue
		}
		detail.CloudAccountID = account.ID
		detail.BillingMonth = billingMonth
		detail.SourceType = AliyunBillDetailSourceQueryBill
		// Each paginated QueryBill response has its own request ID. Preserve the
		// per-row provenance returned by the provider; use the aggregate value
		// only when a provider implementation did not attach one.
		if strings.TrimSpace(detail.ProviderRequestID) == "" {
			detail.ProviderRequestID = fetched.RequestID
		}
		detail.ObservedAt = uc.now().UTC()

		staged, err := uc.detailStageRepo.StageAndValidate(ctx, detail)
		if err != nil {
			return nil, fmt.Errorf("暂存阿里云详单失败: %w", err)
		}
		result.StagedCount++
		if staged.ValidationStatus == AliyunBillDetailStageStatusValidated {
			result.ValidatedCount++
			validated = append(validated, staged)
			continue
		}
		result.RejectedCount++
	}
	if result.RejectedCount > 0 {
		return nil, fmt.Errorf("阿里云详单有 %d 条未通过本地字段校验，未写入时间字段", result.RejectedCount)
	}
	return validated, nil
}

func aliyunBillDetailAmountsMatch(summaryAmount, detailAmount float64) bool {
	return math.Abs(summaryAmount-detailAmount) <= aliyunBillDetailAmountTolerance
}

func aliyunBillTimingEnrichment(detail *AliyunBillDetailStage) AliyunBillTimingEnrichment {
	if detail == nil {
		return AliyunBillTimingEnrichment{}
	}
	return AliyunBillTimingEnrichment{
		ProviderRecordID:  detail.ProviderRecordID,
		SubOrderID:        detail.SubOrderID,
		ResourceID:        detail.ResourceID,
		ProductCode:       detail.ProductCode,
		PaymentTime:       detail.PaymentTime,
		UsageStartTime:    detail.UsageStartTime,
		UsageEndTime:      detail.UsageEndTime,
		ServicePeriod:     detail.ServicePeriod,
		ServicePeriodUnit: detail.ServicePeriodUnit,
	}
}
