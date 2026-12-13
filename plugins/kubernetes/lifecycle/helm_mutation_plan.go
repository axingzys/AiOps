// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

const (
	helmMutationPlanSchema                                             = "opshub-helm-mutation-plan/v1"
	defaultMaximumHelmReleaseCompressedBytes                           = 16 << 20
	defaultMaximumHelmReleaseEncodedBytes                              = ((defaultMaximumHelmReleaseCompressedBytes + 2) / 3) * 4
	defaultMaximumHelmReleaseUncompressedBytes                         = 64 << 20
	defaultMaximumHelmReleaseManifestBytes                             = 16 << 20
	defaultMaximumHelmReleaseObjects                                   = 4096
	defaultMaximumHelmReleaseYAMLNodes                                 = 200_000
	defaultMaximumHelmReleaseDocumentDepth                             = 64
	defaultMaximumHelmReleaseJSONTokens                                = 1_000_000
	HelmMutationDispositionDelete              HelmMutationDisposition = "Delete"
	HelmMutationDispositionRetain              HelmMutationDisposition = "Retain"
	helmMutationStorageAbsent                                          = "absent"
	helmMutationStoragePresent                                         = "present"
	helmMutationTargetPhaseHelm                                        = "helm"
	helmMutationTargetPhaseCRD                                         = "crd"
	helmMutationTargetPhaseSecret                                      = "secret"
)

var ErrHelmMutationPlanChanged = errors.New("HELM_MUTATION_PLAN_CHANGED")

// CurrentHelmReleaseEvidence is reconstructed exclusively from the immutable
// current Revision, its content-addressed artifact and its consumed preflight.
// Raw Helm Secret material is deliberately never stored in this value.
type CurrentHelmReleaseEvidence struct {
	Revision             uint32
	Bundle               RenderedBundle
	DisplayBundle        RenderedBundle
	LegacyOwnership      bool
	Uninstall            bool
	NativeRollbackTarget *HistoricalHelmReleaseEvidence
}

// HistoricalHelmReleaseEvidence uses the selected Revision's original render
// context. Helm native rollback copies this manifest verbatim and only assigns
// a new release version; the fallback current+1 render is separate evidence.
type HistoricalHelmReleaseEvidence struct {
	Revision      uint32
	Bundle        RenderedBundle
	DisplayBundle RenderedBundle
}

type HelmMutationDisposition string

// HelmMutationPlanEntry is private signed evidence. UID/resourceVersion are
// required so delete/recreate races cannot turn an approved deletion into
// authority over a different object with the same name.
type HelmMutationPlanEntry struct {
	APIVersion      string                  `json:"apiVersion"`
	Kind            string                  `json:"kind"`
	Group           string                  `json:"group,omitempty"`
	Resource        string                  `json:"resource"`
	Namespace       string                  `json:"namespace,omitempty"`
	Name            string                  `json:"name"`
	UID             string                  `json:"uid"`
	ResourceVersion string                  `json:"resourceVersion"`
	Disposition     HelmMutationDisposition `json:"disposition"`
}

// HelmMutationTargetEntry binds every exact object Helm or an isolated
// server-private phase may create/update. Existing objects carry live CAS;
// absent objects are create-only.
type HelmMutationTargetEntry struct {
	APIVersion      string `json:"apiVersion"`
	Kind            string `json:"kind"`
	Group           string `json:"group,omitempty"`
	Resource        string `json:"resource"`
	Namespace       string `json:"namespace,omitempty"`
	Name            string `json:"name"`
	Phase           string `json:"phase"`
	Exists          bool   `json:"exists"`
	UID             string `json:"uid,omitempty"`
	ResourceVersion string `json:"resourceVersion,omitempty"`
}

func (entry HelmMutationPlanEntry) Identity() string {
	return strings.Join([]string{entry.APIVersion, entry.Kind, entry.Namespace, entry.Name}, "/")
}

// HelmMutationPlan binds the exact current Helm storage record, its decoded
// manifest, and every current-minus-target object to signed preflight evidence.
// It contains metadata only; no Helm payload or Secret data is retained.
type HelmMutationPlan struct {
	SchemaVersion                     string                    `json:"schemaVersion"`
	Action                            capability.ActionName     `json:"action"`
	Namespace                         string                    `json:"namespace"`
	ReleaseName                       string                    `json:"releaseName"`
	ReleaseRevision                   uint32                    `json:"releaseRevision"`
	ReleaseStorageState               string                    `json:"releaseStorageState"`
	ReleaseStorageSecretName          string                    `json:"releaseStorageSecretName"`
	ReleaseStorageSecretUID           string                    `json:"releaseStorageSecretUid"`
	ReleaseStorageSecretRV            string                    `json:"releaseStorageSecretResourceVersion"`
	ReleaseStorageBaselineHash        string                    `json:"releaseStorageBaselineHash"`
	CurrentManifestDigest             string                    `json:"currentManifestDigest"`
	CurrentReleaseImmutableDigest     string                    `json:"currentReleaseImmutableDigest"`
	RollbackTargetRevision            uint32                    `json:"rollbackTargetRevision,omitempty"`
	RollbackTargetStorageSecretName   string                    `json:"rollbackTargetStorageSecretName,omitempty"`
	RollbackTargetStorageSecretUID    string                    `json:"rollbackTargetStorageSecretUid,omitempty"`
	RollbackTargetStorageSecretRV     string                    `json:"rollbackTargetStorageSecretResourceVersion,omitempty"`
	RollbackTargetStorageBaselineHash string                    `json:"rollbackTargetStorageBaselineHash,omitempty"`
	RollbackTargetManifestDigest      string                    `json:"rollbackTargetManifestDigest,omitempty"`
	RollbackTargetImmutableDigest     string                    `json:"rollbackTargetImmutableDigest,omitempty"`
	TargetLiveBaselineHash            string                    `json:"targetLiveBaselineHash"`
	LiveRemovalBaselineHash           string                    `json:"liveRemovalBaselineHash"`
	Targets                           []HelmMutationTargetEntry `json:"targets"`
	Entries                           []HelmMutationPlanEntry   `json:"entries"`
	PlanHash                          string                    `json:"planHash"`
}

type HelmMutationPlanRequest struct {
	Action          capability.ActionName
	Namespace       string
	ReleaseName     string
	InstallationUID string
	OwnershipEpoch  uint64
	Current         CurrentHelmReleaseEvidence
	Target          RenderedBundle
	TargetDisplay   RenderedBundle
}

type HelmMutationPlanner interface {
	PlanHelmMutation(context.Context, HelmMutationPlanRequest) (HelmMutationPlan, error)
	VerifyHelmMutation(context.Context, HelmMutationPlanRequest, HelmMutationPlan) error
}

