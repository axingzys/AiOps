// Package agentfiles defines the Agent file transfer wire protocol.
package agentfiles

import "time"

const (
	MinReliableProtocolVersion           = 2
	ProtocolVersion                      = 3
	MaxUploadBytes                 int64 = 512 * 1024 * 1024
	MaxResumableUploadBytes        int64 = 4 * 1024 * 1024 * 1024
	MaxResumableChunkBytes         int64 = 16 * 1024 * 1024
	RecommendedResumableChunkBytes int64 = 4 * 1024 * 1024
	MultipartOverheadBytes         int64 = 10 * 1024 * 1024
)

type Capabilities struct {
	ProtocolVersion       int    `json:"protocolVersion"`
	Upload                bool   `json:"upload"`
	Browse                bool   `json:"browse"`
	Download              bool   `json:"download"`
	ReliableCommit        bool   `json:"reliableCommit"`
	Cancel                bool   `json:"cancel"`
	Status                bool   `json:"status"`
	MaxUploadBytes        int64  `json:"maxUploadBytes"`
	AtomicCommit          bool   `json:"atomicCommit"`
	ResumableUpload       bool   `json:"resumableUpload,omitempty"`
	RangeDownload         bool   `json:"rangeDownload,omitempty"`
	MaxResumableBytes     int64  `json:"maxResumableBytes,omitempty"`
	RecommendedChunkBytes int64  `json:"recommendedChunkBytes,omitempty"`
	RootPath              string `json:"rootPath,omitempty"`
}

type ResumableInitRequest struct {
	TransferID     string `json:"transferId,omitempty"`
	Path           string `json:"path"`
	Filename       string `json:"filename"`
	Size           int64  `json:"size"`
	ConflictPolicy string `json:"conflictPolicy"`
}

type UploadResult struct {
	Status         string `json:"status"`
	TransferID     string `json:"transferId"`
	Filename       string `json:"filename"`
	RemotePath     string `json:"remotePath"`
	Size           int64  `json:"size"`
	Offset         int64  `json:"offset,omitempty"`
	TotalSize      int64  `json:"totalSize,omitempty"`
	Resumable      bool   `json:"resumable,omitempty"`
	ConflictPolicy string `json:"conflictPolicy"`
	Transport      string `json:"transport"`
	Atomic         bool   `json:"atomic"`
}

// Transfer status is uploading, committing, cancelling, uploaded, skipped,
// failed, cancelled, or unknown. Unknown must never be treated as success.
type Transfer struct {
	UploadResult
	Error     string    `json:"error,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}
