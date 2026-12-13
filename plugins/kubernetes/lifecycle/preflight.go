package lifecycle

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

var (
	ErrNonDeterministicChart = errors.New("NON_DETERMINISTIC_CHART")
	ErrHooksForbidden        = errors.New("HELM_HOOKS_FORBIDDEN")
)

type ObjectCheckResult struct {
	Identity string
	Allowed  bool
	Reason   string
}

type DryRunner interface {
	DryRun(ctx context.Context, phase string, object RenderedObject) error
}

type OwnershipChecker interface {
	Check(ctx context.Context, object RenderedObject) (ObjectCheckResult, error)
}

type BaselineReader interface {
	Hash(ctx context.Context, objects []RenderedObject) (string, error)
}

type PartitionedBaselineReader interface {
	HashPartitions(
		ctx context.Context,
		crds, regular, secrets []RenderedObject,
	) (combined, crd, regularHash, secret string, err error)
}

type ResourceMapping struct {
	Group      string
	Resource   string
	Namespaced bool
}

// ResourceResolver must be backed by target-cluster API discovery. Guessing a
// plural resource name from Kind is not safe enough for authorization.
type ResourceResolver interface {
	Resolve(ctx context.Context, apiVersion, kind string) (ResourceMapping, error)
}

type BundleSigner interface {
	Sign(payload []byte) (mac string, keyVersion string, err error)
}

type PreflightEngine struct {
	Renderer   Renderer
	Authorizer capability.DualAuthorizer
	Ownership  OwnershipChecker
	DryRunner  DryRunner
	Baseline   BaselineReader
	Signer     BundleSigner
	Resources  ResourceResolver
	Mutations  HelmMutationPlanner
}

type PreflightRequest struct {
	Action                 capability.ActionName
	Actor                  capability.ActorIdentity
	Executor               capability.ExecutorIdentity
	Scope                  capability.AuthorizationScope
	Render                 RenderCommand
	SecretRefs             []capability.CanonicalSecretRef
	SecretMaterializations []SecretMaterializationSpec
	CurrentRelease         *CurrentHelmReleaseEvidence
	// DBOnly is reserved for recovery strategies (for example detach) which
	// deliberately perform no Kubernetes mutation. It keeps deterministic
	// render/HMAC evidence while denying the request any Kubernetes authority.
	DBOnly bool
}

type PreflightResult struct {
	RendererVersion       string                        `json:"rendererVersion"`
	DisplayManifestDigest string                        `json:"displayManifestDigest"`
	ExecutionBundleMAC    string                        `json:"-"`
	MACKeyVersion         string                        `json:"-"`
	ResourceBaselineHash  string                        `json:"resourceBaselineHash"`
	CRDBaselineHash       string                        `json:"crdBaselineHash"`
	RegularBaselineHash   string                        `json:"regularBaselineHash"`
	SecretBaselineHash    string                        `json:"secretBaselineHash"`
	RiskSetHash           string                        `json:"riskSetHash"`
	Risks                 []Risk                        `json:"risks"`
	CRDCount              int                           `json:"crdCount"`
	RegularCount          int                           `json:"regularCount"`
	Accesses              []capability.KubernetesAccess `json:"permissions"`
	HelmMutationPlan      *HelmMutationPlan             `json:"-"`
}

