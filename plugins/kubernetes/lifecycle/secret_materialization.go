// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

const (
	secretMaterializationApprovalPurpose                = "capability-secret-materialization"
	secretMaterializationFieldManager                   = "opshub-capability-secret-materializer"
	maximumResolvedSecretBytes                          = 1 << 20
	PhaseBeforeSecretMaterialization     ExecutionPhase = "beforeSecretMaterialization"
)

// HMACPurposeSecretMaterializationApproval is resolved only by the isolated
// execution key family. Secret material is never part of this MAC identifier.
const HMACPurposeSecretMaterializationApproval = secretMaterializationApprovalPurpose

// SecretMaterial owns a defensive in-memory copy. Callers must Destroy it as
// soon as the target request has been serialized. It has no JSON fields and
// must never be placed in generic command, DTO, event or logging structures.
type SecretMaterial struct {
	values    map[string][]byte
	destroyed bool
}

func NewSecretMaterial(values map[string][]byte) (*SecretMaterial, error) {
	if len(values) == 0 {
		return nil, errors.New("resolved secret material is empty")
	}
	copyOfValues := make(map[string][]byte, len(values))
	total := 0
	for key, value := range values {
		if len(validation.IsConfigMapKey(key)) != 0 || len(value) == 0 {
			zeroSecretData(copyOfValues)
			return nil, errors.New("resolved secret material is invalid")
		}
		total += len(key) + len(value)
		if total > maximumResolvedSecretBytes {
			zeroSecretData(copyOfValues)
			return nil, errors.New("resolved secret material exceeds the size limit")
		}
		copyOfValues[key] = append([]byte(nil), value...)
	}
	return &SecretMaterial{values: copyOfValues}, nil
}

func (material *SecretMaterial) copyRequired(required []string) (map[string][]byte, error) {
	if material == nil || material.destroyed || len(material.values) == 0 {
		return nil, errors.New("resolved secret material is unavailable")
	}
	result := make(map[string][]byte, len(required))
	for _, key := range required {
		value, found := material.values[key]
		if !found || len(value) == 0 {
			zeroSecretData(result)
			return nil, errors.New("resolved secret material lacks a required key")
		}
		result[key] = append([]byte(nil), value...)
	}
	return result, nil
}

func (material *SecretMaterial) Destroy() {
	if material == nil || material.destroyed {
		return
	}
	zeroSecretData(material.values)
	material.values = nil
	material.destroyed = true
}

// OpsHubSecretMaterialProvider resolves exactly one immutable platform secret
// version. It must not return mutable "latest" aliases or include material in
// an error. Kubernetes Secret refs are resolved by the sealed target client.
type OpsHubSecretMaterialProvider interface {
	ResolveOpsHubSecretVersion(
		ctx context.Context,
		executor capability.ExecutorIdentity,
		ref capability.CanonicalSecretRef,
		requiredKeys []string,
	) (resolvedRef capability.CanonicalSecretRef, material *SecretMaterial, err error)
}

// OpsHubSecretVersionMetadataVerifier proves that an immutable OpsHub version
// still resolves without returning its material to the generic Worker guard.
// Isolated runtime composition requires providers to implement both interfaces.
type OpsHubSecretVersionMetadataVerifier interface {
	VerifyOpsHubSecretVersion(
		ctx context.Context,
		executor capability.ExecutorIdentity,
		ref capability.CanonicalSecretRef,
	) (capability.CanonicalSecretRef, error)
}

type SecretMaterializationSpec struct {
	BindingKey      string
	InstallationUID string
	Reference       capability.CanonicalSecretRef
	RequiredKeys    []string
	Target          RenderedObject
}

// SecretMaterializationApproval exposes only a redacted display digest and
// target identities. Its full, material-bearing MAC is server-only.
type SecretMaterializationApproval struct {
	SchemaVersion    string   `json:"schemaVersion"`
	ClusterUID       string   `json:"clusterUid"`
	DisplayDigest    string   `json:"displayDigest"`
	ObjectIdentities []string `json:"objectIdentities"`
	MACKeyVersion    string   `json:"-"`
	ExecutionMAC     string   `json:"-"`
}

type SecretMaterializationResult struct {
	DisplayDigest string
	Applied       int
}

