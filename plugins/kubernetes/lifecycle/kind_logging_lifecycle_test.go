//go:build kind

package lifecycle

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

const (
	loggingLokiArchiveDigest  = "94c28b81733dd5610a42b86bfc114eba8fdd269184175a26e3b4eb467ac1ca06"
	loggingAlloyArchiveDigest = "cdd1ec39f99c3c506d5b521156d72236ea143c089f50da6b64398f831734829c"
)

// TestKindOpsHubLoggingLifecycle is intentionally opt-in inside the kind job:
// it requires checksum-verified upstream chart archives and pulls the pinned
// Loki/Alloy images. The context check makes accidental execution against a
// real cluster impossible.
func TestKindOpsHubLoggingLifecycle(t *testing.T) {
	cache := os.Getenv("OPSHUB_LOGGING_UPSTREAM_CACHE")
	if cache == "" {
		t.Skip("OPSHUB_LOGGING_UPSTREAM_CACHE is required for the product lifecycle test")
	}
	kubeconfig := os.Getenv("KUBECONFIG")
	if kubeconfig == "" {
		t.Fatal("KUBECONFIG is required for the kind product lifecycle test")
	}
	rawConfig, err := clientcmd.LoadFromFile(kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	if rawConfig.CurrentContext != "kind-opshub-capability-ci" {
		t.Fatalf("refusing product lifecycle test against non-kind context %q", rawConfig.CurrentContext)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	configuration, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewForConfig(configuration)
	if err != nil {
		t.Fatal(err)
	}
	mutationPlanner, err := NewKubernetesPreflightRuntime(configuration)
	if err != nil {
		t.Fatal(err)
	}
	serverVersion, err := client.Discovery().ServerVersion()
	if err != nil {
		t.Fatal(err)
	}
	apiVersions, err := action.GetVersionSet(client.Discovery())
	if err != nil {
		t.Fatal(err)
	}
	namespace := "opshub-logging-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cleanupCancel()
		_ = client.CoreV1().Namespaces().Delete(cleanupCtx, namespace, metav1.DeleteOptions{})
	})

	chartV1 := archiveLoggingPackage(t, cache, "0.1.0")
	chartV2 := archiveLoggingPackage(t, cache, "0.2.0")
	valuesV1 := readLoggingKindValues(t, "0.1.0")
	valuesV2 := readLoggingKindValues(t, "0.2.0")
	transportGuard := &kindMutationGuard{clusterUID: "kind-opshub-capability-ci"}
	executionGuard := &kindExecutionGuard{clusterUID: transportGuard.clusterUID}
	helm := HelmLifecycle{
		Factory: GuardedHelmConfigurationFactory{Resolver: kindRESTResolver{kubeconfig: kubeconfig}, Guard: transportGuard},
		Runtime: SDKHelmActionRuntime{}, Guard: executionGuard,
	}
	base := HelmMutationRequest{
		ClusterUID: transportGuard.clusterUID, InstallationUID: "01KINDLOGGINGINSTALL000000", OperationUID: "01KINDLOGGINGOP00000000000",
		ExecutorCredentialIdentity: contextConfigIdentity(t, kubeconfig), ExecutorCredentialVersion: "kind-admin-v1",
		OwnershipEpoch: 1, ReleaseName: "opshub-logging", Namespace: namespace,
		Timeout: 5 * time.Minute,
	}

	install := base
	install.Command, install.ChartArchive, install.Values = HelmInstall, chartV1, valuesV1
	install.Action = capability.ActionInstallationInstall
	install.ApprovedBundle = renderLoggingApprovedBundle(t, install, 1, false, serverVersion.GitVersion, apiVersions)
	prepareKindHelmMutation(t, ctx, mutationPlanner, &install, CurrentHelmReleaseEvidence{})
	if result, executeErr := helm.Execute(ctx, install); executeErr != nil || result.Revision != 1 {
		t.Fatalf("install result=%#v err=%v", result, executeErr)
	}
	waitForLoggingWorkloads(t, ctx, client, namespace)
	waitForLoggingPackageVersion(t, ctx, client, namespace, "0.1.0")
	waitForLokiMarker(t, ctx, client, namespace, "opshub-logging-canary-v1")
	pvcs := listLoggingPVCs(t, ctx, client, namespace)

	upgrade := base
	upgrade.Command, upgrade.ChartArchive, upgrade.Values = HelmUpgrade, chartV2, valuesV2
	upgrade.Action = capability.ActionInstallationUpgrade
	upgrade.OperationUID = "01KINDLOGGINGOP00000000001"
	upgrade.ApprovedBundle = renderLoggingApprovedBundle(t, upgrade, 2, true, serverVersion.GitVersion, apiVersions)
	current := CurrentHelmReleaseEvidence{Revision: 1, Bundle: install.ApprovedBundle, DisplayBundle: install.ApprovedBundle}
	prepareKindHelmMutation(t, ctx, mutationPlanner, &upgrade, current)
	if result, executeErr := helm.Execute(ctx, upgrade); executeErr != nil || result.Revision != 2 {
		t.Fatalf("upgrade result=%#v err=%v", result, executeErr)
	}
	waitForLoggingWorkloads(t, ctx, client, namespace)
	waitForLoggingPackageVersion(t, ctx, client, namespace, "0.2.0")
	waitForLokiMarker(t, ctx, client, namespace, "opshub-logging-canary-v2")

	rollback := base
	rollback.Command, rollback.ChartArchive, rollback.Values = HelmRollback, chartV1, valuesV1
	rollback.Action = capability.ActionInstallationRollback
	rollback.OperationUID, rollback.TargetRevision = "01KINDLOGGINGOP00000000002", 1
	rollback.ApprovedBundle = renderLoggingApprovedBundle(t, rollback, 3, true, serverVersion.GitVersion, apiVersions)
	current = CurrentHelmReleaseEvidence{
		Revision: 2, Bundle: upgrade.ApprovedBundle, DisplayBundle: upgrade.ApprovedBundle,
		NativeRollbackTarget: &HistoricalHelmReleaseEvidence{
			Revision: 1, Bundle: install.ApprovedBundle, DisplayBundle: install.ApprovedBundle,
		},
	}
	prepareKindHelmMutation(t, ctx, mutationPlanner, &rollback, current)
	if result, executeErr := helm.Execute(ctx, rollback); executeErr != nil || result.Revision != 3 || result.Fallback {
		t.Fatalf("rollback result=%#v err=%v", result, executeErr)
	}
	waitForLoggingWorkloads(t, ctx, client, namespace)
	waitForLoggingPackageVersion(t, ctx, client, namespace, "0.1.0")
	waitForLokiMarker(t, ctx, client, namespace, "opshub-logging-canary-v1")

	packageConfigMap, err := client.CoreV1().ConfigMaps(namespace).Get(ctx, "opshub-logging-package", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	packageConfigMap.Data["package-version"] = "manually-drifted"
	if _, err := client.CoreV1().ConfigMaps(namespace).Update(ctx, packageConfigMap, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	expectedConfigMap := loggingRenderedObject(t, install.ApprovedBundle.Regular, "ConfigMap", "opshub-logging-package")
	report := DetectDrift(ctx, kindCoreObjectReader{client: client}, []RenderedObject{expectedConfigMap}, base.InstallationUID, "1")
	if report.State != DriftModified || report.ReconcileAllowed() != nil {
		t.Fatalf("logging drift report = %#v", report)
	}

	reconcile := base
	reconcile.Command, reconcile.ChartArchive, reconcile.Values = HelmReconcile, chartV1, valuesV1
	reconcile.Action = capability.ActionInstallationReconcile
	reconcile.OperationUID = "01KINDLOGGINGOP00000000003"
	reconcile.ApprovedBundle = renderLoggingApprovedBundle(t, reconcile, 4, true, serverVersion.GitVersion, apiVersions)
	current = CurrentHelmReleaseEvidence{Revision: 3, Bundle: install.ApprovedBundle, DisplayBundle: install.ApprovedBundle}
	prepareKindHelmMutation(t, ctx, mutationPlanner, &reconcile, current)
	if result, executeErr := helm.Execute(ctx, reconcile); executeErr != nil || result.Revision != 4 {
		t.Fatalf("reconcile result=%#v err=%v", result, executeErr)
	}
	waitForLoggingPackageVersion(t, ctx, client, namespace, "0.1.0")

	uninstall := base
	uninstall.Command, uninstall.OperationUID = HelmUninstall, "01KINDLOGGINGOP00000000004"
	uninstall.Action = capability.ActionInstallationUninstall
	uninstall.ApprovedBundle = reconcile.ApprovedBundle
	current = CurrentHelmReleaseEvidence{
		Revision: 4, Bundle: reconcile.ApprovedBundle, DisplayBundle: reconcile.ApprovedBundle, Uninstall: true,
	}
	prepareKindHelmMutation(t, ctx, mutationPlanner, &uninstall, current)
	if _, executeErr := helm.Execute(ctx, uninstall); executeErr != nil {
		t.Fatalf("uninstall: %v", executeErr)
	}
	if _, err := client.CoreV1().ConfigMaps(namespace).Get(ctx, "opshub-logging-package", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("package ConfigMap must be removed, got %v", err)
	}
	for _, name := range pvcs {
		if _, err := client.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, name, metav1.GetOptions{}); err != nil {
			t.Fatalf("retained Loki PVC %s is missing: %v", name, err)
		}
	}
	if transportGuard.Count() != 0 || executionGuard.Count() < 10 {
		t.Fatalf("logging guard evidence is incomplete: staticTransport=%d execution=%d", transportGuard.Count(), executionGuard.Count())
	}
}

func archiveLoggingPackage(t *testing.T, cache, version string) []byte {
	t.Helper()
	root := filepath.Join("../testdata/packages/opshub-logging/versions", version, "chart")
	loaded, err := loader.LoadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, dependency := range []struct{ file, digest string }{
		{"loki-18.12.1.tgz", loggingLokiArchiveDigest},
		{"alloy-1.12.1.tgz", loggingAlloyArchiveDigest},
	} {
		archive, readErr := os.ReadFile(filepath.Join(cache, dependency.file))
		if readErr != nil {
			t.Fatal(readErr)
		}
		digest := sha256.Sum256(archive)
		if hex.EncodeToString(digest[:]) != dependency.digest {
			t.Fatalf("dependency %s checksum mismatch", dependency.file)
		}
		child, loadErr := loader.LoadArchive(bytes.NewReader(archive))
		if loadErr != nil {
			t.Fatalf("load dependency %s: %v", dependency.file, loadErr)
		}
		loaded.AddDependency(child)
	}
	filename, err := chartutil.Save(loaded, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	archive, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	return archive
}

func readLoggingKindValues(t *testing.T, version string) map[string]interface{} {
	t.Helper()
	values, err := chartutil.ReadValuesFile(filepath.Join("../testdata/packages/opshub-logging/versions", version, "profiles/kind.values.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return values.AsMap()
}

func renderLoggingApprovedBundle(t *testing.T, request HelmMutationRequest, revision int, upgrade bool, kubeVersion string, apiVersions []string) RenderedBundle {
	t.Helper()
	bundle, err := (HelmRenderer{}).Render(context.Background(), RenderCommand{
		ChartArchive: request.ChartArchive, ReleaseName: request.ReleaseName, Namespace: request.Namespace,
		Revision: revision, IsUpgrade: upgrade, Values: request.Values, KubeVersion: kubeVersion,
		APIVersions: append([]string(nil), apiVersions...), OwnershipAnnotations: ownershipAnnotations(request),
	})
	if err != nil {
		t.Fatal(err)
	}
	return bundle
}

func waitForLoggingWorkloads(t *testing.T, ctx context.Context, client kubernetes.Interface, namespace string) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Minute)
	for time.Now().Before(deadline) {
		pods, err := client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
		if err == nil && len(pods.Items) >= 3 {
			ready := true
			for _, pod := range pods.Items {
				if pod.Status.Phase != corev1.PodRunning || !podIsReady(pod) {
					ready = false
					break
				}
			}
			if ready {
				return
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(5 * time.Second):
		}
	}
	deployments, _ := client.AppsV1().Deployments(namespace).List(ctx, metav1.ListOptions{})
	statefulSets, _ := client.AppsV1().StatefulSets(namespace).List(ctx, metav1.ListOptions{})
	daemonSets, _ := client.AppsV1().DaemonSets(namespace).List(ctx, metav1.ListOptions{})
	t.Fatalf("logging workloads did not become ready: deployments=%s statefulsets=%s daemonsets=%s", summarizeDeployments(deployments.Items), summarizeStatefulSets(statefulSets.Items), summarizeDaemonSets(daemonSets.Items))
}

func podIsReady(pod corev1.Pod) bool {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

func waitForLoggingPackageVersion(t *testing.T, ctx context.Context, client kubernetes.Interface, namespace, version string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		item, err := client.CoreV1().ConfigMaps(namespace).Get(ctx, "opshub-logging-package", metav1.GetOptions{})
		if err == nil && item.Data["package-version"] == version {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(2 * time.Second):
		}
	}
	t.Fatalf("package version %s was not observed", version)
}

func waitForLokiMarker(t *testing.T, ctx context.Context, client *kubernetes.Clientset, namespace, marker string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		now := time.Now().UTC()
		body, err := client.CoreV1().RESTClient().Get().Namespace(namespace).Resource("services").
			Name("http:opshub-logging-loki:3100").SubResource("proxy").Suffix("loki", "api", "v1", "query_range").
			Param("query", fmt.Sprintf(`{opshub_canary="true"} |= %q`, marker)).
			Param("start", strconv.FormatInt(now.Add(-5*time.Minute).UnixNano(), 10)).
			Param("end", strconv.FormatInt(now.UnixNano(), 10)).Param("limit", "100").DoRaw(ctx)
		if err == nil && lokiResponseContains(body, marker) {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(5 * time.Second):
		}
	}
	t.Fatalf("Loki did not return canary marker %q", marker)
}

func lokiResponseContains(body []byte, marker string) bool {
	var payload struct {
		Status string `json:"status"`
		Data   struct {
			Result []struct {
				Values [][]string `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &payload) != nil || payload.Status != "success" {
		return false
	}
	for _, stream := range payload.Data.Result {
		for _, value := range stream.Values {
			if len(value) == 2 && strings.Contains(value[1], marker) {
				return true
			}
		}
	}
	return false
}

func listLoggingPVCs(t *testing.T, ctx context.Context, client kubernetes.Interface, namespace string) []string {
	t.Helper()
	items, err := client.CoreV1().PersistentVolumeClaims(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	result := make([]string, 0, len(items.Items))
	for _, item := range items.Items {
		result = append(result, item.Name)
	}
	if len(result) == 0 {
		t.Fatal("Loki install created no PVC")
	}
	return result
}

func loggingRenderedObject(t *testing.T, objects []RenderedObject, kind, name string) RenderedObject {
	t.Helper()
	for _, object := range objects {
		if object.Kind == kind && object.Name == name {
			return object
		}
	}
	t.Fatalf("rendered %s/%s not found", kind, name)
	return RenderedObject{}
}

func summarizeDeployments(items []appsv1.Deployment) string {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		parts = append(parts, fmt.Sprintf("%s:%d/%d", item.Name, item.Status.ReadyReplicas, item.Status.Replicas))
	}
	return strings.Join(parts, ",")
}

func summarizeStatefulSets(items []appsv1.StatefulSet) string {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		parts = append(parts, fmt.Sprintf("%s:%d/%d", item.Name, item.Status.ReadyReplicas, item.Status.Replicas))
	}
	return strings.Join(parts, ",")
}

func summarizeDaemonSets(items []appsv1.DaemonSet) string {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		parts = append(parts, fmt.Sprintf("%s:%d/%d", item.Name, item.Status.NumberReady, item.Status.DesiredNumberScheduled))
	}
	return strings.Join(parts, ",")
}
