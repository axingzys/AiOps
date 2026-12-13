package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/data/models"
	"gorm.io/gorm"
)

func statusSyncKubeConfig(endpoint string) string {
	return fmt.Sprintf(`apiVersion: v1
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
  user:
    token: test-token
`, endpoint)
}

func expectStatusSyncCluster(mock sqlmock.Sqlmock, id uint, endpoint string, status int) {
	mock.ExpectQuery("SELECT .*FROM `k8s_clusters` WHERE is_deleted = .*AND `k8s_clusters`.`id` =").
		WithArgs(false, id, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name", "kube_config", "status", "node_count", "pod_count", "version"}).
			AddRow(id, fmt.Sprint("cluster-", id), statusSyncKubeConfig(endpoint), status, 17, 402, "v1.22.1"))
}

func expectStatusSyncSuccess(mock sqlmock.Sqlmock, id uint, nodes, pods int, version bool, affected ...int64) {
	mock.ExpectBegin()
	q := mock.ExpectExec("UPDATE `k8s_clusters` SET `node_count`=.*`pod_count`=.*`status`=.*`status_synced_at`=")
	if version {
		q.WithArgs(nodes, pods, models.ClusterStatusNormal, sqlmock.AnyArg(), "v1.22.2", sqlmock.AnyArg(), id, false, models.ClusterStatusDisabled)
	} else {
		q.WithArgs(nodes, pods, models.ClusterStatusNormal, sqlmock.AnyArg(), sqlmock.AnyArg(), id, false, models.ClusterStatusDisabled)
	}
	rows := int64(1)
	if len(affected) != 0 {
		rows = affected[0]
	}
	q.WillReturnResult(sqlmock.NewResult(0, rows))
	mock.ExpectCommit()
}

func expectStatusSyncFailure(mock sqlmock.Sqlmock, id uint) {
	mock.ExpectBegin()
	// No count or successful-sampling columns may be written on failure.
	mock.ExpectExec("UPDATE `k8s_clusters` SET `status`=\\?,`updated_at`=\\? WHERE id = \\? AND is_deleted = \\? AND status <> \\?").
		WithArgs(models.ClusterStatusFailed, sqlmock.AnyArg(), id, false, models.ClusterStatusDisabled).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
}

func TestClusterResponseIncludesCachedPodCountAndSamplingTime(t *testing.T) {
	synced := time.Date(2026, 10, 20, 2, 30, 0, 0, time.UTC)
	for _, sample := range []*time.Time{nil, &synced} {
		response := (&ClusterService{}).toClusterResponse(&models.Cluster{ID: 1, NodeCount: 17, PodCount: 402, StatusSyncedAt: sample})
		raw, err := json.Marshal(response)
		if err != nil {
			t.Fatal(err)
		}
		var data map[string]any
		if err := json.Unmarshal(raw, &data); err != nil {
			t.Fatal(err)
		}
		if data["nodeCount"] != float64(17) || data["podCount"] != float64(402) {
			t.Fatalf("dashboard statistics missing from JSON: %s", raw)
		}
		value, present := data["statusSyncedAt"]
		if !present || sample == nil && value != nil || sample != nil && value != synced.Format(time.RFC3339) {
			t.Fatalf("incorrect sampling time in JSON: %s", raw)
		}
	}
}

