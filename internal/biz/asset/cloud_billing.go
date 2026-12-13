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
	"time"

	"gorm.io/gorm"
)

const (
	CloudBillingProviderAliyun  = "aliyun"
	CloudBillingProviderTencent = "tencent"

	CloudBillSyncTriggerManual    = "manual"
	CloudBillSyncTriggerScheduled = "scheduled"
	// CloudBillSyncTriggerScheduledDaily and
	// CloudBillSyncTriggerScheduledMonthly distinguish the two durable
	// automatic policies in the audit trail. Keep the legacy "scheduled"
	// value so historical job rows remain readable.
	CloudBillSyncTriggerScheduledDaily   = "scheduled_daily"
	CloudBillSyncTriggerScheduledMonthly = "scheduled_monthly"
	// CloudBillSyncTriggerManualAliyunDetail is an explicitly requested
	// QueryBill detailed-bill validation. It never replaces the regular
	// resource-bill snapshot.
	CloudBillSyncTriggerManualAliyunDetail = "manual_aliyun_detail"
	// CloudBillSyncTriggerManualAliyunBillDate is an explicit per-day
	// DescribeInstanceBill lookup. It enriches only a resource bill's billing
	// date/range and never changes its financial snapshot or invents a time of
	// day.
	CloudBillSyncTriggerManualAliyunBillDate = "manual_aliyun_bill_date"
	// CloudBillSyncTriggerManualAliyunOSSDetail identifies a user-selected OSS
	// bill-detail import. It only enriches blank timing fields and never
	// replaces the regular resource-bill snapshot.
	CloudBillSyncTriggerManualAliyunOSSDetail = "manual_aliyun_oss_detail"
	// CloudBillSyncTriggerManualAmap identifies an explicitly requested,
	// read-only Amap console billing collection. It is kept distinct from the
	// cloud-account path because Amap is an API/SaaS source, not a cloud
	// resource account.
	CloudBillSyncTriggerManualAmap = "manual_amap"

	CloudBillSyncStatusRunning = "running"
	CloudBillSyncStatusSuccess = "success"
	CloudBillSyncStatusFailed  = "failed"
	CloudBillSyncStatusSkipped = "skipped"
)

