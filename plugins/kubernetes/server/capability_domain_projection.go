// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"errors"
	"sort"
	"time"

	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	datarepository "github.com/ydcloud-dy/opshub/plugins/kubernetes/data/repository"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

var errCapabilityDomainProjectionUnavailable = errors.New("capability domain projection is unavailable")

// capabilityDomainReader is deliberately page-oriented so the catalog uses the
// exact same application-service projection as the standalone read APIs. A
// request performs batched domain reads; it never probes each participant.
type capabilityDomainReader interface {
	ListInstallations(context.Context, uint64, capability.ListQuery) (capability.PagedInstallationPayload, error)
	ListIntegrations(context.Context, uint64, capability.ListQuery) (capability.PagedIntegrationPayload, error)
	ListPackages(context.Context, capability.ListQuery) (k8sservice.PagedPackagePayload, error)
	ListComponentObservations(context.Context, uint64) ([]model.ComponentObservation, error)
}

type capabilityDomainReadService struct {
	*k8sservice.CapabilityV2ReadService
	db *gorm.DB
}

func (service *capabilityDomainReadService) ListComponentObservations(ctx context.Context, clusterID uint64) ([]model.ComponentObservation, error) {
	var observations []model.ComponentObservation
	err := service.db.WithContext(ctx).
		Where("cluster_id = ?", clusterID).
		Order("component_key ASC, id ASC").
		Find(&observations).Error
	return observations, err
}

func newCapabilityDomainReader(db *gorm.DB) capabilityDomainReader {
	if db == nil {
		return nil
	}
	return &capabilityDomainReadService{
		CapabilityV2ReadService: k8sservice.NewCapabilityV2ReadService(datarepository.NewCapabilityV2ReadRepository(db)),
		db:                      db,
	}
}

type capabilityDomainProjection struct {
	installations []capability.InstallationSummary
	integrations  []capability.IntegrationBinding
	packages      []k8sservice.PackageSummary
	components    []model.ComponentObservation
}

// capabilityCatalogProjection is the single application projection consumed
// by both capability-v2 and the legacy addon-v1 compatibility adapter. The
// participant snapshot is observed once and the persisted domain is loaded in
// batches once per request; neither transport maintains independent business
// rules or performs participant-shaped database reads.
type capabilityCatalogProjection struct {
	snapshot             addonCatalogSnapshot
	items                []capability.CatalogItem
	packagesByCapability map[string][]capability.AvailablePackage
}

func (h *AddonHandler) buildCapabilityCatalogProjection(
	ctx context.Context,
	clusterID uint,
) (capabilityCatalogProjection, error) {
	snapshot, err := h.buildCapabilityCatalogSnapshot(ctx, clusterID)
	if err != nil {
		return capabilityCatalogProjection{}, err
	}
	return h.projectCapabilityCatalogSnapshot(ctx, uint64(clusterID), snapshot)
}

func (h *AddonHandler) projectCapabilityCatalogSnapshot(
	ctx context.Context,
	clusterID uint64,
	snapshot addonCatalogSnapshot,
) (capabilityCatalogProjection, error) {
	items, packagesByCapability, err := h.projectCapabilityDomain(ctx, clusterID, projectCapabilityCatalog(snapshot))
	if err != nil {
		return capabilityCatalogProjection{}, err
	}
	return capabilityCatalogProjection{
		snapshot: snapshot, items: items, packagesByCapability: packagesByCapability,
	}, nil
}

func (h *AddonHandler) projectCapabilityDomain(
	ctx context.Context,
	clusterID uint64,
	items []capability.CatalogItem,
) ([]capability.CatalogItem, map[string][]capability.AvailablePackage, error) {
	if h.capabilityData == nil {
		return nil, nil, errCapabilityDomainProjectionUnavailable
	}
	domain, err := loadCapabilityDomainProjection(ctx, h.capabilityData, clusterID)
	if err != nil {
		return nil, nil, err
	}
	return mergeCapabilityDomainProjection(items, domain)
}

