package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"k8s.io/client-go/kubernetes"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func governanceAccessDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
	})
	return db, mock
}

func expectGovernancePrincipal(mock sqlmock.Sqlmock, userID uint, admin bool) {
	mock.ExpectQuery("SELECT count.*FROM `sys_user` WHERE id = .*status = 1 AND deleted_at IS NULL").
		WithArgs(userID).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	adminCount := 0
	if admin {
		adminCount = 1
	}
	mock.ExpectQuery("SELECT count.*FROM sys_role AS roles.*roles.status = 1 AND roles.deleted_at IS NULL").
		WithArgs(userID, "admin").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(adminCount))
}

// The SQL assertion covers the credential/role conjunction and namespace scope,
// including aggregate/history paths which do not contact Kubernetes.
const governanceScopePattern = `FROM k8s_clusters AS clusters WHERE clusters.is_deleted = 0.*credentials.user_id = \?.*credentials.is_active = 1 AND credentials.revoked_at IS NULL.*grants.user_id = \?.*grants.role_type = 'ClusterRole' AND grants.role_namespace = '' AND grants.role_name IN`

func expectGovernanceDenied(mock sqlmock.Sqlmock, userID uint, clusterID uint64, manage bool) {
	expectGovernancePrincipal(mock, userID, false)
	q := mock.ExpectQuery("SELECT count.*" + governanceScopePattern)
	if manage {
		q.WithArgs(userID, userID, "cluster-owner", "cluster-admin", "opshub-v2-cluster-admin", clusterID)
	} else {
		q.WithArgs(userID, userID, "cluster-owner", "cluster-admin", "cluster-viewer", "opshub-v2-cluster-admin", "opshub-v2-cluster-viewer", clusterID)
	}
	q.WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
}

func TestGovernanceClusterGrantScope(t *testing.T) {
	cases := []struct {
		name, kind, namespace string
		read, manage          bool
	}{
		{"cluster-owner", "ClusterRole", "", true, true},
		{"cluster-admin", "ClusterRole", "", true, true},
		{"cluster-viewer", "ClusterRole", "", true, false},
		{"admin", "Role", "production", false, false},
		{"cluster-owner", "Role", "production", false, false},
		{"cluster-owner", "ClusterRole", "production", false, false},
		{"admin", "ClusterRole", "", false, false},
		{"custom-role", "ClusterRole", "", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name+"/"+tc.kind+"/"+tc.namespace, func(t *testing.T) {
			grant := model.K8sUserRoleBinding{RoleName: tc.name, RoleType: tc.kind, RoleNamespace: tc.namespace}
			if clusterGrantAllows(grant, ClusterGovernanceRead) != tc.read || clusterGrantAllows(grant, ClusterGovernanceManage) != tc.manage {
				t.Fatal("grant escaped its scope")
			}
		})
	}
}

func TestGovernanceWarmUserClientCacheCannotSurviveRevocation(t *testing.T) {
	db, mock := governanceAccessDB(t)
	// Separate service instances represent handlers/process-local caches that
	// cannot invalidate one another. Neither may use its old admin connection.
	for _, s := range []*ClusterService{NewClusterService(db), NewClusterService(db)} {
		s.clientsetCache["20-77"] = &kubernetes.Clientset{}
		expectGovernancePrincipal(mock, 77, false)
		mock.ExpectQuery("SELECT .*FROM `k8s_user_kube_configs`.*is_active = 1 AND revoked_at IS NULL").
			WithArgs(uint(20), uint(77), 1).WillReturnRows(sqlmock.NewRows([]string{"id"}))
		client, err := s.GetClientsetForUser(context.Background(), 20, 77)
		if client != nil || !errors.Is(err, ErrClusterAccessDenied) {
			t.Fatalf("cached administrator survived demotion/revocation: client=%v err=%v", client, err)
		}
	}
}

func TestGovernanceDisabledUserAndAuthorizationFailureFailClosed(t *testing.T) {
	for _, unavailable := range []bool{false, true} {
		t.Run(map[bool]string{false: "disabled", true: "database unavailable"}[unavailable], func(t *testing.T) {
			db, mock := governanceAccessDB(t)
			s := NewClusterService(db)
			s.clientsetCache["20-77"] = &kubernetes.Clientset{}
			q := mock.ExpectQuery("SELECT count.*FROM `sys_user`").WithArgs(uint(77))
			if unavailable {
				q.WillReturnError(errors.New("database unavailable"))
			} else {
				q.WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
			}
			if client, err := s.GetClientsetForUser(context.Background(), 20, 77); err == nil || client != nil {
				t.Fatal("cached administrator returned without current authorization")
			}
		})
	}
}

