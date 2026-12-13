package server

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

func projectCapabilityCatalog(snapshot addonCatalogSnapshot) []capability.CatalogItem {
	byKey := make(map[string]addonItem, len(snapshot.Addons))
	for _, item := range snapshot.Addons {
		byKey[item.Key] = item
	}
	result := make([]capability.CatalogItem, 0, len(capability.Definitions()))
	for _, definition := range capability.Definitions() {
		switch definition.Key {
		case "observability":
			result = append(result, projectObservabilityCapability(definition, byKey))
		case "logging":
			result = append(result, projectLoggingCapability(definition, byKey))
		}
	}
	return result
}

func baseCapabilityItem(definition capability.Definition) capability.CatalogItem {
	return capability.CatalogItem{
		Key:                     definition.Key,
		Kind:                    definition.Kind,
		Category:                definition.Category,
		DisplayName:             definition.DisplayName,
		Description:             definition.Description,
		Stability:               definition.Stability,
		CatalogStatus:           capability.CatalogActive,
		DetailRef:               &capability.DetailRef{Kind: "capability", Key: definition.Key},
		ManagementMode:          "None",
		Health:                  capability.HealthUnknown,
		Sync:                    capability.SyncUnknown,
		Compatibility:           capability.CompatibilityUnknown,
		Freshness:               capability.FreshnessUnknown,
		VersionSummary:          capability.VersionSummary{Mode: "none", Versions: []string{}},
		InstallationsPreview:    []capability.InstallationPreview{},
		ActiveOperationsPreview: []capability.OperationSummary{},
		ComponentSummaries:      []capability.ComponentSummary{},
		IntegrationSummaries:    []capability.IntegrationSummary{},
		Conditions:              []capability.Condition{},
		ActionEligibility: []capability.ActionEligibility{
			{Name: capability.ActionCapabilityOpen, State: capability.EligibilityAllowed},
			{Name: capability.ActionInstallationInstall, State: capability.EligibilityDenied, ReasonCode: "MANAGED_INSTALL_DISABLED", Reason: "托管安装尚未在此集群开放"},
			{Name: capability.ActionComponentObserve, State: capability.EligibilityDenied, ReasonCode: "OPERATION_ENGINE_UNAVAILABLE", Reason: "状态刷新引擎尚未开放"},
		},
	}
}

func projectObservabilityCapability(definition capability.Definition, byKey map[string]addonItem) capability.CatalogItem {
	result := baseCapabilityItem(definition)
	metrics, hasMetrics := byKey[addonKeyMetricsAPI]
	prometheus, hasPrometheus := byKey[addonKeyPrometheusDatasource]
	grafana, hasGrafana := byKey[addonKeyGrafana]

	participants := make([]capability.HealthParticipant, 0, 3)
	if hasMetrics {
		component := componentSummaryFromAddon(metrics, "Builtin")
		component.DisplayName = "Metrics API"
		result.ComponentSummaries = append(result.ComponentSummaries, component)
		participants = append(participants, participantFromAddon(metrics, true))
		result.Conditions = append(result.Conditions, conditionsFromAddon(metrics)...)
	}
	if hasPrometheus {
		integration := integrationSummaryFromAddon(prometheus)
		integration.DisplayName = "Prometheus"
		result.IntegrationSummaries = append(result.IntegrationSummaries, integration)
		participants = append(participants, participantFromAddon(prometheus, false))
		result.Conditions = append(result.Conditions, conditionsFromAddon(prometheus)...)
	}
	if hasGrafana {
		integration := integrationSummaryFromAddon(grafana)
		integration.DisplayName = "Grafana"
		result.IntegrationSummaries = append(result.IntegrationSummaries, integration)
		participants = append(participants, participantFromAddon(grafana, false))
		result.Conditions = append(result.Conditions, conditionsFromAddon(grafana)...)
	}
	configured := (hasMetrics && metrics.Configured) || (hasPrometheus && prometheus.Configured) || (hasGrafana && grafana.Configured)
	result.ManagementMode = managementMode(false, configured)
	result.Health = capability.AggregateHealth(configured, participants)
	result.Freshness = capability.AggregateFreshness(participants)
	result.LastObservedAt = oldestObservedAt(metrics, prometheus, grafana)
	return result
}

