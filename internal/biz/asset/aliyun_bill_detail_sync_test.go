package asset

import "testing"

func TestAliyunBillDetailAmountsMatchUsesSmallRoundingTolerance(t *testing.T) {
	if !aliyunBillDetailAmountsMatch(100.00, 100.009) {
		t.Fatal("expected a sub-cent rounding difference to match")
	}
	if aliyunBillDetailAmountsMatch(100.00, 100.02) {
		t.Fatal("expected a two-cent difference to fail validation")
	}
}

func TestAliyunBillTimingEnrichmentPreservesOnlyTimingFields(t *testing.T) {
	enrichment := aliyunBillTimingEnrichment(&AliyunBillDetailStage{
		ProviderRecordID:  "record-1",
		SubOrderID:        "sub-1",
		ResourceID:        "i-example",
		ProductCode:       "ecs",
		PaymentTime:       "2026-07-10 23:35:15",
		UsageStartTime:    "2026-07-10 23:35:14",
		UsageEndTime:      "2027-01-10 23:35:14",
		ServicePeriod:     "6",
		ServicePeriodUnit: "Month",
	})
	if enrichment.ProviderRecordID != "record-1" || enrichment.UsageEndTime != "2027-01-10 23:35:14" || enrichment.ServicePeriodUnit != "Month" {
		t.Fatalf("unexpected enrichment: %#v", enrichment)
	}
}

func TestAliyunBillDetailTimingWasNotAppliedOnlyForNoSafeWrite(t *testing.T) {
	if !aliyunBillDetailTimingWasNotApplied(&AliyunBillTimingApplyResult{UnmatchedCount: 3}) {
		t.Fatal("unmatched timing details should be reported as not applied")
	}
	if aliyunBillDetailTimingWasNotApplied(&AliyunBillTimingApplyResult{AlreadyPresentCount: 2, UnmatchedCount: 3}) {
		t.Fatal("already-present timing should remain a successful validation result")
	}
	if aliyunBillDetailTimingWasNotApplied(&AliyunBillTimingApplyResult{AppliedCount: 1, AmbiguousCount: 1}) {
		t.Fatal("an applied timing field should remain a successful fill")
	}
}
