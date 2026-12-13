package model

import "time"

// An identity is independent of both its RBAC bindings and its credentials.
// Discovered identities are materialized only when an administrator submits work.
type ClientAccessIdentity struct {
	ID                string    `gorm:"size:36;primaryKey" json:"id"`
	ClusterID         uint      `gorm:"not null;index" json:"clusterId"`
	Kind              string    `gorm:"size:24;not null" json:"kind"`
	Name              string    `gorm:"size:253;not null" json:"name"`
	Namespace         string    `gorm:"size:63;not null" json:"namespace"`
	ServiceAccountUID string    `gorm:"size:64" json:"-"`
	CreatedBy         uint      `gorm:"not null" json:"createdBy"`
	CreatedAt         time.Time `json:"createdAt"`
}

func (ClientAccessIdentity) TableName() string { return "k8s_client_access_identities" }

type ClientAccessCredential struct {
	ID               string     `gorm:"size:36;primaryKey" json:"id"`
	IdentityID       string     `gorm:"size:36;not null;index" json:"identityId"`
	ClusterID        uint       `gorm:"not null;index" json:"clusterId"`
	Kind             string     `gorm:"size:24;not null" json:"kind"`
	State            string     `gorm:"size:24;not null" json:"state"`
	MaterialCipher   string     `gorm:"type:longtext;not null" json:"-"`
	OperationID      string     `gorm:"size:36;not null;index" json:"operationId"`
	Fingerprint      string     `gorm:"size:64" json:"fingerprint,omitempty"`
	DefaultNamespace string     `gorm:"size:63" json:"defaultNamespace"`
	SubjectUID       string     `gorm:"size:64" json:"-"`
	CreatedBy        uint       `gorm:"not null" json:"createdBy"`
	CreatedAt        time.Time  `json:"createdAt"`
	ExpiresAt        *time.Time `gorm:"precision:3" json:"expiresAt,omitempty"`
}

func (ClientAccessCredential) TableName() string { return "k8s_client_access_credentials" }

// This records a binding touched by this feature, not a claim about all effective
// permissions. Live RBAC is the source of truth; shared bindings retain others.
type ClientAccessGrant struct {
	ID          string    `gorm:"size:36;primaryKey" json:"id"`
	IdentityID  string    `gorm:"size:36;not null;index" json:"identityId"`
	ClusterID   uint      `gorm:"not null;index" json:"clusterId"`
	BindingKind string    `gorm:"size:24;not null" json:"bindingKind"`
	BindingName string    `gorm:"size:253;not null" json:"bindingName"`
	Namespace   string    `gorm:"size:63" json:"namespace"`
	BindingUID  string    `gorm:"size:64;not null" json:"-"`
	RoleKind    string    `gorm:"size:24" json:"roleKind"`
	RoleName    string    `gorm:"size:253" json:"roleName"`
	State       string    `gorm:"size:24" json:"state"`
	Source      string    `gorm:"size:24" json:"source"`
	OperationID string    `gorm:"size:36;index" json:"operationId"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

func (ClientAccessGrant) TableName() string { return "k8s_client_access_grants" }

type ClientAccessAudit struct {
	ID          uint64    `gorm:"primaryKey" json:"id"`
	IdentityID  string    `gorm:"size:36;not null;index" json:"identityId"`
	ClusterID   uint      `gorm:"not null;index" json:"clusterId"`
	ActorID     uint      `gorm:"not null" json:"actorId"`
	Action      string    `gorm:"size:32;not null" json:"action"`
	Namespace   string    `gorm:"size:63" json:"namespace"`
	BindingName string    `gorm:"size:253" json:"bindingName,omitempty"`
	OperationID string    `gorm:"size:36;index" json:"operationId,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
}

func (ClientAccessAudit) TableName() string { return "k8s_client_access_audits" }
