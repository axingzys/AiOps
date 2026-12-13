package lifecycle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	helmkube "helm.sh/helm/v3/pkg/kube"
	"helm.sh/helm/v3/pkg/postrender"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

const (
	AnnotationInstallationUID = "opshub.io/installation-uid"
	AnnotationOwnershipEpoch  = "opshub.io/ownership-epoch"
	// History pruning would issue DELETE requests for release Secrets selected
	// inside Helm after preflight. Until every pruned Secret UID/RV is included
	// in the signed plan, managed lifecycle keeps unlimited history.
	DefaultHelmMaxHistory  = 0
	opshubHelmFieldManager = "opshub-helm"
)

func init() {
	// Helm otherwise derives this query value from os.Args[0], making the
	// transport authority process-name dependent. Pin it before any client is
	// constructed; Execute also fails closed if another package mutates it.
	helmkube.ManagedFieldsManager = opshubHelmFieldManager
}

type HelmCommand string

const (
	HelmInstall   HelmCommand = "install"
	HelmUpgrade   HelmCommand = "upgrade"
	HelmRollback  HelmCommand = "rollback"
	HelmUninstall HelmCommand = "uninstall"
	HelmReconcile HelmCommand = "reconcile"
)

type ExecutionPhase string

const (
	PhaseBeforeConfiguration          ExecutionPhase = "beforeConfiguration"
	PhaseBeforeCRDMutation            ExecutionPhase = "beforeCRDMutation"
	PhaseBeforeCRDResourceMutation    ExecutionPhase = "beforeCRDResourceMutation"
	PhaseBeforeHelmMutation           ExecutionPhase = "beforeHelmMutation"
	PhaseBeforeHelmTransportMutation  ExecutionPhase = "beforeHelmTransportMutation"
	PhaseBeforeSecretResourceMutation ExecutionPhase = "beforeSecretResourceMutation"
)

// ExecutionCheck is intentionally richer than the Helm action needs. A real
// guard must re-check the gate, actor/executor authorization, artifact and
// render attestations, ownership, baseline, risk, generation and revision for
// every mutation boundary.
type ExecutionCheck struct {
	Phase                     ExecutionPhase
	Command                   HelmCommand
	ClusterUID                string
	InstallationUID           string
	OperationUID              string
	ExecutorCredentialVersion string
	OwnershipEpoch            int64
	ApprovedManifestDigest    string
	mutationPolicy            *helmMutationTransportPolicy
}

type ExecutionGuard interface {
	Check(ctx context.Context, check ExecutionCheck) error
}

type HelmConfigurationEvidence struct {
	MutationsGuarded          bool
	ClusterUID                string
	ExecutorCredentialVersion string
}

// HelmConfigurationFactory must build the REST clients from the operation's
// immutable executor credential version. MutationsGuarded certifies that the
// underlying transport also invokes the execution guard at request time.
type HelmConfigurationFactory interface {
	ForExecutor(ctx context.Context, clusterUID, credentialIdentity, executorCredentialVersion, namespace string) (*action.Configuration, HelmConfigurationEvidence, error)
}

// OperationScopedHelmConfigurationFactory binds every Kubernetes mutation
// performed by Helm/client-go to the current Worker's fenced claim guard. A
// long-lived/static callback is not equivalent because it cannot prove the DB
// lease and Kubernetes Lease still belong to this operation.
type OperationScopedHelmConfigurationFactory interface {
	HelmConfigurationFactory
	ForExecutorWithMutationGuard(
		ctx context.Context,
		clusterUID, credentialIdentity, executorCredentialVersion, namespace string,
		guard ExecutionGuard,
		check ExecutionCheck,
	) (*action.Configuration, HelmConfigurationEvidence, error)
}

