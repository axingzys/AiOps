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
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package asset

import (
	"time"

	"gorm.io/gorm"
)

const (
	// AliyunBillDetailSourceQueryBill contains a detail line returned by the
	// BSS OpenAPI QueryBill API. Its time range means bill/usage period.
	AliyunBillDetailSourceQueryBill = "query_bill"
	// AliyunBillDetailSourceOrderDetail contains an order returned by
	// GetOrderDetail. Its time range means the purchased service period.
	AliyunBillDetailSourceOrderDetail = "order_detail"
	// AliyunBillDetailSourceOSSDetailFile contains an explicitly selected
	// Alibaba Cloud OSS billing-detail file. It remains a separate provenance
	// from an interactive API result.
	AliyunBillDetailSourceOSSDetailFile = "oss_detail_file"

	// AliyunBillDetailPeriodBillingUsage distinguishes a bill/usage time window
	// from an order service period, so consumers never label it inaccurately.
	AliyunBillDetailPeriodBillingUsage = "billing_usage"
	AliyunBillDetailPeriodService      = "service"

	// AliyunBillDetailStageStatusStaged means a provider payload has been
	// durably retained but has not passed the local integrity checks yet.
	AliyunBillDetailStageStatusStaged = "staged"
	// AliyunBillDetailStageStatusValidated means the detail's identifiers and
	// supplied time fields are internally consistent. It is still only staged
	// data and does not alter a CloudBillRecord snapshot.
	AliyunBillDetailStageStatusValidated = "validated"
	// AliyunBillDetailStageStatusRejected means the raw payload was retained but
	// must not be used for enrichment because validation failed.
	AliyunBillDetailStageStatusRejected = "rejected"
)