// PlanHelmMutation verifies the current Helm Secret and live removal objects.
// Its receiver is the same sealed dynamic client used by ownership, baseline
// and server-side dry-run checks.
func (runtime *KubernetesPreflightRuntime) PlanHelmMutation(
	ctx context.Context,
	request HelmMutationPlanRequest,
) (HelmMutationPlan, error) {
	if runtime == nil || runtime.dynamic == nil || ctx == nil || !actionRequiresHelmMutationPlan(request.Action) ||
		!safeDNSSubdomain(strings.TrimSpace(request.Namespace)) || !safeDNSSubdomain(strings.TrimSpace(request.ReleaseName)) ||
		strings.TrimSpace(request.InstallationUID) == "" || request.OwnershipEpoch == 0 ||
		len(request.Current.Bundle.Hooks) != 0 || len(request.Target.Hooks) != 0 || len(request.TargetDisplay.Hooks) != 0 {
		return HelmMutationPlan{}, ErrHelmMutationPlanChanged
	}
	install := request.Action == capability.ActionInstallationInstall
	if install != (request.Current.Revision == 0) || install && (len(request.Current.Bundle.Objects()) != 0 || request.Current.Uninstall) {
		return HelmMutationPlan{}, ErrHelmMutationPlanChanged
	}
	var snapshot VerifiedHelmReleaseSnapshot
	storageState, storageName, storageBaseline := helmMutationStoragePresent, "", ""
	if install {
		storageState = helmMutationStorageAbsent
		storageName = fmt.Sprintf("sh.helm.release.v1.%s.v1", request.ReleaseName)
		var err error
		storageBaseline, err = runtime.verifyHelmStorageSecretAbsent(ctx, request.Namespace, storageName)
		if err != nil {
			return HelmMutationPlan{}, err
		}
	} else {
		var err error
		snapshot, err = VerifyHelmReleaseSnapshot(ctx, runtime, HelmReleaseSnapshotRequest{
			Namespace: request.Namespace, ReleaseName: request.ReleaseName, Revision: request.Current.Revision,
			InstallationUID: request.InstallationUID, OwnershipEpoch: request.OwnershipEpoch,
			ExpectedBundle: request.Current.Bundle, LegacyOwnership: request.Current.LegacyOwnership,
		})
		if err != nil {
			return HelmMutationPlan{}, err
		}
		storageName, storageBaseline = snapshot.SecretName, snapshot.StorageBaselineHash
	}
	var rollbackTargetSnapshot *VerifiedHelmReleaseSnapshot
	if request.Action == capability.ActionInstallationRollback {
		target := request.Current.NativeRollbackTarget
		if target == nil || target.Revision == 0 {
			return HelmMutationPlan{}, ErrHelmMutationPlanChanged
		}
		verified, verifyErr := VerifyHelmReleaseSnapshot(ctx, runtime, HelmReleaseSnapshotRequest{
			Namespace: request.Namespace, ReleaseName: request.ReleaseName, Revision: target.Revision,
			InstallationUID: request.InstallationUID, OwnershipEpoch: request.OwnershipEpoch,
			ExpectedBundle: target.Bundle, AllowedStatuses: []string{"deployed", "superseded"},
		})
		if verifyErr != nil {
			return HelmMutationPlan{}, verifyErr
		}
		rollbackTargetSnapshot = &verified
	}

	currentObjects := []RenderedObject(nil)
	if !install {
		currentObjects = request.Current.DisplayBundle.Objects()
		if request.Current.DisplayBundle.RendererVersion == "" {
			currentObjects = request.Current.Bundle.Objects()
		}
	}
	targetObjects := request.TargetDisplay.Objects()
	if request.TargetDisplay.RendererVersion == "" {
		targetObjects = request.Target.Objects()
	}
	if rollbackTargetSnapshot != nil && request.Current.NativeRollbackTarget != nil {
		targetObjects = request.Current.NativeRollbackTarget.DisplayBundle.Objects()
		if request.Current.NativeRollbackTarget.DisplayBundle.RendererVersion == "" {
			targetObjects = request.Current.NativeRollbackTarget.Bundle.Objects()
		}
	}
	if request.Current.Uninstall {
		targetObjects = nil
	}
	targets, err := runtime.observeHelmMutationTargets(ctx, request, targetObjects)
	if err != nil {
		return HelmMutationPlan{}, err
	}
	targetHash, err := helmMutationTargetBaselineHash(targets)
	if err != nil {
		return HelmMutationPlan{}, err
	}
	removed, err := currentMinusTargetObjects(currentObjects, targetObjects)
	if err != nil {
		return HelmMutationPlan{}, err
	}
	entries := make([]HelmMutationPlanEntry, 0, len(removed))
	for _, object := range removed {
		observation, observeErr := runtime.ObserveInNamespace(ctx, request.Namespace, object)
		if observeErr != nil || !observation.Exists {
			return HelmMutationPlan{}, ErrHelmMutationPlanChanged
		}
		mapping, mappingErr := runtime.Resolve(ctx, object.APIVersion, object.Kind)
		if mappingErr != nil || strings.TrimSpace(mapping.Resource) == "" {
			return HelmMutationPlan{}, ErrHelmMutationPlanChanged
		}
		if request.Current.LegacyOwnership {
			if !legacyHelmObjectMatchesRelease(observation.Live, request.ReleaseName, request.Namespace, mapping.Namespaced) {
				return HelmMutationPlan{}, ErrHelmMutationPlanChanged
			}
		} else if !observation.Owned {
			return HelmMutationPlan{}, ErrHelmMutationPlanChanged
		}
		live := &unstructured.Unstructured{Object: observation.Live}
		if live.GetUID() == "" || live.GetResourceVersion() == "" {
			return HelmMutationPlan{}, ErrHelmMutationPlanChanged
		}
		namespace := object.Namespace
		if mapping.Namespaced && namespace == "" {
			namespace = request.Namespace
		}
		if !mapping.Namespaced {
			namespace = ""
		}
		disposition := HelmMutationDispositionDelete
		if retainHelmMutationObject(object) {
			disposition = HelmMutationDispositionRetain
		}
		entries = append(entries, HelmMutationPlanEntry{
			APIVersion: object.APIVersion, Kind: object.Kind, Group: mapping.Group, Resource: mapping.Resource,
			Namespace: namespace, Name: object.Name, UID: string(live.GetUID()), ResourceVersion: live.GetResourceVersion(),
			Disposition: disposition,
		})
	}
	sort.Slice(entries, func(left, right int) bool {
		return mutationPlanEntryKey(entries[left]) < mutationPlanEntryKey(entries[right])
	})
	liveHash, err := helmMutationLiveBaselineHash(entries)
	if err != nil {
		return HelmMutationPlan{}, err
	}
	plan := HelmMutationPlan{
		SchemaVersion: helmMutationPlanSchema, Action: request.Action, Namespace: request.Namespace,
		ReleaseName: request.ReleaseName, ReleaseRevision: request.Current.Revision, ReleaseStorageState: storageState,
		ReleaseStorageSecretName: storageName, ReleaseStorageSecretUID: snapshot.SecretUID,
		ReleaseStorageSecretRV:     snapshot.SecretResourceVersion,
		ReleaseStorageBaselineHash: storageBaseline, CurrentManifestDigest: snapshot.ManifestDigest,
		CurrentReleaseImmutableDigest: snapshot.ImmutableContentDigest,
		TargetLiveBaselineHash:        targetHash, LiveRemovalBaselineHash: liveHash, Targets: targets, Entries: entries,
	}
	if rollbackTargetSnapshot != nil {
		plan.RollbackTargetRevision = rollbackTargetSnapshot.Revision
		plan.RollbackTargetStorageSecretName = rollbackTargetSnapshot.SecretName
		plan.RollbackTargetStorageSecretUID = rollbackTargetSnapshot.SecretUID
		plan.RollbackTargetStorageSecretRV = rollbackTargetSnapshot.SecretResourceVersion
		plan.RollbackTargetStorageBaselineHash = rollbackTargetSnapshot.StorageBaselineHash
		plan.RollbackTargetManifestDigest = rollbackTargetSnapshot.ManifestDigest
		plan.RollbackTargetImmutableDigest = rollbackTargetSnapshot.ImmutableContentDigest
	}
	plan.PlanHash, err = helmMutationPlanHash(plan)
	if err != nil {
		return HelmMutationPlan{}, err
	}
	return plan, nil
}

func (runtime *KubernetesPreflightRuntime) observeHelmMutationTargets(
	ctx context.Context,
	request HelmMutationPlanRequest,
	objects []RenderedObject,
) ([]HelmMutationTargetEntry, error) {
	targets := make([]HelmMutationTargetEntry, 0, len(objects))
	for _, object := range objects {
		observation, err := runtime.ObserveInNamespace(ctx, request.Namespace, object)
		if err != nil {
			return nil, ErrHelmMutationPlanChanged
		}
		mapping, err := runtime.Resolve(ctx, object.APIVersion, object.Kind)
		if err != nil || strings.TrimSpace(mapping.Resource) == "" {
			return nil, ErrHelmMutationPlanChanged
		}
		namespace := object.Namespace
		if mapping.Namespaced && namespace == "" {
			namespace = request.Namespace
		}
		if !mapping.Namespaced {
			namespace = ""
		}
		target := HelmMutationTargetEntry{
			APIVersion: object.APIVersion, Kind: object.Kind, Group: mapping.Group, Resource: mapping.Resource,
			Namespace: namespace, Name: object.Name, Phase: helmMutationTargetPhase(object), Exists: observation.Exists,
		}
		if observation.Exists {
			if request.Action == capability.ActionInstallationInstall {
				return nil, ErrHelmMutationPlanChanged
			}
			if request.Current.LegacyOwnership {
				if !legacyHelmObjectMatchesRelease(observation.Live, request.ReleaseName, request.Namespace, mapping.Namespaced) {
					return nil, ErrHelmMutationPlanChanged
				}
			} else if !observation.Owned {
				return nil, ErrHelmMutationPlanChanged
			}
			live := &unstructured.Unstructured{Object: observation.Live}
			if !safeOpaqueHelmMetadata(string(live.GetUID()), 253) ||
				!safeOpaqueHelmMetadata(live.GetResourceVersion(), 253) {
				return nil, ErrHelmMutationPlanChanged
			}
			target.UID, target.ResourceVersion = string(live.GetUID()), live.GetResourceVersion()
		}
		targets = append(targets, target)
	}
	sort.Slice(targets, func(left, right int) bool {
		return helmMutationTargetKey(targets[left]) < helmMutationTargetKey(targets[right])
	})
	for index := 1; index < len(targets); index++ {
		if helmMutationTargetKey(targets[index-1]) == helmMutationTargetKey(targets[index]) {
			return nil, ErrHelmMutationPlanChanged
		}
	}
	return targets, nil
}

