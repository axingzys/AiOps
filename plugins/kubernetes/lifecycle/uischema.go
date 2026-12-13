package lifecycle

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"gopkg.in/yaml.v3"
)

const UISchemaVersion = "opshub-ui/v1"

const SecretPurposeS3Credentials = "s3-credentials"

func ManagedLifecycleUISchemaPolicy() UISchemaPolicy {
	return UISchemaPolicy{AllowedSecretPurposes: map[string]struct{}{SecretPurposeS3Credentials: {}}}
}

var (
	bindingKeyPattern      = regexp.MustCompile(`^[a-z][A-Za-z0-9._-]{0,63}$`)
	requiredKeyPattern     = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	secretCandidatePattern = regexp.MustCompile(`(?i)(password|passwd|token|secret|private.?key|api.?key|access.?key)`)
)

var allowedControls = map[string]struct{}{
	"text": {}, "textarea": {}, "integer": {}, "number": {}, "boolean": {}, "enum": {},
	"duration": {}, "quantity": {}, "namespace": {}, "storageClass": {},
}

type UIField struct {
	Control     string     `json:"control"`
	Label       string     `json:"label"`
	Description string     `json:"description,omitempty"`
	Placeholder string     `json:"placeholder,omitempty"`
	Options     []UIOption `json:"options,omitempty"`
}

type UIOption struct {
	Label string      `json:"label"`
	Value interface{} `json:"value"`
}

type RequiredWhen struct {
	ValuePath string      `json:"valuePath"`
	Equals    interface{} `json:"equals"`
}

type SecretValueMapping struct {
	Mode          string   `json:"mode"`
	NameValuePath string   `json:"nameValuePath"`
	RequiredKeys  []string `json:"requiredKeys"`
}

type SecretBinding struct {
	Label            string             `json:"label"`
	Required         *bool              `json:"required"`
	RequiredWhen     *RequiredWhen      `json:"requiredWhen,omitempty"`
	SecretPurpose    string             `json:"secretPurpose"`
	AllowedProviders []string           `json:"allowedProviders"`
	ValueMapping     SecretValueMapping `json:"valueMapping"`
}

type UISchema struct {
	SchemaVersion  string                   `json:"schemaVersion"`
	ValueFields    map[string]UIField       `json:"valueFields"`
	SecretBindings map[string]SecretBinding `json:"secretBindings"`
}

type UISchemaPolicy struct {
	AllowedSecretPurposes map[string]struct{}
}

