//go:build roadmap_kind

package service

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

func TestHelmPlanKindInstallUpgradeRollbackAndStaleBaseline(t *testing.T) {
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
	config, err := clientcmd.NewDefaultClientConfig(*raw, &clientcmd.ConfigOverrides{}).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	config.QPS, config.Burst = 100, 150
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	namespace, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "roadmap-helm-"}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_ = client.CoreV1().Namespaces().Delete(cleanup, namespace.Name, metav1.DeleteOptions{})
	})
	archive := helmTestArchive(t, map[string]string{"sample/templates/config.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: {{ .Release.Name }}-cfg\ndata:\n  message: {{ .Values.message | quote }}\n---\napiVersion: v1\nkind: Service\nmetadata:\n  name: {{ .Release.Name }}-svc\nspec:\n  ports:\n  - name: web\n    port: {{ .Values.port }}\n    targetPort: 8080\n"})
	runtime := helmSDKPlanRuntime{}
	request := HelmPlanRequest{Action: "install", Namespace: namespace.Name, ReleaseName: "app", TimeoutSeconds: 30}
	material, _, err := runtime.Prepare(ctx, config, request, archive, map[string]interface{}{})
	if err != nil {
		t.Fatalf("install prepare: %v", err)
	}
	secrets, err := client.CoreV1().Secrets(namespace.Name).List(ctx, metav1.ListOptions{})
	if err != nil || len(secrets.Items) != 0 {
		t.Fatal("preflight wrote release storage")
	}
	plan := &model.HelmReleasePlan{Namespace: namespace.Name, ReleaseName: "app", Action: "install"}
	checks := 0
	check := func(context.Context) error { checks++; return nil }
	if err := runtime.Recheck(ctx, config, plan, material); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.Execute(ctx, config, plan, material, check); err != nil {
		t.Fatalf("install: %v", err)
	}
	if checks < 3 {
		t.Fatal("expected mutation checks")
	}
	service, err := client.CoreV1().Services(namespace.Name).Get(ctx, "app-svc", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	allocatedIP := service.Spec.ClusterIP
	request.Action = "upgrade"
	plan.Action = "upgrade"
	material, _, err = runtime.Prepare(ctx, config, request, archive, map[string]interface{}{"message": "second", "port": float64(81)})
	if err != nil {
		t.Fatalf("upgrade prepare: %v", err)
	}
	if material.Baseline.Revision != 1 {
		t.Fatal("revision not bound")
	}
	if _, err := runtime.Execute(ctx, config, plan, material, check); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	service, err = client.CoreV1().Services(namespace.Name).Get(ctx, "app-svc", metav1.GetOptions{})
	if err != nil || service.Spec.ClusterIP != allocatedIP || service.Spec.Ports[0].Port != 81 {
		t.Fatalf("service defaults lost: %v", err)
	}
	if err := runtime.Recheck(ctx, config, plan, material); !errors.Is(err, ErrHelmPlanRejected) {
		t.Fatalf("stale plan accepted: %v", err)
	}
	request.Action = "rollback"
	request.TargetRevision = 1
	plan.Action = "rollback"
	material, _, err = runtime.Prepare(ctx, config, request, nil, nil)
	if err != nil {
		t.Fatalf("rollback prepare: %v", err)
	}
	if _, err := runtime.Execute(ctx, config, plan, material, check); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	cfg, err := client.CoreV1().ConfigMaps(namespace.Name).Get(ctx, "app-cfg", metav1.GetOptions{})
	if err != nil || cfg.Data["message"] != "first" {
		t.Fatalf("rollback content wrong: %v", err)
	}
	releases, _, err := readHelmPlanReleases(ctx, config, namespace.Name, "app")
	if err != nil || latestHelmRevision(releases) != 3 {
		t.Fatalf("history not preserved: %v", err)
	}
}