// ReadOnlyHelmConfigurationFactory is used by recovery observation. It binds
// the same sealed executor target but rejects every non-GET/HEAD/OPTIONS
// request without advancing a mutation boundary.
type ReadOnlyHelmConfigurationFactory interface {
	HelmConfigurationFactory
	ForExecutorReadOnly(ctx context.Context, clusterUID, credentialIdentity, executorCredentialVersion, namespace string) (*action.Configuration, HelmConfigurationEvidence, error)
}

type CRDMutator interface {
	Apply(ctx context.Context, configuration *action.Configuration, objects []RenderedObject) error
}

type SecretMutator interface {
	Apply(ctx context.Context) error
}

type HelmActionOptions struct {
	ReleaseName  string
	Namespace    string
	Timeout      time.Duration
	MaxHistory   int
	Target       int
	PostRenderer postrender.PostRenderer
}

type HelmActionRuntime interface {
	Install(ctx context.Context, configuration *action.Configuration, chart *chart.Chart, values map[string]interface{}, options HelmActionOptions) (*release.Release, error)
	Upgrade(ctx context.Context, configuration *action.Configuration, chart *chart.Chart, values map[string]interface{}, options HelmActionOptions) (*release.Release, error)
	Rollback(ctx context.Context, configuration *action.Configuration, options HelmActionOptions) error
	Uninstall(ctx context.Context, configuration *action.Configuration, options HelmActionOptions) (*release.UninstallReleaseResponse, error)
}

type HelmMutationRequest struct {
	Command                       HelmCommand
	Action                        capability.ActionName
	PackageKey                    string
	ClusterUID                    string
	ActorUID                      string
	ActorTenantUID                string
	InstallationUID               string
	OperationUID                  string
	ExecutorCredentialVersion     string
	ExecutorCredentialIdentity    string
	OwnershipEpoch                int64
	ReleaseName                   string
	Namespace                     string
	ChartArchive                  []byte
	Values                        map[string]interface{}
	KubeVersion                   string
	APIVersions                   []string
	ApprovedBundle                RenderedBundle
	CurrentRelease                *CurrentHelmReleaseEvidence
	HelmMutationPlan              *HelmMutationPlan
	CRDPhaseApproval              *CRDPhaseApproval
	SecretMaterializationSpecs    []SecretMaterializationSpec
	SecretMaterializationApproval *SecretMaterializationApproval
	RequiredAccesses              []capability.KubernetesAccess
	ResourceBaselineHash          string
	CRDBaselineHash               string
	RegularBaselineHash           string
	SecretBaselineHash            string
	TargetRevision                int
	Timeout                       time.Duration
}

type HelmMutationResult struct {
	ReleaseName string
	Revision    int
	Status      string
	Fallback    bool
}

type HelmLifecycle struct {
	Factory HelmConfigurationFactory
	Runtime HelmActionRuntime
	Guard   ExecutionGuard
	CRDs    CRDMutator
	Secrets SecretMutator
}

