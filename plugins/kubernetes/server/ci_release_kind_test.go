//go:build roadmap_kind

package server

import (
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRoadmapKindCIImageDryRunAndStaleSubmission(t *testing.T) {
	ctx, client, ns := roadmapKindClient(t)
	zero := int32(0)
	dep, err := client.AppsV1().Deployments(ns).Create(ctx, &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "ci-web"}, Spec: appsv1.DeploymentSpec{Replicas: &zero, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "ci-web"}}, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "ci-web"}}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "web", Image: "registry.k8s.io/pause:3.10"}, {Name: "sidecar", Image: "registry.k8s.io/pause:3.10"}}}}}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Wait for initial controller reconciliation so the fixture does not race CAS.
	roadmapEventually(t, ctx, func() bool {
		dep, err = client.AppsV1().Deployments(ns).Get(ctx, "ci-web", metav1.GetOptions{})
		return err == nil && dep.Status.ObservedGeneration >= dep.Generation
	})
	target := model.ResourceRef{UID: string(dep.UID), ResourceVersion: dep.ResourceVersion}
	update, err := prepareCIImageUpdate(dep, target, ciReleasePayload{Container: "web", Image: validCIRequest().Image})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.AppsV1().Deployments(ns).Update(ctx, update, metav1.UpdateOptions{DryRun: []string{metav1.DryRunAll}}); err != nil {
		t.Fatal(err)
	}
	before, err := client.AppsV1().Deployments(ns).Get(ctx, dep.Name, metav1.GetOptions{})
	if err != nil || before.Spec.Template.Spec.Containers[0].Image != dep.Spec.Template.Spec.Containers[0].Image {
		t.Fatal("dry-run changed live image")
	}
	applied, err := client.AppsV1().Deployments(ns).Update(ctx, update, metav1.UpdateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if applied.Generation <= dep.Generation || applied.Spec.Template.Spec.Containers[1].Image != dep.Spec.Template.Spec.Containers[1].Image {
		t.Fatal("unexpected release change")
	}
	if _, err = client.AppsV1().Deployments(ns).Update(ctx, update, metav1.UpdateOptions{}); !apierrors.IsConflict(err) {
		t.Fatal("stale repeated write was not rejected")
	}
}
