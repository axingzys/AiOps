// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	jsonpatch "github.com/evanphx/json-patch"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
	kubernetesscheme "k8s.io/client-go/kubernetes/scheme"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

const maximumHelmMutationTransportBodyBytes = 32 << 20

var errHelmMutationTransportDenied = errors.New("HELM_MUTATION_TRANSPORT_DENIED")

type helmMutationTransportTarget struct {
	group                   string
	version                 string
	resource                string
	namespace               string
	name                    string
	kind                    string
	phase                   string
	create                  bool
	update                  bool
	patch                   bool
	delete                  bool
	exists                  bool
	uid                     string
	resourceVersion         string
	storage                 bool
	storageRevision         uint32
	storageCurrent          bool
	storageDigests          map[string]map[string]struct{}
	selectedDigest          string
	selectedImmutableDigest string
	inFlight                bool
	approvedObject          []byte
	currentObject           []byte
	approvedSecretObject    []byte
	approvedSecretDigest    [sha256.Size]byte
	approvedSecretBound     bool
}

type helmMutationTransportPolicy struct {
	mu        sync.Mutex
	namespace string
	release   string
	planHash  string
	targets   map[string]*helmMutationTransportTarget
}

type kubernetesMutationRoute struct {
	group      string
	version    string
	resource   string
	namespace  string
	name       string
	collection bool
}

type authorizedHelmMutation struct {
	target                 *helmMutationTransportTarget
	body                   []byte
	verb                   string
	expectedUID            string
	storageStatus          string
	storageManifestDigest  string
	storageImmutableDigest string
}

// zeroingResponseBody owns the inspected Kubernetes response bytes. Secret
// materialization and Helm storage responses can contain credentials, values
// and complete manifests, so the backing buffer is wiped on EOF or Close
// instead of being retained by a plain bytes.Reader after client-go decodes it.
type zeroingResponseBody struct {
	mu     sync.Mutex
	reader *bytes.Reader
	data   []byte
	closed bool
}

func newZeroingResponseBody(data []byte) *zeroingResponseBody {
	return &zeroingResponseBody{reader: bytes.NewReader(data), data: data}
}

func (body *zeroingResponseBody) Read(buffer []byte) (int, error) {
	if body == nil {
		return 0, io.EOF
	}
	body.mu.Lock()
	defer body.mu.Unlock()
	if body.closed || body.reader == nil {
		return 0, io.EOF
	}
	read, err := body.reader.Read(buffer)
	if err == io.EOF {
		body.destroyLocked()
	}
	return read, err
}

func (body *zeroingResponseBody) Close() error {
	if body == nil {
		return nil
	}
	body.mu.Lock()
	defer body.mu.Unlock()
	body.destroyLocked()
	return nil
}

func (body *zeroingResponseBody) destroyLocked() {
	if body.closed {
		return
	}
	zeroBytes(body.data)
	body.data = nil
	body.reader = nil
	body.closed = true
}

func buildHelmMutationTransportPolicy(request HelmMutationRequest) (*helmMutationTransportPolicy, error) {
	if request.HelmMutationPlan == nil || ValidateHelmMutationPlan(*request.HelmMutationPlan) != nil {
		return nil, errHelmMutationTransportDenied
	}
	plan := *request.HelmMutationPlan
	if plan.Action != request.Action || plan.Namespace != request.Namespace || plan.ReleaseName != request.ReleaseName ||
		request.ApprovedBundle.Digest() == "" {
		return nil, errHelmMutationTransportDenied
	}
	policy := &helmMutationTransportPolicy{
		namespace: plan.Namespace, release: plan.ReleaseName, planHash: plan.PlanHash,
		targets: make(map[string]*helmMutationTransportTarget, len(plan.Targets)+len(plan.Entries)+2),
	}

	expectedTargetObjects := request.ApprovedBundle.Objects()
	if request.Action == capability.ActionInstallationRollback && request.CurrentRelease != nil &&
		request.CurrentRelease.NativeRollbackTarget != nil {
		historical := request.CurrentRelease.NativeRollbackTarget
		expectedTargetObjects = historical.DisplayBundle.Objects()
		if historical.DisplayBundle.RendererVersion == "" {
			expectedTargetObjects = historical.Bundle.Objects()
		}
	} else if len(request.SecretMaterializationSpecs) != 0 {
		display, err := CombinedDisplayBundle(request.ApprovedBundle, request.SecretMaterializationSpecs)
		if err != nil {
			return nil, errHelmMutationTransportDenied
		}
		expectedTargetObjects = display.Objects()
	}
	if request.Action == capability.ActionInstallationUninstall {
		expectedTargetObjects = nil
	}
	objects := make(map[string]RenderedObject, len(expectedTargetObjects))
	for _, object := range expectedTargetObjects {
		key := transportRenderedObjectKey(object)
		if key == "" {
			return nil, errHelmMutationTransportDenied
		}
		if _, duplicate := objects[key]; duplicate {
			return nil, errHelmMutationTransportDenied
		}
		objects[key] = object
	}
	if len(objects) != len(plan.Targets) {
		return nil, errHelmMutationTransportDenied
	}
	currentObjects := map[string]RenderedObject{}
	if request.CurrentRelease != nil {
		bundle := request.CurrentRelease.DisplayBundle
		if bundle.RendererVersion == "" {
			bundle = request.CurrentRelease.Bundle
		}
		for _, object := range bundle.Objects() {
			key := transportRenderedObjectKey(object)
			if key == "" {
				return nil, errHelmMutationTransportDenied
			}
			if _, duplicate := currentObjects[key]; duplicate {
				return nil, errHelmMutationTransportDenied
			}
			currentObjects[key] = object
		}
	}
	for _, planned := range plan.Targets {
		object, found := objects[transportPlannedObjectKey(planned)]
		if !found || planned.Phase != helmMutationTargetPhase(object) ||
			(object.Namespace != "" && object.Namespace != planned.Namespace) {
			return nil, errHelmMutationTransportDenied
		}
		groupVersion, err := schema.ParseGroupVersion(planned.APIVersion)
		if err != nil || groupVersion.Group != planned.Group || groupVersion.Version == "" {
			return nil, errHelmMutationTransportDenied
		}
		target := &helmMutationTransportTarget{
			group: planned.Group, version: groupVersion.Version, resource: planned.Resource,
			namespace: planned.Namespace, name: planned.Name, kind: planned.Kind, phase: planned.Phase,
			exists: planned.Exists, uid: planned.UID, resourceVersion: planned.ResourceVersion,
			create: !planned.Exists, update: planned.Exists, patch: planned.Exists,
		}
		if planned.Phase == helmMutationTargetPhaseHelm {
			target.approvedObject, err = canonicalHelmMutationWireApprovedObject(object, plan.ReleaseName, plan.Namespace)
		} else {
			target.approvedObject, err = canonicalHelmMutationApprovedObject(object, planned.Phase == helmMutationTargetPhaseSecret)
		}
		if err != nil {
			return nil, errHelmMutationTransportDenied
		}
		if planned.Exists && planned.Phase == helmMutationTargetPhaseHelm {
			currentObject, existsInCurrentManifest := currentObjects[transportPlannedObjectKey(planned)]
			if !existsInCurrentManifest {
				return nil, errHelmMutationTransportDenied
			}
			target.currentObject, err = canonicalHelmMutationWireApprovedObject(currentObject, plan.ReleaseName, plan.Namespace)
			if err != nil {
				return nil, errHelmMutationTransportDenied
			}
		}
		if planned.Phase != helmMutationTargetPhaseHelm {
			// Server-private phases use explicit create/update clients. In
			// particular, the CRD client performs SSA PATCH only during
			// preflight dry-run; live execution is create-only for an absent
			// target and UID/resourceVersion-CAS update-only for an existing
			// target.
			target.patch = false
		}
		if err := policy.addTarget(target); err != nil {
			return nil, err
		}
	}

	for _, entry := range plan.Entries {
		if entry.Disposition != HelmMutationDispositionDelete {
			continue
		}
		object, found := currentObjects[transportPlanEntryObjectKey(entry)]
		if !found || helmMutationTargetPhase(object) != helmMutationTargetPhaseHelm {
			return nil, errHelmMutationTransportDenied
		}
		groupVersion, err := schema.ParseGroupVersion(entry.APIVersion)
		if err != nil || groupVersion.Group != entry.Group || groupVersion.Version == "" {
			return nil, errHelmMutationTransportDenied
		}
		target := &helmMutationTransportTarget{
			group: entry.Group, version: groupVersion.Version, resource: entry.Resource,
			namespace: entry.Namespace, name: entry.Name, kind: entry.Kind, phase: helmMutationTargetPhaseHelm,
			exists: true, uid: entry.UID, resourceVersion: entry.ResourceVersion, delete: true,
		}
		if err := policy.addTarget(target); err != nil {
			return nil, err
		}
	}

	if plan.ReleaseStorageState == helmMutationStorageAbsent {
		target, err := newHelmStorageTransportTarget(request, plan, plan.ReleaseStorageSecretName, 1, false, false)
		if err != nil {
			return nil, err
		}
		target.create, target.update = true, true
		if err := policy.addTarget(target); err != nil {
			return nil, err
		}
	} else {
		current, err := newHelmStorageTransportTarget(
			request, plan, plan.ReleaseStorageSecretName, plan.ReleaseRevision, true, request.CurrentRelease != nil && request.CurrentRelease.LegacyOwnership,
		)
		if err != nil {
			return nil, err
		}
		current.exists, current.uid, current.resourceVersion, current.update = true, plan.ReleaseStorageSecretUID, plan.ReleaseStorageSecretRV, true
		current.selectedDigest = plan.CurrentManifestDigest
		if err := policy.addTarget(current); err != nil {
			return nil, err
		}
		if request.Action != capability.ActionInstallationUninstall {
			nextName := fmt.Sprintf("sh.helm.release.v1.%s.v%d", plan.ReleaseName, plan.ReleaseRevision+1)
			next, targetErr := newHelmStorageTransportTarget(request, plan, nextName, plan.ReleaseRevision+1, false, false)
			if targetErr != nil {
				return nil, targetErr
			}
			next.create, next.update = true, true
			if err := policy.addTarget(next); err != nil {
				return nil, err
			}
		}
	}
	return policy, nil
}