// AliyunBillDetailStage stores an independently validated Alibaba Cloud detail
// payload before any future enrichment code considers it for display. It has no
// foreign key to CloudBillRecord because resource bill snapshots are replaced on
// every successful sync. SourceKey is instead a stable account/month/provider
// identity and all matching must be explicit.
//
// Amount fields are intentionally absent: this table is for provenance and
// timing enrichment only. It must never become a second source of financial
// totals or mutate the existing monthly summary snapshot as a side effect.
type AliyunBillDetailStage struct {
	gorm.Model
	CloudAccountID uint   `gorm:"column:cloud_account_id;not null;index:idx_aliyun_bill_detail_scope;index:idx_aliyun_bill_detail_identity" json:"cloudAccountId"`
	BillingMonth   string `gorm:"column:billing_month;type:char(7);not null;index:idx_aliyun_bill_detail_scope;index:idx_aliyun_bill_detail_identity" json:"billingMonth"`
	SourceType     string `gorm:"column:source_type;type:varchar(32);not null;index:idx_aliyun_bill_detail_scope" json:"sourceType"`
	// SourceKey is a SHA-256 fingerprint of account, billing month, source
	// type and a stable detail identity. QueryBill uses provider record/sub-order
	// IDs; OSS detail files use SourceLineKey because several file rows can
	// legitimately share one order number. It is the idempotency key for staging
	// and never uses a paginated API page/index value.
	SourceKey string `gorm:"column:source_key;type:char(64);not null;uniqueIndex:uk_aliyun_bill_detail_source_key" json:"sourceKey"`

	// ProviderRecordID is QueryBill.RecordID for a detailed bill line, or the
	// order identifier for an order-detail result. It is deliberately separate
	// from CloudBillRecord.SourceRecordID, which currently includes page/index
	// diagnostics and is not stable across refreshed snapshots.
	ProviderRecordID     string `gorm:"column:provider_record_id;type:varchar(255);not null;index:idx_aliyun_bill_detail_identity" json:"providerRecordId"`
	OrderID              string `gorm:"column:order_id;type:varchar(255);index:idx_aliyun_bill_detail_order_id" json:"orderId,omitempty"`
	SubOrderID           string `gorm:"column:sub_order_id;type:varchar(255);index:idx_aliyun_bill_detail_identity" json:"subOrderId,omitempty"`
	PaymentTransactionID string `gorm:"column:payment_transaction_id;type:varchar(255);index:idx_aliyun_bill_detail_payment_transaction_id" json:"paymentTransactionId,omitempty"`
	ResourceID           string `gorm:"column:resource_id;type:varchar(255);index:idx_aliyun_bill_detail_resource_id" json:"resourceId,omitempty"`
	ProductCode          string `gorm:"column:product_code;type:varchar(100);index:idx_aliyun_bill_detail_product_code" json:"productCode,omitempty"`
	ProductType          string `gorm:"column:product_type;type:varchar(255)" json:"productType,omitempty"`
	BillingItem          string `gorm:"column:billing_item;type:varchar(255)" json:"billingItem,omitempty"`
	BillingItemCode      string `gorm:"column:billing_item_code;type:varchar(255)" json:"billingItemCode,omitempty"`
	PaymentMode          string `gorm:"column:payment_mode;type:varchar(100)" json:"paymentMode,omitempty"`

	// OSS provenance is separate from API provenance. It lets an operator audit
	// exactly which immutable object and CSV row supplied a timing field, even
	// when the provider's RecordID is blank or shared by multiple rows.
	OSSImportID      *uint  `gorm:"column:oss_import_id;index:idx_aliyun_bill_detail_oss_import" json:"ossImportId,omitempty"`
	SourceObjectKey  string `gorm:"column:source_object_key;type:varchar(1024)" json:"sourceObjectKey,omitempty"`
	SourceObjectETag string `gorm:"column:source_object_etag;type:varchar(255)" json:"sourceObjectEtag,omitempty"`
	SourceLineNumber int    `gorm:"column:source_line_number" json:"sourceLineNumber,omitempty"`
	SourceLineKey    string `gorm:"column:source_line_key;type:char(64);index:idx_aliyun_bill_detail_source_line_key" json:"sourceLineKey,omitempty"`
	SourceAccountUID string `gorm:"column:source_account_uid;type:varchar(64);index:idx_aliyun_bill_detail_source_account_uid" json:"sourceAccountUid,omitempty"`

	// PeriodKind is derived from SourceType. QueryBill reports a billing/usage
	// range while GetOrderDetail reports a service range.
	PeriodKind        string `gorm:"column:period_kind;type:varchar(32);not null" json:"periodKind"`
	PaymentTime       string `gorm:"column:payment_time;type:varchar(40);index:idx_aliyun_bill_detail_payment_time" json:"paymentTime,omitempty"`
	UsageStartTime    string `gorm:"column:usage_start_time;type:varchar(40)" json:"usageStartTime,omitempty"`
	UsageEndTime      string `gorm:"column:usage_end_time;type:varchar(40)" json:"usageEndTime,omitempty"`
	ServicePeriod     string `gorm:"column:service_period;type:varchar(255)" json:"servicePeriod,omitempty"`
	ServicePeriodUnit string `gorm:"column:service_period_unit;type:varchar(32)" json:"servicePeriodUnit,omitempty"`

	ProviderRequestID string    `gorm:"column:provider_request_id;type:varchar(255)" json:"providerRequestId,omitempty"`
	PayloadSHA256     string    `gorm:"column:payload_sha256;type:char(64);index:idx_aliyun_bill_detail_payload_sha256" json:"payloadSha256,omitempty"`
	RawPayload        string    `gorm:"column:raw_payload;type:longtext" json:"-"`
	ObservedAt        time.Time `gorm:"column:observed_at;not null;index:idx_aliyun_bill_detail_observed_at" json:"observedAt"`

	ValidationStatus string     `gorm:"column:validation_status;type:varchar(32);not null;index:idx_aliyun_bill_detail_validation_status" json:"validationStatus"`
	ValidationError  string     `gorm:"column:validation_error;type:varchar(1000)" json:"validationError,omitempty"`
	ValidatedAt      *time.Time `gorm:"column:validated_at" json:"validatedAt,omitempty"`
}

func (AliyunBillDetailStage) TableName() string {
	return "aliyun_bill_detail_stages"
}

type AliyunBillDetailStageQuery struct {
	CloudAccountID   uint
	BillingMonth     string
	SourceType       string
	ValidationStatus string
	Page             int
	PageSize         int
}