// ApprovedSecretMutator is operation-scoped. It carries no material: the
// bound materializer re-resolves fixed versions, verifies the private approval
// MAC and destroys every in-memory copy before this call returns.
type ApprovedSecretMutator struct {
	Phase    *IsolatedKindSecretMaterializer
	Guard    ExecutionGuard
	Check    ExecutionCheck
	Scope    capability.SecretScope
	Executor capability.ExecutorIdentity
	Specs    []SecretMaterializationSpec
	Approval SecretMaterializationApproval
}

func (mutator ApprovedSecretMutator) Apply(ctx context.Context) error {
	if mutator.Phase == nil || mutator.Guard == nil {
		return errIsolatedPhaseNotEnabled
	}
	_, err := mutator.Phase.MaterializeApproved(
		ctx, mutator.Guard, mutator.Check, mutator.Scope, mutator.Executor, mutator.Specs, mutator.Approval,
	)
	return err
}

type secretMaterializationClient interface {
	GetSecret(context.Context, string, string) (*corev1.Secret, error)
	DryRunCreateSecret(context.Context, *corev1.Secret) error
	DryRunUpdateSecret(context.Context, *corev1.Secret) error
	CreateSecret(context.Context, *corev1.Secret) error
	UpdateSecret(context.Context, *corev1.Secret) error
}

type secretTargetMutation uint8

const (
	secretTargetCreate secretTargetMutation = iota + 1
	secretTargetUpdate
)

// IsolatedKindSecretMaterializer is unavailable unless explicitly constructed
// with a concrete signed kind target gate, a versioned provider and a keyed
// approval authenticator.
type IsolatedKindSecretMaterializer struct {
	target             sealedPhaseTarget
	client             secretMaterializationClient
	provider           OpsHubSecretMaterialProvider
	authenticator      PhaseApprovalAuthenticator
	clusterUID         string
	credentialIdentity string
	credentialVersion  string
}

func (materializer *IsolatedKindSecretMaterializer) VerifyIsolatedKindTargetBinding(target *operation.IsolatedKindTargetGate) error {
	if materializer == nil || target == nil {
		return operation.ErrIsolatedKindTargetNotTrusted
	}
	bound, ok := materializer.target.(isolatedKindPhaseTarget)
	if !ok || bound.gate != target {
		return operation.ErrIsolatedKindTargetNotTrusted
	}
	return nil
}

// VerifySecretReferences re-resolves metadata only. OpsHub providers must
// expose a metadata verifier; Kubernetes references compare the exact live
// resourceVersion and immediately zero any defensive Secret data copy.
func (materializer *IsolatedKindSecretMaterializer) VerifySecretReferences(
	ctx context.Context,
	refs []capability.CanonicalSecretRef,
	scope capability.SecretScope,
	executor capability.ExecutorIdentity,
) error {
	if err := materializer.verifyTarget(ctx, executor); err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		canonical, err := canonicalMaterializationReference(ref, scope)
		if err != nil {
			return errors.New("fixed SecretRef metadata is invalid")
		}
		if _, duplicate := seen[canonical]; duplicate {
			return errors.New("fixed SecretRef metadata contains duplicates")
		}
		seen[canonical] = struct{}{}
		switch ref.Provider {
		case capability.SecretProviderOpsHub:
			verifier, ok := materializer.provider.(OpsHubSecretVersionMetadataVerifier)
			if !ok {
				return errors.New("OpsHub Secret version metadata verifier is unavailable")
			}
			resolved, verifyErr := verifier.VerifyOpsHubSecretVersion(ctx, executor, ref)
			if verifyErr != nil || resolved != ref {
				return errors.New("fixed OpsHub Secret version metadata changed")
			}
		case capability.SecretProviderKubernetes:
			secret, getErr := materializer.client.GetSecret(ctx, ref.Namespace, ref.Name)
			if secret != nil {
				destroyCoreSecretMaterial(secret)
			}
			if getErr != nil || secret == nil || secret.Namespace != ref.Namespace || secret.Name != ref.Name ||
				secret.ResourceVersion != ref.ResourceVersion {
				return errors.New("fixed Kubernetes Secret resourceVersion changed")
			}
		default:
			return errors.New("unsupported fixed SecretRef provider")
		}
	}
	return nil
}