// CloudBillRecord is the normalized resource-level bill kept locally after a
// provider sync. Amount values use the provider's currency and are only summed
// together when the currency is the same.
type CloudBillRecord struct {
	gorm.Model
	CloudAccountID uint `gorm:"not null;index:idx_cloud_bill_account_month" json:"cloudAccountId"`
	// AmapBillingSourceID is set only for Amap console records. CloudAccountID
	// remains zero for those rows so a SaaS cost can never be mistaken for a
	// managed cloud account or host-import source.
	AmapBillingSourceID uint   `gorm:"column:amap_billing_source_id;not null;default:0;index:idx_cloud_bill_amap_source_month" json:"amapBillingSourceId,omitempty"`
	Provider            string `gorm:"type:varchar(32);not null;index:idx_cloud_bill_provider_month" json:"provider"`
	BillingMonth        string `gorm:"type:char(7);not null;index:idx_cloud_bill_account_month;index:idx_cloud_bill_amap_source_month;index:idx_cloud_bill_provider_month" json:"billingMonth"`
	BillingDate         string `gorm:"type:char(10);index" json:"billingDate,omitempty"`
	// BillingDateEnd and BillingDateCount retain the date span returned by
	// Alibaba Cloud's DAILY resource-bill API. BillingDate remains the first
	// bill date for backwards compatibility. These fields deliberately have
	// date—not datetime—granularity.
	BillingDateEnd   string `gorm:"column:billing_date_end;type:char(10)" json:"billingDateEnd,omitempty"`
	BillingDateCount int    `gorm:"column:billing_date_count;not null;default:0" json:"billingDateCount,omitempty"`
	// PaymentTime is the provider's settlement/charge timestamp. It is kept
	// separate from BillingMonth because a prepaid order may be charged in a
	// different month from the accounting period it belongs to.
	PaymentTime string `gorm:"column:payment_time;type:varchar(40);index" json:"paymentTime,omitempty"`
	// ProviderRecordID and SubOrderID retain stable Alibaba Cloud source keys.
	// SourceRecordID may include a pagination suffix for snapshot uniqueness, so
	// it must not be used when a separately fetched detailed bill is matched.
	ProviderRecordID string `gorm:"column:provider_record_id;type:varchar(255);index" json:"providerRecordId,omitempty"`
	SubOrderID       string `gorm:"column:sub_order_id;type:varchar(255);index" json:"subOrderId,omitempty"`
	RecordKey        string `gorm:"type:char(64);not null;uniqueIndex:uk_cloud_bill_record_key" json:"-"`
	SourceRecordID   string `gorm:"type:varchar(255);index" json:"sourceRecordId,omitempty"`

	ProductCode  string `gorm:"type:varchar(100);index" json:"productCode,omitempty"`
	ProductName  string `gorm:"type:varchar(255);index" json:"productName,omitempty"`
	ProductType  string `gorm:"type:varchar(255)" json:"productType,omitempty"`
	Region       string `gorm:"type:varchar(100);index" json:"region,omitempty"`
	RegionName   string `gorm:"type:varchar(255)" json:"regionName,omitempty"`
	ResourceID   string `gorm:"type:varchar(255);index" json:"resourceId,omitempty"`
	ResourceName string `gorm:"type:varchar(255)" json:"resourceName,omitempty"`
	BillingItem  string `gorm:"type:varchar(255)" json:"billingItem,omitempty"`
	PaymentMode  string `gorm:"type:varchar(100);index" json:"paymentMode,omitempty"`
	ChargeType   string `gorm:"type:varchar(255)" json:"chargeType,omitempty"`
	ProjectName  string `gorm:"type:varchar(255)" json:"projectName,omitempty"`
	CostCenter   string `gorm:"column:cost_center;type:varchar(255)" json:"costCenter,omitempty"`
	// DataQualityStatus describes the scope supplied by an external source.
	// Amap's first supported console endpoint can be an incremental/latest
	// charge feed, so its rows must never imply a complete monthly snapshot
	// unless the collector positively proved pagination/coverage.
	DataQualityStatus  string `gorm:"column:data_quality_status;type:varchar(32)" json:"dataQualityStatus,omitempty"`
	DataQualityMessage string `gorm:"column:data_quality_message;type:varchar(500)" json:"dataQualityMessage,omitempty"`
	// Usage and package fields are populated only when the authorized SaaS
	// response provides them explicitly. They are informational and are never
	// added to financial amount aggregates.
	UsageQuantity     float64 `gorm:"column:usage_quantity;type:decimal(24,8);not null;default:0" json:"usageQuantity,omitempty"`
	UsageUnit         string  `gorm:"column:usage_unit;type:varchar(64)" json:"usageUnit,omitempty"`
	FreeQuota         float64 `gorm:"column:free_quota;type:decimal(24,8);not null;default:0" json:"freeQuota,omitempty"`
	DeductionQuantity float64 `gorm:"column:deduction_quantity;type:decimal(24,8);not null;default:0" json:"deductionQuantity,omitempty"`
	BalanceAmount     float64 `gorm:"column:balance_amount;type:decimal(20,8);not null;default:0" json:"balanceAmount,omitempty"`
	PackageName       string  `gorm:"column:package_name;type:varchar(255)" json:"packageName,omitempty"`
	Currency          string  `gorm:"type:varchar(16);not null;default:'CNY'" json:"currency"`

	Amount         float64 `gorm:"type:decimal(20,8);not null;default:0" json:"amount"`
	OriginalAmount float64 `gorm:"type:decimal(20,8);not null;default:0" json:"originalAmount"`
	DiscountAmount float64 `gorm:"type:decimal(20,8);not null;default:0" json:"discountAmount"`
	CashAmount     float64 `gorm:"type:decimal(20,8);not null;default:0" json:"cashAmount"`
	UsageStartTime string  `gorm:"type:varchar(40)" json:"usageStartTime,omitempty"`
	UsageEndTime   string  `gorm:"type:varchar(40)" json:"usageEndTime,omitempty"`
	// ServicePeriod is a provider-declared duration. It is intentionally kept
	// separate from UsageStart/UsageEnd because a duration alone is not an
	// exact service calendar period.
	ServicePeriod     string `gorm:"column:service_period;type:varchar(64)" json:"servicePeriod,omitempty"`
	ServicePeriodUnit string `gorm:"column:service_period_unit;type:varchar(32)" json:"servicePeriodUnit,omitempty"`

	HostID     *uint     `gorm:"index" json:"hostId,omitempty"`
	RawPayload string    `gorm:"type:longtext" json:"-"`
	SyncedAt   time.Time `gorm:"not null;index" json:"syncedAt"`

	// Populated for read APIs only; neither field is persisted.
	AccountName string `gorm:"-" json:"accountName,omitempty"`
	HostName    string `gorm:"-" json:"hostName,omitempty"`
}

