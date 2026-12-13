package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/gorm"

	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func captureLoggingRecord(t *testing.T, db *gorm.DB) *k8smodel.LoggingQueryRecord {
	t.Helper()
	var record k8smodel.LoggingQueryRecord
	if err := db.Callback().Create().Before("gorm:create").Register("test:capture_logging_record", func(tx *gorm.DB) {
		if value, ok := tx.Statement.Dest.(*k8smodel.LoggingQueryRecord); ok {
			record = *value
		}
	}); err != nil {
		t.Fatal(err)
	}
	return &record
}

func expectLoggingRecordInsert(mock sqlmock.Sqlmock) {
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO `k8s_logging_query_records`").WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
}

func expectLoggingSavedConfig(mock sqlmock.Sqlmock, cfg loggingAddonConfig) {
	mock.ExpectQuery(regexp.QuoteMeta("SELECT DATABASE()")).WillReturnRows(sqlmock.NewRows([]string{"database"}).AddRow("opshub"))
	mock.ExpectQuery("SELECT SCHEMA_NAME").WillReturnRows(sqlmock.NewRows([]string{"schema_name"}).AddRow("opshub"))
	mock.ExpectQuery("SELECT count.*information_schema.tables").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectQuery("SELECT .*k8s_cluster_addons").WillReturnRows(sqlmock.NewRows([]string{"config_json"}).AddRow(mustJSON(cfg)))
}