func NewIsolatedKindSecretMaterializer(
	ctx context.Context,
	target *operation.IsolatedKindTargetGate,
	clusterUID, credentialIdentity, credentialVersion string,
	provider OpsHubSecretMaterialProvider,
	authenticator PhaseApprovalAuthenticator,
) (*IsolatedKindSecretMaterializer, error) {
	if provider == nil || authenticator == nil {
		return nil, errIsolatedPhaseNotEnabled
	}
	sealedTarget, configuration, err := resolveIsolatedKindPhaseTarget(
		ctx, target, clusterUID, credentialIdentity, credentialVersion,
	)
	if err != nil {
		return nil, err
	}
	configuration, err = guardIsolatedPhaseRESTConfig(
		configuration, sealedTarget, clusterUID, credentialIdentity, credentialVersion,
	)
	if err != nil {
		return nil, err
	}
	client, err := kubernetes.NewForConfig(configuration)
	if err != nil {
		return nil, errors.New("isolated Secret materialization client is unavailable")
	}
	return newIsolatedKindSecretMaterializer(
		sealedTarget, kubernetesSecretMaterializationClient{client: client}, provider, authenticator,
		clusterUID, credentialIdentity, credentialVersion,
	)
}

func newIsolatedKindSecretMaterializer(
	target sealedPhaseTarget,
	client secretMaterializationClient,
	provider OpsHubSecretMaterialProvider,
	authenticator PhaseApprovalAuthenticator,
	clusterUID, credentialIdentity, credentialVersion string,
) (*IsolatedKindSecretMaterializer, error) {
	if target == nil || client == nil || provider == nil || authenticator == nil || strings.TrimSpace(clusterUID) == "" ||
		strings.TrimSpace(credentialIdentity) == "" || strings.TrimSpace(credentialVersion) == "" {
		return nil, errIsolatedPhaseNotEnabled
	}
	return &IsolatedKindSecretMaterializer{
		target: target, client: client, provider: provider, authenticator: authenticator,
		clusterUID: clusterUID, credentialIdentity: credentialIdentity, credentialVersion: credentialVersion,
	}, nil
}

// Preflight resolves only the fixed versions in memory, dry-runs the exact
// approved Secret objects, signs the full bundle, then destroys every copy.
func (materializer *IsolatedKindSecretMaterializer) Preflight(
	ctx context.Context,
	scope capability.SecretScope,
	executor capability.ExecutorIdentity,
	specs []SecretMaterializationSpec,
) (SecretMaterializationApproval, error) {
	if err := materializer.verifyTarget(ctx, executor); err != nil {
		return SecretMaterializationApproval{}, err
	}
	prepared, displayPayload, err := materializer.prepare(ctx, scope, executor, specs)
	if err != nil {
		return SecretMaterializationApproval{}, err
	}
	defer destroyPreparedSecrets(prepared)
	defer zeroBytes(displayPayload)
	for _, item := range prepared {
		mutation, err := materializer.bindTargetMutation(ctx, item.secret)
		if err != nil {
			return SecretMaterializationApproval{}, err
		}
		dryRunTarget := helmMutationTransportTarget{
			version: "v1", resource: "secrets", namespace: item.secret.Namespace, name: item.secret.Name,
			kind: "Secret", phase: helmMutationTargetPhaseSecret,
			uid: string(item.secret.UID), resourceVersion: item.secret.ResourceVersion,
		}
		dryRunVerb := "create"
		if mutation == secretTargetUpdate {
			dryRunVerb = "update"
		}
		dryRunCtx := withIsolatedPhaseDryRun(ctx, dryRunTarget, dryRunVerb)
		switch mutation {
		case secretTargetCreate:
			err = materializer.client.DryRunCreateSecret(dryRunCtx, item.secret)
		case secretTargetUpdate:
			err = materializer.client.DryRunUpdateSecret(dryRunCtx, item.secret)
		default:
			err = errIsolatedPhaseNotEnabled
		}
		if err != nil {
			return SecretMaterializationApproval{}, errors.New("SECRET_MATERIALIZATION_DRY_RUN_FAILED")
		}
	}
	fullPayload, err := secretMaterializationExecutionPayload(materializer.clusterUID, prepared)
	if err != nil {
		return SecretMaterializationApproval{}, err
	}
	defer zeroBytes(fullPayload)
	mac, keyVersion, err := materializer.authenticator.SignPhaseApproval(
		ctx, secretMaterializationApprovalPurpose, fullPayload,
	)
	if err != nil {
		return SecretMaterializationApproval{}, errors.New("Secret materialization approval failed")
	}
	displayHash := sha256.Sum256(displayPayload)
	identities := preparedSecretIdentities(prepared)
	return SecretMaterializationApproval{
		SchemaVersion: isolatedPhaseApprovalSchema, ClusterUID: materializer.clusterUID,
		DisplayDigest: hex.EncodeToString(displayHash[:]), ObjectIdentities: identities,
		MACKeyVersion: keyVersion, ExecutionMAC: mac,
	}, nil
}