func helmMutationTargetPhase(object RenderedObject) string {
	if object.CRD || object.Kind == "CustomResourceDefinition" {
		return helmMutationTargetPhaseCRD
	}
	if serverPrivateSecretMetadataTarget(object) {
		return helmMutationTargetPhaseSecret
	}
	return helmMutationTargetPhaseHelm
}

func (runtime *KubernetesPreflightRuntime) verifyHelmStorageSecretAbsent(
	ctx context.Context,
	namespace, name string,
) (string, error) {
	if runtime == nil || runtime.dynamic == nil || ctx == nil || !safeDNSSubdomain(namespace) || !safeDNSSubdomain(name) {
		return "", ErrHelmMutationPlanChanged
	}
	secret, err := runtime.dynamic.Resource(schema.GroupVersionResource{Version: "v1", Resource: "secrets"}).
		Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if secret != nil {
		delete(secret.Object, "data")
		delete(secret.Object, "stringData")
	}
	if err == nil || !apierrors.IsNotFound(err) {
		return "", ErrHelmMutationPlanChanged
	}
	payload, err := json.Marshal(struct {
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
		Exists    bool   `json:"exists"`
	}{Namespace: namespace, Name: name, Exists: false})
	if err != nil {
		return "", ErrHelmMutationPlanChanged
	}
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:]), nil
}

func (runtime *KubernetesPreflightRuntime) VerifyHelmMutation(
	ctx context.Context,
	request HelmMutationPlanRequest,
	expected HelmMutationPlan,
) error {
	if err := ValidateHelmMutationPlan(expected); err != nil {
		return err
	}
	actual, err := runtime.PlanHelmMutation(ctx, request)
	if err != nil {
		return err
	}
	left, leftErr := json.Marshal(actual)
	right, rightErr := json.Marshal(expected)
	if leftErr != nil || rightErr != nil || subtle.ConstantTimeCompare(left, right) != 1 {
		return ErrHelmMutationPlanChanged
	}
	return nil
}

func ValidateHelmMutationPlan(plan HelmMutationPlan) error {
	if plan.SchemaVersion != helmMutationPlanSchema || !actionRequiresHelmMutationPlan(plan.Action) ||
		!safeDNSSubdomain(plan.Namespace) || !safeDNSSubdomain(plan.ReleaseName) || !safeDNSSubdomain(plan.ReleaseStorageSecretName) ||
		!durableSHA256(plan.ReleaseStorageBaselineHash) ||
		!durableSHA256(plan.TargetLiveBaselineHash) || !durableSHA256(plan.LiveRemovalBaselineHash) || !durableSHA256(plan.PlanHash) {
		return ErrHelmMutationPlanChanged
	}
	if plan.Action == capability.ActionInstallationInstall {
		if plan.ReleaseRevision != 0 || plan.ReleaseStorageState != helmMutationStorageAbsent ||
			plan.ReleaseStorageSecretName != fmt.Sprintf("sh.helm.release.v1.%s.v1", plan.ReleaseName) ||
			plan.ReleaseStorageSecretUID != "" || plan.ReleaseStorageSecretRV != "" || plan.CurrentManifestDigest != "" ||
			plan.CurrentReleaseImmutableDigest != "" || len(plan.Entries) != 0 {
			return ErrHelmMutationPlanChanged
		}
	} else if plan.ReleaseRevision == 0 || plan.ReleaseStorageState != helmMutationStoragePresent ||
		plan.ReleaseStorageSecretName != fmt.Sprintf("sh.helm.release.v1.%s.v%d", plan.ReleaseName, plan.ReleaseRevision) ||
		!safeOpaqueHelmMetadata(plan.ReleaseStorageSecretUID, 253) || !safeOpaqueHelmMetadata(plan.ReleaseStorageSecretRV, 253) ||
		!durableSHA256(plan.CurrentManifestDigest) || !durableSHA256(plan.CurrentReleaseImmutableDigest) {
		return ErrHelmMutationPlanChanged
	}
	if plan.Action == capability.ActionInstallationRollback {
		if plan.RollbackTargetRevision == 0 || plan.RollbackTargetStorageSecretName != fmt.Sprintf("sh.helm.release.v1.%s.v%d", plan.ReleaseName, plan.RollbackTargetRevision) ||
			!safeDNSSubdomain(plan.RollbackTargetStorageSecretName) || !safeOpaqueHelmMetadata(plan.RollbackTargetStorageSecretUID, 253) ||
			!safeOpaqueHelmMetadata(plan.RollbackTargetStorageSecretRV, 253) ||
			!durableSHA256(plan.RollbackTargetStorageBaselineHash) || !durableSHA256(plan.RollbackTargetManifestDigest) ||
			!durableSHA256(plan.RollbackTargetImmutableDigest) {
			return ErrHelmMutationPlanChanged
		}
	} else if plan.RollbackTargetRevision != 0 || plan.RollbackTargetStorageSecretName != "" || plan.RollbackTargetStorageSecretUID != "" ||
		plan.RollbackTargetStorageSecretRV != "" || plan.RollbackTargetStorageBaselineHash != "" || plan.RollbackTargetManifestDigest != "" ||
		plan.RollbackTargetImmutableDigest != "" {
		return ErrHelmMutationPlanChanged
	}
	if !sort.SliceIsSorted(plan.Targets, func(left, right int) bool {
		return helmMutationTargetKey(plan.Targets[left]) < helmMutationTargetKey(plan.Targets[right])
	}) {
		return ErrHelmMutationPlanChanged
	}
	targetsSeen := make(map[string]struct{}, len(plan.Targets))
	for _, target := range plan.Targets {
		key := helmMutationTargetKey(target)
		groupVersion, err := schema.ParseGroupVersion(target.APIVersion)
		if _, duplicate := targetsSeen[key]; err != nil || duplicate || groupVersion.Group != target.Group ||
			!safeKubernetesKind(target.Kind) || !safeDNSSubdomain(target.Resource) ||
			(target.Namespace != "" && target.Namespace != plan.Namespace) || !safeDNSSubdomain(target.Name) ||
			(target.Phase != helmMutationTargetPhaseHelm && target.Phase != helmMutationTargetPhaseCRD && target.Phase != helmMutationTargetPhaseSecret) ||
			(plan.Action == capability.ActionInstallationInstall && target.Exists) ||
			(target.Exists && (!safeOpaqueHelmMetadata(target.UID, 253) || !safeOpaqueHelmMetadata(target.ResourceVersion, 253))) ||
			(!target.Exists && (target.UID != "" || target.ResourceVersion != "")) {
			return ErrHelmMutationPlanChanged
		}
		targetsSeen[key] = struct{}{}
	}
	targetHash, err := helmMutationTargetBaselineHash(plan.Targets)
	if err != nil || subtle.ConstantTimeCompare([]byte(targetHash), []byte(plan.TargetLiveBaselineHash)) != 1 {
		return ErrHelmMutationPlanChanged
	}
	if !sort.SliceIsSorted(plan.Entries, func(left, right int) bool {
		return mutationPlanEntryKey(plan.Entries[left]) < mutationPlanEntryKey(plan.Entries[right])
	}) {
		return ErrHelmMutationPlanChanged
	}
	seen := make(map[string]struct{}, len(plan.Entries))
	for _, entry := range plan.Entries {
		key := mutationPlanEntryKey(entry)
		groupVersion, versionErr := schema.ParseGroupVersion(entry.APIVersion)
		if _, duplicate := seen[key]; versionErr != nil || duplicate || groupVersion.Group != entry.Group ||
			!safeKubernetesKind(entry.Kind) || !safeDNSSubdomain(entry.Resource) ||
			(entry.Namespace != "" && entry.Namespace != plan.Namespace) || !safeDNSSubdomain(entry.Name) ||
			!safeOpaqueHelmMetadata(entry.UID, 253) || !safeOpaqueHelmMetadata(entry.ResourceVersion, 253) ||
			(entry.Disposition != HelmMutationDispositionDelete && entry.Disposition != HelmMutationDispositionRetain) ||
			strings.ContainsAny(entry.APIVersion+entry.Kind+entry.Group+entry.Resource+entry.Namespace+entry.Name+
				entry.UID+entry.ResourceVersion+string(entry.Disposition), "\x00\r\n") {
			return ErrHelmMutationPlanChanged
		}
		seen[key] = struct{}{}
	}
	liveHash, err := helmMutationLiveBaselineHash(plan.Entries)
	if err != nil || subtle.ConstantTimeCompare([]byte(liveHash), []byte(plan.LiveRemovalBaselineHash)) != 1 {
		return ErrHelmMutationPlanChanged
	}
	actualHash, err := helmMutationPlanHash(plan)
	if err != nil || subtle.ConstantTimeCompare([]byte(actualHash), []byte(plan.PlanHash)) != 1 {
		return ErrHelmMutationPlanChanged
	}
	return nil
}

