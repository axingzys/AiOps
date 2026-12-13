// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

var ErrCapabilityV2ProjectionInvalid = errors.New("capability-v2 projection is invalid")

type CapabilityV2ReadStore interface {
	ListInstallations(context.Context, uint64, capability.ListQuery, []string) ([]model.Installation, int64, error)
	GetInstallation(context.Context, uint64, string) (model.Installation, error)
	PackagesByIDs(context.Context, []uint64) (map[uint64]model.Package, error)
	PackageVersionsByIDs(context.Context, []uint64) (map[uint64]model.PackageVersion, error)
	RevisionsByIDs(context.Context, []uint64) (map[uint64]model.Revision, error)
	ListInstallationRevisions(context.Context, uint64, int) ([]model.Revision, error)
	ListInstallationRevisionsPage(context.Context, uint64, capability.ListQuery) ([]model.Revision, int64, error)
	GetInstallationRevision(context.Context, uint64, string) (model.Revision, error)
	GetInstallationRevisionByID(context.Context, uint64, uint64) (model.Revision, error)
	ConditionsBySubjects(context.Context, string, []string) (map[string][]model.Condition, error)
	ActiveOperationsByTargets(context.Context, string, []string) (map[string]model.Operation, error)
	GetRecoveryHold(context.Context, string) (model.RecoveryHold, error)
	GetInstallationSourceOperation(context.Context, uint64, string, uint64) (model.Operation, error)
	OperationsByIDs(context.Context, []uint64) (map[uint64]model.Operation, error)
	ListOperations(context.Context, uint64, capability.ListQuery) ([]model.Operation, int64, error)
	GetOperation(context.Context, uint64, string) (model.Operation, error)
	InstallationTargetsByUID(context.Context, uint64, []string) (map[string]model.Installation, error)
	ListIntegrations(context.Context, uint64, capability.ListQuery, time.Time) ([]model.IntegrationBinding, int64, error)
	GetIntegration(context.Context, uint64, string) (model.IntegrationBinding, error)
	ListPackages(context.Context, capability.ListQuery) ([]model.Package, int64, error)
	GetPackage(context.Context, string) (model.Package, error)
	ListPackageVersions(context.Context, uint64, capability.ListQuery) ([]model.PackageVersion, int64, error)
	GetPackageVersion(context.Context, uint64, string) (model.PackageVersion, error)
	RepositoriesByIDs(context.Context, []uint64) (map[uint64]model.Repository, error)
	ListRepositories(context.Context, capability.ListQuery) ([]model.Repository, int64, error)
}

type CapabilityV2ReadService struct {
	store CapabilityV2ReadStore
	now   func() time.Time
}

func NewCapabilityV2ReadService(store CapabilityV2ReadStore) *CapabilityV2ReadService {
	return &CapabilityV2ReadService{store: store, now: func() time.Time { return time.Now().UTC() }}
}

type PackageRepositoryRef struct {
	ID          string `json:"id"`
	Key         string `json:"key"`
	DisplayName string `json:"displayName"`
}

type PackageSummary struct {
	ID            string                         `json:"id"`
	PackageKey    string                         `json:"packageKey"`
	DisplayName   string                         `json:"displayName"`
	Description   string                         `json:"description"`
	Category      string                         `json:"category"`
	Kind          string                         `json:"kind"`
	Stability     string                         `json:"stability"`
	Status        capability.CatalogStatus       `json:"status"`
	RiskLevel     string                         `json:"riskLevel"`
	Compatibility capability.CompatibilityStatus `json:"compatibility"`
	Repository    PackageRepositoryRef           `json:"repository"`
	UpdatedAt     string                         `json:"updatedAt"`
}

type PackageDetail struct {
	PackageSummary
	SourceName   string          `json:"sourceName"`
	DeliveryType string          `json:"deliveryType"`
	IconKey      *string         `json:"iconKey"`
	Homepage     *string         `json:"homepage"`
	SourceURL    *string         `json:"sourceUrl"`
	License      *string         `json:"license"`
	Maintainers  json.RawMessage `json:"maintainers"`
}

type PagedPackagePayload struct {
	SchemaVersion string           `json:"schemaVersion"`
	Items         []PackageSummary `json:"items"`
	Page          int              `json:"page"`
	PageSize      int              `json:"pageSize"`
	Total         int64            `json:"total"`
}

type PackageDetailPayload struct {
	SchemaVersion string        `json:"schemaVersion"`
	Package       PackageDetail `json:"package"`
}

type PackageVersionDetail struct {
	ID                    string                         `json:"id"`
	ETag                  string                         `json:"etag"`
	PackageKey            string                         `json:"packageKey"`
	Version               string                         `json:"version"`
	AppVersion            *string                        `json:"appVersion"`
	ArtifactRef           string                         `json:"artifactRef"`
	ArtifactDigest        string                         `json:"artifactDigest"`
	KubeVersionConstraint *string                        `json:"kubeVersionConstraint"`
	Compatibility         capability.CompatibilityStatus `json:"compatibility"`
	ChartMetadata         json.RawMessage                `json:"chartMetadata"`
	ValuesSchema          json.RawMessage                `json:"valuesSchema"`
	ValuesSchemaDigest    string                         `json:"valuesSchemaDigest"`
	UISchema              json.RawMessage                `json:"uiSchema"`
	UISchemaDigest        string                         `json:"uiSchemaDigest"`
	Dependencies          json.RawMessage                `json:"dependencies"`
	Images                json.RawMessage                `json:"images"`
	CRDs                  json.RawMessage                `json:"crds"`
	Changelog             *string                        `json:"changelog"`
	SignatureStatus       string                         `json:"signatureStatus"`
	SecuritySummary       json.RawMessage                `json:"securitySummary"`
	Status                capability.CatalogStatus       `json:"status"`
	PublishedAt           *string                        `json:"publishedAt"`
	SyncedAt              string                         `json:"syncedAt"`
}

type PagedPackageVersionPayload struct {
	SchemaVersion string                 `json:"schemaVersion"`
	Items         []PackageVersionDetail `json:"items"`
	Page          int                    `json:"page"`
	PageSize      int                    `json:"pageSize"`
	Total         int64                  `json:"total"`
}