func (lifecycle HelmLifecycle) Execute(ctx context.Context, request HelmMutationRequest) (HelmMutationResult, error) {
	if err := validateHelmMutationRequest(request); err != nil {
		return HelmMutationResult{}, err
	}
	if helmkube.ManagedFieldsManager != opshubHelmFieldManager {
		return HelmMutationResult{}, errors.New("Helm field manager binding changed")
	}
	if lifecycle.Factory == nil || lifecycle.Runtime == nil || lifecycle.Guard == nil {
		return HelmMutationResult{}, errors.New("helm lifecycle dependencies are incomplete")
	}
	transportPolicy, err := buildHelmMutationTransportPolicy(request)
	if err != nil {
		return HelmMutationResult{}, errors.New("signed Helm transport policy is invalid")
	}
	ctx = withHelmMutationTransportPolicy(ctx, transportPolicy)
	check := ExecutionCheck{
		Command: request.Command, ClusterUID: request.ClusterUID, InstallationUID: request.InstallationUID,
		OperationUID: request.OperationUID, ExecutorCredentialVersion: request.ExecutorCredentialVersion,
		OwnershipEpoch: request.OwnershipEpoch, ApprovedManifestDigest: request.ApprovedBundle.Digest(),
		mutationPolicy: transportPolicy,
	}
	check.Phase = PhaseBeforeConfiguration
	if err := lifecycle.Guard.Check(ctx, check); err != nil {
		return HelmMutationResult{}, fmt.Errorf("execution guard rejected configuration: %w", err)
	}
	configuration, evidence, err := lifecycle.helmConfigurationForMutation(ctx, request, check)
	if err != nil {
		return HelmMutationResult{}, fmt.Errorf("build executor helm configuration: %w", err)
	}
	if err := validateHelmConfiguration(configuration, evidence, request); err != nil {
		return HelmMutationResult{}, err
	}

	verifier, err := NewVerifiedPostRenderer(request.ApprovedBundle, ownershipAnnotations(request))
	if err != nil {
		return HelmMutationResult{}, err
	}
	options := HelmActionOptions{
		ReleaseName: request.ReleaseName, Namespace: request.Namespace, Timeout: request.Timeout,
		MaxHistory: DefaultHelmMaxHistory, Target: request.TargetRevision, PostRenderer: verifier,
	}
	if len(request.ApprovedBundle.CRDs) > 0 && request.Command != HelmUninstall && request.Command != HelmRollback {
		if lifecycle.CRDs == nil {
			return HelmMutationResult{}, errors.New("verified CRD mutator is required")
		}
		check.Phase = PhaseBeforeCRDMutation
		if err := lifecycle.Guard.Check(ctx, check); err != nil {
			return HelmMutationResult{}, fmt.Errorf("execution guard rejected CRD mutation: %w", err)
		}
		if err := lifecycle.CRDs.Apply(ctx, configuration, request.ApprovedBundle.CRDs); err != nil {
			return HelmMutationResult{}, fmt.Errorf("apply verified CRD phase: %w", err)
		}
	}
	if len(request.SecretMaterializationSpecs) != 0 {
		if lifecycle.Secrets == nil {
			return HelmMutationResult{}, errors.New("verified Secret materializer is required")
		}
		check.Phase = PhaseBeforeSecretMaterialization
		if err := lifecycle.Guard.Check(ctx, check); err != nil {
			return HelmMutationResult{}, fmt.Errorf("execution guard rejected Secret materialization: %w", err)
		}
		if err := lifecycle.Secrets.Apply(ctx); err != nil {
			return HelmMutationResult{}, fmt.Errorf("apply verified Secret materialization phase: %w", err)
		}
	}

	check.Phase = PhaseBeforeHelmMutation
	if err := lifecycle.Guard.Check(ctx, check); err != nil {
		return HelmMutationResult{}, fmt.Errorf("execution guard rejected helm mutation: %w", err)
	}
	return lifecycle.run(ctx, configuration, request, options, verifier)
}

func (lifecycle HelmLifecycle) helmConfigurationForMutation(
	ctx context.Context,
	request HelmMutationRequest,
	check ExecutionCheck,
) (*action.Configuration, HelmConfigurationEvidence, error) {
	factory, operationScoped := lifecycle.Factory.(OperationScopedHelmConfigurationFactory)
	if !operationScoped {
		return lifecycle.Factory.ForExecutor(
			ctx, request.ClusterUID, request.ExecutorCredentialIdentity,
			request.ExecutorCredentialVersion, request.Namespace,
		)
	}
	check.Phase = PhaseBeforeHelmTransportMutation
	return factory.ForExecutorWithMutationGuard(
		ctx, request.ClusterUID, request.ExecutorCredentialIdentity,
		request.ExecutorCredentialVersion, request.Namespace, lifecycle.Guard, check,
	)
}

