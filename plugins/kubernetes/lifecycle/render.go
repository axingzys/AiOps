package lifecycle

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
)

const RendererVersion = "helm-sdk/v3.19.5+opshub-render/v1"

const (
	AnnotationSharedRBAC     = "opshub.io/shared-rbac"
	AnnotationResourcePolicy = "helm.sh/resource-policy"
	ResourcePolicyKeep       = "keep"
)

type RenderCommand struct {
	ChartArchive         []byte
	ReleaseName          string
	Namespace            string
	Revision             int
	IsUpgrade            bool
	Values               map[string]interface{}
	KubeVersion          string
	APIVersions          []string
	OwnershipAnnotations map[string]string
}

type RenderedObject struct {
	Source     string
	APIVersion string
	Kind       string
	Namespace  string
	Name       string
	Object     map[string]interface{}
	Canonical  []byte
	CRD        bool
	Hook       bool
}

func (object RenderedObject) Identity() string {
	return strings.Join([]string{object.APIVersion, object.Kind, object.Namespace, object.Name}, "/")
}

type RenderedBundle struct {
	RendererVersion string
	CRDs            []RenderedObject
	Regular         []RenderedObject
	Hooks           []RenderedObject
}

// CombinedDisplayBundle returns the public evidence bundle. Helm must never
// execute this bundle: its additional objects are server-derived Secret
// metadata targets, with data and stringData forbidden. The chart-only input
// remains the execution bundle used by Helm and the post-render verifier.
func CombinedDisplayBundle(chart RenderedBundle, specs []SecretMaterializationSpec) (RenderedBundle, error) {
	combined := RenderedBundle{
		RendererVersion: chart.RendererVersion,
		CRDs:            append([]RenderedObject(nil), chart.CRDs...),
		Regular:         append([]RenderedObject(nil), chart.Regular...),
		Hooks:           append([]RenderedObject(nil), chart.Hooks...),
	}
	for _, spec := range specs {
		object := spec.Target
		if object.APIVersion != "v1" || object.Kind != "Secret" || object.CRD || object.Hook ||
			object.Object == nil || object.Source != "server-private/secret-materialization/"+spec.BindingKey {
			return RenderedBundle{}, errors.New("Secret display target is invalid")
		}
		if _, found := object.Object["data"]; found {
			return RenderedBundle{}, errors.New("Secret display target contains data")
		}
		if _, found := object.Object["stringData"]; found {
			return RenderedBundle{}, errors.New("Secret display target contains stringData")
		}
		resource := unstructured.Unstructured{Object: deepCopyJSONMap(object.Object)}
		if resource.GetName() != object.Name || resource.GetNamespace() != object.Namespace ||
			resource.GetAnnotations()[AnnotationResourcePolicy] != ResourcePolicyKeep {
			return RenderedBundle{}, errors.New("Secret display target retention metadata is invalid")
		}
		canonical, err := json.Marshal(resource.Object)
		if err != nil || !bytes.Equal(canonical, object.Canonical) {
			return RenderedBundle{}, errors.New("Secret display target canonical metadata changed")
		}
		combined.Regular = append(combined.Regular, object)
	}
	if err := sortAndValidateObjects(&combined); err != nil {
		return RenderedBundle{}, err
	}
	return combined, nil
}

func (bundle RenderedBundle) Objects() []RenderedObject {
	result := make([]RenderedObject, 0, len(bundle.CRDs)+len(bundle.Regular))
	result = append(result, bundle.CRDs...)
	result = append(result, bundle.Regular...)
	return result
}

func (bundle RenderedBundle) CanonicalBytes() []byte {
	var output bytes.Buffer
	for _, phase := range [][]RenderedObject{bundle.CRDs, bundle.Regular, bundle.Hooks} {
		for _, object := range phase {
			output.WriteString(object.Identity())
			output.WriteByte('\n')
			output.Write(object.Canonical)
			output.WriteByte('\n')
		}
	}
	return output.Bytes()
}

func (bundle RenderedBundle) Digest() string {
	digest := sha256.Sum256(bundle.CanonicalBytes())
	return hex.EncodeToString(digest[:])
}