func newHelmStorageTransportTarget(
	request HelmMutationRequest,
	plan HelmMutationPlan,
	name string,
	revision uint32,
	current bool,
	legacy bool,
) (*helmMutationTransportTarget, error) {
	target := &helmMutationTransportTarget{
		version: "v1", resource: "secrets", namespace: plan.Namespace, name: name,
		kind: "Secret", phase: helmMutationTargetPhaseHelm, storage: true,
		storageRevision: revision, storageCurrent: current, storageDigests: map[string]map[string]struct{}{},
	}
	if current {
		if request.CurrentRelease == nil || revision != request.CurrentRelease.Revision {
			return nil, errHelmMutationTransportDenied
		}
		digest, err := helmStorageExpectedManifestDigest(request.CurrentRelease.Bundle)
		if err != nil || digest != plan.CurrentManifestDigest || !durableSHA256(plan.CurrentReleaseImmutableDigest) {
			return nil, errHelmMutationTransportDenied
		}
		target.selectedImmutableDigest = plan.CurrentReleaseImmutableDigest
		switch request.Action {
		case capability.ActionInstallationUpgrade, capability.ActionInstallationRollback,
			capability.ActionInstallationReconcile, capability.ActionInstallationMigrate:
			// Helm records the unchanged original release on some pre-success
			// failure paths, then records it as superseded on success. Both carry
			// the exact signed current manifest and CAS identity.
			target.allowStorageDigest("update", "deployed", digest, plan.CurrentReleaseImmutableDigest)
			target.allowStorageDigest("update", "superseded", digest, plan.CurrentReleaseImmutableDigest)
		case capability.ActionInstallationUninstall:
			// Helm first records the exact current release as uninstalling,
			// performs the signed resource deletions, and then advances the
			// same storage Secret to uninstalled. Both writes stay on the
			// original manifest digest and chained Secret UID/RV CAS.
			target.allowStorageDigest("update", "uninstalling", digest, plan.CurrentReleaseImmutableDigest)
			target.allowStorageDigest("update", "uninstalled", digest, plan.CurrentReleaseImmutableDigest)
		default:
			return nil, errHelmMutationTransportDenied
		}
		if legacy && !request.CurrentRelease.LegacyOwnership {
			return nil, errHelmMutationTransportDenied
		}
		return target, nil
	}

	approvedDigest, err := helmStorageExpectedManifestDigest(request.ApprovedBundle)
	if err != nil {
		return nil, errHelmMutationTransportDenied
	}
	immutableDigests, err := helmStorageExpectedImmutableDigests(request, plan)
	if err != nil || len(immutableDigests) == 0 {
		return nil, errHelmMutationTransportDenied
	}
	if request.Action == capability.ActionInstallationRollback {
		matchedHistorical := false
		for _, digest := range immutableDigests {
			matchedHistorical = matchedHistorical || digest == plan.RollbackTargetImmutableDigest
		}
		if !durableSHA256(plan.RollbackTargetImmutableDigest) || !matchedHistorical {
			return nil, errHelmMutationTransportDenied
		}
	}
	allow := func(verb, status, manifestDigest string) {
		for _, immutableDigest := range immutableDigests {
			target.allowStorageDigest(verb, status, manifestDigest, immutableDigest)
		}
	}
	switch request.Action {
	case capability.ActionInstallationInstall:
		if revision != 1 {
			return nil, errHelmMutationTransportDenied
		}
		allow("create", "pending-install", approvedDigest)
		allow("update", "deployed", approvedDigest)
		allow("update", "failed", approvedDigest)
	case capability.ActionInstallationUpgrade, capability.ActionInstallationReconcile, capability.ActionInstallationMigrate:
		allow("create", "pending-upgrade", approvedDigest)
		allow("update", "deployed", approvedDigest)
		allow("update", "failed", approvedDigest)
	case capability.ActionInstallationRollback:
		historical := request.CurrentRelease
		if historical == nil || historical.NativeRollbackTarget == nil {
			return nil, errHelmMutationTransportDenied
		}
		historicalDigest, digestErr := helmStorageExpectedManifestDigest(historical.NativeRollbackTarget.Bundle)
		if digestErr != nil || historicalDigest != plan.RollbackTargetManifestDigest {
			return nil, errHelmMutationTransportDenied
		}
		// Native rollback copies the historical manifest verbatim. A history-
		// pruned deterministic fallback is an Upgrade and therefore uses the
		// separately signed approved render. The first successful create pins
		// which of these two manifests every later status update may carry.
		allow("create", "pending-rollback", historicalDigest)
		allow("create", "pending-upgrade", approvedDigest)
		allow("update", "deployed", historicalDigest)
		allow("update", "failed", historicalDigest)
		allow("update", "deployed", approvedDigest)
		allow("update", "failed", approvedDigest)
	default:
		return nil, errHelmMutationTransportDenied
	}
	return target, nil
}

func (target *helmMutationTransportTarget) allowStorageDigest(verb, status, manifestDigest, immutableDigest string) {
	if target == nil || !durableSHA256(manifestDigest) || !durableSHA256(immutableDigest) {
		return
	}
	key := verb + "\x00" + status
	if target.storageDigests[key] == nil {
		target.storageDigests[key] = map[string]struct{}{}
	}
	target.storageDigests[key][manifestDigest+"\x00"+immutableDigest] = struct{}{}
}

func helmStorageExpectedManifestDigest(bundle RenderedBundle) (string, error) {
	if len(bundle.Regular) == 0 || len(bundle.Hooks) != 0 {
		return "", errHelmMutationTransportDenied
	}
	canonical := canonicalObjectSetBytes(bundle.Regular)
	defer zeroBytes(canonical)
	digest := sha256.Sum256(canonical)
	return fmt.Sprintf("%x", digest[:]), nil
}

type helmReleaseImmutableComponents struct {
	Chart  json.RawMessage `json:"chart"`
	Config json.RawMessage `json:"config"`
	Notes  string          `json:"notes"`
}

