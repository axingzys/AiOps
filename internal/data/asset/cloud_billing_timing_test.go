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
	"testing"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
)

func TestFindAliyunTimingTargetPrefersStableIdentity(t *testing.T) {
	direct := map[string][]int{
		aliyunTimingIdentity("record-1", "sub-1"): {2},
	}
	provider := map[string][]int{"record-1": {2}}
	fallback := map[string][]int{aliyunTimingResourceProductKey("i-1", "ecs"): {0}}

	index, found, ambiguous := findAliyunTimingTarget(assetbiz.AliyunBillTimingEnrichment{
		ProviderRecordID: "record-1",
		SubOrderID:       "sub-1",
		ResourceID:       "i-1",
		ProductCode:      "ecs",
	}, direct, provider, fallback)
	if !found || ambiguous || index != 2 {
		t.Fatalf("stable match = (%d, %t, %t), want (2, true, false)", index, found, ambiguous)
	}
}

func TestFindAliyunTimingTargetOnlyUsesUniqueFallback(t *testing.T) {
	key := aliyunTimingResourceProductKey("i-1", "ecs")
	detail := assetbiz.AliyunBillTimingEnrichment{ResourceID: "i-1", ProductCode: "ecs"}

	index, found, ambiguous := findAliyunTimingTarget(detail, nil, nil, map[string][]int{key: {7}})
	if !found || ambiguous || index != 7 {
		t.Fatalf("unique fallback = (%d, %t, %t), want (7, true, false)", index, found, ambiguous)
	}

	_, found, ambiguous = findAliyunTimingTarget(detail, nil, nil, map[string][]int{key: {7, 8}})
	if found || !ambiguous {
		t.Fatalf("ambiguous fallback = (found=%t, ambiguous=%t), want (false, true)", found, ambiguous)
	}
}

func TestFindAliyunTimingTargetDoesNotFallbackWhenStableIdentityMismatches(t *testing.T) {
	key := aliyunTimingResourceProductKey("i-1", "ecs")
	_, found, ambiguous := findAliyunTimingTarget(assetbiz.AliyunBillTimingEnrichment{
		ProviderRecordID: "detail-record-not-in-summary",
		SubOrderID:       "sub-1",
		ResourceID:       "i-1",
		ProductCode:      "ecs",
	}, nil, nil, map[string][]int{key: {7}})
	if found || ambiguous {
		t.Fatalf("stable identity mismatch must remain unmatched, got (found=%t, ambiguous=%t)", found, ambiguous)
	}
}

func TestMissingAliyunTimingUpdatesNeverOverwritesSummaryValue(t *testing.T) {
	record := &assetbiz.CloudBillRecord{
		PaymentTime:       "2026-07-01 10:00:00",
		UsageStartTime:    "",
		UsageEndTime:      "",
		ServicePeriod:     "",
		ServicePeriodUnit: "",
	}
	updates := missingAliyunTimingUpdates(record, assetbiz.AliyunBillTimingEnrichment{
		PaymentTime:       "2026-07-02 10:00:00",
		UsageStartTime:    "2026-07-01 10:00:00",
		UsageEndTime:      "2027-01-01 10:00:00",
		ServicePeriod:     "6",
		ServicePeriodUnit: "Month",
	})
	if _, exists := updates["payment_time"]; exists {
		t.Fatalf("payment_time must not be overwritten: %#v", updates)
	}
	if updates["usage_start_time"] != "2026-07-01 10:00:00" || updates["service_period_unit"] != "Month" {
		t.Fatalf("unexpected missing-field updates: %#v", updates)
	}
}

func TestFindAliyunOSSTimingTargetUsesUniqueResourceProductWhenSummaryHasNoOrderID(t *testing.T) {
	records := []*assetbiz.CloudBillRecord{{
		ResourceID:  "i-example",
		ProductCode: "ecs",
		ProductType: "ecs.g7",
		BillingItem: "InstanceType",
		PaymentMode: "Subscription",
	}}
	key := aliyunTimingResourceProductKey("i-example", "ecs")
	index, found, ambiguous := findAliyunOSSTimingTarget(assetbiz.AliyunBillOSSDetailTimingEnrichment{
		ProviderRecordID: "order-not-in-summary",
		ResourceID:       "i-example",
		ProductCode:      "ecs",
		ProductType:      "ecs.g7",
		BillingItem:      "InstanceType",
		PaymentMode:      "Subscription",
	}, records, nil, nil, map[string][]int{key: {0}})
	if !found || ambiguous || index != 0 {
		t.Fatalf("OSS unique resource match = (%d, %t, %t), want (0, true, false)", index, found, ambiguous)
	}
}

func TestFindAliyunOSSTimingTargetRejectsConflictingLocalMetadata(t *testing.T) {
	records := []*assetbiz.CloudBillRecord{{
		ResourceID:  "i-example",
		ProductCode: "ecs",
		ProductType: "ecs.g7",
	}}
	key := aliyunTimingResourceProductKey("i-example", "ecs")
	_, found, ambiguous := findAliyunOSSTimingTarget(assetbiz.AliyunBillOSSDetailTimingEnrichment{
		ResourceID:  "i-example",
		ProductCode: "ecs",
		ProductType: "ecs.g8",
	}, records, nil, nil, map[string][]int{key: {0}})
	if found || ambiguous {
		t.Fatalf("metadata conflict must remain unmatched, got (found=%t, ambiguous=%t)", found, ambiguous)
	}
}

