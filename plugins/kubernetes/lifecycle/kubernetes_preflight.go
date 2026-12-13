// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

var (
	ErrKubernetesPreflightUnavailable = errors.New("KUBERNETES_PREFLIGHT_UNAVAILABLE")
	ErrCRDPreflightDeferred           = errors.New("CRD_PHASE_NOT_ENABLED")
	ErrSecretMaterializationDeferred  = errors.New("SECRET_MATERIALIZATION_NOT_ENABLED")
)

const kubernetesPreflightFieldManager = "opshub-capability-preflight"

// preflightNamespaceContextKey carries the already-authorized request scope to
// the concrete Kubernetes adapters. It is deliberately private: callers cannot
// use it to widen a scope, and PreflightEngine overwrites any incoming value.
type preflightNamespaceContextKey struct{}

// KubernetesPreflightRuntime is the shared live-cluster adapter used by
// ResourceResolver, OwnershipChecker, BaselineReader and DryRunner. It performs
// only discovery, GET and server-side dry-run requests. CRD application and
// Secret materialization remain separate, explicitly unavailable phases.
type KubernetesPreflightRuntime struct {
	dynamic   dynamic.Interface
	mapper    meta.RESTMapper
	discovery discovery.DiscoveryInterface
}

var (
	_ ResourceResolver          = (*KubernetesPreflightRuntime)(nil)
	_ OwnershipChecker          = (*KubernetesPreflightRuntime)(nil)
	_ BaselineReader            = (*KubernetesPreflightRuntime)(nil)
	_ PartitionedBaselineReader = (*KubernetesPreflightRuntime)(nil)
	_ DryRunner                 = (*KubernetesPreflightRuntime)(nil)
)

func NewKubernetesPreflightRuntime(configuration *rest.Config) (*KubernetesPreflightRuntime, error) {
	if configuration == nil || strings.TrimSpace(configuration.Host) == "" || configuration.Insecure || len(configuration.CAData) == 0 {
		return nil, ErrKubernetesPreflightUnavailable
	}
	copyOfConfig := rest.CopyConfig(configuration)
	dynamicClient, err := dynamic.NewForConfig(copyOfConfig)
	if err != nil {
		return nil, fmt.Errorf("%w: build dynamic client", ErrKubernetesPreflightUnavailable)
	}
	discoveryClient, err := discovery.NewDiscoveryClientForConfig(copyOfConfig)
	if err != nil {
		return nil, fmt.Errorf("%w: build discovery client", ErrKubernetesPreflightUnavailable)
	}
	cached := memory.NewMemCacheClient(discoveryClient)
	mapper := restmapper.NewDeferredDiscoveryRESTMapper(cached)
	return newKubernetesPreflightRuntime(dynamicClient, mapper, discoveryClient)
}

func newKubernetesPreflightRuntime(
	dynamicClient dynamic.Interface,
	mapper meta.RESTMapper,
	discoveryClient discovery.DiscoveryInterface,
) (*KubernetesPreflightRuntime, error) {
	if dynamicClient == nil || mapper == nil || discoveryClient == nil {
		return nil, ErrKubernetesPreflightUnavailable
	}
	return &KubernetesPreflightRuntime{dynamic: dynamicClient, mapper: mapper, discovery: discoveryClient}, nil
}

// RenderCapabilities returns a deterministic Helm render context derived from
// live discovery. A partial discovery response is accepted only when it still
// contains resources; an entirely unavailable API fails closed.
func (runtime *KubernetesPreflightRuntime) RenderCapabilities(ctx context.Context) (string, []string, error) {
	if runtime == nil || runtime.discovery == nil || ctx == nil {
		return "", nil, ErrKubernetesPreflightUnavailable
	}
	serverVersion, err := runtime.discovery.ServerVersion()
	if err != nil || serverVersion == nil || strings.TrimSpace(serverVersion.GitVersion) == "" {
		return "", nil, fmt.Errorf("%w: read Kubernetes version", ErrKubernetesPreflightUnavailable)
	}
	resources, resourceErr := runtime.discovery.ServerPreferredResources()
	if len(resources) == 0 && resourceErr != nil {
		return "", nil, fmt.Errorf("%w: discover API resources", ErrKubernetesPreflightUnavailable)
	}
	seen := map[string]struct{}{}
	versions := make([]string, 0, len(resources)*2)
	appendVersion := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		if _, exists := seen[value]; exists {
			return
		}
		seen[value] = struct{}{}
		versions = append(versions, value)
	}
	for _, list := range resources {
		if list == nil {
			continue
		}
		appendVersion(list.GroupVersion)
		for _, resource := range list.APIResources {
			if resource.Name == "" || resource.Kind == "" || strings.Contains(resource.Name, "/") {
				continue
			}
			appendVersion(list.GroupVersion + "/" + resource.Kind)
		}
	}
	if len(versions) == 0 {
		return "", nil, fmt.Errorf("%w: API discovery returned no resources", ErrKubernetesPreflightUnavailable)
	}
	sort.Strings(versions)
	return strings.TrimSpace(serverVersion.GitVersion), versions, nil
}

