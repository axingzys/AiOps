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
	"strings"
	"time"
)

// AliyunBillDateSyncRequest accepts one accounting month only. Each selected
// account is handled independently so an unavailable provider account does not
// block date completion for the others.
type AliyunBillDateSyncRequest struct {
	AccountIDs   []uint `json:"accountIds"`
	BillingMonth string `json:"billingMonth"`
}

type AliyunBillDateAccountResult struct {
	CloudAccountID     uint                       `json:"cloudAccountId"`
	AccountName        string                     `json:"accountName"`
	BillingMonth       string                     `json:"billingMonth"`
	SyncJobID          uint                       `json:"syncJobId,omitempty"`
	Status             string                     `json:"status"`
	SummaryRecordCount int64                      `json:"summaryRecordCount"`
	DailyRecordCount   int                        `json:"dailyRecordCount"`
	DateApplyResult    *AliyunBillDateApplyResult `json:"dateApplyResult,omitempty"`
	ProviderRequestID  string                     `json:"providerRequestId,omitempty"`
	ErrorMessage       string                     `json:"errorMessage,omitempty"`
}

type AliyunBillDateSyncResult struct {
	Results      []*AliyunBillDateAccountResult `json:"results"`
	SuccessCount int                            `json:"successCount"`
	FailedCount  int                            `json:"failedCount"`
	SkippedCount int                            `json:"skippedCount"`
}

// SyncAliyunBillDates uses DescribeInstanceBill with DAILY granularity to
// fill a date or date range on existing monthly resource bills. It never uses
// provider daily amounts and never turns a single monthly resource row into
// multiple daily rows.
func (uc *CloudBillingUseCase) SyncAliyunBillDates(ctx context.Context, req AliyunBillDateSyncRequest) (*AliyunBillDateSyncResult, error) {
	if uc == nil || uc.cloudRepo == nil || uc.billingRepo == nil {
		return nil, fmt.Errorf("阿里云账单日补全服务未初始化")
	}
	if len(req.AccountIDs) == 0 {
		return nil, fmt.Errorf("阿里云账单日补全必须选择至少一个云账号")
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
			return nil, fmt.Errorf("阿里云账单日补全只能选择阿里云账号：%s", account.Name)
		}
		aliyunAccounts = append(aliyunAccounts, account)
	}
	if len(aliyunAccounts) == 0 {
		return nil, fmt.Errorf("没有可补全账单日的已启用阿里云账号")
	}

	provider, ok := uc.providers[CloudBillingProviderAliyun].(AliyunCloudBillingDailyDateProvider)
	if !ok || provider == nil {
		return nil, fmt.Errorf("阿里云按日资源账单接口未初始化")
	}

	result := &AliyunBillDateSyncResult{Results: make([]*AliyunBillDateAccountResult, 0, len(aliyunAccounts))}
	for _, account := range aliyunAccounts {
		item := uc.syncAliyunBillDatesForAccount(ctx, provider, account, month)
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

func (uc *CloudBillingUseCase) syncAliyunBillDatesForAccount(
	ctx context.Context,
	provider AliyunCloudBillingDailyDateProvider,
	account *CloudAccount,
	billingMonth string,
) *AliyunBillDateAccountResult {
	result := &AliyunBillDateAccountResult{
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
		TriggerType:    CloudBillSyncTriggerManualAliyunBillDate,
		Status:         CloudBillSyncStatusRunning,
		StartedAt:      uc.now(),
		AccountName:    account.Name,
	}
	if err := uc.billingRepo.CreateSyncJob(ctx, job); err != nil {
		result.ErrorMessage = fmt.Sprintf("创建阿里云账单日补全记录失败: %v", sanitizeCloudBillingError(err.Error(), account))
		return result
	}
	result.SyncJobID = job.ID
	defer func() {
		finishedAt := uc.now()
		job.FinishedAt = &finishedAt
		job.Status = result.Status
		job.RecordCount = int64(result.DailyRecordCount)
		job.RequestID = result.ProviderRequestID
		job.ErrorMessage = result.ErrorMessage
		if err := uc.billingRepo.UpdateSyncJob(ctx, job); err != nil && result.Status == CloudBillSyncStatusSuccess {
			result.Status = CloudBillSyncStatusFailed
			result.ErrorMessage = fmt.Sprintf("更新阿里云账单日补全记录失败: %v", sanitizeCloudBillingError(err.Error(), account))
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
	}
	if result.SummaryRecordCount == 0 {
		result.ErrorMessage = "本地没有该账期的阿里云资源账单，请先执行普通账单同步后再补全账单日"
		return result
	}

	fetched, err := provider.FetchDailyBillingDates(ctx, account, billingMonth)
	if err != nil {
		result.ErrorMessage = sanitizeCloudBillingError(err.Error(), account)
		return result
	}
	if fetched == nil {
		result.ErrorMessage = "查询阿里云按日资源账单失败: 返回为空"
		return result
	}
	result.ProviderRequestID = fetched.RequestID
	result.DailyRecordCount = len(fetched.Details)
	applyResult, err := uc.billingRepo.ApplyAliyunBillDateEnrichments(ctx, account.ID, billingMonth, fetched.Details)
	if err != nil {
		result.ErrorMessage = fmt.Sprintf("写入阿里云账单日失败: %v", sanitizeCloudBillingError(err.Error(), account))
		return result
	}
	result.DateApplyResult = applyResult
	if aliyunBillDateWasNotApplied(applyResult) {
		result.Status = CloudBillSyncStatusSkipped
		result.ErrorMessage = "已查询阿里云按日资源账单，但没有可安全关联的资源账单；未写入账单日"
		return result
	}
	result.Status = CloudBillSyncStatusSuccess
	return result
}

func aliyunBillDateWasNotApplied(result *AliyunBillDateApplyResult) bool {
	if result == nil {
		return true
	}
	return result.AppliedCount == 0 && result.AlreadyPresentCount == 0
}