func (lifecycle HelmLifecycle) run(ctx context.Context, configuration *action.Configuration, request HelmMutationRequest, options HelmActionOptions, verifier *VerifiedPostRenderer) (HelmMutationResult, error) {
	if actionRequiresCurrentHelmRelease(request.Action) {
		deployed, err := configuration.Releases.Deployed(request.ReleaseName)
		if err != nil || deployed == nil || deployed.Info == nil || request.CurrentRelease == nil || request.HelmMutationPlan == nil ||
			deployed.Version != int(request.CurrentRelease.Revision) || deployed.Version != int(request.HelmMutationPlan.ReleaseRevision) {
			return HelmMutationResult{}, errors.New("verify deployed Helm release before mutation: current release evidence changed")
		}
		if err := verifyStoredHelmManifestEvidence(deployed.Manifest, request, request.CurrentRelease.Bundle, request.CurrentRelease.LegacyOwnership); err != nil {
			return HelmMutationResult{}, fmt.Errorf("verify deployed Helm release before mutation: %w", err)
		}
	}
	switch request.Command {
	case HelmInstall:
		loaded, err := loadImmutableChart(request.ChartArchive)
		if err != nil {
			return HelmMutationResult{}, err
		}
		result, err := lifecycle.Runtime.Install(ctx, configuration, loaded, request.Values, options)
		return helmReleaseResult(result, false, err)
	case HelmUpgrade, HelmReconcile:
		loaded, err := loadImmutableChart(request.ChartArchive)
		if err != nil {
			return HelmMutationResult{}, err
		}
		result, err := lifecycle.Runtime.Upgrade(ctx, configuration, loaded, request.Values, options)
		return helmReleaseResult(result, false, err)
	case HelmRollback:
		if request.CurrentRelease == nil || request.CurrentRelease.NativeRollbackTarget == nil {
			return HelmMutationResult{}, errors.New("native rollback target evidence is missing")
		}
		historical := request.CurrentRelease.NativeRollbackTarget
		target, err := configuration.Releases.Get(request.ReleaseName, request.TargetRevision)
		if err == nil {
			if target == nil || target.Version != int(historical.Revision) {
				return HelmMutationResult{}, errors.New("native rollback target identity changed")
			}
			if verifyErr := verifyStoredHelmManifestEvidence(target.Manifest, request, historical.Bundle, false); verifyErr != nil {
				// A present but altered target must never be converted into fallback
				// authority; fallback is only for a genuinely pruned history record.
				return HelmMutationResult{}, fmt.Errorf("verify native rollback target: %w", verifyErr)
			}
			if rollbackErr := lifecycle.Runtime.Rollback(ctx, configuration, options); rollbackErr != nil {
				return HelmMutationResult{}, rollbackErr
			}
			latest, latestErr := configuration.Releases.Last(request.ReleaseName)
			if latestErr != nil {
				return HelmMutationResult{}, latestErr
			}
			if verifyErr := verifyStoredHelmManifestEvidence(latest.Manifest, request, historical.Bundle, false); verifyErr != nil {
				return HelmMutationResult{}, fmt.Errorf("verify native rollback result: %w", verifyErr)
			}
			return helmReleaseResult(latest, false, nil)
		}
		if err != nil && !errors.Is(err, driver.ErrReleaseNotFound) {
			return HelmMutationResult{}, fmt.Errorf("read helm rollback target: %w", err)
		}
		// When Helm history was pruned, the operation must carry the immutable
		// target artifact and values. A deterministic upgrade creates a new
		// rollback revision while preserving the audit chain.
		loaded, loadErr := loadImmutableChart(request.ChartArchive)
		if loadErr != nil {
			return HelmMutationResult{}, fmt.Errorf("rollback target missing and fallback artifact is unavailable: %w", loadErr)
		}
		result, upgradeErr := lifecycle.Runtime.Upgrade(ctx, configuration, loaded, request.Values, options)
		return helmReleaseResult(result, true, upgradeErr)
	case HelmUninstall:
		deployed, err := configuration.Releases.Deployed(request.ReleaseName)
		if err != nil {
			return HelmMutationResult{}, fmt.Errorf("read deployed release before uninstall: %w", err)
		}
		if request.CurrentRelease == nil {
			return HelmMutationResult{}, errors.New("verify uninstall manifest and retention policy: current release evidence is missing")
		}
		if verifyErr := verifyStoredHelmManifestEvidence(
			deployed.Manifest, request, request.CurrentRelease.Bundle, request.CurrentRelease.LegacyOwnership,
		); verifyErr != nil {
			return HelmMutationResult{}, fmt.Errorf("verify uninstall manifest and retention policy: %w", verifyErr)
		}
		if err := validateRetentionAnnotations(request.ApprovedBundle.Regular); err != nil {
			return HelmMutationResult{}, err
		}
		response, err := lifecycle.Runtime.Uninstall(ctx, configuration, options)
		if err != nil {
			return HelmMutationResult{}, err
		}
		result := HelmMutationResult{ReleaseName: request.ReleaseName, Status: string(release.StatusUninstalled)}
		if response != nil && response.Release != nil {
			result.Revision = response.Release.Version
		}
		return result, nil
	default:
		return HelmMutationResult{}, fmt.Errorf("unsupported helm command %q", request.Command)
	}
}