func (runtime *KubernetesPreflightRuntime) Resolve(ctx context.Context, apiVersion, kind string) (ResourceMapping, error) {
	mapping, err := runtime.restMapping(ctx, apiVersion, kind)
	if err != nil {
		return ResourceMapping{}, err
	}
	return ResourceMapping{
		Group: mapping.Resource.Group, Resource: mapping.Resource.Resource,
		Namespaced: mapping.Scope.Name() == meta.RESTScopeNameNamespace,
	}, nil
}

func (runtime *KubernetesPreflightRuntime) DryRun(ctx context.Context, phase string, object RenderedObject) error {
	if phase == "crd" || object.CRD || object.Kind == "CustomResourceDefinition" {
		return ErrCRDPreflightDeferred
	}
	if object.Kind == "Secret" {
		return ErrSecretMaterializationDeferred
	}
	client, prepared, err := runtime.resourceClient(ctx, object)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(prepared.Object)
	if err != nil {
		return fmt.Errorf("%w: encode %s", ErrKubernetesPreflightUnavailable, object.Identity())
	}
	// PreflightEngine performs the ownership check before this dry-run. An
	// owned Helm resource is normally managed by Helm's field manager, so a
	// different dry-run field manager with Force=false reports conflicts for
	// every legitimate upgrade/reconcile. Force=true only asks the API server
	// to validate the prospective apply; DryRun=All guarantees no field
	// ownership or resource state is changed.
	force := true
	_, err = client.Patch(ctx, prepared.GetName(), types.ApplyPatchType, payload, metav1.PatchOptions{
		DryRun:          []string{metav1.DryRunAll},
		FieldManager:    kubernetesPreflightFieldManager,
		FieldValidation: metav1.FieldValidationStrict,
		Force:           &force,
	})
	if err != nil {
		return fmt.Errorf("server-side dry-run %s: %w", object.Identity(), err)
	}
	return nil
}

func (runtime *KubernetesPreflightRuntime) Check(ctx context.Context, object RenderedObject) (ObjectCheckResult, error) {
	observation, err := runtime.Observe(ctx, object)
	if err != nil {
		return ObjectCheckResult{}, err
	}
	result := ObjectCheckResult{Identity: object.Identity(), Allowed: true}
	if operationContext, exceptional := preflightOperationFromContext(ctx); exceptional &&
		operationContext.action == capability.ActionInstallationMigrate {
		mapping, mappingErr := runtime.Resolve(ctx, object.APIVersion, object.Kind)
		if mappingErr != nil {
			return ObjectCheckResult{}, mappingErr
		}
		if observation.Exists && legacyHelmObjectMatchesRelease(
			observation.Live, operationContext.releaseName, preflightNamespace(ctx), mapping.Namespaced,
		) {
			return result, nil
		}
		result.Allowed = false
		result.Reason = "LEGACY_HELM_RESOURCE_BASELINE_MISMATCH"
		return result, nil
	}
	if !observation.Exists || observation.Owned {
		return result, nil
	}
	result.Allowed = false
	result.Reason = "RESOURCE_EXISTS_WITHOUT_MATCHING_OWNERSHIP"
	return result, nil
}

// legacyHelmObjectMatchesRelease accepts only live objects read through the
// caller's authoritative RESTMapping. Namespaced resources must carry the
// exact live namespace; cluster-scoped resources must carry none. The Helm
// release namespace annotation remains exact for both scopes. Any OpsHub
// ownership marker means the object is not an unowned legacy adoption target.
func legacyHelmObjectMatchesRelease(
	live map[string]interface{},
	releaseName, namespace string,
	namespaced bool,
) bool {
	resource := &unstructured.Unstructured{Object: live}
	annotations, labels := resource.GetAnnotations(), resource.GetLabels()
	_, hasInstallationUID := annotations[AnnotationInstallationUID]
	_, hasOwnershipEpoch := annotations[AnnotationOwnershipEpoch]
	validNamespace := resource.GetNamespace() == ""
	if namespaced {
		validNamespace = resource.GetNamespace() == namespace
	}
	return releaseName != "" && strings.TrimSpace(releaseName) == releaseName &&
		namespace != "" && strings.TrimSpace(namespace) == namespace && validNamespace &&
		annotations["meta.helm.sh/release-name"] == releaseName &&
		annotations["meta.helm.sh/release-namespace"] == namespace &&
		labels["app.kubernetes.io/managed-by"] == "Helm" &&
		!hasInstallationUID && !hasOwnershipEpoch
}

