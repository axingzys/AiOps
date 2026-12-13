package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/pkg/response"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type k8sReconcilePodResult struct {
	Namespace         string     `json:"namespace"`
	PodName           string     `json:"podName"`
	PodUID            string     `json:"podUid"`
	Container         string     `json:"container"`
	LogPath           string     `json:"logPath"`
	Phase             string     `json:"phase"`
	Ready             bool       `json:"ready"`
	RestartCount      int32      `json:"restartCount"`
	CheckpointPresent bool       `json:"checkpointPresent"`
	LastCollectAt     *time.Time `json:"lastCollectAt,omitempty"`
	LastLineHash      string     `json:"lastLineHash,omitempty"`
	LastOffset        int64      `json:"lastOffset"`
	Status            string     `json:"status"`
	Reason            string     `json:"reason,omitempty"`
}

// ReconcileK8sIngressSource compares live Ingress Controller pods with stored checkpoints.
func (h *Handler) ReconcileK8sIngressSource(c *gin.Context) {
	if !h.requireNginxPermission(c, nginxPermSourceManage) {
		return
	}
	id, ok := parseUintPath(c, "id")
	if !ok {
		return
	}
	source, err := h.repo.GetSourceByID(uint(id))
	if err != nil {
		response.ErrorCode(c, http.StatusNotFound, "数据源不存在")
		return
	}
	if source.Type != model.SourceTypeK8sIngress {
		response.ErrorCode(c, http.StatusBadRequest, "该数据源不是 K8s Ingress 类型")
		return
	}
	if source.ClusterID == nil || *source.ClusterID == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "K8s 数据源未关联集群")
		return
	}
	selector := strings.TrimSpace(source.K8sPodSelector)
	if selector == "" {
		response.ErrorCode(c, http.StatusBadRequest, "K8s 数据源未配置 Pod selector")
		return
	}

	if !h.requireSourceAccess(c, source) {
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()

	clientset, err := k8sservice.NewClusterService(h.db).GetCachedClientset(ctx, *source.ClusterID)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "获取 Kubernetes 集群连接失败: "+err.Error())
		return
	}
	namespace := strings.TrimSpace(source.Namespace)
	if namespace == "" {
		namespace = corev1.NamespaceAll
	}
	pods, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询 Ingress Controller Pod 失败: "+err.Error())
		return
	}

	results := make([]k8sReconcilePodResult, 0, len(pods.Items))
	seenPaths := map[string]struct{}{}
	staleThreshold := time.Duration(source.CollectInterval*2) * time.Second
	if staleThreshold <= 0 {
		staleThreshold = 2 * time.Minute
	}
	for _, pod := range pods.Items {
		container := strings.TrimSpace(source.K8sContainerName)
		restartCount, ready := podContainerState(pod, container)
		path := k8sLogSourcePath(source, pod.Name, string(pod.UID))
		seenPaths[path] = struct{}{}
		checkpoint, err := h.getCollectCheckpoint(source, path)
		if err != nil && err != gorm.ErrRecordNotFound {
			response.ErrorCode(c, http.StatusInternalServerError, "读取 K8s checkpoint 失败: "+err.Error())
			return
		}
		item := k8sReconcilePodResult{
			Namespace:    pod.Namespace,
			PodName:      pod.Name,
			PodUID:       string(pod.UID),
			Container:    container,
			LogPath:      path,
			Phase:        string(pod.Status.Phase),
			Ready:        ready,
			RestartCount: restartCount,
			Status:       "missing_checkpoint",
			Reason:       "该 Pod 暂无 checkpoint，首次采集会按 collectInterval 回看日志",
		}
		if checkpoint != nil && checkpoint.ID > 0 {
			item.CheckpointPresent = true
			item.LastCollectAt = checkpoint.LastCollectAt
			item.LastLineHash = checkpoint.LastLineHash
			item.LastOffset = checkpoint.LastOffset
			item.Status = "ok"
			item.Reason = ""
			if checkpoint.LastCollectAt != nil && time.Since(*checkpoint.LastCollectAt) > staleThreshold {
				item.Status = "stale"
				item.Reason = fmt.Sprintf("checkpoint 超过 %s 未更新", staleThreshold.String())
			}
		}
		results = append(results, item)
	}

	var checkpointRows []model.NginxCollectCheckpoint
	if err := h.db.Where("source_id = ? AND source_identity_hash = ?", source.ID, checkpointIdentityHash(sourceCheckpointIdentity(source))).
		Find(&checkpointRows).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "查询 checkpoint 列表失败: "+err.Error())
		return
	}
	orphanCount := 0
	for _, checkpoint := range checkpointRows {
		if strings.HasPrefix(checkpoint.FilePath, "k8s://") {
			if _, ok := seenPaths[checkpoint.FilePath]; !ok {
				orphanCount++
			}
		}
	}

	response.Success(c, gin.H{
		"sourceId":          source.ID,
		"clusterId":         source.ClusterID,
		"namespace":         source.Namespace,
		"selector":          source.K8sPodSelector,
		"container":         source.K8sContainerName,
		"podCount":          len(results),
		"orphanCheckpoint":  orphanCount,
		"checkpointCount":   len(checkpointRows),
		"staleThresholdSec": int64(staleThreshold.Seconds()),
		"pods":              results,
	})
}

func podContainerState(pod corev1.Pod, containerName string) (int32, bool) {
	if containerName == "" && len(pod.Status.ContainerStatuses) > 0 {
		status := pod.Status.ContainerStatuses[0]
		return status.RestartCount, status.Ready
	}
	for _, status := range pod.Status.ContainerStatuses {
		if status.Name == containerName {
			return status.RestartCount, status.Ready
		}
	}
	return 0, false
}
