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
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	defaultCloudBillTaskLeaseTTL = 10 * time.Minute
	defaultCloudBillTaskClaimMax = 10
	maxCloudBillTaskClaimMax     = 100
)

type cloudBillingTaskRepo struct {
	db *gorm.DB
}

func NewCloudBillingTaskRepo(db *gorm.DB) assetbiz.CloudBillingTaskRepo {
	return &cloudBillingTaskRepo{db: db}
}

// EnqueueIfAbsent creates one durable task per run key. The unique key makes
// scheduler retries and concurrent backend instances idempotent.
func (r *cloudBillingTaskRepo) EnqueueIfAbsent(ctx context.Context, task *assetbiz.CloudBillSyncTask) (*assetbiz.CloudBillSyncTask, bool, error) {
	item, err := normalizeNewCloudBillSyncTask(task)
	if err != nil {
		return nil, false, err
	}

	result := r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "run_key"}},
			DoNothing: true,
		}).
		Create(item)
	if result.Error != nil {
		return nil, false, result.Error
	}
	if result.RowsAffected > 0 {
		return item, true, nil
	}

	var existing assetbiz.CloudBillSyncTask
	if err := r.db.WithContext(ctx).Where("run_key = ?", item.RunKey).First(&existing).Error; err != nil {
		return nil, false, err
	}
	return &existing, false, nil
}

