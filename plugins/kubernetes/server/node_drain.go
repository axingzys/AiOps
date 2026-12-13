package server

import (
	"context"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

// NodeDrainOptions keeps force limited to unmanaged Pods; it never bypasses PDBs.
type NodeDrainOptions struct {
	Force              bool  `json:"force"`
	IgnoreDaemonsets   *bool `json:"ignoreDaemonsets"`
	DeleteLocalData    bool  `json:"deleteLocalData"`
	GracePeriodSeconds int   `json:"gracePeriodSeconds"`
	Timeout            int   `json:"timeout"`
}

type nodeDrainSettings struct {
	expectedUID      types.UID
	expectedVersion  string
	force            bool
	ignoreDaemonsets bool
	deleteLocalData  bool
	gracePeriod      *int64
	timeout          time.Duration
	pollInterval     time.Duration
}

func (o NodeDrainOptions) settings() (nodeDrainSettings, error) {
	if o.Timeout < 0 || o.Timeout > 300 {
		return nodeDrainSettings{}, fmt.Errorf("排空超时必须为 1 至 300 秒，或使用 0 表示默认 45 秒")
	}
	if o.GracePeriodSeconds < -1 || o.GracePeriodSeconds > 300 {
		return nodeDrainSettings{}, fmt.Errorf("终止宽限期必须为 -1 至 300 秒")
	}
	settings := nodeDrainSettings{
		force: o.Force, ignoreDaemonsets: true, deleteLocalData: o.DeleteLocalData,
		timeout: 45 * time.Second, pollInterval: time.Second,
	}
	if o.IgnoreDaemonsets != nil {
		settings.ignoreDaemonsets = *o.IgnoreDaemonsets
	}
	if o.Timeout > 0 {
		settings.timeout = time.Duration(o.Timeout) * time.Second
	}
	// Omitted/zero/-1 preserves each Pod's configured termination grace period.
	if o.GracePeriodSeconds > 0 {
		grace := int64(o.GracePeriodSeconds)
		settings.gracePeriod = &grace
	}
	return settings, nil
}

type NodeDrainPodResult struct {
	Namespace string    `json:"namespace"`
	Name      string    `json:"name"`
	UID       types.UID `json:"uid"`
	Status    string    `json:"status"`
	Message   string    `json:"message"`
}

type NodeDrainResult struct {
	NodeName                string               `json:"nodeName"`
	Success                 bool                 `json:"success"`
	Message                 string               `json:"message"`
	OriginallyUnschedulable bool                 `json:"originallyUnschedulable"`
	Cordoned                bool                 `json:"cordoned"`
	TimedOut                bool                 `json:"timedOut"`
	EvictedPods             int                  `json:"evictedPods"`
	WorkloadHealth          string               `json:"workloadHealth"`
	Pods                    []NodeDrainPodResult `json:"pods"`
}

func drainNodes(ctx context.Context, client kubernetes.Interface, nodeNames []string, settings nodeDrainSettings) []NodeDrainResult {
	results := make([]NodeDrainResult, 0, len(nodeNames))
	stopped := false
	for _, name := range nodeNames {
		if stopped {
			results = append(results, NodeDrainResult{
				NodeName: name, Message: "前一节点未排空完成，未开始处理此节点", WorkloadHealth: "not_checked", Pods: []NodeDrainPodResult{},
			})
			continue
		}
		result := drainNode(ctx, client, name, settings)
		results = append(results, result)
		stopped = !result.Success
	}
	return results
}

// drainNode never deletes Pods or uncordons the node. Success means all eligible
// Pod UIDs have left the node, not that replacement workloads are healthy.
func drainNode(ctx context.Context, client kubernetes.Interface, nodeName string, settings nodeDrainSettings) NodeDrainResult {
	result := NodeDrainResult{NodeName: nodeName, WorkloadHealth: "not_checked", Pods: []NodeDrainPodResult{}}
	if err := ctx.Err(); err != nil {
		result.Message = "排空未开始: " + err.Error()
		result.TimedOut = ctx.Err() == context.DeadlineExceeded
		return result
	}
	node, err := client.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
	if err != nil {
		result.Message = "预检查读取节点失败: " + err.Error()
		return result
	}
	if (settings.expectedUID != "" && node.UID != settings.expectedUID) || (settings.expectedVersion != "" && node.ResourceVersion != settings.expectedVersion) {
		result.Message = "节点身份或版本已变化，未开始排空"
		return result
	}
	result.OriginallyUnschedulable = node.Spec.Unschedulable
	result.Cordoned = node.Spec.Unschedulable
	pods, err := client.CoreV1().Pods("").List(ctx, metav1.ListOptions{FieldSelector: "spec.nodeName=" + nodeName})
	if err != nil {
		result.Message = "预检查读取 Pod 失败: " + err.Error()
		return result
	}
	targets := make([]*corev1.Pod, 0, len(pods.Items))
	blocked := false
	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.Spec.NodeName != nodeName {
			continue
		}
		item := preflightDrainPod(pod, settings)
		if item.Status == "pending" && pod.DeletionTimestamp == nil {
			// Dry-run checks eviction permission, admission and current PDBs before
			// any scheduling or Pod state is changed. Execution rechecks via EvictV1.
			err := client.CoreV1().Pods(pod.Namespace).EvictV1(ctx, nodeDrainEviction(pod, settings, true))
			if apierrors.IsNotFound(err) {
				item.Status, item.Message = "gone", "Pod 已不存在"
			} else if err != nil {
				item.Status, item.Message = "blocked", drainEvictionError(err)
			}
		}
		blocked = blocked || item.Status == "blocked"
		result.Pods = append(result.Pods, item)
		targets = append(targets, pod)
	}
	if blocked {
		result.Message = "排空预检查未通过，未提交驱逐；请查看各 Pod 的阻塞原因"
		return result
	}
	if err := ctx.Err(); err != nil {
		result.Message = "排空预检查未完成: " + err.Error()
		result.TimedOut = err == context.DeadlineExceeded
		return result
	}
	if !node.Spec.Unschedulable {
		// Update uses resourceVersion to avoid overwriting concurrent node edits.
		node.Spec.Unschedulable = true
		if _, err := client.CoreV1().Nodes().Update(ctx, node, metav1.UpdateOptions{}); err != nil {
			result.Message = "设置节点不可调度失败，未提交驱逐: " + err.Error()
			return result
		}
		result.Cordoned = true
	}
	for i, pod := range targets {
		item := &result.Pods[i]
		if item.Status != "pending" {
			continue
		}
		if err := evictDrainPod(ctx, client, pod, settings, item); err != nil {
			result.TimedOut = ctx.Err() == context.DeadlineExceeded
			if ctx.Err() != nil {
				for j := i + 1; j < len(result.Pods); j++ {
					if result.Pods[j].Status == "pending" {
						result.Pods[j].Status = "not_started"
						result.Pods[j].Message = "请求已超时或取消，未继续驱逐"
					}
				}
				break
			}
		} else if item.Status == "evicted" {
			result.EvictedPods++
		}
	}
	for _, item := range result.Pods {
		if item.Status != "skipped" && item.Status != "gone" && item.Status != "evicted" {
			result.Message = "节点未排空完成；节点保持不可调度，请查看各 Pod 的处理结果"
			return result
		}
	}
	// Catch newly bound/recreated Pods rather than claiming success for only the
	// initial snapshot. Mirror/DaemonSet Pods remain explicitly excluded.
	remaining, err := client.CoreV1().Pods("").List(ctx, metav1.ListOptions{FieldSelector: "spec.nodeName=" + nodeName})
	if err != nil {
		result.Message = "无法确认节点已排空；节点保持不可调度: " + err.Error()
		result.TimedOut = ctx.Err() == context.DeadlineExceeded
		return result
	}
	for i := range remaining.Items {
		pod := &remaining.Items[i]
		if pod.Spec.NodeName == nodeName && preflightDrainPod(pod, settings).Status != "skipped" {
			result.Pods = append(result.Pods, NodeDrainPodResult{Namespace: pod.Namespace, Name: pod.Name, UID: pod.UID, Status: "remaining", Message: "完成检查时仍有 Pod 留在节点，请重新检查"})
		}
	}
	for _, item := range result.Pods {
		if item.Status == "remaining" {
			result.Message = "节点仍有待处理 Pod，未排空完成；节点保持不可调度"
			return result
		}
	}
	result.Success = true
	result.Message = "节点排空完成，保持不可调度；未校验替代副本就绪状态"
	return result
}