func ParseAndValidateUISchema(raw []byte, valuesSchemaRaw []byte, policy UISchemaPolicy) (UISchema, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	var schema UISchema
	if err := decoder.Decode(&schema); err != nil {
		return UISchema{}, fmt.Errorf("invalid uiSchema: %w", err)
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return UISchema{}, err
	}
	if schema.SchemaVersion != UISchemaVersion {
		return UISchema{}, errors.New("unsupported uiSchema version")
	}
	valuesSchema, err := decodeJSONObject(valuesSchemaRaw)
	if err != nil {
		return UISchema{}, fmt.Errorf("invalid values.schema.json: %w", err)
	}
	reservedPaths := map[string]string{}
	for pointer, field := range schema.ValueFields {
		if _, ok := allowedControls[field.Control]; !ok {
			return UISchema{}, fmt.Errorf("unknown control at %s", pointer)
		}
		if strings.TrimSpace(field.Label) == "" {
			return UISchema{}, fmt.Errorf("value field %s has no label", pointer)
		}
		if _, err := resolveSchemaPointer(valuesSchema, pointer); err != nil {
			return UISchema{}, fmt.Errorf("value field %s: %w", pointer, err)
		}
	}
	for bindingKey, binding := range schema.SecretBindings {
		if !bindingKeyPattern.MatchString(bindingKey) {
			return UISchema{}, fmt.Errorf("invalid secret binding key %s", bindingKey)
		}
		if binding.Required == nil {
			return UISchema{}, fmt.Errorf("secret binding %s must explicitly declare required", bindingKey)
		}
		if strings.TrimSpace(binding.Label) == "" || strings.TrimSpace(binding.SecretPurpose) == "" {
			return UISchema{}, fmt.Errorf("secret binding %s lacks label or purpose", bindingKey)
		}
		if _, allowed := policy.AllowedSecretPurposes[binding.SecretPurpose]; !allowed {
			return UISchema{}, fmt.Errorf("secret binding %s requests an unapproved purpose", bindingKey)
		}
		providers, err := normalizeProviders(binding.AllowedProviders)
		if err != nil {
			return UISchema{}, fmt.Errorf("secret binding %s: %w", bindingKey, err)
		}
		binding.AllowedProviders = providers
		if binding.ValueMapping.Mode != "existingSecret" {
			return UISchema{}, fmt.Errorf("secret binding %s uses unsupported mapping mode", bindingKey)
		}
		if _, err := resolveSchemaPointer(valuesSchema, binding.ValueMapping.NameValuePath); err != nil {
			return UISchema{}, fmt.Errorf("secret binding %s mapping: %w", bindingKey, err)
		}
		if owner, duplicate := reservedPaths[binding.ValueMapping.NameValuePath]; duplicate {
			return UISchema{}, fmt.Errorf("secret bindings %s and %s map the same value path", owner, bindingKey)
		}
		if _, editable := schema.ValueFields[binding.ValueMapping.NameValuePath]; editable {
			return UISchema{}, fmt.Errorf("reserved secret mapping path %s is also editable", binding.ValueMapping.NameValuePath)
		}
		reservedPaths[binding.ValueMapping.NameValuePath] = bindingKey
		if err := validateRequiredKeys(binding.ValueMapping.RequiredKeys); err != nil {
			return UISchema{}, fmt.Errorf("secret binding %s: %w", bindingKey, err)
		}
		if binding.RequiredWhen != nil {
			if *binding.Required {
				return UISchema{}, fmt.Errorf("required secret binding %s cannot declare requiredWhen", bindingKey)
			}
			target, err := resolveSchemaPointer(valuesSchema, binding.RequiredWhen.ValuePath)
			if err != nil || !scalarSchema(target) || !matchesSchemaScalar(target, binding.RequiredWhen.Equals) {
				return UISchema{}, fmt.Errorf("secret binding %s has invalid requiredWhen", bindingKey)
			}
		}
		schema.SecretBindings[bindingKey] = binding
	}
	if candidates := undeclaredSecretCandidates(valuesSchema, reservedPaths); len(candidates) > 0 {
		return UISchema{}, fmt.Errorf("values schema contains undeclared secret-bearing paths: %s", strings.Join(candidates, ", "))
	}
	return schema, nil
}

type ValuesDocument struct {
	APIVersion string                 `json:"apiVersion" yaml:"apiVersion"`
	Values     map[string]interface{} `json:"values" yaml:"values"`
	SecretRefs map[string]string      `json:"secretRefs" yaml:"secretRefs"`
}

func ParseAdvancedValuesYAML(raw []byte) (ValuesDocument, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	var documentNode yaml.Node
	if err := decoder.Decode(&documentNode); err != nil {
		return ValuesDocument{}, fmt.Errorf("invalid values YAML: %w", err)
	}
	if err := validateYAMLNode(&documentNode, "$"); err != nil {
		return ValuesDocument{}, err
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return ValuesDocument{}, errors.New("values YAML must contain exactly one document")
		}
		return ValuesDocument{}, err
	}
	var root map[string]interface{}
	if err := documentNode.Decode(&root); err != nil {
		return ValuesDocument{}, fmt.Errorf("decode values YAML: %w", err)
	}
	for key := range root {
		if key != "apiVersion" && key != "values" && key != "secretRefs" {
			return ValuesDocument{}, fmt.Errorf("unknown values document field %s", key)
		}
	}
	encoded, err := json.Marshal(root)
	if err != nil {
		return ValuesDocument{}, err
	}
	jsonDecoder := json.NewDecoder(bytes.NewReader(encoded))
	jsonDecoder.DisallowUnknownFields()
	jsonDecoder.UseNumber()
	var result ValuesDocument
	if err := jsonDecoder.Decode(&result); err != nil {
		return ValuesDocument{}, fmt.Errorf("invalid values document shape: %w", err)
	}
	if result.APIVersion != "capability.opshub.io/v1" || result.Values == nil || result.SecretRefs == nil {
		return ValuesDocument{}, errors.New("values document requires apiVersion, values, and secretRefs")
	}
	return result, nil
}