func (CloudBillRecord) TableName() string {
	return "cloud_bill_records"
}

// CloudBillSyncJob keeps a durable audit trail for manual and scheduled bill
// imports. It never stores provider credentials or raw API errors containing
// sensitive information.
type CloudBillSyncJob struct {
	gorm.Model
	CloudAccountID      uint       `gorm:"not null;index:idx_cloud_bill_sync_account_month" json:"cloudAccountId"`
	AmapBillingSourceID uint       `gorm:"column:amap_billing_source_id;not null;default:0;index:idx_cloud_bill_sync_amap_source_month" json:"amapBillingSourceId,omitempty"`
	Provider            string     `gorm:"type:varchar(32);not null;index" json:"provider"`
	BillingMonth        string     `gorm:"type:char(7);not null;index:idx_cloud_bill_sync_account_month;index:idx_cloud_bill_sync_amap_source_month" json:"billingMonth"`
	TriggerType         string     `gorm:"type:varchar(32);not null" json:"triggerType"`
	Status              string     `gorm:"type:varchar(32);not null;index" json:"status"`
	RecordCount         int64      `gorm:"not null;default:0" json:"recordCount"`
	StartedAt           time.Time  `gorm:"not null" json:"startedAt"`
	FinishedAt          *time.Time `json:"finishedAt,omitempty"`
	ErrorMessage        string     `gorm:"type:varchar(1000)" json:"errorMessage,omitempty"`
	RequestID           string     `gorm:"type:varchar(255)" json:"requestId,omitempty"`

	// Populated for read APIs only.
	AccountName string `gorm:"-" json:"accountName,omitempty"`
}

func (CloudBillSyncJob) TableName() string {
	return "cloud_bill_sync_jobs"
}

type CloudBillQuery struct {
	BillingMonth string
	Provider     string
	AccountID    uint
	AmapSourceID uint
	Product      string
	Region       string
	Keyword      string
	MatchStatus  string // all, matched, unmatched
	// IncludeTencentZero is used only by the resource-bill list. Tencent Cloud
	// commonly returns many zero-payable line items, so those rows are hidden by
	// default without deleting or otherwise changing the stored source data.
	IncludeTencentZero bool
	Page               int
	PageSize           int
}

type CloudBillSyncJobQuery struct {
	BillingMonth string
	AccountID    uint
	AmapSourceID uint
	Status       string
	Page         int
	PageSize     int
}

type CloudBillOverviewAggregate struct {
	TotalAmount        float64
	OriginalAmount     float64
	DiscountAmount     float64
	CashAmount         float64
	RecordCount        int64
	AccountCount       int64
	MatchedRecordCount int64
	MatchedAmount      float64
	LatestSyncedAt     *time.Time
}

type CloudBillOverviewVO struct {
	BillingMonth         string  `json:"billingMonth"`
	Currency             string  `json:"currency"`
	TotalAmount          float64 `json:"totalAmount"`
	OriginalAmount       float64 `json:"originalAmount"`
	DiscountAmount       float64 `json:"discountAmount"`
	CashAmount           float64 `json:"cashAmount"`
	PreviousAmount       float64 `json:"previousAmount"`
	MonthOverMonth       float64 `json:"monthOverMonth"`
	RecordCount          int64   `json:"recordCount"`
	AccountCount         int64   `json:"accountCount"`
	MatchedRecordCount   int64   `json:"matchedRecordCount"`
	MatchedAmount        float64 `json:"matchedAmount"`
	UnmatchedRecordCount int64   `json:"unmatchedRecordCount"`
	UnmatchedAmount      float64 `json:"unmatchedAmount"`
	LatestSyncedAt       string  `json:"latestSyncedAt,omitempty"`
}