func TestClusterStatusSyncCountsAllPagesAndSavesCompleteSnapshot(t *testing.T) {
	var requests atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/version" && r.URL.Query().Get("limit") != "500" {
			t.Errorf("unbounded list: %s", r.URL)
		}
		switch r.URL.Path + ":" + r.URL.Query().Get("continue") {
		case "/api/v1/nodes:":
			fmt.Fprint(w, `{"kind":"NodeList","apiVersion":"v1","metadata":{"continue":"nodes-next"},"items":[{"metadata":{"name":"node-1"}}]}`)
		case "/api/v1/nodes:nodes-next":
			fmt.Fprint(w, `{"kind":"NodeList","apiVersion":"v1","items":[{"metadata":{"name":"node-2"}}]}`)
		case "/api/v1/pods:":
			fmt.Fprint(w, `{"kind":"PodList","apiVersion":"v1","metadata":{"continue":"pods-next"},"items":[{},{}]}`)
		case "/api/v1/pods:pods-next":
			fmt.Fprint(w, `{"kind":"PodList","apiVersion":"v1","items":[{}]}`)
		case "/version:":
			fmt.Fprint(w, `{"gitVersion":"v1.22.2"}`)
		default:
			t.Errorf("unexpected request: %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	db, mock := governanceAccessDB(t)
	expectStatusSyncCluster(mock, 7, api.URL, models.ClusterStatusFailed)
	expectStatusSyncSuccess(mock, 7, 2, 3, true)
	if err := NewClusterService(db).SyncClusterStatus(context.Background(), 7); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 5 {
		t.Fatalf("requests = %d, want 5", requests.Load())
	}
}

func TestClusterStatusSyncPreservesCountsOnPodReadFailure(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/nodes" {
			fmt.Fprint(w, `{"kind":"NodeList","apiVersion":"v1","items":[{}]}`)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","message":"pods forbidden","reason":"Forbidden","code":403}`)
	}))
	defer api.Close()
	db, mock := governanceAccessDB(t)
	expectStatusSyncCluster(mock, 7, api.URL, models.ClusterStatusNormal)
	expectStatusSyncFailure(mock, 7)
	err := NewClusterService(db).SyncClusterStatus(context.Background(), 7)
	if err == nil || !strings.Contains(err.Error(), "pods forbidden") {
		t.Fatalf("Kubernetes error was not returned: %v", err)
	}
}

func TestClusterStatusSyncRetainsTLSVerification(t *testing.T) {
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("an untrusted TLS server must not receive an authenticated request")
	}))
	defer api.Close()
	db, mock := governanceAccessDB(t)
	expectStatusSyncCluster(mock, 7, api.URL, models.ClusterStatusNormal)
	expectStatusSyncFailure(mock, 7)
	err := NewClusterService(db).SyncClusterStatus(context.Background(), 7)
	if err == nil || !strings.Contains(err.Error(), "x509") {
		t.Fatalf("expected original certificate error, got %v", err)
	}
}

func TestClusterStatusSyncCancellationStopsInFlightRequest(t *testing.T) {
	started := make(chan struct{})
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer api.Close()
	db, mock := governanceAccessDB(t)
	expectStatusSyncCluster(mock, 7, api.URL, models.ClusterStatusNormal)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- NewClusterService(db).SyncClusterStatus(ctx, 7) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation was lost: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("request ignored cancellation")
	}
}

func TestClusterStatusSyncRejectsDisabledCluster(t *testing.T) {
	db, mock := governanceAccessDB(t)
	expectStatusSyncCluster(mock, 7, "http://unused.invalid", models.ClusterStatusDisabled)
	if err := NewClusterService(db).SyncClusterStatus(context.Background(), 7); err == nil || !strings.Contains(err.Error(), "已停用") {
		t.Fatalf("disabled cluster was synced: %v", err)
	}
}

func TestClusterStatusSyncDistinguishesUnchangedAndRemovedClusters(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/nodes":
			fmt.Fprint(w, `{"kind":"NodeList","apiVersion":"v1","items":[]}`)
		case "/api/v1/pods":
			fmt.Fprint(w, `{"kind":"PodList","apiVersion":"v1","items":[]}`)
		case "/version":
			fmt.Fprint(w, `{"gitVersion":"v1.22.2"}`)
		}
	}))
	defer api.Close()
	for _, active := range []int{0, 1} {
		t.Run(fmt.Sprint("active=", active), func(t *testing.T) {
			db, mock := governanceAccessDB(t)
			expectStatusSyncCluster(mock, 7, api.URL, models.ClusterStatusNormal)
			expectStatusSyncSuccess(mock, 7, 0, 0, true, 0)
			mock.ExpectQuery("SELECT count.*FROM `k8s_clusters` WHERE id = .*AND is_deleted = .*AND status <>").
				WithArgs(uint(7), false, models.ClusterStatusDisabled).
				WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(active))
			err := NewClusterService(db).SyncClusterStatus(context.Background(), 7)
			if active == 1 && err != nil {
				t.Fatalf("unchanged snapshot was treated as a missing cluster: %v", err)
			}
			if active == 0 && (err == nil || !strings.Contains(err.Error(), "删除或停用")) {
				t.Fatalf("removed cluster was reported as synced: %v", err)
			}
		})
	}
}

