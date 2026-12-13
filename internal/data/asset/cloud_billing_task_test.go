package asset

import (
	"testing"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
)

func TestNormalizeNewCloudBillSyncTask(t *testing.T) {
	scheduledAt := time.Date(2026, time.September, 1, 2, 20, 0, 0, time.FixedZone("CST", 8*60*60))
	task, err := normalizeNewCloudBillSyncTask(&assetbiz.CloudBillSyncTask{
		RunKey:         "  daily:2026-09-01:8  ",
		CloudAccountID: 8,
		Provider:       "  tencent  ",
		BillingMonth:   "2026-09",
		TaskType:       assetbiz.CloudBillSyncTaskTypeDailyCurrent,
		ScheduledAt:    scheduledAt,
	})
	if err != nil {
		t.Fatalf("normalizeNewCloudBillSyncTask() error = %v", err)
	}
	if task.RunKey != "daily:2026-09-01:8" || task.Provider != "tencent" {
		t.Fatalf("unexpected normalized fields: %#v", task)
	}
	if task.Status != assetbiz.CloudBillSyncTaskStatusPending || task.Attempt != 0 {
		t.Fatalf("unexpected initial task state: status=%q attempt=%d", task.Status, task.Attempt)
	}
	if task.MaxAttempts != assetbiz.CloudBillSyncTaskDefaultMaxAttempts {
		t.Fatalf("max attempts = %d, want %d", task.MaxAttempts, assetbiz.CloudBillSyncTaskDefaultMaxAttempts)
	}
	if task.NextRunAt == nil || !task.NextRunAt.Equal(scheduledAt.UTC()) {
		t.Fatalf("next run at = %v, want %v", task.NextRunAt, scheduledAt.UTC())
	}
}

func TestNormalizeNewCloudBillSyncTaskAcceptsAmapSourceWithoutCloudAccount(t *testing.T) {
	task, err := normalizeNewCloudBillSyncTask(&assetbiz.CloudBillSyncTask{
		RunKey:              "amap:daily:2026-09-01:7",
		AmapBillingSourceID: 7,
		Provider:            assetbiz.CloudBillingProviderAmap,
		BillingMonth:        "2026-09",
		TaskType:            assetbiz.CloudBillSyncTaskTypeDailyCurrent,
	})
	if err != nil {
		t.Fatalf("normalizeNewCloudBillSyncTask() error = %v", err)
	}
	if task.CloudAccountID != 0 || task.AmapBillingSourceID != 7 || task.Provider != assetbiz.CloudBillingProviderAmap {
		t.Fatalf("unexpected Amap task: %#v", task)
	}

	invalid := *task
	invalid.CloudAccountID = 1
	if _, err := normalizeNewCloudBillSyncTask(&invalid); err == nil {
		t.Fatal("Amap task with a cloud account must be rejected")
	}
}

func TestCloudBillTaskRetryAttemptDoesNotConsumeConcurrentLockWait(t *testing.T) {
	if got := cloudBillTaskRetryAttempt(3, assetbiz.CloudBillSyncTaskErrorConcurrentSync); got != 2 {
		t.Fatalf("concurrent lock wait attempt = %d, want 2", got)
	}
	if got := cloudBillTaskRetryAttempt(3, "rate_limited"); got != 3 {
		t.Fatalf("provider failure attempt = %d, want 3", got)
	}
}

func TestNormalizeNewCloudBillSyncTaskRejectsInvalidInput(t *testing.T) {
	valid := assetbiz.CloudBillSyncTask{
		RunKey:         "daily:2026-09-01:8",
		CloudAccountID: 8,
		Provider:       "tencent",
		BillingMonth:   "2026-09",
		TaskType:       assetbiz.CloudBillSyncTaskTypeDailyCurrent,
	}
	cases := []struct {
		name string
		edit func(*assetbiz.CloudBillSyncTask)
	}{
		{name: "empty run key", edit: func(task *assetbiz.CloudBillSyncTask) { task.RunKey = "" }},
		{name: "empty account", edit: func(task *assetbiz.CloudBillSyncTask) { task.CloudAccountID = 0 }},
		{name: "empty provider", edit: func(task *assetbiz.CloudBillSyncTask) { task.Provider = "" }},
		{name: "invalid month", edit: func(task *assetbiz.CloudBillSyncTask) { task.BillingMonth = "2026-13" }},
		{name: "invalid type", edit: func(task *assetbiz.CloudBillSyncTask) { task.TaskType = "manual" }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			task := valid
			test.edit(&task)
			if _, err := normalizeNewCloudBillSyncTask(&task); err == nil {
				t.Fatal("normalizeNewCloudBillSyncTask() error = nil, want error")
			}
		})
	}
}

func TestValidCloudBillBillingMonth(t *testing.T) {
	for _, value := range []string{"2026-01", "2026-12"} {
		if !validCloudBillBillingMonth(value) {
			t.Fatalf("validCloudBillBillingMonth(%q) = false, want true", value)
		}
	}
	for _, value := range []string{"2026-1", "2026-13", "2026-00", "2026/01", ""} {
		if validCloudBillBillingMonth(value) {
			t.Fatalf("validCloudBillBillingMonth(%q) = true, want false", value)
		}
	}
}
