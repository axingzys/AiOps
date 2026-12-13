package storageworkbench_test

import (
	"context"
	"os"
	"testing"
	"time"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

// TestLiveReadOnlyProjection exercises the production projection against a
// real Kubernetes API. It is opt-in and performs LIST requests only.
func TestLiveReadOnlyProjection(t *testing.T) {
	kubeconfig := os.Getenv("OPSHUB_STORAGE_LIVE_KUBECONFIG")
	if kubeconfig == "" {
		t.Skip("set OPSHUB_STORAGE_LIVE_KUBECONFIG to run the read-only live acceptance")
	}
	restConfig, err := clientcmd.RESTConfigFromKubeConfig([]byte(kubeconfig))
	if err != nil {
		t.Fatalf("parse live kubeconfig: %v", err)
	}
	restConfig.Timeout = 15 * time.Second
	clientset, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		t.Fatalf("create live client: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	workbench := service.NewStorageWorkbenchV2Service()
	volumes, err := workbench.ListVolumes(ctx, clientset, service.StorageWorkbenchV2VolumeQuery{PageSize: 200}, nil)
	if err != nil {
		t.Fatalf("list live volumes: %v", err)
	}
	if volumes.Total == 0 {
		t.Fatal("live acceptance cluster must contain at least one logical volume")
	}
	if volumes.SnapshotAt == "" || volumes.DataStatus.KubernetesAPI == "" {
		t.Fatalf("live response is missing snapshot/data status: %+v", volumes.DataStatus)
	}
	seen := make(map[string]struct{}, len(volumes.Items))
	firstNamespace := ""
	for _, item := range volumes.Items {
		if item.ID == "" || item.Name == "" || item.Phase == "" {
			t.Fatalf("live item is missing stable identity/state: %+v", item)
		}
		if _, exists := seen[item.ID]; exists {
			t.Fatalf("duplicate logical volume id %q", item.ID)
		}
		seen[item.ID] = struct{}{}
		if item.Kind == "claim" {
			if item.ConsumerStatus != "collected" && item.ConsumerStatus != "denied" {
				t.Fatalf("claim %q has ambiguous consumer status %q", item.ID, item.ConsumerStatus)
			}
			if firstNamespace == "" {
				firstNamespace = item.Namespace
			}
		}
	}

	policies, err := workbench.ListPolicies(ctx, clientset, service.StorageWorkbenchV2PolicyQuery{}, nil)
	if err != nil {
		t.Fatalf("list live policies: %v", err)
	}
	if policies.Total == 0 || len(policies.Items) == 0 {
		t.Fatal("live acceptance cluster must expose at least one StorageClass")
	}
	for _, policy := range policies.Items {
		if policy.Name == "" || policy.RelatedVolumesStatus == "" || policy.AttentionStatus == "" {
			t.Fatalf("live policy is missing completeness metadata: %+v", policy)
		}
	}

	if firstNamespace == "" {
		t.Fatal("live acceptance cluster must expose at least one PVC namespace")
	}
	scoped, err := workbench.ListVolumes(ctx, clientset, service.StorageWorkbenchV2VolumeQuery{
		Namespace: firstNamespace, PageSize: 200,
	}, nil)
	if err != nil {
		t.Fatalf("list namespace-scoped live volumes: %v", err)
	}
	for _, item := range scoped.Items {
		if item.Namespace != firstNamespace {
			t.Fatalf("namespace-scoped response leaked %q into %q: %+v", item.Namespace, firstNamespace, item)
		}
	}
	for _, facet := range scoped.Facets.Namespaces {
		if facet.Value != firstNamespace {
			t.Fatalf("namespace-scoped facets leaked %q into %q", facet.Value, firstNamespace)
		}
	}

	t.Logf("validated %d logical volumes, %d policies, namespace %q (%d scoped items)", volumes.Total, policies.Total, firstNamespace, scoped.Total)
}