// helmReleaseImmutableContentDigest binds every release field which must not
// change while Helm advances status: the immutable chart, user values and
// rendered NOTES. Hooks are disabled by product policy and resources are not
// populated by the supported Helm SDK path, so either being non-empty is a
// fail-closed storage payload violation. Deployment timestamps, description
// and status remain deliberately outside this digest because Helm mutates
// those fields during the normal state machine.
func helmReleaseImmutableContentDigest(releaseJSON []byte) (string, error) {
	if len(releaseJSON) == 0 || rejectDuplicateJSONKeysBounded(
		releaseJSON, defaultMaximumHelmReleaseDocumentDepth, defaultMaximumHelmReleaseJSONTokens,
	) != nil {
		return "", errHelmMutationTransportDenied
	}
	var document map[string]json.RawMessage
	if json.Unmarshal(releaseJSON, &document) != nil || document == nil {
		return "", errHelmMutationTransportDenied
	}
	for key := range document {
		switch key {
		case "name", "info", "chart", "config", "manifest", "hooks", "version", "namespace":
		default:
			return "", errHelmMutationTransportDenied
		}
	}
	var info map[string]json.RawMessage
	if raw := document["info"]; len(raw) == 0 || json.Unmarshal(raw, &info) != nil || info == nil {
		return "", errHelmMutationTransportDenied
	}
	for key := range info {
		switch key {
		case "first_deployed", "last_deployed", "deleted", "description", "status", "notes", "resources":
		default:
			return "", errHelmMutationTransportDenied
		}
	}
	if len(info["status"]) == 0 {
		return "", errHelmMutationTransportDenied
	}
	if !emptyJSONArray(document["hooks"]) || !emptyJSONObject(info["resources"]) {
		return "", errHelmMutationTransportDenied
	}
	chart, err := canonicalOptionalJSON(document["chart"], false)
	if err != nil {
		return "", errHelmMutationTransportDenied
	}
	defer zeroBytes(chart)
	config, err := canonicalOptionalJSON(document["config"], true)
	if err != nil {
		return "", errHelmMutationTransportDenied
	}
	defer zeroBytes(config)
	notes := ""
	if raw := info["notes"]; len(raw) != 0 && string(raw) != "null" && json.Unmarshal(raw, &notes) != nil {
		return "", errHelmMutationTransportDenied
	}
	return helmReleaseImmutableComponentsDigest(chart, config, notes)
}

func helmReleaseImmutableComponentsDigest(chart, config []byte, notes string) (string, error) {
	if len(chart) == 0 {
		chart = []byte("null")
	}
	if len(config) == 0 {
		config = []byte("null")
	}
	components := helmReleaseImmutableComponents{
		Chart: append(json.RawMessage(nil), chart...), Config: append(json.RawMessage(nil), config...), Notes: notes,
	}
	encoded, err := json.Marshal(components)
	zeroBytes(components.Chart)
	zeroBytes(components.Config)
	if err != nil {
		zeroBytes(encoded)
		return "", errHelmMutationTransportDenied
	}
	digest := sha256.Sum256(encoded)
	zeroBytes(encoded)
	return fmt.Sprintf("%x", digest[:]), nil
}

func canonicalOptionalJSON(raw json.RawMessage, emptyObjectAsNull bool) ([]byte, error) {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return []byte("null"), nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value interface{}
	if decoder.Decode(&value) != nil || decoder.Decode(new(any)) != io.EOF || value == nil {
		return nil, errHelmMutationTransportDenied
	}
	if emptyObjectAsNull {
		if object, ok := value.(map[string]interface{}); ok && len(object) == 0 {
			return []byte("null"), nil
		}
	}
	encoded, err := json.Marshal(value)
	clearJSONValue(value)
	if err != nil {
		return nil, errHelmMutationTransportDenied
	}
	return encoded, nil
}

func emptyJSONArray(raw json.RawMessage) bool {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return true
	}
	var values []json.RawMessage
	return json.Unmarshal(raw, &values) == nil && len(values) == 0
}

func emptyJSONObject(raw json.RawMessage) bool {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return true
	}
	var values map[string]json.RawMessage
	return json.Unmarshal(raw, &values) == nil && len(values) == 0
}

func helmStorageExpectedImmutableDigests(request HelmMutationRequest, plan HelmMutationPlan) ([]string, error) {
	if len(request.ChartArchive) == 0 {
		if len(request.Values) != 0 {
			return nil, errHelmMutationTransportDenied
		}
		digest, err := helmReleaseImmutableComponentsDigest(nil, nil, "")
		if err != nil {
			return nil, err
		}
		return []string{digest}, nil
	}
	chart, err := loader.LoadArchive(bytes.NewReader(request.ChartArchive))
	if err != nil || chart == nil || chart.Metadata == nil {
		return nil, errHelmMutationTransportDenied
	}
	if err := chartutil.ProcessDependenciesWithMerge(chart, request.Values); err != nil {
		return nil, errHelmMutationTransportDenied
	}
	chartJSON, err := json.Marshal(chart)
	if err != nil {
		return nil, errHelmMutationTransportDenied
	}
	defer zeroBytes(chartJSON)
	chartCanonical, err := canonicalOptionalJSON(chartJSON, false)
	if err != nil {
		return nil, errHelmMutationTransportDenied
	}
	defer zeroBytes(chartCanonical)
	var configCanonical []byte
	if len(request.Values) != 0 {
		valuesJSON, marshalErr := json.Marshal(request.Values)
		if marshalErr != nil {
			return nil, errHelmMutationTransportDenied
		}
		defer zeroBytes(valuesJSON)
		configCanonical, err = canonicalOptionalJSON(valuesJSON, true)
		if err != nil {
			return nil, errHelmMutationTransportDenied
		}
	} else {
		configCanonical = []byte("null")
	}
	defer zeroBytes(configCanonical)
	type renderContext struct {
		revision  int
		isUpgrade bool
	}
	contexts := []renderContext{{revision: int(plan.ReleaseRevision) + 1, isUpgrade: plan.ReleaseRevision != 0}}
	if request.Action == capability.ActionInstallationInstall {
		contexts = []renderContext{{revision: 1, isUpgrade: false}}
	} else if request.Action == capability.ActionInstallationRollback && plan.RollbackTargetRevision != 0 {
		contexts = append(contexts, renderContext{
			revision: int(plan.RollbackTargetRevision), isUpgrade: plan.RollbackTargetRevision != 1,
		})
	}
	seen := map[string]struct{}{}
	result := make([]string, 0, len(contexts))
	for _, renderContext := range contexts {
		notes, renderErr := renderHelmStorageExpectedNotes(chart, request, renderContext.revision, renderContext.isUpgrade)
		if renderErr != nil {
			return nil, errHelmMutationTransportDenied
		}
		digest, digestErr := helmReleaseImmutableComponentsDigest(chartCanonical, configCanonical, notes)
		if digestErr != nil {
			return nil, digestErr
		}
		if _, duplicate := seen[digest]; !duplicate {
			seen[digest] = struct{}{}
			result = append(result, digest)
		}
	}
	return result, nil
}

func renderHelmStorageExpectedNotes(loaded *chart.Chart, request HelmMutationRequest, revision int, isUpgrade bool) (string, error) {
	if loaded == nil || revision <= 0 {
		return "", errHelmMutationTransportDenied
	}
	capabilities := chartutil.DefaultCapabilities.Copy()
	if request.KubeVersion != "" {
		version, err := chartutil.ParseKubeVersion(request.KubeVersion)
		if err != nil {
			return "", errHelmMutationTransportDenied
		}
		capabilities.KubeVersion = *version
	}
	if len(request.APIVersions) != 0 {
		capabilities.APIVersions = append(chartutil.VersionSet(nil), request.APIVersions...)
	}
	values, err := chartutil.ToRenderValuesWithSchemaValidation(loaded, request.Values, chartutil.ReleaseOptions{
		Name: request.ReleaseName, Namespace: request.Namespace, Revision: revision,
		IsInstall: !isUpgrade, IsUpgrade: isUpgrade,
	}, capabilities, false)
	if err != nil {
		return "", errHelmMutationTransportDenied
	}
	rendered, err := engine.Render(loaded, values)
	if err != nil {
		return "", errHelmMutationTransportDenied
	}
	return rendered[path.Join(loaded.Name(), "templates", "NOTES.txt")], nil
}

func transportRenderedObjectKey(object RenderedObject) string {
	return strings.Join([]string{object.APIVersion, object.Kind, object.Name}, "\x00")
}

func transportPlannedObjectKey(entry HelmMutationTargetEntry) string {
	return strings.Join([]string{entry.APIVersion, entry.Kind, entry.Name}, "\x00")
}

func transportPlanEntryObjectKey(entry HelmMutationPlanEntry) string {
	return strings.Join([]string{entry.APIVersion, entry.Kind, entry.Name}, "\x00")
}

func canonicalHelmMutationApprovedObject(object RenderedObject, stripSecretData bool) ([]byte, error) {
	if object.Object == nil || len(object.Canonical) == 0 {
		return nil, errHelmMutationTransportDenied
	}
	encoded, err := json.Marshal(object.Object)
	if err != nil || !bytes.Equal(encoded, object.Canonical) {
		zeroBytes(encoded)
		return nil, errHelmMutationTransportDenied
	}
	defer zeroBytes(encoded)
	return canonicalHelmMutationObject(encoded, stripSecretData)
}

