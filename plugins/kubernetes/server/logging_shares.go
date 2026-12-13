package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"

	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const (
	errorCodeLoggingShareNotFound = "LOGGING_SHARE_NOT_FOUND"
	errorCodeLoggingShareExpired  = "LOGGING_SHARE_EXPIRED"
)

type loggingOwnedShareItem struct {
	loggingShareResponse
	Scope         string   `json:"scope"`
	Namespace     string   `json:"namespace"`
	WorkloadKind  string   `json:"workloadKind,omitempty"`
	WorkloadName  string   `json:"workloadName,omitempty"`
	Pod           string   `json:"pod,omitempty"`
	Container     string   `json:"container,omitempty"`
	Pods          []string `json:"pods,omitempty"`
	Containers    []string `json:"containers,omitempty"`
	WorkloadNames []string `json:"workloadNames,omitempty"`
	StartAt       string   `json:"startAt,omitempty"`
	EndAt         string   `json:"endAt,omitempty"`
	CreatedAt     string   `json:"createdAt"`
}

func (h *AddonHandler) ListLoggingShares(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	var records []k8smodel.LoggingQueryRecord
	if err := h.db.WithContext(c.Request.Context()).Scopes(loggingRecordScope(c.Request.Context())).
		Where("cluster_id = ? AND operator_id = ? AND shared = ? AND share_id IS NOT NULL AND share_expire > ?", clusterID, userID, true, time.Now().UTC()).
		Order("share_expire DESC").Limit(101).Find(&records).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取分享列表失败: " + err.Error()})
		return
	}
	truncated := len(records) > 100
	if truncated {
		records = records[:100]
	}
	items := make([]loggingOwnedShareItem, 0, len(records))
	for _, record := range records {
		var request map[string]any
		_ = json.Unmarshal([]byte(record.RequestJSON), &request)
		query := loggingContextFromMap(request)
		items = append(items, loggingOwnedShareItem{
			loggingShareResponse: loggingShareResponse{
				SchemaVersion: capability.SchemaVersion,
				QueryID:       record.QueryID,
				ShareID:       *record.ShareID,
				URL:           canonicalLoggingShareURL(clusterID, *record.ShareID),
				ExpiresAt:     formatTimePtr(record.ShareExpire),
			},
			Scope: record.Scope, Namespace: record.Namespace,
			WorkloadKind: record.WorkloadKind, WorkloadName: record.WorkloadName,
			Pod: record.Pod, Container: record.Container,
			Pods: query.Pods, Containers: query.Containers, WorkloadNames: query.WorkloadNames,
			StartAt: formatTimePtr(record.StartAt), EndAt: formatTimePtr(record.EndAt),
			CreatedAt: record.CreatedAt.Format(time.RFC3339),
		})
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{"items": items, "truncated": truncated}})
}

func (h *AddonHandler) RevokeLoggingShare(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	shareID := strings.TrimSpace(c.Param("shareId"))
	if shareID == "" {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "shareId 不能为空")
		return
	}
	// Match the exact token and owner in the write, so a concurrent replacement
	// link cannot be revoked by a stale UI. Receiver reads always require shared.
	result := h.db.WithContext(c.Request.Context()).Scopes(loggingRecordScope(c.Request.Context())).
		Model(&k8smodel.LoggingQueryRecord{}).
		Where("cluster_id = ? AND operator_id = ? AND share_id = ? AND shared = ? AND share_expire > ?", clusterID, userID, shareID, true, time.Now().UTC()).
		Updates(map[string]any{"shared": false, "share_id": nil, "share_expire": nil})
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "撤销分享链接失败: " + result.Error.Error()})
		return
	}
	if result.RowsAffected == 0 {
		writeLoggingError(c, http.StatusNotFound, errorCodeLoggingShareNotFound, "分享链接不存在、已过期或已撤销")
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{"shareId": shareID, "revoked": true}})
}
