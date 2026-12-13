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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aliyun/alibaba-cloud-sdk-go/sdk"
	"github.com/aliyun/alibaba-cloud-sdk-go/sdk/auth/credentials"
	"github.com/aliyun/alibaba-cloud-sdk-go/sdk/requests"
	"github.com/aliyun/alibaba-cloud-sdk-go/services/bssopenapi"
	tencentbilling "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/billing/v20180709"
	tencentcommon "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	tencenterrors "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/errors"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/profile"
	"golang.org/x/time/rate"
)

const (
	aliyunCloudBillPageSize           = 300
	aliyunCloudBillMaxRetryTimes      = 2
	aliyunCloudBillConnectTimeout     = 10 * time.Second
	aliyunCloudBillRequestTimeout     = 30 * time.Second
	tencentCloudBillPageSize          = 1000
	tencentCloudBillRequestInterval   = 250 * time.Millisecond
	tencentCloudBillRetryTimes        = 3
	tencentCloudBillRetryInitialDelay = time.Second
)

// CloudBillingProvider only performs provider reads and returns a normalized
// resource-bill snapshot. Persistence, account-to-host matching and audit jobs
// remain in CloudBillingUseCase.
type CloudBillingProvider interface {
	Fetch(ctx context.Context, account *CloudAccount, billingMonth string) (*CloudBillingFetchResult, error)
}

type CloudBillingFetchResult struct {
	Records   []*CloudBillRecord
	RequestID string
}

// AliyunCloudBillingDetailProvider is intentionally separate from
// CloudBillingProvider. QueryBill has a different record granularity from the
// resource snapshot returned by QueryInstanceBill, so callers must opt in to
// fetch it and stage/validate the results before using them for enrichment.
// Tencent's normal resource-billing provider is therefore unaffected.
type AliyunCloudBillingDetailProvider interface {
	FetchDetails(ctx context.Context, account *CloudAccount, billingMonth string) (*AliyunCloudBillingDetailFetchResult, error)
}

// AliyunCloudBillingDailyDateProvider is kept separate from the monthly
// snapshot provider. DescribeInstanceBill with DAILY granularity is used only
// to attach a billing date/range to existing resource rows; callers must not
// use its daily amounts as a replacement for the monthly cost snapshot.
type AliyunCloudBillingDailyDateProvider interface {
	FetchDailyBillingDates(ctx context.Context, account *CloudAccount, billingMonth string) (*AliyunCloudBillingDailyDateFetchResult, error)
}

// AliyunCloudBillingDetailFetchResult is the raw, non-persisted result of an
// Alibaba Cloud QueryBill request. TotalAmount is the sum of the provider's
// PretaxAmount values and is only a validation aid; it must not replace the
// normalized resource-bill snapshot total.
type AliyunCloudBillingDetailFetchResult struct {
	Details     []*AliyunBillDetailStage
	TotalAmount float64
	RequestID   string
}

type AliyunCloudBillingDailyDateFetchResult struct {
	Details   []AliyunBillDateEnrichment
	RequestID string
}

func NewCloudBillingProviders(maxRecords int) map[string]CloudBillingProvider {
	if maxRecords <= 0 {
		maxRecords = 200000
	}
	return map[string]CloudBillingProvider{
		CloudBillingProviderAliyun:  &aliyunCloudBillingProvider{maxRecords: maxRecords},
		CloudBillingProviderTencent: newTencentCloudBillingProvider(maxRecords),
	}
}

type aliyunCloudBillingProvider struct {
	maxRecords int
}