// ClaimDue atomically leases a bounded set of due tasks. It also treats an
// expired running lease as eligible for a new attempt, so a process crash does
// not leave automatic billing work stuck forever.
func (r *cloudBillingTaskRepo) ClaimDue(ctx context.Context, now time.Time, leaseToken string, leaseTTL time.Duration, limit int) ([]*assetbiz.CloudBillSyncTask, error) {
	now = normalizeCloudBillTaskTime(now)
	leaseToken = strings.TrimSpace(leaseToken)
	if leaseToken == "" {
		return nil, errors.New("云费用同步任务租约令牌不能为空")
	}
	if leaseTTL <= 0 {
		leaseTTL = defaultCloudBillTaskLeaseTTL
	}
	if limit <= 0 {
		limit = defaultCloudBillTaskClaimMax
	}
	if limit > maxCloudBillTaskClaimMax {
		limit = maxCloudBillTaskClaimMax
	}
	leaseUntil := now.Add(leaseTTL)
	claimed := make([]*assetbiz.CloudBillSyncTask, 0, limit)

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Defensive cleanup: normally MarkRetry handles this transition, but it
		// also needs to be safe after a worker dies after claiming its final try.
		exhaustedUpdate := map[string]any{
			"status":           assetbiz.CloudBillSyncTaskStatusFailed,
			"next_run_at":      nil,
			"lease_token":      "",
			"lease_until":      nil,
			"last_error_class": "attempts_exhausted",
			"last_error":       "已达到最大自动重试次数",
			"updated_at":       now,
		}
		if err := tx.Model(&assetbiz.CloudBillSyncTask{}).
			Where("max_attempts > 0 AND attempt >= max_attempts").
			Where("status IN ?", []string{assetbiz.CloudBillSyncTaskStatusPending, assetbiz.CloudBillSyncTaskStatusRetryWait}).
			Updates(exhaustedUpdate).Error; err != nil {
			return err
		}
		if err := tx.Model(&assetbiz.CloudBillSyncTask{}).
			Where("max_attempts > 0 AND attempt >= max_attempts").
			Where("status = ?", assetbiz.CloudBillSyncTaskStatusRunning).
			Where("lease_until IS NULL OR lease_until <= ?", now).
			Updates(exhaustedUpdate).Error; err != nil {
			return err
		}

		var tasks []*assetbiz.CloudBillSyncTask
		dueQuery := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("max_attempts > 0 AND attempt < max_attempts").
			Where(`(
				(status IN ? AND next_run_at IS NOT NULL AND next_run_at <= ?)
				OR (status = ? AND (lease_until IS NULL OR lease_until <= ?))
			)`, []string{assetbiz.CloudBillSyncTaskStatusPending, assetbiz.CloudBillSyncTaskStatusRetryWait}, now, assetbiz.CloudBillSyncTaskStatusRunning, now).
			Order("COALESCE(next_run_at, scheduled_at) ASC, id ASC").
			Limit(limit)
		if err := dueQuery.Find(&tasks).Error; err != nil {
			return err
		}

		for _, task := range tasks {
			wasExpiredLease := task.Status == assetbiz.CloudBillSyncTaskStatusRunning
			updates := map[string]any{
				"status":      assetbiz.CloudBillSyncTaskStatusRunning,
				"attempt":     task.Attempt + 1,
				"next_run_at": nil,
				"lease_token": leaseToken,
				"lease_until": leaseUntil,
				"updated_at":  now,
			}
			if wasExpiredLease {
				updates["last_error_class"] = "lease_expired"
				updates["last_error"] = "任务执行租约已过期，已重新领取"
			}
			result := tx.Model(&assetbiz.CloudBillSyncTask{}).
				Where("id = ?", task.ID).
				Updates(updates)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return fmt.Errorf("领取云费用同步任务 %d 失败", task.ID)
			}

			task.Status = assetbiz.CloudBillSyncTaskStatusRunning
			task.Attempt++
			task.NextRunAt = nil
			task.LeaseToken = leaseToken
			leaseUntilCopy := leaseUntil
			task.LeaseUntil = &leaseUntilCopy
			task.UpdatedAt = now
			if wasExpiredLease {
				task.LastErrorClass = "lease_expired"
				task.LastError = "任务执行租约已过期，已重新领取"
			}
			claimed = append(claimed, task)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

func (r *cloudBillingTaskRepo) MarkSuccess(ctx context.Context, taskID uint, leaseToken string, lastJobID *uint, now time.Time) (bool, error) {
	if strings.TrimSpace(leaseToken) == "" {
		return false, nil
	}
	now = normalizeCloudBillTaskTime(now)
	result := r.runningTaskLeaseScope(ctx, taskID, leaseToken, now).Updates(map[string]any{
		"status":           assetbiz.CloudBillSyncTaskStatusSuccess,
		"next_run_at":      nil,
		"lease_token":      "",
		"lease_until":      nil,
		"last_job_id":      cloudBillTaskJobIDValue(lastJobID),
		"last_error_class": "",
		"last_error":       "",
		"updated_at":       now,
	})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// MarkRetry releases the current task lease and schedules the next attempt. If
// the just-finished attempt exhausted MaxAttempts, it records a terminal
// failed state instead of leaving a task in retry_wait forever.
func (r *cloudBillingTaskRepo) MarkRetry(ctx context.Context, taskID uint, leaseToken string, lastJobID *uint, nextRunAt time.Time, errorClass, errorMessage string, now time.Time) (*assetbiz.CloudBillSyncTask, bool, error) {
	if strings.TrimSpace(leaseToken) == "" {
		return nil, false, nil
	}
	now = normalizeCloudBillTaskTime(now)
	nextRunAt = normalizeCloudBillTaskTime(nextRunAt)
	errorClass = trimCloudBillTaskText(errorClass, 64)
	if errorClass == "" {
		errorClass = "unknown"
	}
	errorMessage = trimCloudBillTaskText(errorMessage, 1000)

	var task assetbiz.CloudBillSyncTask
	updated := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", taskID).
			Where("status = ?", assetbiz.CloudBillSyncTaskStatusRunning).
			Where("lease_token = ?", strings.TrimSpace(leaseToken)).
			Where("lease_until IS NOT NULL AND lease_until > ?", now).
			First(&task).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}

		maxAttempts := task.MaxAttempts
		if maxAttempts <= 0 {
			maxAttempts = assetbiz.CloudBillSyncTaskDefaultMaxAttempts
		}
		attempt := cloudBillTaskRetryAttempt(task.Attempt, errorClass)
		status := assetbiz.CloudBillSyncTaskStatusRetryWait
		var scheduledRetryAt any = nextRunAt
		if attempt >= maxAttempts {
			status = assetbiz.CloudBillSyncTaskStatusFailed
			scheduledRetryAt = nil
		}
		updates := map[string]any{
			"status":           status,
			"attempt":          attempt,
			"max_attempts":     maxAttempts,
			"next_run_at":      scheduledRetryAt,
			"lease_token":      "",
			"lease_until":      nil,
			"last_job_id":      cloudBillTaskJobIDValue(lastJobID),
			"last_error_class": errorClass,
			"last_error":       errorMessage,
			"updated_at":       now,
		}
		result := tx.Model(&assetbiz.CloudBillSyncTask{}).
			Where("id = ? AND lease_token = ?", taskID, strings.TrimSpace(leaseToken)).
			Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("更新云费用同步任务 %d 重试状态失败", taskID)
		}

		task.Status = status
		task.Attempt = attempt
		task.MaxAttempts = maxAttempts
		task.LeaseToken = ""
		task.LeaseUntil = nil
		task.LastJobID = cloneCloudBillTaskJobID(lastJobID)
		task.LastErrorClass = errorClass
		task.LastError = errorMessage
		task.UpdatedAt = now
		if status == assetbiz.CloudBillSyncTaskStatusRetryWait {
			nextRunAtCopy := nextRunAt
			task.NextRunAt = &nextRunAtCopy
		} else {
			task.NextRunAt = nil
		}
		updated = true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	if !updated {
		return nil, false, nil
	}
	return &task, true, nil
}

