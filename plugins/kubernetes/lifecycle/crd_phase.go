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
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
	"helm.sh/helm/v3/pkg/action"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
)

const (
	crdPhaseApprovalPurpose = "capability-crd-phase"
	crdPhaseFieldManager    = "opshub-capability-crd-phase"
	crdPhaseAPIVersion      = "apiextensions.k8s.io/v1"
	crdPhaseKind            = "CustomResourceDefinition"
)

// HMACPurposeCRDPhaseApproval is resolved only by the isolated execution key
// family. It is exported for composition; approvals remain server-private.
const HMACPurposeCRDPhaseApproval = crdPhaseApprovalPurpose

var crdPhaseGVR = schema.GroupVersionResource{
	Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions",
}

// CRDPhaseApproval is safe to persist with a preflight. The keyed MAC is
// server-only and is excluded from every JSON representation.
type CRDPhaseApproval struct {
	SchemaVersion    string   `json:"schemaVersion"`
	ClusterUID       string   `json:"clusterUid"`
	ManifestDigest   string   `json:"manifestDigest"`
	ObjectIdentities []string `json:"objectIdentities"`
	MACKeyVersion    string   `json:"-"`
	ExecutionMAC     string   `json:"-"`
}

// CRDPhaseResult contains no raw Kubernetes response. Once a write has begun,
// any ambiguous API/discovery error is deliberately surfaced as an uncertain
// execution result so the persistent Worker creates a Recovery Hold.
type CRDPhaseResult struct {
	ManifestDigest string
	Applied        int
}

type crdPhaseClient interface {
	DryRun(context.Context, RenderedObject) error
	Current(context.Context, RenderedObject) (*unstructured.Unstructured, bool, error)
	Apply(context.Context, RenderedObject, *unstructured.Unstructured) error
	RefreshDiscovery(context.Context) error
}

// IsolatedKindCRDPhase is an explicitly injected, seal-bound CRD boundary. Its
// public constructor only accepts the concrete signed kind target gate.
type IsolatedKindCRDPhase struct {
	target             sealedPhaseTarget
	client             crdPhaseClient
	authenticator      PhaseApprovalAuthenticator
	clusterUID         string
	credentialIdentity string
	credentialVersion  string
}

func (phase *IsolatedKindCRDPhase) VerifyIsolatedKindTargetBinding(target *operation.IsolatedKindTargetGate) error {
	if phase == nil || target == nil {
		return operation.ErrIsolatedKindTargetNotTrusted
	}
	bound, ok := phase.target.(isolatedKindPhaseTarget)
	if !ok || bound.gate != target {
		return operation.ErrIsolatedKindTargetNotTrusted
	}
	return nil
}

