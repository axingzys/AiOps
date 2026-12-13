package server

import (
	"context"
	"fmt"
	"strconv"

	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

const deploymentRevisionAnnotation = "deployment.kubernetes.io/revision"

func validateDeploymentRevision(revision string) error {
	value, err := strconv.ParseInt(revision, 10, 64)
	if err != nil || value <= 0 || strconv.FormatInt(value, 10) != revision {
		return fmt.Errorf("revision 必须是正整数版本号")
	}
	return nil
}

// A label match is not ownership: another Deployment (or a deleted Deployment
// with the same name) may use the same labels and revision number.
func listOwnedDeploymentReplicaSets(ctx context.Context, client kubernetes.Interface, deployment *appsv1.Deployment) ([]appsv1.ReplicaSet, error) {
	if deployment.UID == "" {
		return nil, fmt.Errorf("Deployment UID 为空，无法确认历史版本归属")
	}
	selector, err := metav1.LabelSelectorAsSelector(deployment.Spec.Selector)
	if err != nil {
		return nil, err
	}
	replicaSets, err := client.AppsV1().ReplicaSets(deployment.Namespace).List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
	if err != nil {
		return nil, err
	}
	owned := make([]appsv1.ReplicaSet, 0)
	for _, replicaSet := range replicaSets.Items {
		owner := metav1.GetControllerOf(&replicaSet)
		if owner != nil && owner.Kind == "Deployment" && owner.Name == deployment.Name && owner.UID == deployment.UID {
			owned = append(owned, replicaSet)
		}
	}
	return owned, nil
}

// submitDeploymentRollback submits a new template; it does not wait for or
// claim rollout health. Update carries resourceVersion to reject concurrent
// changes instead of retrying against a different live baseline.
func submitDeploymentRollback(ctx context.Context, client kubernetes.Interface, namespace, name, revision string, expectedUID types.UID, expectedVersion string) (*appsv1.Deployment, error) {
	if err := validateDeploymentRevision(revision); err != nil {
		return nil, apierrors.NewBadRequest(err.Error())
	}
	deployment, err := client.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	conflict := func(message string) error {
		return apierrors.NewConflict(schema.GroupResource{Group: "apps", Resource: "deployments"}, name, fmt.Errorf("%s", message))
	}
	if expectedUID != "" && deployment.UID != expectedUID {
		return nil, conflict("工作负载已删除或重建，请重新打开详情")
	}
	if expectedVersion != "" && deployment.ResourceVersion != expectedVersion {
		return nil, conflict("工作负载已变化，请刷新详情后重新选择版本")
	}
	if deployment.Spec.Paused {
		return nil, conflict("Deployment 已暂停，请恢复更新后再提交版本回滚")
	}
	if deployment.DeletionTimestamp != nil {
		return nil, conflict("Deployment 正在删除，无法回滚")
	}
	replicaSets, err := listOwnedDeploymentReplicaSets(ctx, client, deployment)
	if err != nil {
		return nil, err
	}
	var target *appsv1.ReplicaSet
	for i := range replicaSets {
		if replicaSets[i].Annotations[deploymentRevisionAnnotation] != revision {
			continue
		}
		if target != nil {
			return nil, conflict("同一工作负载存在重复 revision，请检查历史版本后重试")
		}
		target = &replicaSets[i]
	}
	if target == nil {
		return nil, apierrors.NewNotFound(schema.GroupResource{Group: "apps", Resource: "replicasets"}, "revision-"+revision)
	}
	template := target.Spec.Template.DeepCopy()
	delete(template.Labels, appsv1.DefaultDeploymentUniqueLabelKey)
	selector, err := metav1.LabelSelectorAsSelector(deployment.Spec.Selector)
	if err != nil {
		return nil, err
	}
	if !selector.Matches(labels.Set(template.Labels)) {
		return nil, conflict("历史版本模板不匹配当前 Deployment selector")
	}
	deployment.Spec.Template = *template
	return client.AppsV1().Deployments(namespace).Update(ctx, deployment, metav1.UpdateOptions{})
}