func (r *cloudBillingTaskRepo) MarkFailed(ctx context.Context, taskID uint, leaseToken string, lastJobID *uint, errorClass, errorMessage string, now time.Time) (bool, error) {
	if strings.TrimSpace(leaseToken) == "" {
		return false, nil
	}
	now = normalizeCloudBillTaskTime(now)
	result := r.runningTaskLeaseScope(ctx, taskID, leaseToken, now).Updates(map[string]any{
		"status":           assetbiz.CloudBillSyncTaskStatusFailed,
		"next_run_at":      nil,
		"lease_token":      "",
		"lease_until":      nil,
		"last_job_id":      cloudBillTaskJobIDValue(lastJobID),
		"last_error_class": defaultCloudBillTaskErrorClass(errorClass),
		"last_error":       trimCloudBillTaskText(errorMessage, 1000),
		"updated_at":       now,
	})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

func (r *cloudBillingTaskRepo) MarkSkipped(ctx context.Context, taskID uint, leaseToken, reason string, now time.Time) (bool, error) {
	if strings.TrimSpace(leaseToken) == "" {
		return false, nil
	}
	now = normalizeCloudBillTaskTime(now)
	result := r.runningTaskLeaseScope(ctx, taskID, leaseToken, now).Updates(map[string]any{
		"status":           assetbiz.CloudBillSyncTaskStatusSkipped,
		"next_run_at":      nil,
		"lease_token":      "",
		"lease_until":      nil,
		"last_error_class": "skipped",
		"last_error":       trimCloudBillTaskText(reason, 1000),
		"updated_at":       now,
	})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

func (r *cloudBillingTaskRepo) GetByID(ctx context.Context, id uint) (*assetbiz.CloudBillSyncTask, error) {
	var task assetbiz.CloudBillSyncTask
	if err := r.db.WithContext(ctx).First(&task, id).Error; err != nil {
		return nil, err
	}
	return &task, nil
}

func (r *cloudBillingTaskRepo) List(ctx context.Context, query assetbiz.CloudBillSyncTaskQuery) ([]*assetbiz.CloudBillSyncTask, int64, error) {
	var (
		tasks []*assetbiz.CloudBillSyncTask
		total int64
	)
	db := r.filteredCloudBillSyncTasks(ctx, query)
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if query.Page <= 0 {
		query.Page = 1
	}
	if query.PageSize <= 0 {
		query.PageSize = 20
	}
	if query.PageSize > 200 {
		query.PageSize = 200
	}
	if err := db.Order("scheduled_at DESC, id DESC").
		Offset((query.Page - 1) * query.PageSize).
		Limit(query.PageSize).
		Find(&tasks).Error; err != nil {
		return nil, 0, err
	}
	return tasks, total, nil
}

func (r *cloudBillingTaskRepo) GetStatusSummary(ctx context.Context, query assetbiz.CloudBillSyncTaskQuery) (*assetbiz.CloudBillSyncTaskStatusSummary, error) {
	type summaryRow struct {
		Total             int64        `gorm:"column:total"`
		Pending           int64        `gorm:"column:pending"`
		Running           int64        `gorm:"column:running"`
		RetryWait         int64        `gorm:"column:retry_wait"`
		Success           int64        `gorm:"column:success"`
		Failed            int64        `gorm:"column:failed"`
		Skipped           int64        `gorm:"column:skipped"`
		EarliestNextRunAt sql.NullTime `gorm:"column:earliest_next_run_at"`
	}

	var row summaryRow
	err := r.filteredCloudBillSyncTasks(ctx, query).Select(`
		COUNT(*) AS total,
		COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS pending,
		COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS running,
		COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS retry_wait,
		COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS success,
		COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS failed,
		COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS skipped,
		MIN(CASE WHEN status IN (?, ?) THEN next_run_at ELSE NULL END) AS earliest_next_run_at`,
		assetbiz.CloudBillSyncTaskStatusPending,
		assetbiz.CloudBillSyncTaskStatusRunning,
		assetbiz.CloudBillSyncTaskStatusRetryWait,
		assetbiz.CloudBillSyncTaskStatusSuccess,
		assetbiz.CloudBillSyncTaskStatusFailed,
		assetbiz.CloudBillSyncTaskStatusSkipped,
		assetbiz.CloudBillSyncTaskStatusPending,
		assetbiz.CloudBillSyncTaskStatusRetryWait,
	).Scan(&row).Error
	if err != nil {
		return nil, err
	}

	result := &assetbiz.CloudBillSyncTaskStatusSummary{
		Total:     row.Total,
		Pending:   row.Pending,
		Running:   row.Running,
		RetryWait: row.RetryWait,
		Success:   row.Success,
		Failed:    row.Failed,
		Skipped:   row.Skipped,
	}
	if row.EarliestNextRunAt.Valid {
		value := row.EarliestNextRunAt.Time
		result.EarliestNextRunAt = &value
	}
	return result, nil
}

func (r *cloudBillingTaskRepo) runningTaskLeaseScope(ctx context.Context, taskID uint, leaseToken string, now time.Time) *gorm.DB {
	return r.db.WithContext(ctx).
		Model(&assetbiz.CloudBillSyncTask{}).
		Where("id = ?", taskID).
		Where("status = ?", assetbiz.CloudBillSyncTaskStatusRunning).
		Where("lease_token = ?", strings.TrimSpace(leaseToken)).
		Where("lease_until IS NOT NULL AND lease_until > ?", now)
}

func (r *cloudBillingTaskRepo) filteredCloudBillSyncTasks(ctx context.Context, query assetbiz.CloudBillSyncTaskQuery) *gorm.DB {
	db := r.db.WithContext(ctx).Model(&assetbiz.CloudBillSyncTask{})
	if query.CloudAccountID > 0 {
		db = db.Where("cloud_account_id = ?", query.CloudAccountID)
	}
	if query.AmapBillingSourceID > 0 {
		db = db.Where("amap_billing_source_id = ?", query.AmapBillingSourceID)
	}
	if value := strings.TrimSpace(query.Provider); value != "" {
		db = db.Where("provider = ?", value)
	}
	if value := strings.TrimSpace(query.BillingMonth); value != "" {
		db = db.Where("billing_month = ?", value)
	}
	if value := strings.TrimSpace(query.TaskType); value != "" {
		db = db.Where("task_type = ?", value)
	}
	if value := strings.TrimSpace(query.Status); value != "" {
		db = db.Where("status = ?", value)
	}
	return db
}

type cloudBillingLockRepo struct {
	db *gorm.DB
}

func NewCloudBillingLockRepo(db *gorm.DB) assetbiz.CloudBillingLockRepo {
	return &cloudBillingLockRepo{db: db}
}

// TryAcquire atomically creates or takes over an expired account-month lock.
// A token can renew its own lock, which is useful when one provider call takes
// longer than the initial lease.
func (r *cloudBillingLockRepo) TryAcquire(ctx context.Context, cloudAccountID uint, billingMonth, leaseToken string, leaseTTL time.Duration) (bool, error) {
	billingMonth = strings.TrimSpace(billingMonth)
	leaseToken = strings.TrimSpace(leaseToken)
	if cloudAccountID == 0 || !validCloudBillBillingMonth(billingMonth) || leaseToken == "" {
		return false, nil
	}
	if leaseTTL <= 0 {
		leaseTTL = defaultCloudBillTaskLeaseTTL
	}
	now := time.Now().UTC()
	leaseUntil := now.Add(leaseTTL)
	item := &assetbiz.CloudBillSyncLock{
		CloudAccountID: cloudAccountID,
		BillingMonth:   billingMonth,
		LeaseToken:     leaseToken,
		LeaseUntil:     &leaseUntil,
	}

	result := r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "cloud_account_id"}, {Name: "billing_month"}},
			DoNothing: true,
		}).
		Create(item)
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected > 0 {
		return true, nil
	}

	result = r.db.WithContext(ctx).
		Unscoped().
		Model(&assetbiz.CloudBillSyncLock{}).
		Where("cloud_account_id = ? AND billing_month = ?", cloudAccountID, billingMonth).
		Where("deleted_at IS NOT NULL OR lease_token = ? OR lease_until IS NULL OR lease_until <= ?", leaseToken, now).
		Updates(map[string]any{
			"deleted_at":  nil,
			"lease_token": leaseToken,
			"lease_until": leaseUntil,
			"updated_at":  now,
		})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