func HelmMutationDeleteObjects(plan HelmMutationPlan, current RenderedBundle) ([]RenderedObject, error) {
	if err := ValidateHelmMutationPlan(plan); err != nil {
		return nil, err
	}
	byIdentity := make(map[string]RenderedObject, len(current.Objects()))
	for _, object := range current.Objects() {
		byIdentity[effectiveMutationIdentity(object)] = object
	}
	result := make([]RenderedObject, 0, len(plan.Entries))
	for _, entry := range plan.Entries {
		if entry.Disposition != HelmMutationDispositionDelete {
			continue
		}
		object, found := byIdentity[mutationPlanEntryObjectKey(entry)]
		if !found {
			return nil, ErrHelmMutationPlanChanged
		}
		result = append(result, object)
	}
	return result, nil
}

// HelmReleaseSecretReader transfers ownership of ReleaseData to the caller;
// VerifyHelmReleaseSnapshot always zeroes it before returning. Implementations
// must not log the Secret or its data on any error path.
type HelmReleaseSecretReader interface {
	ReadHelmReleaseSecret(context.Context, string, string) (HelmReleaseSecret, error)
}

type HelmReleaseSecret struct {
	Name            string
	Namespace       string
	UID             string
	ResourceVersion string
	Type            string
	Labels          map[string]string
	ReleaseData     []byte
}

// HelmReleaseSnapshotVerifier applies independent compressed, uncompressed,
// manifest and structural limits. Reader ownership is explicit: ReleaseData
// is always wiped by Verify, including every rejected-input path.
type HelmReleaseSnapshotVerifier struct {
	Reader               HelmReleaseSecretReader
	MaxCompressedBytes   int
	MaxUncompressedBytes int
	MaxManifestBytes     int
	MaxObjects           int
	MaxYAMLNodes         int
	MaxDocumentDepth     int
	MaxJSONTokens        int
}

type HelmReleaseSnapshotRequest struct {
	Namespace                     string
	ReleaseName                   string
	Revision                      uint32
	InstallationUID               string
	OwnershipEpoch                uint64
	ExpectedBundle                RenderedBundle
	LegacyOwnership               bool
	AllowedStatuses               []string
	ExpectedSecretUID             string
	ExpectedSecretResourceVersion string
}

type HelmReleaseInventoryItem struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace,omitempty"`
	Name       string `json:"name"`
	Phase      string `json:"phase"`
}

type VerifiedHelmReleaseSnapshot struct {
	SecretName             string
	Namespace              string
	SecretUID              string
	SecretResourceVersion  string
	SecretType             string
	ReleaseName            string
	Revision               uint32
	Status                 string
	LabelsDigest           string
	ManifestDigest         string
	ContentDigest          string
	ImmutableContentDigest string
	StorageBaselineHash    string
	Inventory              []HelmReleaseInventoryItem
}

func (runtime *KubernetesPreflightRuntime) ReadHelmReleaseSecret(
	ctx context.Context,
	namespace, secretName string,
) (HelmReleaseSecret, error) {
	if runtime == nil || runtime.dynamic == nil || ctx == nil || !safeDNSSubdomain(namespace) || !safeDNSSubdomain(secretName) {
		return HelmReleaseSecret{}, ErrHelmMutationPlanChanged
	}
	secret, err := runtime.dynamic.Resource(schema.GroupVersionResource{Version: "v1", Resource: "secrets"}).
		Namespace(namespace).Get(ctx, secretName, metav1.GetOptions{})
	if err != nil || secret == nil {
		return HelmReleaseSecret{}, ErrHelmMutationPlanChanged
	}
	defer func() {
		delete(secret.Object, "data")
		delete(secret.Object, "stringData")
	}()
	if secret.GetAPIVersion() != "v1" || secret.GetKind() != "Secret" {
		return HelmReleaseSecret{}, ErrHelmMutationPlanChanged
	}
	if _, present := secret.Object["stringData"]; present {
		return HelmReleaseSecret{}, ErrHelmMutationPlanChanged
	}
	typeName, typeFound, typeErr := unstructured.NestedString(secret.Object, "type")
	data, dataFound, dataErr := unstructured.NestedMap(secret.Object, "data")
	encoded, encodedIsString := data["release"].(string)
	if typeErr != nil || !typeFound || dataErr != nil || !dataFound || len(data) != 1 || !encodedIsString || encoded == "" ||
		secret.GetName() != secretName || secret.GetNamespace() != namespace ||
		!safeOpaqueHelmMetadata(string(secret.GetUID()), 253) || !safeOpaqueHelmMetadata(secret.GetResourceVersion(), 253) ||
		!safeHelmMetadataMap(secret.GetLabels()) {
		return HelmReleaseSecret{}, ErrHelmMutationPlanChanged
	}
	encodedBytes := []byte(encoded)
	encoded = ""
	defer zeroBytes(encodedBytes)
	kubernetesDecoded, err := decodeBase64Bounded(encodedBytes, defaultMaximumHelmReleaseEncodedBytes)
	if err != nil {
		return HelmReleaseSecret{}, ErrHelmMutationPlanChanged
	}
	return HelmReleaseSecret{
		Name: secret.GetName(), Namespace: secret.GetNamespace(), UID: string(secret.GetUID()),
		ResourceVersion: secret.GetResourceVersion(), Type: typeName, Labels: cloneStringMap(secret.GetLabels()),
		ReleaseData: kubernetesDecoded,
	}, nil
}

func VerifyHelmReleaseSnapshot(
	ctx context.Context,
	reader HelmReleaseSecretReader,
	request HelmReleaseSnapshotRequest,
) (VerifiedHelmReleaseSnapshot, error) {
	return (HelmReleaseSnapshotVerifier{Reader: reader}).Verify(ctx, request)
}

// VerifyHelmReleaseSnapshot exposes only sanitized metadata and digests to
// service-layer migration code; raw Secret payload ownership never crosses
// the lifecycle boundary.
func (runtime *KubernetesPreflightRuntime) VerifyHelmReleaseSnapshot(
	ctx context.Context,
	request HelmReleaseSnapshotRequest,
) (VerifiedHelmReleaseSnapshot, error) {
	return (HelmReleaseSnapshotVerifier{Reader: runtime}).Verify(ctx, request)
}