func ValidateValuesDocument(document ValuesDocument, schema UISchema, scope capability.SecretScope) (map[string]capability.CanonicalSecretRef, error) {
	for path := range reservedValuePaths(schema) {
		if _, present := resolveValuePointer(document.Values, path); present {
			return nil, fmt.Errorf("RESERVED_VALUE_PATH: %s", path)
		}
	}
	for key := range document.SecretRefs {
		if _, known := schema.SecretBindings[key]; !known {
			return nil, fmt.Errorf("UNKNOWN_SECRET_BINDING: %s", key)
		}
	}
	result := make(map[string]capability.CanonicalSecretRef, len(document.SecretRefs))
	for key, binding := range schema.SecretBindings {
		applicable := true
		required := binding.Required != nil && *binding.Required
		if binding.RequiredWhen != nil {
			actual, present := resolveValuePointer(document.Values, binding.RequiredWhen.ValuePath)
			if !present {
				return nil, fmt.Errorf("SECRET_BINDING_CONDITION_INPUT_MISSING: %s", key)
			}
			if !comparableConditionScalars(actual, binding.RequiredWhen.Equals) {
				return nil, fmt.Errorf("SECRET_BINDING_CONDITION_TYPE_INVALID: %s", key)
			}
			applicable = scalarEqual(actual, binding.RequiredWhen.Equals)
			required = applicable
		}
		raw, supplied := document.SecretRefs[key]
		if required && !supplied {
			return nil, fmt.Errorf("SECRET_BINDING_REQUIRED: %s", key)
		}
		if !applicable && supplied {
			return nil, fmt.Errorf("SECRET_BINDING_NOT_APPLICABLE: %s", key)
		}
		if !supplied {
			continue
		}
		ref, err := capability.ParseSecretRef(raw)
		if err != nil {
			return nil, fmt.Errorf("INVALID_SECRET_REFERENCE: %s", key)
		}
		if err := ref.ValidateScope(scope); err != nil {
			return nil, fmt.Errorf("SECRET_REFERENCE_SCOPE_DENIED: %s", key)
		}
		if !providerAllowed(ref.Provider, binding.AllowedProviders) {
			return nil, fmt.Errorf("SECRET_PROVIDER_DENIED: %s", key)
		}
		result[key] = ref
	}
	return result, nil
}