type PackageVersionDetailPayload struct {
	SchemaVersion string               `json:"schemaVersion"`
	Version       PackageVersionDetail `json:"version"`
}

type RepositorySummary struct {
	ID             string                     `json:"id"`
	ETag           string                     `json:"etag"`
	Key            string                     `json:"key"`
	DisplayName    string                     `json:"displayName"`
	Type           string                     `json:"type"`
	URL            string                     `json:"url"`
	AuthConfigured bool                       `json:"authConfigured"`
	CAConfigured   bool                       `json:"caConfigured"`
	Enabled        bool                       `json:"enabled"`
	SyncStatus     string                     `json:"syncStatus"`
	SyncGeneration uint64                     `json:"syncGeneration"`
	IndexDigest    *string                    `json:"indexDigest"`
	LastSyncedAt   *string                    `json:"lastSyncedAt"`
	LastError      *capability.OperationError `json:"lastError"`
	UpdatedAt      string                     `json:"updatedAt"`
}

type PagedRepositoryPayload struct {
	SchemaVersion string              `json:"schemaVersion"`
	Items         []RepositorySummary `json:"items"`
	Page          int                 `json:"page"`
	PageSize      int                 `json:"pageSize"`
	Total         int64               `json:"total"`
}

func (s *CapabilityV2ReadService) ListInstallations(
	ctx context.Context,
	clusterID uint64,
	query capability.ListQuery,
) (capability.PagedInstallationPayload, error) {
	packageKeys, err := packageKeysForCapabilities(query.Filters["capabilityKey"])
	if err != nil {
		return capability.PagedInstallationPayload{}, err
	}
	items, total, err := s.store.ListInstallations(ctx, clusterID, query, packageKeys)
	if err != nil {
		return capability.PagedInstallationPayload{}, err
	}
	projected, err := s.projectInstallations(ctx, items)
	if err != nil {
		return capability.PagedInstallationPayload{}, err
	}
	return capability.PagedInstallationPayload{
		SchemaVersion: capability.SchemaVersion,
		Items:         projected,
		Page:          query.Page,
		PageSize:      query.PageSize,
		Total:         total,
	}, nil
}

func (s *CapabilityV2ReadService) GetInstallation(
	ctx context.Context,
	clusterID uint64,
	uid string,
) (capability.InstallationDetailPayload, error) {
	item, err := s.store.GetInstallation(ctx, clusterID, uid)
	if err != nil {
		return capability.InstallationDetailPayload{}, err
	}
	summaries, err := s.projectInstallations(ctx, []model.Installation{item})
	if err != nil {
		return capability.InstallationDetailPayload{}, err
	}
	revisions, err := s.store.ListInstallationRevisions(ctx, item.ID, 10)
	if err != nil {
		return capability.InstallationDetailPayload{}, err
	}
	revisionDTOs, err := s.projectRevisions(ctx, item, revisions)
	if err != nil {
		return capability.InstallationDetailPayload{}, err
	}
	conditions, err := s.store.ConditionsBySubjects(ctx, "installation", []string{item.UID})
	if err != nil {
		return capability.InstallationDetailPayload{}, err
	}

	currentRevisionModel := currentRevision(revisions, item.CurrentRevisionID)
	if currentRevisionModel == nil && item.CurrentRevisionID != nil {
		currentByID, currentErr := s.store.RevisionsByIDs(ctx, []uint64{*item.CurrentRevisionID})
		if currentErr != nil {
			return capability.InstallationDetailPayload{}, currentErr
		}
		value, found := currentByID[*item.CurrentRevisionID]
		if !found {
			return capability.InstallationDetailPayload{}, projectionError("installation %s references missing current revision", item.UID)
		}
		currentRevisionModel = &value
	}

	resources, err := projectResourceInventory(currentRevisionModel)
	if err != nil {
		return capability.InstallationDetailPayload{}, err
	}
	effectiveValues, err := projectEffectiveValues(currentRevisionModel)
	if err != nil {
		return capability.InstallationDetailPayload{}, err
	}
	hold, err := s.projectRecoveryHold(ctx, item)
	if err != nil {
		return capability.InstallationDetailPayload{}, err
	}

	return capability.InstallationDetailPayload{
		SchemaVersion: capability.SchemaVersion,
		Installation: capability.InstallationDetail{
			InstallationSummary:     summaries[0],
			Conditions:              projectConditions(conditions[item.UID]),
			Resources:               resources,
			EffectiveValuesRedacted: effectiveValues,
			RevisionsPreview:        revisionDTOs,
			RecoveryHold:            hold,
		},
	}, nil
}

func (s *CapabilityV2ReadService) projectInstallations(
	ctx context.Context,
	items []model.Installation,
) ([]capability.InstallationSummary, error) {
	result := make([]capability.InstallationSummary, 0, len(items))
	if len(items) == 0 {
		return result, nil
	}
	packageIDs, revisionIDs, uids := make([]uint64, 0, len(items)), make([]uint64, 0, len(items)), make([]string, 0, len(items))
	for _, item := range items {
		packageIDs = append(packageIDs, item.PackageID)
		uids = append(uids, item.UID)
		if item.CurrentRevisionID != nil {
			revisionIDs = append(revisionIDs, *item.CurrentRevisionID)
		}
	}
	packages, err := s.store.PackagesByIDs(ctx, packageIDs)
	if err != nil {
		return nil, err
	}
	revisions, err := s.store.RevisionsByIDs(ctx, revisionIDs)
	if err != nil {
		return nil, err
	}
	versionIDs := make([]uint64, 0, len(revisions))
	for _, revision := range revisions {
		versionIDs = append(versionIDs, revision.PackageVersionID)
	}
	versions, err := s.store.PackageVersionsByIDs(ctx, versionIDs)
	if err != nil {
		return nil, err
	}
	operations, err := s.store.ActiveOperationsByTargets(ctx, "installation", uids)
	if err != nil {
		return nil, err
	}

	for _, item := range items {
		pkg, ok := packages[item.PackageID]
		if !ok {
			return nil, projectionError("installation %s references missing package", item.UID)
		}
		var current *capability.RevisionSummary
		if item.CurrentRevisionID != nil {
			revision, found := revisions[*item.CurrentRevisionID]
			if !found {
				return nil, projectionError("installation %s references missing current revision", item.UID)
			}
			version, found := versions[revision.PackageVersionID]
			if !found {
				return nil, projectionError("revision %s references missing package version", revision.UID)
			}
			value := projectRevision(revision, version, nil)
			current = &value
		}
		freshness, observedAt := freshnessAt(item.LastReconciledAt, s.now())
		health := normalizeHealth(item.HealthStatus)
		if freshness != capability.FreshnessFresh {
			health = capability.HealthUnknown
		}
		var active *capability.OperationSummary
		if operation, found := operations[item.UID]; found {
			value := projectOperation(operation, &item)
			active = &value
		}
		result = append(result, capability.InstallationSummary{
			ID: item.UID, PackageKey: pkg.PackageKey, DisplayName: pkg.DisplayName,
			ClusterID: strconv.FormatUint(item.ClusterID, 10), Namespace: item.Namespace,
			ReleaseName: item.ReleaseName, Generation: item.Generation,
			ObservedGeneration: item.ObservedGeneration,
			ETag:               capability.ETag(item.UID, item.Generation, item.UpdatedAt),
			LifecycleStatus:    normalizeLifecycle(item.LifecycleStatus),
			Health:             health,
			Sync:               normalizeSync(item.SyncStatus),
			Compatibility:      capability.CompatibilityUnknown,
			Freshness:          freshness,
			LastObservedAt:     observedAt,
			CurrentRevision:    current,
			ActiveOperation:    active,
			ActionEligibility:  readOnlyInstallationEligibility(),
			UpdatedAt:          capability.RFC3339(item.UpdatedAt),
		})
	}
	return result, nil
}