func (verifier HelmReleaseSnapshotVerifier) Verify(
	ctx context.Context,
	request HelmReleaseSnapshotRequest,
) (VerifiedHelmReleaseSnapshot, error) {
	verifier = verifier.withDefaults()
	if verifier.Reader == nil || ctx == nil || !safeDNSSubdomain(request.Namespace) || !safeDNSSubdomain(request.ReleaseName) ||
		request.Revision == 0 || !safeOpaqueHelmMetadata(request.InstallationUID, 253) || request.OwnershipEpoch == 0 ||
		(request.ExpectedSecretUID != "" && !safeOpaqueHelmMetadata(request.ExpectedSecretUID, 253)) ||
		(request.ExpectedSecretResourceVersion != "" && !safeOpaqueHelmMetadata(request.ExpectedSecretResourceVersion, 253)) ||
		len(request.ExpectedBundle.Regular) == 0 || len(request.ExpectedBundle.Hooks) != 0 ||
		len(request.ExpectedBundle.Regular) > verifier.MaxObjects || !validSnapshotStatuses(request.AllowedStatuses) {
		return VerifiedHelmReleaseSnapshot{}, ErrHelmMutationPlanChanged
	}
	if err := validateExpectedHelmReleaseBundle(request.ExpectedBundle, request.Namespace); err != nil {
		return VerifiedHelmReleaseSnapshot{}, err
	}
	secretName := fmt.Sprintf("sh.helm.release.v1.%s.v%d", request.ReleaseName, request.Revision)
	secret, err := verifier.Reader.ReadHelmReleaseSecret(ctx, request.Namespace, secretName)
	if err != nil {
		return VerifiedHelmReleaseSnapshot{}, ErrHelmMutationPlanChanged
	}
	defer zeroBytes(secret.ReleaseData)
	allowedStatuses := request.AllowedStatuses
	if len(allowedStatuses) == 0 {
		allowedStatuses = []string{"deployed"}
	}
	statusAllowed := false
	for _, status := range allowedStatuses {
		if status == secret.Labels["status"] && (status == "deployed" || status == "superseded") {
			statusAllowed = true
		}
	}
	storedVersion, versionErr := strconv.ParseUint(secret.Labels["version"], 10, 32)
	if versionErr != nil || storedVersion != uint64(request.Revision) || secret.Name != secretName || secret.Namespace != request.Namespace ||
		!safeOpaqueHelmMetadata(secret.UID, 253) || !safeOpaqueHelmMetadata(secret.ResourceVersion, 253) ||
		(request.ExpectedSecretUID != "" && secret.UID != request.ExpectedSecretUID) ||
		(request.ExpectedSecretResourceVersion != "" && secret.ResourceVersion != request.ExpectedSecretResourceVersion) ||
		!safeHelmMetadataMap(secret.Labels) || secret.Labels["owner"] != "helm" ||
		secret.Labels["name"] != request.ReleaseName || !statusAllowed || secret.Type != "helm.sh/release.v1" {
		return VerifiedHelmReleaseSnapshot{}, ErrHelmMutationPlanChanged
	}
	helmDecoded, err := decodeBase64Bounded(secret.ReleaseData, verifier.MaxCompressedBytes)
	if err != nil {
		return VerifiedHelmReleaseSnapshot{}, ErrHelmMutationPlanChanged
	}
	defer zeroBytes(helmDecoded)
	releaseJSON, err := gunzipHelmReleaseBounded(helmDecoded, verifier.MaxUncompressedBytes)
	if err != nil {
		return VerifiedHelmReleaseSnapshot{}, ErrHelmMutationPlanChanged
	}
	defer zeroBytes(releaseJSON)
	if rejectDuplicateJSONKeysBounded(releaseJSON, verifier.MaxDocumentDepth, verifier.MaxJSONTokens) != nil {
		return VerifiedHelmReleaseSnapshot{}, ErrHelmMutationPlanChanged
	}
	immutableContentDigest, err := helmReleaseImmutableContentDigest(releaseJSON)
	if err != nil {
		return VerifiedHelmReleaseSnapshot{}, ErrHelmMutationPlanChanged
	}
	var record struct {
		Name      json.RawMessage `json:"name"`
		Namespace json.RawMessage `json:"namespace"`
		Version   json.RawMessage `json:"version"`
		Manifest  json.RawMessage `json:"manifest"`
		Info      json.RawMessage `json:"info"`
	}
	defer func() {
		zeroBytes(record.Name)
		zeroBytes(record.Namespace)
		zeroBytes(record.Version)
		zeroBytes(record.Manifest)
		zeroBytes(record.Info)
	}()
	decoder := json.NewDecoder(bytes.NewReader(releaseJSON))
	if decoder.Decode(&record) != nil || decoder.Decode(new(any)) != io.EOF {
		return VerifiedHelmReleaseSnapshot{}, ErrHelmMutationPlanChanged
	}
	recordName, nameErr := decodeJSONStringBytes(record.Name, 253)
	recordNamespace, namespaceErr := decodeJSONStringBytes(record.Namespace, 253)
	defer zeroBytes(recordName)
	defer zeroBytes(recordNamespace)
	version, versionErr := parseStrictJSONUint32(record.Version)
	var info struct {
		Status json.RawMessage `json:"status"`
	}
	if json.Unmarshal(record.Info, &info) != nil {
		return VerifiedHelmReleaseSnapshot{}, ErrHelmMutationPlanChanged
	}
	defer zeroBytes(info.Status)
	recordStatus, statusErr := decodeJSONStringBytes(info.Status, 32)
	defer zeroBytes(recordStatus)
	if nameErr != nil || namespaceErr != nil || versionErr != nil || statusErr != nil ||
		!bytes.Equal(recordName, []byte(request.ReleaseName)) || !bytes.Equal(recordNamespace, []byte(request.Namespace)) ||
		version != request.Revision || !bytes.Equal(recordStatus, []byte(secret.Labels["status"])) {
		return VerifiedHelmReleaseSnapshot{}, ErrHelmMutationPlanChanged
	}
	manifest, err := decodeJSONStringBytes(record.Manifest, verifier.MaxManifestBytes)
	if err != nil || len(bytes.TrimSpace(manifest)) == 0 {
		zeroBytes(manifest)
		return VerifiedHelmReleaseSnapshot{}, ErrHelmMutationPlanChanged
	}
	defer zeroBytes(manifest)
	objects, err := decodeRawStoredHelmManifestBounded(
		manifest, request.Namespace, verifier.MaxObjects, verifier.MaxYAMLNodes, verifier.MaxDocumentDepth,
	)
	if err != nil {
		return VerifiedHelmReleaseSnapshot{}, err
	}
	defer clearRenderedObjects(objects)
	planRequest := HelmMutationPlanRequest{
		Namespace: request.Namespace, ReleaseName: request.ReleaseName, InstallationUID: request.InstallationUID,
		OwnershipEpoch: request.OwnershipEpoch, Current: CurrentHelmReleaseEvidence{LegacyOwnership: request.LegacyOwnership},
	}
	if err := validateCurrentStoredHelmManifest(objects, request.ExpectedBundle.Regular, planRequest); err != nil {
		return VerifiedHelmReleaseSnapshot{}, err
	}
	canonicalObjects := canonicalObjectSetBytes(objects)
	manifestDigest := sha256.Sum256(canonicalObjects)
	zeroBytes(canonicalObjects)
	contentDigest := sha256.Sum256(releaseJSON)
	inventory := make([]HelmReleaseInventoryItem, len(objects))
	for index := range objects {
		inventory[index] = HelmReleaseInventoryItem{
			APIVersion: objects[index].APIVersion, Kind: objects[index].Kind, Namespace: objects[index].Namespace,
			Name: objects[index].Name, Phase: "regular",
		}
	}
	labelsJSON, err := json.Marshal(secret.Labels)
	if err != nil {
		return VerifiedHelmReleaseSnapshot{}, ErrHelmMutationPlanChanged
	}
	labelsDigestBytes := sha256.Sum256(labelsJSON)
	zeroBytes(labelsJSON)
	labelsDigest := hex.EncodeToString(labelsDigestBytes[:])
	storageRecord := struct {
		Name            string `json:"name"`
		Namespace       string `json:"namespace"`
		UID             string `json:"uid"`
		ResourceVersion string `json:"resourceVersion"`
		ReleaseName     string `json:"releaseName"`
		Status          string `json:"status"`
		StorageType     string `json:"storageType"`
		Version         uint32 `json:"version"`
		ManifestDigest  string `json:"manifestDigest"`
		ContentDigest   string `json:"contentDigest"`
		LabelsDigest    string `json:"labelsDigest"`
	}{
		Name: secretName, Namespace: request.Namespace, UID: secret.UID, ResourceVersion: secret.ResourceVersion,
		ReleaseName: request.ReleaseName, Status: secret.Labels["status"], StorageType: secret.Type, Version: request.Revision,
		ManifestDigest: hex.EncodeToString(manifestDigest[:]),
		ContentDigest:  hex.EncodeToString(contentDigest[:]),
		LabelsDigest:   labelsDigest,
	}
	storageJSON, err := json.Marshal(storageRecord)
	if err != nil {
		return VerifiedHelmReleaseSnapshot{}, ErrHelmMutationPlanChanged
	}
	storageDigest := sha256.Sum256(storageJSON)
	return VerifiedHelmReleaseSnapshot{
		SecretName: secretName, Namespace: request.Namespace, SecretUID: secret.UID, SecretResourceVersion: secret.ResourceVersion,
		SecretType: secret.Type, ReleaseName: request.ReleaseName, Revision: request.Revision, Status: secret.Labels["status"], LabelsDigest: labelsDigest,
		ManifestDigest: storageRecord.ManifestDigest, ContentDigest: storageRecord.ContentDigest,
		ImmutableContentDigest: immutableContentDigest,
		StorageBaselineHash:    hex.EncodeToString(storageDigest[:]), Inventory: inventory,
	}, nil
}

func validateExpectedHelmReleaseBundle(bundle RenderedBundle, namespace string) error {
	seen := make(map[string]struct{}, len(bundle.Regular))
	for _, object := range bundle.Regular {
		if object.Object == nil || len(object.Canonical) == 0 || object.CRD || object.Hook || object.Kind == "Secret" ||
			!safeKubernetesAPIVersion(object.APIVersion) || !safeKubernetesKind(object.Kind) || !safeDNSSubdomain(object.Name) ||
			(object.Namespace != "" && object.Namespace != namespace) {
			return ErrHelmMutationPlanChanged
		}
		resource := &unstructured.Unstructured{Object: object.Object}
		if resource.GetAPIVersion() != object.APIVersion || resource.GetKind() != object.Kind ||
			resource.GetName() != object.Name || resource.GetNamespace() != object.Namespace {
			return ErrHelmMutationPlanChanged
		}
		canonical, err := json.Marshal(object.Object)
		if err != nil || !bytes.Equal(canonical, object.Canonical) {
			zeroBytes(canonical)
			return ErrHelmMutationPlanChanged
		}
		zeroBytes(canonical)
		identity := effectiveMutationIdentity(object)
		if _, duplicate := seen[identity]; duplicate {
			return ErrHelmMutationPlanChanged
		}
		seen[identity] = struct{}{}
	}
	return nil
}

