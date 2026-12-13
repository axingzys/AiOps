// Package agentlogs defines the host-scoped application log collection protocol.
package agentlogs

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"
)

const MinVersion = "opshub-agent/0.2.14"

const BulkMinVersion = "opshub-agent/0.2.16"
const ControlMinVersion = "opshub-agent/0.2.17"
const BackfillMinVersion = "opshub-agent/0.2.24"
const BackfillReadLimit = 64 << 20
const MaxSources = 128

type Source struct {
	ID          uint     `json:"id"`
	Application string   `json:"application"`
	Directory   string   `json:"directory"`
	Files       []string `json:"files"`
	Revision    string   `json:"revision"`
	Format      string   `json:"format,omitempty"`
}

type Assignment struct {
	Sources          []Source        `json:"sources"`
	Discovery        []DiscoveryTask `json:"discovery,omitempty"`
	Controls         []Control       `json:"controls,omitempty"`
	MinimumTimestamp int64           `json:"minimumTimestamp,omitempty"`
	Backfill         *BackfillTask   `json:"backfill,omitempty"`
}

type BackfillTask struct {
	ID              uint      `json:"id"`
	Source          Source    `json:"source"`
	ControlRevision uint      `json:"controlRevision"`
	File            string    `json:"file"`
	StartAt         time.Time `json:"startAt"`
	EndAt           time.Time `json:"endAt"`
	Snapshot        string    `json:"snapshot,omitempty"`
	SnapshotBytes   int64     `json:"snapshotBytes"`
	Offset          int64     `json:"offset"`
}

type BackfillEntry struct {
	Timestamp int64  `json:"timestamp"`
	Level     string `json:"level"`
	Message   string `json:"message"`
}

type BackfillBatch struct {
	Snapshot      string          `json:"snapshot"`
	SnapshotBytes int64           `json:"snapshotBytes"`
	Offset        int64           `json:"offset"`
	NextOffset    int64           `json:"nextOffset"`
	Entries       []BackfillEntry `json:"entries"`
	Skipped       int             `json:"skipped"`
	Done          bool            `json:"done"`
	Error         string          `json:"error,omitempty"`
}

// Control revision is separate from the file configuration digest, preserving
// compatibility with older Agents while fencing earlier collection sessions.
type Control struct {
	SourceID       uint   `json:"sourceId"`
	Revision       uint   `json:"revision"`
	State          string `json:"state"`
	ConfigRevision string `json:"configRevision,omitempty"`
}
type ControlResult struct {
	Control
	Error string `json:"error,omitempty"`
}

func Revision(source Source) string {
	source.Revision = ""
	raw, _ := json.Marshal(source)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16])
}

type Health struct {
	Backfilling     bool       `json:"backfilling,omitempty"`
	PendingBatches  int        `json:"pendingBatches,omitempty"`
	UnreadBytes     int64      `json:"unreadBytes,omitempty"`
	OldestPendingAt *time.Time `json:"oldestPendingAt,omitempty"`
	ControlRevision uint       `json:"controlRevision,omitempty"`
	Warning         string     `json:"warning,omitempty"`
	Healthy         bool       `json:"healthy"`
	Revision        string     `json:"revision"`
	Error           string     `json:"error,omitempty"`
	ActiveFiles     int        `json:"activeFiles"`
	PendingBytes    int64      `json:"pendingBytes"`
	UploadedLines   uint64     `json:"uploadedLines"`
}