// InjectSecretBindingNames returns a defensive copy with only server-derived
// deterministic Secret names written to uiSchema-reserved paths. Callers must
// run ValidateValuesDocument first; any pre-filled reserved path remains a
// hard error and is never silently overwritten.
func InjectSecretBindingNames(
	values map[string]interface{},
	schema UISchema,
	names map[string]string,
) (map[string]interface{}, error) {
	encoded, err := json.Marshal(values)
	if err != nil {
		return nil, errors.New("values cannot be copied for Secret name injection")
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	copyOfValues := map[string]interface{}{}
	if err := decoder.Decode(&copyOfValues); err != nil || ensureJSONEOF(decoder) != nil {
		return nil, errors.New("values cannot be copied for Secret name injection")
	}
	for bindingKey, targetName := range names {
		binding, known := schema.SecretBindings[bindingKey]
		if !known || strings.TrimSpace(targetName) != targetName || targetName == "" {
			return nil, errors.New("Secret name injection contains an unknown binding")
		}
		if _, present := resolveValuePointer(copyOfValues, binding.ValueMapping.NameValuePath); present {
			return nil, fmt.Errorf("RESERVED_VALUE_PATH: %s", binding.ValueMapping.NameValuePath)
		}
		if err := setValuePointer(copyOfValues, binding.ValueMapping.NameValuePath, targetName); err != nil {
			return nil, fmt.Errorf("inject Secret binding %s: %w", bindingKey, err)
		}
	}
	return copyOfValues, nil
}

// RemoveInjectedSecretBindingNames verifies and removes only the expected
// deterministic names, reconstructing the user values for requiredWhen and
// reserved-path validation at Worker execution time.
func RemoveInjectedSecretBindingNames(
	values map[string]interface{},
	schema UISchema,
	names map[string]string,
) (map[string]interface{}, error) {
	encoded, err := json.Marshal(values)
	if err != nil {
		return nil, errors.New("values cannot be copied for Secret name verification")
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	copyOfValues := map[string]interface{}{}
	if err := decoder.Decode(&copyOfValues); err != nil || ensureJSONEOF(decoder) != nil {
		return nil, errors.New("values cannot be copied for Secret name verification")
	}
	for bindingKey, expectedName := range names {
		binding, known := schema.SecretBindings[bindingKey]
		if !known || expectedName == "" {
			return nil, errors.New("Secret name verification contains an unknown binding")
		}
		actual, present := resolveValuePointer(copyOfValues, binding.ValueMapping.NameValuePath)
		actualName, stringValue := actual.(string)
		if !present || !stringValue || actualName != expectedName {
			return nil, errors.New("persisted deterministic Secret name changed")
		}
		if err := deleteValuePointer(copyOfValues, binding.ValueMapping.NameValuePath); err != nil {
			return nil, err
		}
	}
	return copyOfValues, nil
}

func CanonicalValuesRequestHash(document ValuesDocument, immutableRequestFields map[string]interface{}) (string, error) {
	canonicalRefs := make(map[string]string, len(document.SecretRefs))
	for key, raw := range document.SecretRefs {
		ref, err := capability.ParseSecretRef(raw)
		if err != nil {
			return "", errors.New("request contains invalid SecretRef")
		}
		canonicalRefs[key] = ref.String()
	}
	payload := map[string]interface{}{
		"apiVersion": document.APIVersion,
		"values":     document.Values,
		"secretRefs": canonicalRefs,
		"request":    immutableRequestFields,
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		return "", err
	}
	digest := sha256.Sum256(bytes.TrimSpace(buffer.Bytes()))
	return hex.EncodeToString(digest[:]), nil
}

func validateYAMLNode(node *yaml.Node, path string) error {
	if node == nil {
		return errors.New("empty values YAML")
	}
	if strings.HasPrefix(node.Tag, "!") && !strings.HasPrefix(node.Tag, "!!") {
		return fmt.Errorf("custom YAML tag is not allowed at %s", path)
	}
	if node.Kind == yaml.AliasNode || node.Anchor != "" {
		return fmt.Errorf("YAML aliases and anchors are not allowed at %s", path)
	}
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) != 1 {
			return errors.New("values YAML must contain one document root")
		}
		return validateYAMLNode(node.Content[0], path)
	}
	if node.Kind == yaml.MappingNode {
		seen := map[string]struct{}{}
		for index := 0; index < len(node.Content); index += 2 {
			key := node.Content[index]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
				return fmt.Errorf("map key must be a string at %s", path)
			}
			if _, duplicate := seen[key.Value]; duplicate {
				return fmt.Errorf("duplicate YAML key %s at %s", key.Value, path)
			}
			seen[key.Value] = struct{}{}
			if err := validateYAMLNode(node.Content[index+1], path+"/"+key.Value); err != nil {
				return err
			}
		}
	}
	if node.Kind == yaml.SequenceNode {
		for index, child := range node.Content {
			if err := validateYAMLNode(child, path+"/"+strconv.Itoa(index)); err != nil {
				return err
			}
		}
	}
	if node.Kind == yaml.ScalarNode && node.Tag == "!!float" {
		value, err := strconv.ParseFloat(node.Value, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			return fmt.Errorf("non-finite number is not allowed at %s", path)
		}
	}
	return nil
}