func (s *CapabilityV2ReadService) projectRevisions(
	ctx context.Context,
	installation model.Installation,
	revisions []model.Revision,
) ([]capability.RevisionSummary, error) {
	versionIDs := make([]uint64, 0, len(revisions))
	rollbackIDs := make([]uint64, 0, len(revisions))
	for _, revision := range revisions {
		versionIDs = append(versionIDs, revision.PackageVersionID)
		if revision.RollbackFromRevisionID != nil {
			rollbackIDs = append(rollbackIDs, *revision.RollbackFromRevisionID)
		}
	}
	versions, err := s.store.PackageVersionsByIDs(ctx, versionIDs)
	if err != nil {
		return nil, err
	}
	rollbackRevisions, err := s.store.RevisionsByIDs(ctx, rollbackIDs)
	if err != nil {
		return nil, err
	}
	result := make([]capability.RevisionSummary, 0, len(revisions))
	for _, revision := range revisions {
		if revision.InstallationID != installation.ID {
			return nil, projectionError("revision %s is outside installation scope", revision.UID)
		}
		version, ok := versions[revision.PackageVersionID]
		if !ok || version.PackageID != installation.PackageID {
			return nil, projectionError("revision %s references missing package version", revision.UID)
		}
		if !validSHA256Digest(version.ArtifactDigest) || !validSHA256Digest(revision.DisplayManifestDigest) {
			return nil, projectionError("revision %s contains an invalid digest", revision.UID)
		}
		var rollbackUID *string
		if revision.RollbackFromRevisionID != nil {
			rollback, found := rollbackRevisions[*revision.RollbackFromRevisionID]
			if !found || rollback.InstallationID != installation.ID {
				return nil, projectionError("revision %s references missing rollback source", revision.UID)
			}
			rollbackUID = stringPointer(rollback.UID)
		}
		result = append(result, projectRevision(revision, version, rollbackUID))
	}
	return result, nil
}

func (s *CapabilityV2ReadService) projectRecoveryHold(
	ctx context.Context,
	installation model.Installation,
) (*capability.RecoveryHoldSummary, error) {
	scopeKey := installation.OwnershipKey
	if strings.TrimSpace(scopeKey) == "" {
		return nil, nil
	}
	hold, err := s.store.GetRecoveryHold(ctx, scopeKey)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	source, err := s.store.GetInstallationSourceOperation(
		ctx,
		installation.ClusterID,
		installation.UID,
		hold.SourceOperationID,
	)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, projectionError("recovery hold %s references missing operation", scopeKey)
	}
	if err != nil {
		return nil, err
	}
	return &capability.RecoveryHoldSummary{
		Generation: hold.Generation, ReasonCode: sanitizeStableCode(hold.ReasonCode, "RECOVERY_REQUIRED"),
		SourceOperationID: source.UID, HeldAt: capability.RFC3339(hold.HeldAt),
	}, nil
}

func (s *CapabilityV2ReadService) ListOperations(
	ctx context.Context,
	clusterID uint64,
	query capability.ListQuery,
) (capability.PagedOperationPayload, error) {
	if err := validateOperationScalarFilters(query); err != nil {
		return capability.PagedOperationPayload{}, err
	}
	items, total, err := s.store.ListOperations(ctx, clusterID, query)
	if err != nil {
		return capability.PagedOperationPayload{}, err
	}
	projected, err := s.projectOperations(ctx, clusterID, items)
	if err != nil {
		return capability.PagedOperationPayload{}, err
	}
	return capability.PagedOperationPayload{
		SchemaVersion: capability.SchemaVersion,
		Items:         projected,
		Page:          query.Page,
		PageSize:      query.PageSize,
		Total:         total,
	}, nil
}

func (s *CapabilityV2ReadService) GetOperation(
	ctx context.Context,
	clusterID uint64,
	uid string,
) (capability.OperationDetail, error) {
	item, err := s.store.GetOperation(ctx, clusterID, uid)
	if err != nil {
		return capability.OperationDetail{}, err
	}
	projected, err := s.projectOperations(ctx, clusterID, []model.Operation{item})
	if err != nil {
		return capability.OperationDetail{}, err
	}
	return capability.OperationDetail{
		OperationSummary:  projected[0],
		SchemaVersion:     capability.SchemaVersion,
		ExecutionPhase:    normalizedExecutionPhase(item.ExecutionPhase, item.LegacyTaskID != nil),
		Attempt:           int(item.Attempt),
		MaxAttempts:       int(item.MaxAttempts),
		CancelRequestedAt: formatOptionalTime(item.CancelRequestedAt),
	}, nil
}

