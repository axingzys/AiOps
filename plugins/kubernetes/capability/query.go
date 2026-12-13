package capability

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultPageSize = 20
	MaxPageSize     = 100
)

type QueryError struct {
	Field string
	Value string
}

func (e *QueryError) Error() string {
	return fmt.Sprintf("invalid value %q for query field %s", e.Value, e.Field)
}

type ListQuery struct {
	Q        string
	Page     int
	PageSize int
	Sort     []SortField
	Filters  map[string][]string
}

type SortField struct {
	Field     string
	Direction string
}

type QuerySpec struct {
	ArrayEnums  map[string]map[string]struct{}
	ScalarEnums map[string]map[string]struct{}
	Booleans    map[string]struct{}
	Times       map[string]struct{}
	Scalars     map[string]struct{}
	SortFields  map[string]struct{}
	DefaultSort []SortField
}

var CapabilityQuerySpec = QuerySpec{
	ArrayEnums: map[string]map[string]struct{}{
		"category":       set("observability", "logging", "networking", "security", "other"),
		"catalogStatus":  set("Active", "Deprecated", "Blocked"),
		"compatibility":  set("Compatible", "Incompatible", "Unknown"),
		"health":         set("Healthy", "Progressing", "Degraded", "Suspended", "Unknown"),
		"freshness":      set("Fresh", "Stale", "Unknown"),
		"managementMode": set("Managed", "External", "Mixed", "None"),
	},
	Booleans:    keyset("configured", "hasActiveOperation"),
	SortFields:  keyset("displayOrder", "key"),
	DefaultSort: []SortField{{Field: "displayOrder", Direction: "asc"}, {Field: "key", Direction: "asc"}},
}

var InstallationQuerySpec = QuerySpec{
	ArrayEnums: map[string]map[string]struct{}{
		"lifecycleStatus": set("Pending", "Installed", "Uninstalled", "Detached"),
		"health":          set("Healthy", "Progressing", "Degraded", "Suspended", "Unknown"),
		"sync":            set("Synced", "OutOfSync", "Unknown"),
		"compatibility":   set("Compatible", "Incompatible", "Unknown"),
	},
	Booleans:    keyset("updateAvailable"),
	Scalars:     keyset("capabilityKey", "packageKey", "namespace"),
	SortFields:  keyset("updatedAt", "id"),
	DefaultSort: []SortField{{Field: "updatedAt", Direction: "desc"}, {Field: "id", Direction: "desc"}},
}

var OperationQuerySpec = QuerySpec{
	ArrayEnums: map[string]map[string]struct{}{
		"status":     set("Pending", "Running", "Succeeded", "Failed", "Cancelled"),
		"targetType": set("installation", "integration", "component", "repository", "packageVersion"),
	},
	Scalars:     keyset("action", "targetId", "installationId", "operatorId"),
	Times:       keyset("createdAfter", "createdBefore"),
	SortFields:  keyset("createdAt", "id"),
	DefaultSort: []SortField{{Field: "createdAt", Direction: "desc"}, {Field: "id", Direction: "desc"}},
}

