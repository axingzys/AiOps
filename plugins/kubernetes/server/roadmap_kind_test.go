//go:build roadmap_kind

package server

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"encoding/json"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/util/retry"
)

func roadmapKindClient(t *testing.T) (context.Context, *kubernetes.Clientset, string) {
	t.Helper()
	path := os.Getenv("OPSHUB_ROADMAP_KUBECONFIG")
	if path == "" {
		t.Skip("isolated roadmap kind kubeconfig required")
	}
	raw, err := clientcmd.LoadFromFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if raw.CurrentContext != "kind-opshub-roadmap-ci" {
		t.Fatal("refusing test against any non-roadmap cluster")
	}
	config, err := clientcmd.NewDefaultClientConfig(*raw, &clientcmd.ConfigOverrides{}).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	ns, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "roadmap-check-"}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_ = client.CoreV1().Namespaces().Delete(cleanup, ns.Name, metav1.DeleteOptions{})
	})
	return ctx, client, ns.Name
}

func roadmapEventually(t *testing.T, ctx context.Context, check func() bool) {
	t.Helper()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		if check() {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("isolated cluster condition timed out")
		case <-tick.C:
		}
	}
}

func TestRoadmapKindDrainRespectsRealPDBAdmission(t *testing.T) {
	ctx, client, namespace := roadmapKindClient(t)
	node, err := client.CoreV1().Nodes().Create(ctx, &corev1.Node{ObjectMeta: metav1.ObjectMeta{GenerateName: "roadmap-drain-target-"}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.CoreV1().Nodes().Delete(context.Background(), node.Name, metav1.DeleteOptions{}) })
	zero := int64(0)
	pod, err := client.CoreV1().Pods(namespace).Create(ctx, &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "protected", Labels: map[string]string{"app": "protected"}}, Spec: corev1.PodSpec{NodeName: node.Name, TerminationGracePeriodSeconds: &zero, Containers: []corev1.Container{{Name: "app", Image: "registry.k8s.io/pause:3.10"}}}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pod.Status.Phase = corev1.PodRunning
	pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}
	if _, err = client.CoreV1().Pods(namespace).UpdateStatus(ctx, pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	one := intstr.FromInt32(1)
	pdb, err := client.PolicyV1().PodDisruptionBudgets(namespace).Create(ctx, &policyv1.PodDisruptionBudget{ObjectMeta: metav1.ObjectMeta{Name: "protect"}, Spec: policyv1.PodDisruptionBudgetSpec{MinAvailable: &one, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "protected"}}}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	roadmapEventually(t, ctx, func() bool {
		pdb, err = client.PolicyV1().PodDisruptionBudgets(namespace).Get(ctx, pdb.Name, metav1.GetOptions{})
		return err == nil && pdb.Status.ObservedGeneration == pdb.Generation && pdb.Status.CurrentHealthy == 1 && pdb.Status.DisruptionsAllowed == 0
	})
	settings, _ := (NodeDrainOptions{Force: true, Timeout: 10}).settings()
	settings.pollInterval = 50 * time.Millisecond
	result := drainNode(ctx, client, node.Name, settings)
	if result.Success || result.Cordoned || len(result.Pods) != 1 || result.Pods[0].Status != "blocked" {
		t.Fatalf("PDB should block without cordon: %+v", result)
	}
	still, err := client.CoreV1().Pods(namespace).Get(ctx, pod.Name, metav1.GetOptions{})
	if err != nil || still.DeletionTimestamp != nil {
		t.Fatal("PDB-protected Pod was deleted")
	}
	none := intstr.FromInt32(0)
	pdb.Spec.MinAvailable = &none
	if _, err = client.PolicyV1().PodDisruptionBudgets(namespace).Update(ctx, pdb, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	roadmapEventually(t, ctx, func() bool {
		live, err := client.PolicyV1().PodDisruptionBudgets(namespace).Get(ctx, pdb.Name, metav1.GetOptions{})
		return err == nil && live.Status.ObservedGeneration == live.Generation && live.Status.DisruptionsAllowed > 0
	})
	result = drainNode(ctx, client, node.Name, settings)
	if !result.Success || !result.Cordoned || result.WorkloadHealth != "not_checked" {
		t.Fatalf("admitted drain did not finish: %+v", result)
	}
}

func TestRoadmapKindSecretCASAndHiddenValuePreservation(t *testing.T) {
	ctx, client, namespace := roadmapKindClient(t)
	live, err := client.CoreV1().Secrets(namespace).Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "hidden", Annotations: map[string]string{"custom-config": "private-annotation"}}, Data: map[string][]byte{"arbitrary": []byte("private-test-value")}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	desired := cleanSecretForYAML(live)
	visible, _ := json.Marshal(desired)
	if strings.Contains(string(visible), "private-") {
		t.Fatal("Secret response leaked content")
	}
	if err := prepareSecretMergePatch(live, desired); err != nil {
		t.Fatal(err)
	}
	desired["data"].(map[string]interface{})["added"] = "bmV3"
	patch, _ := json.Marshal(desired)
	updated, err := client.CoreV1().Secrets(namespace).Patch(ctx, live.Name, types.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(updated.Data["arbitrary"]) != "private-test-value" || updated.Annotations["custom-config"] != "private-annotation" {
		t.Fatal("hidden content was overwritten")
	}
	if _, err := client.CoreV1().Secrets(namespace).Patch(ctx, live.Name, types.MergePatchType, patch, metav1.PatchOptions{}); !apierrors.IsConflict(err) {
		t.Fatalf("stale Secret patch should conflict, got %v", err)
	}
}

func TestRoadmapKindRollbackUsesActualOwnerRevision(t *testing.T) {
	ctx, client, namespace := roadmapKindClient(t)
	zero := int32(0)
	live, err := client.AppsV1().Deployments(namespace).Create(ctx, &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "custom-label"}, Spec: appsv1.DeploymentSpec{Replicas: &zero, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"component": "checkout"}}, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"component": "checkout"}}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "registry.k8s.io/pause:3.10"}}}}}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	roadmapEventually(t, ctx, func() bool {
		live, err = client.AppsV1().Deployments(namespace).Get(ctx, live.Name, metav1.GetOptions{})
		return err == nil && live.Annotations[deploymentRevisionAnnotation] == "1"
	})
	// Fixture setup may race the controller's status updates. Production
	// rollback deliberately returns conflicts for the UI to refresh.
	if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		live, err = client.AppsV1().Deployments(namespace).Get(ctx, "custom-label", metav1.GetOptions{})
		if err != nil {
			return err
		}
		live.Spec.Template.Spec.Containers[0].Image = "registry.k8s.io/pause:3.9"
		_, err = client.AppsV1().Deployments(namespace).Update(ctx, live, metav1.UpdateOptions{})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	roadmapEventually(t, ctx, func() bool {
		live, err = client.AppsV1().Deployments(namespace).Get(ctx, live.Name, metav1.GetOptions{})
		return err == nil && live.Annotations[deploymentRevisionAnnotation] == "2"
	})
	var rolled *appsv1.Deployment
	// A fresh user retry can succeed after the controller settles; the endpoint
	// itself never retries against a different baseline.
	if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		live, err = client.AppsV1().Deployments(namespace).Get(ctx, "custom-label", metav1.GetOptions{})
		if err != nil {
			return err
		}
		rolled, err = submitDeploymentRollback(ctx, client, namespace, live.Name, "1", live.UID, live.ResourceVersion)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if rolled.Spec.Template.Spec.Containers[0].Image != "registry.k8s.io/pause:3.10" {
		t.Fatal("incorrect revision selected")
	}
	if _, ok := rolled.Spec.Template.Labels[appsv1.DefaultDeploymentUniqueLabelKey]; ok {
		t.Fatal("replica set hash copied into Deployment")
	}
}
