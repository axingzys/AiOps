package repository

import (
	"context"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

// ListInstallationRevisionsPage keeps the immutable revision query scoped to
// the already-authorized installation primary key. The caller must first
// resolve that installation by cluster ID and public UID.
func (r *CapabilityV2ReadRepository) ListInstallationRevisionsPage(
	ctx context.Context,
	installationID uint64,
	query capability.ListQuery,
) ([]model.Revision, int64, error) {
	db := r.db.WithContext(ctx).
		Model(&model.Revision{}).
		Where("installation_id = ?", installationID)
	if query.Q != "" {
		db = db.Where("uid LIKE ?", likePattern(query.Q))
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.Revision
	db = applySafeSort(db, query.Sort, revisionSortColumns, "revision_number DESC, id DESC")
	err := db.Offset(pageOffset(query)).Limit(query.PageSize).Find(&rows).Error
	return rows, total, err
}

func (r *CapabilityV2ReadRepository) GetInstallationRevision(
	ctx context.Context,
	installationID uint64,
	uid string,
) (model.Revision, error) {
	var row model.Revision
	err := r.db.WithContext(ctx).
		Where("installation_id = ? AND uid = ?", installationID, uid).
		First(&row).Error
	return row, err
}

func (r *CapabilityV2ReadRepository) GetInstallationRevisionByID(
	ctx context.Context,
	installationID uint64,
	revisionID uint64,
) (model.Revision, error) {
	var row model.Revision
	err := r.db.WithContext(ctx).
		Where("installation_id = ? AND id = ?", installationID, revisionID).
		First(&row).Error
	return row, err
}

// GetInstallationSourceOperation prevents a corrupt or cross-scope Recovery
// Hold from causing an operation belonging to another cluster/installation to
// be projected into this response.
func (r *CapabilityV2ReadRepository) GetInstallationSourceOperation(
	ctx context.Context,
	clusterID uint64,
	installationUID string,
	operationID uint64,
) (model.Operation, error) {
	var row model.Operation
	err := r.db.WithContext(ctx).
		Where(
			"id = ? AND cluster_id = ? AND target_type = ? AND target_uid = ?",
			operationID,
			clusterID,
			"installation",
			installationUID,
		).
		First(&row).Error
	return row, err
}

var revisionSortColumns = map[string]string{
	"revisionNumber": "revision_number",
	"createdAt":      "created_at",
	"id":             "id",
}
