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
	"strings"
	"testing"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
)

func TestNormalizeAliyunBillDetailStageUsesStableProviderIdentity(t *testing.T) {
	observedAt := time.Date(2026, time.September, 1, 3, 10, 0, 0, time.FixedZone("CST", 8*60*60))
	item, err := normalizeAliyunBillDetailStage(&assetbiz.AliyunBillDetailStage{
		CloudAccountID:       8,
		BillingMonth:         " 2026-07 ",
		SourceType:           " QUERY_BILL ",
		ProviderRecordID:     "record-123",
		SubOrderID:           "sub-order-9",
		PaymentTransactionID: "transaction-3",
		ResourceID:           "i-example",
		ProductCode:          "ecs",
		PaymentTime:          "2026-07-10 23:35:15",
		UsageStartTime:       "2026-07-10 23:35:14",
		UsageEndTime:         "2027-01-10 23:35:14",
		ServicePeriod:        "6",
		ServicePeriodUnit:    "Month",
		RawPayload:           " {\"RecordID\":\"record-123\"} ",
		ObservedAt:           observedAt,
	})
	if err != nil {
		t.Fatalf("normalizeAliyunBillDetailStage() error = %v", err)
	}
	if item.SourceKey != aliyunBillDetailSourceKey(8, "2026-07", assetbiz.AliyunBillDetailSourceQueryBill, "record-123", "sub-order-9") {
		t.Fatalf("source key = %q, want stable provider identity key", item.SourceKey)
	}
	if item.PeriodKind != assetbiz.AliyunBillDetailPeriodBillingUsage {
		t.Fatalf("period kind = %q, want %q", item.PeriodKind, assetbiz.AliyunBillDetailPeriodBillingUsage)
	}
	if item.ValidationStatus != assetbiz.AliyunBillDetailStageStatusStaged {
		t.Fatalf("validation status = %q, want %q", item.ValidationStatus, assetbiz.AliyunBillDetailStageStatusStaged)
	}
	if item.PayloadSHA256 == "" || len(item.PayloadSHA256) != 64 {
		t.Fatalf("payload SHA-256 = %q, want a 64 character digest", item.PayloadSHA256)
	}
	if item.ServicePeriod != "6" || item.ServicePeriodUnit != "Month" {
		t.Fatalf("service period = %q %q, want 6 Month", item.ServicePeriod, item.ServicePeriodUnit)
	}
	if !item.ObservedAt.Equal(observedAt.UTC()) {
		t.Fatalf("observed at = %s, want %s", item.ObservedAt, observedAt.UTC())
	}
	status, validationError := validateAliyunBillDetailStage(item)
	if status != assetbiz.AliyunBillDetailStageStatusValidated || validationError != "" {
		t.Fatalf("validateAliyunBillDetailStage() = (%q, %q), want validated", status, validationError)
	}
}

func TestAliyunBillDetailSourceKeySeparatesSubOrdersAndMonths(t *testing.T) {
	base := aliyunBillDetailSourceKey(8, "2026-07", assetbiz.AliyunBillDetailSourceQueryBill, "record-123", "sub-1")
	if base == aliyunBillDetailSourceKey(8, "2026-07", assetbiz.AliyunBillDetailSourceQueryBill, "record-123", "sub-2") {
		t.Fatal("source key must distinguish sub-orders")
	}
	if base == aliyunBillDetailSourceKey(8, "2026-08", assetbiz.AliyunBillDetailSourceQueryBill, "record-123", "sub-1") {
		t.Fatal("source key must distinguish billing months")
	}
	if base == aliyunBillDetailSourceKey(9, "2026-07", assetbiz.AliyunBillDetailSourceQueryBill, "record-123", "sub-1") {
		t.Fatal("source key must distinguish cloud accounts")
	}
}