func projectLoggingCapability(definition capability.Definition, byKey map[string]addonItem) capability.CatalogItem {
	result := baseCapabilityItem(definition)
	logging, ok := byKey[addonKeyLogging]
	if !ok {
		return result
	}
	mode := strings.ToLower(logging.Mode)
	managed := strings.Contains(mode, "managed") || logging.Summary.ManagedByOpsHub
	external := strings.Contains(mode, "external") || strings.Contains(mode, "bound") || (!managed && logging.Configured)
	result.ManagementMode = managementMode(managed, external)
	result.Freshness = observedFreshness(logging)
	result.Health = observedHealth(logging)
	result.LastObservedAt = observedAt(logging)
	result.Conditions = append(result.Conditions, conditionsFromAddon(logging)...)
	if managed {
		component := componentSummaryFromAddon(logging, "Managed")
		component.Key = "alloy"
		component.DisplayName = "Alloy 日志采集"
		result.ComponentSummaries = append(result.ComponentSummaries, component)
	}
	integration := integrationSummaryFromAddon(logging)
	integration.Key = "loki"
	integration.DisplayName = "Loki"
	result.IntegrationSummaries = append(result.IntegrationSummaries, integration)
	if strings.TrimSpace(logging.Version) != "" {
		result.VersionSummary.Mode = "single"
		result.VersionSummary.Versions = []string{logging.Version}
	}
	return result
}

func managementMode(managed, external bool) string {
	switch {
	case managed && external:
		return "Mixed"
	case managed:
		return "Managed"
	case external:
		return "External"
	default:
		return "None"
	}
}

func componentSummaryFromAddon(item addonItem, source string) capability.ComponentSummary {
	presence := "Absent"
	if item.Configured {
		presence = "Present"
	} else if freshnessStatus(item.Freshness) == capability.FreshnessUnknown {
		presence = "Unknown"
	}
	version := optionalString(item.Version)
	return capability.ComponentSummary{
		Key: item.Key, DisplayName: item.Name, Source: source, Presence: presence,
		Health: observedHealth(item), Version: version, Freshness: observedFreshness(item), ObservedAt: observedAt(item),
	}
}

func integrationSummaryFromAddon(item addonItem) capability.IntegrationSummary {
	status := "Unbound"
	if item.Configured {
		status = "Bound"
	}
	return capability.IntegrationSummary{
		Key: item.Key, DisplayName: item.Name, BindingStatus: status, Health: observedHealth(item),
		Freshness: observedFreshness(item), ObservedAt: observedAt(item),
	}
}

func participantFromAddon(item addonItem, required bool) capability.HealthParticipant {
	return capability.HealthParticipant{
		Required: required, Configured: item.Configured, Present: item.Configured,
		Freshness: observedFreshness(item), Health: observedHealth(item),
	}
}

func observedFreshness(item addonItem) capability.FreshnessStatus {
	freshness := freshnessStatus(item.Freshness)
	if freshness == capability.FreshnessFresh && observedAt(item) == nil {
		return capability.FreshnessUnknown
	}
	return freshness
}

func observedHealth(item addonItem) capability.HealthStatus {
	if observedFreshness(item) != capability.FreshnessFresh {
		return capability.HealthUnknown
	}
	return healthStatus(item.Health)
}

func conditionsFromAddon(item addonItem) []capability.Condition {
	result := make([]capability.Condition, 0, len(item.Conditions))
	for _, condition := range item.Conditions {
		result = append(result, capability.Condition{
			Type: condition.Type, Status: condition.Status, Reason: condition.Reason,
			Message: condition.Message, LastTransitionAt: condition.LastTransitionAt,
		})
	}
	return result
}

func healthStatus(value string) capability.HealthStatus {
	switch capability.HealthStatus(value) {
	case capability.HealthHealthy, capability.HealthProgressing, capability.HealthDegraded, capability.HealthSuspended:
		return capability.HealthStatus(value)
	default:
		return capability.HealthUnknown
	}
}