func (r *cloudBillingLockRepo) Release(ctx context.Context, cloudAccountID uint, billingMonth, leaseToken string) error {
	billingMonth = strings.TrimSpace(billingMonth)
	leaseToken = strings.TrimSpace(leaseToken)
	if cloudAccountID == 0 || !validCloudBillBillingMonth(billingMonth) || leaseToken == "" {
		return nil
	}
	return r.db.WithContext(ctx).
		Unscoped().
		Model(&assetbiz.CloudBillSyncLock{}).
		Where("cloud_account_id = ? AND billing_month = ? AND lease_token = ?", cloudAccountID, billingMonth, leaseToken).
		Updates(map[string]any{
			"lease_token": "",
			"lease_until": nil,
			"updated_at":  time.Now().UTC(),
		}).Error
}

func normalizeNewCloudBillSyncTask(task *assetbiz.CloudBillSyncTask) (*assetbiz.CloudBillSyncTask, error) {
	if task == nil {
		return nil, errors.New("云费用同步任务不能为空")
	}
	runKey := strings.TrimSpace(task.RunKey)
	provider := strings.ToLower(strings.TrimSpace(task.Provider))
	billingMonth := strings.TrimSpace(task.BillingMonth)
	taskType := strings.TrimSpace(task.TaskType)
	if runKey == "" {
		return nil, errors.New("云费用同步任务 run key 不能为空")
	}
	if provider == "" {
		return nil, errors.New("云费用同步任务云厂商不能为空")
	}
	if provider == assetbiz.CloudBillingProviderAmap {
		if task.AmapBillingSourceID == 0 {
			return nil, errors.New("高德费用同步任务数据源不能为空")
		}
		if task.CloudAccountID != 0 {
			return nil, errors.New("高德费用同步任务不能绑定云账号")
		}
	} else if task.CloudAccountID == 0 {
		return nil, errors.New("云费用同步任务云账号不能为空")
	}
	if !validCloudBillBillingMonth(billingMonth) {
		return nil, fmt.Errorf("无效的云费用账期: %s", billingMonth)
	}
	if taskType != assetbiz.CloudBillSyncTaskTypeDailyCurrent && taskType != assetbiz.CloudBillSyncTaskTypeMonthlyReconcile {
		return nil, fmt.Errorf("不支持的云费用同步任务类型: %s", taskType)
	}

	scheduledAt := normalizeCloudBillTaskTime(task.ScheduledAt)
	nextRunAt := scheduledAt
	if task.NextRunAt != nil {
		nextRunAt = normalizeCloudBillTaskTime(*task.NextRunAt)
	}
	maxAttempts := task.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = assetbiz.CloudBillSyncTaskDefaultMaxAttempts
	}
	return &assetbiz.CloudBillSyncTask{
		RunKey:              runKey,
		CloudAccountID:      task.CloudAccountID,
		AmapBillingSourceID: task.AmapBillingSourceID,
		Provider:            provider,
		BillingMonth:        billingMonth,
		TaskType:            taskType,
		ScheduledAt:         scheduledAt,
		Status:              assetbiz.CloudBillSyncTaskStatusPending,
		Attempt:             0,
		MaxAttempts:         maxAttempts,
		NextRunAt:           &nextRunAt,
	}, nil
}

