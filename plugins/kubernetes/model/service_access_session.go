package model

import "time"

type ServiceAccessSession struct {
	ID                  string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	ActorID             uint       `gorm:"not null;uniqueIndex:idx_service_access_actor_key" json:"-"`
	IdempotencyKey      string     `gorm:"type:varchar(128);not null;uniqueIndex:idx_service_access_actor_key" json:"-"`
	RequestDigest       string     `gorm:"type:varchar(64);not null" json:"-"`
	ClusterID           uint       `gorm:"not null;index" json:"clusterId"`
	Namespace           string     `gorm:"type:varchar(63);not null" json:"namespace"`
	ServiceName         string     `gorm:"type:varchar(63);not null" json:"serviceName"`
	ServiceUID          string     `gorm:"column:service_uid;type:varchar(128);not null" json:"serviceUid"`
	Port                int32      `gorm:"not null" json:"port"`
	Protocol            string     `gorm:"type:varchar(8);not null" json:"protocol"`
	Status              string     `gorm:"type:varchar(32);not null" json:"status"`
	Reason              string     `gorm:"type:varchar(255);not null" json:"reason"`
	BootstrapHash       string     `gorm:"type:varchar(64);index" json:"-"`
	BootstrapExpiresAt  time.Time  `json:"-"`
	BootstrapConsumedAt *time.Time `json:"-"`
	CookieHash          string     `gorm:"type:varchar(64);index" json:"-"`
	CreatedAt           time.Time  `json:"createdAt"`
	UpdatedAt           time.Time  `json:"updatedAt"`
	ExpiresAt           time.Time  `gorm:"not null;index" json:"expiresAt"`
	ClosedAt            *time.Time `json:"closedAt,omitempty"`
}

func (ServiceAccessSession) TableName() string { return "k8s_service_access_sessions" }

// Requests are recorded without URL query, body, headers or credentials.
type ServiceAccessEvent struct {
	ID         uint64    `gorm:"primaryKey" json:"id"`
	SessionID  string    `gorm:"type:varchar(36);index;not null" json:"sessionId"`
	Event      string    `gorm:"type:varchar(32);not null" json:"event"`
	HTTPStatus int       `json:"httpStatus"`
	Bytes      int64     `json:"bytes"`
	CreatedAt  time.Time `json:"createdAt"`
}

func (ServiceAccessEvent) TableName() string { return "k8s_service_access_events" }
