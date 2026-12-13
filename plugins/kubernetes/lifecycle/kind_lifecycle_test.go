//go:build kind

package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

func TestKindHelmLifecycle(t *testing.T) {
	kubeconfig := os.Getenv("KUBECONFIG")
	if kubeconfig == "" {
		t.Fatal("KUBECONFIG is required for the kind lifecycle test")
	}
	rawConfig, err := clientcmd.LoadFromFile(kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	if rawConfig.CurrentContext != "kind-opshub-capability-ci" {
		t.Fatalf("refusing lifecycle test against non-kind context %q", rawConfig.CurrentContext)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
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
	namespace := "opshub-lifecycle-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), time.Minute)
		defer cleanupCancel()
		_ = client.CoreV1().Namespaces().Delete(cleanupCtx, namespace, metav1.DeleteOptions{})
	})

	chartV1 := archiveChartDirectory(t, "../testdata/charts/deterministic-v1")
	chartV2 := archiveChartDirectory(t, "../testdata/charts/deterministic-v2")
	valuesV1 := map[string]interface{}{"message": "release-v1", "persistence": map[string]interface{}{"enabled": true, "size": "16Mi"}}
	valuesV2 := map[string]interface{}{"message": "release-v2", "persistence": map[string]interface{}{"enabled": true, "size": "16Mi"}}

	transportGuard := &kindMutationGuard{clusterUID: "kind-opshub-capability-ci"}
	executionGuard := &kindExecutionGuard{clusterUID: transportGuard.clusterUID}
	lifecycle := HelmLifecycle{
		Factory: GuardedHelmConfigurationFactory{
			Resolver: kindRESTResolver{kubeconfig: kubeconfig}, Guard: transportGuard,
		},
		Runtime: SDKHelmActionRuntime{}, Guard: executionGuard,
	}
	base := HelmMutationRequest{
		ClusterUID: transportGuard.clusterUID, InstallationUID: "01KINDINSTALLATION00000000", OperationUID: "01KINDOPERATION0000000000",
		ExecutorCredentialIdentity: contextConfigIdentity(t, kubeconfig), ExecutorCredentialVersion: "kind-admin-v1",
		OwnershipEpoch: 1, ReleaseName: "fixture", Namespace: namespace, Timeout: 90 * time.Second,
	}

	install := base
	install.Command = HelmInstall
	install.Action = capability.ActionInstallationInstall
	install.ChartArchive = chartV1
	install.Values = valuesV1
	install.ApprovedBundle = renderApprovedBundle(t, install, 1, false)
	prepareKindHelmMutation(t, ctx, mutationPlanner, &install, CurrentHelmReleaseEvidence{})
	result, err := lifecycle.Execute(ctx, install)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if result.Revision != 1 {
		t.Fatalf("install revision = %d", result.Revision)
	}
	assertConfigMapMessage(t, ctx, client, namespace, "release-v1", "1.0.0")

	upgrade := base
	upgrade.Command = HelmUpgrade
	upgrade.Action = capability.ActionInstallationUpgrade
	upgrade.OperationUID = "01KINDOPERATION0000000001"
	upgrade.ChartArchive = chartV2
	upgrade.Values = valuesV2
	upgrade.ApprovedBundle = renderApprovedBundle(t, upgrade, 2, true)
	current := CurrentHelmReleaseEvidence{Revision: 1, Bundle: install.ApprovedBundle, DisplayBundle: install.ApprovedBundle}
	prepareKindHelmMutation(t, ctx, mutationPlanner, &upgrade, current)
	result, err = lifecycle.Execute(ctx, upgrade)
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if result.Revision != 2 {
		t.Fatalf("upgrade revision = %d", result.Revision)
	}
	assertConfigMapMessage(t, ctx, client, namespace, "release-v2", "2.0.0")

	rollback := base
	rollback.Command = HelmRollback
	rollback.Action = capability.ActionInstallationRollback
	rollback.OperationUID = "01KINDOPERATION0000000002"
	rollback.TargetRevision = 1
	rollback.ChartArchive = chartV1
	rollback.Values = valuesV1
	rollback.ApprovedBundle = renderApprovedBundle(t, rollback, 3, true)
	current = CurrentHelmReleaseEvidence{
		Revision: 2, Bundle: upgrade.ApprovedBundle, DisplayBundle: upgrade.ApprovedBundle,
		NativeRollbackTarget: &HistoricalHelmReleaseEvidence{
			Revision: 1, Bundle: install.ApprovedBundle, DisplayBundle: install.ApprovedBundle,
		},
	}
	prepareKindHelmMutation(t, ctx, mutationPlanner, &rollback, current)
	result, err = lifecycle.Execute(ctx, rollback)
	if err != nil {
		t.Fatalf("native rollback: %v", err)
	}
	if result.Revision != 3 || result.Fallback {
		t.Fatalf("rollback result = %#v", result)
	}
	assertConfigMapMessage(t, ctx, client, namespace, "release-v1", "1.0.0")

	configMap, err := client.CoreV1().ConfigMaps(namespace).Get(ctx, "fixture-state", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	configMap.Data["message"] = "manually-drifted"
	if _, err := client.CoreV1().ConfigMaps(namespace).Update(ctx, configMap, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	reader := kindCoreObjectReader{client: client}
	report := DetectDrift(ctx, reader, install.ApprovedBundle.Regular, base.InstallationUID, "1")
	if report.State != DriftModified || report.ReconcileAllowed() != nil {
		t.Fatalf("drift report = %#v", report)
	}

	reconcile := base
	reconcile.Command = HelmReconcile
	reconcile.Action = capability.ActionInstallationReconcile
	reconcile.OperationUID = "01KINDOPERATION0000000003"
	reconcile.ChartArchive = chartV1
	reconcile.Values = valuesV1
	reconcile.ApprovedBundle = renderApprovedBundle(t, reconcile, 4, true)
	current = CurrentHelmReleaseEvidence{Revision: 3, Bundle: install.ApprovedBundle, DisplayBundle: install.ApprovedBundle}
	prepareKindHelmMutation(t, ctx, mutationPlanner, &reconcile, current)
	result, err = lifecycle.Execute(ctx, reconcile)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if result.Revision != 4 {
		t.Fatalf("reconcile revision = %d", result.Revision)
	}
	assertConfigMapMessage(t, ctx, client, namespace, "release-v1", "1.0.0")

	uninstall := base
	uninstall.Command = HelmUninstall
	uninstall.Action = capability.ActionInstallationUninstall
	uninstall.OperationUID = "01KINDOPERATION0000000004"
	uninstall.ApprovedBundle = reconcile.ApprovedBundle
	current = CurrentHelmReleaseEvidence{
		Revision: 4, Bundle: reconcile.ApprovedBundle, DisplayBundle: reconcile.ApprovedBundle, Uninstall: true,
	}
	prepareKindHelmMutation(t, ctx, mutationPlanner, &uninstall, current)
	if _, err := lifecycle.Execute(ctx, uninstall); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if _, err := client.CoreV1().ConfigMaps(namespace).Get(ctx, "fixture-state", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("ConfigMap must be removed, got %v", err)
	}
	if _, err := client.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, "fixture-data", metav1.GetOptions{}); err != nil {
		t.Fatalf("retained PVC is missing: %v", err)
	}
	// The signed, operation-scoped exact transport policy supersedes the
	// factory's legacy static guard. Reaching that guard would mean the test
	// silently exercised the broad compatibility path instead.
	if transportGuard.Count() != 0 || executionGuard.Count() < 10 {
		t.Fatalf("guard evidence is incomplete: staticTransport=%d execution=%d", transportGuard.Count(), executionGuard.Count())
	}
}

func prepareKindHelmMutation(
	t *testing.T,
	ctx context.Context,
	planner HelmMutationPlanner,
	request *HelmMutationRequest,
	current CurrentHelmReleaseEvidence,
) {
	t.Helper()
	if planner == nil || request == nil {
		t.Fatal("kind Helm mutation planner and request are required")
	}
	if current.Revision == 0 {
		request.CurrentRelease = nil
	} else {
		copyOfCurrent := current
		request.CurrentRelease = &copyOfCurrent
	}
	plan, err := planner.PlanHelmMutation(ctx, HelmMutationPlanRequest{
		Action: request.Action, Namespace: request.Namespace, ReleaseName: request.ReleaseName,
		InstallationUID: request.InstallationUID, OwnershipEpoch: uint64(request.OwnershipEpoch),
		Current: current, Target: request.ApprovedBundle, TargetDisplay: request.ApprovedBundle,
	})
	if err != nil {
		t.Fatalf("plan %s: %v", request.Action, err)
	}
	request.HelmMutationPlan = &plan
}

func archiveChartDirectory(t *testing.T, directory string) []byte {
	t.Helper()
	loaded, err := loader.LoadDir(directory)
	if err != nil {
		t.Fatal(err)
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

func renderApprovedBundle(t *testing.T, request HelmMutationRequest, revision int, upgrade bool) RenderedBundle {
	t.Helper()
	bundle, err := (HelmRenderer{}).Render(context.Background(), RenderCommand{
		ChartArchive: request.ChartArchive, ReleaseName: request.ReleaseName, Namespace: request.Namespace,
		Revision: revision, IsUpgrade: upgrade, Values: request.Values, OwnershipAnnotations: ownershipAnnotations(request),
	})
	if err != nil {
		t.Fatal(err)
	}
	return bundle
}

func assertConfigMapMessage(t *testing.T, ctx context.Context, client kubernetes.Interface, namespace, message, chartVersion string) {
	t.Helper()
	configMap, err := client.CoreV1().ConfigMaps(namespace).Get(ctx, "fixture-state", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if configMap.Data["message"] != message || configMap.Data["chartVersion"] != chartVersion {
		t.Fatalf("unexpected ConfigMap data: %#v", configMap.Data)
	}
	if configMap.Annotations[AnnotationInstallationUID] == "" || configMap.Annotations[AnnotationOwnershipEpoch] != "1" {
		t.Fatalf("ownership annotations missing: %#v", configMap.Annotations)
	}
}

type kindRESTResolver struct{ kubeconfig string }

func (resolver kindRESTResolver) Resolve(_ context.Context, _, _ string, credentialVersion string) (genericclioptions.RESTClientGetter, string, error) {
	flags := genericclioptions.NewConfigFlags(false)
	flags.KubeConfig = &resolver.kubeconfig
	return flags, credentialVersion, nil
}

func contextConfigIdentity(t *testing.T, kubeconfig string) string {
	t.Helper()
	raw, err := clientcmd.LoadFromFile(kubeconfig)
	if err != nil || raw.Contexts[raw.CurrentContext] == nil || raw.Contexts[raw.CurrentContext].AuthInfo == "" {
		t.Fatalf("load kind credential identity: %v", err)
	}
	return raw.Contexts[raw.CurrentContext].AuthInfo
}

type kindMutationGuard struct {
	clusterUID string
	mu         sync.Mutex
	requests   []KubernetesMutationRequest
}

func (guard *kindMutationGuard) CheckKubernetesMutation(_ context.Context, request KubernetesMutationRequest) error {
	if request.ClusterUID != guard.clusterUID || request.ExecutorCredentialVersion != "kind-admin-v1" {
		return errors.New("target is outside isolated kind allowlist")
	}
	if request.Path == "" {
		return errors.New("empty Kubernetes mutation path")
	}
	guard.mu.Lock()
	guard.requests = append(guard.requests, request)
	guard.mu.Unlock()
	return nil
}

func (guard *kindMutationGuard) Count() int {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	return len(guard.requests)
}

type kindExecutionGuard struct {
	clusterUID string
	mu         sync.Mutex
	checks     []ExecutionCheck
}

func (guard *kindExecutionGuard) Check(_ context.Context, check ExecutionCheck) error {
	if check.ClusterUID != guard.clusterUID || check.OwnershipEpoch != 1 || check.ApprovedManifestDigest == "" {
		return fmt.Errorf("execution check is outside approved kind scope: %#v", check)
	}
	guard.mu.Lock()
	guard.checks = append(guard.checks, check)
	guard.mu.Unlock()
	return nil
}

func (guard *kindExecutionGuard) Count() int {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	return len(guard.checks)
}

type kindCoreObjectReader struct{ client kubernetes.Interface }

func (reader kindCoreObjectReader) Get(ctx context.Context, expected RenderedObject) (map[string]interface{}, error) {
	var object interface{}
	var err error
	switch expected.Kind {
	case "ConfigMap":
		object, err = reader.client.CoreV1().ConfigMaps(expected.Namespace).Get(ctx, expected.Name, metav1.GetOptions{})
	case "PersistentVolumeClaim":
		object, err = reader.client.CoreV1().PersistentVolumeClaims(expected.Namespace).Get(ctx, expected.Name, metav1.GetOptions{})
	default:
		return nil, fmt.Errorf("kind fixture reader does not support %s", expected.Kind)
	}
	if apierrors.IsNotFound(err) {
		return nil, ErrLiveObjectNotFound
	}
	if err != nil {
		return nil, err
	}
	return runtime.DefaultUnstructuredConverter.ToUnstructured(object)
}

func TestKindChartPathsStayInsideFixtureDirectory(t *testing.T) {
	for _, directory := range []string{"../testdata/charts/deterministic-v1", "../testdata/charts/deterministic-v2"} {
		absolute, err := filepath.Abs(directory)
		if err != nil || filepath.Base(filepath.Dir(absolute)) != "charts" {
			t.Fatalf("unsafe fixture directory %q", directory)
		}
	}
}
