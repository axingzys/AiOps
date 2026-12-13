package asset

import (
	"testing"
	"time"
)

func TestNormalizeCloudBillingAutoSyncOptions(t *testing.T) {
	opts := normalizeCloudBillingAutoSyncOptions(CloudBillingAutoSyncOptions{
		Enabled:              true,
		Timezone:             "not/a-timezone",
		DailySyncAt:          "2:20",
		MonthlyReconcileAt:   "25:00",
		MonthlyReconcileDays: 99,
		InitialDelay:         -time.Second,
	})

	if !opts.Enabled {
		t.Fatal("expected enabled to be preserved")
	}
	if opts.Timezone != defaultCloudBillingTimezone {
		t.Fatalf("got timezone %q, want %q", opts.Timezone, defaultCloudBillingTimezone)
	}
	if opts.DailySyncAt != defaultCloudBillingDailySyncAt {
		t.Fatalf("got daily schedule %q", opts.DailySyncAt)
	}
	if opts.MonthlyReconcileAt != defaultCloudBillingMonthlyReconcileAt {
		t.Fatalf("got monthly schedule %q", opts.MonthlyReconcileAt)
	}
	if opts.MonthlyReconcileDays != 31 {
		t.Fatalf("got reconciliation days %d, want 31", opts.MonthlyReconcileDays)
	}
	if opts.WorkerScanInterval != defaultCloudBillingWorkerScanInterval || opts.WorkerConcurrency != defaultCloudBillingWorkerConcurrency {
		t.Fatalf("unexpected worker defaults: interval=%s concurrency=%d", opts.WorkerScanInterval, opts.WorkerConcurrency)
	}
	if opts.TaskTimeout != defaultCloudBillingTaskTimeout || opts.RetryMaxAttempts != defaultCloudBillingRetryMaxAttempts {
		t.Fatalf("unexpected task defaults: timeout=%s maxAttempts=%d", opts.TaskTimeout, opts.RetryMaxAttempts)
	}
	if opts.InitialDelay != defaultCloudBillingAutoSyncInitialDelay {
		t.Fatalf("got initial delay %s", opts.InitialDelay)
	}
}

func TestCloudBillingScheduledTimeAndTaskKey(t *testing.T) {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, time.August, 31, 10, 30, 0, 0, location)
	scheduled := cloudBillingScheduledTime(now, "02:20", location)
	if got, want := scheduled.Format("2006-01-02 15:04"), "2026-08-31 02:20"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	key := cloudBillingTaskRunKey(CloudBillSyncTaskTypeDailyCurrent, location, scheduled, 42, "2026-08")
	wantKey := "daily_current:Asia/Shanghai:2026-08-31:42:2026-08"
	if key != wantKey {
		t.Fatalf("got run key %q, want %q", key, wantKey)
	}
}

func TestCloudBillingRetryDelay(t *testing.T) {
	initial := 15 * time.Minute
	maximum := 4 * time.Hour
	tests := []struct {
		attempt int
		want    time.Duration
	}{
		{attempt: 1, want: 15 * time.Minute},
		{attempt: 2, want: time.Hour},
		{attempt: 3, want: 4 * time.Hour},
		{attempt: 4, want: 4 * time.Hour},
	}
	for _, tt := range tests {
		if got := cloudBillingRetryDelay(tt.attempt, initial, maximum); got != tt.want {
			t.Fatalf("attempt %d: got %s, want %s", tt.attempt, got, tt.want)
		}
	}
}

func TestCloudBillingTaskFailureClass(t *testing.T) {
	tests := []struct {
		message       string
		wantClass     string
		wantRetryable bool
	}{
		{message: "RequestLimitExceeded", wantClass: "rate_limited", wantRetryable: true},
		{message: "FailedOperation.SummaryDataNotReady", wantClass: "bill_not_ready", wantRetryable: true},
		{message: "dial tcp: i/o timeout", wantClass: "transient", wantRetryable: true},
		{message: "AccessDenied: permission denied", wantClass: "authorization_or_configuration", wantRetryable: false},
		{message: "AuthFailure.SignatureFailure", wantClass: "authorization_or_configuration", wantRetryable: false},
	}
	for _, tt := range tests {
		class, retryable := cloudBillingTaskFailureClass(tt.message)
		if class != tt.wantClass || retryable != tt.wantRetryable {
			t.Fatalf("%q: got (%s, %t), want (%s, %t)", tt.message, class, retryable, tt.wantClass, tt.wantRetryable)
		}
	}
}