func (engine PreflightEngine) Run(ctx context.Context, request PreflightRequest) (PreflightResult, error) {
	if ctx == nil {
		return PreflightResult{}, errors.New("preflight context is required")
	}
	if engine.Renderer == nil || engine.Ownership == nil || engine.DryRunner == nil || engine.Baseline == nil || engine.Signer == nil || engine.Resources == nil {
		return PreflightResult{}, errors.New("preflight dependencies are incomplete")
	}
	if request.DBOnly && (request.Action != capability.ActionInstallationResolveRecovery || request.CurrentRelease != nil ||
		len(request.SecretRefs) != 0 || len(request.SecretMaterializations) != 0) {
		return PreflightResult{}, errors.New("DB-only preflight is invalid for this action")
	}
	ctx = context.WithValue(ctx, preflightNamespaceContextKey{}, request.Scope.Namespace)
	ctx = withPreflightOperationContext(ctx, request.Action, request.Render.ReleaseName)
	for _, ref := range request.SecretRefs {
		if err := ref.ValidateScope(capability.SecretScope{
			TenantUID: request.Actor.TenantUID, ClusterUID: request.Scope.ClusterUID, Namespace: request.Scope.Namespace,
		}); err != nil {
			return PreflightResult{}, err
		}
	}
	first, err := engine.Renderer.Render(ctx, request.Render)
	if err != nil {
		return PreflightResult{}, err
	}
	second, err := engine.Renderer.Render(ctx, request.Render)
	if err != nil {
		return PreflightResult{}, err
	}
	if first.Digest() != second.Digest() {
		return PreflightResult{}, ErrNonDeterministicChart
	}
	if len(first.Hooks) != 0 {
		return PreflightResult{}, ErrHooksForbidden
	}
	secretScope := capability.SecretScope{
		TenantUID: request.Actor.TenantUID, ClusterUID: request.Scope.ClusterUID, Namespace: request.Scope.Namespace,
	}
	installationUID := request.Render.OwnershipAnnotations[AnnotationInstallationUID]
	ownershipEpoch, epochErr := strconv.ParseUint(request.Render.OwnershipAnnotations[AnnotationOwnershipEpoch], 10, 64)
	if epochErr != nil && len(request.SecretMaterializations) != 0 {
		return PreflightResult{}, errors.New("Secret materialization ownership epoch is invalid")
	}
	if err := ValidateSecretMaterializationSpecs(
		secretScope, installationUID, ownershipEpoch, request.SecretRefs, request.SecretMaterializations,
	); err != nil {
		return PreflightResult{}, err
	}
	displayBundle, err := CombinedDisplayBundle(first, request.SecretMaterializations)
	if err != nil {
		return PreflightResult{}, err
	}
	if request.DBOnly {
		// DB-only recovery uses the chart render only as private immutable action
		// binding input. It must not publish a chart manifest, risk, count, diff,
		// or Kubernetes mutation implication.
		displayBundle = RenderedBundle{RendererVersion: first.RendererVersion, CRDs: []RenderedObject{}, Regular: []RenderedObject{}, Hooks: []RenderedObject{}}
	}
	var mutationPlan *HelmMutationPlan
	if actionRequiresHelmMutationPlan(request.Action) {
		if engine.Mutations == nil {
			return PreflightResult{}, errors.New("verified Helm mutation planning is not configured")
		}
		current := CurrentHelmReleaseEvidence{}
		if request.CurrentRelease != nil {
			current = *request.CurrentRelease
		} else if actionRequiresCurrentHelmRelease(request.Action) {
			return PreflightResult{}, errors.New("current immutable Helm release evidence is required")
		}
		planned, planErr := engine.Mutations.PlanHelmMutation(ctx, HelmMutationPlanRequest{
			Action: request.Action, Namespace: request.Scope.Namespace, ReleaseName: request.Render.ReleaseName,
			InstallationUID: installationUID, OwnershipEpoch: ownershipEpoch, Current: current,
			Target: first, TargetDisplay: displayBundle,
		})
		if planErr != nil {
			return PreflightResult{}, fmt.Errorf("verify current Helm release and removal plan: %w", planErr)
		}
		mutationPlan = &planned
	} else if request.CurrentRelease != nil {
		return PreflightResult{}, errors.New("unexpected current immutable Helm release evidence")
	}
	authorizationObjects := displayBundle.Objects()
	accesses := []capability.KubernetesAccess{}
	if !request.DBOnly {
		accesses, err = requiredAccesses(ctx, engine.Resources, request.Action, request.Scope.Namespace, authorizationObjects)
		if err != nil {
			return PreflightResult{}, err
		}
	}
	if mutationPlan != nil {
		accesses, err = appendHelmMutationPlanAccesses(accesses, *mutationPlan)
		if err != nil {
			return PreflightResult{}, err
		}
	}
	if err := engine.Authorizer.Authorize(ctx, request.Actor, request.Executor, request.Action, request.Scope, accesses); err != nil {
		return PreflightResult{}, err
	}
	risks := preflightRiskSet(first, mutationPlan, request.DBOnly)
	for _, risk := range risks {
		if risk.RequiresApproval {
			if engine.Authorizer.Product == nil {
				return PreflightResult{}, errors.New("risk approval authorizer is not configured")
			}
			if err := engine.Authorizer.Product.Authorize(ctx, request.Actor, capability.PermissionClusterScopedRiskApprove, request.Scope); err != nil {
				return PreflightResult{}, fmt.Errorf("CLUSTER_SCOPED_RISK_APPROVAL_REQUIRED: %w", err)
			}
			break
		}
	}
	if !request.DBOnly {
		for _, object := range first.Objects() {
			check, checkErr := engine.Ownership.Check(ctx, object)
			if checkErr != nil {
				return PreflightResult{}, fmt.Errorf("ownership check %s: %w", object.Identity(), checkErr)
			}
			if !check.Allowed {
				return PreflightResult{}, fmt.Errorf("OWNERSHIP_CONFLICT: %s: %s", check.Identity, check.Reason)
			}
		}
	}
	secretTargets := SecretMaterializationTargetObjects(request.SecretMaterializations)
	var baselineHash, crdBaselineHash, regularBaselineHash, secretBaselineHash string
	if request.DBOnly {
		baselineHash, err = engine.Baseline.Hash(ctx, nil)
		crdBaselineHash, regularBaselineHash, secretBaselineHash = baselineHash, baselineHash, baselineHash
	} else if partitioned, ok := engine.Baseline.(PartitionedBaselineReader); ok {
		baselineHash, crdBaselineHash, regularBaselineHash, secretBaselineHash, err = partitioned.HashPartitions(
			ctx, first.CRDs, first.Regular, secretTargets,
		)
	} else {
		baselineHash, err = engine.Baseline.Hash(ctx, displayBundle.Objects())
		if err == nil {
			crdBaselineHash, err = engine.Baseline.Hash(ctx, first.CRDs)
		}
		if err == nil {
			regularBaselineHash, err = engine.Baseline.Hash(ctx, first.Regular)
		}
		if err == nil {
			secretBaselineHash, err = engine.Baseline.Hash(ctx, secretTargets)
		}
	}
	if err != nil {
		return PreflightResult{}, fmt.Errorf("read resource baseline: %w", err)
	}
	if !request.DBOnly {
		for _, object := range first.CRDs {
			if err := engine.DryRunner.DryRun(ctx, "crd", object); err != nil {
				return PreflightResult{}, fmt.Errorf("CRD_DRY_RUN_FAILED: %s: %w", object.Identity(), err)
			}
		}
		for _, object := range first.Regular {
			if err := engine.DryRunner.DryRun(ctx, "regular", object); err != nil {
				return PreflightResult{}, fmt.Errorf("SERVER_DRY_RUN_FAILED: %s: %w", object.Identity(), err)
			}
		}
	}
	riskHash := RiskSetHash(risks)
	executionPayload, err := executionBundlePayload(first, request.SecretRefs, baselineHash, riskHash, mutationPlan)
	if err != nil {
		return PreflightResult{}, err
	}
	mac, keyVersion, err := engine.Signer.Sign(executionPayload)
	if err != nil {
		return PreflightResult{}, fmt.Errorf("sign execution bundle: %w", err)
	}
	return PreflightResult{
		RendererVersion: first.RendererVersion, DisplayManifestDigest: displayBundle.Digest(),
		ExecutionBundleMAC: mac, MACKeyVersion: keyVersion, ResourceBaselineHash: baselineHash,
		CRDBaselineHash: crdBaselineHash, RegularBaselineHash: regularBaselineHash, SecretBaselineHash: secretBaselineHash,
		RiskSetHash: riskHash, Risks: risks, CRDCount: len(displayBundle.CRDs), RegularCount: len(displayBundle.Regular),
		Accesses: accesses, HelmMutationPlan: mutationPlan,
	}, nil
}