func (verifier HelmReleaseSnapshotVerifier) withDefaults() HelmReleaseSnapshotVerifier {
	if verifier.MaxCompressedBytes <= 0 {
		verifier.MaxCompressedBytes = defaultMaximumHelmReleaseCompressedBytes
	}
	if verifier.MaxUncompressedBytes <= 0 {
		verifier.MaxUncompressedBytes = defaultMaximumHelmReleaseUncompressedBytes
	}
	if verifier.MaxManifestBytes <= 0 {
		verifier.MaxManifestBytes = defaultMaximumHelmReleaseManifestBytes
	}
	if verifier.MaxObjects <= 0 {
		verifier.MaxObjects = defaultMaximumHelmReleaseObjects
	}
	if verifier.MaxYAMLNodes <= 0 {
		verifier.MaxYAMLNodes = defaultMaximumHelmReleaseYAMLNodes
	}
	if verifier.MaxDocumentDepth <= 0 {
		verifier.MaxDocumentDepth = defaultMaximumHelmReleaseDocumentDepth
	}
	if verifier.MaxJSONTokens <= 0 {
		verifier.MaxJSONTokens = defaultMaximumHelmReleaseJSONTokens
	}
	return verifier
}

func parseStrictJSONUint32(raw []byte) (uint32, error) {
	if len(raw) == 0 || len(raw) > 10 || raw[0] == '0' && len(raw) != 1 {
		return 0, ErrHelmMutationPlanChanged
	}
	for _, character := range raw {
		if character < '0' || character > '9' {
			return 0, ErrHelmMutationPlanChanged
		}
	}
	value, err := strconv.ParseUint(string(raw), 10, 32)
	if err != nil || value == 0 {
		return 0, ErrHelmMutationPlanChanged
	}
	return uint32(value), nil
}

// decodeJSONStringBytes avoids retaining Helm Manifest as an immutable Go
// string. The returned caller-owned buffer can be wiped after parsing.
func decodeJSONStringBytes(raw []byte, maximum int) ([]byte, error) {
	if maximum <= 0 || len(raw) < 2 || raw[0] != '"' || raw[len(raw)-1] != '"' || len(raw) > maximum*6+2 {
		return nil, ErrHelmMutationPlanChanged
	}
	result := make([]byte, 0, min(len(raw)-2, maximum))
	for index := 1; index < len(raw)-1; {
		character := raw[index]
		if character == '\\' {
			index++
			if index >= len(raw)-1 {
				zeroBytes(result)
				return nil, ErrHelmMutationPlanChanged
			}
			switch raw[index] {
			case '"', '\\', '/':
				result = append(result, raw[index])
				index++
			case 'b':
				result = append(result, '\b')
				index++
			case 'f':
				result = append(result, '\f')
				index++
			case 'n':
				result = append(result, '\n')
				index++
			case 'r':
				result = append(result, '\r')
				index++
			case 't':
				result = append(result, '\t')
				index++
			case 'u':
				runeValue, next, err := decodeJSONUnicodeEscape(raw, index)
				if err != nil {
					zeroBytes(result)
					return nil, ErrHelmMutationPlanChanged
				}
				result = utf8.AppendRune(result, runeValue)
				index = next
			default:
				zeroBytes(result)
				return nil, ErrHelmMutationPlanChanged
			}
		} else {
			if character < 0x20 {
				zeroBytes(result)
				return nil, ErrHelmMutationPlanChanged
			}
			if character < utf8.RuneSelf {
				result = append(result, character)
				index++
			} else {
				runeValue, width := utf8.DecodeRune(raw[index : len(raw)-1])
				if runeValue == utf8.RuneError && width == 1 {
					zeroBytes(result)
					return nil, ErrHelmMutationPlanChanged
				}
				result = utf8.AppendRune(result, runeValue)
				index += width
			}
		}
		if len(result) > maximum {
			zeroBytes(result)
			return nil, ErrHelmMutationPlanChanged
		}
	}
	return result, nil
}

func decodeJSONUnicodeEscape(raw []byte, uIndex int) (rune, int, error) {
	if uIndex+5 > len(raw)-1 {
		return 0, 0, ErrHelmMutationPlanChanged
	}
	first, ok := decodeFourJSONHex(raw[uIndex+1 : uIndex+5])
	if !ok || first >= 0xdc00 && first <= 0xdfff {
		return 0, 0, ErrHelmMutationPlanChanged
	}
	next := uIndex + 5
	if first < 0xd800 || first > 0xdbff {
		return rune(first), next, nil
	}
	if next+6 > len(raw)-1 || raw[next] != '\\' || raw[next+1] != 'u' {
		return 0, 0, ErrHelmMutationPlanChanged
	}
	second, ok := decodeFourJSONHex(raw[next+2 : next+6])
	if !ok || second < 0xdc00 || second > 0xdfff {
		return 0, 0, ErrHelmMutationPlanChanged
	}
	return rune(0x10000 + (first-0xd800)<<10 + second - 0xdc00), next + 6, nil
}

func decodeFourJSONHex(raw []byte) (uint32, bool) {
	if len(raw) != 4 {
		return 0, false
	}
	var result uint32
	for _, character := range raw {
		result <<= 4
		switch {
		case character >= '0' && character <= '9':
			result += uint32(character - '0')
		case character >= 'a' && character <= 'f':
			result += uint32(character-'a') + 10
		case character >= 'A' && character <= 'F':
			result += uint32(character-'A') + 10
		default:
			return 0, false
		}
	}
	return result, true
}

func decodeBase64Bounded(value []byte, maximum int) ([]byte, error) {
	if len(value) == 0 || bytes.IndexFunc(value, func(character rune) bool {
		return character == '\r' || character == '\n' || character == '\t' || character == ' '
	}) >= 0 || len(value) > base64.StdEncoding.EncodedLen(maximum)+4 {
		return nil, ErrHelmMutationPlanChanged
	}
	decoded := make([]byte, base64.StdEncoding.DecodedLen(len(value)))
	n, err := base64.StdEncoding.Strict().Decode(decoded, value)
	if err != nil || n == 0 || n > maximum {
		zeroBytes(decoded)
		return nil, ErrHelmMutationPlanChanged
	}
	return decoded[:n], nil
}

func gunzipHelmReleaseBounded(value []byte, maximum int) ([]byte, error) {
	if len(value) < 3 || !bytes.Equal(value[:3], []byte{0x1f, 0x8b, 0x08}) {
		if len(value) > maximum {
			return nil, ErrHelmMutationPlanChanged
		}
		return append([]byte(nil), value...), nil
	}
	compressed := bytes.NewReader(value)
	reader, err := gzip.NewReader(compressed)
	if err != nil {
		return nil, err
	}
	reader.Multistream(false)
	result, err := io.ReadAll(io.LimitReader(reader, int64(maximum+1)))
	closeErr := reader.Close()
	if err != nil || closeErr != nil || compressed.Len() != 0 || len(result) == 0 || len(result) > maximum {
		zeroBytes(result)
		return nil, ErrHelmMutationPlanChanged
	}
	return result, nil
}

func decodeRawStoredHelmManifest(manifest []byte, namespace string) ([]RenderedObject, error) {
	return decodeRawStoredHelmManifestBounded(
		manifest, namespace, defaultMaximumHelmReleaseObjects,
		defaultMaximumHelmReleaseYAMLNodes, defaultMaximumHelmReleaseDocumentDepth,
	)
}

