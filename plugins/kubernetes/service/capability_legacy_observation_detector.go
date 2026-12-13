// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

var errLegacyComponentEvidenceUnavailable = errors.New("legacy component evidence is unavailable or stale")

// LegacyAddonComponentDetector is a transition adapter for observations that
// were shadow-imported from addon-v1. It only reads the OpsHub control-plane
// database; it never obtains a Kubernetes client and can therefore run in the
// production read-only composition without creating a hidden cluster write.
type LegacyAddonComponentDetector struct {
	db  *gorm.DB
	now func() time.Time
}

func NewLegacyAddonComponentDetector(db *gorm.DB) *LegacyAddonComponentDetector {
	return &LegacyAddonComponentDetector{db: db, now: func() time.Time { return time.Now().UTC() }}
}

func (detector *LegacyAddonComponentDetector) Observe(ctx context.Context, clusterID uint64, componentKey string) (ComponentObservationResult, error) {
	if detector == nil || detector.db == nil {
		return ComponentObservationResult{}, errLegacyComponentEvidenceUnavailable
	}
	key := strings.ToLower(strings.TrimSpace(componentKey))
	if key != "metrics-api" && key != "monitoring" {
		return ComponentObservationResult{}, errLegacyComponentEvidenceUnavailable
	}
	var addon model.ClusterAddon
	err := detector.db.WithContext(ctx).
		Where("cluster_id = ? AND addon_key = ?", clusterID, key).
		Order("updated_at DESC, id DESC").
		Take(&addon).Error
	if err != nil {
		return ComponentObservationResult{}, err
	}
	if addon.LastDetectedAt == nil || addon.LastDetectedAt.After(detector.now().Add(time.Minute)) || detector.now().Sub(*addon.LastDetectedAt) > observationFreshnessWindow {
		return ComponentObservationResult{}, errLegacyComponentEvidenceUnavailable
	}
	presence, health := legacyComponentState(addon.Status)
	var version *string
	if addon.Version != nil {
		value := strings.TrimSpace(*addon.Version)
		if value != "" {
			version = &value
		}
	}
	return ComponentObservationResult{
		PresenceStatus: presence, Health: health, Version: version,
		CapabilitiesJSON: []byte(`{}`), EvidenceJSONRedacted: []byte(`{"source":"legacy-addon-readonly"}`),
		DetectorVersion: "legacy-addon-readonly/v1",
	}, nil
}

func legacyComponentState(status string) (string, capability.HealthStatus) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "ready", "installed", "externalbound", "realtimeonly", "bound", "opshubmanagedready", "externalhealthy":
		return "Present", capability.HealthHealthy
	case "pending", "installing", "upgrading", "uninstalling":
		return "Present", capability.HealthProgressing
	case "degraded", "failed", "error", "externalunhealthy", "externalbroken", "opshubmanageddegraded":
		return "Present", capability.HealthDegraded
	case "disabled":
		return "Present", capability.HealthSuspended
	case "notconfigured", "unbound":
		return "Absent", capability.HealthUnknown
	default:
		return "Unknown", capability.HealthUnknown
	}
}
