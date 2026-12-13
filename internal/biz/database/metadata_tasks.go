package database

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type DatabaseMetadataTask struct {
	gorm.Model
	BatchID      string     `gorm:"type:varchar(36);not null;index" json:"batchId"`
	InstanceID   uint       `gorm:"not null;index" json:"instanceId"`
	DatabaseName string     `gorm:"type:varchar(150);not null;default:''" json:"databaseName"`
	OperatorID   uint       `json:"operatorId"`
	Status       string     `gorm:"type:varchar(20);index" json:"status"`
	Progress     int        `json:"progress"`
	Attempts     int        `json:"attempts"`
	Message      string     `gorm:"type:varchar(500)" json:"message"`
	Token        string     `gorm:"type:varchar(36)" json:"-"`
	LeaseUntil   *time.Time `gorm:"index" json:"-"`
	StartedAt    *time.Time `json:"startedAt,omitempty"`
	FinishedAt   *time.Time `json:"finishedAt,omitempty"`
}

func (DatabaseMetadataTask) TableName() string { return "database_metadata_tasks" }

type DatabaseMetadataLease struct {
	Key       string    `gorm:"type:varchar(64);primaryKey"`
	Token     string    `gorm:"type:varchar(36);not null"`
	ExpiresAt time.Time `gorm:"not null"`
}

func (DatabaseMetadataLease) TableName() string { return "database_metadata_leases" }

type MetadataTaskRepo interface {
	Enqueue(context.Context, []*DatabaseMetadataTask) error
	List(context.Context, uint, string) ([]*DatabaseMetadataTask, error)
	Claim(context.Context) (*DatabaseMetadataTask, error)
	UpdateTask(context.Context, *DatabaseMetadataTask, string, int, string) (bool, error)
	Retry(context.Context, uint, string, []uint, uint) error
	AcquireLease(context.Context, string, string, time.Duration) (bool, error)
	RenewLease(context.Context, string, string, time.Duration) (bool, error)
	ReleaseLease(context.Context, string, string) error
}
type metadataProgressKey struct{}

func metadataProgress(ctx context.Context, progress int) {
	if report, ok := ctx.Value(metadataProgressKey{}).(func(int)); ok {
		report(progress)
	}
}

type metadataLeaseKey struct{}
type MetadataLeaseToken struct{ Key, Token string }

func MetadataLeaseFromContext(ctx context.Context) MetadataLeaseToken {
	v, _ := ctx.Value(metadataLeaseKey{}).(MetadataLeaseToken)
	return v
}
func MetadataLeaseContext(ctx context.Context, key, token string) context.Context {
	return context.WithValue(ctx, metadataLeaseKey{}, MetadataLeaseToken{key, token})
}
func MetadataLeaseKey(instanceID uint, databaseName, operation string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d\x00%s\x00%s", instanceID, databaseName, operation))))
}
func (uc *UseCase) WithMetadataTasks(repo MetadataTaskRepo, authorize func(context.Context, uint, DatabaseTarget) error) *UseCase {
	uc.metadataTasks = repo
	uc.metadataTaskAuthorize = authorize
	return uc
}