func decodeRawStoredHelmManifestBounded(
	manifest []byte,
	namespace string,
	maximumObjects int,
	maximumNodes int,
	maximumDepth int,
) ([]RenderedObject, error) {
	if len(manifest) == 0 || len(manifest) > defaultMaximumHelmReleaseUncompressedBytes ||
		!safeDNSSubdomain(namespace) || maximumObjects <= 0 || maximumNodes <= 0 || maximumDepth <= 0 {
		return nil, ErrHelmMutationPlanChanged
	}
	decoder := yaml.NewDecoder(bytes.NewReader(manifest))
	objects := []RenderedObject{}
	nodes := 0
	succeeded := false
	defer func() {
		if !succeeded {
			clearRenderedObjects(objects)
		}
	}()
	for document := 1; ; document++ {
		var node yaml.Node
		err := decoder.Decode(&node)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, ErrHelmMutationPlanChanged
		}
		if len(node.Content) == 0 || (len(node.Content) == 1 && node.Content[0].Tag == "!!null") {
			clearYAMLNode(&node)
			continue
		}
		if validateSafeHelmYAMLNode(&node, 0, maximumDepth, &nodes, maximumNodes) != nil {
			clearYAMLNode(&node)
			return nil, ErrHelmMutationPlanChanged
		}
		object := map[string]interface{}{}
		if node.Decode(&object) != nil {
			clearYAMLNode(&node)
			return nil, ErrHelmMutationPlanChanged
		}
		clearYAMLNode(&node)
		resource := &unstructured.Unstructured{Object: object}
		annotations := resource.GetAnnotations()
		_, hookAnnotationPresent := annotations["helm.sh/hook"]
		if resource.GetAPIVersion() == "" || resource.GetKind() == "" || resource.GetName() == "" ||
			resource.GetKind() == "Secret" || resource.GetKind() == "CustomResourceDefinition" || resource.IsList() ||
			!safeKubernetesAPIVersion(resource.GetAPIVersion()) || !safeKubernetesKind(resource.GetKind()) ||
			!safeDNSSubdomain(resource.GetName()) || (resource.GetNamespace() != "" && resource.GetNamespace() != namespace) ||
			strings.ContainsAny(resource.GetAPIVersion()+resource.GetKind()+resource.GetNamespace()+resource.GetName(), "\x00\r\n") ||
			hookAnnotationPresent {
			clearJSONValue(object)
			return nil, ErrHelmMutationPlanChanged
		}
		canonical, marshalErr := json.Marshal(resource.Object)
		if marshalErr != nil {
			clearJSONValue(object)
			return nil, ErrHelmMutationPlanChanged
		}
		objects = append(objects, RenderedObject{
			Source: "helm-storage", APIVersion: resource.GetAPIVersion(), Kind: resource.GetKind(), Namespace: resource.GetNamespace(),
			Name: resource.GetName(), Object: resource.Object, Canonical: canonical,
			CRD: resource.GetKind() == "CustomResourceDefinition",
		})
		if len(objects) > maximumObjects {
			clearRenderedObjects(objects)
			return nil, ErrHelmMutationPlanChanged
		}
	}
	if len(objects) == 0 {
		return nil, ErrHelmMutationPlanChanged
	}
	sort.Slice(objects, func(left, right int) bool {
		return effectiveMutationIdentity(objects[left]) < effectiveMutationIdentity(objects[right])
	})
	for index := 1; index < len(objects); index++ {
		if effectiveMutationIdentity(objects[index-1]) == effectiveMutationIdentity(objects[index]) {
			return nil, ErrHelmMutationPlanChanged
		}
	}
	succeeded = true
	return objects, nil
}

func validateCurrentStoredHelmManifest(actual, expected []RenderedObject, request HelmMutationPlanRequest) error {
	if len(actual) != len(expected) || len(actual) == 0 {
		return ErrHelmMutationPlanChanged
	}
	actual = append([]RenderedObject(nil), actual...)
	expected = append([]RenderedObject(nil), expected...)
	sort.Slice(actual, func(left, right int) bool {
		return effectiveMutationIdentity(actual[left]) < effectiveMutationIdentity(actual[right])
	})
	sort.Slice(expected, func(left, right int) bool {
		return effectiveMutationIdentity(expected[left]) < effectiveMutationIdentity(expected[right])
	})
	for index := range expected {
		if effectiveMutationIdentity(actual[index]) != effectiveMutationIdentity(expected[index]) {
			return ErrHelmMutationPlanChanged
		}
		if actual[index].Namespace != "" && actual[index].Namespace != request.Namespace {
			return ErrHelmMutationPlanChanged
		}
		left, right := actual[index].Object, expected[index].Object
		clearLeft, clearRight := false, false
		if request.Current.LegacyOwnership {
			// Helm stores the post-rendered manifest before the guarded transport
			// adds Helm's live-object ownership metadata. Therefore those markers
			// may be absent from storage even though the corresponding live object
			// is correctly owned. If the immutable stored manifest does contain
			// them they must not contradict this release; live ownership is checked
			// separately by preflight and again at every migration guard boundary.
			if !legacyStoredHelmMetadataCompatible(actual[index].Object, request.ReleaseName, request.Namespace) {
				return ErrHelmMutationPlanChanged
			}
			left, right = stripCapabilityOwnershipAnnotations(left), stripCapabilityOwnershipAnnotations(right)
			clearLeft, clearRight = true, true
		} else if !objectHasOwnership(actual[index], request.InstallationUID, request.OwnershipEpoch) {
			return ErrHelmMutationPlanChanged
		}
		leftJSON, leftErr := json.Marshal(left)
		rightJSON, rightErr := json.Marshal(right)
		if clearLeft {
			clearJSONValue(left)
		}
		if clearRight {
			clearJSONValue(right)
		}
		if leftErr != nil || rightErr != nil || subtle.ConstantTimeCompare(leftJSON, rightJSON) != 1 {
			zeroBytes(leftJSON)
			zeroBytes(rightJSON)
			return ErrHelmMutationPlanChanged
		}
		zeroBytes(leftJSON)
		zeroBytes(rightJSON)
	}
	return nil
}

func legacyStoredHelmMetadataCompatible(object map[string]interface{}, releaseName, namespace string) bool {
	resource := &unstructured.Unstructured{Object: object}
	annotations, labels := resource.GetAnnotations(), resource.GetLabels()
	storedRelease, hasRelease := annotations["meta.helm.sh/release-name"]
	storedNamespace, hasNamespace := annotations["meta.helm.sh/release-namespace"]
	if hasRelease != hasNamespace || hasRelease && (storedRelease != releaseName || storedNamespace != namespace) {
		return false
	}
	if managedBy, present := labels["app.kubernetes.io/managed-by"]; present && managedBy != "Helm" {
		return false
	}
	return true
}

func stripCapabilityOwnershipAnnotations(object map[string]interface{}) map[string]interface{} {
	result := deepCopyJSONMap(object)
	metadata, found, _ := unstructured.NestedMap(result, "metadata")
	if !found {
		return result
	}
	annotations, _, _ := unstructured.NestedStringMap(metadata, "annotations")
	delete(annotations, AnnotationInstallationUID)
	delete(annotations, AnnotationOwnershipEpoch)
	if len(annotations) == 0 {
		delete(metadata, "annotations")
	} else {
		_ = unstructured.SetNestedStringMap(metadata, annotations, "annotations")
	}
	_ = unstructured.SetNestedMap(result, metadata, "metadata")
	return result
}

func objectHasOwnership(object RenderedObject, installationUID string, epoch uint64) bool {
	resource := &unstructured.Unstructured{Object: object.Object}
	annotations := resource.GetAnnotations()
	return annotations[AnnotationInstallationUID] == installationUID &&
		annotations[AnnotationOwnershipEpoch] == strconv.FormatUint(epoch, 10)
}

func currentMinusTargetObjects(current, target []RenderedObject) ([]RenderedObject, error) {
	targets := make(map[string]struct{}, len(target))
	for _, object := range target {
		key := effectiveMutationIdentity(object)
		if key == "" {
			return nil, ErrHelmMutationPlanChanged
		}
		if _, duplicate := targets[key]; duplicate {
			return nil, ErrHelmMutationPlanChanged
		}
		targets[key] = struct{}{}
	}
	removed := make([]RenderedObject, 0)
	seen := make(map[string]struct{}, len(current))
	for _, object := range current {
		key := effectiveMutationIdentity(object)
		if key == "" {
			return nil, ErrHelmMutationPlanChanged
		}
		if _, duplicate := seen[key]; duplicate {
			return nil, ErrHelmMutationPlanChanged
		}
		seen[key] = struct{}{}
		if _, remains := targets[key]; !remains {
			removed = append(removed, object)
		}
	}
	sort.Slice(removed, func(left, right int) bool {
		return effectiveMutationIdentity(removed[left]) < effectiveMutationIdentity(removed[right])
	})
	return removed, nil
}

func retainHelmMutationObject(object RenderedObject) bool {
	if strings.EqualFold(objectAnnotation(object, AnnotationResourcePolicy), ResourcePolicyKeep) {
		return true
	}
	switch object.Kind {
	case "PersistentVolumeClaim", "CustomResourceDefinition", "Namespace", "Secret":
		return true
	case "Role", "RoleBinding", "ClusterRole", "ClusterRoleBinding":
		return strings.EqualFold(objectAnnotation(object, AnnotationSharedRBAC), "true")
	default:
		return false
	}
}

func effectiveMutationIdentity(object RenderedObject) string {
	if strings.TrimSpace(object.APIVersion) == "" || strings.TrimSpace(object.Kind) == "" || strings.TrimSpace(object.Name) == "" {
		return ""
	}
	return strings.Join([]string{object.APIVersion, object.Kind, object.Namespace, object.Name}, "\x00")
}

