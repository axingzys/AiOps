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

package repository

import (
	"context"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

type CapabilityV2ReadRepository struct {
	db *gorm.DB
}

func NewCapabilityV2ReadRepository(db *gorm.DB) *CapabilityV2ReadRepository {
	return &CapabilityV2ReadRepository{db: db}
}

func (r *CapabilityV2ReadRepository) ListInstallations(
	ctx context.Context,
	clusterID uint64,
	query capability.ListQuery,
	capabilityPackageKeys []string,
) ([]model.Installation, int64, error) {
	db := r.db.WithContext(ctx).
		Table("k8s_addon_installations AS i").
		Joins("JOIN k8s_addon_packages AS p ON p.id = i.package_id").
		Where("i.cluster_id = ?", clusterID)
	db = applyInstallationFilters(db, query, capabilityPackageKeys)

	var total int64
	if err := db.Distinct("i.id").Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []model.Installation
	db = applySafeSort(db, query.Sort, installationSortColumns, "i.id DESC")
	err := db.Select("i.*").Offset(pageOffset(query)).Limit(query.PageSize).Find(&items).Error
	return items, total, err
}

func (r *CapabilityV2ReadRepository) GetInstallation(
	ctx context.Context,
	clusterID uint64,
	uid string,
) (model.Installation, error) {
	var item model.Installation
	err := r.db.WithContext(ctx).
		Where("cluster_id = ? AND uid = ?", clusterID, uid).
		First(&item).Error
	return item, err
}

func (r *CapabilityV2ReadRepository) PackagesByIDs(ctx context.Context, ids []uint64) (map[uint64]model.Package, error) {
	result := make(map[uint64]model.Package, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	var rows []model.Package
	if err := r.db.WithContext(ctx).Where("id IN ?", uniqueUint64(ids)).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.ID] = row
	}
	return result, nil
}

func (r *CapabilityV2ReadRepository) PackageVersionsByIDs(ctx context.Context, ids []uint64) (map[uint64]model.PackageVersion, error) {
	result := make(map[uint64]model.PackageVersion, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	var rows []model.PackageVersion
	if err := r.db.WithContext(ctx).Where("id IN ?", uniqueUint64(ids)).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.ID] = row
	}
	return result, nil
}

func (r *CapabilityV2ReadRepository) RevisionsByIDs(ctx context.Context, ids []uint64) (map[uint64]model.Revision, error) {
	result := make(map[uint64]model.Revision, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	var rows []model.Revision
	if err := r.db.WithContext(ctx).Where("id IN ?", uniqueUint64(ids)).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.ID] = row
	}
	return result, nil
}

func (r *CapabilityV2ReadRepository) ListInstallationRevisions(
	ctx context.Context,
	installationID uint64,
	limit int,
) ([]model.Revision, error) {
	var rows []model.Revision
	err := r.db.WithContext(ctx).
		Where("installation_id = ?", installationID).
		Order("revision_number DESC, id DESC").
		Limit(limit).
		Find(&rows).Error
	return rows, err
}

func (r *CapabilityV2ReadRepository) ConditionsBySubjects(
	ctx context.Context,
	subjectType string,
	uids []string,
) (map[string][]model.Condition, error) {
	result := make(map[string][]model.Condition, len(uids))
	if len(uids) == 0 {
		return result, nil
	}
	var rows []model.Condition
	err := r.db.WithContext(ctx).
		Where("subject_type = ? AND subject_uid IN ?", subjectType, uniqueStrings(uids)).
		Order("condition_type ASC, id ASC").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.SubjectUID] = append(result[row.SubjectUID], row)
	}
	return result, nil
}

func (r *CapabilityV2ReadRepository) ActiveOperationsByTargets(
	ctx context.Context,
	targetType string,
	uids []string,
) (map[string]model.Operation, error) {
	result := make(map[string]model.Operation, len(uids))
	if len(uids) == 0 {
		return result, nil
	}
	var rows []model.Operation
	err := r.db.WithContext(ctx).
		Where("target_type = ? AND target_uid IN ? AND status IN ?", targetType, uniqueStrings(uids), []string{"Pending", "Running"}).
		Order("created_at DESC, id DESC").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if _, exists := result[row.TargetUID]; !exists {
			result[row.TargetUID] = row
		}
	}
	return result, nil
}

