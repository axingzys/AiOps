package service

import (
	"context"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

// ResourceCandidateClusters only discovers connections. Kubernetes authorizes
// every resource List/Get with the user's credentials after this lookup.
func (s *ClusterService) ResourceCandidateClusters(ctx context.Context, userID uint) ([]uint, error) {
	admin, err := s.isPlatformAdmin(ctx, userID)
	if err != nil {
		return nil, err
	}
	query := s.db.WithContext(ctx).Table("k8s_clusters").Where("is_deleted = 0")
	if !admin {
		query = query.Where(`EXISTS (SELECT 1 FROM k8s_user_kube_configs c WHERE c.cluster_id = k8s_clusters.id AND c.user_id = ? AND c.is_active = 1 AND c.revoked_at IS NULL AND c.service_account <> '')`, userID)
	}
	ids := []uint{}
	err = query.Order("id").Pluck("id", &ids).Error
	return ids, err
}

func (s *ClusterService) ResourceCandidateNamespaces(ctx context.Context, clusterID, userID uint) ([]string, error) {
	namespaces := []string{}
	err := s.db.WithContext(ctx).Model(&model.K8sUserRoleBinding{}).
		Where("cluster_id = ? AND user_id = ? AND role_namespace <> ''", clusterID, userID).
		Distinct("role_namespace").Order("role_namespace").Pluck("role_namespace", &namespaces).Error
	return namespaces, err
}
