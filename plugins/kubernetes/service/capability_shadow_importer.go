package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const capabilityShadowImportVersion = "capability-v2-shadow-v2"

type legacyDomainRouteProjection struct {
	TargetType      string
	CanonicalRoute  string
	SupersededIssue string
}

type CapabilityShadowImportReport struct {
	Processed uint64 `json:"processed"`
	Mapped    uint64 `json:"mapped"`
	Issues    uint64 `json:"issues"`
}

// RunCapabilityV2ShadowImport copies only sanitized, read-only projections of
// legacy rows. It never changes legacy tables and never grants new-engine
// ownership. Every source row receives either a mapping or a migration issue.
func RunCapabilityV2ShadowImport(ctx context.Context, db *gorm.DB) (CapabilityShadowImportReport, error) {
	if db == nil {
		return CapabilityShadowImportReport{}, errors.New("shadow import database is nil")
	}
	now := time.Now().UTC()
	report := CapabilityShadowImportReport{}
	if err := markShadowImportCheckpoint(ctx, db, now, "Running", report); err != nil {
		return report, err
	}

	var addons []model.ClusterAddon
	if err := db.WithContext(ctx).Unscoped().Order("id ASC").Find(&addons).Error; err != nil {
		return report, failShadowImportCheckpoint(ctx, db, now, report, err)
	}
	for index := range addons {
		report.Processed++
		outcome, err := importLegacyAddon(ctx, db, &addons[index], now)
		if err != nil {
			return report, failShadowImportCheckpoint(ctx, db, now, report, err)
		}
		if outcome == "mapped" {
			report.Mapped++
		} else {
			report.Issues++
		}
	}

	var tasks []model.ClusterAddonTask
	if err := db.WithContext(ctx).Unscoped().Order("id ASC").Find(&tasks).Error; err != nil {
		return report, failShadowImportCheckpoint(ctx, db, now, report, err)
	}
	for index := range tasks {
		report.Processed++
		outcome, err := importLegacyTask(ctx, db, &tasks[index], now)
		if err != nil {
			return report, failShadowImportCheckpoint(ctx, db, now, report, err)
		}
		if outcome == "mapped" {
			report.Mapped++
		} else {
			report.Issues++
		}
	}
	if err := markShadowImportCheckpoint(ctx, db, now, "Succeeded", report); err != nil {
		return report, err
	}
	return report, nil
}

func importLegacyAddon(ctx context.Context, db *gorm.DB, source *model.ClusterAddon, now time.Time) (string, error) {
	checksum, err := legacyAddonSourceChecksum(source)
	if err != nil {
		return "", err
	}
	if outcome, err := existingShadowMapping(ctx, db, source.TableName(), source.ID, checksum, now); err != nil || outcome != "" {
		return outcome, err
	}

	switch strings.ToLower(strings.TrimSpace(source.AddonKey)) {
	case "prometheus-datasource", "grafana":
		return "mapped", db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			target, err := upsertLegacyIntegration(tx, source, legacyIntegrationKey(source.AddonKey), now)
			if err != nil {
				return err
			}
			return createShadowMapping(tx, source.TableName(), source.ID, checksum, "integration", target.UID, now)
		})
	case "logging":
		if isExternalLegacyMode(source.Mode) {
			return "mapped", db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				target, err := upsertLegacyIntegration(tx, source, "loki", now)
				if err != nil {
					return err
				}
				return createShadowMapping(tx, source.TableName(), source.ID, checksum, "integration", target.UID, now)
			})
		}
		return "issue", createMigrationIssue(ctx, db, source.TableName(), source.ID, source.ClusterID, "LEGACY_MANAGED_INSTALLATION_REQUIRES_REVIEW", ginlessEvidence(source), now)
	case "metrics-api", "monitoring":
		return "mapped", db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			target, err := upsertLegacyComponentObservation(tx, source, now)
			if err != nil {
				return err
			}
			return createShadowMapping(tx, source.TableName(), source.ID, checksum, "componentObservation", target.UID, now)
		})
	default:
		if projection, ok := legacyAddonDomainRoute(source.AddonKey); ok {
			return "mapped", db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				targetUID := capability.DeterministicUID(
					nonZeroTime(source.CreatedAt, now),
					"legacy-domain-route",
					fmt.Sprintf("%d/%s", source.ClusterID, projection.CanonicalRoute),
				)
				if err := createShadowMapping(tx, source.TableName(), source.ID, checksum, projection.TargetType, targetUID, now); err != nil {
					return err
				}
				return resolveSupersededMigrationIssue(
					tx,
					source.TableName(),
					source.ID,
					projection.SupersededIssue,
					"已显式映射到 "+projection.CanonicalRoute+"；该映射不授予 capability-v2 写权限。",
					now,
				)
			})
		}
		return "issue", createMigrationIssue(ctx, db, source.TableName(), source.ID, source.ClusterID, "UNKNOWN_LEGACY_ADDON", ginlessEvidence(source), now)
	}
}

