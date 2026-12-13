package model

import "time"

// CIReleaseCredential delegates only one container of one Deployment incarnation.
// The random bearer secret is returned once; only its SHA-256 hash is stored.
type CIReleaseCredential struct {
	ID        string      `gorm:"size:36;primaryKey" json:"id"`
	ActorID   uint        `gorm:"not null;index" json:"actorId"`
	Name      string      `gorm:"size:100;not null" json:"name"`
	TokenHash string      `gorm:"size:64;not null;uniqueIndex" json:"-"`
	Target    ResourceRef `gorm:"serializer:json;type:text;not null" json:"target"`
	Container string      `gorm:"size:63;not null" json:"container"`
	ExpiresAt time.Time   `gorm:"precision:3;not null;index" json:"expiresAt"`
	RevokedAt *time.Time  `gorm:"precision:3" json:"revokedAt,omitempty"`
	CreatedAt time.Time   `gorm:"precision:3" json:"createdAt"`
}

func (CIReleaseCredential) TableName() string { return "k8s_ci_release_credentials" }