func canonicalHelmMutationWireApprovedObject(object RenderedObject, releaseName, releaseNamespace string) ([]byte, error) {
	if !safeDNSSubdomain(releaseName) || !safeDNSSubdomain(releaseNamespace) {
		return nil, errHelmMutationTransportDenied
	}
	validated, err := canonicalHelmMutationApprovedObject(object, false)
	if err != nil {
		return nil, err
	}
	zeroBytes(validated)
	copyOfObject := deepCopyJSONMap(object.Object)
	resource := &unstructured.Unstructured{Object: copyOfObject}
	labels := resource.GetLabels()
	if labels == nil {
		labels = map[string]string{}
	}
	if existing := labels["app.kubernetes.io/managed-by"]; existing != "" && existing != "Helm" {
		clearJSONValue(copyOfObject)
		return nil, errHelmMutationTransportDenied
	}
	labels["app.kubernetes.io/managed-by"] = "Helm"
	resource.SetLabels(labels)
	annotations := resource.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	for key, expected := range map[string]string{
		"meta.helm.sh/release-name": releaseName, "meta.helm.sh/release-namespace": releaseNamespace,
	} {
		if existing := annotations[key]; existing != "" && existing != expected {
			clearJSONValue(copyOfObject)
			return nil, errHelmMutationTransportDenied
		}
		annotations[key] = expected
	}
	resource.SetAnnotations(annotations)
	wire, err := json.Marshal(resource.Object)
	clearJSONValue(copyOfObject)
	if err != nil {
		return nil, errHelmMutationTransportDenied
	}
	defer zeroBytes(wire)
	return canonicalHelmMutationObject(wire, false)
}

func canonicalHelmMutationObject(body []byte, stripSecretData bool) ([]byte, error) {
	if len(body) == 0 || rejectDuplicateJSONKeysBounded(body, 64, 200_000) != nil {
		return nil, errHelmMutationTransportDenied
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var object map[string]interface{}
	if decoder.Decode(&object) != nil || object == nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errHelmMutationTransportDenied
	}
	if stripSecretData {
		if _, present := object["stringData"]; present {
			return nil, errHelmMutationTransportDenied
		}
		delete(object, "data")
	}
	normalizeKubernetesObjectForComparison(object)
	canonical, err := json.Marshal(object)
	if err != nil {
		return nil, errHelmMutationTransportDenied
	}
	return canonical, nil
}

func validateHelmMutationObjectBody(
	body []byte,
	target *helmMutationTransportTarget,
	verb, contentType string,
) error {
	if target == nil || target.storage || len(target.approvedObject) == 0 {
		return errHelmMutationTransportDenied
	}
	stripSecretData := false
	if target.phase == helmMutationTargetPhaseSecret {
		if !target.approvedSecretBound || len(target.approvedSecretObject) == 0 {
			return errHelmMutationTransportDenied
		}
	}
	var candidate []byte
	var err error
	switch verb {
	case "create", "update":
		candidate, err = canonicalHelmMutationObject(body, stripSecretData)
	case "patch":
		if target.phase == helmMutationTargetPhaseCRD {
			candidate, err = canonicalHelmMutationObject(body, false)
			break
		}
		if target.phase != helmMutationTargetPhaseHelm || len(target.currentObject) == 0 {
			return errHelmMutationTransportDenied
		}
		patched, patchErr := applyHelmMutationPatch(target, body, contentType)
		if patchErr != nil {
			return errHelmMutationTransportDenied
		}
		defer zeroBytes(patched)
		candidate, err = canonicalHelmMutationObject(patched, false)
	default:
		return errHelmMutationTransportDenied
	}
	if err != nil {
		zeroBytes(candidate)
		return errHelmMutationTransportDenied
	}
	defer zeroBytes(candidate)
	if !bytes.Equal(candidate, target.approvedObject) {
		if target.phase != helmMutationTargetPhaseSecret || !bytes.Equal(candidate, target.approvedSecretObject) {
			return errHelmMutationTransportDenied
		}
	}
	return nil
}

func applyHelmMutationPatch(target *helmMutationTransportTarget, patch []byte, contentType string) ([]byte, error) {
	if target == nil || len(target.currentObject) == 0 || len(patch) == 0 {
		return nil, errHelmMutationTransportDenied
	}
	switch contentType {
	case "application/merge-patch+json":
		result, err := jsonpatch.MergePatch(target.currentObject, patch)
		if err != nil {
			return nil, errHelmMutationTransportDenied
		}
		return result, nil
	case "application/strategic-merge-patch+json":
		gvk := schema.FromAPIVersionAndKind(targetAPIVersion(target), target.kind)
		dataStruct, err := kubernetesscheme.Scheme.New(gvk)
		if err != nil || dataStruct == nil {
			return nil, errHelmMutationTransportDenied
		}
		result, err := strategicpatch.StrategicMergePatch(target.currentObject, patch, dataStruct)
		if err != nil {
			return nil, errHelmMutationTransportDenied
		}
		return result, nil
	default:
		return nil, errHelmMutationTransportDenied
	}
}

func validateHelmMutationResponseObject(body []byte, target *helmMutationTransportTarget) error {
	if target == nil || target.storage || len(target.approvedObject) == 0 {
		return errHelmMutationTransportDenied
	}
	candidate, err := canonicalHelmMutationObject(body, false)
	if err != nil {
		return errHelmMutationTransportDenied
	}
	defer zeroBytes(candidate)
	if target.phase == helmMutationTargetPhaseSecret {
		digest := sha256.Sum256(candidate)
		if !target.approvedSecretBound || subtle.ConstantTimeCompare(digest[:], target.approvedSecretDigest[:]) != 1 {
			return errHelmMutationTransportDenied
		}
		return nil
	}
	var live, desired map[string]interface{}
	if json.Unmarshal(candidate, &live) != nil || json.Unmarshal(target.approvedObject, &desired) != nil ||
		live == nil || desired == nil || !containsDesiredValue(live, desired) {
		return errHelmMutationTransportDenied
	}
	return nil
}

func (policy *helmMutationTransportPolicy) addTarget(target *helmMutationTransportTarget) error {
	if policy == nil || target == nil || target.version == "" || target.resource == "" || target.name == "" ||
		(target.namespace != "" && target.namespace != policy.namespace) ||
		(target.phase != helmMutationTargetPhaseHelm && target.phase != helmMutationTargetPhaseCRD && target.phase != helmMutationTargetPhaseSecret) {
		return errHelmMutationTransportDenied
	}
	key := helmTransportTargetKey(target.group, target.version, target.resource, target.namespace, target.name, target.phase)
	if existing, duplicate := policy.targets[key]; duplicate {
		// A target may be both the desired object and a planned removal only if
		// the plan is contradictory; never merge those authorities.
		if existing.create != target.create || existing.update != target.update || existing.patch != target.patch ||
			existing.delete != target.delete || existing.uid != target.uid || existing.resourceVersion != target.resourceVersion ||
			existing.storage != target.storage {
			return errHelmMutationTransportDenied
		}
		return nil
	}
	copyOfTarget := *target
	copyOfTarget.approvedObject = append([]byte(nil), target.approvedObject...)
	copyOfTarget.currentObject = append([]byte(nil), target.currentObject...)
	policy.targets[key] = &copyOfTarget
	return nil
}

// bindApprovedSecretMaterialization is called only after the private
// ExecutionMAC over the re-resolved Secret material has been verified. The
// plaintext-bearing canonical object exists solely in this in-memory policy,
// is consumed by the next exact Secret request, and is never logged or
// persisted.
func (policy *helmMutationTransportPolicy) bindApprovedSecretMaterialization(
	namespace, name string,
	body []byte,
) error {
	if policy == nil || !safeDNSSubdomain(namespace) || !safeDNSSubdomain(name) || len(body) == 0 {
		return errHelmMutationTransportDenied
	}
	canonical, err := canonicalHelmMutationObject(body, false)
	if err != nil {
		return errHelmMutationTransportDenied
	}
	metadataOnly, err := canonicalHelmMutationObject(body, true)
	if err != nil {
		zeroBytes(canonical)
		return errHelmMutationTransportDenied
	}
	defer zeroBytes(metadataOnly)
	key := helmTransportTargetKey("", "v1", "secrets", namespace, name, helmMutationTargetPhaseSecret)
	policy.mu.Lock()
	defer policy.mu.Unlock()
	target := policy.targets[key]
	if target == nil || target.storage || target.inFlight || target.approvedSecretBound ||
		!bytes.Equal(metadataOnly, target.approvedObject) {
		zeroBytes(canonical)
		return errHelmMutationTransportDenied
	}
	target.approvedSecretObject = canonical
	target.approvedSecretDigest = sha256.Sum256(canonical)
	target.approvedSecretBound = true
	return nil
}