func freshnessStatus(value string) capability.FreshnessStatus {
	switch capability.FreshnessStatus(value) {
	case capability.FreshnessFresh, capability.FreshnessStale:
		return capability.FreshnessStatus(value)
	default:
		return capability.FreshnessUnknown
	}
}

func observedAt(item addonItem) *string {
	value := strings.TrimSpace(item.LastDetectedAt)
	if value == "" {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil || parsed.After(time.Now().Add(time.Minute)) {
		return nil
	}
	formatted := capability.RFC3339(parsed)
	return &formatted
}

func oldestObservedAt(items ...addonItem) *string {
	var oldest time.Time
	for _, item := range items {
		value := observedAt(item)
		if value == nil {
			continue
		}
		parsed, err := time.Parse(time.RFC3339Nano, *value)
		if err == nil && (oldest.IsZero() || parsed.Before(oldest)) {
			oldest = parsed
		}
	}
	if oldest.IsZero() {
		return nil
	}
	value := capability.RFC3339(oldest)
	return &value
}

func optionalString(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}

func filterCapabilityItems(items []capability.CatalogItem, query capability.ListQuery) []capability.CatalogItem {
	filtered := make([]capability.CatalogItem, 0, len(items))
	for _, item := range items {
		if query.Q != "" {
			haystack := strings.ToLower(strings.Join([]string{item.Key, item.DisplayName, item.Description}, " "))
			if !strings.Contains(haystack, strings.ToLower(query.Q)) {
				continue
			}
		}
		if !matchesFilter(query.Filters["category"], item.Category) ||
			!matchesFilter(query.Filters["catalogStatus"], string(item.CatalogStatus)) ||
			!matchesFilter(query.Filters["compatibility"], string(item.Compatibility)) ||
			!matchesFilter(query.Filters["health"], string(item.Health)) ||
			!matchesFilter(query.Filters["freshness"], string(item.Freshness)) ||
			!matchesFilter(query.Filters["managementMode"], item.ManagementMode) {
			continue
		}
		configured := item.ManagementMode != "None"
		if values := query.Filters["configured"]; len(values) > 0 && (values[0] == "true") != configured {
			continue
		}
		active := item.ActiveOperationCount > 0
		if values := query.Filters["hasActiveOperation"]; len(values) > 0 && (values[0] == "true") != active {
			continue
		}
		filtered = append(filtered, item)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		left, right := filtered[i], filtered[j]
		for _, field := range query.Sort {
			comparison := compareCapabilityField(left, right, field.Field)
			if comparison == 0 {
				continue
			}
			if field.Direction == "desc" {
				return comparison > 0
			}
			return comparison < 0
		}
		return left.Key < right.Key
	})
	return filtered
}

func compareCapabilityField(left, right capability.CatalogItem, field string) int {
	switch field {
	case "displayOrder":
		leftDefinition, _ := capability.DefinitionByKey(left.Key)
		rightDefinition, _ := capability.DefinitionByKey(right.Key)
		return leftDefinition.SortOrder - rightDefinition.SortOrder
	case "key":
		return strings.Compare(left.Key, right.Key)
	default:
		return 0
	}
}

func matchesFilter(values []string, actual string) bool {
	if len(values) == 0 {
		return true
	}
	index := sort.SearchStrings(values, actual)
	return index < len(values) && values[index] == actual
}

func paginateCapabilities(clusterID uint, observedAt time.Time, items []capability.CatalogItem, query capability.ListQuery) capability.CatalogPayload {
	total := len(items)
	start := (query.Page - 1) * query.PageSize
	if start > total {
		start = total
	}
	end := start + query.PageSize
	if end > total {
		end = total
	}
	return capability.CatalogPayload{
		SchemaVersion: capability.SchemaVersion,
		ClusterID:     strconv.FormatUint(uint64(clusterID), 10),
		ObservedAt:    capability.RFC3339(observedAt),
		Items:         append([]capability.CatalogItem(nil), items[start:end]...),
		Page:          query.Page, PageSize: query.PageSize, Total: int64(total),
	}
}