func (r *CapabilityV2ReadRepository) GetRecoveryHold(ctx context.Context, scopeKey string) (model.RecoveryHold, error) {
	var hold model.RecoveryHold
	err := r.db.WithContext(ctx).
		Where("scope_key = ? AND status = ?", scopeKey, model.RecoveryHoldStatusActive).
		First(&hold).Error
	return hold, err
}

func (r *CapabilityV2ReadRepository) OperationsByIDs(ctx context.Context, ids []uint64) (map[uint64]model.Operation, error) {
	result := make(map[uint64]model.Operation, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	var rows []model.Operation
	if err := r.db.WithContext(ctx).Where("id IN ?", uniqueUint64(ids)).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.ID] = row
	}
	return result, nil
}

func (r *CapabilityV2ReadRepository) ListOperations(
	ctx context.Context,
	clusterID uint64,
	query capability.ListQuery,
) ([]model.Operation, int64, error) {
	db := r.db.WithContext(ctx).Model(&model.Operation{}).Where("cluster_id = ?", clusterID)
	db = applyOperationFilters(db, query)
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []model.Operation
	db = applySafeSort(db, query.Sort, operationSortColumns, "id DESC")
	err := db.Offset(pageOffset(query)).Limit(query.PageSize).Find(&items).Error
	return items, total, err
}

func (r *CapabilityV2ReadRepository) GetOperation(
	ctx context.Context,
	clusterID uint64,
	uid string,
) (model.Operation, error) {
	var item model.Operation
	err := r.db.WithContext(ctx).
		Where("cluster_id = ? AND uid = ?", clusterID, uid).
		First(&item).Error
	return item, err
}

func (r *CapabilityV2ReadRepository) InstallationTargetsByUID(
	ctx context.Context,
	clusterID uint64,
	uids []string,
) (map[string]model.Installation, error) {
	result := make(map[string]model.Installation, len(uids))
	if len(uids) == 0 {
		return result, nil
	}
	var rows []model.Installation
	err := r.db.WithContext(ctx).
		Where("cluster_id = ? AND uid IN ?", clusterID, uniqueStrings(uids)).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.UID] = row
	}
	return result, nil
}

func (r *CapabilityV2ReadRepository) ListIntegrations(
	ctx context.Context,
	clusterID uint64,
	query capability.ListQuery,
	now time.Time,
) ([]model.IntegrationBinding, int64, error) {
	db := r.db.WithContext(ctx).Model(&model.IntegrationBinding{}).Where("cluster_id = ?", clusterID)
	db = applyIntegrationFilters(db, query, now)
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []model.IntegrationBinding
	db = applySafeSort(db, query.Sort, integrationSortColumns, "id ASC")
	err := db.Offset(pageOffset(query)).Limit(query.PageSize).Find(&items).Error
	return items, total, err
}

func (r *CapabilityV2ReadRepository) GetIntegration(
	ctx context.Context,
	clusterID uint64,
	key string,
) (model.IntegrationBinding, error) {
	var item model.IntegrationBinding
	err := r.db.WithContext(ctx).
		Where("cluster_id = ? AND integration_key = ?", clusterID, key).
		First(&item).Error
	return item, err
}

func (r *CapabilityV2ReadRepository) ListPackages(
	ctx context.Context,
	query capability.ListQuery,
) ([]model.Package, int64, error) {
	db := activePackageCatalogQuery(r.db.WithContext(ctx))
	db = applyPackageFilters(db, query)
	var total int64
	if err := db.Distinct("p.id").Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []model.Package
	db = applySafeSort(db, query.Sort, packageSortColumns, "p.package_key ASC")
	err := db.Select("DISTINCT p.*").Offset(pageOffset(query)).Limit(query.PageSize).Find(&items).Error
	return items, total, err
}

func (r *CapabilityV2ReadRepository) GetPackage(ctx context.Context, packageKey string) (model.Package, error) {
	var item model.Package
	err := activePackageCatalogQuery(r.db.WithContext(ctx)).
		Select("DISTINCT p.*").
		Where("p.package_key = ?", packageKey).
		Take(&item).Error
	return item, err
}