// MaterializeApproved re-resolves the same versions, verifies the full keyed
// approval and guard, then applies only the approved Secret objects. Material
// is destroyed on every success and error path.
func (materializer *IsolatedKindSecretMaterializer) MaterializeApproved(
	ctx context.Context,
	guard ExecutionGuard,
	check ExecutionCheck,
	scope capability.SecretScope,
	executor capability.ExecutorIdentity,
	specs []SecretMaterializationSpec,
	approval SecretMaterializationApproval,
) (SecretMaterializationResult, error) {
	if guard == nil {
		return SecretMaterializationResult{}, errIsolatedPhaseNotEnabled
	}
	if check.Phase != PhaseBeforeSecretResourceMutation || check.ClusterUID != materializer.clusterUID ||
		check.ExecutorCredentialVersion != materializer.credentialVersion || check.ApprovedManifestDigest == "" {
		return SecretMaterializationResult{}, errors.New("Secret materialization execution check is invalid")
	}
	if err := materializer.verifyTarget(ctx, executor); err != nil {
		return SecretMaterializationResult{}, err
	}
	prepared, displayPayload, err := materializer.prepare(ctx, scope, executor, specs)
	if err != nil {
		return SecretMaterializationResult{}, err
	}
	defer destroyPreparedSecrets(prepared)
	defer zeroBytes(displayPayload)
	displayHash := sha256.Sum256(displayPayload)
	displayDigest := hex.EncodeToString(displayHash[:])
	identities := preparedSecretIdentities(prepared)
	if approval.SchemaVersion != isolatedPhaseApprovalSchema || approval.ClusterUID != materializer.clusterUID ||
		approval.DisplayDigest != displayDigest || !equalStringSlices(approval.ObjectIdentities, identities) {
		return SecretMaterializationResult{}, errors.New("SECRET_MATERIALIZATION_APPROVAL_MISMATCH")
	}
	fullPayload, err := secretMaterializationExecutionPayload(materializer.clusterUID, prepared)
	if err != nil {
		return SecretMaterializationResult{}, err
	}
	defer zeroBytes(fullPayload)
	if err := materializer.authenticator.VerifyPhaseApproval(
		ctx, secretMaterializationApprovalPurpose, approval.MACKeyVersion, fullPayload, approval.ExecutionMAC,
	); err != nil {
		return SecretMaterializationResult{}, errors.New("SECRET_MATERIALIZATION_APPROVAL_INVALID")
	}
	result := SecretMaterializationResult{DisplayDigest: displayDigest}
	for _, item := range prepared {
		if err := guard.Check(ctx, check); err != nil {
			if result.Applied > 0 {
				return result, uncertainSecretMaterializationError(err)
			}
			return result, fmt.Errorf("execution guard rejected Secret materialization: %w", err)
		}
		if err := materializer.verifyTarget(ctx, executor); err != nil {
			if result.Applied > 0 {
				return result, uncertainSecretMaterializationError(err)
			}
			return result, err
		}
		mutation, err := materializer.bindTargetMutation(ctx, item.secret)
		if err != nil {
			if result.Applied > 0 {
				return result, uncertainSecretMaterializationError(err)
			}
			return result, err
		}
		if policy, _ := ctx.Value(helmMutationTransportPolicyContextKey{}).(*helmMutationTransportPolicy); policy != nil {
			wireBody, marshalErr := json.Marshal(item.secret)
			if marshalErr != nil {
				return result, errors.New("SECRET_MATERIALIZATION_APPROVAL_INVALID")
			}
			bindErr := policy.bindApprovedSecretMaterialization(item.secret.Namespace, item.secret.Name, wireBody)
			zeroBytes(wireBody)
			if bindErr != nil {
				return result, errors.New("SECRET_MATERIALIZATION_APPROVAL_INVALID")
			}
		}
		executionCtx := withIsolatedPhaseExecution(ctx, guard, check)
		switch mutation {
		case secretTargetCreate:
			err = materializer.client.CreateSecret(executionCtx, item.secret)
		case secretTargetUpdate:
			err = materializer.client.UpdateSecret(executionCtx, item.secret)
		default:
			err = errIsolatedPhaseNotEnabled
		}
		if err != nil {
			return result, uncertainSecretMaterializationError(err)
		}
		result.Applied++
	}
	return result, nil
}