func mutationPlanEntryObjectKey(entry HelmMutationPlanEntry) string {
	return strings.Join([]string{entry.APIVersion, entry.Kind, entry.Namespace, entry.Name}, "\x00")
}

func mutationPlanEntryKey(entry HelmMutationPlanEntry) string {
	return strings.Join([]string{entry.Group, entry.Resource, entry.Namespace, entry.Name, string(entry.Disposition)}, "\x00")
}

func helmMutationTargetKey(entry HelmMutationTargetEntry) string {
	return strings.Join([]string{entry.Group, entry.Resource, entry.Namespace, entry.Name}, "\x00")
}

func helmMutationTargetBaselineHash(entries []HelmMutationTargetEntry) (string, error) {
	copyOfEntries := append([]HelmMutationTargetEntry(nil), entries...)
	sort.Slice(copyOfEntries, func(left, right int) bool {
		return helmMutationTargetKey(copyOfEntries[left]) < helmMutationTargetKey(copyOfEntries[right])
	})
	encoded, err := json.Marshal(copyOfEntries)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

func helmMutationLiveBaselineHash(entries []HelmMutationPlanEntry) (string, error) {
	copyOfEntries := append([]HelmMutationPlanEntry(nil), entries...)
	sort.Slice(copyOfEntries, func(left, right int) bool {
		return mutationPlanEntryKey(copyOfEntries[left]) < mutationPlanEntryKey(copyOfEntries[right])
	})
	encoded, err := json.Marshal(copyOfEntries)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

func helmMutationPlanHash(plan HelmMutationPlan) (string, error) {
	plan.PlanHash = ""
	encoded, err := json.Marshal(plan)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

func canonicalObjectSetBytes(objects []RenderedObject) []byte {
	objects = append([]RenderedObject(nil), objects...)
	sort.Slice(objects, func(left, right int) bool {
		return effectiveMutationIdentity(objects[left]) < effectiveMutationIdentity(objects[right])
	})
	var result bytes.Buffer
	for _, object := range objects {
		result.WriteString(effectiveMutationIdentity(object))
		result.WriteByte('\n')
		result.Write(object.Canonical)
		result.WriteByte('\n')
	}
	return result.Bytes()
}

func durableSHA256(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && strings.ToLower(value) == value
}

func validateSafeHelmYAMLNode(node *yaml.Node, depth, maximumDepth int, nodes *int, maximumNodes int) error {
	if node == nil || nodes == nil || depth > maximumDepth || *nodes >= maximumNodes ||
		node.Alias != nil || node.Kind == yaml.AliasNode || node.Anchor != "" || !safeHelmYAMLTag(node.Tag) {
		return ErrHelmMutationPlanChanged
	}
	*nodes++
	if node.Kind == yaml.MappingNode {
		if len(node.Content)%2 != 0 {
			return ErrHelmMutationPlanChanged
		}
		seen := make(map[string]struct{}, len(node.Content)/2)
		for index := 0; index < len(node.Content); index += 2 {
			key := node.Content[index]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || key.Value == "" ||
				len(key.Value) > 1024 || strings.ContainsAny(key.Value, "\x00\r\n") {
				return ErrHelmMutationPlanChanged
			}
			if _, duplicate := seen[key.Value]; duplicate {
				return ErrHelmMutationPlanChanged
			}
			seen[key.Value] = struct{}{}
		}
	}
	for _, child := range node.Content {
		if err := validateSafeHelmYAMLNode(child, depth+1, maximumDepth, nodes, maximumNodes); err != nil {
			return err
		}
	}
	return nil
}

func rejectDuplicateJSONKeys(raw []byte) error {
	return rejectDuplicateJSONKeysBounded(
		raw, defaultMaximumHelmReleaseDocumentDepth, defaultMaximumHelmReleaseJSONTokens,
	)
}

func rejectDuplicateJSONKeysBounded(raw []byte, maximumDepth, maximumTokens int) error {
	if len(raw) == 0 || maximumDepth <= 0 || maximumTokens <= 0 {
		return ErrHelmMutationPlanChanged
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	tokens := 0
	var walk func(int) error
	walk = func(depth int) error {
		if depth > maximumDepth || tokens >= maximumTokens {
			return ErrHelmMutationPlanChanged
		}
		token, err := decoder.Token()
		tokens++
		if err != nil {
			return err
		}
		delimiter, structured := token.(json.Delim)
		if !structured {
			return nil
		}
		switch delimiter {
		case '{':
			seen := map[string]struct{}{}
			for decoder.More() {
				if tokens >= maximumTokens {
					return ErrHelmMutationPlanChanged
				}
				keyToken, keyErr := decoder.Token()
				tokens++
				key, ok := keyToken.(string)
				if keyErr != nil || !ok || len(key) > 4096 || strings.ContainsAny(key, "\x00\r\n") {
					return ErrHelmMutationPlanChanged
				}
				if _, duplicate := seen[key]; duplicate {
					return ErrHelmMutationPlanChanged
				}
				seen[key] = struct{}{}
				if err := walk(depth + 1); err != nil {
					return err
				}
			}
		case '[':
			for decoder.More() {
				if err := walk(depth + 1); err != nil {
					return err
				}
			}
		default:
			return ErrHelmMutationPlanChanged
		}
		closing, err := decoder.Token()
		tokens++
		if err != nil || closing != json.Delim(map[json.Delim]rune{'{': '}', '[': ']'}[delimiter]) {
			return ErrHelmMutationPlanChanged
		}
		return nil
	}
	if err := walk(0); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return ErrHelmMutationPlanChanged
	}
	return nil
}

func safeHelmYAMLTag(tag string) bool {
	switch tag {
	case "", "!!map", "!!seq", "!!str", "!!null", "!!bool", "!!int", "!!float":
		return true
	default:
		return false
	}
}

func clearYAMLNode(node *yaml.Node) {
	if node == nil {
		return
	}
	for _, child := range node.Content {
		clearYAMLNode(child)
	}
	node.Value = ""
	node.Anchor = ""
	node.Alias = nil
	node.Content = nil
}

func safeOpaqueHelmMetadata(value string, maximum int) bool {
	return value != "" && len(value) <= maximum && strings.TrimSpace(value) == value &&
		!strings.ContainsAny(value, "\x00\r\n")
}

func safeHelmMetadataMap(values map[string]string) bool {
	if values == nil || len(values) > 256 {
		return false
	}
	for key, value := range values {
		if !safeOpaqueHelmMetadata(key, 253) || len(value) > 4096 || strings.ContainsAny(value, "\x00\r\n") {
			return false
		}
	}
	return true
}

func validSnapshotStatuses(values []string) bool {
	if len(values) > 2 {
		return false
	}
	seen := map[string]struct{}{}
	for _, value := range values {
		if value != "deployed" && value != "superseded" {
			return false
		}
		if _, duplicate := seen[value]; duplicate {
			return false
		}
		seen[value] = struct{}{}
	}
	return true
}

func safeKubernetesAPIVersion(value string) bool {
	if len(value) == 0 || len(value) > 253 || strings.ContainsAny(value, "\x00\r\n") {
		return false
	}
	parts := strings.Split(value, "/")
	if len(parts) > 2 || len(parts) == 2 && !safeDNSSubdomain(parts[0]) {
		return false
	}
	version := parts[len(parts)-1]
	if len(version) == 0 || len(version) > 63 {
		return false
	}
	for _, character := range version {
		if !(character >= 'a' && character <= 'z') && !(character >= '0' && character <= '9') && character != '-' {
			return false
		}
	}
	return true
}

func safeKubernetesKind(value string) bool {
	if len(value) == 0 || len(value) > 128 {
		return false
	}
	for _, character := range value {
		if !(character >= 'a' && character <= 'z') && !(character >= 'A' && character <= 'Z') &&
			!(character >= '0' && character <= '9') {
			return false
		}
	}
	return true
}

func clearRenderedObjects(objects []RenderedObject) {
	for index := range objects {
		zeroBytes(objects[index].Canonical)
		objects[index].Canonical = nil
		clearJSONValue(objects[index].Object)
		objects[index].Object = nil
	}
}

func clearJSONValue(value any) {
	switch typed := value.(type) {
	case map[string]interface{}:
		for key, child := range typed {
			clearJSONValue(child)
			delete(typed, key)
		}
	case []interface{}:
		for index := range typed {
			clearJSONValue(typed[index])
			typed[index] = nil
		}
	case []byte:
		zeroBytes(typed)
	}
}

var _ HelmMutationPlanner = (*KubernetesPreflightRuntime)(nil)
var _ HelmReleaseSecretReader = (*KubernetesPreflightRuntime)(nil)