// VerifyLegacyHelmObjectInNamespace performs an exact, read-only ownership
// check used immediately before migration mutation. It accepts neither a
// missing object nor a resource associated with a different Helm release.
func (runtime *KubernetesPreflightRuntime) VerifyLegacyHelmObjectInNamespace(
	ctx context.Context,
	namespace string,
	releaseName string,
	object RenderedObject,
) error {
	observation, err := runtime.ObserveInNamespace(ctx, namespace, object)
	if err != nil {
		return err
	}
	mapping, err := runtime.Resolve(ctx, object.APIVersion, object.Kind)
	if err != nil {
		return err
	}
	if !observation.Exists || !legacyHelmObjectMatchesRelease(observation.Live, releaseName, namespace, mapping.Namespaced) {
		return fmt.Errorf("%w: legacy Helm object %s changed ownership", ErrKubernetesPreflightUnavailable, object.Identity())
	}
	return nil
}

func preflightNamespace(ctx context.Context) string {
	value, _ := ctx.Value(preflightNamespaceContextKey{}).(string)
	return strings.TrimSpace(value)
}

func (runtime *KubernetesPreflightRuntime) Hash(ctx context.Context, objects []RenderedObject) (string, error) {
	records, err := runtime.baselineRecords(ctx, objects)
	if err != nil {
		return "", err
	}
	return hashKubernetesBaselineRecords(records)
}

// HashPartitions observes every object exactly once, then derives the combined
// and phase-subset hashes from that one observation set. Kubernetes has no
// multi-object snapshot transaction, but this avoids four independent reads
// of the same target and binds every phase boundary to the same preflight
// evidence.
func (runtime *KubernetesPreflightRuntime) HashPartitions(
	ctx context.Context,
	crds, regular, secrets []RenderedObject,
) (string, string, string, string, error) {
	all := make([]RenderedObject, 0, len(crds)+len(regular)+len(secrets))
	all = append(all, crds...)
	all = append(all, regular...)
	all = append(all, secrets...)
	records, err := runtime.baselineRecords(ctx, all)
	if err != nil {
		return "", "", "", "", err
	}
	byIdentity := make(map[string]kubernetesBaselineRecord, len(records))
	for _, record := range records {
		if _, duplicate := byIdentity[record.Identity]; duplicate {
			return "", "", "", "", errors.New("resource baseline contains duplicate identity")
		}
		byIdentity[record.Identity] = record
	}
	selectRecords := func(objects []RenderedObject) ([]kubernetesBaselineRecord, error) {
		selected := make([]kubernetesBaselineRecord, 0, len(objects))
		for _, object := range objects {
			record, found := byIdentity[object.Identity()]
			if !found {
				return nil, errors.New("resource baseline partition is incomplete")
			}
			selected = append(selected, record)
		}
		return selected, nil
	}
	crdRecords, err := selectRecords(crds)
	if err != nil {
		return "", "", "", "", err
	}
	regularRecords, err := selectRecords(regular)
	if err != nil {
		return "", "", "", "", err
	}
	secretRecords, err := selectRecords(secrets)
	if err != nil {
		return "", "", "", "", err
	}
	combinedHash, err := hashKubernetesBaselineRecords(records)
	if err != nil {
		return "", "", "", "", err
	}
	crdHash, err := hashKubernetesBaselineRecords(crdRecords)
	if err != nil {
		return "", "", "", "", err
	}
	regularHash, err := hashKubernetesBaselineRecords(regularRecords)
	if err != nil {
		return "", "", "", "", err
	}
	secretHash, err := hashKubernetesBaselineRecords(secretRecords)
	return combinedHash, crdHash, regularHash, secretHash, err
}

func (runtime *KubernetesPreflightRuntime) baselineRecords(ctx context.Context, objects []RenderedObject) ([]kubernetesBaselineRecord, error) {
	records := make([]kubernetesBaselineRecord, 0, len(objects))
	for _, object := range objects {
		if object.Kind == "Secret" && !serverPrivateSecretMetadataTarget(object) {
			return nil, ErrSecretMaterializationDeferred
		}
		observation, err := runtime.Observe(ctx, object)
		if err != nil {
			return nil, err
		}
		record := kubernetesBaselineRecord{Identity: object.Identity(), State: "Missing"}
		if observation.Exists {
			canonical, err := canonicalKubernetesBaselineObject(observation.Live)
			if err != nil {
				return nil, err
			}
			digest := sha256.Sum256(canonical)
			record.State, record.Digest = "Present", hex.EncodeToString(digest[:])
		}
		records = append(records, record)
	}
	return records, nil
}