func legacyAddonSourceChecksum(source *model.ClusterAddon) (string, error) {
	if source == nil || source.ID == 0 || source.ClusterID == 0 {
		return "", ErrCapabilityOwnershipMigrationInvalid
	}
	return capability.RequestHash(map[string]interface{}{
		"id": source.ID, "clusterId": source.ClusterID, "addonKey": source.AddonKey,
		"displayName": source.DisplayName, "mode": source.Mode, "status": source.Status,
		"namespace": source.Namespace, "version": source.Version, "lastDetectedAt": source.LastDetectedAt,
	})
}

func legacyAddonDomainRoute(addonKey string) (legacyDomainRouteProjection, bool) {
	switch strings.ToLower(strings.TrimSpace(addonKey)) {
	case "traffic-gateway":
		return legacyDomainRouteProjection{
			TargetType:      "networkWorkbench",
			CanonicalRoute:  "/kubernetes/network/traffic-governance",
			SupersededIssue: "MOVED_TO_NETWORK_DOMAIN",
		}, true
	case "volume-browser":
		return legacyDomainRouteProjection{
			TargetType:      "storageWorkbench",
			CanonicalRoute:  "/kubernetes/storage",
			SupersededIssue: "UNKNOWN_LEGACY_ADDON",
		}, true
	default:
		return legacyDomainRouteProjection{}, false
	}
}

func resolveSupersededMigrationIssue(db *gorm.DB, table string, id uint64, reason, note string, now time.Time) error {
	if db == nil {
		return errors.New("migration issue database is nil")
	}
	return db.Model(&model.MigrationIssue{}).
		Where(
			"source_table = ? AND source_pk = ? AND source_fragment = ? AND reason_code = ? AND resolution_status = ?",
			table,
			strconv.FormatUint(id, 10),
			"record",
			reason,
			"Unresolved",
		).
		Updates(map[string]interface{}{
			"resolution_status": "Resolved",
			"resolution_note":   note,
			"resolved_at":       now,
			"updated_at":        now,
		}).Error
}

func importLegacyTask(ctx context.Context, db *gorm.DB, source *model.ClusterAddonTask, now time.Time) (string, error) {
	checksum, err := capability.RequestHash(map[string]interface{}{
		"id": source.ID, "taskId": source.TaskID, "clusterId": source.ClusterID,
		"addonKey": source.AddonKey, "action": source.Action, "status": source.Status,
		"percent": source.Percent, "startedAt": source.StartedAt, "finishedAt": source.FinishedAt,
	})
	if err != nil {
		return "", err
	}
	if outcome, err := existingShadowMapping(ctx, db, source.TableName(), source.ID, checksum, now); err != nil || outcome != "" {
		return outcome, err
	}
	return "mapped", db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		operation := legacyTaskOperation(source, now)
		var existing model.Operation
		err := tx.Where("legacy_task_id = ?", source.ID).Take(&existing).Error
		switch {
		case err == nil:
			operation = existing
		case errors.Is(err, gorm.ErrRecordNotFound):
			if err := tx.Create(&operation).Error; err != nil {
				return err
			}
			event := model.OperationEvent{
				CapabilityV2Identity: model.CapabilityV2Identity{UID: capability.DeterministicUID(operation.CreatedAt, "legacy-operation-event", strconv.FormatUint(source.ID, 10))},
				OperationID:          operation.ID, Sequence: 1, StepKey: "legacy-import", Level: "Warning",
				Code: "LEGACY_TASK_NOT_RECOVERABLE", Message: "旧任务仅供审计查看，无法由新引擎恢复", DetailsJSON: `{}`, CreatedAt: operation.CreatedAt,
			}
			if err := tx.Create(&event).Error; err != nil {
				return err
			}
		default:
			return err
		}
		return createShadowMapping(tx, source.TableName(), source.ID, checksum, "operation", operation.UID, now)
	})
}