// A canceled/lost lease cannot publish metadata: the repository rechecks this
// token while holding its row lock in the same transaction as ReplaceAll.
func (uc *UseCase) acquireMetadataLease(ctx context.Context, id uint, name, operation string) (context.Context, func(), error) {
	if uc.metadataTasks == nil {
		return ctx, func() {}, nil
	}
	key, token := MetadataLeaseKey(id, name, operation), uuid.NewString()
	ok, err := uc.metadataTasks.AcquireLease(ctx, key, token, 2*time.Minute)
	if err != nil {
		return ctx, nil, err
	}
	if !ok {
		return ctx, nil, fmt.Errorf("该数据库正在执行%s，请稍后重试", operation)
	}
	runCtx, cancel := context.WithCancel(MetadataLeaseContext(ctx, key, token))
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				ok, err := uc.metadataTasks.RenewLease(runCtx, key, token, 2*time.Minute)
				if err != nil || !ok {
					cancel()
					return
				}
			}
		}
	}()
	return runCtx, func() {
		cancel()
		<-done
		end, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_ = uc.metadataTasks.ReleaseLease(end, key, token)
	}, nil
}
func (uc *UseCase) EnqueueMetadata(ctx context.Context, id uint, names []string, operator uint) (string, error) {
	if uc.metadataTasks == nil {
		return "", fmt.Errorf("后台同步未配置")
	}
	if len(names) == 0 || len(names) > 500 {
		return "", fmt.Errorf("请选择 1 到 500 个数据库")
	}
	batch := uuid.NewString()
	items := make([]*DatabaseMetadataTask, 0, len(names))
	seen := map[string]bool{}
	for _, name := range names {
		target, err := uc.ResolveDatabaseTarget(ctx, id, name)
		if err != nil {
			return "", err
		}
		if target.DatabaseName == "" {
			return "", fmt.Errorf("后台分库同步仅支持 PostgreSQL")
		}
		if seen[target.DatabaseName] {
			continue
		}
		seen[target.DatabaseName] = true
		items = append(items, &DatabaseMetadataTask{BatchID: batch, InstanceID: id, DatabaseName: target.DatabaseName, OperatorID: operator, Status: "queued", Message: "等待同步"})
	}
	return batch, uc.metadataTasks.Enqueue(ctx, items)
}
func (uc *UseCase) ListMetadataTasks(ctx context.Context, id uint, batch string) ([]*DatabaseMetadataTask, error) {
	if uc.metadataTasks == nil {
		return nil, fmt.Errorf("后台同步未配置")
	}
	return uc.metadataTasks.List(ctx, id, batch)
}
func (uc *UseCase) RetryMetadataTasks(ctx context.Context, id uint, batch string, ids []uint, operator uint) error {
	if uc.metadataTasks == nil {
		return fmt.Errorf("后台同步未配置")
	}
	return uc.metadataTasks.Retry(ctx, id, batch, ids, operator)
}

// RunMetadataTask is shared by workers and the real-database integration tests.
// Claim and completion both use fencing tokens so recovered work cannot be
// overwritten by a stale process.
func (uc *UseCase) RunMetadataTask(ctx context.Context) (bool, error) {
	if uc.metadataTasks == nil {
		return false, nil
	}
	task, err := uc.metadataTasks.Claim(ctx)
	if err != nil || task == nil {
		return false, err
	}
	runCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	done := make(chan struct{})
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-runCtx.Done():
				return
			case <-ticker.C:
				ok, err := uc.metadataTasks.UpdateTask(runCtx, task, "running", 20, "正在采集结构")
				if err != nil || !ok {
					cancel()
					return
				}
			}
		}
	}()
	target, err := uc.ResolveDatabaseTarget(runCtx, task.InstanceID, task.DatabaseName)
	if err == nil && uc.metadataTaskAuthorize != nil {
		err = uc.metadataTaskAuthorize(runCtx, task.OperatorID, target)
	}
	if err == nil {
		progressCtx := context.WithValue(runCtx, metadataProgressKey{}, func(progress int) {
			ok, err := uc.metadataTasks.UpdateTask(runCtx, task, "running", progress, "正在同步结构")
			if err != nil || !ok {
				cancel()
			}
		})
		_, err = uc.SyncMetadata(WithDatabaseTarget(progressCtx, target), task.InstanceID)
	}
	close(done)
	<-heartbeatDone
	status, message := "success", "元数据同步成功"
	if err != nil {
		status, message = "failed", trimText(err.Error(), 500)
	}
	finishCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	_, finishErr := uc.metadataTasks.UpdateTask(finishCtx, task, status, 100, message)
	return true, finishErr
}

type MetadataScheduler struct {
	uc     *UseCase
	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

func NewMetadataScheduler(uc *UseCase) *MetadataScheduler { return &MetadataScheduler{uc: uc} }
func (s *MetadataScheduler) Start(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		return
	}
	ctx, s.cancel = context.WithCancel(ctx)
	s.done = make(chan struct{})
	go func() {
		defer close(s.done)
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for ctx.Err() == nil {
					worked, err := s.uc.RunMetadataTask(ctx)
					if !worked || err != nil {
						select {
						case <-ctx.Done():
							return
						case <-time.After(2 * time.Second):
						}
					}
				}
			}()
		}
		wg.Wait()
	}()
}
func (s *MetadataScheduler) Stop(ctx context.Context) error {
	s.mu.Lock()
	if s.cancel == nil {
		s.mu.Unlock()
		return nil
	}
	s.cancel()
	done := s.done
	s.mu.Unlock()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
