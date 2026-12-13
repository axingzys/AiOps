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
	"testing"
)

func TestParseAliyunBillOSSV2ConsumeDetailUsesResourceAndTimingFields(t *testing.T) {
	content := []byte("BillingDetails/BillingMonth,IdentityDetails/ResourcePurchaseAccountId,LineItemDetails/LineItemId,LineItemDetails/OrderId,ProductDetails/ProductCode,ProductDetails/BillingItemName,ProductDetails/BillingItemCode,ResourceDetails/ResourceId,BillingDetails/ConsumedTime,BillingDetails/ServiceStartTime,BillingDetails/ServiceEndTime,DurationDetails/ChargeDuration,DurationDetails/ChargeDurationUnit\n" +
		"202608,1234567890123456,line-1,order-1,ecs,InstanceType,ecs.instance,i-example,2026-08-01 10:00:00,2026-08-01 10:00:00,2026-09-01 10:00:00,2678400,秒\n")
	items, files, lines, err := parseAliyunBillOSSContent(content, AliyunBillOSSFormatV2ConsumeDetail, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if err != nil {
		t.Fatalf("parseAliyunBillOSSContent() error = %v", err)
	}
	if files != 1 || lines != 1 || len(items) != 1 {
		t.Fatalf("parse counts = files:%d lines:%d items:%d, want 1/1/1", files, lines, len(items))
	}
	item := items[0]
	if item.BillingMonth != "2026-08" || item.SourceAccountUID != "1234567890123456" {
		t.Fatalf("unexpected month/account: %#v", item)
	}
	if item.Stage == nil {
		t.Fatal("parsed stage is nil")
	}
	if item.Stage.ResourceID != "i-example" || item.Stage.ProductCode != "ecs" || item.Stage.ProviderRecordID != "" || item.Stage.OrderID != "order-1" {
		t.Fatalf("unexpected V2 source identity: %#v", item.Stage)
	}
	if item.Stage.PaymentTime != "2026-08-01 10:00:00" || item.Stage.UsageEndTime != "2026-09-01 10:00:00" {
		t.Fatalf("unexpected V2 timing: %#v", item.Stage)
	}
	if item.Stage.ServicePeriod != "2678400" || item.Stage.ServicePeriodUnit != "秒" || item.Stage.SourceLineKey == "" {
		t.Fatalf("unexpected V2 duration/source line: %#v", item.Stage)
	}
}

func TestParseAliyunBillOSSLegacyDetailFromZip(t *testing.T) {
	csvContent := "BillingCycle,AccountID,RecordID,ProductCode,ProductType,InstanceID,BillingItem,SubscriptionType,PaymentTime,UsageStartTime,UsageEndTime,ServicePeriod,ServicePeriodUnit\n" +
		"2026-07,1234567890123456,record-1,ecs,ECS,i-example,InstanceType,Subscription,2026-07-01 10:00:00,2026-07-01 10:00:00,2026-08-01 10:00:00,1,月\n"
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	file, err := writer.Create("part-000.csv")
	if err != nil {
		t.Fatalf("Create ZIP entry: %v", err)
	}
	if _, err := file.Write([]byte(csvContent)); err != nil {
		t.Fatalf("Write ZIP entry: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close ZIP: %v", err)
	}

	items, files, lines, err := parseAliyunBillOSSContent(buffer.Bytes(), AliyunBillOSSFormatLegacyInstanceDetail, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	if err != nil {
		t.Fatalf("parseAliyunBillOSSContent() error = %v", err)
	}
	if files != 1 || lines != 1 || len(items) != 1 {
		t.Fatalf("parse counts = files:%d lines:%d items:%d, want 1/1/1", files, lines, len(items))
	}
	stage := items[0].Stage
	if stage == nil || stage.ResourceID != "i-example" || stage.ProductType != "ECS" || stage.PaymentMode != "Subscription" {
		t.Fatalf("unexpected legacy stage: %#v", stage)
	}
	if stage.BillingItem != "InstanceType" || stage.ServicePeriod != "1" || stage.ServicePeriodUnit != "月" {
		t.Fatalf("unexpected legacy billing fields: %#v", stage)
	}
}

func TestParseAliyunBillOSSRejectsUnrecognizedV2Header(t *testing.T) {
	_, _, _, err := parseAliyunBillOSSContent([]byte("BillingMonth,AccountID,ProductCode,InstanceID\n202608,1,ecs,i-1\n"), AliyunBillOSSFormatV2ConsumeDetail, "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc")
	if err == nil {
		t.Fatal("parseAliyunBillOSSContent() error = nil, want V2 header rejection")
	}
}

func TestAliyunBillOSSLineKeyDoesNotUseRowNumberWhenLineItemIDExists(t *testing.T) {
	left := aliyunBillOSSLineKey("digest", "part.csv", 2, "line-item-1")
	right := aliyunBillOSSLineKey("digest", "part.csv", 99, "line-item-1")
	if left != right {
		t.Fatal("stable V2 line item identity should not vary with CSV row number")
	}
	if left == aliyunBillOSSLineKey("digest", "part.csv", 2, "") {
		t.Fatal("line-item identity and line-number fallback must remain distinct")
	}
}

func TestAliyunBillOSSScopedLineKeySeparatesSourceAndObjectProvenance(t *testing.T) {
	lineKey := aliyunBillOSSLineKey("digest", "", 2, "line-item-1")
	first := aliyunBillOSSScopedLineKey(1, "billing/202608/a.csv", lineKey)
	if first == aliyunBillOSSScopedLineKey(2, "billing/202608/a.csv", lineKey) {
		t.Fatal("different OSS sources must not share a staged provenance key")
	}
	if first == aliyunBillOSSScopedLineKey(1, "billing/202608/b.csv", lineKey) {
		t.Fatal("different OSS objects must not share a staged provenance key")
	}
}

func TestAliyunBillOSSImportRetryPolicy(t *testing.T) {
	if !aliyunBillOSSImportShouldRetry(&AliyunBillOSSImport{Status: AliyunBillOSSImportStatusFailed}) {
		t.Fatal("failed import must be retryable")
	}
	if !aliyunBillOSSImportShouldRetry(&AliyunBillOSSImport{Status: AliyunBillOSSImportStatusSkipped}) {
		t.Fatal("skipped import must be retryable after a summary refresh")
	}
	if !aliyunBillOSSImportShouldRetry(&AliyunBillOSSImport{Status: AliyunBillOSSImportStatusSuccess, UnmatchedCount: 1}) {
		t.Fatal("partially unmatched success must be retryable")
	}
	if aliyunBillOSSImportShouldRetry(&AliyunBillOSSImport{Status: AliyunBillOSSImportStatusSuccess, AppliedCount: 1}) {
		t.Fatal("clean successful import should remain idempotent")
	}
}