// bindTargetMutation selects a create-only or UID/resourceVersion-fenced update
// immediately before each dry-run or live request. A target observed as absent
// is never converted to apply/patch: Create is the CAS primitive and an
// AlreadyExists response proves that another actor won the race. An existing
// target is writable only when the installation and ownership epoch still
// match, and Update carries both its UID and resourceVersion so delete/recreate
// and concurrent-update races fail closed at the API server.
func (materializer *IsolatedKindSecretMaterializer) bindTargetMutation(
	ctx context.Context,
	target *corev1.Secret,
) (secretTargetMutation, error) {
	if materializer == nil || target == nil {
		return 0, errIsolatedPhaseNotEnabled
	}
	target.UID = ""
	target.ResourceVersion = ""
	existing, err := materializer.client.GetSecret(ctx, target.Namespace, target.Name)
	if apierrors.IsNotFound(err) || (err == nil && existing == nil) {
		return secretTargetCreate, nil
	}
	if existing != nil {
		defer destroyCoreSecretMaterial(existing)
	}
	if err != nil || existing == nil || existing.Name != target.Name || existing.Namespace != target.Namespace ||
		existing.UID == "" || existing.ResourceVersion == "" {
		return 0, errors.New("materialized Secret ownership could not be reverified")
	}
	if existing.Annotations[AnnotationInstallationUID] != target.Annotations[AnnotationInstallationUID] ||
		existing.Annotations[AnnotationOwnershipEpoch] != target.Annotations[AnnotationOwnershipEpoch] {
		return 0, errors.New("materialized Secret is not owned by the expected installation epoch")
	}
	target.UID = existing.UID
	target.ResourceVersion = existing.ResourceVersion
	return secretTargetUpdate, nil
}

func (materializer *IsolatedKindSecretMaterializer) verifyTarget(
	ctx context.Context,
	executor capability.ExecutorIdentity,
) error {
	if materializer == nil || materializer.target == nil || materializer.client == nil ||
		materializer.provider == nil || materializer.authenticator == nil || ctx == nil {
		return errIsolatedPhaseNotEnabled
	}
	if executor.Ref != materializer.credentialIdentity || executor.CredentialVersion != materializer.credentialVersion {
		return operation.ErrIsolatedKindTargetNotTrusted
	}
	return materializer.target.Verify(ctx, materializer.clusterUID, executor.Ref, executor.CredentialVersion)
}

type preparedSecretMaterialization struct {
	bindingKey string
	reference  string
	required   []string
	canonical  []byte
	secret     *corev1.Secret
}

func (materializer *IsolatedKindSecretMaterializer) prepare(
	ctx context.Context,
	scope capability.SecretScope,
	executor capability.ExecutorIdentity,
	specs []SecretMaterializationSpec,
) ([]preparedSecretMaterialization, []byte, error) {
	if scope.ClusterUID != materializer.clusterUID || strings.TrimSpace(scope.TenantUID) == "" ||
		strings.TrimSpace(scope.Namespace) == "" || len(specs) == 0 {
		return nil, nil, errors.New("Secret materialization scope is invalid")
	}
	normalized := append([]SecretMaterializationSpec(nil), specs...)
	sort.Slice(normalized, func(left, right int) bool {
		if normalized[left].BindingKey == normalized[right].BindingKey {
			return normalized[left].Target.Identity() < normalized[right].Target.Identity()
		}
		return normalized[left].BindingKey < normalized[right].BindingKey
	})
	prepared := make([]preparedSecretMaterialization, 0, len(normalized))
	for index, spec := range normalized {
		if index > 0 && normalized[index-1].BindingKey == spec.BindingKey {
			destroyPreparedSecrets(prepared)
			return nil, nil, errors.New("Secret materialization contains duplicate binding key")
		}
		required, err := canonicalRequiredSecretKeys(spec.RequiredKeys)
		if err != nil {
			destroyPreparedSecrets(prepared)
			return nil, nil, err
		}
		reference, err := canonicalMaterializationReference(spec.Reference, scope)
		if err != nil {
			destroyPreparedSecrets(prepared)
			return nil, nil, err
		}
		target, canonical, err := canonicalMaterializedSecretTarget(
			spec, materializer.clusterUID, scope.Namespace,
		)
		if err != nil {
			destroyPreparedSecrets(prepared)
			return nil, nil, err
		}
		material, err := materializer.resolve(ctx, scope, executor, spec.Reference, required)
		if err != nil {
			destroyPreparedSecrets(prepared)
			return nil, nil, errors.New("fixed SecretRef version could not be resolved")
		}
		data, copyErr := material.copyRequired(required)
		material.Destroy()
		if copyErr != nil {
			destroyPreparedSecrets(prepared)
			return nil, nil, errors.New("fixed SecretRef lacks required keys")
		}
		target.Data = data
		prepared = append(prepared, preparedSecretMaterialization{
			bindingKey: spec.BindingKey, reference: reference, required: required,
			canonical: canonical, secret: target,
		})
	}
	displayPayload, err := secretMaterializationDisplayPayload(materializer.clusterUID, prepared)
	if err != nil {
		destroyPreparedSecrets(prepared)
		return nil, nil, err
	}
	return prepared, displayPayload, nil
}