func (p *aliyunCloudBillingProvider) Fetch(ctx context.Context, account *CloudAccount, billingMonth string) (*CloudBillingFetchResult, error) {
	client, err := newAliyunCloudBillingClient(account)
	if err != nil {
		return nil, fmt.Errorf("创建阿里云账单客户端失败: %w", err)
	}

	records := make([]*CloudBillRecord, 0)
	pageNumber := 1
	requestID := ""
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		req := newAliyunCloudBillingRequest(billingMonth, pageNumber)

		resp, err := client.QueryInstanceBill(req)
		if err != nil {
			return nil, wrapAliyunCloudBillingRequestError(err)
		}
		if resp == nil {
			return nil, fmt.Errorf("查询阿里云实例账单失败: 返回为空")
		}
		requestID = resp.RequestId
		if !resp.Success {
			return nil, fmt.Errorf("查询阿里云实例账单失败: %s", strings.TrimSpace(resp.Message))
		}
		if resp.Data.TotalCount > p.maxRecords {
			return nil, fmt.Errorf("阿里云账单共 %d 条，超过单次同步上限 %d；请改用 OSS 账单订阅后再导入", resp.Data.TotalCount, p.maxRecords)
		}

		items := resp.Data.Items.Item
		for index, item := range items {
			records = append(records, newAliyunCloudBillRecord(account, billingMonth, item, pageNumber, index))
		}

		if len(records) > p.maxRecords {
			return nil, fmt.Errorf("阿里云账单超过单次同步上限 %d；请改用 OSS 账单订阅后再导入", p.maxRecords)
		}
		if len(items) == 0 || pageNumber*aliyunCloudBillPageSize >= resp.Data.TotalCount {
			break
		}
		pageNumber++
	}

	return &CloudBillingFetchResult{Records: records, RequestID: requestID}, nil
}

// FetchDetails reads Alibaba Cloud's QueryBill detailed records but does not
// persist them or alter the ordinary QueryInstanceBill snapshot. The caller
// must explicitly stage and validate the returned details before any future
// timing-enrichment workflow consumes them.
func (p *aliyunCloudBillingProvider) FetchDetails(ctx context.Context, account *CloudAccount, billingMonth string) (*AliyunCloudBillingDetailFetchResult, error) {
	client, err := newAliyunCloudBillingClient(account)
	if err != nil {
		return nil, fmt.Errorf("创建阿里云详细账单客户端失败: %w", err)
	}

	details := make([]*AliyunBillDetailStage, 0)
	pageNumber := 1
	requestID := ""
	observedAt := time.Now().UTC()
	totalAmount := 0.0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		req := newAliyunCloudBillingDetailRequest(billingMonth, pageNumber)

		resp, err := client.QueryBill(req)
		if err != nil {
			return nil, wrapAliyunCloudBillingDetailRequestError(err)
		}
		if resp == nil {
			return nil, fmt.Errorf("查询阿里云详细账单失败: 返回为空")
		}
		requestID = strings.TrimSpace(resp.RequestId)
		if !resp.Success {
			return nil, fmt.Errorf("查询阿里云详细账单失败: %s", strings.TrimSpace(resp.Message))
		}
		if resp.Data.TotalCount > p.maxRecords {
			return nil, fmt.Errorf("阿里云详细账单共 %d 条，超过单次同步上限 %d；请改用 OSS 账单订阅后再导入", resp.Data.TotalCount, p.maxRecords)
		}

		items := resp.Data.Items.Item
		for itemIndex, item := range items {
			detail, err := newAliyunCloudBillDetailStage(account, billingMonth, item, requestID, observedAt)
			if err != nil {
				return nil, fmt.Errorf("查询阿里云详细账单失败: 第 %d 页第 %d 条数据无稳定标识: %w", pageNumber, itemIndex+1, err)
			}
			details = append(details, detail)
			totalAmount += item.PretaxAmount
		}

		if len(details) > p.maxRecords {
			return nil, fmt.Errorf("阿里云详细账单超过单次同步上限 %d；请改用 OSS 账单订阅后再导入", p.maxRecords)
		}
		if len(items) == 0 || pageNumber*aliyunCloudBillPageSize >= resp.Data.TotalCount {
			break
		}
		pageNumber++
	}

	return &AliyunCloudBillingDetailFetchResult{
		Details:     details,
		TotalAmount: totalAmount,
		RequestID:   requestID,
	}, nil
}