func TestLoggingSavedRangeAndUnicodeNamePersistWithoutLosingFilters(t *testing.T) {
	for _, relativeRange := range []string{"", "5m", "15m", "1h", "6h", "custom"} {
		t.Run(relativeRange, func(t *testing.T) {
			db, mock, closeDB := newLoggingHistoryMockDatabase(t)
			defer closeDB()
			original := loggingContextQueryRequest{Scope: "namespace", Namespace: "apps", Start: "2026-10-13T10:00:00.000500Z", End: "2026-10-13T10:15:00.000500Z", Cursor: "old-page", Filters: []loggingFieldFilter{{Source: "json", Field: "status", Operator: "eq", Value: "500"}}}
			mock.ExpectQuery("SELECT .*k8s_logging_query_records.*operator_id.*query_id.*raw_log_ql.*namespace IN").
				WithArgs(20, 77, "query-original", false, "apps", 1).
				WillReturnRows(sqlmock.NewRows([]string{"query_id", "request_json", "query_hash"}).AddRow("query-original", mustJSON(original), "query-hash"))
			expectLoggingSavedConfig(mock, defaultLoggingConfig())
			expectLoggingRecordInsert(mock)
			persisted := captureLoggingRecord(t, db)
			name := strings.Repeat("界😀", 20)
			body := mustJSON(loggingSavedQueryRequest{Name: "  " + name + "  ", QueryID: "query-original", RelativeRange: relativeRange})
			c, w := loggingScopedRequest("POST", "/", body, &loggingAccessScope{Namespaces: []string{"apps"}})
			(&AddonHandler{db: db}).SaveLoggingQuery(c)
			if w.Code != http.StatusOK {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			var payload loggingSavedQueryRecordPayload
			if err := json.Unmarshal([]byte(persisted.RequestJSON), &payload); err != nil {
				t.Fatal(err)
			}
			wantRange := relativeRange
			if wantRange == "" {
				wantRange = "15m"
			}
			if payload.Name != name || payload.RelativeRange != wantRange || payload.Context.Cursor != "" || len(payload.Context.Filters) != 1 || !parseLoggingTimePtr(payload.Context.Start).Equal(*parseLoggingTimePtr(original.Start)) || !parseLoggingTimePtr(payload.Context.End).Equal(*parseLoggingTimePtr(original.End)) {
				t.Fatalf("saved state lost: %+v", payload)
			}
			item := loggingSavedQueryFromRecord(*persisted)
			if item.RelativeRange != wantRange || item.Name != name {
				t.Fatalf("read state lost: %+v", item)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
	legacy := loggingSavedQueryFromRecord(k8smodel.LoggingQueryRecord{RequestJSON: `{"name":"legacy","context":{"scope":"namespace","namespace":"apps"}}`})
	if legacy.RelativeRange != "15m" {
		t.Fatalf("legacy range = %q", legacy.RelativeRange)
	}
}

func TestLoggingSavedQueryRejectsInvalidNameAndRangeBeforePersistence(t *testing.T) {
	for _, body := range []string{
		mustJSON(loggingSavedQueryRequest{Name: strings.Repeat("😀", 41), QueryID: "old"}),
		mustJSON(loggingSavedQueryRequest{Name: "  ", QueryID: "old"}),
		mustJSON(loggingSavedQueryRequest{Name: "range", RelativeRange: "24h", QueryID: "old"}),
	} {
		c, w := loggingScopedRequest("POST", "/", body, &loggingAccessScope{Namespaces: []string{"apps"}})
		(&AddonHandler{}).SaveLoggingQuery(c)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
	}
	for _, bounds := range [][2]string{{"", ""}, {"now-1h", "now"}, {"2026-10-13T10:00:00Z", "2026-10-13T09:00:00Z"}} {
		db, mock, closeDB := newLoggingHistoryMockDatabase(t)
		original := loggingContextQueryRequest{Scope: "namespace", Namespace: "apps", Start: bounds[0], End: bounds[1]}
		mock.ExpectQuery("SELECT .*k8s_logging_query_records").WillReturnRows(sqlmock.NewRows([]string{"request_json"}).AddRow(mustJSON(original)))
		c, w := loggingScopedRequest("POST", "/", `{"name":"custom","relativeRange":"custom","queryId":"old"}`, &loggingAccessScope{Namespaces: []string{"apps"}})
		(&AddonHandler{db: db}).SaveLoggingQuery(c)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
		closeDB()
	}
}

func TestLoggingSavedQueryEnforcesCurrentReplayLimits(t *testing.T) {
	for _, tc := range []struct {
		name, relativeRange, end, direction, errorCode string
		limit                                          int
	}{
		{"relative range", "6h", "2026-10-13T10:15:00Z", "backward", errorCodeLoggingRangeTooLarge, 500},
		{"custom range", "custom", "2026-10-13T10:15:00.000000001Z", "backward", errorCodeLoggingRangeTooLarge, 500},
		{"line count", "5m", "2026-10-13T10:15:00Z", "backward", errorCodeLoggingLimitTooLarge, 501},
		{"direction", "5m", "2026-10-13T10:15:00Z", "invalid", errorCodeLoggingInvalid, 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, closeDB := newLoggingHistoryMockDatabase(t)
			defer closeDB()
			original := loggingContextQueryRequest{Scope: "namespace", Namespace: "apps", Start: "2026-10-13T10:00:00Z", End: tc.end, Limit: tc.limit, Direction: tc.direction}
			mock.ExpectQuery("SELECT .*k8s_logging_query_records").WillReturnRows(sqlmock.NewRows([]string{"request_json"}).AddRow(mustJSON(original)))
			cfg := defaultLoggingConfig()
			cfg.QueryLimits.MaxRangeSeconds, cfg.QueryLimits.MaxLines = 900, 500
			expectLoggingSavedConfig(mock, cfg)
			body := mustJSON(loggingSavedQueryRequest{Name: "range", QueryID: "old", RelativeRange: tc.relativeRange})
			c, w := loggingScopedRequest("POST", "/", body, &loggingAccessScope{Namespaces: []string{"apps"}})
			(&AddonHandler{db: db}).SaveLoggingQuery(c)
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), tc.errorCode) {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestLoggingQueryWindowHonorsNanosecondRangeLimit(t *testing.T) {
	start := time.Date(2026, 10, 13, 10, 0, 0, 500000, time.UTC)
	for _, extra := range []time.Duration{0, time.Nanosecond} {
		c, w := loggingScopedRequest("POST", "/", "", nil)
		_, _, _, _, valid := validateLoggingQueryWindow(c, loggingQueryLimits{MaxRangeSeconds: 900}, start.Format(time.RFC3339Nano), start.Add(15*time.Minute+extra).Format(time.RFC3339Nano), 500, "forward")
		if valid != (extra == 0) {
			t.Fatalf("extra %s accepted=%v: %s", extra, valid, w.Body.String())
		}
	}
}

func TestLoggingOwnedSharesRestrictOwnerScopeExpiryAndExcludeRequestContents(t *testing.T) {
	db, mock, closeDB := newLoggingHistoryMockDatabase(t)
	defer closeDB()
	expires := time.Now().Add(time.Hour).UTC()
	mock.ExpectQuery("SELECT .*k8s_logging_query_records.*cluster_id.*operator_id.*shared.*share_id IS NOT NULL.*share_expire >.*raw_log_ql.*namespace IN.*ORDER BY share_expire DESC").
		WithArgs(20, 77, true, sqlmock.AnyArg(), false, "apps", 101).
		WillReturnRows(sqlmock.NewRows([]string{"query_id", "share_id", "share_expire", "scope", "namespace", "request_json", "created_at"}).AddRow("query-1", "shared-query", expires, "namespace", "apps", `{"keyword":"private-query-text"}`, time.Now()))
	c, w := loggingScopedRequest("GET", "/", "", &loggingAccessScope{Namespaces: []string{"apps"}})
	(&AddonHandler{db: db}).ListLoggingShares(c)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"shareId":"shared-query"`) || !strings.Contains(w.Body.String(), `"truncated":false`) || strings.Contains(w.Body.String(), "private-query-text") {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestLoggingShareRevocationIsOwnerScopedAtomicAndRecipientStopsResolving(t *testing.T) {
	for _, affected := range []int64{0, 1} {
		t.Run(fmt.Sprintf("affected-%d", affected), func(t *testing.T) {
			db, mock, closeDB := newLoggingHistoryMockDatabase(t)
			defer closeDB()
			mock.ExpectBegin()
			mock.ExpectExec("UPDATE `k8s_logging_query_records` SET .*share_expire.*share_id.*shared.*WHERE .*cluster_id.*operator_id.*share_id.*shared.*share_expire >.*raw_log_ql.*namespace IN").
				WithArgs(nil, nil, false, sqlmock.AnyArg(), 20, 77, "shared-query", true, sqlmock.AnyArg(), false, "apps").
				WillReturnResult(sqlmock.NewResult(0, affected))
			mock.ExpectCommit()
			h := &AddonHandler{db: db}
			c, w := loggingScopedRequest("DELETE", "/", "", &loggingAccessScope{Namespaces: []string{"apps"}})
			h.RevokeLoggingShare(c)
			wantStatus := http.StatusOK
			if affected == 0 {
				wantStatus = http.StatusNotFound
			}
			if w.Code != wantStatus {
				t.Fatalf("revoke %d: %s", w.Code, w.Body.String())
			}
			mock.ExpectQuery("SELECT .*k8s_logging_query_records.*share_id.*shared.*raw_log_ql.*namespace IN").
				WithArgs(20, "shared-query", true, false, "apps", 1).
				WillReturnRows(sqlmock.NewRows([]string{"query_id"}))
			c, w = loggingScopedRequest("GET", "/", "", &loggingAccessScope{Namespaces: []string{"apps"}})
			c.Set("user_id", uint(88))
			h.GetLoggingShare(c)
			if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), errorCodeLoggingShareNotFound) {
				t.Fatalf("revoked link still resolved: %d %s", w.Code, w.Body.String())
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestLoggingShareExpiredHasDistinctFailureAndNoQueryData(t *testing.T) {
	db, mock, closeDB := newLoggingHistoryMockDatabase(t)
	defer closeDB()
	mock.ExpectQuery("SELECT .*k8s_logging_query_records.*shared.*raw_log_ql.*namespace IN").WillReturnRows(sqlmock.NewRows([]string{"query_id", "share_expire", "request_json"}).AddRow("old", time.Now().Add(-time.Second), `{"keyword":"secret"}`))
	c, w := loggingScopedRequest("GET", "/", "", &loggingAccessScope{Namespaces: []string{"apps"}})
	(&AddonHandler{db: db}).GetLoggingShare(c)
	if w.Code != http.StatusGone || !strings.Contains(w.Body.String(), errorCodeLoggingShareExpired) || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestLoggingContextHistoryPersistsActualWindowsAndClampedCounts(t *testing.T) {
	for _, maxRangeSeconds := range []int{600, 1} {
		t.Run(fmt.Sprint(maxRangeSeconds), func(t *testing.T) {
			center := time.Date(2026, 10, 13, 8, 0, 0, 500000, time.UTC)
			var requests []url.Values
			h, cfg := loggingExplorerTestBackend(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/namespaces/apps/pods" {
					fmt.Fprint(w, `{"kind":"PodList","apiVersion":"v1","items":[]}`)
					return
				}
				requests = append(requests, r.URL.Query())
				fmt.Fprint(w, `{"status":"success","data":{"resultType":"streams","result":[]}}`)
			})
			cfg.Bound = true
			cfg.LabelCompatibility = map[string]bool{"namespace": true}
			cfg.QueryLimits.MaxRangeSeconds = maxRangeSeconds
			db, mock, closeDB := newLoggingHistoryMockDatabase(t)
			defer closeDB()
			h.db = db
			mock.ExpectQuery(regexp.QuoteMeta("SELECT DATABASE()")).WillReturnRows(sqlmock.NewRows([]string{"database"}).AddRow("opshub"))
			mock.ExpectQuery("SELECT SCHEMA_NAME").WillReturnRows(sqlmock.NewRows([]string{"schema_name"}).AddRow("opshub"))
			mock.ExpectQuery("SELECT count.*information_schema.tables").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
			mock.ExpectQuery("SELECT .*k8s_cluster_addons").WillReturnRows(sqlmock.NewRows([]string{"config_json"}).AddRow(mustJSON(cfg)))
			expectLoggingRecordInsert(mock)
			persisted := captureLoggingRecord(t, db)
			actor := h.capabilityObserver.(loggingTestObserver).executor.Kubernetes
			req := loggingContextAroundRequest{loggingContextQueryRequest: loggingContextQueryRequest{Scope: "namespace", Namespace: "apps", Start: "2026-10-13T01:00:00Z", End: "2026-10-13T02:00:00Z", Limit: 500, Direction: "backward", Keyword: "old-filter", Filters: []loggingFieldFilter{{Source: "json", Field: "status", Operator: "eq", Value: "500"}}, Cursor: "old-cursor"}, Timestamp: center.Format(time.RFC3339Nano), Before: 999, After: 2}
			c, w := loggingScopedRequest("POST", "/", mustJSON(req), &loggingAccessScope{Namespaces: []string{"apps"}, actor: actor})
			h.QueryLoggingContextAround(c)
			if w.Code != http.StatusOK {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			if len(requests) != 2 {
				t.Fatalf("upstream calls: %d", len(requests))
			}
			window := time.Duration(maxRangeSeconds) * time.Second / 2
			windowStart, windowEnd := center.Add(-window), center.Add(window)
			if requests[0].Get("start") != fmt.Sprint(windowStart.UnixNano()) || requests[0].Get("end") != fmt.Sprint(center.UnixNano()) || requests[1].Get("start") != fmt.Sprint(center.UnixNano()) || requests[1].Get("end") != fmt.Sprint(windowEnd.UnixNano()) {
				t.Fatalf("wrong context window: %+v", requests)
			}
			var saved loggingContextAroundRequest
			if err := json.Unmarshal([]byte(persisted.RequestJSON), &saved); err != nil {
				t.Fatal(err)
			}
			if saved.Start != windowStart.Format(time.RFC3339Nano) || saved.End != windowEnd.Format(time.RFC3339Nano) || saved.Limit != 53 || saved.Direction != "forward" || saved.Before != 50 || saved.After != 2 || saved.Keyword != "" || len(saved.Filters) != 0 || saved.Cursor != "" {
				t.Fatalf("wrong restored context: %+v", saved)
			}
			if !persisted.StartAt.Equal(windowStart) || !persisted.EndAt.Equal(windowEnd) || persisted.Limit != saved.Limit {
				t.Fatalf("audit window does not match request: %+v", persisted)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