func (materializer *IsolatedKindSecretMaterializer) resolve(
	ctx context.Context,
	scope capability.SecretScope,
	executor capability.ExecutorIdentity,
	ref capability.CanonicalSecretRef,
	required []string,
) (*SecretMaterial, error) {
	switch ref.Provider {
	case capability.SecretProviderOpsHub:
		resolved, material, err := materializer.provider.ResolveOpsHubSecretVersion(ctx, executor, ref, required)
		if err != nil || material == nil || resolved.String() != ref.String() {
			if material != nil {
				material.Destroy()
			}
			return nil, errors.New("opshub secret version is unavailable")
		}
		return material, nil
	case capability.SecretProviderKubernetes:
		if ref.ClusterUID != scope.ClusterUID || ref.Namespace != scope.Namespace || ref.ResourceVersion == "" {
			return nil, errors.New("kubernetes SecretRef is outside the target scope")
		}
		secret, err := materializer.client.GetSecret(ctx, ref.Namespace, ref.Name)
		if secret != nil {
			defer destroyCoreSecretMaterial(secret)
		}
		if err != nil || secret == nil || secret.ResourceVersion != ref.ResourceVersion || secret.Namespace != ref.Namespace || secret.Name != ref.Name {
			return nil, errors.New("kubernetes SecretRef resourceVersion changed")
		}
		material, err := NewSecretMaterial(secret.Data)
		return material, err
	default:
		return nil, errors.New("unsupported SecretRef provider")
	}
}

func canonicalMaterializationReference(ref capability.CanonicalSecretRef, scope capability.SecretScope) (string, error) {
	canonical := ref.String()
	parsed, err := capability.ParseSecretRef(canonical)
	if err != nil || parsed != ref || canonical == "" {
		return "", errors.New("SecretRef is not canonical or version-fixed")
	}
	if err := ref.ValidateScope(scope); err != nil {
		return "", errors.New("SecretRef is outside the authorized scope")
	}
	return canonical, nil
}

func canonicalRequiredSecretKeys(values []string) ([]string, error) {
	if len(values) == 0 || len(values) > 64 {
		return nil, errors.New("Secret materialization required keys are invalid")
	}
	result := append([]string(nil), values...)
	sort.Strings(result)
	for index, value := range result {
		if len(validation.IsConfigMapKey(value)) != 0 || (index > 0 && result[index-1] == value) {
			return nil, errors.New("Secret materialization required keys are invalid")
		}
	}
	return result, nil
}