func preflightRiskSet(bundle RenderedBundle, mutationPlan *HelmMutationPlan, dbOnly bool) []Risk {
	if dbOnly {
		return []Risk{}
	}
	risks := ScanRisks(bundle)
	if mutationPlan == nil {
		return risks
	}
	risks = append(risks, helmMutationPlanRisks(*mutationPlan)...)
	sort.Slice(risks, func(left, right int) bool {
		if risks[left].Code != risks[right].Code {
			return risks[left].Code < risks[right].Code
		}
		return risks[left].ResourceIdentity < risks[right].ResourceIdentity
	})
	return risks
}

func actionRequiresCurrentHelmRelease(action capability.ActionName) bool {
	switch action {
	case capability.ActionInstallationUpgrade, capability.ActionInstallationRollback,
		capability.ActionInstallationReconcile, capability.ActionInstallationUninstall,
		capability.ActionInstallationMigrate:
		return true
	default:
		return false
	}
}

func actionRequiresHelmMutationPlan(action capability.ActionName) bool {
	return action == capability.ActionInstallationInstall || actionRequiresCurrentHelmRelease(action)
}

func appendHelmMutationPlanAccesses(
	accesses []capability.KubernetesAccess,
	plan HelmMutationPlan,
) ([]capability.KubernetesAccess, error) {
	if err := ValidateHelmMutationPlan(plan); err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(accesses)+len(plan.Entries))
	result := make([]capability.KubernetesAccess, 0, len(accesses)+len(plan.Entries))
	appendOne := func(access capability.KubernetesAccess) {
		key := strings.Join([]string{access.Group, access.Resource, access.Verb, access.Namespace, access.Name}, "\x00")
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		result = append(result, access)
	}
	for _, access := range accesses {
		appendOne(access)
	}
	for _, entry := range plan.Entries {
		if entry.Disposition != HelmMutationDispositionDelete {
			continue
		}
		appendOne(capability.KubernetesAccess{
			Group: entry.Group, Resource: entry.Resource, Verb: "delete", Namespace: entry.Namespace, Name: entry.Name,
		})
	}
	return result, nil
}

