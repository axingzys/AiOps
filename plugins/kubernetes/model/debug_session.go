package model

import "time"

// DebugSession records an irreversible ephemeral-container addition. Closing
// this access session never deletes the target Pod or its container record.
type DebugSession struct {
	ID                 string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	ActorID            uint       `gorm:"not null;uniqueIndex:idx_debug_actor_key" json:"actorId"`
	IdempotencyKey     string     `gorm:"type:varchar(128);not null;uniqueIndex:idx_debug_actor_key" json:"-"`
	RequestDigest      string     `gorm:"type:varchar(64);not null" json:"-"`
	ClusterID          uint       `gorm:"not null;index" json:"clusterId"`
	Namespace          string     `gorm:"type:varchar(63);not null" json:"namespace"`
	PodName            string     `gorm:"type:varchar(253);not null" json:"podName"`
	PodUID             string     `gorm:"column:pod_uid;type:varchar(128);not null" json:"podUid"`
	PodResourceVersion string     `gorm:"type:varchar(128);not null" json:"-"`
	TargetContainer    string     `gorm:"type:varchar(63);not null" json:"targetContainer"`
	ContainerName      string     `gorm:"type:varchar(63);not null" json:"containerName"`
	Image              string     `gorm:"type:varchar(512);not null" json:"image"`
	Status             string     `gorm:"type:varchar(32);not null" json:"status"`
	Reason             string     `gorm:"type:varchar(255);not null" json:"reason"`
	CreatedAt          time.Time  `json:"createdAt"`
	UpdatedAt          time.Time  `json:"updatedAt"`
	ExpiresAt          time.Time  `gorm:"not null;index" json:"expiresAt"`
	ClosedAt           *time.Time `json:"closedAt,omitempty"`
	TerminalSessionID  *uint      `json:"terminalSessionId,omitempty"`
}

func (DebugSession) TableName() string { return "k8s_debug_sessions" }