func TestClusterStatusSyncAllUpdatesHealthyClustersAndReturnsPartialFailure(t *testing.T) {
	newAPI := func(failPods bool) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/v1/nodes":
				fmt.Fprint(w, `{"kind":"NodeList","apiVersion":"v1","items":[]}`)
			case "/api/v1/pods":
				if failPods {
					w.WriteHeader(http.StatusForbidden)
					fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","message":"pods forbidden","reason":"Forbidden","code":403}`)
				} else {
					fmt.Fprint(w, `{"kind":"PodList","apiVersion":"v1","items":[]}`)
				}
			default:
				// Denied discovery must not discard successfully sampled counts.
				http.Error(w, "version forbidden", http.StatusForbidden)
			}
		}))
	}
	healthy, denied := newAPI(false), newAPI(true)
	defer healthy.Close()
	defer denied.Close()
	db, mock := governanceAccessDB(t)
	mock.MatchExpectationsInOrder(false)
	mock.ExpectQuery("SELECT .*FROM `k8s_clusters` WHERE is_deleted = .*AND status <>").WithArgs(false, models.ClusterStatusDisabled).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name"}).AddRow(1, "healthy").AddRow(2, "production"))
	expectStatusSyncCluster(mock, 1, healthy.URL, models.ClusterStatusNormal)
	expectStatusSyncCluster(mock, 2, denied.URL, models.ClusterStatusNormal)
	expectStatusSyncSuccess(mock, 1, 0, 0, false)
	expectStatusSyncFailure(mock, 2)
	err := NewClusterService(db).SyncAllClustersStatus(context.Background())
	if err == nil || !strings.Contains(err.Error(), "production") || !strings.Contains(err.Error(), "pods forbidden") {
		t.Fatalf("partial failure lost its identity or original error: %v", err)
	}
}

func TestClusterStatusSchedulerSamplesBeforeFirstTick(t *testing.T) {
	db, mock := governanceAccessDB(t)
	mock.ExpectQuery("SELECT .*FROM `k8s_clusters` WHERE is_deleted = .*AND status <>").WithArgs(false, models.ClusterStatusDisabled).
		WillReturnRows(sqlmock.NewRows([]string{"id", "name"}))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := db.Callback().Query().After("gorm:query").Register("test:cancel-initial-status-sync", func(*gorm.DB) { cancel() }); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		NewClusterService(db).runStatusSync(ctx, time.Hour)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("initial sampling waited for the periodic tick")
	}
}

func TestClusterStatusSchedulerRetriesAndStops(t *testing.T) {
	db, mock := governanceAccessDB(t)
	for i := 0; i < 3; i++ {
		q := mock.ExpectQuery("SELECT .*FROM `k8s_clusters` WHERE is_deleted = .*AND status <>").WithArgs(false, models.ClusterStatusDisabled)
		if i == 1 {
			q.WillReturnError(errors.New("temporary database failure"))
		} else {
			q.WillReturnRows(sqlmock.NewRows([]string{"id", "name"}))
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls atomic.Int32
	if err := db.Callback().Query().After("gorm:query").Register("test:cancel-status-sync", func(*gorm.DB) {
		if calls.Add(1) == 3 {
			cancel()
		}
	}); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		NewClusterService(db).runStatusSync(ctx, 5*time.Millisecond)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("scheduler did not retry or stop")
	}
	if calls.Load() != 3 {
		t.Fatalf("passes = %d, want 3", calls.Load())
	}
}