func helmMutationPlanRisks(plan HelmMutationPlan) []Risk {
	risks := make([]Risk, 0, len(plan.Entries))
	for _, entry := range plan.Entries {
		if entry.Disposition != HelmMutationDispositionDelete {
			continue
		}
		risks = append(risks, Risk{
			Code: "RESOURCE_DELETE", Severity: "High", ResourceIdentity: entry.Identity(),
			Message: "现有资源将由 Helm 生命周期删除", RequiresApproval: true,
		})
	}
	return risks
}

func requiredAccesses(ctx context.Context, resolver ResourceResolver, action capability.ActionName, defaultNamespace string, objects []RenderedObject) ([]capability.KubernetesAccess, error) {
	seen := map[string]struct{}{}
	result := []capability.KubernetesAccess{}
	appendAccess := func(access capability.KubernetesAccess) {
		key := strings.Join([]string{access.Group, access.Resource, access.Verb, access.Namespace, access.Name}, "\x00")
		if _, duplicate := seen[key]; duplicate {
			return
		}
		seen[key] = struct{}{}
		result = append(result, access)
	}
	for _, object := range objects {
		mapping, err := resolver.Resolve(ctx, object.APIVersion, object.Kind)
		if err != nil {
			return nil, fmt.Errorf("resolve Kubernetes resource %s: %w", object.Identity(), err)
		}
		namespace := object.Namespace
		if namespace == "" && mapping.Namespaced {
			namespace = defaultNamespace
		} else if !mapping.Namespaced {
			namespace = ""
		}
		verbs := []string{"get", "create", "patch"}
		if action == capability.ActionInstallationUninstall {
			// Deletion authority is granted only by the signed current-minus-empty
			// plan. Retained PVC/CRD/Namespace/shared RBAC/Secret entries therefore
			// receive no delete permission.
			verbs = []string{"get"}
		} else if serverPrivateSecretMetadataTarget(object) {
			// The Secret materialization phase uses Kubernetes POST/PUT with
			// resourceVersion CAS. A patch grant is not an update grant and must
			// never be accepted as a substitute.
			verbs = []string{"get", "create", "update"}
		}
		for _, verb := range verbs {
			access := capability.KubernetesAccess{Group: mapping.Group, Resource: mapping.Resource, Verb: verb, Namespace: namespace, Name: object.Name}
			appendAccess(access)
		}
	}
	// Helm's Kubernetes Secret storage is part of every managed lifecycle
	// action even when the chart itself contains no Secret. Helm lists release
	// history and creates/updates revision records using namespace-scoped names
	// which Kubernetes RBAC cannot safely express as resourceName patterns.
	storageVerbs := requiredHelmReleaseStorageVerbs(action)
	for _, verb := range storageVerbs {
		appendAccess(capability.KubernetesAccess{Resource: "secrets", Verb: verb, Namespace: defaultNamespace})
	}
	return result, nil
}