func loadCapabilityDomainProjection(ctx context.Context, reader capabilityDomainReader, clusterID uint64) (capabilityDomainProjection, error) {
	result := capabilityDomainProjection{
		installations: []capability.InstallationSummary{},
		integrations:  []capability.IntegrationBinding{},
		packages:      []k8sservice.PackageSummary{},
		components:    []model.ComponentObservation{},
	}
	components, err := reader.ListComponentObservations(ctx, clusterID)
	if err != nil {
		return capabilityDomainProjection{}, err
	}
	result.components = components
	for page := 1; ; page++ {
		payload, err := reader.ListInstallations(ctx, clusterID, domainListQuery(page))
		if err != nil {
			return capabilityDomainProjection{}, err
		}
		result.installations = append(result.installations, payload.Items...)
		if len(payload.Items) == 0 || int64(len(result.installations)) >= payload.Total {
			break
		}
	}
	for page := 1; ; page++ {
		payload, err := reader.ListIntegrations(ctx, clusterID, domainListQuery(page))
		if err != nil {
			return capabilityDomainProjection{}, err
		}
		result.integrations = append(result.integrations, payload.Items...)
		if len(payload.Items) == 0 || int64(len(result.integrations)) >= payload.Total {
			break
		}
	}
	for page := 1; ; page++ {
		payload, err := reader.ListPackages(ctx, domainListQuery(page))
		if err != nil {
			return capabilityDomainProjection{}, err
		}
		result.packages = append(result.packages, payload.Items...)
		if len(payload.Items) == 0 || int64(len(result.packages)) >= payload.Total {
			break
		}
	}
	return result, nil
}

func domainListQuery(page int) capability.ListQuery {
	return capability.ListQuery{Page: page, PageSize: capability.MaxPageSize, Filters: map[string][]string{}}
}

func mergeCapabilityDomainProjection(
	items []capability.CatalogItem,
	domain capabilityDomainProjection,
) ([]capability.CatalogItem, map[string][]capability.AvailablePackage, error) {
	definitions := capability.Definitions()
	definitionByKey := make(map[string]capability.Definition, len(definitions))
	packageCapability := map[string]string{}
	integrationCapability := map[string]string{}
	componentCapability := map[string]string{}
	for _, definition := range definitions {
		definitionByKey[definition.Key] = definition
		for _, participant := range definition.Composition {
			switch participant.SubjectKind {
			case capability.SubjectPackage:
				packageCapability[participant.Key] = definition.Key
			case capability.SubjectIntegration:
				integrationCapability[participant.Key] = definition.Key
			case capability.SubjectComponent:
				componentCapability[participant.Key] = definition.Key
			}
		}
	}

	installations := make(map[string][]capability.InstallationSummary)
	for _, installation := range domain.installations {
		if key := packageCapability[installation.PackageKey]; key != "" {
			installations[key] = append(installations[key], installation)
		}
	}
	integrations := make(map[string][]capability.IntegrationBinding)
	for _, integration := range domain.integrations {
		if key := integrationCapability[integration.IntegrationKey]; key != "" {
			integrations[key] = append(integrations[key], integration)
		}
	}
	components := make(map[string][]model.ComponentObservation)
	for _, observation := range domain.components {
		if key := componentCapability[observation.ComponentKey]; key != "" {
			components[key] = append(components[key], observation)
		}
	}
	available := emptyAvailablePackages(items)
	for _, pkg := range domain.packages {
		if key := packageCapability[pkg.PackageKey]; key != "" {
			available[key] = append(available[key], capability.AvailablePackage{
				PackageKey: pkg.PackageKey, DisplayName: pkg.DisplayName,
				Compatibility: pkg.Compatibility, CatalogStatus: pkg.Status,
			})
		}
	}
	for key := range available {
		sort.SliceStable(available[key], func(i, j int) bool {
			return available[key][i].PackageKey < available[key][j].PackageKey
		})
	}

	result := append([]capability.CatalogItem(nil), items...)
	for index := range result {
		definition, ok := definitionByKey[result[index].Key]
		if !ok {
			return nil, nil, errors.New("capability projection contains an unknown definition")
		}
		capabilityInstallations := installations[result[index].Key]
		mergeCapabilityInstallations(&result[index], capabilityInstallations)
		mergeCapabilityComponents(&result[index], components[result[index].Key])
		mergeCapabilityIntegrations(&result[index], integrations[result[index].Key])
		recomputeCapabilityAggregate(&result[index], definition, capabilityInstallations, available[result[index].Key])
	}
	return result, available, nil
}

func emptyAvailablePackages(items []capability.CatalogItem) map[string][]capability.AvailablePackage {
	available := make(map[string][]capability.AvailablePackage, len(items))
	for _, item := range items {
		available[item.Key] = []capability.AvailablePackage{}
	}
	return available
}