func existingShadowMapping(ctx context.Context, db *gorm.DB, table string, id uint64, checksum string, now time.Time) (string, error) {
	var mapping model.MigrationMapping
	err := db.WithContext(ctx).Where("source_table = ? AND source_pk = ? AND source_fragment = ?", table, strconv.FormatUint(id, 10), "record").Take(&mapping).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if mapping.SourceChecksum == checksum {
		return "mapped", nil
	}
	clusterID := uint64(0)
	if err := createMigrationIssue(ctx, db, table, id, clusterID, "LEGACY_SOURCE_CHANGED_AFTER_IMPORT", map[string]interface{}{"previousTargetType": mapping.TargetType}, now); err != nil {
		return "", err
	}
	return "issue", nil
}

func upsertLegacyIntegration(db *gorm.DB, source *model.ClusterAddon, key string, now time.Time) (model.IntegrationBinding, error) {
	var existing model.IntegrationBinding
	err := db.Where("cluster_id = ? AND integration_key = ?", source.ClusterID, key).Take(&existing).Error
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return model.IntegrationBinding{}, err
	}
	endpoint := sanitizedLegacyEndpoint(source.ConfigJSON)
	createdAt := nonZeroTime(source.CreatedAt, now)
	binding := model.IntegrationBinding{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: capability.DeterministicUID(createdAt, "legacy-integration", fmt.Sprintf("%d/%s", source.ClusterID, key))},
		ClusterID:            source.ClusterID, IntegrationKey: key, EndpointURL: endpoint,
		TLSConfigJSON: `{}`, ConfigJSON: `{}`, BindingStatus: legacyBindingStatus(source.Status),
		Generation: 1, ObservedGeneration: 0, HealthStatus: string(capability.HealthUnknown), CapabilitiesJSON: `{}`,
		LastTestedAt: source.LastDetectedAt, CreatedBy: source.InstalledBy, UpdatedBy: source.InstalledBy,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: createdAt, UpdatedAt: nonZeroTime(source.UpdatedAt, now)},
	}
	if err := db.Create(&binding).Error; err != nil {
		return model.IntegrationBinding{}, err
	}
	return binding, nil
}

func upsertLegacyComponentObservation(db *gorm.DB, source *model.ClusterAddon, now time.Time) (model.ComponentObservation, error) {
	key := strings.ToLower(strings.TrimSpace(source.AddonKey))
	var existing model.ComponentObservation
	err := db.Where("cluster_id = ? AND component_key = ?", source.ClusterID, key).Take(&existing).Error
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return model.ComponentObservation{}, err
	}
	createdAt := nonZeroTime(source.CreatedAt, now)
	observation := model.ComponentObservation{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: capability.DeterministicUID(createdAt, "legacy-component", fmt.Sprintf("%d/%s", source.ClusterID, key))},
		ClusterID:            source.ClusterID, ComponentKey: key, Source: "LegacyImport",
		PresenceStatus: legacyPresenceStatus(source.Status), HealthStatus: string(capability.HealthUnknown), Version: source.Version,
		CapabilitiesJSON: `{}`, EvidenceJSONRedacted: `{}`, DetectorKey: "legacy-addon-readonly", DetectorVersion: "v1",
		ObservedAt: source.LastDetectedAt, ConsecutiveFailures: 0, NextProbeAt: now,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: createdAt, UpdatedAt: nonZeroTime(source.UpdatedAt, now)},
	}
	if source.LastDetectedAt != nil {
		expiresAt := source.LastDetectedAt.Add(observationFreshnessWindow)
		observation.ExpiresAt = &expiresAt
	}
	if err := db.Create(&observation).Error; err != nil {
		return model.ComponentObservation{}, err
	}
	return observation, nil
}