func (policy *helmMutationTransportPolicy) authorize(request *http.Request) (authorizedHelmMutation, error) {
	if policy == nil || request == nil || request.URL == nil || policy.planHash == "" ||
		len(request.TransferEncoding) != 0 || request.Header.Get("Content-Encoding") != "" ||
		request.URL.RawPath != "" || strings.Contains(request.URL.EscapedPath(), "%") {
		return authorizedHelmMutation{}, errHelmMutationTransportDenied
	}
	route, err := parseKubernetesMutationRoute(request.URL.EscapedPath())
	if err != nil {
		return authorizedHelmMutation{}, err
	}
	verb := kubernetesMutationVerb(request.Method)
	if verb == "" || verb == "create" && !route.collection || verb != "create" && route.collection {
		return authorizedHelmMutation{}, errHelmMutationTransportDenied
	}
	phase, err := helmMutationRequestPhase(request)
	if err != nil {
		return authorizedHelmMutation{}, err
	}
	body, envelope, err := readHelmMutationRequestBody(request, verb)
	if err != nil {
		return authorizedHelmMutation{}, err
	}
	name := route.name
	if verb == "create" {
		name = envelope.name
	}
	key := helmTransportTargetKey(route.group, route.version, route.resource, route.namespace, name, phase)
	policy.mu.Lock()
	target := policy.targets[key]
	if target == nil || target.inFlight || !targetAllowsVerb(target, verb) ||
		envelope.name != "" && envelope.name != target.name ||
		envelope.namespace != "" && envelope.namespace != target.namespace ||
		envelope.apiVersion != "" && envelope.apiVersion != targetAPIVersion(target) ||
		envelope.kind != "" && envelope.kind != target.kind {
		policy.mu.Unlock()
		zeroBytes(body)
		return authorizedHelmMutation{}, errHelmMutationTransportDenied
	}
	if !validHelmMutationQuery(request.URL.RawQuery, target, phase, verb) {
		policy.mu.Unlock()
		zeroBytes(body)
		return authorizedHelmMutation{}, errHelmMutationTransportDenied
	}
	if verb == "create" && (envelope.name == "" || envelope.generateName != "" || envelope.uid != "" || envelope.resourceVersion != "") {
		policy.mu.Unlock()
		zeroBytes(body)
		return authorizedHelmMutation{}, errHelmMutationTransportDenied
	}
	if (verb == "create" || verb == "update") &&
		(envelope.apiVersion == "" || envelope.kind == "" || envelope.name == "" ||
			(target.namespace == "" && envelope.namespace != "")) {
		policy.mu.Unlock()
		zeroBytes(body)
		return authorizedHelmMutation{}, errHelmMutationTransportDenied
	}
	if verb != "create" && envelope.generateName != "" {
		policy.mu.Unlock()
		zeroBytes(body)
		return authorizedHelmMutation{}, errHelmMutationTransportDenied
	}
	if verb == "create" {
		body, err = bindHelmMutationCreateIdentity(body, target)
	} else if verb == "update" || verb == "patch" {
		if !target.exists || target.uid == "" || target.resourceVersion == "" ||
			(envelope.uid != "" && envelope.uid != target.uid) ||
			(envelope.resourceVersion != "" && envelope.resourceVersion != target.resourceVersion) {
			policy.mu.Unlock()
			zeroBytes(body)
			return authorizedHelmMutation{}, errHelmMutationTransportDenied
		}
		body, err = bindHelmMutationObjectCAS(body, target)
	} else if verb == "delete" {
		// Ordinary Helm resources are routinely updated by Kubernetes
		// controllers between the signed preflight snapshot and Helm's delete
		// request. Bind deletion to the immutable UID so a recreated object can
		// never be removed, but do not turn harmless status/resourceVersion
		// advancement into a 409. CRD/Secret and Helm storage updates retain
		// their separate UID+resourceVersion CAS boundaries.
		if !target.exists || target.storage || target.phase != helmMutationTargetPhaseHelm || target.uid == "" {
			policy.mu.Unlock()
			zeroBytes(body)
			return authorizedHelmMutation{}, errHelmMutationTransportDenied
		}
		body, err = bindHelmMutationDeleteUID(body, target)
	}
	if err != nil {
		policy.mu.Unlock()
		zeroBytes(body)
		return authorizedHelmMutation{}, errHelmMutationTransportDenied
	}
	contentType := strings.TrimSpace(strings.Split(request.Header.Get("Content-Type"), ";")[0])
	if !target.storage && verb != "delete" {
		if err := validateHelmMutationObjectBody(body, target, verb, contentType); err != nil {
			policy.mu.Unlock()
			zeroBytes(body)
			return authorizedHelmMutation{}, errHelmMutationTransportDenied
		}
	}
	storageStatus, storageDigest, storageImmutableDigest := "", "", ""
	if target.storage {
		storageStatus, storageDigest, storageImmutableDigest, err = validateHelmStorageMutationEnvelope(body, target, policy.release, verb, false)
		if err != nil || target.selectedDigest != "" && storageDigest != target.selectedDigest ||
			target.selectedImmutableDigest != "" && storageImmutableDigest != target.selectedImmutableDigest {
			policy.mu.Unlock()
			zeroBytes(body)
			return authorizedHelmMutation{}, fmt.Errorf("%w: HELM_STORAGE_REQUEST_INVALID", errHelmMutationTransportDenied)
		}
	}
	if target.phase == helmMutationTargetPhaseSecret {
		zeroBytes(target.approvedSecretObject)
		target.approvedSecretObject = nil
	}
	target.inFlight = true
	policy.mu.Unlock()
	setHelmMutationRequestBody(request, body)
	return authorizedHelmMutation{
		target: target, body: body, verb: verb, expectedUID: target.uid,
		storageStatus: storageStatus, storageManifestDigest: storageDigest,
		storageImmutableDigest: storageImmutableDigest,
	}, nil
}

func validHelmMutationQuery(rawQuery string, target *helmMutationTransportTarget, phase, verb string) bool {
	if target == nil || target.storage || verb == "delete" {
		return rawQuery == ""
	}
	if phase == helmMutationTargetPhaseCRD && (verb == "create" || verb == "update") {
		return rawQuery == "fieldManager="+crdPhaseFieldManager+"&fieldValidation=Strict"
	}
	if phase == helmMutationTargetPhaseSecret && (verb == "create" || verb == "update") {
		return rawQuery == "fieldManager="+secretMaterializationFieldManager+"&fieldValidation=Strict"
	}
	if phase != helmMutationTargetPhaseHelm {
		return rawQuery == ""
	}
	if verb != "create" && verb != "update" && verb != "patch" {
		return rawQuery == ""
	}
	// cli-runtime emits this exact canonical query for Helm's regular
	// create/replace/patch helpers. Literal matching rejects duplicate keys,
	// alternate encodings, dryRun, fieldValidation and ordering ambiguity.
	return rawQuery == "fieldManager="+opshubHelmFieldManager
}

func (policy *helmMutationTransportPolicy) complete(
	mutation authorizedHelmMutation,
	response *http.Response,
	roundTripErr error,
) (*http.Response, error) {
	if policy == nil || mutation.target == nil {
		return response, errHelmMutationTransportDenied
	}
	if roundTripErr != nil || response == nil || response.StatusCode < 200 || response.StatusCode >= 300 {
		policy.releaseHelmMutationTarget(mutation.target)
		return response, roundTripErr
	}
	if mutation.verb == "delete" {
		policy.mu.Lock()
		if !mutation.target.inFlight {
			policy.mu.Unlock()
			return nil, errHelmMutationTransportDenied
		}
		mutation.target.exists = false
		mutation.target.uid = ""
		mutation.target.resourceVersion = ""
		mutation.target.inFlight = false
		policy.mu.Unlock()
		return response, nil
	}
	identity, restored, err := readHelmMutationResponseIdentity(response)
	if err != nil || identity.name != mutation.target.name || identity.namespace != mutation.target.namespace ||
		identity.apiVersion != targetAPIVersion(mutation.target) || identity.kind != mutation.target.kind ||
		identity.uid == "" || identity.resourceVersion == "" ||
		mutation.expectedUID != "" && identity.uid != mutation.expectedUID {
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		zeroBytes(restored)
		policy.releaseHelmMutationTarget(mutation.target)
		return nil, errHelmMutationTransportDenied
	}
	if mutation.target.storage {
		status, digest, immutableDigest, storageErr := validateHelmStorageMutationEnvelope(
			restored, mutation.target, policy.release, mutation.verb, true,
		)
		if storageErr != nil || status != mutation.storageStatus || digest != mutation.storageManifestDigest ||
			immutableDigest != mutation.storageImmutableDigest {
			zeroBytes(restored)
			policy.releaseHelmMutationTarget(mutation.target)
			if storageErr != nil {
				return nil, fmt.Errorf("%w: HELM_STORAGE_RESPONSE_INVALID: %v", errHelmMutationTransportDenied, storageErr)
			}
			return nil, fmt.Errorf("%w: HELM_STORAGE_RESPONSE_EVIDENCE_CHANGED", errHelmMutationTransportDenied)
		}
	} else if validateHelmMutationResponseObject(restored, mutation.target) != nil {
		zeroBytes(restored)
		policy.releaseHelmMutationTarget(mutation.target)
		return nil, errHelmMutationTransportDenied
	}
	response.Body = newZeroingResponseBody(restored)
	response.ContentLength = int64(len(restored))
	policy.mu.Lock()
	if !mutation.target.inFlight {
		policy.mu.Unlock()
		_ = response.Body.Close()
		zeroBytes(restored)
		return nil, errHelmMutationTransportDenied
	}
	mutation.target.exists = true
	mutation.target.uid = identity.uid
	mutation.target.resourceVersion = identity.resourceVersion
	mutation.target.currentObject = append(mutation.target.currentObject[:0], mutation.target.approvedObject...)
	if mutation.target.storage && mutation.target.selectedDigest == "" {
		mutation.target.selectedDigest = mutation.storageManifestDigest
		mutation.target.selectedImmutableDigest = mutation.storageImmutableDigest
	}
	if mutation.target.phase == helmMutationTargetPhaseSecret {
		clearApprovedSecretDigest(mutation.target)
	}
	mutation.target.inFlight = false
	policy.mu.Unlock()
	return response, nil
}