func (r *CapabilityV2ReadRepository) ListPackageVersions(
	ctx context.Context,
	packageID uint64,
	query capability.ListQuery,
) ([]model.PackageVersion, int64, error) {
	db := activePackageVersionCatalogQuery(r.db.WithContext(ctx)).Where("pv.package_id = ?", packageID)
	db = applyPackageVersionFilters(db, query)
	var total int64
	if err := db.Distinct("pv.id").Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []model.PackageVersion
	db = applySafeSort(db, query.Sort, packageVersionSortColumns, "pv.id DESC")
	err := db.Select("pv.*").Offset(pageOffset(query)).Limit(query.PageSize).Find(&items).Error
	return items, total, err
}

func (r *CapabilityV2ReadRepository) GetPackageVersion(
	ctx context.Context,
	packageID uint64,
	version string,
) (model.PackageVersion, error) {
	var item model.PackageVersion
	err := activePackageVersionCatalogQuery(r.db.WithContext(ctx)).
		Select("pv.*").
		Where("pv.package_id = ? AND pv.version = ?", packageID, version).
		Take(&item).Error
	return item, err
}

// activePackageCatalogQuery is the public catalog visibility boundary. A
// package is visible only while at least one of its versions belongs to the
// repository's atomically selected active snapshot. Historical package rows
// remain addressable through PackagesByIDs for installation/revision history.
func activePackageCatalogQuery(db *gorm.DB) *gorm.DB {
	return db.Table("k8s_addon_packages AS p").
		Joins("JOIN k8s_addon_repositories AS r ON r.id = p.repository_id").
		Joins("JOIN k8s_addon_repository_sync_snapshots AS active_snapshot ON active_snapshot.id = r.active_sync_snapshot_id AND active_snapshot.repository_id = r.id AND active_snapshot.status = ?", "Active").
		Joins("JOIN k8s_addon_repository_snapshot_versions AS membership ON membership.snapshot_id = active_snapshot.id").
		Joins("JOIN k8s_addon_package_versions AS active_version ON active_version.id = membership.package_version_id AND active_version.package_id = p.id")
}

// activePackageVersionCatalogQuery applies the same active-snapshot boundary
// to version reads. PackageVersionsByIDs intentionally does not use this query
// because immutable revisions may reference a version no longer in a catalog.
func activePackageVersionCatalogQuery(db *gorm.DB) *gorm.DB {
	return db.Table("k8s_addon_package_versions AS pv").
		Joins("JOIN k8s_addon_packages AS p ON p.id = pv.package_id").
		Joins("JOIN k8s_addon_repositories AS r ON r.id = p.repository_id").
		Joins("JOIN k8s_addon_repository_sync_snapshots AS active_snapshot ON active_snapshot.id = r.active_sync_snapshot_id AND active_snapshot.repository_id = r.id AND active_snapshot.status = ?", "Active").
		Joins("JOIN k8s_addon_repository_snapshot_versions AS membership ON membership.snapshot_id = active_snapshot.id AND membership.package_version_id = pv.id")
}

func (r *CapabilityV2ReadRepository) RepositoriesByIDs(ctx context.Context, ids []uint64) (map[uint64]model.Repository, error) {
	result := make(map[uint64]model.Repository, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	var rows []model.Repository
	if err := r.db.WithContext(ctx).Where("id IN ?", uniqueUint64(ids)).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.ID] = row
	}
	return result, nil
}

func (r *CapabilityV2ReadRepository) ListRepositories(
	ctx context.Context,
	query capability.ListQuery,
) ([]model.Repository, int64, error) {
	db := r.db.WithContext(ctx).Model(&model.Repository{})
	db = applyRepositoryFilters(db, query)
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []model.Repository
	db = applySafeSort(db, query.Sort, repositorySortColumns, "repository_key ASC")
	err := db.Offset(pageOffset(query)).Limit(query.PageSize).Find(&items).Error
	return items, total, err
}

var installationSortColumns = map[string]string{"updatedAt": "i.updated_at", "id": "i.id"}
var operationSortColumns = map[string]string{"createdAt": "created_at", "id": "id"}
var integrationSortColumns = map[string]string{"updatedAt": "updated_at", "id": "id", "integrationKey": "integration_key"}
var packageSortColumns = map[string]string{"updatedAt": "p.updated_at", "id": "p.id", "packageKey": "p.package_key", "displayName": "p.display_name"}
var packageVersionSortColumns = map[string]string{"publishedAt": "pv.published_at", "version": "pv.version", "id": "pv.id"}
var repositorySortColumns = map[string]string{"updatedAt": "updated_at", "id": "id", "repositoryKey": "repository_key"}