func (s *CapabilityV2ReadService) projectOperations(
	ctx context.Context,
	clusterID uint64,
	items []model.Operation,
) ([]capability.OperationSummary, error) {
	installationUIDs := make([]string, 0, len(items))
	for _, item := range items {
		if item.TargetType == "installation" {
			installationUIDs = append(installationUIDs, item.TargetUID)
		}
	}
	targets, err := s.store.InstallationTargetsByUID(ctx, clusterID, installationUIDs)
	if err != nil {
		return nil, err
	}
	result := make([]capability.OperationSummary, 0, len(items))
	for _, item := range items {
		var target *model.Installation
		if value, ok := targets[item.TargetUID]; ok {
			copy := value
			target = &copy
		}
		result = append(result, projectOperation(item, target))
	}
	return result, nil
}

func (s *CapabilityV2ReadService) ListIntegrations(
	ctx context.Context,
	clusterID uint64,
	query capability.ListQuery,
) (capability.PagedIntegrationPayload, error) {
	now := s.now()
	items, total, err := s.store.ListIntegrations(ctx, clusterID, query, now)
	if err != nil {
		return capability.PagedIntegrationPayload{}, err
	}
	conditions, err := s.store.ConditionsBySubjects(ctx, "integration", integrationUIDs(items))
	if err != nil {
		return capability.PagedIntegrationPayload{}, err
	}
	projected := make([]capability.IntegrationBinding, 0, len(items))
	for _, item := range items {
		value, projectErr := projectIntegration(item, conditions[item.UID], now)
		if projectErr != nil {
			return capability.PagedIntegrationPayload{}, projectErr
		}
		projected = append(projected, value)
	}
	return capability.PagedIntegrationPayload{
		SchemaVersion: capability.SchemaVersion,
		Items:         projected,
		Page:          query.Page,
		PageSize:      query.PageSize,
		Total:         total,
	}, nil
}

func (s *CapabilityV2ReadService) GetIntegration(
	ctx context.Context,
	clusterID uint64,
	key string,
) (capability.IntegrationDetailPayload, error) {
	item, err := s.store.GetIntegration(ctx, clusterID, strings.ToLower(strings.TrimSpace(key)))
	if err != nil {
		return capability.IntegrationDetailPayload{}, err
	}
	conditions, err := s.store.ConditionsBySubjects(ctx, "integration", []string{item.UID})
	if err != nil {
		return capability.IntegrationDetailPayload{}, err
	}
	projected, err := projectIntegration(item, conditions[item.UID], s.now())
	if err != nil {
		return capability.IntegrationDetailPayload{}, err
	}
	return capability.IntegrationDetailPayload{SchemaVersion: capability.SchemaVersion, Binding: projected}, nil
}

func (s *CapabilityV2ReadService) ListPackages(
	ctx context.Context,
	query capability.ListQuery,
) (PagedPackagePayload, error) {
	items, total, err := s.store.ListPackages(ctx, query)
	if err != nil {
		return PagedPackagePayload{}, err
	}
	repositories, err := s.store.RepositoriesByIDs(ctx, packageRepositoryIDs(items))
	if err != nil {
		return PagedPackagePayload{}, err
	}
	projected := make([]PackageSummary, 0, len(items))
	for _, item := range items {
		repository, ok := repositories[item.RepositoryID]
		if !ok {
			return PagedPackagePayload{}, projectionError("package %s references missing repository", item.UID)
		}
		projected = append(projected, projectPackageSummary(item, repository))
	}
	return PagedPackagePayload{
		SchemaVersion: capability.SchemaVersion,
		Items:         projected,
		Page:          query.Page,
		PageSize:      query.PageSize,
		Total:         total,
	}, nil
}

func (s *CapabilityV2ReadService) GetPackage(
	ctx context.Context,
	packageKey string,
) (PackageDetailPayload, error) {
	item, err := s.store.GetPackage(ctx, strings.ToLower(strings.TrimSpace(packageKey)))
	if err != nil {
		return PackageDetailPayload{}, err
	}
	repositories, err := s.store.RepositoriesByIDs(ctx, []uint64{item.RepositoryID})
	if err != nil {
		return PackageDetailPayload{}, err
	}
	repository, ok := repositories[item.RepositoryID]
	if !ok {
		return PackageDetailPayload{}, projectionError("package %s references missing repository", item.UID)
	}
	maintainers, err := safeRedactedJSON(item.MaintainersJSON, []any{})
	if err != nil {
		return PackageDetailPayload{}, err
	}
	return PackageDetailPayload{
		SchemaVersion: capability.SchemaVersion,
		Package: PackageDetail{
			PackageSummary: projectPackageSummary(item, repository),
			SourceName:     item.SourceName, DeliveryType: item.DeliveryType, IconKey: item.IconKey,
			Homepage: safePublicURLPointer(item.Homepage), SourceURL: safePublicURLPointer(item.SourceURL), License: item.License,
			Maintainers: maintainers,
		},
	}, nil
}

func (s *CapabilityV2ReadService) ListPackageVersions(
	ctx context.Context,
	packageKey string,
	query capability.ListQuery,
) (PagedPackageVersionPayload, error) {
	pkg, err := s.store.GetPackage(ctx, strings.ToLower(strings.TrimSpace(packageKey)))
	if err != nil {
		return PagedPackageVersionPayload{}, err
	}
	items, total, err := s.store.ListPackageVersions(ctx, pkg.ID, query)
	if err != nil {
		return PagedPackageVersionPayload{}, err
	}
	projected := make([]PackageVersionDetail, 0, len(items))
	for _, item := range items {
		value, projectErr := projectPackageVersion(pkg.PackageKey, item)
		if projectErr != nil {
			return PagedPackageVersionPayload{}, projectErr
		}
		projected = append(projected, value)
	}
	return PagedPackageVersionPayload{
		SchemaVersion: capability.SchemaVersion,
		Items:         projected,
		Page:          query.Page,
		PageSize:      query.PageSize,
		Total:         total,
	}, nil
}

