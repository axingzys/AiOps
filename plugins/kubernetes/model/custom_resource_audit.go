package model

import "time"

// CustomResourceAudit deliberately has no request, YAML, before/after body,
// free-text error, annotation, condition message, or user-supplied diff fields.
// Custom resources may carry secrets under arbitrary schema-defined fields.
type CustomResourceAudit struct {
	ID                   string      `gorm:"size:36;primaryKey" json:"id"`
	ActorID              uint        `gorm:"not null;index:idx_custom_resource_audit_actor_target,priority:1" json:"actorId"`
	TargetHash           string      `gorm:"size:64;not null;index:idx_custom_resource_audit_actor_target,priority:2" json:"-"`
	Target               ResourceRef `gorm:"serializer:json;type:text;not null" json:"target"`
	BeforeHash           string      `gorm:"size:64;not null" json:"beforeHash"`
	DesiredHash          string      `gorm:"size:64;not null" json:"desiredHash"`
	RequestDigest        string      `gorm:"size:64;not null" json:"requestDigest"`
	Status               string      `gorm:"size:32;not null" json:"status"`
	ErrorCode            string      `gorm:"size:64" json:"errorCode,omitempty"`
	ResourceVersionAfter string      `gorm:"size:128" json:"resourceVersionAfter,omitempty"`
	CreatedAt            time.Time   `gorm:"precision:3;index:idx_custom_resource_audit_actor_target,priority:3" json:"createdAt"`
	UpdatedAt            time.Time   `gorm:"precision:3" json:"updatedAt"`
}

func (CustomResourceAudit) TableName() string { return "k8s_custom_resource_audits" }