func preflightDrainPod(pod *corev1.Pod, settings nodeDrainSettings) NodeDrainPodResult {
	item := NodeDrainPodResult{Namespace: pod.Namespace, Name: pod.Name, UID: pod.UID, Status: "pending"}
	if _, mirror := pod.Annotations[corev1.MirrorPodAnnotationKey]; mirror {
		item.Status, item.Message = "skipped", "静态 Pod 由节点管理，不执行驱逐"
		return item
	}
	owner := metav1.GetControllerOf(pod)
	if owner != nil && owner.Kind == "DaemonSet" {
		item.Status, item.Message = "skipped", "跳过 DaemonSet Pod"
		if !settings.ignoreDaemonsets {
			item.Status, item.Message = "blocked", "节点存在 DaemonSet Pod，请明确允许跳过 DaemonSet"
		}
		return item
	}
	if pod.DeletionTimestamp != nil {
		return item
	}
	if owner == nil && !settings.force && pod.Status.Phase != corev1.PodSucceeded && pod.Status.Phase != corev1.PodFailed {
		item.Status, item.Message = "blocked", "Pod 没有控制器，驱逐后不会自动重建；需要明确允许处理无控制器 Pod"
	}
	for _, volume := range pod.Spec.Volumes {
		if !settings.deleteLocalData && (volume.EmptyDir != nil || volume.HostPath != nil) {
			item.Status = "blocked"
			item.Message = strings.TrimSpace(item.Message + " 存在 emptyDir/hostPath 本地卷，需明确确认本地数据风险")
			break
		}
	}
	return item
}