func (policy *helmMutationTransportPolicy) releaseHelmMutationTarget(target *helmMutationTransportTarget) {
	if policy == nil || target == nil {
		return
	}
	policy.mu.Lock()
	target.inFlight = false
	if target.phase == helmMutationTargetPhaseSecret {
		zeroBytes(target.approvedSecretObject)
		target.approvedSecretObject = nil
		clearApprovedSecretDigest(target)
	}
	policy.mu.Unlock()
}

func clearApprovedSecretDigest(target *helmMutationTransportTarget) {
	if target == nil {
		return
	}
	for index := range target.approvedSecretDigest {
		target.approvedSecretDigest[index] = 0
	}
	target.approvedSecretBound = false
}

func helmTransportTargetKey(group, version, resource, namespace, name, phase string) string {
	return strings.Join([]string{group, version, resource, namespace, name, phase}, "\x00")
}

func targetAllowsVerb(target *helmMutationTransportTarget, verb string) bool {
	switch verb {
	case "create":
		return target.create && !target.exists
	case "update":
		return target.update && target.exists
	case "patch":
		return target.patch && target.exists
	case "delete":
		return target.delete && target.exists && !target.storage
	default:
		return false
	}
}

func targetAPIVersion(target *helmMutationTransportTarget) string {
	if target.group == "" {
		return target.version
	}
	return target.group + "/" + target.version
}

func helmMutationRequestPhase(request *http.Request) (string, error) {
	binding, found := request.Context().Value(isolatedPhaseRequestContextKey{}).(isolatedPhaseRequestBinding)
	if !found {
		return helmMutationTargetPhaseHelm, nil
	}
	if binding.mode != isolatedPhaseRequestExecute {
		return "", errHelmMutationTransportDenied
	}
	switch binding.check.Phase {
	case PhaseBeforeCRDResourceMutation:
		return helmMutationTargetPhaseCRD, nil
	case PhaseBeforeSecretResourceMutation:
		return helmMutationTargetPhaseSecret, nil
	default:
		return "", errHelmMutationTransportDenied
	}
}

func kubernetesMutationVerb(method string) string {
	switch method {
	case http.MethodPost:
		return "create"
	case http.MethodPut:
		return "update"
	case http.MethodPatch:
		return "patch"
	case http.MethodDelete:
		return "delete"
	default:
		return ""
	}
}

func parseKubernetesMutationRoute(path string) (kubernetesMutationRoute, error) {
	if path == "" || path[0] != '/' || strings.HasSuffix(path, "/") || strings.Contains(path, "//") {
		return kubernetesMutationRoute{}, errHelmMutationTransportDenied
	}
	segments := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." || strings.ContainsAny(segment, "\x00\r\n") {
			return kubernetesMutationRoute{}, errHelmMutationTransportDenied
		}
	}
	route := kubernetesMutationRoute{}
	var rest []string
	switch {
	case len(segments) >= 3 && segments[0] == "api":
		route.version, rest = segments[1], segments[2:]
	case len(segments) >= 4 && segments[0] == "apis":
		route.group, route.version, rest = segments[1], segments[2], segments[3:]
	default:
		return kubernetesMutationRoute{}, errHelmMutationTransportDenied
	}
	if !safeDNSSubdomain(route.version) || route.group != "" && !safeDNSSubdomain(route.group) {
		return kubernetesMutationRoute{}, errHelmMutationTransportDenied
	}
	if len(rest) >= 2 && rest[0] == "namespaces" {
		route.namespace, rest = rest[1], rest[2:]
		if !safeDNSSubdomain(route.namespace) {
			return kubernetesMutationRoute{}, errHelmMutationTransportDenied
		}
	}
	if len(rest) != 1 && len(rest) != 2 {
		return kubernetesMutationRoute{}, errHelmMutationTransportDenied
	}
	route.resource = rest[0]
	if !safeDNSSubdomain(route.resource) {
		return kubernetesMutationRoute{}, errHelmMutationTransportDenied
	}
	if len(rest) == 1 {
		route.collection = true
	} else {
		route.name = rest[1]
		if !safeDNSSubdomain(route.name) {
			return kubernetesMutationRoute{}, errHelmMutationTransportDenied
		}
	}
	return route, nil
}

type helmMutationObjectEnvelope struct {
	apiVersion      string
	kind            string
	name            string
	namespace       string
	generateName    string
	uid             string
	resourceVersion string
}

func readHelmMutationRequestBody(request *http.Request, verb string) ([]byte, helmMutationObjectEnvelope, error) {
	if request == nil || request.Body == nil || request.ContentLength < 0 ||
		request.ContentLength > maximumHelmMutationTransportBodyBytes {
		return nil, helmMutationObjectEnvelope{}, errHelmMutationTransportDenied
	}
	contentType := strings.TrimSpace(strings.Split(request.Header.Get("Content-Type"), ";")[0])
	if verb == "patch" {
		if contentType != "application/merge-patch+json" && contentType != "application/strategic-merge-patch+json" &&
			contentType != "application/apply-patch+yaml" {
			return nil, helmMutationObjectEnvelope{}, errHelmMutationTransportDenied
		}
	} else if contentType != "application/json" {
		return nil, helmMutationObjectEnvelope{}, errHelmMutationTransportDenied
	}
	body, err := io.ReadAll(io.LimitReader(request.Body, maximumHelmMutationTransportBodyBytes+1))
	_ = request.Body.Close()
	if err != nil || len(body) == 0 || len(body) > maximumHelmMutationTransportBodyBytes ||
		request.ContentLength != int64(len(body)) || rejectDuplicateJSONKeysBounded(body, 64, 200_000) != nil {
		zeroBytes(body)
		return nil, helmMutationObjectEnvelope{}, errHelmMutationTransportDenied
	}
	if verb == "delete" {
		return body, helmMutationObjectEnvelope{}, nil
	}
	envelope, err := decodeHelmMutationObjectEnvelope(body)
	if err != nil {
		zeroBytes(body)
		return nil, helmMutationObjectEnvelope{}, errHelmMutationTransportDenied
	}
	return body, envelope, nil
}

func decodeHelmMutationObjectEnvelope(body []byte) (helmMutationObjectEnvelope, error) {
	var document map[string]json.RawMessage
	if json.Unmarshal(body, &document) != nil || document == nil {
		return helmMutationObjectEnvelope{}, errHelmMutationTransportDenied
	}
	var envelope helmMutationObjectEnvelope
	if raw := document["apiVersion"]; len(raw) != 0 && json.Unmarshal(raw, &envelope.apiVersion) != nil {
		return helmMutationObjectEnvelope{}, errHelmMutationTransportDenied
	}
	if raw := document["kind"]; len(raw) != 0 && json.Unmarshal(raw, &envelope.kind) != nil {
		return helmMutationObjectEnvelope{}, errHelmMutationTransportDenied
	}
	var metadata map[string]json.RawMessage
	if raw, present := document["metadata"]; present {
		if len(raw) == 0 || json.Unmarshal(raw, &metadata) != nil || metadata == nil {
			return helmMutationObjectEnvelope{}, errHelmMutationTransportDenied
		}
	} else {
		metadata = map[string]json.RawMessage{}
	}
	for key, destination := range map[string]*string{
		"name": &envelope.name, "namespace": &envelope.namespace, "generateName": &envelope.generateName,
		"uid": &envelope.uid, "resourceVersion": &envelope.resourceVersion,
	} {
		if raw := metadata[key]; len(raw) != 0 && json.Unmarshal(raw, destination) != nil {
			return helmMutationObjectEnvelope{}, errHelmMutationTransportDenied
		}
	}
	if strings.ContainsAny(envelope.apiVersion+envelope.kind+envelope.name+envelope.namespace+envelope.generateName+envelope.uid+envelope.resourceVersion, "\x00\r\n") {
		return helmMutationObjectEnvelope{}, errHelmMutationTransportDenied
	}
	return envelope, nil
}

