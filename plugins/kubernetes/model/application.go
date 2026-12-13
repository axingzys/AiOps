package model

import "time"

// Applications are explicit workspaces (private or team-shared). Their bindings
// are explicit identities, never inferred from names, IP addresses or untrusted URLs.
// Every read re-evaluates bound resources under the requesting actor's permissions.
type Application struct {
	ID             string    `gorm:"size:36;primaryKey" json:"id"`
	ActorID        uint      `gorm:"not null;index" json:"-"`
	Visibility     string    `gorm:"size:16;not null;default:'private';index" json:"visibility"`
	Name           string    `gorm:"size:120;not null" json:"name"`
	Description    string    `gorm:"size:1000" json:"description"`
	Owner          string    `gorm:"size:120" json:"owner"`
	Environment    string    `gorm:"size:120" json:"environment"`
	BusinessSystem string    `gorm:"size:120" json:"businessSystem"`
	BindingCount   int       `gorm:"-" json:"bindingCount"`
	CanManage      bool      `gorm:"-" json:"canManage"`
	CreatedByMe    bool      `gorm:"-" json:"createdByMe"`
	CreatedAt      time.Time `gorm:"precision:3" json:"createdAt"`
	UpdatedAt      time.Time `gorm:"precision:3" json:"updatedAt"`
}

func (Application) TableName() string { return "k8s_applications" }

type ExternalAssetRef struct {
	Kind     string `json:"kind"`
	ID       uint   `json:"id"`
	Identity string `json:"identity"`
}

type ApplicationBinding struct {
	ID            string            `gorm:"size:36;primaryKey" json:"-"`
	ApplicationID string            `gorm:"size:36;not null;uniqueIndex:idx_application_binding_target,priority:1;index" json:"-"`
	ActorID       uint              `gorm:"not null;index" json:"-"`
	TargetHash    string            `gorm:"size:64;not null;uniqueIndex:idx_application_binding_target,priority:2" json:"-"`
	Kind          string            `gorm:"size:16;not null" json:"-"`
	ResourceRef   *ResourceRef      `gorm:"serializer:json;type:text" json:"-"`
	ExternalRef   *ExternalAssetRef `gorm:"serializer:json;type:text" json:"-"`
	CreatedAt     time.Time         `gorm:"precision:3" json:"-"`
}

func (ApplicationBinding) TableName() string { return "k8s_application_bindings" }

type ApplicationNote struct {
	ID            string    `gorm:"size:36;primaryKey" json:"id"`
	ApplicationID string    `gorm:"size:36;not null;index" json:"-"`
	ActorID       uint      `gorm:"not null;index" json:"-"`
	Category      string    `gorm:"size:24;not null" json:"category"`
	Text          string    `gorm:"size:2000;not null" json:"text"`
	AuthorName    string    `gorm:"-" json:"authorName,omitempty"`
	CanDelete     bool      `gorm:"-" json:"canDelete"`
	CreatedAt     time.Time `gorm:"precision:3;index" json:"createdAt"`
}

func (ApplicationNote) TableName() string { return "k8s_application_notes" }

// Non-ready views deliberately omit identities, display names and links.
type ApplicationBindingView struct {
	BindingID   string            `json:"bindingId"`
	Kind        string            `json:"kind"`
	Status      string            `json:"status"`
	ResourceRef *ResourceRef      `json:"resourceRef,omitempty"`
	ExternalRef *ExternalAssetRef `json:"externalRef,omitempty"`
	DisplayName string            `json:"displayName,omitempty"`
	VerifiedAt  *time.Time        `json:"verifiedAt,omitempty"`
}

type ApplicationResourceResolution struct {
	Ref         ResourceRef `json:"ref"`
	Status      string      `json:"status"` // ready, forbidden, missing, stale, unavailable
	DisplayName string      `json:"displayName,omitempty"`
	VerifiedAt  time.Time   `json:"verifiedAt"`
}
type ExternalAssetResolution struct {
	Ref         ExternalAssetRef `json:"ref"`
	Status      string           `json:"status"`
	DisplayName string           `json:"displayName,omitempty"`
	VerifiedAt  time.Time        `json:"verifiedAt"`
}

type EvidenceWindow struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}
type EvidenceLink struct {
	Path  string            `json:"path"`
	Query map[string]string `json:"query"`
}
type EvidenceItem struct {
	ID          string        `json:"id"`
	Source      string        `json:"source"`
	BindingID   string        `json:"bindingId"`
	Kind        string        `json:"kind"`
	Title       string        `json:"title"`
	Status      string        `json:"status"`
	Severity    string        `json:"severity"`
	EventTime   *time.Time    `json:"eventTime"`
	ReceivedAt  *time.Time    `json:"receivedAt"`
	CollectedAt time.Time     `json:"collectedAt"`
	TimeBasis   string        `json:"timeBasis"`
	Link        *EvidenceLink `json:"link,omitempty"`
	SourceRef   *ResourceRef  `json:"sourceRef,omitempty"`
}
type EvidenceSourceResult struct {
	Source      string         `json:"source"`
	BindingID   string         `json:"bindingId"`
	Status      string         `json:"status"` // available, empty, forbidden, unavailable, linked
	Items       []EvidenceItem `json:"items"`
	Link        *EvidenceLink  `json:"link,omitempty"`
	CollectedAt time.Time      `json:"collectedAt"`
	Truncated   bool           `json:"truncated"`
	WarningCode string         `json:"warningCode,omitempty"`
}
type ApplicationTimeline struct {
	ContextID              string                   `json:"contextId"`
	Window                 EvidenceWindow           `json:"window"`
	Bindings               []ApplicationBindingView `json:"bindings"`
	Sources                []EvidenceSourceResult   `json:"sources"`
	Items                  []EvidenceItem           `json:"items"`
	Notes                  []ApplicationNote        `json:"notes"`
	NotesAreUserStatements bool                     `json:"notesAreUserStatements"`
	NotesTruncated         bool                     `json:"notesTruncated"`
	CollectedAt            time.Time                `json:"collectedAt"`
	Partial                bool                     `json:"partial"`
}