func (s *CapabilityV2ReadService) GetPackageVersion(
	ctx context.Context,
	packageKey string,
	version string,
) (PackageVersionDetailPayload, error) {
	pkg, err := s.store.GetPackage(ctx, strings.ToLower(strings.TrimSpace(packageKey)))
	if err != nil {
		return PackageVersionDetailPayload{}, err
	}
	item, err := s.store.GetPackageVersion(ctx, pkg.ID, strings.TrimSpace(version))
	if err != nil {
		return PackageVersionDetailPayload{}, err
	}
	projected, err := projectPackageVersion(pkg.PackageKey, item)
	if err != nil {
		return PackageVersionDetailPayload{}, err
	}
	return PackageVersionDetailPayload{SchemaVersion: capability.SchemaVersion, Version: projected}, nil
}

func (s *CapabilityV2ReadService) ListRepositories(
	ctx context.Context,
	query capability.ListQuery,
) (PagedRepositoryPayload, error) {
	items, total, err := s.store.ListRepositories(ctx, query)
	if err != nil {
		return PagedRepositoryPayload{}, err
	}
	projected := make([]RepositorySummary, 0, len(items))
	for _, item := range items {
		projected = append(projected, projectRepository(item))
	}
	return PagedRepositoryPayload{
		SchemaVersion: capability.SchemaVersion,
		Items:         projected,
		Page:          query.Page,
		PageSize:      query.PageSize,
		Total:         total,
	}, nil
}

func projectRevision(revision model.Revision, version model.PackageVersion, rollbackUID *string) capability.RevisionSummary {
	var helmRevision *int
	if revision.HelmRevision != nil {
		value := int(*revision.HelmRevision)
		helmRevision = &value
	}
	return capability.RevisionSummary{
		ID: revision.UID, RevisionNumber: revision.RevisionNumber, HelmRevision: helmRevision,
		PackageVersion: capability.PackageVersionSummary{
			ID: version.UID, Version: version.Version, AppVersion: version.AppVersion,
			ArtifactDigest: normalizedDigest(version.ArtifactDigest),
		},
		DisplayManifestDigest:  normalizedDigest(revision.DisplayManifestDigest),
		RollbackFromRevisionID: rollbackUID,
		CreatedAt:              capability.RFC3339(revision.CreatedAt),
	}
}

func projectOperation(operation model.Operation, installation *model.Installation) capability.OperationSummary {
	var installationID, namespace, releaseName *string
	if installation != nil && operation.TargetType == "installation" {
		installationID = stringPointer(installation.UID)
		namespace = stringPointer(installation.Namespace)
		releaseName = stringPointer(installation.ReleaseName)
	}
	var clusterID *string
	if operation.ClusterID != nil {
		value := strconv.FormatUint(*operation.ClusterID, 10)
		clusterID = &value
	}
	var operationError *capability.OperationError
	if operation.ErrorCode != nil || operation.ErrorMessage != nil {
		operationError = &capability.OperationError{Code: pointerValue(operation.ErrorCode), Message: pointerValue(operation.ErrorMessage)}
	}
	if operation.LegacyTaskID != nil && operationError == nil &&
		(operation.Status == model.OperationStatusPending || operation.Status == model.OperationStatusRunning) {
		operationError = &capability.OperationError{
			Code:    "LEGACY_OPERATION_NOT_RECOVERABLE",
			Message: "旧任务仅供历史查看，不能恢复、取消或自动重放",
		}
	}
	return capability.OperationSummary{
		ID: operation.UID, Legacy: operation.LegacyTaskID != nil, LegacyRecoverable: false,
		TargetType: operation.TargetType, TargetID: operation.TargetUID,
		InstallationID: installationID, ClusterID: clusterID, Namespace: namespace, ReleaseName: releaseName,
		Action: capability.ActionName(operation.Action), Status: normalizeOperationStatus(operation.Status),
		Progress:  capability.Progress{CurrentStep: operation.CurrentStep, Completed: int(operation.CompletedSteps), Total: int(operation.TotalSteps)},
		Operator:  capability.OperatorSummary{ID: strconv.FormatUint(operation.OperatorID, 10), DisplayName: operation.OperatorName},
		RequestID: optionalString(operation.RequestID), CanCancel: false,
		CreatedAt: capability.RFC3339(operation.CreatedAt), StartedAt: formatOptionalTime(operation.StartedAt),
		FinishedAt: formatOptionalTime(operation.FinishedAt), Error: operationError,
	}
}

func projectIntegration(
	binding model.IntegrationBinding,
	conditions []model.Condition,
	now time.Time,
) (capability.IntegrationBinding, error) {
	endpoint, err := safeIntegrationEndpoint(binding.EndpointURL)
	if err != nil {
		return capability.IntegrationBinding{}, err
	}
	tls, err := safeIntegrationTLS(binding.TLSConfigJSON)
	if err != nil {
		return capability.IntegrationBinding{}, err
	}
	config, err := safeRedactedJSON(binding.ConfigJSON, map[string]any{})
	if err != nil {
		return capability.IntegrationBinding{}, err
	}
	capabilities, err := safeBooleanMap(binding.CapabilitiesJSON)
	if err != nil {
		return capability.IntegrationBinding{}, err
	}
	freshness, observedAt := freshnessAt(binding.LastTestedAt, now)
	health := normalizeHealth(binding.HealthStatus)
	if freshness != capability.FreshnessFresh {
		health = capability.HealthUnknown
	}
	return capability.IntegrationBinding{
		ID: binding.UID, ClusterID: strconv.FormatUint(binding.ClusterID, 10), IntegrationKey: binding.IntegrationKey,
		DisplayName: integrationDisplayName(binding.IntegrationKey), BindingStatus: normalizeBindingStatus(binding.BindingStatus),
		Generation: binding.Generation, ObservedGeneration: binding.ObservedGeneration,
		ETag: capability.ETag(binding.UID, binding.Generation, binding.UpdatedAt), Endpoint: endpoint,
		Auth: capability.IntegrationAuth{Configured: binding.AuthSecretRef != nil && strings.TrimSpace(*binding.AuthSecretRef) != "", SecretRef: nil},
		TLS:  tls, NonSensitiveConfig: config, Health: health, Freshness: freshness,
		LastObservedAt: observedAt, LastTestedAt: formatOptionalTime(binding.LastTestedAt),
		Capabilities: capabilities, Conditions: projectConditions(conditions),
		ActionEligibility: readOnlyIntegrationEligibility(), UpdatedAt: capability.RFC3339(binding.UpdatedAt),
	}, nil
}