func mergeCapabilityComponents(item *capability.CatalogItem, observations []model.ComponentObservation) {
	byKey := make(map[string]capability.ComponentSummary, len(item.ComponentSummaries)+len(observations))
	for _, component := range item.ComponentSummaries {
		byKey[component.Key] = component
	}
	now := time.Now().UTC()
	for _, observation := range observations {
		freshness, health := k8sservice.EffectiveObservationState(observation, now)
		displayName := observation.ComponentKey
		if existing, ok := byKey[observation.ComponentKey]; ok && existing.DisplayName != "" {
			displayName = existing.DisplayName
		}
		var observedAt *string
		if observation.ObservedAt != nil && !observation.ObservedAt.After(now) {
			value := capability.RFC3339(*observation.ObservedAt)
			observedAt = &value
		}
		byKey[observation.ComponentKey] = capability.ComponentSummary{
			Key: observation.ComponentKey, DisplayName: displayName, Source: observation.Source,
			Presence: observation.PresenceStatus, Health: health, Version: observation.Version,
			Freshness: freshness, ObservedAt: observedAt,
		}
		if observation.LastErrorCode != nil {
			item.Conditions = append(item.Conditions, capability.Condition{
				Type: "ObservationSucceeded", Status: "False", Reason: *observation.LastErrorCode,
				Message: "组件状态观测失败，已安排安全重试", LastTransitionAt: capability.RFC3339(observation.UpdatedAt),
			})
		}
	}
	item.ComponentSummaries = item.ComponentSummaries[:0]
	for _, component := range byKey {
		item.ComponentSummaries = append(item.ComponentSummaries, component)
	}
	sort.SliceStable(item.ComponentSummaries, func(i, j int) bool {
		return item.ComponentSummaries[i].Key < item.ComponentSummaries[j].Key
	})
}

func mergeCapabilityInstallations(item *capability.CatalogItem, installations []capability.InstallationSummary) {
	item.LifecycleSummary = capability.LifecycleSummary{}
	item.InstallationCount = int64(len(installations))
	item.InstallationsPreview = item.InstallationsPreview[:0]
	item.ActiveOperationCount = 0
	item.ActiveOperationsPreview = item.ActiveOperationsPreview[:0]
	versions := map[string]struct{}{}
	for _, installation := range installations {
		switch installation.LifecycleStatus {
		case capability.LifecyclePending:
			item.LifecycleSummary.Pending++
		case capability.LifecycleInstalled:
			item.LifecycleSummary.Installed++
		case capability.LifecycleUninstalled:
			item.LifecycleSummary.Uninstalled++
		case capability.LifecycleDetached:
			item.LifecycleSummary.Detached++
		}
		var version *string
		if installation.CurrentRevision != nil {
			value := installation.CurrentRevision.PackageVersion.Version
			version = &value
			versions[value] = struct{}{}
		}
		if len(item.InstallationsPreview) < 3 {
			item.InstallationsPreview = append(item.InstallationsPreview, capability.InstallationPreview{
				ID: installation.ID, PackageKey: installation.PackageKey, Namespace: installation.Namespace,
				ReleaseName: installation.ReleaseName, LifecycleStatus: installation.LifecycleStatus,
				Health: installation.Health, Sync: installation.Sync, Version: version, UpdatedAt: installation.UpdatedAt,
			})
		}
		if installation.ActiveOperation != nil {
			item.ActiveOperationCount++
			if len(item.ActiveOperationsPreview) < 3 {
				item.ActiveOperationsPreview = append(item.ActiveOperationsPreview, *installation.ActiveOperation)
			}
		}
	}
	item.VersionSummary.Mode = "none"
	item.VersionSummary.Versions = make([]string, 0, len(versions))
	for version := range versions {
		item.VersionSummary.Versions = append(item.VersionSummary.Versions, version)
	}
	sort.Strings(item.VersionSummary.Versions)
	if len(item.VersionSummary.Versions) == 1 {
		item.VersionSummary.Mode = "single"
	} else if len(item.VersionSummary.Versions) > 1 {
		item.VersionSummary.Mode = "mixed"
	}
}

