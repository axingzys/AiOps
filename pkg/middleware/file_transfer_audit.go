package middleware

import (
	"encoding/json"

	"github.com/gin-gonic/gin"
)

const fileTransferAuditKey = "opshub.file-transfer-audit"

// FileTransferAuditMetadata contains only explicit transfer metadata. Upload
// handlers can populate this without parsing or retaining any file contents.
type FileTransferAuditMetadata struct {
	HostID         uint   `json:"hostId"`
	SessionID      uint   `json:"sessionId"`
	TransferID     string `json:"transferId,omitempty"`
	Path           string `json:"path,omitempty"`
	Filename       string `json:"filename,omitempty"`
	Size           int64  `json:"size"`
	ConflictPolicy string `json:"conflictPolicy,omitempty"`
	Status         string `json:"status"`
	Error          string `json:"error,omitempty"`
}

func SetFileTransferAuditMetadata(c *gin.Context, metadata FileTransferAuditMetadata) {
	metadata.TransferID = sanitizeAuditMetadataText(metadata.TransferID, 128)
	metadata.Path = sanitizeAuditMetadataText(metadata.Path, 4096)
	metadata.Filename = sanitizeAuditMetadataText(metadata.Filename, 255)
	metadata.ConflictPolicy = sanitizeAuditMetadataText(metadata.ConflictPolicy, 32)
	metadata.Status = sanitizeAuditMetadataText(metadata.Status, 32)
	metadata.Error = sanitizeAuditMetadataText(metadata.Error, 1024)
	encoded, err := json.Marshal(metadata)
	if err == nil {
		c.Set(fileTransferAuditKey, string(encoded))
	}
}