func projectPackageSummary(item model.Package, repository model.Repository) PackageSummary {
	return PackageSummary{
		ID: item.UID, PackageKey: item.PackageKey, DisplayName: item.DisplayName,
		Description: item.Description, Category: item.Category, Kind: string(item.PackageKind),
		Stability: "beta", Status: normalizeCatalogStatus(item.LifecycleStatus), RiskLevel: item.RiskLevel,
		Compatibility: capability.CompatibilityUnknown,
		Repository:    PackageRepositoryRef{ID: repository.UID, Key: repository.RepositoryKey, DisplayName: repository.DisplayName},
		UpdatedAt:     capability.RFC3339(item.UpdatedAt),
	}
}

func projectPackageVersion(packageKey string, item model.PackageVersion) (PackageVersionDetail, error) {
	chartMetadata, err := safeRedactedJSON(item.ChartMetadataJSON, map[string]any{})
	if err != nil {
		return PackageVersionDetail{}, err
	}
	valuesSchema, err := safeRedactedJSON(item.ValuesSchemaJSON, map[string]any{})
	if err != nil {
		return PackageVersionDetail{}, err
	}
	uiSchema, err := safeRedactedJSON(item.UISchemaJSON, map[string]any{})
	if err != nil {
		return PackageVersionDetail{}, err
	}
	dependencies, err := safeRedactedJSON(item.DependenciesJSON, []any{})
	if err != nil {
		return PackageVersionDetail{}, err
	}
	images, err := safeRedactedJSON(item.ImagesJSON, []any{})
	if err != nil {
		return PackageVersionDetail{}, err
	}
	crds, err := safeRedactedJSON(item.CRDsJSON, []any{})
	if err != nil {
		return PackageVersionDetail{}, err
	}
	security, err := safeRedactedJSON(item.SecuritySummaryJSON, map[string]any{})
	if err != nil {
		return PackageVersionDetail{}, err
	}
	return PackageVersionDetail{
		ID: item.UID, ETag: capability.ETag(item.UID, 0, item.UpdatedAt), PackageKey: packageKey, Version: item.Version, AppVersion: item.AppVersion,
		ArtifactRef: safePublicURL(item.ArtifactRef), ArtifactDigest: normalizedDigest(item.ArtifactDigest),
		KubeVersionConstraint: item.KubeVersionConstraint, Compatibility: capability.CompatibilityUnknown,
		ChartMetadata: chartMetadata, ValuesSchema: valuesSchema, ValuesSchemaDigest: normalizedDigest(item.ValuesSchemaDigest),
		UISchema: uiSchema, UISchemaDigest: normalizedDigest(item.UISchemaDigest), Dependencies: dependencies,
		Images: images, CRDs: crds, Changelog: item.Changelog, SignatureStatus: item.SignatureStatus,
		SecuritySummary: security, Status: normalizeCatalogStatus(item.Status),
		PublishedAt: formatOptionalTime(item.PublishedAt), SyncedAt: capability.RFC3339(item.SyncedAt),
	}, nil
}

func projectRepository(item model.Repository) RepositorySummary {
	var lastError *capability.OperationError
	if item.LastErrorCode != nil || item.LastErrorMessage != nil {
		lastError = &capability.OperationError{Code: pointerValue(item.LastErrorCode), Message: pointerValue(item.LastErrorMessage)}
	}
	return RepositorySummary{
		ID: item.UID, ETag: capability.ETag(item.UID, item.SyncGeneration, item.UpdatedAt), Key: item.RepositoryKey, DisplayName: item.DisplayName,
		Type: string(item.RepositoryType), URL: safeRepositoryURL(item.URL),
		AuthConfigured: item.AuthSecretRef != nil && strings.TrimSpace(*item.AuthSecretRef) != "",
		CAConfigured:   item.CASecretRef != nil && strings.TrimSpace(*item.CASecretRef) != "",
		Enabled:        item.Enabled, SyncStatus: string(item.SyncStatus), SyncGeneration: item.SyncGeneration,
		IndexDigest: normalizedOptionalDigest(item.IndexDigest), LastSyncedAt: formatOptionalTime(item.LastSyncedAt),
		LastError: lastError, UpdatedAt: capability.RFC3339(item.UpdatedAt),
	}
}

func projectConditions(items []model.Condition) []capability.Condition {
	result := make([]capability.Condition, 0, len(items))
	for _, item := range items {
		result = append(result, capability.Condition{
			Type: item.ConditionType, Status: normalizeConditionStatus(item.Status),
			Reason: item.Reason, Message: item.Message, ObservedGeneration: item.ObservedGeneration,
			LastTransitionAt: capability.RFC3339(item.LastTransitionAt),
		})
	}
	return result
}

func projectResourceInventory(revision *model.Revision) ([]capability.ResourceSummary, error) {
	result := []capability.ResourceSummary{}
	if revision == nil || strings.TrimSpace(revision.ResourceInventoryJSON) == "" {
		return result, nil
	}
	var raw []map[string]any
	if err := json.Unmarshal([]byte(revision.ResourceInventoryJSON), &raw); err != nil {
		return nil, projectionError("revision resource inventory is not valid JSON")
	}
	for _, item := range raw {
		apiVersion := safeMapString(item, "apiVersion")
		if apiVersion == "" {
			apiVersion = safeMapString(item, "groupVersion")
		}
		kind, name := safeMapString(item, "kind"), safeMapString(item, "name")
		if apiVersion == "" || kind == "" || name == "" {
			return nil, projectionError("revision resource inventory item is incomplete")
		}
		if !safeInventoryText(apiVersion, 253) || !safeInventoryText(kind, 253) || !safeInventoryText(name, 253) {
			return nil, projectionError("revision resource inventory item is unsafe")
		}
		var namespace *string
		if value := safeMapString(item, "namespace"); value != "" {
			if !safeInventoryText(value, 253) {
				return nil, projectionError("revision resource inventory namespace is unsafe")
			}
			namespace = &value
		}
		result = append(result, capability.ResourceSummary{
			APIVersion: apiVersion, Kind: kind, Namespace: namespace, Name: name,
			Health: normalizeHealth(safeMapString(item, "health")),
		})
	}
	return result, nil
}

func safeInventoryText(value string, maximum int) bool {
	return value != "" && len(value) <= maximum && !strings.ContainsAny(value, "\x00\r\n") && !sensitiveJSONString(value)
}