func mergeCapabilityIntegrations(item *capability.CatalogItem, bindings []capability.IntegrationBinding) {
	byKey := make(map[string]capability.IntegrationSummary, len(item.IntegrationSummaries)+len(bindings))
	for _, integration := range item.IntegrationSummaries {
		byKey[integration.Key] = integration
	}
	for _, binding := range bindings {
		byKey[binding.IntegrationKey] = capability.IntegrationSummary{
			Key: binding.IntegrationKey, DisplayName: binding.DisplayName, BindingStatus: binding.BindingStatus,
			Health: binding.Health, Freshness: binding.Freshness, ObservedAt: binding.LastObservedAt,
		}
		item.Conditions = append(item.Conditions, binding.Conditions...)
	}
	item.IntegrationSummaries = item.IntegrationSummaries[:0]
	for _, integration := range byKey {
		item.IntegrationSummaries = append(item.IntegrationSummaries, integration)
	}
	sort.SliceStable(item.IntegrationSummaries, func(i, j int) bool {
		return item.IntegrationSummaries[i].Key < item.IntegrationSummaries[j].Key
	})
}

func recomputeCapabilityAggregate(
	item *capability.CatalogItem,
	definition capability.Definition,
	installations []capability.InstallationSummary,
	packages []capability.AvailablePackage,
) {
	required := map[string]bool{}
	for _, participant := range definition.Composition {
		required[participant.Key] = participant.Role == "Required"
	}
	participants := make([]capability.HealthParticipant, 0, len(item.ComponentSummaries)+len(item.IntegrationSummaries)+len(installations))
	managed := item.ManagementMode == "Managed" || item.ManagementMode == "Mixed"
	external := item.ManagementMode == "External" || item.ManagementMode == "Mixed"
	configured := managed || external
	compatibility := make([]capability.CompatibilityStatus, 0, len(item.InstallationsPreview))
	for _, component := range item.ComponentSummaries {
		present := component.Presence == "Present"
		configured = configured || present
		participants = append(participants, capability.HealthParticipant{
			Required: required[component.Key], Configured: present, Present: present,
			Freshness: component.Freshness, Health: component.Health,
		})
		item.LastObservedAt = oldestCapabilityObservation(item.LastObservedAt, component.ObservedAt)
	}
	for _, integration := range item.IntegrationSummaries {
		bound := integration.BindingStatus == "Bound"
		configured, external = configured || bound, external || bound
		participants = append(participants, capability.HealthParticipant{
			Required: required[integration.Key], Configured: bound, Present: bound,
			Freshness: integration.Freshness, Health: integration.Health,
		})
		item.LastObservedAt = oldestCapabilityObservation(item.LastObservedAt, integration.ObservedAt)
	}
	managedSync := make([]capability.SyncStatus, 0, len(installations))
	for _, installation := range installations {
		active := installation.LifecycleStatus == capability.LifecycleInstalled || installation.LifecycleStatus == capability.LifecyclePending
		if !active {
			continue
		}
		configured, managed = true, true
		participants = append(participants, capability.HealthParticipant{
			Required: required[installation.PackageKey], Configured: true, Present: true,
			Freshness: installation.Freshness, Health: installation.Health,
		})
		managedSync = append(managedSync, installation.Sync)
		compatibility = append(compatibility, capability.CompatibilityUnknown)
		item.LastObservedAt = oldestCapabilityObservation(item.LastObservedAt, installation.LastObservedAt)
	}
	item.ManagementMode = managementMode(managed, external)
	item.Health = capability.AggregateHealth(configured, participants)
	item.Freshness = capability.AggregateFreshness(participants)
	if managed {
		item.Sync = aggregateCapabilitySync(managedSync)
	}
	entryCompatibility := make([]capability.CompatibilityStatus, 0, len(packages))
	for _, pkg := range packages {
		if pkg.CatalogStatus != capability.CatalogBlocked {
			entryCompatibility = append(entryCompatibility, pkg.Compatibility)
		}
	}
	item.Compatibility = capability.AggregateCompatibility(configured, compatibility, entryCompatibility)
}

func aggregateCapabilitySync(values []capability.SyncStatus) capability.SyncStatus {
	if len(values) == 0 {
		return capability.SyncUnknown
	}
	result := capability.SyncSynced
	for _, value := range values {
		if value == capability.SyncOutOfSync {
			return capability.SyncOutOfSync
		}
		if value != capability.SyncSynced {
			result = capability.SyncUnknown
		}
	}
	return result
}

func oldestCapabilityObservation(left, right *string) *string {
	if left == nil {
		return right
	}
	if right == nil {
		return left
	}
	l, leftErr := time.Parse(time.RFC3339Nano, *left)
	r, rightErr := time.Parse(time.RFC3339Nano, *right)
	if leftErr != nil {
		return right
	}
	if rightErr != nil || l.Before(r) {
		return left
	}
	return right
}