// FetchDailyBillingDates queries the daily resource-bill API one calendar day
// at a time. The API returns resource IDs at this granularity, allowing the
// caller to safely associate a date with an existing monthly resource row. It
// does not expose or aggregate the daily amounts.
func (p *aliyunCloudBillingProvider) FetchDailyBillingDates(ctx context.Context, account *CloudAccount, billingMonth string) (*AliyunCloudBillingDailyDateFetchResult, error) {
	client, err := newAliyunCloudBillingClient(account)
	if err != nil {
		return nil, fmt.Errorf("创建阿里云按日账单客户端失败: %w", err)
	}
	days, err := aliyunCloudBillingMonthDays(billingMonth, time.Now())
	if err != nil {
		return nil, err
	}

	details := make([]AliyunBillDateEnrichment, 0)
	requestID := ""
	for _, billingDate := range days {
		nextToken := ""
		for {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			req := newAliyunCloudBillingDailyDateRequest(billingMonth, billingDate, nextToken)
			resp, err := client.DescribeInstanceBill(req)
			if err != nil {
				return nil, wrapAliyunCloudBillingRequestErrorFor("查询阿里云按日资源账单失败", err)
			}
			if resp == nil {
				return nil, fmt.Errorf("查询阿里云按日资源账单失败: 返回为空")
			}
			requestID = strings.TrimSpace(resp.RequestId)
			if !resp.Success {
				return nil, fmt.Errorf("查询阿里云按日资源账单失败: %s", strings.TrimSpace(resp.Message))
			}
			if resp.Data.TotalCount > p.maxRecords {
				return nil, fmt.Errorf("阿里云 %s 按日账单共 %d 条，超过单日查询上限 %d", billingDate, resp.Data.TotalCount, p.maxRecords)
			}
			for _, item := range resp.Data.Items {
				detail := newAliyunCloudBillDateEnrichment(item, billingDate)
				if detail.ResourceID == "" || detail.ProductCode == "" {
					// A daily line with no resource/product identity cannot be
					// safely associated with the monthly resource snapshot.
					continue
				}
				details = append(details, detail)
			}
			if len(details) > p.maxRecords {
				return nil, fmt.Errorf("阿里云按日资源账单超过单次补全上限 %d", p.maxRecords)
			}
			nextToken = strings.TrimSpace(resp.Data.NextToken)
			if nextToken == "" {
				break
			}
		}
	}
	return &AliyunCloudBillingDailyDateFetchResult{Details: details, RequestID: requestID}, nil
}

func newAliyunCloudBillDateEnrichment(item bssopenapi.Item, fallbackBillingDate string) AliyunBillDateEnrichment {
	return AliyunBillDateEnrichment{
		ResourceID:  strings.TrimSpace(cloudBillingFirstNonEmpty(item.InstanceID, item.InstanceId, item.ResourceInstanceId)),
		ProductCode: strings.TrimSpace(item.ProductCode),
		ProductType: strings.TrimSpace(item.ProductType),
		BillingItem: strings.TrimSpace(cloudBillingFirstNonEmpty(item.BillingItem, item.ItemName, item.Item)),
		PaymentMode: strings.TrimSpace(cloudBillingFirstNonEmpty(item.SubscriptionType, item.BillingType)),
		ChargeType:  strings.TrimSpace(cloudBillingFirstNonEmpty(item.BizType, item.StatusName)),
		Region:      strings.TrimSpace(cloudBillingFirstNonEmpty(item.Region, item.RegionNo)),
		// Keep this fallback order identical to the monthly snapshot mapper so
		// populated metadata can be used as a conservative cross-check.
		RegionName:  strings.TrimSpace(cloudBillingFirstNonEmpty(item.Region, item.ZoneName)),
		BillingDate: strings.TrimSpace(cloudBillingFirstNonEmpty(item.BillingDate, fallbackBillingDate)),
	}
}

