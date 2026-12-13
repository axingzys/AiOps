package model

import "time"

// HelmReleasePlan stores only encrypted execution material and a redacted plan.
// Values, chart archives and manifests must never be serialized from this model.
type HelmReleasePlan struct {
	ID                string    `gorm:"type:varchar(36);primaryKey" json:"id"`
	ActorID           uint      `gorm:"not null;index" json:"actorId"`
	ClusterID         uint      `gorm:"not null;index" json:"clusterId"`
	Namespace         string    `gorm:"type:varchar(63);not null" json:"namespace"`
	ReleaseName       string    `gorm:"type:varchar(53);not null" json:"releaseName"`
	Action            string    `gorm:"type:varchar(16);not null" json:"action"`
	Digest            string    `gorm:"type:varchar(64);not null" json:"digest"`
	EncryptedMaterial []byte    `gorm:"type:longblob;not null" json:"-"`
	PublicJSON        string    `gorm:"type:longtext;not null" json:"-"`
	SubmissionKey     string    `gorm:"type:varchar(128);not null;default:''" json:"-"`
	ExpiresAt         time.Time `gorm:"not null;index" json:"expiresAt"`
	CreatedAt         time.Time `gorm:"not null" json:"createdAt"`
}

func (HelmReleasePlan) TableName() string { return "k8s_helm_release_plans" }