func ParseListQuery(values url.Values, spec QuerySpec) (ListQuery, error) {
	if err := validateQueryFields(values, spec); err != nil {
		return ListQuery{}, err
	}
	result := ListQuery{
		Q: strings.TrimSpace(values.Get("q")), Page: 1, PageSize: DefaultPageSize,
		Filters: make(map[string][]string),
		Sort:    append([]SortField(nil), spec.DefaultSort...),
	}
	var err error
	if raw := strings.TrimSpace(values.Get("page")); raw != "" {
		result.Page, err = positiveInteger("page", raw, 1, 1_000_000)
		if err != nil {
			return ListQuery{}, err
		}
	}
	if raw := strings.TrimSpace(values.Get("pageSize")); raw != "" {
		result.PageSize, err = positiveInteger("pageSize", raw, 1, MaxPageSize)
		if err != nil {
			return ListQuery{}, err
		}
	}

	for field, allowed := range spec.ArrayEnums {
		normalized, parseErr := normalizeAllowedValues(field, values[field], allowed)
		if parseErr != nil {
			return ListQuery{}, parseErr
		}
		if len(normalized) > 0 {
			result.Filters[field] = normalized
		}
	}
	for field, allowed := range spec.ScalarEnums {
		raw := strings.TrimSpace(values.Get(field))
		if raw == "" {
			continue
		}
		if _, ok := allowed[raw]; !ok {
			return ListQuery{}, &QueryError{Field: field, Value: raw}
		}
		result.Filters[field] = []string{raw}
	}
	for field := range spec.Booleans {
		raw := strings.TrimSpace(values.Get(field))
		if raw == "" {
			continue
		}
		if raw != "true" && raw != "false" {
			return ListQuery{}, &QueryError{Field: field, Value: raw}
		}
		result.Filters[field] = []string{raw}
	}
	for field := range spec.Times {
		raw := strings.TrimSpace(values.Get(field))
		if raw == "" {
			continue
		}
		if _, parseErr := time.Parse(time.RFC3339, raw); parseErr != nil {
			return ListQuery{}, &QueryError{Field: field, Value: raw}
		}
		result.Filters[field] = []string{raw}
	}
	for field := range spec.Scalars {
		rawValues := values[field]
		normalized := uniqueSorted(rawValues)
		if len(normalized) > 0 {
			result.Filters[field] = normalized
		}
	}
	if rawSort := strings.TrimSpace(values.Get("sort")); rawSort != "" {
		result.Sort, err = parseSort(rawSort, spec.SortFields)
		if err != nil {
			return ListQuery{}, err
		}
	}
	return result, nil
}

func validateQueryFields(values url.Values, spec QuerySpec) error {
	for field := range values {
		if field == "q" || field == "page" || field == "pageSize" || field == "sort" {
			continue
		}
		if _, ok := spec.ArrayEnums[field]; ok {
			continue
		}
		if _, ok := spec.ScalarEnums[field]; ok {
			continue
		}
		if _, ok := spec.Booleans[field]; ok {
			continue
		}
		if _, ok := spec.Times[field]; ok {
			continue
		}
		if _, ok := spec.Scalars[field]; ok {
			continue
		}
		return &QueryError{Field: field, Value: values.Get(field)}
	}
	return nil
}

func parseSort(raw string, allowed map[string]struct{}) ([]SortField, error) {
	parts := strings.Split(raw, ",")
	result := make([]SortField, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		pair := strings.Split(strings.TrimSpace(part), ":")
		if len(pair) != 2 {
			return nil, &QueryError{Field: "sort", Value: raw}
		}
		field, direction := strings.TrimSpace(pair[0]), strings.ToLower(strings.TrimSpace(pair[1]))
		if _, ok := allowed[field]; !ok || (direction != "asc" && direction != "desc") {
			return nil, &QueryError{Field: "sort", Value: strings.TrimSpace(part)}
		}
		if _, duplicate := seen[field]; duplicate {
			continue
		}
		seen[field] = struct{}{}
		result = append(result, SortField{Field: field, Direction: direction})
	}
	if len(result) == 0 {
		return nil, &QueryError{Field: "sort", Value: raw}
	}
	return result, nil
}

func normalizeAllowedValues(field string, values []string, allowed map[string]struct{}) ([]string, error) {
	result := uniqueSorted(values)
	for _, value := range result {
		if _, ok := allowed[value]; !ok {
			return nil, &QueryError{Field: field, Value: value}
		}
	}
	return result, nil
}

func uniqueSorted(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	for _, raw := range values {
		value := strings.TrimSpace(raw)
		if value != "" {
			seen[value] = struct{}{}
		}
	}
	result := make([]string, 0, len(seen))
	for value := range seen {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func positiveInteger(field, raw string, minimum, maximum int) (int, error) {
	value, err := strconv.Atoi(raw)
	if err != nil || value < minimum || value > maximum {
		return 0, &QueryError{Field: field, Value: raw}
	}
	return value, nil
}

func set(values ...string) map[string]struct{} { return keyset(values...) }
func keyset(values ...string) map[string]struct{} {
	result := make(map[string]struct{}, len(values))
	for _, value := range values {
		result[value] = struct{}{}
	}
	return result
}