func projectEffectiveValues(revision *model.Revision) (json.RawMessage, error) {
	if revision == nil {
		return json.RawMessage(`{}`), nil
	}
	return safeRedactedJSON(revision.EffectiveValuesRedactedJSON, map[string]any{})
}

func currentRevision(items []model.Revision, id *uint64) *model.Revision {
	if id == nil {
		return nil
	}
	for index := range items {
		if items[index].ID == *id {
			return &items[index]
		}
	}
	return nil
}

func packageKeysForCapabilities(keys []string) ([]string, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	set := make(map[string]struct{})
	for _, key := range keys {
		definition, ok := capability.DefinitionByKey(key)
		if !ok {
			return nil, &capability.QueryError{Field: "capabilityKey", Value: key}
		}
		for _, item := range definition.Composition {
			if item.SubjectKind == capability.SubjectPackage {
				set[item.Key] = struct{}{}
			}
		}
	}
	result := make([]string, 0, len(set))
	for key := range set {
		result = append(result, key)
	}
	sort.Strings(result)
	return result, nil
}

func validateOperationScalarFilters(query capability.ListQuery) error {
	allowedActions := map[string]struct{}{
		string(capability.ActionInstallationInstall): {}, string(capability.ActionInstallationUpgrade): {},
		string(capability.ActionInstallationRollback): {}, string(capability.ActionInstallationUninstall): {},
		string(capability.ActionInstallationReconcile): {}, string(capability.ActionInstallationDetach): {},
		string(capability.ActionInstallationExport): {}, string(capability.ActionInstallationMigrate): {},
		string(capability.ActionInstallationResolveRecovery): {}, string(capability.ActionIntegrationBind): {},
		string(capability.ActionIntegrationUnbind): {}, string(capability.ActionIntegrationTest): {},
		string(capability.ActionIntegrationDiscover): {}, string(capability.ActionComponentObserve): {},
		string(capability.ActionRepositorySync): {}, string(capability.ActionPackageVersionBlock): {},
		string(capability.ActionPackageVersionUnblock): {},
	}
	for _, value := range query.Filters["action"] {
		if _, ok := allowedActions[value]; !ok {
			return &capability.QueryError{Field: "action", Value: value}
		}
	}
	for _, value := range query.Filters["operatorId"] {
		parsed, err := strconv.ParseUint(value, 10, 64)
		if err != nil || parsed == 0 {
			return &capability.QueryError{Field: "operatorId", Value: value}
		}
	}
	return nil
}

func readOnlyInstallationEligibility() []capability.ActionEligibility {
	return []capability.ActionEligibility{
		{Name: capability.ActionInstallationUpgrade, State: capability.EligibilityDenied, ReasonCode: "MANAGED_WRITES_DISABLED", Reason: "当前环境仅开放只读能力"},
		{Name: capability.ActionInstallationRollback, State: capability.EligibilityDenied, ReasonCode: "MANAGED_WRITES_DISABLED", Reason: "当前环境仅开放只读能力"},
		{Name: capability.ActionInstallationUninstall, State: capability.EligibilityDenied, ReasonCode: "MANAGED_WRITES_DISABLED", Reason: "当前环境仅开放只读能力"},
		{Name: capability.ActionInstallationReconcile, State: capability.EligibilityDenied, ReasonCode: "OPERATION_ENGINE_UNAVAILABLE", Reason: "操作引擎尚未开放"},
		{Name: capability.ActionInstallationExport, State: capability.EligibilityDenied, ReasonCode: "FEATURE_DISABLED", Reason: "导出功能尚未开放"},
	}
}

func readOnlyIntegrationEligibility() []capability.ActionEligibility {
	return []capability.ActionEligibility{
		{Name: capability.ActionIntegrationBind, State: capability.EligibilityDenied, ReasonCode: "MANAGED_WRITES_DISABLED", Reason: "当前环境仅开放只读能力"},
		{Name: capability.ActionIntegrationUnbind, State: capability.EligibilityDenied, ReasonCode: "MANAGED_WRITES_DISABLED", Reason: "当前环境仅开放只读能力"},
		{Name: capability.ActionIntegrationTest, State: capability.EligibilityDenied, ReasonCode: "FEATURE_DISABLED", Reason: "连接测试尚未开放"},
		{Name: capability.ActionIntegrationDiscover, State: capability.EligibilityDenied, ReasonCode: "OPERATION_ENGINE_UNAVAILABLE", Reason: "探测操作引擎尚未开放"},
	}
}

func safeRedactedJSON(raw string, fallback any) (json.RawMessage, error) {
	if strings.TrimSpace(raw) == "" {
		encoded, _ := json.Marshal(fallback)
		return encoded, nil
	}
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return nil, projectionError("stored JSON is invalid")
	}
	redacted := redactJSONValue(value)
	encoded, err := json.Marshal(redacted)
	if err != nil {
		return nil, projectionError("stored JSON cannot be projected")
	}
	return encoded, nil
}

func redactJSONValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, child := range typed {
			if sensitiveJSONKey(key) {
				result[key] = "[REDACTED]"
				continue
			}
			result[key] = redactJSONValue(child)
		}
		return result
	case []any:
		result := make([]any, len(typed))
		for index, child := range typed {
			result[index] = redactJSONValue(child)
		}
		return result
	case string:
		if sensitiveJSONString(typed) {
			return "[REDACTED]"
		}
		return typed
	default:
		return value
	}
}