func verifyStoredHelmManifestEvidence(
	raw string,
	request HelmMutationRequest,
	expected RenderedBundle,
	legacy bool,
) error {
	if strings.TrimSpace(raw) == "" || request.InstallationUID == "" || request.OwnershipEpoch <= 0 {
		return ErrHelmMutationPlanChanged
	}
	content := []byte(raw)
	defer zeroBytes(content)
	objects, err := decodeRawStoredHelmManifest(content, request.Namespace)
	if err != nil {
		return err
	}
	defer clearRenderedObjects(objects)
	return validateCurrentStoredHelmManifest(objects, expected.Regular, HelmMutationPlanRequest{
		Namespace: request.Namespace, ReleaseName: request.ReleaseName, InstallationUID: request.InstallationUID,
		OwnershipEpoch: uint64(request.OwnershipEpoch), Current: CurrentHelmReleaseEvidence{LegacyOwnership: legacy},
	})
}

// verifyStoredHelmManifest rejects legacy/tampered release records before a
// native rollback or uninstall. VerifiedPostRenderer intentionally injects
// product annotations into newly rendered charts; using it alone to inspect a
// historical raw manifest would hide a missing keep/ownership annotation even
// though Helm acts on that unmodified stored manifest.
func verifyStoredHelmManifest(raw string, verifier *VerifiedPostRenderer, ownership map[string]string) error {
	if verifier == nil || strings.TrimSpace(raw) == "" || len(ownership) != 2 {
		return errors.New("stored Helm manifest verification is incomplete")
	}
	decoder := utilyaml.NewYAMLOrJSONDecoder(strings.NewReader(raw), 4096)
	objects := 0
	for {
		var document json.RawMessage
		err := decoder.Decode(&document)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("decode stored Helm manifest: %w", err)
		}
		if len(bytes.TrimSpace(document)) == 0 || bytes.Equal(bytes.TrimSpace(document), []byte("null")) {
			continue
		}
		var object map[string]interface{}
		if err := json.Unmarshal(document, &object); err != nil {
			return fmt.Errorf("decode stored Helm object: %w", err)
		}
		resource := unstructured.Unstructured{Object: object}
		if resource.GetAPIVersion() == "" || resource.GetKind() == "" || resource.GetName() == "" {
			return errors.New("stored Helm object identity is incomplete")
		}
		annotations := resource.GetAnnotations()
		for key, expected := range ownership {
			if annotations[key] != expected {
				return fmt.Errorf("STORED_MANIFEST_OWNERSHIP_MISSING: %s/%s", resource.GetKind(), resource.GetName())
			}
		}
		requiresKeep := resource.GetKind() == "PersistentVolumeClaim" || resource.GetKind() == "Namespace"
		if isRBACKind(resource.GetKind()) && strings.EqualFold(annotations[AnnotationSharedRBAC], "true") {
			requiresKeep = true
		}
		if requiresKeep && annotations[AnnotationResourcePolicy] != ResourcePolicyKeep {
			return fmt.Errorf("STORED_MANIFEST_RETENTION_MISSING: %s/%s", resource.GetKind(), resource.GetName())
		}
		objects++
	}
	if objects == 0 {
		return errors.New("stored Helm manifest contains no objects")
	}
	_, err := verifier.Run(bytes.NewBufferString(raw))
	return err
}