// newAliyunCloudBillRecord keeps provider-specific fields in one place. In
// particular, PaymentTime is the provider's settlement timestamp; it must not
// be inferred from the accounting BillingDate or billing month.
func newAliyunCloudBillRecord(account *CloudAccount, billingMonth string, item bssopenapi.Item, pageNumber, itemIndex int) *CloudBillRecord {
	rawPayload := cloudBillingJSON(item)
	resourceID := cloudBillingFirstNonEmpty(item.InstanceID, item.InstanceId, item.ResourceInstanceId)
	sourceID := fmt.Sprintf("%s:%d:%d", cloudBillingFirstNonEmpty(item.RecordID, item.PaymentTransactionID, resourceID), pageNumber, itemIndex)
	amount := item.PretaxAmount
	originalAmount := item.PretaxGrossAmount
	record := &CloudBillRecord{
		CloudAccountID:    account.ID,
		Provider:          CloudBillingProviderAliyun,
		BillingMonth:      billingMonth,
		BillingDate:       item.BillingDate,
		PaymentTime:       item.PaymentTime,
		ProviderRecordID:  strings.TrimSpace(item.RecordID),
		SubOrderID:        strings.TrimSpace(item.SubOrderId),
		SourceRecordID:    sourceID,
		ProductCode:       item.ProductCode,
		ProductName:       cloudBillingFirstNonEmpty(item.ProductName, item.CommodityName),
		ProductType:       item.ProductType,
		Region:            cloudBillingFirstNonEmpty(item.Region, item.RegionNo),
		RegionName:        cloudBillingFirstNonEmpty(item.Region, item.ZoneName),
		ResourceID:        resourceID,
		ResourceName:      cloudBillingFirstNonEmpty(item.InstanceID, item.InstanceId),
		BillingItem:       cloudBillingFirstNonEmpty(item.BillingItem, item.ItemName, item.Item),
		PaymentMode:       cloudBillingFirstNonEmpty(item.SubscriptionType, item.BillingType),
		ChargeType:        cloudBillingFirstNonEmpty(item.BizType, item.StatusName),
		ProjectName:       item.ResourceGroup,
		Currency:          normalizeCloudBillCurrency(item.Currency),
		Amount:            amount,
		OriginalAmount:    originalAmount,
		DiscountAmount:    maxCloudBillAmount(originalAmount-amount, 0),
		CashAmount:        item.CashAmount,
		UsageStartTime:    cloudBillingFirstNonEmpty(item.UsageStartTime, item.StartTime),
		UsageEndTime:      cloudBillingFirstNonEmpty(item.UsageEndTime, item.EndTime),
		ServicePeriod:     strings.TrimSpace(item.ServicePeriod),
		ServicePeriodUnit: strings.TrimSpace(item.ServicePeriodUnit),
		RawPayload:        rawPayload,
	}
	record.RecordKey = cloudBillRecordKey(record)
	return record
}

// newAliyunCloudBillDetailStage normalizes one QueryBill item without writing
// it to the database. RecordID is required because page/index values are not
// safe identities: pagination may change on a later provider response.
func newAliyunCloudBillDetailStage(
	account *CloudAccount,
	billingMonth string,
	item bssopenapi.Item,
	requestID string,
	observedAt time.Time,
) (*AliyunBillDetailStage, error) {
	if account == nil {
		return nil, fmt.Errorf("阿里云账号不能为空")
	}
	providerRecordID := strings.TrimSpace(item.RecordID)
	if providerRecordID == "" {
		return nil, fmt.Errorf("缺少 RecordID")
	}

	return &AliyunBillDetailStage{
		CloudAccountID:       account.ID,
		BillingMonth:         strings.TrimSpace(billingMonth),
		SourceType:           AliyunBillDetailSourceQueryBill,
		ProviderRecordID:     providerRecordID,
		SubOrderID:           strings.TrimSpace(item.SubOrderId),
		PaymentTransactionID: strings.TrimSpace(item.PaymentTransactionID),
		ResourceID:           cloudBillingFirstNonEmpty(item.InstanceID, item.InstanceId, item.ResourceInstanceId),
		ProductCode:          strings.TrimSpace(item.ProductCode),
		ProductType:          strings.TrimSpace(item.ProductType),
		PeriodKind:           AliyunBillDetailPeriodBillingUsage,
		PaymentTime:          strings.TrimSpace(item.PaymentTime),
		UsageStartTime:       cloudBillingFirstNonEmpty(item.UsageStartTime, item.StartTime),
		UsageEndTime:         cloudBillingFirstNonEmpty(item.UsageEndTime, item.EndTime),
		ServicePeriod:        strings.TrimSpace(item.ServicePeriod),
		ServicePeriodUnit:    strings.TrimSpace(item.ServicePeriodUnit),
		ProviderRequestID:    strings.TrimSpace(requestID),
		RawPayload:           cloudBillingJSON(item),
		ObservedAt:           observedAt.UTC(),
		ValidationStatus:     AliyunBillDetailStageStatusStaged,
	}, nil
}

