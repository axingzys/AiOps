//go:build roadmap_kind

package service

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

func TestApplicationKubernetesKindEvidencePermissionsAndRecreatedUID(t *testing.T) {
	path := os.Getenv("OPSHUB_ROADMAP_KUBECONFIG")
	if path == "" {
		t.Skip("isolated roadmap kind kubeconfig required")
	}
	raw, err := clientcmd.LoadFromFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if raw.CurrentContext != "kind-opshub-roadmap-ci" {
		t.Fatal("refusing non-roadmap cluster")
	}
	adminConfig, err := clientcmd.NewDefaultClientConfig(*raw, &clientcmd.ConfigOverrides{}).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	admin, err := kubernetes.NewForConfig(adminConfig)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	ns, err := admin.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "roadmap-evidence-"}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_ = admin.CoreV1().Namespaces().Delete(cleanup, ns.Name, metav1.DeleteOptions{})
	})
	newPod := func() *corev1.Pod {
		// A scheduler-less Pod is sufficient for identity/metadata observations and
		// avoids unrelated image pulls or runtime events affecting this fixture.
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "bound-pod", Annotations: map[string]string{"private": "PRIVATE_ANNOTATION_SENTINEL"}}, Spec: corev1.PodSpec{SchedulerName: "roadmap-test-no-scheduler", Containers: []corev1.Container{{Name: "app", Image: "registry.k8s.io/pause:3.10"}}}}
	}
	pod, err := admin.CoreV1().Pods(ns.Name).Create(ctx, newPod(), metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ref := model.ResourceRef{ClusterID: 4, Version: "v1", Resource: "pods", Kind: "Pod", Namespace: ns.Name, Name: pod.Name, UID: string(pod.UID), ResourceVersion: pod.ResourceVersion}
	at := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	eventInput := func(name string) *corev1.Event {
		return &corev1.Event{ObjectMeta: metav1.ObjectMeta{Name: name}, InvolvedObject: corev1.ObjectReference{APIVersion: "v1", Kind: "Pod", Namespace: ns.Name, Name: pod.Name, UID: pod.UID}, Reason: "BackOff", Message: "PRIVATE_EVENT_MESSAGE_SENTINEL", Type: corev1.EventTypeWarning, FirstTimestamp: metav1.NewTime(at), LastTimestamp: metav1.NewTime(at), Count: 1, Source: corev1.EventSource{Component: "roadmap-evidence-test"}}
	}
	event, err := admin.CoreV1().Events(ns.Name).Create(ctx, eventInput("exact-target"), metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	wrong := eventInput("different-uid")
	wrong.InvolvedObject.UID = "old-uid"
	if _, err := admin.CoreV1().Events(ns.Name).Create(ctx, wrong, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.CoreV1().ServiceAccounts(ns.Name).Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "viewer"}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	role, err := admin.RbacV1().Roles(ns.Name).Create(ctx, &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: "evidence-reader"}, Rules: []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get"}}, {APIGroups: []string{""}, Resources: []string{"events"}, Verbs: []string{"list"}}}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	newBinding := func() *rbacv1.RoleBinding {
		return &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: "reader"}, RoleRef: rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: role.Name}, Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: "viewer", Namespace: ns.Name}}}
	}
	if _, err := admin.RbacV1().RoleBindings(ns.Name).Create(ctx, newBinding(), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	ttl := int64(600)
	token, err := admin.CoreV1().ServiceAccounts(ns.Name).CreateToken(ctx, "viewer", &authenticationv1.TokenRequest{Spec: authenticationv1.TokenRequestSpec{ExpirationSeconds: &ttl}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	actorConfig := rest.CopyConfig(adminConfig)
	actorConfig.CertData, actorConfig.KeyData = nil, nil
	actorConfig.CertFile, actorConfig.KeyFile, actorConfig.BearerTokenFile = "", "", ""
	actorConfig.BearerToken = token.Status.Token
	resolver := NewApplicationKubernetesResolver(&ClusterService{}).(*applicationKubernetesResolver)
	resolver.resolveConfig = func(_ context.Context, cluster, actor uint) (*rest.Config, error) {
		if cluster != 4 || actor != 9 {
			return nil, ErrClusterAccessDenied
		}
		return actorConfig, nil
	}
	await := func(check func() bool) {
		t.Helper()
		for !check() {
			select {
			case <-ctx.Done():
				t.Fatal("authorization or identity state did not converge")
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	await(func() bool { value, _ := resolver.Resolve(ctx, 9, ref); return value.Status == "ready" })
	resolution, err := resolver.Resolve(ctx, 9, ref)
	if err != nil || resolution.Ref.UID != ref.UID || resolution.Ref.ResourceVersion != pod.ResourceVersion {
		t.Fatalf("metadata resolution: %+v %v", resolution, err)
	}
	window := model.EvidenceWindow{From: at.Add(-time.Minute), To: time.Now().UTC().Add(time.Second)}
	sources, err := resolver.Evidence(ctx, 9, ref, window)
	if err != nil || len(sources) != 2 || sources[0].Status != "available" || len(sources[0].Items) != 1 {
		t.Fatalf("exact events: %+v %v", sources, err)
	}
	item := sources[0].Items[0]
	if item.SourceRef == nil || item.SourceRef.UID != string(event.UID) || item.SourceRef.ResourceVersion != event.ResourceVersion || item.SourceRef.Namespace != ns.Name || item.EventTime == nil || !item.EventTime.Equal(at) || item.ReceivedAt == nil || item.CollectedAt.Before(*item.ReceivedAt) {
		t.Fatalf("event provenance/times: %+v", item)
	}
	encoded, _ := json.Marshal([]any{resolution, sources})
	if strings.Contains(string(encoded), "PRIVATE_") || strings.Contains(string(encoded), "different-uid") {
		t.Fatal("private body or unrelated Event escaped")
	}
	if sources[1].Status != "available" || sources[1].Items[0].EventTime != nil || sources[1].WarningCode != "current_observation_not_historical" {
		t.Fatal("current Pod observation was misrepresented")
	}
	// Remove only Events permission first: Pod metadata remains usable and the
	// source reports forbidden instead of pretending no Events existed.
	role.Rules = role.Rules[:1]
	if _, err := admin.RbacV1().Roles(ns.Name).Update(ctx, role, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	await(func() bool {
		value, _ := resolver.Evidence(ctx, 9, ref, window)
		return value[0].Status == "forbidden" && len(value[0].Items) == 0 && value[1].Status == "available"
	})
	if err := admin.RbacV1().RoleBindings(ns.Name).Delete(ctx, "reader", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	await(func() bool {
		value, _ := resolver.Resolve(ctx, 9, ref)
		return value.Status == "forbidden" && value.Ref.Name == "" && value.DisplayName == ""
	})
	sources, _ = resolver.Evidence(ctx, 9, ref, window)
	for _, source := range sources {
		if source.Status != "forbidden" || len(source.Items) != 0 {
			t.Fatal("revoked identity retained evidence")
		}
	}
	if _, err := admin.RbacV1().RoleBindings(ns.Name).Create(ctx, newBinding(), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	await(func() bool { value, _ := resolver.Resolve(ctx, 9, ref); return value.Status == "ready" })
	zero := int64(0)
	if err := admin.CoreV1().Pods(ns.Name).Delete(ctx, pod.Name, metav1.DeleteOptions{GracePeriodSeconds: &zero}); err != nil {
		t.Fatal(err)
	}
	await(func() bool {
		_, err := admin.CoreV1().Pods(ns.Name).Get(ctx, pod.Name, metav1.GetOptions{})
		return apierrors.IsNotFound(err)
	})
	replacement, err := admin.CoreV1().Pods(ns.Name).Create(ctx, newPod(), metav1.CreateOptions{})
	if err != nil || replacement.UID == pod.UID {
		t.Fatalf("Pod replacement: %v", err)
	}
	resolution, err = resolver.Resolve(ctx, 9, ref)
	if err != nil || resolution.Status != "stale" || resolution.Ref.Name != "" || resolution.DisplayName != "" {
		t.Fatalf("old UID resolution: %+v %v", resolution, err)
	}
	sources, _ = resolver.Evidence(ctx, 9, ref, window)
	for _, source := range sources {
		if source.Status != "unavailable" || len(source.Items) != 0 {
			t.Fatal("old Event or observation attached to replacement Pod")
		}
	}
}
