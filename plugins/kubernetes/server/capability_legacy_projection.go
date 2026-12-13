// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"errors"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

var errCapabilityLegacyProjectionInvalid = errors.New("capability legacy projection is invalid")

// adaptCapabilityProjectionToLegacyAddons is a transport-only compatibility
// adapter. All health, freshness, lifecycle and binding decisions have already
// been made by the shared capability-v2 domain projection. The adapter keeps
// addon-v1's wire shape and its stricter action allowlist; it never derives
// authorization from capability-v2 view state.
func adaptCapabilityProjectionToLegacyAddons(projection capabilityCatalogProjection) ([]addonItem, error) {
	addons := make([]addonItem, len(projection.snapshot.Addons))
	addonIndex := make(map[string]int, len(addons))
	for index, item := range projection.snapshot.Addons {
		if item.Key == "" {
			return nil, errCapabilityLegacyProjectionInvalid
		}
		if _, duplicate := addonIndex[item.Key]; duplicate {
			return nil, errCapabilityLegacyProjectionInvalid
		}
		addons[index] = cloneLegacyAddonItem(item)
		addonIndex[item.Key] = index
	}
	for _, required := range []string{
		addonKeyMonitoring, addonKeyMetricsAPI, addonKeyPrometheusDatasource,
		addonKeyGrafana, addonKeyLogging, addonKeyTrafficGateway,
	} {
		if _, present := addonIndex[required]; !present {
			return nil, errCapabilityLegacyProjectionInvalid
		}
	}

	capabilities := make(map[string]capability.CatalogItem, len(projection.items))
	for _, item := range projection.items {
		if _, known := capability.DefinitionByKey(item.Key); !known {
			return nil, errCapabilityLegacyProjectionInvalid
		}
		if _, duplicate := capabilities[item.Key]; duplicate {
			return nil, errCapabilityLegacyProjectionInvalid
		}
		capabilities[item.Key] = item
	}
	for _, definition := range capability.Definitions() {
		if _, present := capabilities[definition.Key]; !present {
			return nil, errCapabilityLegacyProjectionInvalid
		}
	}

	observability := capabilities["observability"]
	applyCapabilityAggregateToLegacyAddon(&addons[addonIndex[addonKeyMonitoring]], observability)
	if component, present := capabilityComponentByKey(observability, addonKeyMetricsAPI); present {
		applyCapabilityComponentToLegacyAddon(&addons[addonIndex[addonKeyMetricsAPI]], component)
	}
	if integration, present := capabilityIntegrationByKey(observability, "prometheus"); present {
		applyCapabilityIntegrationToLegacyAddon(&addons[addonIndex[addonKeyPrometheusDatasource]], integration)
	}
	if integration, present := capabilityIntegrationByKey(observability, addonKeyGrafana); present {
		applyCapabilityIntegrationToLegacyAddon(&addons[addonIndex[addonKeyGrafana]], integration)
	}

	logging := capabilities["logging"]
	applyCapabilityAggregateToLegacyAddon(&addons[addonIndex[addonKeyLogging]], logging)
	applyManagedLoggingLegacyDetails(&addons[addonIndex[addonKeyLogging]], logging)
	return addons, nil
}

func cloneLegacyAddonItem(item addonItem) addonItem {
	cloned := item
	cloned.DependsOn = append([]string(nil), item.DependsOn...)
	cloned.AllowedActions = append([]string(nil), item.AllowedActions...)
	cloned.Conditions = append([]addonCondition(nil), item.Conditions...)
	cloned.Actions = make(map[string]bool, len(item.Actions))
	for action, allowed := range item.Actions {
		cloned.Actions[action] = allowed
	}
	return cloned
}

func applyCapabilityAggregateToLegacyAddon(item *addonItem, projected capability.CatalogItem) {
	if item == nil {
		return
	}
	item.Configured = projectedCapabilityConfigured(projected)
	item.Health = legacyProjectedHealth(projected.Health)
	item.Freshness = legacyProjectedFreshness(projected.Freshness)
	if item.Freshness != "Fresh" {
		item.Health = "Unknown"
	}
	item.LastDetectedAt = legacyObservedAt(projected.LastObservedAt)
	if projected.ManagementMode != "None" || !item.Configured {
		item.Mode = legacyManagementMode(projected.ManagementMode)
	}
	item.Status = legacyCapabilityStatus(item.Key, projected, item.Configured, item.Health)
	item.Conditions = legacyCapabilityConditions(projected.Conditions)
	finalizeLegacyProjectedActions(item)
}

func projectedCapabilityConfigured(projected capability.CatalogItem) bool {
	if projected.ManagementMode != "None" || projected.ActiveOperationCount > 0 ||
		projected.LifecycleSummary.Pending > 0 || projected.LifecycleSummary.Installed > 0 {
		return true
	}
	for _, component := range projected.ComponentSummaries {
		if component.Presence == "Present" {
			return true
		}
	}
	for _, integration := range projected.IntegrationSummaries {
		if integration.BindingStatus == "Bound" {
			return true
		}
	}
	return false
}

func applyCapabilityComponentToLegacyAddon(item *addonItem, component capability.ComponentSummary) {
	if item == nil {
		return
	}
	switch component.Presence {
	case "Present":
		item.Configured = true
	case "Absent":
		item.Configured = false
	default:
		item.Configured = false
	}
	item.Health = legacyProjectedHealth(component.Health)
	item.Freshness = legacyProjectedFreshness(component.Freshness)
	if item.Freshness != "Fresh" {
		item.Health = "Unknown"
	}
	item.LastDetectedAt = legacyObservedAt(component.ObservedAt)
	if component.Version != nil {
		item.Version = strings.TrimSpace(*component.Version)
	}
	item.Status = legacyParticipantStatus(item.Key, item.Configured, item.Health, component.Presence == "Unknown")
	finalizeLegacyProjectedActions(item)
}

