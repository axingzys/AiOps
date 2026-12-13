package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

func TestVerifiedPostRendererAllowsOnlyApprovedObjectSet(t *testing.T) {
	archive := lifecycleChartArchive(t)
	request := HelmMutationRequest{InstallationUID: "01INSTALL", OwnershipEpoch: 7}
	bundle, err := (HelmRenderer{}).Render(context.Background(), RenderCommand{
		ChartArchive: archive, ReleaseName: "sample", Namespace: "logging", Revision: 1,
		OwnershipAnnotations: ownershipAnnotations(request), Values: map[string]interface{}{"replicas": 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	verified, err := NewVerifiedPostRenderer(bundle, ownershipAnnotations(request))
	if err != nil {
		t.Fatal(err)
	}
	raw := bytes.NewBufferString(renderedDeploymentManifest())
	output, err := verified.Run(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), AnnotationInstallationUID) || !strings.Contains(output.String(), `"7"`) {
		t.Fatalf("verified output lacks ownership annotations: %s", output.String())
	}
	changed := strings.Replace(renderedDeploymentManifest(), "replicas: 1", "replicas: 2", 1)
	if _, err := verified.Run(bytes.NewBufferString(changed)); err == nil || !strings.Contains(err.Error(), "POST_RENDER_OBJECT_MISMATCH") {
		t.Fatalf("changed manifest must be rejected, got %v", err)
	}
}

func TestRendererAddsConservativeRetentionPolicy(t *testing.T) {
	archive := testChartArchive(t, map[string]string{
		"Chart.yaml":  "apiVersion: v2\nname: retained\nversion: 1.0.0\n",
		"values.yaml": "{}\n",
		"templates/resources.yaml": `apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: data}
spec: {accessModes: [ReadWriteOnce], resources: {requests: {storage: 1Gi}}}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: shared-reader
  annotations: {opshub.io/shared-rbac: "true"}
rules: []
`,
	})
	bundle, err := (HelmRenderer{}).Render(context.Background(), RenderCommand{ChartArchive: archive, ReleaseName: "sample", Namespace: "logging"})
	if err != nil {
		t.Fatal(err)
	}
	if err := validateRetentionAnnotations(bundle.Regular); err != nil {
		t.Fatal(err)
	}
	for _, object := range bundle.Regular {
		if !bytes.Contains(object.Canonical, []byte(`"helm.sh/resource-policy":"keep"`)) {
			t.Fatalf("%s was not retained: %s", object.Identity(), object.Canonical)
		}
	}
}

func TestStoredHelmManifestRequiresRawOwnershipAndRetentionAnnotations(t *testing.T) {
	archive := testChartArchive(t, map[string]string{
		"Chart.yaml":  "apiVersion: v2\nname: retained\nversion: 1.0.0\n",
		"values.yaml": "{}\n",
		"templates/pvc.yaml": `apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: data, namespace: logging}
spec: {accessModes: [ReadWriteOnce], resources: {requests: {storage: 1Gi}}}
`,
	})
	request := HelmMutationRequest{InstallationUID: "01INSTALL", OwnershipEpoch: 7}
	bundle, err := (HelmRenderer{}).Render(context.Background(), RenderCommand{
		ChartArchive: archive, ReleaseName: "sample", Namespace: "logging", Revision: 1,
		OwnershipAnnotations: ownershipAnnotations(request), Values: map[string]interface{}{},
	})
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := NewVerifiedPostRenderer(bundle, ownershipAnnotations(request))
	if err != nil {
		t.Fatal(err)
	}
	raw := string(bundle.Regular[0].Canonical)
	if err := verifyStoredHelmManifest(raw, verifier, ownershipAnnotations(request)); err != nil {
		t.Fatalf("valid stored manifest rejected: %v", err)
	}
	missingKeep := strings.Replace(raw, `"helm.sh/resource-policy":"keep",`, "", 1)
	if err := verifyStoredHelmManifest(missingKeep, verifier, ownershipAnnotations(request)); err == nil ||
		!strings.Contains(err.Error(), "STORED_MANIFEST_RETENTION_MISSING") {
		t.Fatalf("missing raw keep annotation was hidden by normalization: %v", err)
	}
	missingOwner := strings.Replace(raw, `,"opshub.io/installation-uid":"01INSTALL"`, "", 1)
	if err := verifyStoredHelmManifest(missingOwner, verifier, ownershipAnnotations(request)); err == nil ||
		!strings.Contains(err.Error(), "STORED_MANIFEST_OWNERSHIP_MISSING") {
		t.Fatalf("missing raw ownership annotation was hidden by normalization: %v", err)
	}
}

func TestHelmLifecycleRejectsUnguardedOrNonSecretStorage(t *testing.T) {
	request := validLifecycleRequest(t)
	runtime := &recordingHelmRuntime{}
	lifecycle := HelmLifecycle{
		Factory: staticHelmFactory{configuration: memoryConfiguration(), evidence: HelmConfigurationEvidence{
			MutationsGuarded: true, ClusterUID: request.ClusterUID, ExecutorCredentialVersion: request.ExecutorCredentialVersion,
		}},
		Runtime: runtime,
		Guard:   &recordingExecutionGuard{},
	}
	_, err := lifecycle.Execute(context.Background(), request)
	if err == nil || !strings.Contains(err.Error(), "Kubernetes Secret storage is required") {
		t.Fatalf("memory storage must be rejected, got %v", err)
	}
	if runtime.calls != 0 {
		t.Fatal("unsafe configuration reached Helm runtime")
	}

	lifecycle.Factory = staticHelmFactory{configuration: secretConfiguration(), evidence: HelmConfigurationEvidence{
		MutationsGuarded: false, ClusterUID: request.ClusterUID, ExecutorCredentialVersion: request.ExecutorCredentialVersion,
	}}
	_, err = lifecycle.Execute(context.Background(), request)
	if err == nil || !strings.Contains(err.Error(), "UNGUARDED_KUBERNETES_TRANSPORT") {
		t.Fatalf("unguarded transport must be rejected, got %v", err)
	}
}

func TestHelmLifecycleRechecksGuardAndPinsInstallDefaults(t *testing.T) {
	request := validLifecycleRequest(t)
	runtime := &recordingHelmRuntime{}
	guard := &recordingExecutionGuard{}
	lifecycle := HelmLifecycle{
		Factory: staticHelmFactory{configuration: secretConfiguration(), evidence: HelmConfigurationEvidence{
			MutationsGuarded: true, ClusterUID: request.ClusterUID, ExecutorCredentialVersion: request.ExecutorCredentialVersion,
		}},
		Runtime: runtime,
		Guard:   guard,
	}
	result, err := lifecycle.Execute(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if result.Revision != 1 || runtime.calls != 1 || runtime.command != HelmInstall {
		t.Fatalf("unexpected result/runtime: %#v %#v", result, runtime)
	}
	if len(guard.phases) != 2 || guard.phases[0] != PhaseBeforeConfiguration || guard.phases[1] != PhaseBeforeHelmMutation {
		t.Fatalf("unexpected guard phases: %#v", guard.phases)
	}
	if runtime.options.PostRenderer == nil || runtime.options.MaxHistory != DefaultHelmMaxHistory {
		t.Fatalf("safe execution options not pinned: %#v", runtime.options)
	}
}

func TestHelmLifecycleStopsImmediatelyWhenGuardRejects(t *testing.T) {
	request := validLifecycleRequest(t)
	runtime := &recordingHelmRuntime{}
	guard := &recordingExecutionGuard{failAt: PhaseBeforeHelmMutation}
	lifecycle := HelmLifecycle{
		Factory: staticHelmFactory{configuration: secretConfiguration(), evidence: HelmConfigurationEvidence{
			MutationsGuarded: true, ClusterUID: request.ClusterUID, ExecutorCredentialVersion: request.ExecutorCredentialVersion,
		}}, Runtime: runtime, Guard: guard,
	}
	if _, err := lifecycle.Execute(context.Background(), request); err == nil || !strings.Contains(err.Error(), "execution guard rejected helm mutation") {
		t.Fatalf("guard rejection must fail closed, got %v", err)
	}
	if runtime.calls != 0 {
		t.Fatal("rejected operation reached Helm runtime")
	}
}

func validLifecycleRequest(t *testing.T) HelmMutationRequest {
	t.Helper()
	archive := lifecycleChartArchive(t)
	request := HelmMutationRequest{
		Command: HelmInstall, Action: capability.ActionInstallationInstall,
		ClusterUID: "01CLUSTER", InstallationUID: "01INSTALL", OperationUID: "01OPERATION",
		ExecutorCredentialIdentity: "executor-1", ExecutorCredentialVersion: "cred-v4",
		OwnershipEpoch: 7, ReleaseName: "sample", Namespace: "logging",
		ChartArchive: archive, Values: map[string]interface{}{"replicas": 1}, Timeout: time.Minute,
	}
	bundle, err := (HelmRenderer{}).Render(context.Background(), RenderCommand{
		ChartArchive: archive, ReleaseName: request.ReleaseName, Namespace: request.Namespace, Revision: 1,
		Values: request.Values, OwnershipAnnotations: ownershipAnnotations(request),
	})
	if err != nil {
		t.Fatal(err)
	}
	request.ApprovedBundle = bundle
	plan := testInstallHelmMutationPlan(t, bundle, request.Namespace, request.ReleaseName)
	request.HelmMutationPlan = &plan
	return request
}

func lifecycleChartArchive(t *testing.T) []byte {
	return testChartArchive(t, map[string]string{
		"Chart.yaml":                "apiVersion: v2\nname: lifecycle\nversion: 1.0.0\n",
		"values.yaml":               "replicas: 1\n",
		"templates/deployment.yaml": rawDeploymentManifest(),
	})
}

func rawDeploymentManifest() string {
	return `apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{ .Release.Name }}
  namespace: {{ .Release.Namespace }}
spec:
  replicas: {{ .Values.replicas }}
  selector: {matchLabels: {app: test}}
  template:
    metadata: {labels: {app: test}}
    spec:
      containers: [{name: app, image: "example.invalid/app@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}]
`
}

func renderedDeploymentManifest() string {
	return `apiVersion: apps/v1
kind: Deployment
metadata:
  name: sample
  namespace: logging
spec:
  replicas: 1
  selector: {matchLabels: {app: test}}
  template:
    metadata: {labels: {app: test}}
    spec:
      containers: [{name: app, image: "example.invalid/app@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}]
`
}

type secretNamedDriver struct{ driver.Driver }

func (secretNamedDriver) Name() string { return driver.SecretsDriverName }

func memoryConfiguration() *action.Configuration {
	return &action.Configuration{Releases: storage.Init(driver.NewMemory()), Log: func(string, ...interface{}) {}}
}

func secretConfiguration() *action.Configuration {
	return &action.Configuration{Releases: storage.Init(secretNamedDriver{Driver: driver.NewMemory()}), Log: func(string, ...interface{}) {}}
}

type staticHelmFactory struct {
	configuration *action.Configuration
	evidence      HelmConfigurationEvidence
	err           error
}

func (factory staticHelmFactory) ForExecutor(context.Context, string, string, string, string) (*action.Configuration, HelmConfigurationEvidence, error) {
	return factory.configuration, factory.evidence, factory.err
}

func (factory staticHelmFactory) ForExecutorReadOnly(context.Context, string, string, string, string) (*action.Configuration, HelmConfigurationEvidence, error) {
	return factory.configuration, factory.evidence, factory.err
}

type recordingExecutionGuard struct {
	phases []ExecutionPhase
	failAt ExecutionPhase
}

func (guard *recordingExecutionGuard) Check(_ context.Context, check ExecutionCheck) error {
	guard.phases = append(guard.phases, check.Phase)
	if check.Phase == guard.failAt {
		return errors.New("rejected")
	}
	return nil
}

type recordingHelmRuntime struct {
	calls   int
	command HelmCommand
	options HelmActionOptions
}

func (runtime *recordingHelmRuntime) Install(_ context.Context, _ *action.Configuration, _ *chart.Chart, _ map[string]interface{}, options HelmActionOptions) (*release.Release, error) {
	runtime.calls++
	runtime.command = HelmInstall
	runtime.options = options
	return &release.Release{Name: options.ReleaseName, Version: 1, Info: &release.Info{Status: release.StatusDeployed}}, nil
}

func (runtime *recordingHelmRuntime) Upgrade(_ context.Context, _ *action.Configuration, _ *chart.Chart, _ map[string]interface{}, options HelmActionOptions) (*release.Release, error) {
	runtime.calls++
	runtime.command = HelmUpgrade
	runtime.options = options
	return &release.Release{Name: options.ReleaseName, Version: 2, Info: &release.Info{Status: release.StatusDeployed}}, nil
}

func (runtime *recordingHelmRuntime) Rollback(_ context.Context, _ *action.Configuration, options HelmActionOptions) error {
	runtime.calls++
	runtime.command = HelmRollback
	runtime.options = options
	return nil
}

func (runtime *recordingHelmRuntime) Uninstall(_ context.Context, _ *action.Configuration, options HelmActionOptions) (*release.UninstallReleaseResponse, error) {
	runtime.calls++
	runtime.command = HelmUninstall
	runtime.options = options
	return &release.UninstallReleaseResponse{Release: &release.Release{Name: options.ReleaseName, Version: 2}}, nil
}