func TestValidateAliyunBillDetailStageRejectsInconsistentTimeRange(t *testing.T) {
	item, err := normalizeAliyunBillDetailStage(&assetbiz.AliyunBillDetailStage{
		CloudAccountID:   8,
		BillingMonth:     "2026-07",
		SourceType:       assetbiz.AliyunBillDetailSourceQueryBill,
		ProviderRecordID: "record-123",
		UsageStartTime:   "2027-01-10 23:35:14",
		UsageEndTime:     "2026-07-10 23:35:14",
	})
	if err != nil {
		t.Fatalf("normalizeAliyunBillDetailStage() error = %v", err)
	}
	status, validationError := validateAliyunBillDetailStage(item)
	if status != assetbiz.AliyunBillDetailStageStatusRejected {
		t.Fatalf("status = %q, want %q", status, assetbiz.AliyunBillDetailStageStatusRejected)
	}
	if !strings.Contains(validationError, "开始时间") {
		t.Fatalf("validation error = %q, want time-range explanation", validationError)
	}
}

func TestNormalizeAliyunBillDetailStageRejectsMissingStableIdentity(t *testing.T) {
	_, err := normalizeAliyunBillDetailStage(&assetbiz.AliyunBillDetailStage{
		CloudAccountID: 8,
		BillingMonth:   "2026-07",
		SourceType:     assetbiz.AliyunBillDetailSourceQueryBill,
	})
	if err == nil {
		t.Fatal("normalizeAliyunBillDetailStage() error = nil, want missing provider record id error")
	}
}

func TestNormalizeAliyunBillDetailStageAllowsOSSLineIdentityWithoutOrderRecord(t *testing.T) {
	importID := uint(12)
	item, err := normalizeAliyunBillDetailStage(&assetbiz.AliyunBillDetailStage{
		CloudAccountID:   8,
		BillingMonth:     "2026-08",
		SourceType:       assetbiz.AliyunBillDetailSourceOSSDetailFile,
		OSSImportID:      &importID,
		SourceLineKey:    strings.Repeat("a", 64),
		SourceAccountUID: "1234567890123456",
		SourceObjectKey:  "billing/202608/report.csv",
		SourceLineNumber: 2,
		ResourceID:       "i-example",
		ProductCode:      "ecs",
		PaymentTime:      "2026-08-01 10:00:00",
	})
	if err != nil {
		t.Fatalf("normalizeAliyunBillDetailStage() error = %v", err)
	}
	if item.ProviderRecordID != "" || item.SourceKey != aliyunBillOSSDetailSourceKey(8, "2026-08", assetbiz.AliyunBillDetailSourceOSSDetailFile, strings.Repeat("a", 64)) {
		t.Fatalf("unexpected OSS identity: %#v", item)
	}
	status, validationError := validateAliyunBillDetailStage(item)
	if status != assetbiz.AliyunBillDetailStageStatusValidated || validationError != "" {
		t.Fatalf("validate OSS detail = (%q, %q), want validated", status, validationError)
	}
}

func TestValidateAliyunOrderDetailRequiresOrderAndUsesServicePeriod(t *testing.T) {
	item, err := normalizeAliyunBillDetailStage(&assetbiz.AliyunBillDetailStage{
		CloudAccountID:   8,
		BillingMonth:     "2026-07",
		SourceType:       assetbiz.AliyunBillDetailSourceOrderDetail,
		ProviderRecordID: "order-123",
	})
	if err != nil {
		t.Fatalf("normalizeAliyunBillDetailStage() error = %v", err)
	}
	if item.PeriodKind != assetbiz.AliyunBillDetailPeriodService {
		t.Fatalf("period kind = %q, want %q", item.PeriodKind, assetbiz.AliyunBillDetailPeriodService)
	}
	status, validationError := validateAliyunBillDetailStage(item)
	if status != assetbiz.AliyunBillDetailStageStatusRejected || !strings.Contains(validationError, "订单标识") {
		t.Fatalf("validate order detail = (%q, %q), want missing order rejection", status, validationError)
	}
}