func applyCapabilityIntegrationToLegacyAddon(item *addonItem, integration capability.IntegrationSummary) {
	if item == nil {
		return
	}
	item.Configured = integration.BindingStatus == "Bound"
	item.Health = legacyProjectedHealth(integration.Health)
	item.Freshness = legacyProjectedFreshness(integration.Freshness)
	if item.Freshness != "Fresh" {
		item.Health = "Unknown"
	}
	item.LastDetectedAt = legacyObservedAt(integration.ObservedAt)
	item.Status = legacyParticipantStatus(item.Key, item.Configured, item.Health, integration.BindingStatus != "Bound" && integration.BindingStatus != "Unbound")
	if item.Configured {
		item.Mode = addonModeBound
	} else {
		item.Mode = addonModeNotConfigured
	}
	finalizeLegacyProjectedActions(item)
}

func applyManagedLoggingLegacyDetails(item *addonItem, projected capability.CatalogItem) {
	if item == nil {
		return
	}
	managed := projected.ManagementMode == "Managed" || projected.ManagementMode == "Mixed"
	item.Summary.ManagedByOpsHub = managed
	if !managed {
		return
	}
	for _, installation := range projected.InstallationsPreview {
		if installation.LifecycleStatus != capability.LifecycleInstalled && installation.LifecycleStatus != capability.LifecyclePending {
			continue
		}
		item.Namespace = installation.Namespace
		if installation.Version != nil {
			item.Version = strings.TrimSpace(*installation.Version)
		}
		return
	}
	if len(projected.VersionSummary.Versions) == 1 {
		item.Version = projected.VersionSummary.Versions[0]
	}
}

func capabilityComponentByKey(item capability.CatalogItem, key string) (capability.ComponentSummary, bool) {
	for _, component := range item.ComponentSummaries {
		if component.Key == key {
			return component, true
		}
	}
	return capability.ComponentSummary{}, false
}

func capabilityIntegrationByKey(item capability.CatalogItem, key string) (capability.IntegrationSummary, bool) {
	for _, integration := range item.IntegrationSummaries {
		if integration.Key == key {
			return integration, true
		}
	}
	return capability.IntegrationSummary{}, false
}

func legacyProjectedHealth(status capability.HealthStatus) string {
	switch status {
	case capability.HealthHealthy, capability.HealthProgressing, capability.HealthDegraded, capability.HealthSuspended:
		return string(status)
	default:
		return "Unknown"
	}
}

func legacyProjectedFreshness(status capability.FreshnessStatus) string {
	switch status {
	case capability.FreshnessFresh, capability.FreshnessStale:
		return string(status)
	default:
		return "Unknown"
	}
}

func legacyObservedAt(value *string) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(*value)
}

func legacyManagementMode(mode string) string {
	switch mode {
	case "Managed":
		return "managed"
	case "External":
		return addonModeExternal
	case "Mixed":
		return addonModeComposed
	default:
		return addonModeNotConfigured
	}
}

func legacyCapabilityStatus(
	key string,
	projected capability.CatalogItem,
	configured bool,
	health string,
) string {
	if projected.ActiveOperationCount > 0 || projected.LifecycleSummary.Pending > 0 || health == string(capability.HealthProgressing) {
		return "Pending"
	}
	if !configured {
		if health == "Unknown" && capabilityHasFailedCondition(projected.Conditions) {
			return "Unknown"
		}
		return addonStatusNotConfigured
	}
	managed := projected.ManagementMode == "Managed" || projected.ManagementMode == "Mixed"
	switch health {
	case string(capability.HealthHealthy):
		if key == addonKeyLogging && managed {
			return "OpsHubManagedReady"
		}
		return addonStatusReady
	case string(capability.HealthDegraded):
		if key == addonKeyLogging && managed {
			return "OpsHubManagedDegraded"
		}
		return addonStatusDegraded
	case string(capability.HealthSuspended):
		return addonStatusDisabled
	default:
		return "Unknown"
	}
}

func legacyParticipantStatus(key string, configured bool, health string, indeterminate bool) string {
	if indeterminate {
		return "Unknown"
	}
	if !configured {
		if key == addonKeyPrometheusDatasource || key == addonKeyGrafana {
			return addonStatusUnbound
		}
		return addonStatusNotConfigured
	}
	switch health {
	case string(capability.HealthHealthy):
		if key == addonKeyPrometheusDatasource || key == addonKeyGrafana {
			return addonStatusBound
		}
		return addonStatusReady
	case string(capability.HealthProgressing):
		return "Pending"
	case string(capability.HealthDegraded):
		return addonStatusDegraded
	case string(capability.HealthSuspended):
		return addonStatusDisabled
	default:
		return "Unknown"
	}
}

func legacyCapabilityConditions(conditions []capability.Condition) []addonCondition {
	result := make([]addonCondition, 0, len(conditions))
	for _, condition := range conditions {
		result = append(result, addonCondition{
			Type: condition.Type, Status: condition.Status, Reason: condition.Reason,
			Message: condition.Message, LastTransitionAt: condition.LastTransitionAt,
		})
	}
	return result
}

func capabilityHasFailedCondition(conditions []capability.Condition) bool {
	for _, condition := range conditions {
		if condition.Status == "False" || condition.Status == "Unknown" {
			return true
		}
	}
	return false
}

func finalizeLegacyProjectedActions(item *addonItem) {
	item.Actions = applyP0AddonActionGates(item.Key, item.Actions)
	if item.Health == "Unknown" || item.Freshness != "Fresh" {
		disableAddonMutationActions(item.Actions)
	}
	item.AllowedActions = enabledAddonActions(item.Actions)
}
