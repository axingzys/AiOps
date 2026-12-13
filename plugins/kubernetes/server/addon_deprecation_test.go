package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func TestLegacyAddonDeprecationAddsHeadersAndPrivacyMinimizedTelemetry(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := &memoryLegacyHitRecorder{}
	observedAt := time.Date(2026, 9, 5, 3, 4, 5, 0, time.UTC)
	router := gin.New()
	router.Use(legacyAddonDeprecationMiddlewareWithRecorder(recorder, func() time.Time { return observedAt }))
	router.POST("/api/v1/plugins/kubernetes/clusters/:id/addons/logging/query-range", func(c *gin.Context) {
		recorder.events = append(recorder.events, "handler")
		c.JSON(http.StatusOK, gin.H{"token": "must-not-enter-telemetry"})
	})
	request := httptest.NewRequest(http.MethodPost, "/api/v1/plugins/kubernetes/clusters/20/addons/logging/query-range?token=secret", strings.NewReader(`{"password":"secret"}`))
	request.Header.Set("Authorization", "Bearer secret")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Header().Get("Deprecation") != "true" ||
		!strings.Contains(response.Header().Get("Link"), "/clusters/20/capabilities") ||
		!strings.Contains(response.Header().Get("Warning"), "Legacy add-on API is deprecated") {
		t.Fatalf("missing deprecation headers: %#v", response.Header())
	}
	if response.Header().Get("Sunset") != "" {
		t.Fatalf("Sunset must remain unscheduled until the two-release retirement gate passes: %#v", response.Header())
	}
	if len(recorder.hits) != 1 {
		t.Fatalf("telemetry count = %d", len(recorder.hits))
	}
	if strings.Join(recorder.events, ",") != "begin,handler,complete" {
		t.Fatalf("telemetry lifecycle = %v; begin must be durable before the legacy handler", recorder.events)
	}
	hit := recorder.hits[0]
	if hit.RouteTemplate != "/api/v1/plugins/kubernetes/clusters/:id/addons/logging/query-range" || hit.ClusterID == nil || *hit.ClusterID != 20 || hit.ResponseStatus != 200 {
		t.Fatalf("unexpected telemetry: %#v", hit)
	}
	serialized := hit.RouteTemplate + hit.Method
	for _, secret := range []string{"password", "Bearer", "token=", "must-not-enter"} {
		if strings.Contains(serialized, secret) {
			t.Fatalf("telemetry leaked %q: %#v", secret, hit)
		}
	}
}

func TestCanonicalPathsDoNotEmitLegacyTelemetry(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
	}{
		{name: "capability", method: http.MethodGet, path: "/api/v1/plugins/kubernetes/clusters/20/capabilities"},
		{name: "logging query", method: http.MethodPost, path: "/api/v1/plugins/kubernetes/clusters/20/logging-workbench/context-query"},
		{name: "logging tail cleanup", method: http.MethodDelete, path: "/api/v1/plugins/kubernetes/clusters/20/logging-workbench/tail/sessions/session-1"},
		{name: "traffic topology", method: http.MethodGet, path: "/api/v1/plugins/kubernetes/clusters/20/network/traffic-governance/topology"},
		{name: "non-legacy prefix collision", method: http.MethodGet, path: "/api/v1/plugins/kubernetes/clusters/20/addons-v2/status"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := &memoryLegacyHitRecorder{}
			router := gin.New()
			router.Use(legacyAddonDeprecationMiddlewareWithRecorder(recorder, time.Now))
			router.Any("/api/v1/plugins/kubernetes/clusters/:id/capabilities", func(c *gin.Context) { c.Status(http.StatusOK) })
			router.Any("/api/v1/plugins/kubernetes/clusters/:id/logging-workbench/context-query", func(c *gin.Context) { c.Status(http.StatusOK) })
			router.Any("/api/v1/plugins/kubernetes/clusters/:id/logging-workbench/tail/sessions/:sessionId", func(c *gin.Context) { c.Status(http.StatusOK) })
			router.Any("/api/v1/plugins/kubernetes/clusters/:id/network/traffic-governance/topology", func(c *gin.Context) { c.Status(http.StatusOK) })
			router.Any("/api/v1/plugins/kubernetes/clusters/:id/addons-v2/status", func(c *gin.Context) { c.Status(http.StatusOK) })
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(test.method, test.path, nil))
			if response.Header().Get("Deprecation") != "" || response.Header().Get("Sunset") != "" || response.Header().Get("Link") != "" || len(recorder.hits) != 0 {
				t.Fatalf("canonical request was incorrectly deprecated: headers=%#v hits=%#v", response.Header(), recorder.hits)
			}
		})
	}
}

