package model

import "time"

// APMExternalEndpointAlias stores team-shared business aliases and remarks for
// external middleware or third-party HTTP endpoints discovered in APM topology.
type APMExternalEndpointAlias struct {
	ID            uint      `gorm:"primarykey" json:"id"`
	ClusterID     uint      `gorm:"not null;uniqueIndex:idx_k8s_apm_ext_alias_target,priority:1" json:"clusterId"`
	CanonicalPeer string    `gorm:"column:canonical_peer;size:191;not null;uniqueIndex:idx_k8s_apm_ext_alias_target,priority:2" json:"canonical"`
	Alias         string    `gorm:"size:100;not null" json:"alias"`
	Remark        string    `gorm:"size:500" json:"remark"`
	UpdatedBy     uint      `gorm:"column:updated_by" json:"updatedBy"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

func (APMExternalEndpointAlias) TableName() string {
	return "k8s_apm_external_aliases"
}
