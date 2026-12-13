package asset

import (
	"context"
	"errors"
	"time"
)

const (
	AgentUpgradePending = "pending"
	AgentUpgradeRunning = "running"
	AgentUpgradeSuccess = "success"
	AgentUpgradeFailed  = "failed"
	AgentUpgradeSkipped = "skipped"

	AgentUpgradeExecutionTimeout = 12 * time.Minute
	AgentOperationLeaseDuration  = 15 * time.Minute
)

var (
	ErrAgentOperationBusy          = errors.New("主机已有 Agent 操作排队或执行中")
	ErrAgentUpgradeRequestConflict = errors.New("请求编号已用于另一批升级，请刷新后重新提交")
)

// Upgrade records deliberately survive Agent uninstall/reinstall. No credentials
// or registration tokens are stored in the durable queue.
type AgentUpgradeBatch struct {
	ID             uint      `gorm:"primaryKey" json:"id"`
	CreatedAt      time.Time `json:"createdAt"`
	OperatorID     uint      `gorm:"not null;uniqueIndex:idx_agent_upgrade_request" json:"-"`
	RequestID      string    `gorm:"type:varchar(64);not null;uniqueIndex:idx_agent_upgrade_request" json:"-"`
	RequestHash    string    `gorm:"type:varchar(64);not null" json:"-"`
	CurrentVersion string    `gorm:"type:varchar(50);not null" json:"currentVersion"`
	BaseURL        string    `gorm:"type:varchar(2048);not null" json:"-"`
}

func (AgentUpgradeBatch) TableName() string { return "asset_agent_upgrade_batches" }

type AgentUpgradeItem struct {
	ID         uint       `gorm:"primaryKey" json:"id"`
	BatchID    uint       `gorm:"not null;index" json:"batchId"`
	HostID     uint       `gorm:"not null;index" json:"hostId"`
	HostName   string     `gorm:"type:varchar(255)" json:"hostName"`
	Owner      string     `gorm:"type:varchar(64);not null" json:"-"`
	Status     string     `gorm:"type:varchar(32);not null;index:idx_agent_upgrade_queue,priority:1" json:"status"`
	Stage      string     `gorm:"type:varchar(64)" json:"stage"`
	Message    string     `gorm:"type:text" json:"message"`
	JobID      uint       `json:"jobId,omitempty"`
	StartedAt  *time.Time `gorm:"index:idx_agent_upgrade_queue,priority:2" json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	UpdatedAt  time.Time  `json:"updatedAt"`
}

func (AgentUpgradeItem) TableName() string { return "asset_agent_upgrade_items" }

// A queued upgrade holds its host until completion. Other lifecycle operations
// use bounded leases; ownership checks prevent an old worker releasing a new one.
type AgentOperationLock struct {
	HostID    uint   `gorm:"primaryKey;autoIncrement:false"`
	Owner     string `gorm:"type:varchar(64);not null"`
	ExpiresAt *time.Time
}

func (AgentOperationLock) TableName() string { return "asset_agent_operation_locks" }

type AgentUpgradeBatchVO struct {
	ID             uint                `json:"id"`
	CurrentVersion string              `json:"currentVersion"`
	Status         string              `json:"status"`
	Total          int                 `json:"total"`
	Pending        int                 `json:"pending"`
	Running        int                 `json:"running"`
	Success        int                 `json:"success"`
	Failed         int                 `json:"failed"`
	Skipped        int                 `json:"skipped"`
	CreatedAt      time.Time           `json:"createdAt"`
	Items          []*AgentUpgradeItem `json:"items,omitempty"`
}

type AgentUpgradeRepo interface {
	CreateBatch(context.Context, *AgentUpgradeBatch, []*AgentUpgradeItem) (*AgentUpgradeBatch, error)
	GetBatch(context.Context, uint, uint) (*AgentUpgradeBatch, []*AgentUpgradeItem, error)
	ListBatches(context.Context, uint) ([]*AgentUpgradeBatch, error)
	ClaimNext(context.Context) (*AgentUpgradeBatch, *AgentUpgradeItem, error)
	UpdateItem(context.Context, *AgentUpgradeItem) error
	RecoverInterrupted(context.Context, time.Time) error
	AcquireHost(context.Context, uint, string, time.Time) error
	ReleaseHost(context.Context, uint, string) error
}