func TestGovernanceInspectionRejectsNonSingleTargetBeforeStarting(t *testing.T) {
	s := NewInspectionService(nil, nil)
	for _, req := range []*model.StartInspectionRequest{nil, {ClusterIDs: []uint64{}}, {ClusterIDs: []uint64{0}}, {ClusterIDs: []uint64{10, 20}}, {ClusterIDs: []uint64{10, 10}}} {
		if _, err := s.StartInspection(context.Background(), req); !errors.Is(err, ErrInspectionSingleCluster) {
			t.Fatalf("invalid target list accepted: %#v, %v", req, err)
		}
	}
}

func TestGovernanceInspectionStartAndBackgroundRecheckAccess(t *testing.T) {
	db, mock := governanceAccessDB(t)
	s := NewInspectionService(db, nil)
	expectGovernanceDenied(mock, 77, 20, false)
	if _, err := s.StartInspection(context.Background(), &model.StartInspectionRequest{ClusterIDs: []uint64{20}, UserID: 77}); !errors.Is(err, ErrClusterAccessDenied) {
		t.Fatalf("unauthorized inspection started: %v", err)
	}
	expectGovernanceDenied(mock, 77, 20, false)
	if _, err := s.inspectionClient(context.Background(), &model.ClusterInspection{ClusterID: 20, UserID: 77}); !errors.Is(err, ErrClusterAccessDenied) {
		t.Fatalf("queued scan ignored revocation: %v", err)
	}
}

func TestGovernanceInspectionRecordsRequireCurrentClusterScope(t *testing.T) {
	for _, operation := range []string{"progress", "result-and-export", "delete"} {
		t.Run(operation, func(t *testing.T) {
			db, mock := governanceAccessDB(t)
			s := NewInspectionService(db, nil)
			expectGovernancePrincipal(mock, 77, false)
			mock.ExpectQuery("SELECT `id`,`cluster_id` FROM `k8s_cluster_inspections`").WithArgs(uint64(9), 1).
				WillReturnRows(sqlmock.NewRows([]string{"id", "cluster_id"}).AddRow(9, 20))
			expectGovernanceDenied(mock, 77, 20, operation == "delete")
			var err error
			switch operation {
			case "progress":
				_, err = s.GetInspectionProgress(context.Background(), 9, 77)
			case "result-and-export":
				_, _, err = s.GetInspectionResult(context.Background(), 9, 77)
			case "delete":
				err = s.DeleteInspection(context.Background(), 9, 77)
			}
			if !errors.Is(err, ErrClusterAccessDenied) {
				t.Fatalf("record escaped target authorization: %v", err)
			}
		})
	}
}

func TestGovernanceInspectionHistoryFiltersBeforeCountAndPagination(t *testing.T) {
	db, mock := governanceAccessDB(t)
	expectGovernancePrincipal(mock, 77, false)
	mock.ExpectQuery("SELECT `clusters`.`id` "+governanceScopePattern).
		WithArgs(uint(77), uint(77), "cluster-owner", "cluster-admin", "cluster-viewer", "opshub-v2-cluster-admin", "opshub-v2-cluster-viewer").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(20))
	mock.ExpectQuery("SELECT count.*FROM `k8s_cluster_inspections` WHERE cluster_id IN").WithArgs(uint64(20)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery("SELECT .*FROM `k8s_cluster_inspections` WHERE cluster_id IN .*ORDER BY created_at DESC LIMIT").
		WithArgs(uint64(20), 10).WillReturnRows(sqlmock.NewRows([]string{"id", "cluster_id", "cluster_name"}).AddRow(9, 20, "allowed"))
	items, total, err := NewInspectionService(db, nil).GetInspectionHistory(context.Background(), 0, 1, 10, 77)
	if err != nil || total != 1 || len(items) != 1 || items[0].ClusterID != 20 {
		t.Fatalf("history was not scoped: items=%+v total=%d err=%v", items, total, err)
	}
}

type governanceRoundTripFunc func(*http.Request) (*http.Response, error)

func (f governanceRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGovernanceInspectionTransportRechecksAndOnlyReads(t *testing.T) {
	allowed, calls := true, 0
	transport := &inspectionReadTransport{
		check: func(context.Context) error {
			if !allowed {
				return ErrClusterAccessDenied
			}
			return nil
		},
		base: governanceRoundTripFunc(func(*http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		}),
	}
	request, _ := http.NewRequest(http.MethodGet, "https://cluster.invalid/api/v1/pods", nil)
	response, err := transport.RoundTrip(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	allowed = false
	if _, err := transport.RoundTrip(request); !errors.Is(err, ErrClusterAccessDenied) {
		t.Fatal("revoked scan continued reading")
	}
	allowed = true
	request.Method = http.MethodPost
	if _, err := transport.RoundTrip(request); !errors.Is(err, ErrClusterAccessDenied) {
		t.Fatal("inspection transport permitted a write")
	}
	if calls != 1 {
		t.Fatalf("unexpected upstream calls: %d", calls)
	}
}
