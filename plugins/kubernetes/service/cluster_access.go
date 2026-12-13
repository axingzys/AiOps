package service

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

var ErrClusterAccessDenied = errors.New("权限不足：没有目标集群的访问权限")

type ClusterGovernanceAccess string

const (
	ClusterGovernanceRead   ClusterGovernanceAccess = "read"
	ClusterGovernanceManage ClusterGovernanceAccess = "manage"
)

// ClusterAccessService protects cluster-wide reports and alert configuration.
// A namespace grant or a credential alone does not authorize these unfiltered
// cluster-wide read models. Authorization is read afresh on every request.
type ClusterAccessService struct{ db *gorm.DB }

func NewClusterAccessService(db *gorm.DB) *ClusterAccessService {
	return &ClusterAccessService{db: db}
}

func resolveActivePlatformAdmin(ctx context.Context, db *gorm.DB, userID uint) (bool, error) {
	if db == nil || userID == 0 {
		return false, ErrClusterAccessDenied
	}
	var count int64
	if err := db.WithContext(ctx).Table("sys_user").
		Where("id = ? AND status = 1 AND deleted_at IS NULL", userID).Count(&count).Error; err != nil {
		return false, err
	}
	if count != 1 {
		return false, ErrClusterAccessDenied
	}
	if err := db.WithContext(ctx).Table("sys_role AS roles").
		Joins("JOIN sys_user_role AS memberships ON memberships.role_id = roles.id").
		Where("memberships.user_id = ? AND roles.code = ? AND roles.status = 1 AND roles.deleted_at IS NULL", userID, "admin").
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func governanceRoleNames(access ClusterGovernanceAccess) ([]string, error) {
	switch access {
	case ClusterGovernanceRead:
		return []string{"cluster-owner", "cluster-admin", "cluster-viewer", "opshub-v2-cluster-admin", "opshub-v2-cluster-viewer"}, nil
	case ClusterGovernanceManage:
		return []string{"cluster-owner", "cluster-admin", "opshub-v2-cluster-admin"}, nil
	default:
		return nil, ErrClusterAccessDenied
	}
}

func clusterGrantAllows(binding model.K8sUserRoleBinding, access ClusterGovernanceAccess) bool {
	if binding.RoleType != "ClusterRole" || binding.RoleNamespace != "" {
		return false
	}
	roles, err := governanceRoleNames(access)
	if err != nil {
		return false
	}
	for _, role := range roles {
		if binding.RoleName == role {
			return true
		}
	}
	return false
}

func (s *ClusterAccessService) scope(ctx context.Context, userID uint, access ClusterGovernanceAccess) (*gorm.DB, error) {
	roles, err := governanceRoleNames(access)
	if err != nil {
		return nil, err
	}
	admin, err := resolveActivePlatformAdmin(ctx, s.db, userID)
	if err != nil {
		return nil, err
	}
	query := s.db.WithContext(ctx).Table("k8s_clusters AS clusters").Where("clusters.is_deleted = 0")
	if admin {
		return query, nil
	}
	query = query.Where(`EXISTS (SELECT 1 FROM k8s_user_kube_configs AS credentials
		WHERE credentials.cluster_id = clusters.id AND credentials.user_id = ?
		AND credentials.is_active = 1 AND credentials.revoked_at IS NULL AND credentials.service_account <> '')`, userID).
		Where(`EXISTS (SELECT 1 FROM k8s_user_role_bindings AS grants
		WHERE grants.cluster_id = clusters.id AND grants.user_id = ?
		AND grants.role_type = 'ClusterRole' AND grants.role_namespace = '' AND grants.role_name IN ?)`, userID, roles)
	return query, nil
}

func (s *ClusterAccessService) Check(ctx context.Context, clusterID uint64, userID uint, access ClusterGovernanceAccess) error {
	if clusterID == 0 {
		return ErrClusterAccessDenied
	}
	query, err := s.scope(ctx, userID, access)
	if err != nil {
		return err
	}
	var count int64
	if err := query.Where("clusters.id = ?", clusterID).Count(&count).Error; err != nil {
		return fmt.Errorf("验证集群访问权限失败: %w", err)
	}
	if count != 1 {
		return ErrClusterAccessDenied
	}
	return nil
}

func (s *ClusterAccessService) AllowedClusterIDs(ctx context.Context, userID uint, access ClusterGovernanceAccess) ([]uint64, error) {
	query, err := s.scope(ctx, userID, access)
	if err != nil {
		return nil, err
	}
	ids := []uint64{}
	err = query.Order("clusters.id ASC").Pluck("clusters.id", &ids).Error
	return ids, err
}

// CurrentPlatformAdministrator rechecks the account and active role membership.
func CurrentPlatformAdministrator(ctx context.Context, db *gorm.DB, actor uint) (bool, error) {
	return resolveActivePlatformAdmin(ctx, db, actor)
}