func sensitiveJSONString(value string) bool {
	lower := strings.ToLower(strings.TrimSpace(value))
	for _, marker := range []string{"opshub-secret://", "k8s-secret://", "kubernetes-secret://"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	if strings.HasPrefix(lower, "bearer ") || strings.HasPrefix(lower, "basic ") {
		return true
	}
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Scheme == "" {
		return false
	}
	if parsed.User != nil {
		return true
	}
	for key := range parsed.Query() {
		if sensitiveJSONKey(key) {
			return true
		}
	}
	return false
}

func sensitiveJSONKey(key string) bool {
	normalized := strings.ToLower(strings.NewReplacer("-", "", "_", "", ".", "").Replace(key))
	for _, marker := range []string{
		"password", "passwd", "token", "apikey", "accesskey", "privatekey", "clientsecret",
		"credential", "authorization", "cookie", "stringdata", "secretmaterial",
	} {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return normalized == "data" || normalized == "secret"
}

func safeBooleanMap(raw string) (map[string]bool, error) {
	if strings.TrimSpace(raw) == "" {
		return map[string]bool{}, nil
	}
	result := map[string]bool{}
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return nil, projectionError("integration capabilities are invalid")
	}
	return result, nil
}

func safeIntegrationEndpoint(raw *string) (*capability.IntegrationEndpoint, error) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil, nil
	}
	parsed, err := url.Parse(strings.TrimSpace(*raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.Opaque != "" {
		return nil, projectionError("integration endpoint is invalid")
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return &capability.IntegrationEndpoint{Type: "externalUrl", LogicalURL: parsed.String()}, nil
}

func safeIntegrationTLS(raw string) (capability.IntegrationTLS, error) {
	if strings.TrimSpace(raw) == "" {
		return capability.IntegrationTLS{Mode: "SystemCA"}, nil
	}
	var source map[string]any
	if err := json.Unmarshal([]byte(raw), &source); err != nil {
		return capability.IntegrationTLS{}, projectionError("integration TLS configuration is invalid")
	}
	result := capability.IntegrationTLS{Mode: "SystemCA"}
	switch strings.ToLower(safeMapString(source, "mode")) {
	case "system", "systemca":
		result.Mode = "SystemCA"
	case "custom-ca", "customca":
		result.Mode = "CustomCA"
	case "insecure", "insecureblocked":
		result.Mode = "InsecureBlocked"
	}
	if serverName := safeMapString(source, "serverName"); serverName != "" {
		result.ServerName = &serverName
	}
	if configured, ok := source["customCAConfigured"].(bool); ok {
		result.CustomCAConfigured = configured
	} else if value := safeMapString(source, "caSecretRef"); value != "" {
		result.CustomCAConfigured = true
	}
	return result, nil
}

func safeRepositoryURL(raw string) string {
	return safePublicURL(raw)
}

func safePublicURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String()
}

func safePublicURLPointer(raw *string) *string {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil
	}
	value := safePublicURL(*raw)
	if value == "" {
		return nil
	}
	return &value
}

func safeMapString(values map[string]any, key string) string {
	value, ok := values[key].(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(value)
}

func freshnessAt(value *time.Time, now time.Time) (capability.FreshnessStatus, *string) {
	if value == nil || value.IsZero() || value.After(now) {
		return capability.FreshnessUnknown, nil
	}
	formatted := capability.RFC3339(*value)
	if now.Sub(*value) > 10*time.Minute {
		return capability.FreshnessStale, &formatted
	}
	return capability.FreshnessFresh, &formatted
}

func normalizedExecutionPhase(value string, legacy bool) *string {
	if legacy {
		return nil
	}
	value = strings.TrimSpace(value)
	switch value {
	case "Claiming", "Executing", "Recovering", "WaitingRetry", "Cancelling":
		return &value
	default:
		return nil
	}
}

func normalizeHealth(value string) capability.HealthStatus {
	switch capability.HealthStatus(value) {
	case capability.HealthHealthy, capability.HealthProgressing, capability.HealthDegraded, capability.HealthSuspended:
		return capability.HealthStatus(value)
	default:
		return capability.HealthUnknown
	}
}

func normalizeSync(value string) capability.SyncStatus {
	switch capability.SyncStatus(value) {
	case capability.SyncSynced, capability.SyncOutOfSync:
		return capability.SyncStatus(value)
	default:
		return capability.SyncUnknown
	}
}

func normalizeLifecycle(value model.InstallationLifecycleStatus) capability.LifecycleStatus {
	switch capability.LifecycleStatus(value) {
	case capability.LifecyclePending, capability.LifecycleInstalled, capability.LifecycleUninstalled, capability.LifecycleDetached:
		return capability.LifecycleStatus(value)
	default:
		return capability.LifecyclePending
	}
}

func normalizeOperationStatus(value model.OperationStatus) capability.OperationStatus {
	switch capability.OperationStatus(value) {
	case capability.OperationPending, capability.OperationRunning, capability.OperationSucceeded,
		capability.OperationFailed, capability.OperationCancelled:
		return capability.OperationStatus(value)
	default:
		return capability.OperationFailed
	}
}

func normalizeCatalogStatus(value model.PackageLifecycleStatus) capability.CatalogStatus {
	switch capability.CatalogStatus(value) {
	case capability.CatalogActive, capability.CatalogDeprecated, capability.CatalogBlocked:
		return capability.CatalogStatus(value)
	default:
		return capability.CatalogBlocked
	}
}

func normalizeBindingStatus(value string) string {
	if value == "Bound" {
		return "Bound"
	}
	return "Unbound"
}

func normalizeConditionStatus(value string) string {
	switch value {
	case "True", "False", "Unknown":
		return value
	default:
		return "Unknown"
	}
}

func normalizedDigest(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || strings.HasPrefix(strings.ToLower(value), "sha256:") {
		return value
	}
	return "sha256:" + value
}

func normalizedOptionalDigest(value *string) *string {
	if value == nil || strings.TrimSpace(*value) == "" {
		return nil
	}
	result := normalizedDigest(*value)
	return &result
}

func packageRepositoryIDs(items []model.Package) []uint64 {
	result := make([]uint64, 0, len(items))
	for _, item := range items {
		result = append(result, item.RepositoryID)
	}
	return result
}

func integrationUIDs(items []model.IntegrationBinding) []string {
	result := make([]string, 0, len(items))
	for _, item := range items {
		result = append(result, item.UID)
	}
	return result
}

func integrationDisplayName(key string) string {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "prometheus":
		return "Prometheus"
	case "grafana":
		return "Grafana"
	case "loki":
		return "Loki"
	default:
		return strings.TrimSpace(key)
	}
}

func formatOptionalTime(value *time.Time) *string {
	if value == nil || value.IsZero() {
		return nil
	}
	formatted := capability.RFC3339(*value)
	return &formatted
}

func optionalString(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}

func stringPointer(value string) *string { return &value }

func pointerValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func projectionError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrCapabilityV2ProjectionInvalid, fmt.Sprintf(format, args...))
}
