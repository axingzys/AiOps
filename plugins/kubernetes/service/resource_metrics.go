package service

import (
	"context"
	metrics "k8s.io/metrics/pkg/client/clientset/versioned"
)

// Metrics requests made on behalf of users must not reuse the internal observer's
// administrator client. RBAC and credential changes apply on each new request.
func (s *ClusterService) GetMetricsClientsetForUser(ctx context.Context, clusterID, userID uint) (*metrics.Clientset, error) {
	config, err := s.GetRESTConfigForUser(ctx, clusterID, userID)
	if err != nil {
		return nil, err
	}
	return metrics.NewForConfig(config)
}