func canonicalMaterializedSecretTarget(
	spec SecretMaterializationSpec,
	clusterUID, namespace string,
) (*corev1.Secret, []byte, error) {
	if strings.TrimSpace(spec.BindingKey) == "" || strings.TrimSpace(spec.InstallationUID) == "" ||
		spec.Target.APIVersion != "v1" || spec.Target.Kind != "Secret" || spec.Target.CRD || spec.Target.Hook ||
		spec.Target.Object == nil || spec.Target.Namespace != namespace {
		return nil, nil, errors.New("Secret materialization target is invalid")
	}
	expectedName := MaterializedSecretName(clusterUID, namespace, spec.InstallationUID, spec.BindingKey)
	if spec.Target.Name != expectedName {
		return nil, nil, errors.New("Secret materialization target name is not deterministic")
	}
	object := deepCopyJSONMap(spec.Target.Object)
	if _, found := object["data"]; found {
		return nil, nil, errors.New("Secret materialization target contains inline data")
	}
	if _, found := object["stringData"]; found {
		return nil, nil, errors.New("Secret materialization target contains inline stringData")
	}
	for key := range object {
		switch key {
		case "apiVersion", "kind", "metadata", "type", "immutable":
		default:
			return nil, nil, errors.New("Secret materialization target contains an unsupported field")
		}
	}
	resource := &unstructured.Unstructured{Object: object}
	if resource.GetAPIVersion() != "v1" || resource.GetKind() != "Secret" || resource.GetName() != expectedName ||
		resource.GetNamespace() != namespace || resource.GetAnnotations()[AnnotationInstallationUID] != spec.InstallationUID ||
		strings.TrimSpace(resource.GetAnnotations()[AnnotationOwnershipEpoch]) == "" ||
		resource.GetAnnotations()[AnnotationResourcePolicy] != ResourcePolicyKeep {
		return nil, nil, errors.New("Secret materialization ownership is invalid")
	}
	canonical, err := json.Marshal(object)
	if err != nil || !bytes.Equal(canonical, spec.Target.Canonical) {
		return nil, nil, errors.New("Secret materialization canonical target changed")
	}
	secretType, _, _ := unstructured.NestedString(object, "type")
	secret := &corev1.Secret{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
		ObjectMeta: metav1.ObjectMeta{
			Name: expectedName, Namespace: namespace,
			Labels: resource.GetLabels(), Annotations: resource.GetAnnotations(),
		},
		Type: corev1.SecretType(secretType),
	}
	if immutable, found, _ := unstructured.NestedBool(object, "immutable"); found {
		secret.Immutable = &immutable
	}
	return secret, canonical, nil
}

func MaterializedSecretName(clusterUID, namespace, installationUID, bindingKey string) string {
	digest := sha256.Sum256([]byte(strings.Join([]string{clusterUID, namespace, installationUID, bindingKey}, "\x00")))
	return "opshub-sec-" + hex.EncodeToString(digest[:10])
}

func secretMaterializationDisplayPayload(clusterUID string, prepared []preparedSecretMaterialization) ([]byte, error) {
	type displayRecord struct {
		BindingKey string          `json:"bindingKey"`
		Reference  string          `json:"reference"`
		Required   []string        `json:"requiredKeys"`
		Target     json.RawMessage `json:"target"`
	}
	records := make([]displayRecord, 0, len(prepared))
	for _, item := range prepared {
		records = append(records, displayRecord{
			BindingKey: item.bindingKey, Reference: item.reference,
			Required: append([]string(nil), item.required...), Target: append(json.RawMessage(nil), item.canonical...),
		})
	}
	return json.Marshal(struct {
		SchemaVersion string          `json:"schemaVersion"`
		ClusterUID    string          `json:"clusterUid"`
		Items         []displayRecord `json:"items"`
	}{isolatedPhaseApprovalSchema, clusterUID, records})
}

func secretMaterializationExecutionPayload(clusterUID string, prepared []preparedSecretMaterialization) ([]byte, error) {
	type executionRecord struct {
		BindingKey string            `json:"bindingKey"`
		Reference  string            `json:"reference"`
		Required   []string          `json:"requiredKeys"`
		Target     json.RawMessage   `json:"target"`
		Data       map[string][]byte `json:"data"`
	}
	records := make([]executionRecord, 0, len(prepared))
	for _, item := range prepared {
		records = append(records, executionRecord{
			BindingKey: item.bindingKey, Reference: item.reference,
			Required: append([]string(nil), item.required...), Target: append(json.RawMessage(nil), item.canonical...),
			Data: cloneSecretData(item.secret.Data),
		})
	}
	defer func() {
		for index := range records {
			zeroSecretData(records[index].Data)
			records[index].Data = nil
		}
	}()
	return json.Marshal(struct {
		SchemaVersion string            `json:"schemaVersion"`
		ClusterUID    string            `json:"clusterUid"`
		Items         []executionRecord `json:"items"`
	}{isolatedPhaseApprovalSchema, clusterUID, records})
}