type Renderer interface {
	Render(ctx context.Context, command RenderCommand) (RenderedBundle, error)
}

type HelmRenderer struct{}

func (HelmRenderer) Render(ctx context.Context, command RenderCommand) (RenderedBundle, error) {
	if err := ctx.Err(); err != nil {
		return RenderedBundle{}, err
	}
	if len(command.ChartArchive) == 0 || strings.TrimSpace(command.ReleaseName) == "" || strings.TrimSpace(command.Namespace) == "" {
		return RenderedBundle{}, errors.New("chart, release name, and namespace are required")
	}
	chart, err := loader.LoadArchive(bytes.NewReader(command.ChartArchive))
	if err != nil {
		return RenderedBundle{}, fmt.Errorf("load immutable chart: %w", err)
	}
	// Helm's install/upgrade actions evaluate dependency conditions before
	// rendering. Preflight must do the same or it can approve resources from a
	// disabled subchart (for example Loki's bundled MinIO) that execution would
	// never submit, breaking both safety and deterministic post-render checks.
	if err := chartutil.ProcessDependencies(chart, command.Values); err != nil {
		return RenderedBundle{}, fmt.Errorf("process immutable chart dependencies: %w", err)
	}
	capabilities := chartutil.DefaultCapabilities.Copy()
	if len(command.APIVersions) > 0 {
		capabilities.APIVersions = append(chartutil.VersionSet(nil), command.APIVersions...)
	}
	if command.KubeVersion != "" {
		version, parseErr := chartutil.ParseKubeVersion(command.KubeVersion)
		if parseErr != nil {
			return RenderedBundle{}, fmt.Errorf("parse target Kubernetes version: %w", parseErr)
		}
		capabilities.KubeVersion = *version
	}
	values, err := chartutil.ToRenderValuesWithSchemaValidation(chart, command.Values, chartutil.ReleaseOptions{
		Name: command.ReleaseName, Namespace: command.Namespace, Revision: command.Revision,
		IsInstall: !command.IsUpgrade, IsUpgrade: command.IsUpgrade,
	}, capabilities, false)
	if err != nil {
		return RenderedBundle{}, fmt.Errorf("validate chart values: %w", err)
	}
	rendered, err := engine.Render(chart, values)
	if err != nil {
		return RenderedBundle{}, fmt.Errorf("render chart: %w", err)
	}
	bundle := RenderedBundle{RendererVersion: RendererVersion, CRDs: []RenderedObject{}, Regular: []RenderedObject{}, Hooks: []RenderedObject{}}
	for _, crd := range chart.CRDObjects() {
		objects, parseErr := decodeRenderedObjects(crd.Filename, crd.File.Data, true, command.OwnershipAnnotations)
		if parseErr != nil {
			return RenderedBundle{}, parseErr
		}
		bundle.CRDs = append(bundle.CRDs, objects...)
	}
	filenames := make([]string, 0, len(rendered))
	for filename := range rendered {
		filenames = append(filenames, filename)
	}
	sort.Strings(filenames)
	for _, filename := range filenames {
		if strings.HasSuffix(filename, "NOTES.txt") {
			continue
		}
		objects, parseErr := decodeRenderedObjects(filename, []byte(rendered[filename]), false, command.OwnershipAnnotations)
		if parseErr != nil {
			return RenderedBundle{}, parseErr
		}
		for _, object := range objects {
			if object.Hook {
				bundle.Hooks = append(bundle.Hooks, object)
			} else {
				bundle.Regular = append(bundle.Regular, object)
			}
		}
	}
	if err := sortAndValidateObjects(&bundle); err != nil {
		return RenderedBundle{}, err
	}
	return bundle, nil
}