func newAliyunCloudBillingClient(account *CloudAccount) (*bssopenapi.Client, error) {
	if account == nil {
		return nil, fmt.Errorf("阿里云账号不能为空")
	}
	config := sdk.NewConfig().
		WithScheme(requests.HTTPS).
		WithAutoRetry(true).
		WithMaxRetryTime(aliyunCloudBillMaxRetryTimes).
		WithTimeout(aliyunCloudBillRequestTimeout)
	client, err := bssopenapi.NewClientWithOptions(
		"cn-hangzhou",
		config,
		credentials.NewAccessKeyCredential(account.AccessKey, account.SecretKey),
	)
	if err != nil {
		return nil, err
	}
	client.SetConnectTimeout(aliyunCloudBillConnectTimeout)
	client.SetReadTimeout(aliyunCloudBillRequestTimeout)
	return client, nil
}

func newAliyunCloudBillingRequest(billingMonth string, pageNumber int) *bssopenapi.QueryInstanceBillRequest {
	req := bssopenapi.CreateQueryInstanceBillRequest()
	// The old Alibaba Cloud Go SDK defaults to HTTP. Billing API signatures must
	// never be sent over plaintext, so set HTTPS explicitly on every request.
	req.SetScheme(requests.HTTPS)
	req.BillingCycle = billingMonth
	req.PageNum = requests.NewInteger(pageNumber)
	req.PageSize = requests.NewInteger(aliyunCloudBillPageSize)
	req.IsHideZeroCharge = requests.NewBoolean(true)
	return req
}

func newAliyunCloudBillingDetailRequest(billingMonth string, pageNumber int) *bssopenapi.QueryBillRequest {
	req := bssopenapi.CreateQueryBillRequest()
	// The old Alibaba Cloud Go SDK defaults to HTTP. Keep detailed billing
	// requests on HTTPS as well, because RPC request signatures are included in
	// the request URL.
	req.SetScheme(requests.HTTPS)
	req.BillingCycle = billingMonth
	req.PageNum = requests.NewInteger(pageNumber)
	req.PageSize = requests.NewInteger(aliyunCloudBillPageSize)
	req.IsHideZeroCharge = requests.NewBoolean(true)
	return req
}

func newAliyunCloudBillingDailyDateRequest(billingMonth, billingDate, nextToken string) *bssopenapi.DescribeInstanceBillRequest {
	req := bssopenapi.CreateDescribeInstanceBillRequest()
	// The legacy SDK defaults to HTTP. This call includes request signatures,
	// so it must always use HTTPS.
	req.SetScheme(requests.HTTPS)
	req.BillingCycle = billingMonth
	req.BillingDate = billingDate
	req.Granularity = "DAILY"
	req.MaxResults = requests.NewInteger(aliyunCloudBillPageSize)
	req.IsHideZeroCharge = requests.NewBoolean(true)
	req.NextToken = strings.TrimSpace(nextToken)
	return req
}

// aliyunCloudBillingMonthDays returns all settled calendar days for an
// accounting month. For the current month it stops at the current Shanghai
// date so the provider is never queried for future days.
func aliyunCloudBillingMonthDays(billingMonth string, now time.Time) ([]string, error) {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return nil, fmt.Errorf("加载上海时区失败: %w", err)
	}
	monthStart, err := time.ParseInLocation("2006-01", strings.TrimSpace(billingMonth), location)
	if err != nil || monthStart.Format("2006-01") != strings.TrimSpace(billingMonth) {
		return nil, fmt.Errorf("账期格式应为 YYYY-MM")
	}
	today := now.In(location)
	currentMonthStart := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, location)
	if monthStart.After(currentMonthStart) {
		return nil, fmt.Errorf("账期不能晚于当前月份")
	}
	lastDay := monthStart.AddDate(0, 1, -1)
	if monthStart.Equal(currentMonthStart) {
		lastDay = time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, location)
	}
	days := make([]string, 0, lastDay.Day())
	for day := monthStart; !day.After(lastDay); day = day.AddDate(0, 0, 1) {
		days = append(days, day.Format("2006-01-02"))
	}
	return days, nil
}

func wrapAliyunCloudBillingRequestError(err error) error {
	return wrapAliyunCloudBillingRequestErrorFor("查询阿里云实例账单失败", err)
}

func wrapAliyunCloudBillingDetailRequestError(err error) error {
	return wrapAliyunCloudBillingRequestErrorFor("查询阿里云详细账单失败", err)
}

