package server

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

// GetNodeDetail reads just the node object; metrics and Pod queries must never
// delay this response. Counts/usage are deliberately absent, not reported as zero.
func (h *ResourceHandler) GetNodeDetail(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	client, _, ok := h.nodeReadClient(c, ctx)
	if !ok {
		return
	}
	node, err := client.CoreV1().Nodes().Get(ctx, c.Param("nodeName"), metav1.GetOptions{})
	if err != nil {
		HandleK8sError(c, err, "节点")
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "data": nodeMetadata(node)})
}

func (h *ResourceHandler) nodeReadClient(c *gin.Context, ctx context.Context) (kubernetes.Interface, uint, bool) {
	clusterID, err := strconv.ParseUint(c.Query("clusterId"), 10, 32)
	if err != nil || clusterID == 0 || c.Param("nodeName") == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "无效的集群或节点"})
		return nil, 0, false
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return nil, 0, false
	}
	client, err := h.clusterService.GetClientsetForUser(ctx, uint(clusterID), userID)
	if err != nil {
		if !h.handleGetClientsetError(c, err) {
			c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群客户端失败: " + err.Error()})
		}
		return nil, 0, false
	}
	return client, uint(clusterID), true
}

type nodePodWorkload struct {
	UID       string       `json:"uid"`
	Name      string       `json:"name"`
	Namespace string       `json:"namespace"`
	Workload  *PodWorkload `json:"workload"`
}

func (h *ResourceHandler) GetNodePodWorkloads(c *gin.Context) {
	if c.Query("uid") == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请指定节点 UID"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	client, clusterID, ok := h.nodeReadClient(c, ctx)
	if !ok {
		return
	}
	data, err := readNodePodWorkloads(ctx, client, clusterID, c.Param("nodeName"), types.UID(c.Query("uid")))
	if err != nil {
		HandleK8sError(c, err, "节点容器组")
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "data": data})
}

func readNodePodWorkloads(ctx context.Context, client kubernetes.Interface, clusterID uint, name string, uid types.UID) ([]nodePodWorkload, error) {
	node, err := client.CoreV1().Nodes().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	if node.UID != uid {
		return nil, apierrors.NewConflict(schema.GroupResource{Resource: "nodes"}, name, fmt.Errorf("节点已重建，请刷新"))
	}
	pods, err := client.CoreV1().Pods("").List(ctx, metav1.ListOptions{FieldSelector: fields.OneTermEqualSelector("spec.nodeName", name).String()})
	if err != nil {
		return nil, err
	}
	resolver := newPodWorkloadResolver(ctx, client, clusterID)
	nodePods := make([]corev1.Pod, 0, len(pods.Items))
	for _, pod := range pods.Items {
		if pod.Spec.NodeName == name {
			nodePods = append(nodePods, pod)
		}
	}
	resolver.prefetchPodOwners(nodePods)
	result := make([]nodePodWorkload, 0, len(pods.Items))
	for i := range nodePods {
		pod := &nodePods[i]
		result = append(result, nodePodWorkload{UID: string(pod.UID), Name: pod.Name, Namespace: pod.Namespace, Workload: resolver.resolve(pod)})
	}
	return result, nil
}

// GetNodeImages reads the kubelet-reported cache, retaining every reported alias.
func (h *ResourceHandler) GetNodeImages(c *gin.Context) {
	clusterID, err := strconv.ParseUint(c.Query("clusterId"), 10, 32)
	if err != nil || clusterID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "无效的集群 ID"})
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	client, err := h.clusterService.GetClientsetForUser(c.Request.Context(), uint(clusterID), userID)
	if err != nil {
		if !h.handleGetClientsetError(c, err) {
			c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群客户端失败: " + err.Error()})
		}
		return
	}
	node, err := client.CoreV1().Nodes().Get(c.Request.Context(), c.Param("nodeName"), metav1.GetOptions{})
	if err != nil {
		HandleK8sError(c, err, "节点")
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "data": reportedNodeImages(node)})
}

func reportedNodeImages(node *corev1.Node) []corev1.ContainerImage {
	images := append([]corev1.ContainerImage{}, node.Status.Images...)
	sort.SliceStable(images, func(i, j int) bool { return images[i].SizeBytes > images[j].SizeBytes })
	return images
}

type EvictNodePodRequest struct {
	ClusterID       uint      `json:"clusterId" binding:"required,gt=0"`
	UID             types.UID `json:"uid" binding:"required"`
	AllowUnmanaged  bool      `json:"allowUnmanaged"`
	DeleteLocalData bool      `json:"deleteLocalData"`
}

func (h *ResourceHandler) EvictNodePod(c *gin.Context) {
	var req EvictNodePodRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请指定集群和 Pod UID"})
		return
	}
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	client, err := h.clusterService.GetClientsetForUser(c.Request.Context(), req.ClusterID, userID)
	if err != nil {
		if !h.handleGetClientsetError(c, err) {
			c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "获取集群客户端失败: " + err.Error()})
		}
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	err = evictNodePod(ctx, client, c.Param("nodeName"), c.Param("namespace"), c.Param("podName"), req)
	if err != nil {
		status, message := http.StatusInternalServerError, "驱逐请求失败: "+err.Error()
		if apiStatus, ok := err.(apierrors.APIStatus); ok {
			status = int(apiStatus.Status().Code)
		}
		if apierrors.IsTooManyRequests(err) {
			message = "驱逐暂未获准：Pod 中断预算（PDB）限制或 API 限流，请稍后重试。" + err.Error()
		}
		c.JSON(status, gin.H{"code": status, "message": message})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "驱逐请求已接受，Pod 将按终止宽限期退出；请刷新检查替代副本状态", "data": gin.H{"accepted": true}})
}

func evictNodePod(ctx context.Context, client kubernetes.Interface, nodeName, namespace, name string, req EvictNodePodRequest) error {
	if strings.TrimSpace(nodeName) == "" || strings.TrimSpace(namespace) == "" || strings.TrimSpace(name) == "" || req.UID == "" {
		return apierrors.NewBadRequest("节点、命名空间、Pod 名称及 UID 不能为空")
	}
	pod, err := client.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if pod.UID != req.UID || pod.Spec.NodeName != nodeName {
		return apierrors.NewConflict(schema.GroupResource{Resource: "pods"}, name, fmt.Errorf("Pod 身份或所在节点已变化，请刷新后重试"))
	}
	if reason := podEvictionBlockedReason(pod); reason != "" {
		return apierrors.NewBadRequest(reason)
	}
	if podControllerKind(pod) == "" && !req.AllowUnmanaged && pod.Status.Phase != corev1.PodSucceeded && pod.Status.Phase != corev1.PodFailed {
		return apierrors.NewBadRequest("无控制器 Pod 不会自动重建，请明确确认后再驱逐")
	}
	if podHasLocalData(pod) && !req.DeleteLocalData {
		return apierrors.NewBadRequest("Pod 使用 emptyDir/hostPath，请先确认本地数据风险")
	}
	// Eviction preserves PDB/admission checks and normal grace periods. The UID
	// precondition protects a same-name replacement racing the read above.
	return client.CoreV1().Pods(namespace).EvictV1(ctx, nodeDrainEviction(pod, nodeDrainSettings{}, false))
}