func bindHelmMutationObjectCAS(body []byte, target *helmMutationTransportTarget) ([]byte, error) {
	var document map[string]json.RawMessage
	if json.Unmarshal(body, &document) != nil || document == nil {
		return nil, errHelmMutationTransportDenied
	}
	var metadata map[string]json.RawMessage
	if raw, present := document["metadata"]; present {
		if json.Unmarshal(raw, &metadata) != nil || metadata == nil {
			return nil, errHelmMutationTransportDenied
		}
	} else {
		metadata = map[string]json.RawMessage{}
	}
	values := map[string]string{
		"name": target.name, "uid": target.uid, "resourceVersion": target.resourceVersion,
	}
	if target.namespace != "" {
		values["namespace"] = target.namespace
	}
	for key, value := range values {
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, errHelmMutationTransportDenied
		}
		metadata[key] = encoded
	}
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		return nil, errHelmMutationTransportDenied
	}
	document["metadata"] = metadataJSON
	result, err := json.Marshal(document)
	if err != nil {
		return nil, errHelmMutationTransportDenied
	}
	zeroBytes(body)
	return result, nil
}

func bindHelmMutationCreateIdentity(body []byte, target *helmMutationTransportTarget) ([]byte, error) {
	var document map[string]json.RawMessage
	if json.Unmarshal(body, &document) != nil || document == nil {
		return nil, errHelmMutationTransportDenied
	}
	var metadata map[string]json.RawMessage
	if json.Unmarshal(document["metadata"], &metadata) != nil || metadata == nil {
		return nil, errHelmMutationTransportDenied
	}
	values := map[string]string{"name": target.name}
	if target.namespace != "" {
		values["namespace"] = target.namespace
	}
	for key, value := range values {
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, errHelmMutationTransportDenied
		}
		metadata[key] = encoded
	}
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		return nil, errHelmMutationTransportDenied
	}
	document["metadata"] = metadataJSON
	result, err := json.Marshal(document)
	if err != nil {
		return nil, errHelmMutationTransportDenied
	}
	zeroBytes(body)
	return result, nil
}

func validateHelmStorageMutationEnvelope(
	body []byte,
	target *helmMutationTransportTarget,
	releaseName, verb string,
	response bool,
) (string, string, string, error) {
	if target == nil || !target.storage || target.storageRevision == 0 ||
		(verb != "create" && verb != "update") {
		return "", "", "", helmStorageMutationDenied("TARGET")
	}
	var document map[string]json.RawMessage
	if json.Unmarshal(body, &document) != nil || document == nil {
		return "", "", "", helmStorageMutationDenied("DOCUMENT")
	}
	for key := range document {
		switch key {
		case "apiVersion", "kind", "metadata", "type", "data":
		default:
			return "", "", "", helmStorageMutationDenied("OUTER_FIELDS")
		}
	}
	var apiVersion, kind string
	if json.Unmarshal(document["apiVersion"], &apiVersion) != nil || apiVersion != "v1" ||
		json.Unmarshal(document["kind"], &kind) != nil || kind != "Secret" {
		return "", "", "", helmStorageMutationDenied("TYPE_META")
	}
	var secretType string
	if json.Unmarshal(document["type"], &secretType) != nil || secretType != "helm.sh/release.v1" {
		return "", "", "", helmStorageMutationDenied("SECRET_TYPE")
	}
	var metadata map[string]json.RawMessage
	if json.Unmarshal(document["metadata"], &metadata) != nil || metadata == nil {
		return "", "", "", helmStorageMutationDenied("METADATA")
	}
	for key := range metadata {
		switch key {
		case "name", "namespace", "uid", "resourceVersion", "labels", "creationTimestamp":
		case "managedFields":
			if response && validKubernetesResponseManagedFields(metadata[key]) {
				continue
			}
			return "", "", "", helmStorageMutationDenied("METADATA_MANAGED_FIELDS")
		case "generation":
			if response {
				return "", "", "", helmStorageMutationDenied("METADATA_GENERATION")
			}
			return "", "", "", helmStorageMutationDenied("METADATA_FIELDS")
		case "annotations":
			return "", "", "", helmStorageMutationDenied("METADATA_ANNOTATIONS")
		case "ownerReferences":
			return "", "", "", helmStorageMutationDenied("METADATA_OWNER_REFERENCES")
		case "finalizers":
			return "", "", "", helmStorageMutationDenied("METADATA_FINALIZERS")
		default:
			return "", "", "", helmStorageMutationDenied("METADATA_FIELDS")
		}
	}
	if raw := metadata["creationTimestamp"]; len(raw) != 0 {
		if !response && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return "", "", "", helmStorageMutationDenied("CREATION_TIMESTAMP")
		}
		if response && !validKubernetesResponseTimestamp(raw) {
			return "", "", "", helmStorageMutationDenied("CREATION_TIMESTAMP")
		}
	}
	var labels map[string]string
	if json.Unmarshal(metadata["labels"], &labels) != nil || !validHelmStorageMutationLabels(labels, verb) ||
		labels["owner"] != "helm" || labels["name"] != releaseName ||
		labels["version"] != strconv.FormatUint(uint64(target.storageRevision), 10) {
		return "", "", "", helmStorageMutationDenied("LABELS")
	}
	status := labels["status"]
	allowedDigests := target.storageDigests[verb+"\x00"+status]
	if len(allowedDigests) == 0 {
		return "", "", "", helmStorageMutationDenied("STATUS")
	}
	var data map[string]json.RawMessage
	if json.Unmarshal(document["data"], &data) != nil || len(data) != 1 || len(data["release"]) == 0 {
		return "", "", "", helmStorageMutationDenied("DATA")
	}
	kubernetesEncoded, err := decodeJSONStringBytes(data["release"], defaultMaximumHelmReleaseEncodedBytes)
	if err != nil {
		return "", "", "", helmStorageMutationDenied("OUTER_BASE64")
	}
	defer zeroBytes(kubernetesEncoded)
	helmEncoded, err := decodeBase64Bounded(kubernetesEncoded, defaultMaximumHelmReleaseEncodedBytes)
	if err != nil {
		return "", "", "", helmStorageMutationDenied("HELM_BASE64")
	}
	defer zeroBytes(helmEncoded)
	compressed, err := decodeBase64Bounded(helmEncoded, defaultMaximumHelmReleaseCompressedBytes)
	if err != nil {
		return "", "", "", helmStorageMutationDenied("COMPRESSED_BASE64")
	}
	defer zeroBytes(compressed)
	releaseJSON, err := gunzipHelmReleaseBounded(compressed, defaultMaximumHelmReleaseUncompressedBytes)
	if err != nil || rejectDuplicateJSONKeysBounded(
		releaseJSON, defaultMaximumHelmReleaseDocumentDepth, defaultMaximumHelmReleaseJSONTokens,
	) != nil {
		zeroBytes(releaseJSON)
		return "", "", "", helmStorageMutationDenied("RELEASE_JSON")
	}
	defer zeroBytes(releaseJSON)
	immutableDigest, err := helmReleaseImmutableContentDigest(releaseJSON)
	if err != nil {
		return "", "", "", helmStorageMutationDenied("IMMUTABLE_CONTENT")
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
		return "", "", "", helmStorageMutationDenied("RELEASE_RECORD")
	}
	name, nameErr := decodeJSONStringBytes(record.Name, 253)
	namespace, namespaceErr := decodeJSONStringBytes(record.Namespace, 253)
	defer zeroBytes(name)
	defer zeroBytes(namespace)
	revision, revisionErr := parseStrictJSONUint32(record.Version)
	var info struct {
		Status json.RawMessage `json:"status"`
	}
	if json.Unmarshal(record.Info, &info) != nil {
		return "", "", "", helmStorageMutationDenied("INFO")
	}
	defer zeroBytes(info.Status)
	recordStatus, statusErr := decodeJSONStringBytes(info.Status, 32)
	defer zeroBytes(recordStatus)
	if nameErr != nil || namespaceErr != nil || revisionErr != nil || statusErr != nil ||
		!bytes.Equal(name, []byte(releaseName)) || !bytes.Equal(namespace, []byte(target.namespace)) ||
		revision != target.storageRevision || !bytes.Equal(recordStatus, []byte(status)) {
		return "", "", "", helmStorageMutationDenied("RELEASE_IDENTITY")
	}
	manifest, err := decodeJSONStringBytes(record.Manifest, defaultMaximumHelmReleaseManifestBytes)
	if err != nil || len(bytes.TrimSpace(manifest)) == 0 {
		zeroBytes(manifest)
		return "", "", "", helmStorageMutationDenied("MANIFEST_STRING")
	}
	defer zeroBytes(manifest)
	objects, err := decodeRawStoredHelmManifestBounded(
		manifest, target.namespace, defaultMaximumHelmReleaseObjects,
		defaultMaximumHelmReleaseYAMLNodes, defaultMaximumHelmReleaseDocumentDepth,
	)
	if err != nil {
		return "", "", "", helmStorageMutationDenied("MANIFEST_OBJECTS")
	}
	defer clearRenderedObjects(objects)
	canonical := canonicalObjectSetBytes(objects)
	digestBytes := sha256.Sum256(canonical)
	zeroBytes(canonical)
	digest := fmt.Sprintf("%x", digestBytes[:])
	if _, allowed := allowedDigests[digest+"\x00"+immutableDigest]; !allowed {
		manifestAllowed, immutableAllowed := false, false
		for evidence := range allowedDigests {
			parts := strings.SplitN(evidence, "\x00", 2)
			if len(parts) != 2 {
				continue
			}
			manifestAllowed = manifestAllowed || parts[0] == digest
			immutableAllowed = immutableAllowed || parts[1] == immutableDigest
		}
		reason := "HELM_STORAGE_PAYLOAD_CHANGED"
		if !manifestAllowed {
			reason = "HELM_STORAGE_MANIFEST_CHANGED"
		} else if !immutableAllowed {
			reason = "HELM_STORAGE_IMMUTABLE_CONTENT_CHANGED"
		}
		return "", "", "", fmt.Errorf("%w: %s", errHelmMutationTransportDenied, reason)
	}
	return status, digest, immutableDigest, nil
}

