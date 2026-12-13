// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestRecordLoggingQueryFailsClosedWhenHistoryCannotBePersisted(t *testing.T) {
	t.Parallel()
	database, mock, closeDatabase := newLoggingHistoryMockDatabase(t)
	defer closeDatabase()

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO `k8s_logging_query_records`")).
		WillReturnError(errors.New("history store unavailable"))
	mock.ExpectRollback()

	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	context.Set("user_id", uint(77))
	handler := &AddonHandler{db: database}
	err := handler.recordLoggingQuery(context.Request.Context(), context, 20, loggingAuditPayload{
		QueryID: "query-recorded-0001",
		Action:  "context-query",
		Scope:   "namespace",
		Query:   `{namespace="apps"}`,
		Status:  "success",
	})
	if err == nil || !strings.Contains(err.Error(), "persist logging query history") {
		t.Fatalf("history storage error was swallowed: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestRecordLoggingQueryRejectsMissingDurableIdentity(t *testing.T) {
	t.Parallel()
	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	context.Set("user_id", uint(77))

	tests := []struct {
		name    string
		handler *AddonHandler
		payload loggingAuditPayload
	}{
		{name: "database", handler: &AddonHandler{}, payload: loggingAuditPayload{QueryID: "query-recorded-0001"}},
		{name: "query id", handler: &AddonHandler{db: &gorm.DB{}}, payload: loggingAuditPayload{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.handler.recordLoggingQuery(context.Request.Context(), context, 20, test.payload); err == nil {
				t.Fatal("incomplete history identity was accepted")
			}
		})
	}
}

func TestLoggingHistoryLimitRejectsInvalidFilterWithoutDatabaseFallback(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	for _, limit := range []string{"", "0", "201", "not-a-number", "  "} {
		limit := limit
		t.Run("limit="+limit, func(t *testing.T) {
			t.Parallel()
			handler := &AddonHandler{}
			engine := gin.New()
			engine.Use(func(context *gin.Context) {
				context.Set("user_id", uint(77))
				context.Next()
			})
			engine.GET("/clusters/:clusterId/logging-workbench/history", handler.ListLoggingHistory)
			response := httptest.NewRecorder()
			request := httptest.NewRequest(
				http.MethodGet,
				"/clusters/20/logging-workbench/history?limit="+url.QueryEscape(limit),
				nil,
			)
			engine.ServeHTTP(response, request)
			if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), `"errorCode":"INVALID_QUERY_FILTER"`) {
				t.Fatalf("response=%d %s", response.Code, response.Body.String())
			}
		})
	}
}

func TestLoggingHistoryPersistenceErrorUsesStableServiceUnavailableEnvelope(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)
	response := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(response)
	writeLoggingHistoryPersistError(context)
	if response.Code != http.StatusServiceUnavailable ||
		!strings.Contains(response.Body.String(), `"errorCode":"LOGGING_QUERY_HISTORY_PERSIST_FAILED"`) {
		t.Fatalf("response=%d %s", response.Code, response.Body.String())
	}
}

func newLoggingHistoryMockDatabase(t *testing.T) (*gorm.DB, sqlmock.Sqlmock, func()) {
	t.Helper()
	sqlDatabase, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatal(err)
	}
	database, err := gorm.Open(mysql.New(mysql.Config{
		Conn: sqlDatabase, SkipInitializeWithVersion: true,
	}), &gorm.Config{})
	if err != nil {
		_ = sqlDatabase.Close()
		t.Fatal(err)
	}
	return database, mock, func() { _ = sqlDatabase.Close() }
}