func TestLegacyAddonNotFoundFallbackRecordsUnknownPathAndMethod(t *testing.T) {
	gin.SetMode(gin.TestMode)
	observedAt := time.Date(2026, 9, 5, 9, 10, 11, 0, time.UTC)

	for _, test := range []struct {
		name   string
		method string
		path   string
	}{
		{name: "unknown path", method: http.MethodGet, path: "/api/v1/plugins/kubernetes/clusters/20/addons/removed/status?token=secret"},
		{name: "unknown method", method: http.MethodPatch, path: "/api/v1/plugins/kubernetes/clusters/20/addons/logging/status"},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := &memoryLegacyHitRecorder{}
			router := gin.New()
			router.Use(legacyAddonNotFoundTelemetryMiddlewareWithRecorder(recorder, func() time.Time { return observedAt }))
			// The GET registration makes PATCH a method miss while preserving the
			// production default where Gin reports it as a 404.
			router.GET("/api/v1/plugins/kubernetes/clusters/:id/addons/logging/status", func(c *gin.Context) {
				c.Status(http.StatusOK)
			})
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(test.method, test.path, nil))

			if response.Code != http.StatusNotFound || response.Header().Get("Deprecation") != "true" ||
				!strings.Contains(response.Header().Get("Link"), "/clusters/20/capabilities") {
				t.Fatalf("response=%d headers=%#v", response.Code, response.Header())
			}
			if len(recorder.hits) != 1 {
				t.Fatalf("unmatched legacy telemetry count=%d", len(recorder.hits))
			}
			hit := recorder.hits[0]
			if hit.RouteTemplate != "UNMATCHED_LEGACY_ADDON_ROUTE" || hit.ClusterID == nil || *hit.ClusterID != 20 ||
				hit.Method != test.method || hit.ResponseStatus != http.StatusNotFound {
				t.Fatalf("unexpected unmatched telemetry: %#v", hit)
			}
			if strings.Contains(hit.RouteTemplate, "removed") || strings.Contains(hit.RouteTemplate, "token") {
				t.Fatalf("unmatched telemetry retained raw path/query: %#v", hit)
			}
		})
	}
}

func TestLegacyAddonNotFoundFallbackDoesNotDoubleCountRegisteredRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := &memoryLegacyHitRecorder{}
	router := gin.New()
	router.Use(legacyAddonNotFoundTelemetryMiddlewareWithRecorder(recorder, time.Now))
	legacy := router.Group("/api/v1/plugins/kubernetes")
	legacy.Use(legacyAddonDeprecationMiddlewareWithRecorder(recorder, time.Now))
	legacy.GET("/clusters/:id/addons/logging/status", func(c *gin.Context) { c.Status(http.StatusOK) })

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(
		http.MethodGet, "/api/v1/plugins/kubernetes/clusters/20/addons/logging/status", nil,
	))
	if response.Code != http.StatusOK || len(recorder.hits) != 1 {
		t.Fatalf("registered route response=%d hits=%#v", response.Code, recorder.hits)
	}
	if recorder.hits[0].RouteTemplate != "/api/v1/plugins/kubernetes/clusters/:id/addons/logging/status" {
		t.Fatalf("registered route lost its controlled template: %#v", recorder.hits[0])
	}
}