func nodeDrainEviction(pod *corev1.Pod, settings nodeDrainSettings, dryRun bool) *policyv1.Eviction {
	uid := pod.UID
	options := &metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}, GracePeriodSeconds: settings.gracePeriod}
	if dryRun {
		options.DryRun = []string{metav1.DryRunAll}
	}
	return &policyv1.Eviction{ObjectMeta: metav1.ObjectMeta{Name: pod.Name, Namespace: pod.Namespace}, DeleteOptions: options}
}

func evictDrainPod(ctx context.Context, client kubernetes.Interface, pod *corev1.Pod, settings nodeDrainSettings, item *NodeDrainPodResult) error {
	accepted := pod.DeletionTimestamp != nil
	lastError := ""
	for {
		if err := ctx.Err(); err != nil {
			item.Status, item.Message = "incomplete", "排空超时或请求取消；Pod 是否已离开需重新检查"
			if lastError != "" {
				item.Message += ": " + lastError
			}
			return err
		}
		if !accepted {
			err := client.CoreV1().Pods(pod.Namespace).EvictV1(ctx, nodeDrainEviction(pod, settings, false))
			if apierrors.IsNotFound(err) {
				item.Status, item.Message = "gone", "Pod 已不存在"
				return nil
			}
			if apierrors.IsTooManyRequests(err) {
				lastError = drainEvictionError(err)
			} else if err != nil {
				item.Status, item.Message = "failed", drainEvictionError(err)
				return err
			} else {
				accepted = true
			}
		}
		if accepted {
			current, err := client.CoreV1().Pods(pod.Namespace).Get(ctx, pod.Name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) || (err == nil && current.UID != pod.UID) {
				item.Status, item.Message = "evicted", "原 Pod 已离开；未校验替代副本就绪状态"
				return nil
			}
			if err != nil {
				item.Status, item.Message = "failed", "驱逐已提交，但无法确认 Pod 离开: "+err.Error()
				return err
			}
			lastError = "驱逐已提交，等待 Pod 终止"
		}
		timer := time.NewTimer(settings.pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
}

func drainEvictionError(err error) string {
	if apierrors.IsTooManyRequests(err) {
		return "驱逐受 PDB 或 API 限流阻塞: " + err.Error()
	}
	if apierrors.IsForbidden(err) {
		return "驱逐被权限或准入策略拒绝: " + err.Error()
	}
	return "驱逐失败: " + err.Error()
}