func NewIsolatedKindCRDPhase(
	ctx context.Context,
	target *operation.IsolatedKindTargetGate,
	clusterUID, credentialIdentity, credentialVersion string,
	authenticator PhaseApprovalAuthenticator,
) (*IsolatedKindCRDPhase, error) {
	if authenticator == nil {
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
	dynamicClient, err := dynamic.NewForConfig(configuration)
	if err != nil {
		return nil, errors.New("isolated CRD phase client is unavailable")
	}
	discoveryClient, err := discovery.NewDiscoveryClientForConfig(configuration)
	if err != nil {
		return nil, errors.New("isolated CRD phase discovery is unavailable")
	}
	return newIsolatedKindCRDPhase(
		sealedTarget,
		&kubernetesCRDPhaseClient{dynamic: dynamicClient, discovery: discoveryClient},
		authenticator,
		clusterUID, credentialIdentity, credentialVersion,
	)
}

func newIsolatedKindCRDPhase(
	target sealedPhaseTarget,
	client crdPhaseClient,
	authenticator PhaseApprovalAuthenticator,
	clusterUID, credentialIdentity, credentialVersion string,
) (*IsolatedKindCRDPhase, error) {
	if target == nil || client == nil || authenticator == nil || strings.TrimSpace(clusterUID) == "" ||
		strings.TrimSpace(credentialIdentity) == "" || strings.TrimSpace(credentialVersion) == "" {
		return nil, errIsolatedPhaseNotEnabled
	}
	return &IsolatedKindCRDPhase{
		target: target, client: client, authenticator: authenticator,
		clusterUID: clusterUID, credentialIdentity: credentialIdentity, credentialVersion: credentialVersion,
	}, nil
}

// Preflight performs the CRD-only dry-run and produces a keyed approval for
// the exact canonical object set. Helm regular resources are never submitted.
func (phase *IsolatedKindCRDPhase) Preflight(
	ctx context.Context,
	objects []RenderedObject,
) (CRDPhaseApproval, error) {
	if err := phase.verifyTarget(ctx); err != nil {
		return CRDPhaseApproval{}, err
	}
	canonical, identities, digest, err := canonicalCRDPhase(objects)
	if err != nil {
		return CRDPhaseApproval{}, err
	}
	for _, object := range canonical {
		dryRunTarget := helmMutationTransportTarget{
			group: crdPhaseGVR.Group, version: crdPhaseGVR.Version, resource: crdPhaseGVR.Resource,
			name: object.Name, kind: crdPhaseKind, phase: helmMutationTargetPhaseCRD,
		}
		if err := phase.client.DryRun(withIsolatedPhaseDryRun(ctx, dryRunTarget, "patch"), object); err != nil {
			return CRDPhaseApproval{}, fmt.Errorf("CRD_DRY_RUN_FAILED: %s", object.Identity())
		}
	}
	payload, err := crdPhaseApprovalPayload(phase.clusterUID, digest, identities)
	if err != nil {
		return CRDPhaseApproval{}, err
	}
	defer zeroBytes(payload)
	mac, keyVersion, err := phase.authenticator.SignPhaseApproval(ctx, crdPhaseApprovalPurpose, payload)
	if err != nil {
		return CRDPhaseApproval{}, errors.New("CRD phase approval failed")
	}
	return CRDPhaseApproval{
		SchemaVersion: isolatedPhaseApprovalSchema, ClusterUID: phase.clusterUID,
		ManifestDigest: digest, ObjectIdentities: identities,
		MACKeyVersion: keyVersion, ExecutionMAC: mac,
	}, nil
}

// ApplyApproved revalidates the signed target, exact object set, phase MAC and
// execution guard before every CRD mutation. It never invokes Helm.
func (phase *IsolatedKindCRDPhase) ApplyApproved(
	ctx context.Context,
	guard ExecutionGuard,
	check ExecutionCheck,
	objects []RenderedObject,
	approval CRDPhaseApproval,
) (CRDPhaseResult, error) {
	if guard == nil {
		return CRDPhaseResult{}, errIsolatedPhaseNotEnabled
	}
	canonical, identities, digest, err := canonicalCRDPhase(objects)
	if err != nil {
		return CRDPhaseResult{}, err
	}
	if check.Phase != PhaseBeforeCRDResourceMutation || check.ClusterUID != phase.clusterUID ||
		check.ExecutorCredentialVersion != phase.credentialVersion || check.ApprovedManifestDigest == "" {
		return CRDPhaseResult{}, errors.New("CRD phase execution check is invalid")
	}
	if approval.SchemaVersion != isolatedPhaseApprovalSchema || approval.ClusterUID != phase.clusterUID ||
		approval.ManifestDigest != digest || !equalStringSlices(approval.ObjectIdentities, identities) {
		return CRDPhaseResult{}, errors.New("CRD_PHASE_APPROVAL_MISMATCH")
	}
	payload, err := crdPhaseApprovalPayload(phase.clusterUID, digest, identities)
	if err != nil {
		return CRDPhaseResult{}, err
	}
	defer zeroBytes(payload)
	if err := phase.authenticator.VerifyPhaseApproval(
		ctx, crdPhaseApprovalPurpose, approval.MACKeyVersion, payload, approval.ExecutionMAC,
	); err != nil {
		return CRDPhaseResult{}, errors.New("CRD_PHASE_APPROVAL_INVALID")
	}
	if err := phase.verifyTarget(ctx); err != nil {
		return CRDPhaseResult{}, err
	}
	result := CRDPhaseResult{ManifestDigest: digest}
	for _, object := range canonical {
		if err := guard.Check(ctx, check); err != nil {
			if result.Applied > 0 {
				return result, uncertainCRDPhaseError("guard revalidation failed after CRD mutation", err)
			}
			return result, fmt.Errorf("execution guard rejected CRD mutation: %w", err)
		}
		if err := phase.verifyTarget(ctx); err != nil {
			if result.Applied > 0 {
				return result, uncertainCRDPhaseError("target revalidation failed after CRD mutation", err)
			}
			return result, err
		}
		current, exists, currentErr := phase.client.Current(ctx, object)
		if currentErr != nil {
			if result.Applied > 0 {
				return result, uncertainCRDPhaseError("CRD ownership read failed after mutation", currentErr)
			}
			return result, errors.New("CRD ownership could not be reverified")
		}
		if exists {
			if err := validateCurrentCRDOwnership(current, object); err != nil {
				if result.Applied > 0 {
					return result, uncertainCRDPhaseError("CRD ownership changed after mutation", err)
				}
				return result, err
			}
		} else {
			current = nil
		}
		executionCtx := withIsolatedPhaseExecution(ctx, guard, check)
		if err := phase.client.Apply(executionCtx, object, current); err != nil {
			return result, uncertainCRDPhaseError("CRD apply result is uncertain", err)
		}
		result.Applied++
		applied, appliedExists, verifyErr := phase.client.Current(ctx, object)
		if verifyErr == nil && !appliedExists {
			verifyErr = errors.New("applied CRD is missing")
		}
		if verifyErr == nil {
			verifyErr = validateAppliedCRD(applied, object)
		}
		if verifyErr != nil {
			return result, uncertainCRDPhaseError("CRD applied state could not be verified", verifyErr)
		}
	}
	if result.Applied > 0 {
		if err := phase.client.RefreshDiscovery(ctx); err != nil {
			return result, uncertainCRDPhaseError("CRD discovery refresh failed after mutation", err)
		}
	}
	return result, nil
}

func (phase *IsolatedKindCRDPhase) verifyTarget(ctx context.Context) error {
	if phase == nil || phase.target == nil || phase.client == nil || phase.authenticator == nil || ctx == nil {
		return errIsolatedPhaseNotEnabled
	}
	return phase.target.Verify(ctx, phase.clusterUID, phase.credentialIdentity, phase.credentialVersion)
}

// ApprovedCRDMutator is an operation-scoped adapter for HelmLifecycle. It must
// be created from the immutable request after its execution bundle is loaded;
// the shared runtime must not mutate these fields between operations.
type ApprovedCRDMutator struct {
	Phase    *IsolatedKindCRDPhase
	Guard    ExecutionGuard
	Check    ExecutionCheck
	Approval CRDPhaseApproval
}

func (mutator ApprovedCRDMutator) Apply(ctx context.Context, _ *action.Configuration, objects []RenderedObject) error {
	if mutator.Phase == nil {
		return errIsolatedPhaseNotEnabled
	}
	_, err := mutator.Phase.ApplyApproved(ctx, mutator.Guard, mutator.Check, objects, mutator.Approval)
	return err
}

func canonicalCRDPhase(objects []RenderedObject) ([]RenderedObject, []string, string, error) {
	if len(objects) == 0 {
		return nil, nil, "", errors.New("CRD phase object set is empty")
	}
	canonical := make([]RenderedObject, len(objects))
	copy(canonical, objects)
	for index := range canonical {
		object := &canonical[index]
		if !object.CRD || object.Hook || object.APIVersion != crdPhaseAPIVersion || object.Kind != crdPhaseKind ||
			strings.TrimSpace(object.Namespace) != "" || strings.TrimSpace(object.Name) == "" || object.Object == nil {
			return nil, nil, "", errors.New("CRD phase contains a non-CRD object")
		}
		if _, found := object.Object["status"]; found {
			return nil, nil, "", errors.New("CRD phase object contains status")
		}
		resource := &unstructured.Unstructured{Object: deepCopyJSONMap(object.Object)}
		if resource.GetAPIVersion() != object.APIVersion || resource.GetKind() != object.Kind ||
			resource.GetName() != object.Name || resource.GetNamespace() != "" {
			return nil, nil, "", errors.New("CRD phase identity does not match canonical object")
		}
		if resource.GetAnnotations()[AnnotationResourcePolicy] != ResourcePolicyKeep {
			return nil, nil, "", fmt.Errorf("RETENTION_POLICY_MISSING: %s", object.Identity())
		}
		if resource.GetAnnotations()[AnnotationInstallationUID] == "" ||
			resource.GetAnnotations()[AnnotationOwnershipEpoch] == "" {
			return nil, nil, "", errors.New("CRD phase ownership metadata is missing")
		}
		encoded, err := json.Marshal(resource.Object)
		if err != nil || !bytes.Equal(encoded, object.Canonical) {
			return nil, nil, "", errors.New("CRD phase canonical object mismatch")
		}
	}
	sort.Slice(canonical, func(left, right int) bool { return canonical[left].Identity() < canonical[right].Identity() })
	identities := make([]string, len(canonical))
	var digestInput bytes.Buffer
	for index, object := range canonical {
		if index > 0 && canonical[index-1].Identity() == object.Identity() {
			return nil, nil, "", errors.New("CRD phase contains duplicate identity")
		}
		identities[index] = object.Identity()
		digestInput.WriteString(object.Identity())
		digestInput.WriteByte(0)
		digestInput.Write(object.Canonical)
		digestInput.WriteByte(0)
	}
	digest := sha256.Sum256(digestInput.Bytes())
	return canonical, identities, hex.EncodeToString(digest[:]), nil
}

func crdPhaseApprovalPayload(clusterUID, digest string, identities []string) ([]byte, error) {
	return json.Marshal(struct {
		SchemaVersion    string   `json:"schemaVersion"`
		ClusterUID       string   `json:"clusterUid"`
		ManifestDigest   string   `json:"manifestDigest"`
		ObjectIdentities []string `json:"objectIdentities"`
	}{isolatedPhaseApprovalSchema, clusterUID, digest, identities})
}

func equalStringSlices(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func uncertainCRDPhaseError(_ string, cause error) error {
	return &operation.ExecutionError{Failure: operation.SanitizedFailure{
		Code: "RECOVERY_REQUIRED", Message: "The CRD phase outcome is uncertain; operator recovery is required.",
		DetailsJSONRedacted: `{"phase":"crd"}`, OutcomeUncertain: true, Cause: cause,
	}}
}

type kubernetesCRDPhaseClient struct {
	dynamic   dynamic.Interface
	discovery discovery.DiscoveryInterface
}

func (client *kubernetesCRDPhaseClient) DryRun(ctx context.Context, object RenderedObject) error {
	return client.patch(ctx, object, true)
}

func (client *kubernetesCRDPhaseClient) Current(ctx context.Context, object RenderedObject) (*unstructured.Unstructured, bool, error) {
	if client == nil || client.dynamic == nil || ctx == nil {
		return nil, false, errIsolatedPhaseNotEnabled
	}
	current, err := client.dynamic.Resource(crdPhaseGVR).Get(ctx, object.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, false, nil
	}
	if err != nil || current == nil {
		return nil, false, err
	}
	return current, true, nil
}

func (client *kubernetesCRDPhaseClient) Apply(ctx context.Context, object RenderedObject, current *unstructured.Unstructured) error {
	if client == nil || client.dynamic == nil || ctx == nil {
		return errIsolatedPhaseNotEnabled
	}
	desired := &unstructured.Unstructured{Object: deepCopyJSONMap(object.Object)}
	var err error
	if current == nil {
		_, err = client.dynamic.Resource(crdPhaseGVR).Create(ctx, desired, metav1.CreateOptions{
			FieldManager: crdPhaseFieldManager, FieldValidation: metav1.FieldValidationStrict,
		})
	} else {
		if current.GetUID() == "" || current.GetResourceVersion() == "" {
			return errors.New("existing CRD CAS evidence is incomplete")
		}
		desired.SetUID(current.GetUID())
		desired.SetResourceVersion(current.GetResourceVersion())
		_, err = client.dynamic.Resource(crdPhaseGVR).Update(ctx, desired, metav1.UpdateOptions{
			FieldManager: crdPhaseFieldManager, FieldValidation: metav1.FieldValidationStrict,
		})
	}
	if err != nil {
		return err
	}
	return wait.PollUntilContextTimeout(ctx, 250*time.Millisecond, 30*time.Second, true, func(ctx context.Context) (bool, error) {
		current, err := client.dynamic.Resource(crdPhaseGVR).Get(ctx, object.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil || current == nil {
			return false, err
		}
		conditions, _, _ := unstructured.NestedSlice(current.Object, "status", "conditions")
		for _, value := range conditions {
			condition, ok := value.(map[string]interface{})
			if !ok {
				continue
			}
			if condition["type"] == "NamesAccepted" && condition["status"] == "False" {
				return false, errors.New("CRD name was not accepted")
			}
			if condition["type"] == "Established" && condition["status"] == "True" {
				return true, nil
			}
		}
		return false, nil
	})
}

func validateCurrentCRDOwnership(current *unstructured.Unstructured, desired RenderedObject) error {
	if current == nil || current.GetUID() == "" || current.GetResourceVersion() == "" {
		return errors.New("existing CRD CAS evidence is incomplete")
	}
	wanted := (&unstructured.Unstructured{Object: desired.Object}).GetAnnotations()
	actual := current.GetAnnotations()
	if wanted[AnnotationInstallationUID] == "" || wanted[AnnotationOwnershipEpoch] == "" ||
		actual[AnnotationInstallationUID] != wanted[AnnotationInstallationUID] ||
		actual[AnnotationOwnershipEpoch] != wanted[AnnotationOwnershipEpoch] ||
		actual[AnnotationResourcePolicy] != ResourcePolicyKeep {
		return errors.New("existing CRD is not owned by the expected installation epoch")
	}
	return nil
}

func validateAppliedCRD(current *unstructured.Unstructured, desired RenderedObject) error {
	if err := validateCurrentCRDOwnership(current, desired); err != nil {
		return err
	}
	live := current.DeepCopy().Object
	normalizeKubernetesObjectForComparison(live)
	wanted := deepCopyJSONMap(desired.Object)
	normalizeKubernetesObjectForComparison(wanted)
	if !containsDesiredValue(live, wanted) {
		return errors.New("applied CRD differs from approved state")
	}
	return nil
}

func (client *kubernetesCRDPhaseClient) patch(ctx context.Context, object RenderedObject, dryRun bool) error {
	if client == nil || client.dynamic == nil || ctx == nil {
		return errIsolatedPhaseNotEnabled
	}
	payload := append([]byte(nil), object.Canonical...)
	defer zeroBytes(payload)
	force := false
	options := metav1.PatchOptions{
		FieldManager: crdPhaseFieldManager, FieldValidation: metav1.FieldValidationStrict, Force: &force,
	}
	if dryRun {
		options.DryRun = []string{metav1.DryRunAll}
	}
	_, err := client.dynamic.Resource(crdPhaseGVR).Patch(ctx, object.Name, types.ApplyPatchType, payload, options)
	return err
}

func (client *kubernetesCRDPhaseClient) RefreshDiscovery(ctx context.Context) error {
	if client == nil || client.discovery == nil || ctx == nil {
		return errIsolatedPhaseNotEnabled
	}
	_, resources, err := client.discovery.ServerGroupsAndResources()
	if err != nil && len(resources) == 0 {
		return err
	}
	return nil
}

var _ CRDMutator = ApprovedCRDMutator{}
