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
	// CloudBillSyncTaskTypeDailyCurrent refreshes the current billing month.
	CloudBillSyncTaskTypeDailyCurrent = "daily_current"
	// CloudBillSyncTaskTypeMonthlyReconcile refreshes the previous month after
	// the cloud provider has had time to settle and adjust its bill.
	CloudBillSyncTaskTypeMonthlyReconcile = "monthly_reconcile"

	CloudBillSyncTaskStatusPending   = "pending"
	CloudBillSyncTaskStatusRunning   = "running"
	CloudBillSyncTaskStatusRetryWait = "retry_wait"
	CloudBillSyncTaskStatusSuccess   = "success"
	CloudBillSyncTaskStatusFailed    = "failed"
	CloudBillSyncTaskStatusSkipped   = "skipped"

	CloudBillSyncTaskDefaultMaxAttempts = 3
	// CloudBillSyncTaskErrorConcurrentSync means an account/month lock was
	// held by another import. It is a scheduling wait, not a provider attempt.
	CloudBillSyncTaskErrorConcurrentSync = "concurrent_sync"
)

// CloudBillSyncTask is a durable unit of automatic cloud-bill work. A task is
// unique by RunKey and is deliberately separate from CloudBillSyncJob: this
// model controls retries and leases, while the latter remains an audit record
// for an individual provider request.
type CloudBillSyncTask struct {
	gorm.Model
	RunKey         string `gorm:"column:run_key;type:varchar(191);not null;uniqueIndex:uk_cloud_bill_sync_task_run_key" json:"runKey"`
	CloudAccountID uint   `gorm:"column:cloud_account_id;not null;index:idx_cloud_bill_sync_task_account_month" json:"cloudAccountId"`
	// AmapBillingSourceID is populated only for SaaS billing tasks. It avoids
	// overloading cloud_account_id and keeps scheduler execution explicit.
	AmapBillingSourceID uint      `gorm:"column:amap_billing_source_id;not null;default:0;index:idx_cloud_bill_sync_task_amap_source_month" json:"amapBillingSourceId,omitempty"`
	Provider            string    `gorm:"column:provider;type:varchar(32);not null;index:idx_cloud_bill_sync_task_provider_month" json:"provider"`
	BillingMonth        string    `gorm:"column:billing_month;type:char(7);not null;index:idx_cloud_bill_sync_task_account_month;index:idx_cloud_bill_sync_task_amap_source_month;index:idx_cloud_bill_sync_task_provider_month" json:"billingMonth"`
	TaskType            string    `gorm:"column:task_type;type:varchar(32);not null;index" json:"taskType"`
	ScheduledAt         time.Time `gorm:"column:scheduled_at;not null;index" json:"scheduledAt"`

	Status      string     `gorm:"column:status;type:varchar(32);not null;index:idx_cloud_bill_sync_task_due" json:"status"`
	Attempt     int        `gorm:"column:attempt;not null;default:0" json:"attempt"`
	MaxAttempts int        `gorm:"column:max_attempts;not null;default:3" json:"maxAttempts"`
	NextRunAt   *time.Time `gorm:"column:next_run_at;index:idx_cloud_bill_sync_task_due" json:"nextRunAt,omitempty"`

	LeaseToken string     `gorm:"column:lease_token;type:varchar(128);index" json:"-"`
	LeaseUntil *time.Time `gorm:"column:lease_until;index:idx_cloud_bill_sync_task_lease" json:"leaseUntil,omitempty"`

	LastJobID      *uint  `gorm:"column:last_job_id;index" json:"lastJobId,omitempty"`
	LastErrorClass string `gorm:"column:last_error_class;type:varchar(64)" json:"lastErrorClass,omitempty"`
	LastError      string `gorm:"column:last_error;type:varchar(1000)" json:"lastError,omitempty"`
}

func (CloudBillSyncTask) TableName() string {
	return "cloud_bill_sync_tasks"
}

// CloudBillSyncLock serializes provider imports for one account and billing
// month across backend processes. It intentionally stores no provider secret.
type CloudBillSyncLock struct {
	gorm.Model
	CloudAccountID uint       `gorm:"column:cloud_account_id;not null;uniqueIndex:uk_cloud_bill_sync_lock_account_month" json:"cloudAccountId"`
	BillingMonth   string     `gorm:"column:billing_month;type:char(7);not null;uniqueIndex:uk_cloud_bill_sync_lock_account_month" json:"billingMonth"`
	LeaseToken     string     `gorm:"column:lease_token;type:varchar(128);not null;default:'';index" json:"-"`
	LeaseUntil     *time.Time `gorm:"column:lease_until;index" json:"leaseUntil,omitempty"`
}

func (CloudBillSyncLock) TableName() string {
	return "cloud_bill_sync_locks"
}

type CloudBillSyncTaskQuery struct {
	CloudAccountID      uint
	AmapBillingSourceID uint
	Provider            string
	BillingMonth        string
	TaskType            string
	Status              string
	Page                int
	PageSize            int
}

// CloudBillSyncTaskStatusSummary supports the automatic-sync operational
// status card without exposing an individual task's lease token or error.
type CloudBillSyncTaskStatusSummary struct {
	Total     int64 `json:"total"`
	Pending   int64 `json:"pending"`
	Running   int64 `json:"running"`
	RetryWait int64 `json:"retryWait"`
	Success   int64 `json:"success"`
	Failed    int64 `json:"failed"`
	Skipped   int64 `json:"skipped"`

	EarliestNextRunAt *time.Time `json:"earliestNextRunAt,omitempty"`
}