func normalizeCloudBillTaskTime(value time.Time) time.Time {
	if value.IsZero() {
		return time.Now().UTC()
	}
	return value.UTC()
}

func validCloudBillBillingMonth(value string) bool {
	if len(value) != len("2006-01") {
		return false
	}
	parsed, err := time.Parse("2006-01", value)
	return err == nil && parsed.Format("2006-01") == value
}

func defaultCloudBillTaskErrorClass(value string) string {
	value = trimCloudBillTaskText(value, 64)
	if value == "" {
		return "unknown"
	}
	return value
}

// cloudBillTaskRetryAttempt gives an account/month lock wait its attempt back.
// ClaimDue increments before execution, but a skipped provider call caused by
// an already-running manual/automatic sync must not exhaust provider retries.
func cloudBillTaskRetryAttempt(attempt int, errorClass string) int {
	if errorClass == assetbiz.CloudBillSyncTaskErrorConcurrentSync && attempt > 0 {
		return attempt - 1
	}
	return attempt
}

func trimCloudBillTaskText(value string, maxRunes int) string {
	value = strings.TrimSpace(value)
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= maxRunes {
		return value
	}
	return string(runes[:maxRunes])
}

func cloudBillTaskJobIDValue(value *uint) any {
	if value == nil {
		return nil
	}
	return *value
}

func cloneCloudBillTaskJobID(value *uint) *uint {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}