func wrapAliyunCloudBillingRequestErrorFor(operation string, err error) error {
	var requestError *url.Error
	if errors.As(err, &requestError) && requestError.Err != nil {
		return fmt.Errorf("%s: 连接阿里云账单服务失败: %w", operation, requestError.Err)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

type tencentCloudBillingProvider struct {
	maxRecords int
	limiter    *rate.Limiter
}

func newTencentCloudBillingProvider(maxRecords int) *tencentCloudBillingProvider {
	// DescribeBillResourceSummary allows at most 5 QPS. Stay below that limit
	// for every request, including different months and cloud accounts.
	return &tencentCloudBillingProvider{
		maxRecords: maxRecords,
		limiter:    rate.NewLimiter(rate.Every(tencentCloudBillRequestInterval), 1),
	}
}

func (p *tencentCloudBillingProvider) Fetch(ctx context.Context, account *CloudAccount, billingMonth string) (*CloudBillingFetchResult, error) {
	client, err := newTencentCloudBillingClient(account)
	if err != nil {
		return nil, fmt.Errorf("创建腾讯云账单客户端失败: %w", err)
	}

	records := make([]*CloudBillRecord, 0)
	offset := uint64(0)
	requestID := ""
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		req := tencentbilling.NewDescribeBillResourceSummaryRequest()
		req.Month = tencentcommon.StringPtr(billingMonth)
		req.Offset = tencentcommon.Uint64Ptr(offset)
		req.Limit = tencentcommon.Uint64Ptr(tencentCloudBillPageSize)
		req.NeedRecordNum = tencentcommon.Int64Ptr(1)

		var resp *tencentbilling.DescribeBillResourceSummaryResponse
		err := retryTencentCloudBillingRequest(ctx, func() error {
			if p.limiter == nil {
				return fmt.Errorf("腾讯云账单限流器未初始化")
			}
			if err := p.limiter.Wait(ctx); err != nil {
				return fmt.Errorf("等待腾讯云账单接口请求配额失败: %w", err)
			}
			var requestErr error
			resp, requestErr = client.DescribeBillResourceSummaryWithContext(ctx, req)
			return requestErr
		})
		if err != nil {
			return nil, fmt.Errorf("查询腾讯云资源账单失败: %w", err)
		}
		if resp == nil || resp.Response == nil {
			return nil, fmt.Errorf("查询腾讯云资源账单失败: 返回为空")
		}
		requestID = tencentStringValue(resp.Response.RequestId)
		if total := tencentInt64Value(resp.Response.Total); total > int64(p.maxRecords) {
			return nil, fmt.Errorf("腾讯云账单共 %d 条，超过单次同步上限 %d；请改用 COS 账单存储后再导入", total, p.maxRecords)
		}

		items := resp.Response.ResourceSummarySet
		for index, item := range items {
			if item == nil {
				continue
			}
			resourceID := tencentStringValue(item.ResourceId)
			sourceID := fmt.Sprintf("%s:%s:%s:%d", cloudBillingFirstNonEmpty(resourceID, tencentStringValue(item.OrderId)), tencentStringValue(item.ActionTypeName), tencentStringValue(item.PayTime), offset+uint64(index))
			amount := cloudBillingParseAmount(tencentStringValue(item.RealTotalCost))
			originalAmount := cloudBillingParseAmount(tencentStringValue(item.TotalCost))
			record := &CloudBillRecord{
				CloudAccountID: account.ID,
				Provider:       CloudBillingProviderTencent,
				BillingMonth:   cloudBillingFirstNonEmpty(tencentStringValue(item.BillMonth), billingMonth),
				PaymentTime:    tencentStringValue(item.PayTime),
				SourceRecordID: sourceID,
				ProductCode:    cloudBillingFirstNonEmpty(tencentStringValue(item.ProductCode), tencentStringValue(item.BusinessCode)),
				ProductName:    cloudBillingFirstNonEmpty(tencentStringValue(item.BusinessCodeName), tencentStringValue(item.ProductCodeName)),
				ProductType:    tencentStringValue(item.ProductCodeName),
				Region:         strconv.FormatInt(tencentInt64Value(item.RegionId), 10),
				RegionName:     tencentStringValue(item.RegionName),
				ResourceID:     resourceID,
				ResourceName:   tencentStringValue(item.ResourceName),
				BillingItem:    tencentStringValue(item.ConfigDesc),
				PaymentMode:    tencentStringValue(item.PayModeName),
				ChargeType:     tencentStringValue(item.ActionTypeName),
				ProjectName:    tencentStringValue(item.ProjectName),
				Currency:       "CNY",
				Amount:         amount,
				OriginalAmount: originalAmount,
				DiscountAmount: maxCloudBillAmount(originalAmount-amount, 0),
				CashAmount:     cloudBillingParseAmount(tencentStringValue(item.CashPayAmount)),
				UsageStartTime: tencentStringValue(item.FeeBeginTime),
				UsageEndTime:   tencentStringValue(item.FeeEndTime),
				RawPayload:     cloudBillingJSON(item),
			}
			record.RecordKey = cloudBillRecordKey(record)
			records = append(records, record)
		}

		if len(records) > p.maxRecords {
			return nil, fmt.Errorf("腾讯云账单超过单次同步上限 %d；请改用 COS 账单存储后再导入", p.maxRecords)
		}
		if len(items) == 0 || len(items) < tencentCloudBillPageSize ||
			(resp.Response.Total != nil && *resp.Response.Total >= 0 && offset+uint64(len(items)) >= uint64(*resp.Response.Total)) {
			break
		}
		offset += uint64(len(items))
	}

	return &CloudBillingFetchResult{Records: records, RequestID: requestID}, nil
}

func newTencentCloudBillingClient(account *CloudAccount) (*tencentbilling.Client, error) {
	if account == nil {
		return nil, fmt.Errorf("腾讯云账号不能为空")
	}
	credential := tencentcommon.NewCredential(account.AccessKey, account.SecretKey)
	return tencentbilling.NewClient(credential, "", newTencentCloudBillingClientProfile())
}

func newTencentCloudBillingClientProfile() *profile.ClientProfile {
	clientProfile := profile.NewClientProfile()
	clientProfile.HttpProfile.Endpoint = "billing.tencentcloudapi.com"
	return clientProfile
}

func retryTencentCloudBillingRequest(ctx context.Context, request func() error) error {
	return retryTencentCloudBillingRequestWithWait(ctx, request, waitForTencentCloudBillingRetry)
}

func retryTencentCloudBillingRequestWithWait(
	ctx context.Context,
	request func() error,
	wait func(context.Context, time.Duration) error,
) error {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := request()
		if err == nil || !isTencentCloudBillingRetryableError(err) || attempt >= tencentCloudBillRetryTimes {
			return err
		}
		if err := wait(ctx, tencentCloudBillRetryInitialDelay<<attempt); err != nil {
			return err
		}
	}
}

