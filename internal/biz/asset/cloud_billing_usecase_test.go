package asset

import (
	"strings"
	"testing"
	"time"
)

func TestNormalizeCloudBillingMonth(t *testing.T) {
	now := time.Date(2026, time.August, 31, 10, 0, 0, 0, time.FixedZone("UTC+08", 8*60*60))

	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "defaults to current month", want: "2026-08"},
		{name: "accepts explicit current month outside UTC", input: "2026-08", want: "2026-08"},
		{name: "accepts historical month", input: "2026-07", want: "2026-07"},
		{name: "rejects future month", input: "2026-09", wantErr: true},
		{name: "rejects invalid syntax", input: "2026/08", wantErr: true},
		{name: "rejects invalid month", input: "2026-13", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := normalizeCloudBillingMonth(tt.input, now)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("normalizeCloudBillingMonth returned error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCloudBillingSyncMonths(t *testing.T) {
	now := time.Date(2026, time.August, 31, 10, 0, 0, 0, time.UTC)
	months, err := cloudBillingSyncMonths("", 3, now)
	if err != nil {
		t.Fatalf("cloudBillingSyncMonths returned error: %v", err)
	}
	want := []string{"2026-08", "2026-07", "2026-06"}
	if len(months) != len(want) {
		t.Fatalf("got %v, want %v", months, want)
	}
	for index := range want {
		if months[index] != want[index] {
			t.Fatalf("got %v, want %v", months, want)
		}
	}

	specified, err := cloudBillingSyncMonths("2026-05", 12, now)
	if err != nil {
		t.Fatalf("specified month returned error: %v", err)
	}
	if len(specified) != 1 || specified[0] != "2026-05" {
		t.Fatalf("got %v, want [2026-05]", specified)
	}
}

func TestCloudBillRecordKeyIncludesSourceAndAccount(t *testing.T) {
	base := &CloudBillRecord{
		CloudAccountID: 1,
		Provider:       CloudBillingProviderAliyun,
		BillingMonth:   "2026-08",
		SourceRecordID: "record-a",
		ProductCode:    "ecs",
		ResourceID:     "i-example",
		Amount:         10.25,
	}
	first := cloudBillRecordKey(base)
	if len(first) != 64 {
		t.Fatalf("got key length %d, want 64", len(first))
	}
	if first != cloudBillRecordKey(base) {
		t.Fatal("same record must produce a stable key")
	}

	changed := *base
	changed.CloudAccountID = 2
	if first == cloudBillRecordKey(&changed) {
		t.Fatal("different cloud accounts must not share a record key")
	}
}

func TestSanitizeCloudBillingError(t *testing.T) {
	account := &CloudAccount{AccessKey: "AK-secret", SecretKey: "SK-secret"}
	got := sanitizeCloudBillingError(`Post "https://business.aliyuncs.com/?AccessKeyId=AK-secret&Signature=signed-value&SignatureNonce=nonce" failed with SK-secret`, account)
	if strings.Contains(got, "AK-secret") || strings.Contains(got, "SK-secret") || strings.Contains(got, "signed-value") || strings.Contains(got, "SignatureNonce") {
		t.Fatalf("sensitive request data leaked: %q", got)
	}
	if !strings.Contains(got, "https://business.aliyuncs.com/?***") {
		t.Fatalf("got %q", got)
	}
}
