package server

import (
	"sync"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

type podOwnerTarget struct {
	namespace string
	owner     metav1.OwnerReference
}

func ownerTargetKey(target podOwnerTarget) string {
	return target.owner.Kind + "/" + target.namespace + "/" + target.owner.Name
}

func validOwnerTarget(owner metav1.OwnerReference) bool {
	group, resource := podWorkloadResource(owner.Kind)
	gv, err := schema.ParseGroupVersion(owner.APIVersion)
	return resource != "" && err == nil && gv.Group == group && gv.Version != "" && owner.Name != "" && owner.UID != ""
}

// Two stages cover Pod -> ReplicaSet -> Deployment and Pod -> Job -> CronJob.
// Objects remain scoped to this request/user, and resolve still checks every UID.
func (r *podWorkloadResolver) prefetchPodOwners(pods []corev1.Pod) {
	targets := make([]podOwnerTarget, 0, len(pods))
	for i := range pods {
		if _, mirror := pods[i].Annotations[corev1.MirrorPodAnnotationKey]; mirror {
			continue
		}
		if owner := metav1.GetControllerOf(&pods[i]); owner != nil && validOwnerTarget(*owner) {
			targets = append(targets, podOwnerTarget{pods[i].Namespace, *owner})
		}
	}
	r.prefetchOwners(targets)
	ancestors := make([]podOwnerTarget, 0, len(targets))
	for _, target := range targets {
		parent := r.reads[ownerTargetKey(target)]
		if parent.err != nil || parent.object == nil || parent.object.GetUID() != target.owner.UID {
			continue
		}
		owner := metav1.GetControllerOf(parent.object)
		if owner != nil && validOwnerTarget(*owner) && ((target.owner.Kind == "ReplicaSet" && owner.Kind == "Deployment") || (target.owner.Kind == "Job" && owner.Kind == "CronJob")) {
			ancestors = append(ancestors, podOwnerTarget{target.namespace, *owner})
		}
	}
	r.prefetchOwners(ancestors)
}

func (r *podWorkloadResolver) prefetchOwners(targets []podOwnerTarget) {
	groups := map[string]map[string]podOwnerTarget{}
	for _, target := range targets {
		key := ownerTargetKey(target)
		if _, cached := r.reads[key]; cached {
			continue
		}
		group := target.owner.Kind + "/" + target.namespace
		if groups[group] == nil {
			groups[group] = map[string]podOwnerTarget{}
		}
		groups[group][key] = target
	}
	jobs := make(chan map[string]podOwnerTarget, len(groups))
	results := make(chan map[string]podOwnerRead, len(groups))
	for _, group := range groups {
		jobs <- group
	}
	close(jobs)
	var workers sync.WaitGroup
	for i := 0; i < 4 && i < len(groups); i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for group := range jobs {
				results <- r.fetchOwnerGroup(group)
			}
		}()
	}
	workers.Wait()
	close(results)
	for result := range results {
		for key, value := range result {
			r.reads[key] = value
		}
	}
}

func (r *podWorkloadResolver) fetchOwnerGroup(targets map[string]podOwnerTarget) map[string]podOwnerRead {
	result := map[string]podOwnerRead{}
	var first podOwnerTarget
	for _, target := range targets {
		first = target
		break
	}
	// Listing pays off with multiple distinct controllers; small groups use GET.
	if len(targets) >= 3 {
		opts := metav1.ListOptions{Limit: 500}
		for page := 0; page < 4; page++ {
			list, err := r.listOwners(first.namespace, first.owner.Kind, opts)
			if err != nil {
				// GET-only/resourceNames permissions still support workload links.
				if apierrors.IsForbidden(err) || apierrors.IsMethodNotSupported(err) {
					break
				}
				for key := range targets {
					if _, found := result[key]; !found {
						result[key] = podOwnerRead{err: err}
					}
				}
				return result
			}
			objects, err := meta.ExtractList(list)
			if err != nil {
				break
			}
			for _, object := range objects {
				item, err := meta.Accessor(object)
				if err != nil {
					continue
				}
				key := first.owner.Kind + "/" + first.namespace + "/" + item.GetName()
				if _, requested := targets[key]; requested && item.GetNamespace() == first.namespace {
					result[key] = podOwnerRead{object: item}
				}
			}
			if len(result) == len(targets) {
				return result
			}
			accessor, err := meta.ListAccessor(list)
			if err != nil {
				break
			}
			opts.Continue = accessor.GetContinue()
			if opts.Continue == "" {
				group, resource := podWorkloadResource(first.owner.Kind)
				for key, target := range targets {
					if _, found := result[key]; !found {
						result[key] = podOwnerRead{err: apierrors.NewNotFound(schema.GroupResource{Group: group, Resource: resource}, target.owner.Name)}
					}
				}
				return result
			}
		}
	}
	// Bound list scans; only unresolved referenced objects need a fallback GET.
	for key, target := range targets {
		if _, found := result[key]; !found {
			result[key] = r.fetchOwner(target.namespace, target.owner)
		}
	}
	return result
}

func (r *podWorkloadResolver) listOwners(namespace, kind string, opts metav1.ListOptions) (runtime.Object, error) {
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	switch kind {
	case "ReplicaSet":
		return r.client.AppsV1().ReplicaSets(namespace).List(r.ctx, opts)
	case "Deployment":
		return r.client.AppsV1().Deployments(namespace).List(r.ctx, opts)
	case "StatefulSet":
		return r.client.AppsV1().StatefulSets(namespace).List(r.ctx, opts)
	case "DaemonSet":
		return r.client.AppsV1().DaemonSets(namespace).List(r.ctx, opts)
	case "Job":
		return r.client.BatchV1().Jobs(namespace).List(r.ctx, opts)
	case "CronJob":
		return r.client.BatchV1().CronJobs(namespace).List(r.ctx, opts)
	default:
		return nil, apierrors.NewBadRequest("不支持的工作负载类型")
	}
}