func isTencentCloudBillingRetryableError(err error) bool {
	var sdkError *tencenterrors.TencentCloudSDKError
	if !errors.As(err, &sdkError) {
		return false
	}
	switch strings.TrimSpace(sdkError.Code) {
	case "FailedOperation.SummaryDataNotReady", "RequestLimitExceeded":
		return true
	default:
		return false
	}
}

func waitForTencentCloudBillingRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func cloudBillRecordKey(record *CloudBillRecord) string {
	if record != nil && strings.EqualFold(strings.TrimSpace(record.Provider), CloudBillingProviderAmap) && record.AmapBillingSourceID > 0 {
		return amapBillingRecordKey(record)
	}
	parts := []string{
		strconv.FormatUint(uint64(record.CloudAccountID), 10),
		record.Provider,
		record.BillingMonth,
		record.SourceRecordID,
		record.ProductCode,
		record.ResourceID,
		record.BillingItem,
		record.UsageStartTime,
		record.UsageEndTime,
		strconv.FormatFloat(record.Amount, 'f', 8, 64),
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(sum[:])
}

func cloudBillingJSON(value interface{}) string {
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return string(data)
}

func cloudBillingParseAmount(value string) float64 {
	parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil {
		return 0
	}
	return parsed
}

func normalizeCloudBillCurrency(value string) string {
	value = strings.ToUpper(strings.TrimSpace(value))
	if value == "" {
		return "CNY"
	}
	return value
}

func tencentStringValue(value *string) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(*value)
}

func tencentInt64Value(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func cloudBillingFirstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func maxCloudBillAmount(left, right float64) float64 {
	if left > right {
		return left
	}
	return right
}