func decodeRenderedObjects(source string, manifest []byte, crd bool, ownershipAnnotations map[string]string) ([]RenderedObject, error) {
	decoder := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(manifest), 4096)
	result := []RenderedObject{}
	for document := 1; ; document++ {
		var raw json.RawMessage
		err := decoder.Decode(&raw)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode rendered manifest %s document %d: %w", source, document, err)
		}
		if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			continue
		}
		object := map[string]interface{}{}
		if err := json.Unmarshal(raw, &object); err != nil {
			return nil, fmt.Errorf("decode rendered object %s document %d: %w", source, document, err)
		}
		resource := unstructured.Unstructured{Object: object}
		if resource.GetAPIVersion() == "" || resource.GetKind() == "" || resource.GetName() == "" {
			return nil, fmt.Errorf("rendered object %s document %d lacks apiVersion, kind, or metadata.name", source, document)
		}
		if resource.GetKind() == "Secret" {
			if data, found, _ := unstructured.NestedMap(object, "data"); found && len(data) > 0 {
				return nil, fmt.Errorf("INLINE_SECRET_MATERIAL_FORBIDDEN: Secret/%s contains data", resource.GetName())
			}
			if data, found, _ := unstructured.NestedMap(object, "stringData"); found && len(data) > 0 {
				return nil, fmt.Errorf("INLINE_SECRET_MATERIAL_FORBIDDEN: Secret/%s contains stringData", resource.GetName())
			}
		}
		annotations := resource.GetAnnotations()
		if annotations == nil {
			annotations = map[string]string{}
		}
		for key, value := range ownershipAnnotations {
			if existing, present := annotations[key]; present && existing != value {
				return nil, fmt.Errorf("ownership annotation conflict on %s", resource.GetName())
			}
			annotations[key] = value
		}
		resource.SetAnnotations(annotations)
		if err := applyDefaultRetentionPolicy(&resource); err != nil {
			return nil, fmt.Errorf("apply retention policy to %s: %w", resource.GetName(), err)
		}
		object = resource.Object
		canonical, err := json.Marshal(object)
		if err != nil {
			return nil, fmt.Errorf("canonicalize rendered object: %w", err)
		}
		_, hook := resource.GetAnnotations()["helm.sh/hook"]
		result = append(result, RenderedObject{
			Source: source, APIVersion: resource.GetAPIVersion(), Kind: resource.GetKind(),
			Namespace: resource.GetNamespace(), Name: resource.GetName(), Object: object,
			Canonical: canonical, CRD: crd, Hook: hook,
		})
	}
	return result, nil
}

// applyDefaultRetentionPolicy makes the product's conservative uninstall
// policy part of the immutable rendered manifest. Helm therefore sees the
// exact same keep annotations during preflight and execution.
func applyDefaultRetentionPolicy(resource *unstructured.Unstructured) error {
	keep := false
	switch resource.GetKind() {
	case "PersistentVolumeClaim", "CustomResourceDefinition", "Namespace":
		keep = true
	case "Role", "RoleBinding", "ClusterRole", "ClusterRoleBinding":
		keep = strings.EqualFold(resource.GetAnnotations()[AnnotationSharedRBAC], "true")
	}
	if !keep {
		return nil
	}
	annotations := resource.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	if current, present := annotations[AnnotationResourcePolicy]; present && current != ResourcePolicyKeep {
		return fmt.Errorf("retained resource declares conflicting %s=%q", AnnotationResourcePolicy, current)
	}
	annotations[AnnotationResourcePolicy] = ResourcePolicyKeep
	resource.SetAnnotations(annotations)
	return nil
}

func sortAndValidateObjects(bundle *RenderedBundle) error {
	seen := map[string]struct{}{}
	for _, objects := range [][]RenderedObject{bundle.CRDs, bundle.Regular, bundle.Hooks} {
		for _, object := range objects {
			identity := object.Identity()
			if _, duplicate := seen[identity]; duplicate {
				return fmt.Errorf("duplicate rendered resource %s", identity)
			}
			seen[identity] = struct{}{}
		}
	}
	less := func(values []RenderedObject) func(int, int) bool {
		return func(i, j int) bool { return values[i].Identity() < values[j].Identity() }
	}
	sort.Slice(bundle.CRDs, less(bundle.CRDs))
	sort.Slice(bundle.Regular, less(bundle.Regular))
	sort.Slice(bundle.Hooks, less(bundle.Hooks))
	return nil
}