func validateHelmMutationRequest(request HelmMutationRequest) error {
	if request.Command == "" || request.ClusterUID == "" || request.InstallationUID == "" || request.OperationUID == "" || request.ExecutorCredentialIdentity == "" || request.ExecutorCredentialVersion == "" {
		return errors.New("operation, installation, cluster, command and executor credential version are required")
	}
	if request.OwnershipEpoch <= 0 || strings.TrimSpace(request.ReleaseName) == "" || strings.TrimSpace(request.Namespace) == "" {
		return errors.New("positive ownership epoch, release name and namespace are required")
	}
	if !helmMutationActionMatchesCommand(request.Action, request.Command) {
		return errors.New("Helm action and command do not match")
	}
	if request.Command == HelmRollback && request.TargetRevision <= 0 {
		return errors.New("rollback target revision is required")
	}
	if len(request.ApprovedBundle.Hooks) > 0 {
		return ErrHooksForbidden
	}
	if actionRequiresHelmMutationPlan(request.Action) {
		if request.HelmMutationPlan == nil || ValidateHelmMutationPlan(*request.HelmMutationPlan) != nil ||
			request.HelmMutationPlan.Action != request.Action || request.HelmMutationPlan.Namespace != request.Namespace ||
			request.HelmMutationPlan.ReleaseName != request.ReleaseName {
			return errors.New("signed current Helm mutation evidence is required")
		}
		if actionRequiresCurrentHelmRelease(request.Action) &&
			(request.CurrentRelease == nil || request.HelmMutationPlan.ReleaseRevision != request.CurrentRelease.Revision) {
			return errors.New("signed current Helm mutation evidence is required")
		}
		if request.Action == capability.ActionInstallationInstall && request.CurrentRelease != nil {
			return errors.New("unexpected current Helm release evidence")
		}
	} else if request.CurrentRelease != nil || request.HelmMutationPlan != nil {
		return errors.New("unexpected current Helm mutation evidence")
	}
	if (len(request.SecretMaterializationSpecs) == 0) != (request.SecretMaterializationApproval == nil) {
		return errors.New("Secret materialization specifications and approval must be present together")
	}
	if len(request.SecretMaterializationSpecs) != 0 && request.Command == HelmUninstall {
		return errors.New("Secret materialization is not valid for uninstall")
	}
	switch request.Command {
	case HelmInstall, HelmUpgrade, HelmRollback, HelmUninstall, HelmReconcile:
		return nil
	default:
		return fmt.Errorf("unsupported helm command %q", request.Command)
	}
}

func helmMutationActionMatchesCommand(action capability.ActionName, command HelmCommand) bool {
	switch action {
	case capability.ActionInstallationInstall:
		return command == HelmInstall
	case capability.ActionInstallationUpgrade, capability.ActionInstallationMigrate:
		return command == HelmUpgrade
	case capability.ActionInstallationRollback:
		return command == HelmRollback
	case capability.ActionInstallationUninstall:
		return command == HelmUninstall
	case capability.ActionInstallationReconcile:
		return command == HelmReconcile
	default:
		return false
	}
}

