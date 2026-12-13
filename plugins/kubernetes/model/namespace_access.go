package model

import "time"

// NamespaceAccessGrant is separate from platform login accounts and SA tokens.
// A certificate's CN is a cluster-wide identity; each row grants one namespace.
type NamespaceAccessGrant struct {
	ID               string     `gorm:"size:36;primaryKey" json:"id"`
	ClusterID        uint       `gorm:"not null;uniqueIndex:idx_namespace_access_identity,priority:1" json:"clusterId"`
	Username         string     `gorm:"size:63;not null;uniqueIndex:idx_namespace_access_identity,priority:2" json:"username"`
	Namespace        string     `gorm:"size:63;not null;uniqueIndex:idx_namespace_access_identity,priority:3" json:"namespace"`
	RoleName         string     `gorm:"size:16;not null" json:"roleName"`
	ValidityDays     int        `gorm:"not null" json:"validityDays"`
	Remark           string     `gorm:"size:500" json:"remark"`
	State            string     `gorm:"size:32;not null" json:"state"`
	OperationID      string     `gorm:"size:36;not null;index" json:"operationId"`
	CredentialCipher string     `gorm:"type:longtext;not null" json:"-"`
	RequestKey       string     `gorm:"size:128;not null;uniqueIndex:idx_namespace_access_request,priority:2" json:"-"`
	RequestHash      string     `gorm:"size:64;not null" json:"-"`
	CreatedBy        uint       `gorm:"not null;uniqueIndex:idx_namespace_access_request,priority:1" json:"createdBy"`
	CreatorName      string     `gorm:"size:100" json:"creatorName"`
	ExpiresAt        *time.Time `gorm:"precision:3" json:"expiresAt,omitempty"`
	RevokedAt        *time.Time `gorm:"precision:3" json:"revokedAt,omitempty"`
	CreatedAt        time.Time  `gorm:"precision:3" json:"createdAt"`
	UpdatedAt        time.Time  `gorm:"precision:3" json:"updatedAt"`
	ErrorMessage     string     `gorm:"-" json:"errorMessage,omitempty"`
	CanDownload      bool       `gorm:"-" json:"canDownload"`
	CanRetry         bool       `gorm:"-" json:"canRetry"`
	CanManage        bool       `gorm:"-" json:"canManage"`
	CanDelete        bool       `gorm:"-" json:"canDelete"`
}

func (NamespaceAccessGrant) TableName() string { return "k8s_namespace_access_grants" }

// Audit entries never contain credentials, request/response bodies or raw API errors.
type NamespaceAccessAudit struct {
	ID          uint64    `gorm:"primaryKey" json:"id"`
	GrantID     string    `gorm:"size:36;not null;index" json:"grantId"`
	ClusterID   uint      `gorm:"not null;index" json:"clusterId"`
	ActorID     uint      `gorm:"not null" json:"actorId"`
	Action      string    `gorm:"size:24;not null" json:"action"`
	RoleName    string    `gorm:"size:16" json:"roleName"`
	OperationID string    `gorm:"size:36" json:"operationId,omitempty"`
	CreatedAt   time.Time `gorm:"precision:3" json:"createdAt"`
}

func (NamespaceAccessAudit) TableName() string { return "k8s_namespace_access_audits" }