func applyInstallationFilters(db *gorm.DB, query capability.ListQuery, capabilityPackageKeys []string) *gorm.DB {
	if query.Q != "" {
		pattern := likePattern(query.Q)
		db = db.Where("(i.uid LIKE ? OR i.release_name LIKE ? OR i.namespace LIKE ? OR p.package_key LIKE ? OR p.display_name LIKE ?)", pattern, pattern, pattern, pattern, pattern)
	}
	if values := query.Filters["packageKey"]; len(values) > 0 {
		db = db.Where("p.package_key IN ?", values)
	}
	if values := query.Filters["namespace"]; len(values) > 0 {
		db = db.Where("i.namespace IN ?", values)
	}
	if values := query.Filters["lifecycleStatus"]; len(values) > 0 {
		db = db.Where("i.lifecycle_status IN ?", values)
	}
	if values := query.Filters["health"]; len(values) > 0 {
		db = db.Where("i.health_status IN ?", values)
	}
	if values := query.Filters["sync"]; len(values) > 0 {
		db = db.Where("i.sync_status IN ?", values)
	}
	if values := query.Filters["compatibility"]; len(values) > 0 && !contains(values, string(capability.CompatibilityUnknown)) {
		db = db.Where("1 = 0")
	}
	if capabilityPackageKeys != nil {
		if len(capabilityPackageKeys) == 0 {
			db = db.Where("1 = 0")
		} else {
			db = db.Where("p.package_key IN ?", capabilityPackageKeys)
		}
	}
	if values := query.Filters["updateAvailable"]; len(values) > 0 {
		exists := "EXISTS (SELECT 1 FROM k8s_addon_package_versions candidate JOIN k8s_addon_package_versions desired ON desired.id = i.desired_package_version_id WHERE candidate.package_id = i.package_id AND candidate.status = 'Active' AND candidate.published_at > desired.published_at)"
		if values[0] == "true" {
			db = db.Where(exists)
		} else {
			db = db.Where("NOT " + exists)
		}
	}
	return db
}

func applyOperationFilters(db *gorm.DB, query capability.ListQuery) *gorm.DB {
	if query.Q != "" {
		pattern := likePattern(query.Q)
		db = db.Where("(uid LIKE ? OR action LIKE ? OR target_uid LIKE ? OR request_id LIKE ? OR operator_name LIKE ?)", pattern, pattern, pattern, pattern, pattern)
	}
	if values := query.Filters["status"]; len(values) > 0 {
		db = db.Where("status IN ?", values)
	}
	if values := query.Filters["targetType"]; len(values) > 0 {
		db = db.Where("target_type IN ?", values)
	}
	if values := query.Filters["action"]; len(values) > 0 {
		db = db.Where("action IN ?", values)
	}
	if values := query.Filters["targetId"]; len(values) > 0 {
		db = db.Where("target_uid IN ?", values)
	}
	if values := query.Filters["installationId"]; len(values) > 0 {
		db = db.Where("target_type = ? AND target_uid IN ?", "installation", values)
	}
	if values := query.Filters["operatorId"]; len(values) > 0 {
		ids := make([]uint64, 0, len(values))
		for _, value := range values {
			id, err := strconv.ParseUint(value, 10, 64)
			if err == nil && id > 0 {
				ids = append(ids, id)
			}
		}
		db = db.Where("operator_id IN ?", ids)
	}
	if values := query.Filters["createdAfter"]; len(values) > 0 {
		db = db.Where("created_at >= ?", values[0])
	}
	if values := query.Filters["createdBefore"]; len(values) > 0 {
		db = db.Where("created_at <= ?", values[0])
	}
	return db
}