func requiredHelmReleaseStorageVerbs(action capability.ActionName) []string {
	switch action {
	case capability.ActionInstallationInstall:
		return []string{"get", "list", "update", "create"}
	case capability.ActionInstallationUpgrade, capability.ActionInstallationRollback,
		capability.ActionInstallationReconcile, capability.ActionInstallationMigrate:
		// MaxHistory is intentionally zero (unlimited): no unplanned historical
		// release Secret deletion authority is granted.
		return []string{"get", "list", "update", "create"}
	case capability.ActionInstallationUninstall:
		return []string{"get", "list", "update"}
	default:
		return nil
	}
}

func executionBundlePayload(bundle RenderedBundle, refs []capability.CanonicalSecretRef, baselineHash, riskHash string, mutationPlan *HelmMutationPlan) ([]byte, error) {
	canonicalRefs := make([]string, len(refs))
	for index, ref := range refs {
		canonicalRefs[index] = ref.String()
		if canonicalRefs[index] == "" {
			return nil, errors.New("execution bundle contains invalid SecretRef")
		}
	}
	payload := struct {
		RendererVersion      string   `json:"rendererVersion"`
		ManifestDigest       string   `json:"manifestDigest"`
		BaselineHash         string   `json:"baselineHash"`
		RiskHash             string   `json:"riskHash"`
		SecretRefs           []string `json:"secretRefs"`
		HelmMutationPlanHash string   `json:"helmMutationPlanHash,omitempty"`
	}{RendererVersion: bundle.RendererVersion, ManifestDigest: bundle.Digest(), BaselineHash: baselineHash, RiskHash: riskHash, SecretRefs: canonicalRefs}
	if mutationPlan != nil {
		if err := ValidateHelmMutationPlan(*mutationPlan); err != nil {
			return nil, err
		}
		payload.HelmMutationPlanHash = mutationPlan.PlanHash
	}
	return json.Marshal(payload)
}

type HMACBundleSigner struct {
	KeyVersion string
	Key        []byte
}

func (signer HMACBundleSigner) Sign(payload []byte) (string, string, error) {
	if signer.KeyVersion == "" || len(signer.Key) < 32 {
		return "", "", errors.New("bundle HMAC key is not configured")
	}
	mac := hmac.New(sha256.New, signer.Key)
	_, _ = mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil)), signer.KeyVersion, nil
}

func VerifyBundleMAC(payload []byte, expected string, key []byte) bool {
	decoded, err := hex.DecodeString(expected)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(payload)
	return hmac.Equal(decoded, mac.Sum(nil))
}
