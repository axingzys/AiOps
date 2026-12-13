// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

// SecretRefBinding is the non-secret, receipt-bound mapping between one exact
// immutable SecretRef and one deterministic materialized Kubernetes Secret.
// A reference may not be inferred from array position: the binding carries the
// canonical URI and must form an exact one-to-one set with request.SecretRefs.
type SecretRefBinding struct {
	BindingKey   string   `json:"bindingKey"`
	SecretRef    string   `json:"secretRef"`
	RequiredKeys []string `json:"requiredKeys,omitempty"`
}

// NormalizeSecretRefBindingsAgainstSchema derives required keys exclusively
// from the verified uiSchema. Client-provided keys are optional hints; when
// present they must equal the schema set. Required/requiredWhen and provider
// policy are evaluated by ValidateValuesDocument.
func NormalizeSecretRefBindingsAgainstSchema(
	schema UISchema,
	bindings []SecretRefBinding,
	requestRefs []capability.CanonicalSecretRef,
	values map[string]interface{},
	scope capability.SecretScope,
) ([]SecretRefBinding, error) {
	documentRefs := make(map[string]string, len(bindings))
	requestedKeys := make(map[string][]string, len(bindings))
	for _, binding := range bindings {
		if strings.TrimSpace(binding.BindingKey) != binding.BindingKey || binding.BindingKey == "" ||
			strings.TrimSpace(binding.SecretRef) != binding.SecretRef || binding.SecretRef == "" {
			return nil, errors.New("SecretRef binding input is invalid")
		}
		if _, duplicate := documentRefs[binding.BindingKey]; duplicate {
			return nil, errors.New("SecretRef binding key is duplicated")
		}
		documentRefs[binding.BindingKey] = binding.SecretRef
		requestedKeys[binding.BindingKey] = append([]string(nil), binding.RequiredKeys...)
	}
	validated, err := ValidateValuesDocument(ValuesDocument{
		APIVersion: "capability.opshub.io/v1", Values: values, SecretRefs: documentRefs,
	}, schema, scope)
	if err != nil {
		return nil, err
	}

	requestedRefSet := make(map[string]struct{}, len(requestRefs))
	for _, ref := range requestRefs {
		canonical := ref.String()
		if canonical == "" || ref.ValidateScope(scope) != nil {
			return nil, errors.New("requested SecretRef is invalid")
		}
		if _, duplicate := requestedRefSet[canonical]; duplicate {
			return nil, errors.New("requested SecretRef is duplicated")
		}
		requestedRefSet[canonical] = struct{}{}
	}
	if len(validated) != len(requestedRefSet) {
		return nil, errors.New("SecretRef binding set differs from the request set")
	}
	keys := make([]string, 0, len(validated))
	for key, ref := range validated {
		if _, exact := requestedRefSet[ref.String()]; !exact {
			return nil, errors.New("SecretRef binding is not in the exact request set")
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	normalized := make([]SecretRefBinding, 0, len(keys))
	for _, key := range keys {
		binding := schema.SecretBindings[key]
		requiredKeys := append([]string(nil), binding.ValueMapping.RequiredKeys...)
		sort.Strings(requiredKeys)
		clientKeys := append([]string(nil), requestedKeys[key]...)
		if len(clientKeys) != 0 {
			sort.Strings(clientKeys)
			if !equalStringSlices(clientKeys, requiredKeys) {
				return nil, errors.New("client Secret required keys differ from verified uiSchema")
			}
		}
		normalized = append(normalized, SecretRefBinding{
			BindingKey: key, SecretRef: validated[key].String(), RequiredKeys: requiredKeys,
		})
	}
	return normalized, nil
}

// BuildSecretMaterializationSpecs validates an exact one-to-one binding set
// and derives server-owned Secret targets. The caller persists only bindings,
// fixed references and target metadata; secret material never enters this
// function or any returned RenderedObject.
func BuildSecretMaterializationSpecs(
	scope capability.SecretScope,
	installationUID string,
	ownershipEpoch uint64,
	refs []capability.CanonicalSecretRef,
	bindings []SecretRefBinding,
) ([]SecretMaterializationSpec, error) {
	if len(refs) == 0 && len(bindings) == 0 {
		return nil, nil
	}
	if strings.TrimSpace(scope.TenantUID) == "" || strings.TrimSpace(scope.ClusterUID) == "" ||
		strings.TrimSpace(scope.Namespace) == "" || strings.TrimSpace(installationUID) != installationUID ||
		installationUID == "" || ownershipEpoch == 0 || len(refs) == 0 || len(refs) != len(bindings) || len(refs) > 64 {
		return nil, errors.New("SecretRef bindings do not match the materialization scope")
	}

	remaining := make(map[string]capability.CanonicalSecretRef, len(refs))
	for _, ref := range refs {
		canonical := ref.String()
		parsed, err := capability.ParseSecretRef(canonical)
		if err != nil || parsed != ref || canonical == "" || ref.ValidateScope(scope) != nil {
			return nil, errors.New("SecretRef bindings contain an invalid fixed reference")
		}
		if _, duplicate := remaining[canonical]; duplicate {
			return nil, errors.New("SecretRef bindings contain a duplicate reference")
		}
		remaining[canonical] = ref
	}

	normalized := append([]SecretRefBinding(nil), bindings...)
	sort.Slice(normalized, func(left, right int) bool {
		return normalized[left].BindingKey < normalized[right].BindingKey
	})
	seenBindingKeys := make(map[string]struct{}, len(normalized))
	result := make([]SecretMaterializationSpec, 0, len(normalized))
	for _, binding := range normalized {
		if !validSecretBindingKey(binding.BindingKey) || strings.TrimSpace(binding.SecretRef) != binding.SecretRef {
			return nil, errors.New("SecretRef binding identity is invalid")
		}
		if _, duplicate := seenBindingKeys[binding.BindingKey]; duplicate {
			return nil, errors.New("SecretRef bindings contain a duplicate binding key")
		}
		seenBindingKeys[binding.BindingKey] = struct{}{}
		ref, found := remaining[binding.SecretRef]
		if !found {
			return nil, errors.New("SecretRef binding is not present in the exact request set")
		}
		delete(remaining, binding.SecretRef)
		requiredKeys, err := canonicalRequiredSecretKeys(binding.RequiredKeys)
		if err != nil || !equalStringSlices(requiredKeys, binding.RequiredKeys) {
			return nil, errors.New("SecretRef binding required keys must be sorted, unique and canonical")
		}

		targetName := MaterializedSecretName(scope.ClusterUID, scope.Namespace, installationUID, binding.BindingKey)
		object := map[string]interface{}{
			"apiVersion": "v1",
			"kind":       "Secret",
			"type":       "Opaque",
			"metadata": map[string]interface{}{
				"name":      targetName,
				"namespace": scope.Namespace,
				"annotations": map[string]interface{}{
					AnnotationInstallationUID: installationUID,
					AnnotationOwnershipEpoch:  strconv.FormatUint(ownershipEpoch, 10),
					AnnotationResourcePolicy:  ResourcePolicyKeep,
				},
			},
		}
		canonical, err := json.Marshal(object)
		if err != nil {
			return nil, fmt.Errorf("encode deterministic Secret target: %w", err)
		}
		result = append(result, SecretMaterializationSpec{
			BindingKey: binding.BindingKey, InstallationUID: installationUID, Reference: ref,
			RequiredKeys: append([]string(nil), requiredKeys...),
			Target: RenderedObject{
				Source:     "server-private/secret-materialization/" + binding.BindingKey,
				APIVersion: "v1", Kind: "Secret", Namespace: scope.Namespace, Name: targetName,
				Object: object, Canonical: canonical,
			},
		})
	}
	if len(remaining) != 0 {
		return nil, errors.New("not every requested SecretRef has an explicit binding")
	}
	if err := ValidateSecretMaterializationSpecs(scope, installationUID, ownershipEpoch, refs, result); err != nil {
		return nil, err
	}
	return result, nil
}

// ValidateSecretMaterializationSpecs is the material-free structural check
// used at both preflight and execution reconstruction boundaries.
func ValidateSecretMaterializationSpecs(
	scope capability.SecretScope,
	installationUID string,
	ownershipEpoch uint64,
	refs []capability.CanonicalSecretRef,
	specs []SecretMaterializationSpec,
) error {
	if len(refs) == 0 && len(specs) == 0 {
		return nil
	}
	if len(refs) == 0 || len(refs) != len(specs) || len(refs) > 64 || ownershipEpoch == 0 || installationUID == "" {
		return errors.New("Secret materialization specifications do not match the fixed references")
	}
	remaining := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		canonical := ref.String()
		if canonical == "" || ref.ValidateScope(scope) != nil {
			return errors.New("Secret materialization reference is outside the authorized scope")
		}
		if _, duplicate := remaining[canonical]; duplicate {
			return errors.New("Secret materialization references contain duplicates")
		}
		remaining[canonical] = struct{}{}
	}
	seenKeys := make(map[string]struct{}, len(specs))
	seenTargets := make(map[string]struct{}, len(specs))
	for _, spec := range specs {
		if !validSecretBindingKey(spec.BindingKey) || spec.InstallationUID != installationUID || spec.Reference.String() == "" {
			return errors.New("Secret materialization specification identity is invalid")
		}
		if _, duplicate := seenKeys[spec.BindingKey]; duplicate {
			return errors.New("Secret materialization specification binding is duplicated")
		}
		seenKeys[spec.BindingKey] = struct{}{}
		if _, found := remaining[spec.Reference.String()]; !found {
			return errors.New("Secret materialization specification has no exact fixed reference")
		}
		delete(remaining, spec.Reference.String())
		required, err := canonicalRequiredSecretKeys(spec.RequiredKeys)
		if err != nil || !equalStringSlices(required, spec.RequiredKeys) {
			return errors.New("Secret materialization specification keys are not canonical")
		}
		_, _, err = canonicalMaterializedSecretTarget(spec, scope.ClusterUID, scope.Namespace)
		if err != nil {
			return err
		}
		annotations, _ := spec.Target.Object["metadata"].(map[string]interface{})["annotations"].(map[string]interface{})
		if annotations[AnnotationOwnershipEpoch] != strconv.FormatUint(ownershipEpoch, 10) ||
			annotations[AnnotationResourcePolicy] != ResourcePolicyKeep {
			return errors.New("Secret materialization retention or ownership epoch is invalid")
		}
		if _, duplicate := seenTargets[spec.Target.Identity()]; duplicate {
			return errors.New("Secret materialization target is duplicated")
		}
		seenTargets[spec.Target.Identity()] = struct{}{}
	}
	if len(remaining) != 0 {
		return errors.New("Secret materialization specification set is incomplete")
	}
	return nil
}

func SecretMaterializationTargetObjects(specs []SecretMaterializationSpec) []RenderedObject {
	result := make([]RenderedObject, len(specs))
	for index := range specs {
		result[index] = specs[index].Target
	}
	return result
}

func validSecretBindingKey(value string) bool {
	return strings.TrimSpace(value) == value && bindingKeyPattern.MatchString(value)
}