func decodeJSONObject(raw []byte) (map[string]interface{}, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value map[string]interface{}
	if err := decoder.Decode(&value); err != nil || value == nil {
		return nil, errors.New("expected a JSON object")
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return nil, err
	}
	return value, nil
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra interface{}
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("JSON must contain exactly one value")
	}
	return nil
}

func resolveSchemaPointer(schema map[string]interface{}, pointer string) (map[string]interface{}, error) {
	segments, err := parseJSONPointer(pointer)
	if err != nil || len(segments) == 0 {
		return nil, errors.New("invalid JSON Pointer")
	}
	current := schema
	for _, segment := range segments {
		properties, _ := current["properties"].(map[string]interface{})
		next, _ := properties[segment].(map[string]interface{})
		if next == nil {
			return nil, errors.New("JSON Pointer is not declared by values schema")
		}
		current = next
	}
	return current, nil
}

func parseJSONPointer(pointer string) ([]string, error) {
	if pointer == "" || !strings.HasPrefix(pointer, "/") {
		return nil, errors.New("invalid JSON Pointer")
	}
	raw := strings.Split(pointer[1:], "/")
	result := make([]string, len(raw))
	for index, segment := range raw {
		var builder strings.Builder
		for offset := 0; offset < len(segment); offset++ {
			if segment[offset] != '~' {
				builder.WriteByte(segment[offset])
				continue
			}
			if offset+1 >= len(segment) || (segment[offset+1] != '0' && segment[offset+1] != '1') {
				return nil, errors.New("invalid JSON Pointer escape")
			}
			offset++
			if segment[offset] == '0' {
				builder.WriteByte('~')
			} else {
				builder.WriteByte('/')
			}
		}
		if builder.Len() == 0 {
			return nil, errors.New("empty JSON Pointer segment")
		}
		result[index] = builder.String()
	}
	return result, nil
}

func resolveValuePointer(values map[string]interface{}, pointer string) (interface{}, bool) {
	segments, err := parseJSONPointer(pointer)
	if err != nil {
		return nil, false
	}
	var current interface{} = values
	for _, segment := range segments {
		object, ok := current.(map[string]interface{})
		if !ok {
			return nil, false
		}
		current, ok = object[segment]
		if !ok {
			return nil, false
		}
	}
	return current, true
}

func setValuePointer(values map[string]interface{}, pointer string, value interface{}) error {
	segments, err := parseJSONPointer(pointer)
	if err != nil || len(segments) == 0 {
		return errors.New("invalid reserved value path")
	}
	current := values
	for _, segment := range segments[:len(segments)-1] {
		next, present := current[segment]
		if !present {
			child := map[string]interface{}{}
			current[segment] = child
			current = child
			continue
		}
		child, ok := next.(map[string]interface{})
		if !ok {
			return errors.New("reserved value path crosses a non-object value")
		}
		current = child
	}
	leaf := segments[len(segments)-1]
	if _, present := current[leaf]; present {
		return errors.New("reserved value path is already populated")
	}
	current[leaf] = value
	return nil
}

func deleteValuePointer(values map[string]interface{}, pointer string) error {
	segments, err := parseJSONPointer(pointer)
	if err != nil || len(segments) == 0 {
		return errors.New("invalid reserved value path")
	}
	current := values
	for _, segment := range segments[:len(segments)-1] {
		next, ok := current[segment].(map[string]interface{})
		if !ok {
			return errors.New("reserved value path crosses a non-object value")
		}
		current = next
	}
	leaf := segments[len(segments)-1]
	if _, present := current[leaf]; !present {
		return errors.New("reserved value path is absent")
	}
	delete(current, leaf)
	return nil
}

