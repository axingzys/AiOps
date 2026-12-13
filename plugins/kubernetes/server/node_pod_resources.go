package server

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Values describe the effective configured Pod resources, not sampled usage.
// Missing container limits remain explicit even when other containers have limits.
type PodResourceAllocation struct {
	CPURequestMilli    int64 `json:"cpuRequestMilli"`
	CPULimitMilli      int64 `json:"cpuLimitMilli"`
	MemoryRequestBytes int64 `json:"memoryRequestBytes"`
	MemoryLimitBytes   int64 `json:"memoryLimitBytes"`
	CPUUnbounded       bool  `json:"cpuUnbounded"`
	MemoryUnbounded    bool  `json:"memoryUnbounded"`
}

func podResourceAllocation(pod *corev1.Pod) PodResourceAllocation {
	requests, limits := effectivePodResources(pod, false), effectivePodResources(pod, true)
	result := PodResourceAllocation{
		CPURequestMilli: requests.Cpu().MilliValue(), CPULimitMilli: limits.Cpu().MilliValue(),
		MemoryRequestBytes: requests.Memory().Value(), MemoryLimitBytes: limits.Memory().Value(),
	}
	for _, containers := range [][]corev1.Container{pod.Spec.Containers, pod.Spec.InitContainers} {
		for _, container := range containers {
			result.CPUUnbounded = result.CPUUnbounded || container.Resources.Limits.Cpu().IsZero()
			result.MemoryUnbounded = result.MemoryUnbounded || container.Resources.Limits.Memory().IsZero()
		}
	}
	if pod.Spec.Resources != nil {
		if !pod.Spec.Resources.Limits.Cpu().IsZero() {
			result.CPUUnbounded = false
		}
		if !pod.Spec.Resources.Limits.Memory().IsZero() {
			result.MemoryUnbounded = false
		}
	}
	return result
}

// Restartable init containers run alongside application containers. Ordinary
// init containers run sequentially; take their peak plus earlier sidecars.
// Pod-level resources override the matching aggregate, then overhead is added.
func effectivePodResources(pod *corev1.Pod, limits bool) corev1.ResourceList {
	resources := func(r corev1.ResourceRequirements) corev1.ResourceList {
		if limits {
			return r.Limits
		}
		return r.Requests
	}
	add := func(dst, src corev1.ResourceList) {
		for name, value := range src {
			sum := dst[name]
			sum.Add(value)
			dst[name] = sum
		}
	}
	maximum := func(dst, src corev1.ResourceList) {
		for name, value := range src {
			current := dst[name]
			if value.Cmp(current) > 0 {
				dst[name] = value.DeepCopy()
			}
		}
	}
	total, sidecars, initPeak := corev1.ResourceList{}, corev1.ResourceList{}, corev1.ResourceList{}
	for _, container := range pod.Spec.Containers {
		add(total, resources(container.Resources))
	}
	for _, container := range pod.Spec.InitContainers {
		values := resources(container.Resources)
		if container.RestartPolicy != nil && *container.RestartPolicy == corev1.ContainerRestartPolicyAlways {
			add(total, values)
			add(sidecars, values)
			maximum(initPeak, sidecars)
		} else {
			stage := sidecars.DeepCopy()
			add(stage, values)
			maximum(initPeak, stage)
		}
	}
	maximum(total, initPeak)
	if pod.Spec.Resources != nil {
		for name, value := range resources(*pod.Spec.Resources) {
			total[name] = value.DeepCopy()
		}
	}
	for name, value := range pod.Spec.Overhead {
		current := total[name]
		if !limits || !current.IsZero() {
			current.Add(value)
			total[name] = current
		}
	}
	return total
}

func podControllerKind(pod *corev1.Pod) string {
	if owner := metav1.GetControllerOf(pod); owner != nil {
		return owner.Kind
	}
	return ""
}

func podHasLocalData(pod *corev1.Pod) bool {
	for _, volume := range pod.Spec.Volumes {
		if volume.EmptyDir != nil || volume.HostPath != nil {
			return true
		}
	}
	return false
}

func podEvictionBlockedReason(pod *corev1.Pod) string {
	if _, mirror := pod.Annotations[corev1.MirrorPodAnnotationKey]; mirror {
		return "静态 Pod 由节点管理，不能通过驱逐接口移除"
	}
	if pod.DeletionTimestamp != nil {
		return "Pod 正在终止，请等待完成"
	}
	return ""
}