func validateHelmConfiguration(configuration *action.Configuration, evidence HelmConfigurationEvidence, request HelmMutationRequest) error {
	if configuration == nil || configuration.Releases == nil || configuration.Releases.Driver == nil {
		return errors.New("helm configuration has no release storage")
	}
	if !evidence.MutationsGuarded {
		return errors.New("UNGUARDED_KUBERNETES_TRANSPORT")
	}
	if evidence.ClusterUID != request.ClusterUID || evidence.ExecutorCredentialVersion != request.ExecutorCredentialVersion {
		return errors.New("EXECUTOR_CONFIGURATION_MISMATCH")
	}
	if configuration.Releases.Driver.Name() != driver.SecretsDriverName {
		return fmt.Errorf("unsafe helm release storage driver %q; Kubernetes Secret storage is required", configuration.Releases.Driver.Name())
	}
	return nil
}

func ownershipAnnotations(request HelmMutationRequest) map[string]string {
	return map[string]string{
		AnnotationInstallationUID: request.InstallationUID,
		AnnotationOwnershipEpoch:  fmt.Sprintf("%d", request.OwnershipEpoch),
	}
}

func loadImmutableChart(archive []byte) (*chart.Chart, error) {
	if len(archive) == 0 {
		return nil, errors.New("immutable chart artifact is required")
	}
	loaded, err := loader.LoadArchive(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("load immutable chart artifact: %w", err)
	}
	return loaded, nil
}

func helmReleaseResult(result *release.Release, fallback bool, err error) (HelmMutationResult, error) {
	if err != nil {
		return HelmMutationResult{}, err
	}
	if result == nil || result.Info == nil {
		return HelmMutationResult{}, errors.New("helm returned an incomplete release result")
	}
	return HelmMutationResult{ReleaseName: result.Name, Revision: result.Version, Status: result.Info.Status.String(), Fallback: fallback}, nil
}

func validateRetentionAnnotations(objects []RenderedObject) error {
	for _, object := range objects {
		resourcePolicy := ""
		if metadata, ok := object.Object["metadata"].(map[string]interface{}); ok {
			if annotations, ok := metadata["annotations"].(map[string]interface{}); ok {
				resourcePolicy, _ = annotations[AnnotationResourcePolicy].(string)
			}
		}
		requiresKeep := object.Kind == "PersistentVolumeClaim" || object.Kind == "Namespace"
		if isRBACKind(object.Kind) {
			shared := ""
			if metadata, ok := object.Object["metadata"].(map[string]interface{}); ok {
				if annotations, ok := metadata["annotations"].(map[string]interface{}); ok {
					shared, _ = annotations[AnnotationSharedRBAC].(string)
				}
			}
			requiresKeep = strings.EqualFold(shared, "true")
		}
		if requiresKeep && resourcePolicy != ResourcePolicyKeep {
			return fmt.Errorf("RETENTION_POLICY_MISSING: %s", object.Identity())
		}
	}
	return nil
}

func isRBACKind(kind string) bool {
	switch kind {
	case "Role", "RoleBinding", "ClusterRole", "ClusterRoleBinding":
		return true
	default:
		return false
	}
}

// VerifiedPostRenderer is the mandatory boundary between Helm rendering and
// Kubernetes mutation. It only emits the exact objects approved by preflight.
type VerifiedPostRenderer struct {
	expected  []RenderedObject
	ownership map[string]string
}

func NewVerifiedPostRenderer(bundle RenderedBundle, ownership map[string]string) (*VerifiedPostRenderer, error) {
	if len(bundle.Hooks) > 0 {
		return nil, ErrHooksForbidden
	}
	expected := append([]RenderedObject(nil), bundle.Regular...)
	return &VerifiedPostRenderer{expected: expected, ownership: ownership}, nil
}

