package capability

import "encoding/json"

// RevisionQuerySpec intentionally exposes only public-UID search, pagination,
// and deterministic sorting. Revision history is immutable, so there are no
// state filters whose meaning could drift between clients and servers.
var RevisionQuerySpec = QuerySpec{
	SortFields:  keyset("revisionNumber", "createdAt", "id"),
	DefaultSort: []SortField{{Field: "revisionNumber", Direction: "desc"}, {Field: "id", Direction: "desc"}},
}

// RevisionSecretRefMetadata is deliberately less expressive than
// SecretRefMetadata. Historical revisions may outlive the caller's permission
// to enumerate secret names, tenant identifiers, or canonical references. Only
// the immutable version and the kind of scope are therefore exposed.
type RevisionSecretRefMetadata struct {
	Provider string `json:"provider"`
	Version  string `json:"version"`
	Scope    string `json:"scope"`
}

type RevisionDetail struct {
	RevisionSummary
	ArtifactDigest          string                      `json:"artifactDigest"`
	EffectiveValuesRedacted json.RawMessage             `json:"effectiveValuesRedacted"`
	SecretRefs              []RevisionSecretRefMetadata `json:"secretRefs"`
	Resources               []ResourceSummary           `json:"resources"`
}

type PagedRevisionPayload struct {
	SchemaVersion string            `json:"schemaVersion"`
	Items         []RevisionSummary `json:"items"`
	Page          int               `json:"page"`
	PageSize      int               `json:"pageSize"`
	Total         int64             `json:"total"`
}

type RevisionDetailPayload struct {
	SchemaVersion string         `json:"schemaVersion"`
	Revision      RevisionDetail `json:"revision"`
}

type RecoveryHoldDetail struct {
	RecoveryHoldSummary
	EvidenceRedacted json.RawMessage `json:"evidenceRedacted"`
}

type RecoveryHoldPayload struct {
	SchemaVersion  string              `json:"schemaVersion"`
	InstallationID string              `json:"installationId"`
	RecoveryHold   *RecoveryHoldDetail `json:"recoveryHold"`
}

type DriftState string

const (
	DriftClean     DriftState = "Clean"
	DriftModified  DriftState = "Modified"
	DriftMissing   DriftState = "Missing"
	DriftUnmanaged DriftState = "Unmanaged"
	DriftUnknown   DriftState = "Unknown"
)

// InstallationDiffPayload is a projection of the last persisted observation.
// A GET never performs an implicit live scan. DetailAvailable remains false
// until a worker persists a per-resource comparison result.
type InstallationDiffPayload struct {
	SchemaVersion     string            `json:"schemaVersion"`
	InstallationID    string            `json:"installationId"`
	RevisionID        *string           `json:"revisionId"`
	State             DriftState        `json:"state"`
	ReasonCode        string            `json:"reasonCode"`
	ObservedAt        *string           `json:"observedAt"`
	LiveReadPerformed bool              `json:"liveReadPerformed"`
	DetailAvailable   bool              `json:"detailAvailable"`
	DesiredResources  []ResourceSummary `json:"desiredResources"`
}