func legacyTaskOperation(source *model.ClusterAddonTask, now time.Time) model.Operation {
	createdAt := nonZeroTime(source.CreatedAt, now)
	clusterID := source.ClusterID
	requestID := strings.TrimSpace(valueOrEmpty(source.RequestID))
	if requestID == "" {
		requestID = "legacy-task-" + strconv.FormatUint(source.ID, 10)
	}
	idempotencyKey := strings.TrimSpace(valueOrEmpty(source.IdempotencyKey))
	if idempotencyKey == "" {
		idempotencyKey = "legacy:" + strconv.FormatUint(source.ID, 10)
	}
	status := model.OperationStatusFailed
	switch strings.ToLower(strings.TrimSpace(source.Status)) {
	case "success", "succeeded", "completed":
		status = model.OperationStatusSucceeded
	case "cancelled", "canceled":
		status = model.OperationStatusCancelled
	}
	errorCode := "LEGACY_TASK_NOT_RECOVERABLE"
	errorMessage := "旧任务仅供审计查看，无法由新引擎恢复"
	requestHash, _ := capability.RequestHash(map[string]interface{}{"legacyTaskId": source.ID, "taskId": source.TaskID})
	step := "旧任务不可恢复"
	operatorName := strings.TrimSpace(valueOrEmpty(source.OperatorName))
	if operatorName == "" {
		operatorName = "legacy-operator"
	}
	return model.Operation{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: capability.DeterministicUID(createdAt, "legacy-operation", strconv.FormatUint(source.ID, 10))},
		TargetType:           "legacyAddon", TargetUID: capability.DeterministicUID(createdAt, "legacy-addon-target", fmt.Sprintf("%d/%s", source.ClusterID, source.AddonKey)),
		ClusterID: &clusterID, Action: legacyAction(source.Action), ScopeKey: fmt.Sprintf("cluster/%d/legacy/%s", source.ClusterID, source.AddonKey),
		Status: status, ExecutionPhase: "LegacyReadOnly", RequestID: requestID, IdempotencyKey: idempotencyKey,
		RequestHash: requestHash, CommandJSONRedacted: `{"legacyTask":true}`, CurrentStep: &step,
		CompletedSteps: uint32(clampInt(source.Percent, 0, 100)), TotalSteps: 100, MaxAttempts: 0, NotBefore: createdAt,
		ErrorCode: &errorCode, ErrorMessage: &errorMessage, ErrorDetailsJSON: `{"recoverable":false,"source":"legacy-task"}`,
		OperatorID: source.OperatorID, OperatorName: operatorName, LegacyTaskID: &source.ID,
		StartedAt: source.StartedAt, FinishedAt: completedAt(source, now),
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: createdAt, UpdatedAt: nonZeroTime(source.UpdatedAt, now)},
	}
}

func createShadowMapping(db *gorm.DB, table string, id uint64, checksum, targetType, targetUID string, now time.Time) error {
	mapping := model.MigrationMapping{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: capability.DeterministicUID(now, "legacy-mapping", table+"/"+strconv.FormatUint(id, 10))},
		SourceTable:          table, SourcePK: strconv.FormatUint(id, 10), SourceFragment: "record", SourceChecksum: checksum,
		TargetType: targetType, TargetUID: targetUID, MigrationVersion: capabilityShadowImportVersion, MigratedAt: now, CreatedAt: now,
	}
	return db.Create(&mapping).Error
}

func createMigrationIssue(ctx context.Context, db *gorm.DB, table string, id, clusterID uint64, reason string, evidence map[string]interface{}, now time.Time) error {
	evidenceJSON, _ := json.Marshal(evidence)
	pk := strconv.FormatUint(id, 10)
	issue := model.MigrationIssue{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: capability.DeterministicUID(now, "legacy-migration-issue", table+"/"+pk+"/"+reason)},
		SourceTable:          table, SourcePK: pk, SourceFragment: "record", ReasonCode: reason,
		EvidenceJSONRedacted: string(evidenceJSON), Severity: "Warning", ResolutionStatus: "Unresolved",
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
	}
	if clusterID != 0 {
		issue.ClusterID = &clusterID
	}
	var existing model.MigrationIssue
	err := db.WithContext(ctx).Where("source_table = ? AND source_pk = ? AND source_fragment = ? AND reason_code = ?", table, pk, "record", reason).Take(&existing).Error
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return db.WithContext(ctx).Create(&issue).Error
}