func (renderer *VerifiedPostRenderer) Run(input *bytes.Buffer) (*bytes.Buffer, error) {
	if renderer == nil || input == nil {
		return nil, errors.New("verified post-renderer received no manifest")
	}
	actual, err := decodeRenderedObjects("helm-post-render", input.Bytes(), false, renderer.ownership)
	if err != nil {
		return nil, err
	}
	bundle := RenderedBundle{Regular: actual}
	if err := sortAndValidateObjects(&bundle); err != nil {
		return nil, err
	}
	expectedBundle := RenderedBundle{Regular: append([]RenderedObject(nil), renderer.expected...)}
	if err := sortAndValidateObjects(&expectedBundle); err != nil {
		return nil, fmt.Errorf("invalid approved bundle: %w", err)
	}
	if len(bundle.Regular) != len(expectedBundle.Regular) {
		return nil, fmt.Errorf("POST_RENDER_SET_MISMATCH: expected %d objects, received %d", len(expectedBundle.Regular), len(bundle.Regular))
	}
	for index := range bundle.Regular {
		actualObject, expectedObject := bundle.Regular[index], expectedBundle.Regular[index]
		if actualObject.Identity() != expectedObject.Identity() || !bytes.Equal(actualObject.Canonical, expectedObject.Canonical) {
			return nil, fmt.Errorf("POST_RENDER_OBJECT_MISMATCH: %s", actualObject.Identity())
		}
	}
	output := &bytes.Buffer{}
	for _, object := range bundle.Regular {
		output.WriteString("---\n")
		output.Write(object.Canonical)
		output.WriteByte('\n')
	}
	return output, nil
}

// SDKHelmActionRuntime pins all write-affecting Helm options to the product's
// safe defaults. Callers cannot enable hooks, CRD side effects, force replace,
// namespace creation or ownership adoption through this interface.
type SDKHelmActionRuntime struct{}

func (SDKHelmActionRuntime) Install(ctx context.Context, configuration *action.Configuration, loaded *chart.Chart, values map[string]interface{}, options HelmActionOptions) (*release.Release, error) {
	client := action.NewInstall(configuration)
	client.ReleaseName = options.ReleaseName
	client.Namespace = options.Namespace
	client.Timeout = options.Timeout
	client.DisableHooks = true
	client.SkipCRDs = true
	client.CreateNamespace = false
	client.Force = false
	client.TakeOwnership = false
	client.PostRenderer = options.PostRenderer
	return client.RunWithContext(ctx, loaded, values)
}

func (SDKHelmActionRuntime) Upgrade(ctx context.Context, configuration *action.Configuration, loaded *chart.Chart, values map[string]interface{}, options HelmActionOptions) (*release.Release, error) {
	client := action.NewUpgrade(configuration)
	client.Namespace = options.Namespace
	client.Timeout = options.Timeout
	client.MaxHistory = options.MaxHistory
	client.DisableHooks = true
	client.SkipCRDs = true
	client.Force = false
	client.TakeOwnership = false
	client.PostRenderer = options.PostRenderer
	return client.RunWithContext(ctx, options.ReleaseName, loaded, values)
}

func (SDKHelmActionRuntime) Rollback(_ context.Context, configuration *action.Configuration, options HelmActionOptions) error {
	client := action.NewRollback(configuration)
	client.Version = options.Target
	client.Timeout = options.Timeout
	client.MaxHistory = options.MaxHistory
	client.DisableHooks = true
	client.Force = false
	return client.Run(options.ReleaseName)
}

func (SDKHelmActionRuntime) Uninstall(_ context.Context, configuration *action.Configuration, options HelmActionOptions) (*release.UninstallReleaseResponse, error) {
	client := action.NewUninstall(configuration)
	client.DisableHooks = true
	client.Timeout = options.Timeout
	client.KeepHistory = true
	client.IgnoreNotFound = false
	return client.Run(options.ReleaseName)
}

var _ postrender.PostRenderer = (*VerifiedPostRenderer)(nil)
var _ HelmActionRuntime = SDKHelmActionRuntime{}