func hashKubernetesBaselineRecords(records []kubernetesBaselineRecord) (string, error) {
	records = append([]kubernetesBaselineRecord(nil), records...)
	sort.Slice(records, func(left, right int) bool { return records[left].Identity < records[right].Identity })
	encoded, err := json.Marshal(records)
	if err != nil {
		return "", fmt.Errorf("%w: encode resource baseline", ErrKubernetesPreflightUnavailable)
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

// HashInNamespace recomputes the live baseline for an already-authorized
// namespace. It is used by the execution guard immediately before an isolated
// mutation; the namespace is injected through the same private scope boundary
// used during preflight and cannot be widened by rendered input.
func (runtime *KubernetesPreflightRuntime) HashInNamespace(
	ctx context.Context,
	namespace string,
	objects []RenderedObject,
) (string, error) {
	if ctx == nil || strings.TrimSpace(namespace) == "" {
		return "", ErrKubernetesPreflightUnavailable
	}
	return runtime.Hash(context.WithValue(ctx, preflightNamespaceContextKey{}, strings.TrimSpace(namespace)), objects)
}

// KubernetesPreflightObjectObservation contains no Secret data. Live is
// retained only in memory for deterministic baseline and diff calculation.
type KubernetesPreflightObjectObservation struct {
	Exists        bool
	Owned         bool
	DesiredSubset bool
	Live          map[string]interface{}
}

type kubernetesBaselineRecord struct {
	Identity string `json:"identity"`
	State    string `json:"state"`
	Digest   string `json:"digest,omitempty"`
}

// ObserveInNamespace applies the already-authorized namespace when a rendered
// namespaced object omits metadata.namespace. It performs no authorization by
// itself; callers must invoke it only after the dual-authorizer has accepted
// the same scope.
func (runtime *KubernetesPreflightRuntime) ObserveInNamespace(
	ctx context.Context,
	namespace string,
	object RenderedObject,
) (KubernetesPreflightObjectObservation, error) {
	if ctx == nil || strings.TrimSpace(namespace) == "" {
		return KubernetesPreflightObjectObservation{}, ErrKubernetesPreflightUnavailable
	}
	return runtime.Observe(context.WithValue(ctx, preflightNamespaceContextKey{}, strings.TrimSpace(namespace)), object)
}

func (runtime *KubernetesPreflightRuntime) Observe(ctx context.Context, object RenderedObject) (KubernetesPreflightObjectObservation, error) {
	secretMetadataOnly := object.Kind == "Secret"
	if secretMetadataOnly && !serverPrivateSecretMetadataTarget(object) {
		return KubernetesPreflightObjectObservation{}, ErrSecretMaterializationDeferred
	}
	client, prepared, err := runtime.resourceClient(ctx, object)
	if err != nil {
		return KubernetesPreflightObjectObservation{}, err
	}
	live, err := client.Get(ctx, prepared.GetName(), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return KubernetesPreflightObjectObservation{}, nil
	}
	if err != nil || live == nil {
		return KubernetesPreflightObjectObservation{}, fmt.Errorf("read live object %s: %w", object.Identity(), err)
	}
	if secretMetadataOnly {
		// The API response may contain material even though the desired object
		// is metadata-only. Drop both fields before any comparison, hashing or
		// return to callers; no Secret value can enter diff/baseline evidence.
		delete(live.Object, "data")
		delete(live.Object, "stringData")
	}
	expectedAnnotations := prepared.GetAnnotations()
	liveAnnotations := live.GetAnnotations()
	installationUID := expectedAnnotations[AnnotationInstallationUID]
	ownershipEpoch := expectedAnnotations[AnnotationOwnershipEpoch]
	owned := installationUID != "" && ownershipEpoch != "" &&
		liveAnnotations[AnnotationInstallationUID] == installationUID && liveAnnotations[AnnotationOwnershipEpoch] == ownershipEpoch
	desired := prepared.DeepCopy().Object
	normalizeKubernetesObjectForComparison(desired)
	liveObject := live.DeepCopy().Object
	normalizeKubernetesObjectForComparison(liveObject)
	return KubernetesPreflightObjectObservation{
		Exists: true, Owned: owned, DesiredSubset: containsDesiredValue(liveObject, desired), Live: live.DeepCopy().Object,
	}, nil
}

func serverPrivateSecretMetadataTarget(object RenderedObject) bool {
	if object.APIVersion != "v1" || object.Kind != "Secret" || object.Object == nil || object.CRD || object.Hook ||
		!strings.HasPrefix(object.Source, "server-private/secret-materialization/") {
		return false
	}
	if _, found := object.Object["data"]; found {
		return false
	}
	if _, found := object.Object["stringData"]; found {
		return false
	}
	resource := unstructured.Unstructured{Object: object.Object}
	return resource.GetName() == object.Name && resource.GetNamespace() == object.Namespace &&
		resource.GetAnnotations()[AnnotationInstallationUID] != "" &&
		resource.GetAnnotations()[AnnotationOwnershipEpoch] != "" &&
		resource.GetAnnotations()[AnnotationResourcePolicy] == ResourcePolicyKeep
}

func (runtime *KubernetesPreflightRuntime) resourceClient(
	ctx context.Context,
	object RenderedObject,
) (dynamic.ResourceInterface, *unstructured.Unstructured, error) {
	if runtime == nil || runtime.dynamic == nil || ctx == nil || object.Object == nil || object.Name == "" {
		return nil, nil, ErrKubernetesPreflightUnavailable
	}
	mapping, err := runtime.restMapping(ctx, object.APIVersion, object.Kind)
	if err != nil {
		return nil, nil, err
	}
	prepared := &unstructured.Unstructured{Object: deepCopyJSONMap(object.Object)}
	prepared.SetAPIVersion(object.APIVersion)
	prepared.SetKind(object.Kind)
	prepared.SetName(object.Name)
	allowedNamespace, _ := ctx.Value(preflightNamespaceContextKey{}).(string)
	allowedNamespace = strings.TrimSpace(allowedNamespace)
	resource := runtime.dynamic.Resource(mapping.Resource)
	if mapping.Scope.Name() != meta.RESTScopeNameNamespace {
		prepared.SetNamespace("")
		return resource, prepared, nil
	}
	namespace := strings.TrimSpace(object.Namespace)
	if namespace == "" {
		namespace = allowedNamespace
	}
	if namespace == "" || allowedNamespace == "" || namespace != allowedNamespace {
		return nil, nil, fmt.Errorf("%w: namespaced object is outside preflight scope", ErrKubernetesPreflightUnavailable)
	}
	prepared.SetNamespace(namespace)
	return resource.Namespace(namespace), prepared, nil
}

func (runtime *KubernetesPreflightRuntime) restMapping(ctx context.Context, apiVersion, kind string) (*meta.RESTMapping, error) {
	if runtime == nil || runtime.mapper == nil || ctx == nil || strings.TrimSpace(apiVersion) == "" || strings.TrimSpace(kind) == "" {
		return nil, ErrKubernetesPreflightUnavailable
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	groupVersion, err := schema.ParseGroupVersion(apiVersion)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid apiVersion", ErrKubernetesPreflightUnavailable)
	}
	mapping, err := runtime.mapper.RESTMapping(schema.GroupKind{Group: groupVersion.Group, Kind: kind}, groupVersion.Version)
	if err != nil || mapping == nil || mapping.Resource.Resource == "" || mapping.Scope == nil {
		return nil, fmt.Errorf("%w: resolve %s %s", ErrKubernetesPreflightUnavailable, apiVersion, kind)
	}
	return mapping, nil
}

func canonicalKubernetesBaselineObject(object map[string]interface{}) ([]byte, error) {
	copyOfObject := deepCopyJSONMap(object)
	normalizeKubernetesObjectForComparison(copyOfObject)
	encoded, err := json.Marshal(copyOfObject)
	if err != nil {
		return nil, fmt.Errorf("%w: canonicalize live object", ErrKubernetesPreflightUnavailable)
	}
	return encoded, nil
}

func normalizeKubernetesObjectForComparison(object map[string]interface{}) {
	if object == nil {
		return
	}
	delete(object, "status")
	metadata, found, _ := unstructured.NestedMap(object, "metadata")
	if !found {
		return
	}
	for _, key := range []string{
		"creationTimestamp", "deletionGracePeriodSeconds", "deletionTimestamp", "generation",
		"managedFields", "resourceVersion", "selfLink", "uid",
	} {
		delete(metadata, key)
	}
	_ = unstructured.SetNestedMap(object, metadata, "metadata")
}

func deepCopyJSONMap(value map[string]interface{}) map[string]interface{} {
	if value == nil {
		return nil
	}
	copyOfObject := (&unstructured.Unstructured{Object: value}).DeepCopy()
	return copyOfObject.Object
}