func markShadowImportCheckpoint(ctx context.Context, db *gorm.DB, now time.Time, status string, report CapabilityShadowImportReport) error {
	reportJSON, _ := json.Marshal(report)
	var checkpoint model.MigrationCheckpoint
	err := db.WithContext(ctx).Where("importer_key = ? AND source_table = ?", "legacy-addon-shadow", "k8s_cluster_addons+k8s_cluster_addon_tasks").Take(&checkpoint).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		checkpoint = model.MigrationCheckpoint{
			CapabilityV2Identity: model.CapabilityV2Identity{UID: capability.DeterministicUID(now, "migration-checkpoint", "legacy-addon-shadow")},
			ImporterKey:          "legacy-addon-shadow", SourceTable: "k8s_cluster_addons+k8s_cluster_addon_tasks", MigrationVersion: capabilityShadowImportVersion,
			Status: status, ProcessedCount: report.Processed, MappedCount: report.Mapped, IssueCount: report.Issues,
			ReportJSON: string(reportJSON), StartedAt: &now,
			CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
		}
		if status != "Running" {
			checkpoint.FinishedAt = &now
		}
		return db.WithContext(ctx).Create(&checkpoint).Error
	}
	if err != nil {
		return err
	}
	updates := map[string]interface{}{
		"migration_version": capabilityShadowImportVersion, "status": status,
		"processed_count": report.Processed, "mapped_count": report.Mapped, "issue_count": report.Issues,
		"report_json": string(reportJSON), "updated_at": now,
	}
	if status == "Running" {
		updates["started_at"] = now
		updates["finished_at"] = nil
	} else {
		updates["finished_at"] = now
	}
	return db.WithContext(ctx).Model(&model.MigrationCheckpoint{}).Where("id = ?", checkpoint.ID).Updates(updates).Error
}

func failShadowImportCheckpoint(ctx context.Context, db *gorm.DB, now time.Time, report CapabilityShadowImportReport, cause error) error {
	_ = markShadowImportCheckpoint(ctx, db, now, "Failed", report)
	return cause
}

func sanitizedLegacyEndpoint(raw string) *string {
	var config map[string]interface{}
	if !json.Valid([]byte(raw)) || json.Unmarshal([]byte(raw), &config) != nil {
		return nil
	}
	for _, key := range []string{"logicalUrl", "url", "endpoint"} {
		candidate, _ := config[key].(string)
		candidate = strings.TrimSpace(candidate)
		parsed, err := url.Parse(candidate)
		if err == nil && parsed.User == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != "" {
			parsed.RawQuery = ""
			parsed.Fragment = ""
			value := parsed.String()
			return &value
		}
	}
	return nil
}

func ginlessEvidence(source *model.ClusterAddon) map[string]interface{} {
	return map[string]interface{}{"addonKey": source.AddonKey, "mode": source.Mode, "status": source.Status}
}

func legacyIntegrationKey(key string) string {
	if strings.EqualFold(strings.TrimSpace(key), "prometheus-datasource") {
		return "prometheus"
	}
	return strings.ToLower(strings.TrimSpace(key))
}

func isExternalLegacyMode(mode string) bool {
	mode = strings.ToLower(strings.TrimSpace(mode))
	return strings.Contains(mode, "external") || strings.Contains(mode, "bound")
}

func legacyBindingStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "unbound", "notconfigured", "disabled", "unknown", "":
		return "Unbound"
	default:
		return "Bound"
	}
}

func legacyPresenceStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "ready", "healthy", "realtimeonly", "externalbound", "bound":
		return "Present"
	case "notconfigured", "disabled", "unbound":
		return "Absent"
	default:
		return "Unknown"
	}
}

func legacyAction(action string) string {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "install":
		return string(capability.ActionInstallationInstall)
	case "upgrade":
		return string(capability.ActionInstallationUpgrade)
	case "rollback":
		return string(capability.ActionInstallationRollback)
	case "uninstall":
		return string(capability.ActionInstallationUninstall)
	default:
		return "legacy." + strings.ToLower(strings.TrimSpace(action))
	}
}

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func nonZeroTime(value, fallback time.Time) time.Time {
	if value.IsZero() {
		return fallback
	}
	return value.UTC()
}

func completedAt(source *model.ClusterAddonTask, now time.Time) *time.Time {
	if source.FinishedAt != nil {
		return source.FinishedAt
	}
	finished := nonZeroTime(source.UpdatedAt, now)
	return &finished
}

func clampInt(value, minimum, maximum int) int {
	if value < minimum {
		return minimum
	}
	if value > maximum {
		return maximum
	}
	return value
}
