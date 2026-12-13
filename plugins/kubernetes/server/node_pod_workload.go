package server

import (
	"context"
	"errors"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
)

// PodWorkload describes a verified controller target, or why it cannot be linked.
// Failure to read a controller must not hide an otherwise readable Pod.
type PodWorkload struct {
	Ref     *model.ResourceRef `json:"ref,omitempty"`
	Status  string             `json:"status"`
	Message string             `json:"message,omitempty"`
}

type podOwnerRead struct {
	object metav1.Object
	err    error
}

// The cache lives for one list request and always uses that request's user client.
type podWorkloadResolver struct {
	ctx       context.Context
	client    kubernetes.Interface
	clusterID uint
	reads     map[string]podOwnerRead
}

func newPodWorkloadResolver(ctx context.Context, client kubernetes.Interface, clusterID uint) *podWorkloadResolver {
	return &podWorkloadResolver{ctx: ctx, client: client, clusterID: clusterID, reads: map[string]podOwnerRead{}}
}

func (r *podWorkloadResolver) resolve(pod *corev1.Pod) *PodWorkload {
	if _, mirror := pod.Annotations[corev1.MirrorPodAnnotationKey]; mirror {
		return &PodWorkload{Status: "static", Message: "静态 Pod"}
	}
	owner := metav1.GetControllerOf(pod)
	if owner == nil {
		return &PodWorkload{Status: "standalone", Message: "独立 Pod"}
	}

	// Only these two intermediate controllers are followed. Names alone are never
	// used to infer ownership; each hop must match the ownerReference UID.
	for hop := 0; hop < 2; hop++ {
		group, resource := podWorkloadResource(owner.Kind)
		gv, err := schema.ParseGroupVersion(owner.APIVersion)
		if resource == "" || err != nil || gv.Group != group || gv.Version == "" {
			return &PodWorkload{Status: "unsupported", Message: "控制器类型暂不支持详情跳转"}
		}
		if owner.Name == "" || owner.UID == "" {
			return &PodWorkload{Status: "unavailable", Message: "所属工作负载身份信息不完整"}
		}
		parent, err := r.read(pod.Namespace, *owner)
		if err != nil {
			message := "暂时无法读取所属工作负载"
			switch {
			case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
				message = "无权读取所属工作负载"
			case apierrors.IsNotFound(err):
				message = "所属工作负载已删除，请刷新"
			case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
				message = "所属工作负载读取超时，请刷新重试"
			}
			return &PodWorkload{Status: "unavailable", Message: message}
		}
		if parent.GetUID() != owner.UID {
			return &PodWorkload{Status: "unavailable", Message: "所属工作负载已重建，请刷新"}
		}
		ancestor := metav1.GetControllerOf(parent)
		if hop == 0 && ancestor != nil && ((owner.Kind == "ReplicaSet" && ancestor.Kind == "Deployment") || (owner.Kind == "Job" && ancestor.Kind == "CronJob")) {
			owner = ancestor
			continue
		}
		if owner.Kind == "ReplicaSet" {
			return &PodWorkload{Status: "unsupported", Message: "由 ReplicaSet 管理，暂无详情入口"}
		}
		return &PodWorkload{Status: "ready", Ref: &model.ResourceRef{
			ClusterID: r.clusterID, APIGroup: group, Version: "v1", Resource: resource, Kind: owner.Kind,
			Namespace: pod.Namespace, Name: parent.GetName(), UID: string(parent.GetUID()), ResourceVersion: parent.GetResourceVersion(),
		}}
	}
	return &PodWorkload{Status: "unavailable", Message: "无法确认所属工作负载"}
}

func podWorkloadResource(kind string) (group, resource string) {
	switch kind {
	case "Deployment":
		return "apps", "deployments"
	case "ReplicaSet":
		return "apps", "replicasets"
	case "StatefulSet":
		return "apps", "statefulsets"
	case "DaemonSet":
		return "apps", "daemonsets"
	case "Job":
		return "batch", "jobs"
	case "CronJob":
		return "batch", "cronjobs"
	default:
		return "", ""
	}
}

func (r *podWorkloadResolver) read(namespace string, owner metav1.OwnerReference) (metav1.Object, error) {
	key := owner.Kind + "/" + namespace + "/" + owner.Name
	if cached, ok := r.reads[key]; ok {
		return cached.object, cached.err
	}
	result := r.fetchOwner(namespace, owner)
	r.reads[key] = result
	return result.object, result.err
}

// fetchOwner does not mutate the request cache, so batch workers can use it.
func (r *podWorkloadResolver) fetchOwner(namespace string, owner metav1.OwnerReference) podOwnerRead {
	var result podOwnerRead
	if result.err = r.ctx.Err(); result.err == nil {
		switch owner.Kind {
		case "ReplicaSet":
			result.object, result.err = r.client.AppsV1().ReplicaSets(namespace).Get(r.ctx, owner.Name, metav1.GetOptions{})
		case "Deployment":
			result.object, result.err = r.client.AppsV1().Deployments(namespace).Get(r.ctx, owner.Name, metav1.GetOptions{})
		case "StatefulSet":
			result.object, result.err = r.client.AppsV1().StatefulSets(namespace).Get(r.ctx, owner.Name, metav1.GetOptions{})
		case "DaemonSet":
			result.object, result.err = r.client.AppsV1().DaemonSets(namespace).Get(r.ctx, owner.Name, metav1.GetOptions{})
		case "Job":
			result.object, result.err = r.client.BatchV1().Jobs(namespace).Get(r.ctx, owner.Name, metav1.GetOptions{})
		case "CronJob":
			result.object, result.err = r.client.BatchV1().CronJobs(namespace).Get(r.ctx, owner.Name, metav1.GetOptions{})
		}
	}
	return result
}
