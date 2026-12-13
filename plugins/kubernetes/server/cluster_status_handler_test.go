package server

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func expectStatusSyncAdministrator(mock sqlmock.Sqlmock) {
	mock.ExpectQuery("SELECT count.*FROM `sys_user`.*status = 1 AND deleted_at IS NULL").WithArgs(uint(77)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery("SELECT count.*FROM sys_role AS roles.*roles.code = .*roles.status = 1 AND roles.deleted_at IS NULL").WithArgs(uint(77), "admin").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
}

func TestClusterStatusHandlersReturnSyncFailure(t *testing.T) {
	for _, all := range []bool{false, true} {
		t.Run(fmt.Sprint("all=", all), func(t *testing.T) {
			db, mock := governanceHandlerDB(t)
			expectStatusSyncAdministrator(mock)
			if all {
				mock.ExpectQuery("SELECT .*FROM `k8s_clusters` WHERE is_deleted = .*AND status <>").WithArgs(false, 3).
					WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow(20, "production"))
			}
			mock.ExpectQuery("SELECT .*FROM `k8s_clusters` WHERE is_deleted = .*AND `k8s_clusters`.`id` =").WithArgs(false, uint(20), 1).
				WillReturnError(errors.New("registered cluster unavailable"))
			c, w := governanceHandlerContext(http.MethodPost, "")
			handler := NewClusterHandler(db)
			if all {
				handler.SyncAllClustersStatus(c)
			} else {
				handler.SyncClusterStatus(c)
			}
			if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "registered cluster unavailable") {
				t.Fatalf("failed sync reported success: %d %s", w.Code, w.Body.String())
			}
			if all && !strings.Contains(w.Body.String(), "production") {
				t.Fatalf("failed cluster not identified: %s", w.Body.String())
			}
		})
	}
}

func TestClusterStatusHandlersRequireCurrentAdministrator(t *testing.T) {
	for _, all := range []bool{false, true} {
		db, mock := governanceHandlerDB(t)
		expectGovernanceHandlerPrincipal(mock)
		c, w := governanceHandlerContext(http.MethodPost, "")
		handler := &ClusterHandler{db: db}
		if all {
			handler.SyncAllClustersStatus(c)
		} else {
			handler.SyncClusterStatus(c)
		}
		if w.Code != http.StatusForbidden {
			t.Fatalf("delegated member reached registered credentials: %d %s", w.Code, w.Body.String())
		}
	}
}

func TestClusterStatusHandlerWaitsForStatisticsWrite(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/nodes":
			fmt.Fprint(w, `{"kind":"NodeList","apiVersion":"v1","items":[{}]}`)
		case "/api/v1/pods":
			fmt.Fprint(w, `{"kind":"PodList","apiVersion":"v1","items":[{},{}]}`)
		case "/version":
			fmt.Fprint(w, `{"gitVersion":"v1.22.2"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	config := fmt.Sprintf(`apiVersion: v1
kind: Config
current-context: test
clusters:
- name: test
  cluster:
    server: %s
contexts:
- name: test
  context:
    cluster: test
    user: test
users:
- name: test
  user: {}
`, api.URL)
	db, mock := governanceHandlerDB(t)
	expectStatusSyncAdministrator(mock)
	mock.ExpectQuery("SELECT .*FROM `k8s_clusters` WHERE is_deleted = .*AND `k8s_clusters`.`id` =").WithArgs(false, uint(20), 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "status", "kube_config"}).AddRow(20, 1, config))
	mock.ExpectBegin()
	mock.ExpectExec("UPDATE `k8s_clusters` SET `node_count`=.*`pod_count`=.*`status`=.*`status_synced_at`=").
		WithArgs(1, 2, 1, sqlmock.AnyArg(), "v1.22.2", sqlmock.AnyArg(), uint(20), false, 3).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	c, w := governanceHandlerContext(http.MethodPost, "")
	NewClusterHandler(db).SyncClusterStatus(c)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "同步成功") {
		t.Fatalf("sync did not finish successfully: %d %s", w.Code, w.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("response arrived before the statistics write: %v", err)
	}
}