func TestFindAliyunOSSTimingTargetRejectsAmbiguousResourceProduct(t *testing.T) {
	records := []*assetbiz.CloudBillRecord{
		{ResourceID: "i-example", ProductCode: "ecs"},
		{ResourceID: "i-example", ProductCode: "ecs"},
	}
	key := aliyunTimingResourceProductKey("i-example", "ecs")
	_, found, ambiguous := findAliyunOSSTimingTarget(assetbiz.AliyunBillOSSDetailTimingEnrichment{
		ResourceID:  "i-example",
		ProductCode: "ecs",
	}, records, nil, nil, map[string][]int{key: {0, 1}})
	if found || !ambiguous {
		t.Fatalf("ambiguous resource rows = (found=%t, ambiguous=%t), want (false, true)", found, ambiguous)
	}
}

func TestFindAliyunOSSTimingTargetRejectsDirectRecordWithDifferentResource(t *testing.T) {
	records := []*assetbiz.CloudBillRecord{{
		ProviderRecordID: "record-1",
		ResourceID:       "i-actual",
		ProductCode:      "ecs",
	}}
	direct := map[string][]int{aliyunTimingIdentity("record-1", ""): {0}}
	provider := map[string][]int{"record-1": {0}}
	_, found, ambiguous := findAliyunOSSTimingTarget(assetbiz.AliyunBillOSSDetailTimingEnrichment{
		ProviderRecordID: "record-1",
		ResourceID:       "i-different",
		ProductCode:      "ecs",
	}, records, direct, provider, nil)
	if found || ambiguous {
		t.Fatalf("direct record with a resource mismatch must not match, got (found=%t, ambiguous=%t)", found, ambiguous)
	}
}

func TestPreserveAliyunBillTimingKeepsOnlyCompatibleBlankFields(t *testing.T) {
	previous := &assetbiz.CloudBillRecord{
		Provider:          assetbiz.CloudBillingProviderAliyun,
		ProviderRecordID:  "record-1",
		SubOrderID:        "sub-1",
		ResourceID:        "i-example",
		ProductCode:       "ecs",
		PaymentTime:       "2026-08-01 10:00:00",
		UsageStartTime:    "2026-08-01 00:00:00",
		UsageEndTime:      "2026-09-01 00:00:00",
		ServicePeriod:     "31",
		ServicePeriodUnit: "日",
	}
	replacement := &assetbiz.CloudBillRecord{
		Provider:         assetbiz.CloudBillingProviderAliyun,
		ProviderRecordID: "record-1",
		SubOrderID:       "sub-1",
		ResourceID:       "i-example",
		ProductCode:      "ecs",
		PaymentTime:      "",
		UsageStartTime:   "",
		UsageEndTime:     "native-value",
	}
	preserveAliyunBillTiming([]*assetbiz.CloudBillRecord{previous}, []*assetbiz.CloudBillRecord{replacement})
	if replacement.PaymentTime != previous.PaymentTime || replacement.UsageStartTime != previous.UsageStartTime || replacement.ServicePeriod != previous.ServicePeriod || replacement.ServicePeriodUnit != previous.ServicePeriodUnit {
		t.Fatalf("compatible blank fields were not preserved: %#v", replacement)
	}
	if replacement.UsageEndTime != "native-value" {
		t.Fatalf("new provider value must win, got %q", replacement.UsageEndTime)
	}

	mismatched := &assetbiz.CloudBillRecord{
		Provider:         assetbiz.CloudBillingProviderAliyun,
		ProviderRecordID: "record-1",
		SubOrderID:       "sub-1",
		ResourceID:       "i-other",
		ProductCode:      "ecs",
	}
	preserveAliyunBillTiming([]*assetbiz.CloudBillRecord{previous}, []*assetbiz.CloudBillRecord{mismatched})
	if mismatched.PaymentTime != "" {
		t.Fatalf("mismatched direct resource must not inherit timing, got %q", mismatched.PaymentTime)
	}
}

func TestAliyunBillDateValidation(t *testing.T) {
	if !isAliyunBillingDateInMonth("2026-07-10", "2026-07") || isAliyunBillingDateInMonth("2026-07-32", "2026-07") || isAliyunBillingDateInMonth("2026-08-01", "2026-07") {
		t.Fatalf("billing date validation is incorrect")
	}
}

func TestPreserveAliyunBillTimingKeepsBillingDateRangeAcrossMonthlyRefresh(t *testing.T) {
	previous := &assetbiz.CloudBillRecord{
		Provider:         assetbiz.CloudBillingProviderAliyun,
		ProviderRecordID: "record-1",
		ResourceID:       "i-example",
		ProductCode:      "ecs",
		BillingDate:      "2026-07-01",
		BillingDateEnd:   "2026-07-31",
		BillingDateCount: 31,
	}
	replacement := &assetbiz.CloudBillRecord{
		Provider:         assetbiz.CloudBillingProviderAliyun,
		ProviderRecordID: "record-1",
		ResourceID:       "i-example",
		ProductCode:      "ecs",
	}
	preserveAliyunBillTiming([]*assetbiz.CloudBillRecord{previous}, []*assetbiz.CloudBillRecord{replacement})
	if replacement.BillingDate != "2026-07-01" || replacement.BillingDateEnd != "2026-07-31" || replacement.BillingDateCount != 31 {
		t.Fatalf("billing date range was not preserved: %#v", replacement)
	}
}