func preparedSecretIdentities(prepared []preparedSecretMaterialization) []string {
	result := make([]string, len(prepared))
	for index, item := range prepared {
		result[index] = strings.Join([]string{"v1", "Secret", item.secret.Namespace, item.secret.Name}, "/")
	}
	sort.Strings(result)
	return result
}

func destroyPreparedSecrets(prepared []preparedSecretMaterialization) {
	for index := range prepared {
		destroyCoreSecretMaterial(prepared[index].secret)
		zeroBytes(prepared[index].canonical)
		prepared[index].canonical = nil
	}
}

func cloneSecretData(source map[string][]byte) map[string][]byte {
	result := make(map[string][]byte, len(source))
	for key, value := range source {
		result[key] = append([]byte(nil), value...)
	}
	return result
}

func zeroSecretData(values map[string][]byte) {
	for key, value := range values {
		zeroBytes(value)
		delete(values, key)
	}
}

func destroyCoreSecretMaterial(secret *corev1.Secret) {
	if secret == nil {
		return
	}
	zeroSecretData(secret.Data)
	secret.Data = nil
	for key, value := range secret.StringData {
		secret.StringData[key] = strings.Repeat("\x00", len(value))
		delete(secret.StringData, key)
	}
	secret.StringData = nil
}

func uncertainSecretMaterializationError(cause error) error {
	return &operation.ExecutionError{Failure: operation.SanitizedFailure{
		Code: "RECOVERY_REQUIRED", Message: "The Secret materialization outcome is uncertain; operator recovery is required.",
		DetailsJSONRedacted: `{"phase":"secretMaterialization"}`, OutcomeUncertain: true, Cause: cause,
	}}
}

type kubernetesSecretMaterializationClient struct{ client kubernetes.Interface }

func (client kubernetesSecretMaterializationClient) GetSecret(ctx context.Context, namespace, name string) (*corev1.Secret, error) {
	if client.client == nil || ctx == nil {
		return nil, errIsolatedPhaseNotEnabled
	}
	return client.client.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
}

func (client kubernetesSecretMaterializationClient) DryRunCreateSecret(ctx context.Context, secret *corev1.Secret) error {
	return client.create(ctx, secret, true)
}

func (client kubernetesSecretMaterializationClient) DryRunUpdateSecret(ctx context.Context, secret *corev1.Secret) error {
	return client.update(ctx, secret, true)
}

func (client kubernetesSecretMaterializationClient) CreateSecret(ctx context.Context, secret *corev1.Secret) error {
	return client.create(ctx, secret, false)
}

func (client kubernetesSecretMaterializationClient) UpdateSecret(ctx context.Context, secret *corev1.Secret) error {
	return client.update(ctx, secret, false)
}

func (client kubernetesSecretMaterializationClient) create(ctx context.Context, secret *corev1.Secret, dryRun bool) error {
	if client.client == nil || ctx == nil || secret == nil || secret.Namespace == "" || secret.Name == "" {
		return errIsolatedPhaseNotEnabled
	}
	if secret.UID != "" || secret.ResourceVersion != "" {
		return errors.New("Secret materialization create precondition is invalid")
	}
	options := metav1.CreateOptions{
		FieldManager:    secretMaterializationFieldManager,
		FieldValidation: metav1.FieldValidationStrict,
	}
	if dryRun {
		options.DryRun = []string{metav1.DryRunAll}
	}
	created, err := client.client.CoreV1().Secrets(secret.Namespace).Create(ctx, secret, options)
	destroyCoreSecretMaterial(created)
	return err
}

func (client kubernetesSecretMaterializationClient) update(ctx context.Context, secret *corev1.Secret, dryRun bool) error {
	if client.client == nil || ctx == nil || secret == nil || secret.Namespace == "" || secret.Name == "" ||
		secret.UID == "" || secret.ResourceVersion == "" {
		return errIsolatedPhaseNotEnabled
	}
	options := metav1.UpdateOptions{
		FieldManager:    secretMaterializationFieldManager,
		FieldValidation: metav1.FieldValidationStrict,
	}
	if dryRun {
		options.DryRun = []string{metav1.DryRunAll}
	}
	updated, err := client.client.CoreV1().Secrets(secret.Namespace).Update(ctx, secret, options)
	destroyCoreSecretMaterial(updated)
	return err
}