func TestLegacyClusterIDFromPathIsStrict(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		path string
		want uint64
	}{
		{path: "/api/v1/plugins/kubernetes/clusters/20/addons/x", want: 20},
		{path: "/api/v1/plugins/kubernetes/clusters/0/addons/x"},
		{path: "/api/v1/plugins/kubernetes/clusters/not-a-number/addons/x"},
		{path: "/api/v1/plugins/kubernetes/clusters/20/addons-v2/x"},
	} {
		clusterID, text := legacyClusterIDFromPath(test.path)
		if test.want == 0 {
			if clusterID != nil || text != "" {
				t.Fatalf("path=%q unexpectedly resolved cluster=%v text=%q", test.path, clusterID, text)
			}
			continue
		}
		if clusterID == nil || *clusterID != test.want || text != "20" {
			t.Fatalf("path=%q cluster=%v text=%q", test.path, clusterID, text)
		}
	}
}

func TestGormLegacyHitRecorderPersistsHealthWatermarksWithHit(t *testing.T) {
	recorder, mock := newGormLegacyHitRecorderTest(t)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO k8s_addon_legacy_telemetry_recorder_state")).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT singleton_key\nFROM k8s_addon_legacy_telemetry_recorder_state")).
		WithArgs(legacyTelemetryRecorderKey).
		WillReturnRows(sqlmock.NewRows([]string{"singleton_key"}).AddRow(legacyTelemetryRecorderKey))
	mock.ExpectExec("(?s)" + regexp.QuoteMeta("INSERT INTO k8s_addon_legacy_endpoint_hits") +
		".*" + regexp.QuoteMeta("first_seen_at = LEAST(first_seen_at, VALUES(first_seen_at))") +
		".*" + regexp.QuoteMeta("last_seen_at = GREATEST(last_seen_at, VALUES(last_seen_at))")).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta("UPDATE k8s_addon_legacy_telemetry_recorder_state")).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	now := time.Date(2026, 9, 5, 8, 0, 0, 0, time.UTC)
	attempt, err := recorder.Begin(context.Background(), now)
	if err != nil {
		t.Fatalf("begin legacy hit: %v", err)
	}
	err = attempt.Complete(context.Background(), model.LegacyEndpointHit{
		ObservedDate: now, RouteTemplate: "/kubernetes/addons/logging", Method: "SPA_REDIRECT",
		ResponseStatus: http.StatusTemporaryRedirect, FirstSeenAt: now, LastSeenAt: now,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
	})
	if err != nil {
		t.Fatalf("record legacy hit: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGormLegacyHitRecorderDurablyMarksFailedAttemptUnhealthy(t *testing.T) {
	recorder, mock := newGormLegacyHitRecorderTest(t)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO k8s_addon_legacy_telemetry_recorder_state")).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT singleton_key\nFROM k8s_addon_legacy_telemetry_recorder_state")).
		WithArgs(legacyTelemetryRecorderKey).
		WillReturnRows(sqlmock.NewRows([]string{"singleton_key"}).AddRow(legacyTelemetryRecorderKey))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO k8s_addon_legacy_endpoint_hits")).
		WillReturnError(errors.New("telemetry table unavailable"))
	mock.ExpectRollback()
	mock.ExpectExec(regexp.QuoteMeta("UPDATE k8s_addon_legacy_telemetry_recorder_state")).
		WillReturnResult(sqlmock.NewResult(0, 1))

	now := time.Date(2026, 9, 5, 8, 0, 0, 0, time.UTC)
	attempt, err := recorder.Begin(context.Background(), now)
	if err != nil {
		t.Fatalf("begin legacy hit: %v", err)
	}
	err = attempt.Complete(context.Background(), model.LegacyEndpointHit{
		ObservedDate: now, RouteTemplate: "/kubernetes/addons/logging", Method: "SPA_REDIRECT",
		ResponseStatus: http.StatusTemporaryRedirect, FirstSeenAt: now, LastSeenAt: now,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
	})
	if err == nil || !strings.Contains(err.Error(), "record legacy endpoint hit") {
		t.Fatalf("recording failure was not returned: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGormLegacyHitRecorderDurablyMarksBeginFailureUnhealthy(t *testing.T) {
	recorder, mock := newGormLegacyHitRecorderTest(t)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO k8s_addon_legacy_telemetry_recorder_state")).
		WillReturnError(errors.New("temporary recorder write failure"))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO k8s_addon_legacy_telemetry_recorder_state")).
		WillReturnResult(sqlmock.NewResult(1, 1))

	if attempt, err := recorder.Begin(context.Background(), time.Date(2026, 9, 5, 8, 0, 0, 0, time.UTC)); err == nil || attempt != nil {
		t.Fatalf("begin failure was not returned: attempt=%#v err=%v", attempt, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGormLegacyHitRecorderCarriesTotalDatabaseFailureIntoNextSuccessfulRequest(t *testing.T) {
	recorder, mock := newGormLegacyHitRecorderTest(t)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO k8s_addon_legacy_telemetry_recorder_state")).
		WillReturnError(errors.New("database offline"))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO k8s_addon_legacy_telemetry_recorder_state")).
		WillReturnError(errors.New("database still offline"))
	now := time.Date(2026, 9, 5, 8, 0, 0, 0, time.UTC)
	if attempt, err := recorder.Begin(context.Background(), now); err == nil || attempt != nil {
		t.Fatalf("total database failure was not returned: attempt=%#v err=%v", attempt, err)
	}

	// The next request must persist the unresolved gap before it may advance its
	// own begin watermark. No capture path is allowed to heal this gap.
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO k8s_addon_legacy_telemetry_recorder_state")).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO k8s_addon_legacy_telemetry_recorder_state")).
		WillReturnResult(sqlmock.NewResult(1, 1))
	attempt, err := recorder.Begin(context.Background(), now.Add(time.Second))
	if err != nil || attempt == nil {
		t.Fatalf("recovered begin did not first persist pending gap: attempt=%#v err=%v", attempt, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyAddonTelemetryCompletionOutlivesCanceledRequest(t *testing.T) {
	recorder := &memoryLegacyHitRecorder{}
	observedAt := time.Date(2026, 9, 5, 8, 0, 0, 0, time.UTC)
	requestContext, cancelRequest := context.WithCancel(context.Background())
	router := gin.New()
	router.Use(legacyAddonDeprecationMiddlewareWithRecorder(recorder, func() time.Time { return observedAt }))
	router.GET("/api/v1/plugins/kubernetes/clusters/:id/addons", func(c *gin.Context) {
		cancelRequest()
		c.Status(http.StatusOK)
	})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/plugins/kubernetes/clusters/20/addons", nil).WithContext(requestContext)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if recorder.completionContextErr != nil || len(recorder.hits) != 1 {
		t.Fatalf("completion inherited request cancellation: err=%v hits=%#v", recorder.completionContextErr, recorder.hits)
	}
}

func newGormLegacyHitRecorderTest(t *testing.T) (*gormLegacyEndpointHitRecorder, sqlmock.Sqlmock) {
	t.Helper()
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	return &gormLegacyEndpointHitRecorder{db: db}, mock
}

type memoryLegacyHitRecorder struct {
	hits                 []model.LegacyEndpointHit
	events               []string
	completionContextErr error
}

func (recorder *memoryLegacyHitRecorder) Begin(_ context.Context, _ time.Time) (legacyEndpointHitAttempt, error) {
	recorder.events = append(recorder.events, "begin")
	return &memoryLegacyHitAttempt{recorder: recorder}, nil
}

type memoryLegacyHitAttempt struct{ recorder *memoryLegacyHitRecorder }

func (attempt *memoryLegacyHitAttempt) Complete(ctx context.Context, hit model.LegacyEndpointHit) error {
	attempt.recorder.events = append(attempt.recorder.events, "complete")
	attempt.recorder.completionContextErr = ctx.Err()
	attempt.recorder.hits = append(attempt.recorder.hits, hit)
	return nil
}