func normalizeProviders(values []string) ([]string, error) {
	seen := map[string]struct{}{}
	for _, provider := range values {
		if provider != "platform-vault" && provider != "target-kubernetes" {
			return nil, errors.New("unknown secret provider")
		}
		seen[provider] = struct{}{}
	}
	if len(seen) == 0 {
		return nil, errors.New("at least one secret provider is required")
	}
	result := make([]string, 0, len(seen))
	for provider := range seen {
		result = append(result, provider)
	}
	sort.Strings(result)
	return result, nil
}

func providerAllowed(provider capability.SecretRefProvider, allowed []string) bool {
	want := ""
	if provider == capability.SecretProviderOpsHub {
		want = "platform-vault"
	} else if provider == capability.SecretProviderKubernetes {
		want = "target-kubernetes"
	}
	for _, value := range allowed {
		if value == want {
			return true
		}
	}
	return false
}

func validateRequiredKeys(values []string) error {
	if len(values) == 0 {
		return errors.New("requiredKeys must not be empty")
	}
	seen := map[string]struct{}{}
	for _, value := range values {
		if !requiredKeyPattern.MatchString(value) {
			return errors.New("requiredKeys contains an invalid key")
		}
		if _, duplicate := seen[value]; duplicate {
			return errors.New("requiredKeys contains a duplicate")
		}
		seen[value] = struct{}{}
	}
	return nil
}

func scalarSchema(schema map[string]interface{}) bool {
	typeName, _ := schema["type"].(string)
	switch typeName {
	case "string", "integer", "number", "boolean":
		return true
	default:
		return false
	}
}

func matchesSchemaScalar(schema map[string]interface{}, value interface{}) bool {
	typeName, _ := schema["type"].(string)
	switch typeName {
	case "string":
		_, ok := value.(string)
		return ok
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "integer":
		number, ok := value.(json.Number)
		if !ok {
			return false
		}
		_, err := number.Int64()
		return err == nil
	case "number":
		_, ok := value.(json.Number)
		return ok
	default:
		return false
	}
}

func scalarEqual(left, right interface{}) bool {
	leftJSON, leftErr := json.Marshal(left)
	rightJSON, rightErr := json.Marshal(right)
	return leftErr == nil && rightErr == nil && bytes.Equal(leftJSON, rightJSON)
}

func comparableConditionScalars(left, right interface{}) bool {
	kind := func(value interface{}) string {
		switch value.(type) {
		case string:
			return "string"
		case bool:
			return "boolean"
		case json.Number, float64, float32, int, int8, int16, int32, int64,
			uint, uint8, uint16, uint32, uint64:
			return "number"
		default:
			return ""
		}
	}
	leftKind, rightKind := kind(left), kind(right)
	return leftKind != "" && leftKind == rightKind
}

func reservedValuePaths(schema UISchema) map[string]string {
	result := make(map[string]string, len(schema.SecretBindings))
	for key, binding := range schema.SecretBindings {
		result[binding.ValueMapping.NameValuePath] = key
	}
	return result
}

func undeclaredSecretCandidates(valuesSchema map[string]interface{}, reserved map[string]string) []string {
	result := []string{}
	var walk func(map[string]interface{}, string)
	walk = func(current map[string]interface{}, pointer string) {
		properties, _ := current["properties"].(map[string]interface{})
		keys := make([]string, 0, len(properties))
		for key := range properties {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			child, _ := properties[key].(map[string]interface{})
			childPointer := pointer + "/" + strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
			if secretCandidatePattern.MatchString(key) {
				if _, declared := reserved[childPointer]; !declared {
					result = append(result, childPointer)
				}
			}
			walk(child, childPointer)
		}
	}
	walk(valuesSchema, "")
	return result
}
