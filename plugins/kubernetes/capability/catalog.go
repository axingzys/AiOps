package capability

import (
	"sort"
	"strings"
)

type SubjectKind string

const (
	SubjectPackage     SubjectKind = "package"
	SubjectComponent   SubjectKind = "component"
	SubjectIntegration SubjectKind = "integration"
)

type CompositionDefinition struct {
	SubjectKind              SubjectKind
	Key                      string
	Role                     string
	ContributesHealth        bool
	ContributesSync          bool
	ContributesCompatibility bool
	SortOrder                int
}

type Definition struct {
	Key         string
	Kind        string
	Category    string
	DisplayName string
	Description string
	Stability   string
	SortOrder   int
	Composition []CompositionDefinition
}

var definitions = []Definition{
	{
		Key:         "observability",
		Kind:        "suite",
		Category:    "observability",
		DisplayName: "可观测性",
		Description: "查看集群实时指标、历史指标与可视化连接状态。",
		Stability:   "beta",
		SortOrder:   10,
		Composition: []CompositionDefinition{
			{SubjectKind: SubjectComponent, Key: "metrics-api", Role: "Required", ContributesHealth: true, ContributesCompatibility: true, SortOrder: 10},
			{SubjectKind: SubjectComponent, Key: "kube-state-metrics", Role: "Optional", ContributesHealth: true, ContributesCompatibility: true, SortOrder: 20},
			{SubjectKind: SubjectIntegration, Key: "prometheus", Role: "Optional", ContributesHealth: true, ContributesCompatibility: true, SortOrder: 30},
			{SubjectKind: SubjectIntegration, Key: "grafana", Role: "Optional", ContributesHealth: true, ContributesCompatibility: true, SortOrder: 40},
		},
	},
	{
		Key:         "logging",
		Kind:        "suite",
		Category:    "observability",
		DisplayName: "日志",
		Description: "集中查看日志采集、存储与外部 Loki 连接状态。",
		Stability:   "beta",
		SortOrder:   20,
		Composition: []CompositionDefinition{
			{SubjectKind: SubjectPackage, Key: "opshub-logging", Role: "Optional", ContributesHealth: true, ContributesSync: true, ContributesCompatibility: true, SortOrder: 10},
			{SubjectKind: SubjectComponent, Key: "alloy", Role: "Optional", ContributesHealth: true, ContributesCompatibility: true, SortOrder: 20},
			{SubjectKind: SubjectIntegration, Key: "loki", Role: "Optional", ContributesHealth: true, ContributesCompatibility: true, SortOrder: 30},
		},
	},
}

func Definitions() []Definition {
	result := make([]Definition, len(definitions))
	copy(result, definitions)
	for index := range result {
		result[index].Composition = append([]CompositionDefinition(nil), result[index].Composition...)
	}
	return result
}

func DefinitionByKey(key string) (Definition, bool) {
	key = strings.TrimSpace(strings.ToLower(key))
	for _, definition := range definitions {
		if definition.Key == key {
			definition.Composition = append([]CompositionDefinition(nil), definition.Composition...)
			return definition, true
		}
	}
	return Definition{}, false
}

func CompositionDTO(definition Definition) []CompositionItem {
	items := make([]CompositionItem, 0, len(definition.Composition))
	for _, item := range definition.Composition {
		items = append(items, CompositionItem{
			SubjectKind:              string(item.SubjectKind),
			Key:                      item.Key,
			Role:                     item.Role,
			ContributesHealth:        item.ContributesHealth,
			ContributesSync:          item.ContributesSync,
			ContributesCompatibility: item.ContributesCompatibility,
			SortOrder:                item.SortOrder,
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].SortOrder != items[j].SortOrder {
			return items[i].SortOrder < items[j].SortOrder
		}
		return items[i].Key < items[j].Key
	})
	return items
}

type HealthParticipant struct {
	Required   bool
	Configured bool
	Present    bool
	Freshness  FreshnessStatus
	Health     HealthStatus
}

// AggregateHealth follows the server-owned fail-closed projection. Optional,
// absent participants do not degrade a configured capability; required missing
// participants do. Any stale or unknown evidence makes the aggregate Unknown.
func AggregateHealth(capabilityConfigured bool, participants []HealthParticipant) HealthStatus {
	if !capabilityConfigured {
		return HealthUnknown
	}
	participating := make([]HealthParticipant, 0, len(participants))
	for _, participant := range participants {
		if participant.Required || participant.Configured || participant.Present {
			participating = append(participating, participant)
		}
	}
	if len(participating) == 0 {
		return HealthUnknown
	}
	for _, participant := range participating {
		if participant.Freshness != FreshnessFresh {
			return HealthUnknown
		}
		if participant.Required && !participant.Configured && !participant.Present {
			return HealthDegraded
		}
	}
	for _, status := range []HealthStatus{HealthDegraded, HealthProgressing, HealthSuspended, HealthUnknown} {
		for _, participant := range participating {
			if participant.Health == status {
				return status
			}
		}
	}
	for _, participant := range participating {
		if participant.Health != HealthHealthy {
			return HealthUnknown
		}
	}
	return HealthHealthy
}

func AggregateFreshness(participants []HealthParticipant) FreshnessStatus {
	if len(participants) == 0 {
		return FreshnessUnknown
	}
	result := FreshnessFresh
	for _, participant := range participants {
		if !participant.Required && !participant.Configured && !participant.Present {
			continue
		}
		switch participant.Freshness {
		case FreshnessUnknown:
			return FreshnessUnknown
		case FreshnessStale:
			result = FreshnessStale
		}
	}
	return result
}

func AggregateCompatibility(configured bool, participants []CompatibilityStatus, entryPaths []CompatibilityStatus) CompatibilityStatus {
	candidates := participants
	if !configured {
		candidates = entryPaths
	}
	if len(candidates) == 0 {
		return CompatibilityUnknown
	}
	if !configured {
		for _, candidate := range candidates {
			if candidate == CompatibilityCompatible {
				return CompatibilityCompatible
			}
		}
		for _, candidate := range candidates {
			if candidate == CompatibilityUnknown {
				return CompatibilityUnknown
			}
		}
		return CompatibilityIncompatible
	}
	for _, candidate := range candidates {
		if candidate == CompatibilityIncompatible {
			return CompatibilityIncompatible
		}
	}
	for _, candidate := range candidates {
		if candidate == CompatibilityUnknown {
			return CompatibilityUnknown
		}
	}
	return CompatibilityCompatible
}