func applyIntegrationFilters(db *gorm.DB, query capability.ListQuery, now time.Time) *gorm.DB {
	if query.Q != "" {
		pattern := likePattern(query.Q)
		db = db.Where("(uid LIKE ? OR integration_key LIKE ?)", pattern, pattern)
	}
	if values := query.Filters["integrationKey"]; len(values) > 0 {
		db = db.Where("integration_key IN ?", values)
	}
	if values := query.Filters["bindingStatus"]; len(values) > 0 {
		db = db.Where("binding_status IN ?", values)
	}
	if values := query.Filters["health"]; len(values) > 0 {
		db = db.Where("health_status IN ?", values)
	}
	if values := query.Filters["freshness"]; len(values) > 0 {
		cutoff := now.Add(-10 * time.Minute)
		parts := make([]string, 0, len(values))
		args := make([]any, 0, len(values)*2)
		for _, value := range values {
			switch capability.FreshnessStatus(value) {
			case capability.FreshnessFresh:
				parts = append(parts, "(last_tested_at >= ? AND last_tested_at <= ?)")
				args = append(args, cutoff, now)
			case capability.FreshnessStale:
				parts = append(parts, "last_tested_at < ?")
				args = append(args, cutoff)
			case capability.FreshnessUnknown:
				parts = append(parts, "(last_tested_at IS NULL OR last_tested_at > ?)")
				args = append(args, now)
			}
		}
		db = db.Where("("+strings.Join(parts, " OR ")+")", args...)
	}
	return db
}

func applyPackageFilters(db *gorm.DB, query capability.ListQuery) *gorm.DB {
	if query.Q != "" {
		pattern := likePattern(query.Q)
		db = db.Where("(p.package_key LIKE ? OR p.source_name LIKE ? OR p.display_name LIKE ? OR p.description LIKE ?)", pattern, pattern, pattern, pattern)
	}
	if values := query.Filters["repositoryId"]; len(values) > 0 {
		db = db.Where("r.uid IN ?", values)
	}
	if values := query.Filters["status"]; len(values) > 0 {
		db = db.Where("p.lifecycle_status IN ?", values)
	}
	if values := query.Filters["compatibility"]; len(values) > 0 && !contains(values, string(capability.CompatibilityUnknown)) {
		db = db.Where("1 = 0")
	}
	if values := query.Filters["stability"]; len(values) > 0 && !contains(values, "beta") {
		db = db.Where("1 = 0")
	}
	return db
}

func applyPackageVersionFilters(db *gorm.DB, query capability.ListQuery) *gorm.DB {
	if query.Q != "" {
		pattern := likePattern(query.Q)
		db = db.Where("(pv.uid LIKE ? OR pv.version LIKE ? OR pv.app_version LIKE ?)", pattern, pattern, pattern)
	}
	if values := query.Filters["status"]; len(values) > 0 {
		db = db.Where("pv.status IN ?", values)
	}
	if values := query.Filters["signatureStatus"]; len(values) > 0 {
		db = db.Where("pv.signature_status IN ?", values)
	}
	return db
}

func applyRepositoryFilters(db *gorm.DB, query capability.ListQuery) *gorm.DB {
	if query.Q != "" {
		pattern := likePattern(query.Q)
		db = db.Where("(repository_key LIKE ? OR display_name LIKE ? OR url LIKE ?)", pattern, pattern, pattern)
	}
	if values := query.Filters["repositoryType"]; len(values) > 0 {
		db = db.Where("repository_type IN ?", values)
	}
	if values := query.Filters["syncStatus"]; len(values) > 0 {
		db = db.Where("sync_status IN ?", values)
	}
	if values := query.Filters["enabled"]; len(values) > 0 {
		db = db.Where("enabled = ?", values[0] == "true")
	}
	return db
}

func applySafeSort(db *gorm.DB, sortFields []capability.SortField, columns map[string]string, fallback string) *gorm.DB {
	applied := make(map[string]struct{}, len(sortFields)+1)
	for _, field := range sortFields {
		column, ok := columns[field.Field]
		if !ok {
			continue
		}
		direction := "ASC"
		if field.Direction == "desc" {
			direction = "DESC"
		}
		db = db.Order(column + " " + direction)
		applied[field.Field] = struct{}{}
	}
	if _, hasID := applied["id"]; !hasID {
		db = db.Order(fallback)
	}
	return db
}

func pageOffset(query capability.ListQuery) int { return (query.Page - 1) * query.PageSize }

func likePattern(value string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + replacer.Replace(strings.TrimSpace(value)) + "%"
}

func contains(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}

func uniqueUint64(values []uint64) []uint64 {
	seen := make(map[uint64]struct{}, len(values))
	result := make([]uint64, 0, len(values))
	for _, value := range values {
		if value == 0 {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, raw := range values {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}
