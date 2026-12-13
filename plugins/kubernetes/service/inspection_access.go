package service

import (
	"context"
	"errors"
	"net/http"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"k8s.io/client-go/kubernetes"
)

var ErrInspectionSingleCluster = errors.New("当前巡检仅支持一次选择一个有效集群")

func (s *InspectionService) authorizeInspection(ctx context.Context, inspectionID uint64, userID uint, access ClusterGovernanceAccess) error {
	if _, err := resolveActivePlatformAdmin(ctx, s.db, userID); err != nil {
		return err
	}
	var inspection model.ClusterInspection
	// Fetch only the authorization target before allowing any report content out.
	if err := s.db.WithContext(ctx).Select("id", "cluster_id").First(&inspection, inspectionID).Error; err != nil {
		return err
	}
	return NewClusterAccessService(s.db).Check(ctx, inspection.ClusterID, userID, access)
}

// The background scan uses the initiating user's identity. Each read rechecks
// the current grant so queued/running scans cannot keep an old administrator
// connection after the principal loses cluster-wide read access.
func (s *InspectionService) inspectionClient(ctx context.Context, inspection *model.ClusterInspection) (*kubernetes.Clientset, error) {
	access := NewClusterAccessService(s.db)
	check := func(ctx context.Context) error {
		return access.Check(ctx, inspection.ClusterID, uint(inspection.UserID), ClusterGovernanceRead)
	}
	if err := check(ctx); err != nil {
		return nil, err
	}
	config, err := s.clusterService.GetRESTConfigForUser(ctx, uint(inspection.ClusterID), uint(inspection.UserID))
	if err != nil {
		return nil, err
	}
	config.Wrap(func(base http.RoundTripper) http.RoundTripper {
		return &inspectionReadTransport{base: base, check: check}
	})
	return kubernetes.NewForConfig(config)
}

type inspectionReadTransport struct {
	base  http.RoundTripper
	check func(context.Context) error
}

func (t *inspectionReadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet {
		return nil, ErrClusterAccessDenied
	}
	if err := t.check(req.Context()); err != nil {
		return nil, err
	}
	return t.base.RoundTrip(req)
}