func helmStorageMutationDenied(stage string) error {
	return fmt.Errorf("%w: HELM_STORAGE_%s_INVALID", errHelmMutationTransportDenied, stage)
}

func validHelmStorageMutationLabels(labels map[string]string, verb string) bool {
	if len(labels) != 4 && len(labels) != 5 {
		return false
	}
	for key, value := range labels {
		if !safeOpaqueHelmMetadata(value, 253) {
			return false
		}
		switch key {
		case "name", "owner", "status", "version":
		case "createdAt":
			if verb != "create" || !strictPositiveDecimal(value) {
				return false
			}
		case "modifiedAt":
			if verb != "update" || !strictPositiveDecimal(value) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func strictPositiveDecimal(value string) bool {
	if value == "" || value[0] == '0' && len(value) != 1 {
		return false
	}
	for _, character := range value {
		if character < '0' || character > '9' {
			return false
		}
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	return err == nil && parsed >= 0
}

func validKubernetesResponseTimestamp(raw json.RawMessage) bool {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return true
	}
	var value string
	if json.Unmarshal(raw, &value) != nil || value == "" {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, value)
	return err == nil
}

func validKubernetesResponseManagedFields(raw json.RawMessage) bool {
	var entries []map[string]json.RawMessage
	if json.Unmarshal(raw, &entries) != nil || len(entries) == 0 || len(entries) > 32 {
		return false
	}
	for _, entry := range entries {
		if entry == nil {
			return false
		}
		for key := range entry {
			switch key {
			case "manager", "operation", "apiVersion", "time", "fieldsType", "fieldsV1", "subresource":
			default:
				return false
			}
		}
		var manager, operation, apiVersion, fieldsType, subresource string
		if json.Unmarshal(entry["manager"], &manager) != nil || !safeOpaqueHelmMetadata(manager, 253) ||
			json.Unmarshal(entry["operation"], &operation) != nil || operation != "Apply" && operation != "Update" ||
			json.Unmarshal(entry["apiVersion"], &apiVersion) != nil || !safeKubernetesAPIVersion(apiVersion) ||
			json.Unmarshal(entry["fieldsType"], &fieldsType) != nil || fieldsType != "FieldsV1" {
			return false
		}
		if rawTime := entry["time"]; len(rawTime) != 0 && !validKubernetesResponseTimestamp(rawTime) {
			return false
		}
		if rawSubresource := entry["subresource"]; len(rawSubresource) != 0 {
			if json.Unmarshal(rawSubresource, &subresource) != nil || subresource != "" && subresource != "status" {
				return false
			}
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(entry["fieldsV1"], &fields) != nil || fields == nil {
			return false
		}
	}
	return true
}

func bindHelmMutationDeleteUID(body []byte, target *helmMutationTransportTarget) ([]byte, error) {
	var document map[string]json.RawMessage
	if json.Unmarshal(body, &document) != nil || document == nil {
		return nil, errHelmMutationTransportDenied
	}
	for key := range document {
		switch key {
		case "apiVersion", "kind", "propagationPolicy", "preconditions":
		default:
			return nil, errHelmMutationTransportDenied
		}
	}
	var propagationPolicy string
	if json.Unmarshal(document["propagationPolicy"], &propagationPolicy) != nil || propagationPolicy != "Background" {
		return nil, errHelmMutationTransportDenied
	}
	if raw := document["apiVersion"]; len(raw) != 0 {
		var apiVersion string
		if json.Unmarshal(raw, &apiVersion) != nil || apiVersion != "v1" {
			return nil, errHelmMutationTransportDenied
		}
	}
	if raw := document["kind"]; len(raw) != 0 {
		var kind string
		if json.Unmarshal(raw, &kind) != nil || kind != "DeleteOptions" {
			return nil, errHelmMutationTransportDenied
		}
	}
	var preconditions map[string]json.RawMessage
	if raw := document["preconditions"]; len(raw) != 0 {
		if json.Unmarshal(raw, &preconditions) != nil || preconditions == nil {
			return nil, errHelmMutationTransportDenied
		}
		for key := range preconditions {
			if key != "uid" {
				return nil, errHelmMutationTransportDenied
			}
		}
	}
	if preconditions == nil {
		preconditions = map[string]json.RawMessage{}
	}
	if raw := preconditions["uid"]; len(raw) != 0 {
		var current string
		if json.Unmarshal(raw, &current) != nil || current != target.uid {
			return nil, errHelmMutationTransportDenied
		}
	}
	preconditions["uid"], _ = json.Marshal(target.uid)
	encoded, err := json.Marshal(preconditions)
	if err != nil {
		return nil, errHelmMutationTransportDenied
	}
	document = map[string]json.RawMessage{}
	document["apiVersion"], _ = json.Marshal("v1")
	document["kind"], _ = json.Marshal("DeleteOptions")
	document["propagationPolicy"], _ = json.Marshal("Background")
	document["preconditions"] = encoded
	result, err := json.Marshal(document)
	if err != nil {
		return nil, errHelmMutationTransportDenied
	}
	zeroBytes(body)
	return result, nil
}

func setHelmMutationRequestBody(request *http.Request, body []byte) {
	request.Body = io.NopCloser(bytes.NewReader(body))
	request.ContentLength = int64(len(body))
	request.GetBody = nil
	request.TransferEncoding = nil
}

func readHelmMutationResponseIdentity(response *http.Response) (helmMutationObjectEnvelope, []byte, error) {
	if response == nil || response.Body == nil || response.ContentLength > maximumHelmMutationTransportBodyBytes {
		return helmMutationObjectEnvelope{}, nil, errHelmMutationTransportDenied
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maximumHelmMutationTransportBodyBytes+1))
	_ = response.Body.Close()
	if err != nil || len(body) == 0 || len(body) > maximumHelmMutationTransportBodyBytes ||
		rejectDuplicateJSONKeysBounded(body, 64, 200_000) != nil {
		zeroBytes(body)
		return helmMutationObjectEnvelope{}, nil, errHelmMutationTransportDenied
	}
	envelope, err := decodeHelmMutationObjectEnvelope(body)
	if err != nil {
		zeroBytes(body)
		return helmMutationObjectEnvelope{}, nil, errHelmMutationTransportDenied
	}
	return envelope, body, nil
}

func (target helmMutationTransportTarget) String() string {
	return strings.Join([]string{target.group, target.version, target.resource, target.namespace, target.name}, "/") + ":" + strconv.FormatBool(target.storage)
}