type CloudBillBreakdown struct {
	Dimension      string  `json:"dimension"`
	Key            string  `json:"key"`
	Name           string  `json:"name"`
	Amount         float64 `json:"amount"`
	OriginalAmount float64 `json:"originalAmount"`
	DiscountAmount float64 `json:"discountAmount"`
	RecordCount    int64   `json:"recordCount"`
}

type CloudBillSyncRequest struct {
	AccountIDs     []uint `json:"accountIds"`
	BillingMonth   string `json:"billingMonth"`
	BackfillMonths int    `json:"backfillMonths"`
	// LockLeaseTTL is internal scheduler metadata. It is deliberately excluded
	// from the API request so callers cannot weaken account/month exclusion.
	LockLeaseTTL time.Duration `json:"-"`
}

type CloudBillSyncResult struct {
	Jobs         []*CloudBillSyncJob `json:"jobs"`
	SuccessCount int                 `json:"successCount"`
	FailedCount  int                 `json:"failedCount"`
	SkippedCount int                 `json:"skippedCount"`
}

// AmapBillingSyncRequest selects Amap billing sources and accounting months.
// It follows the existing cloud-billing backfill semantics, but accepts source
// IDs rather than CloudAccount IDs because Amap does not participate in host
// discovery or cloud resource import.
type AmapBillingSyncRequest struct {
	SourceIDs      []uint        `json:"sourceIds"`
	BillingMonth   string        `json:"billingMonth"`
	BackfillMonths int           `json:"backfillMonths"`
	LockLeaseTTL   time.Duration `json:"-"`
}

// AliyunBillTimingEnrichment carries only non-financial fields from a
// separately validated Alibaba Cloud detailed bill. It intentionally excludes
// amounts so detailed-bill ingestion cannot alter dashboard totals.
type AliyunBillTimingEnrichment struct {
	ProviderRecordID  string
	SubOrderID        string
	ResourceID        string
	ProductCode       string
	PaymentTime       string
	UsageStartTime    string
	UsageEndTime      string
	ServicePeriod     string
	ServicePeriodUnit string
}

// AliyunBillOSSDetailTimingEnrichment is derived from a staged OSS detail
// line. Unlike QueryBill, an OSS file provides a resource ID, so it may use a
// separately audited, resource-level conservative matcher. It has no amount
// fields by design.
type AliyunBillOSSDetailTimingEnrichment struct {
	SourceLineKey     string
	ProviderRecordID  string
	SubOrderID        string
	ResourceID        string
	ProductCode       string
	ProductType       string
	BillingItem       string
	BillingItemCode   string
	PaymentMode       string
	PaymentTime       string
	UsageStartTime    string
	UsageEndTime      string
	ServicePeriod     string
	ServicePeriodUnit string
}

// AliyunBillTimingApplyResult describes an explicit, conservative enrichment
// attempt. Ambiguous and unmatched detail rows are left untouched.
type AliyunBillTimingApplyResult struct {
	MatchedCount        int `json:"matchedCount"`
	AppliedCount        int `json:"appliedCount"`
	AlreadyPresentCount int `json:"alreadyPresentCount"`
	UnmatchedCount      int `json:"unmatchedCount"`
	AmbiguousCount      int `json:"ambiguousCount"`
	NoTimingCount       int `json:"noTimingCount"`
}

// AliyunBillDateEnrichment is a resource-level line returned by
// DescribeInstanceBill with Granularity=DAILY. It intentionally contains no
// financial fields: the normal monthly snapshot remains the sole source for
// all costs.
type AliyunBillDateEnrichment struct {
	ResourceID  string
	ProductCode string
	ProductType string
	BillingItem string
	PaymentMode string
	ChargeType  string
	Region      string
	RegionName  string
	BillingDate string
}

// AliyunBillDateApplyResult describes a conservative billing-date enrichment.
// Counts describe resource rows except Unmatched/Ambiguous/InvalidDate, which
// describe provider detail lines that could not be used.
type AliyunBillDateApplyResult struct {
	MatchedCount        int `json:"matchedCount"`
	AppliedCount        int `json:"appliedCount"`
	AlreadyPresentCount int `json:"alreadyPresentCount"`
	UnmatchedCount      int `json:"unmatchedCount"`
	AmbiguousCount      int `json:"ambiguousCount"`
	InvalidDateCount    int `json:"invalidDateCount"`
}
