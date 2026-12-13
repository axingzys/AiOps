// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestCapabilityLegacyEntryHandlerRecordsControlledPayload(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := &memoryLegacyHitRecorder{}
	observedAt := time.Date(2026, 9, 5, 8, 0, 0, 0, time.UTC)
	handler := newCapabilityLegacyEntryHandlerForTest(recorder, func(_ context.Context, clusterID, userID uint) error {
		if clusterID != 20 || userID != 7 {
			t.Fatalf("unexpected access scope cluster=%d user=%d", clusterID, userID)
		}
		return nil
	}, func() time.Time { return observedAt })
	router := gin.New()
	router.POST("/hits", func(c *gin.Context) {
		c.Set("user_id", uint(7))
		handler.Record(c)
	})

	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/hits", strings.NewReader(`{"routeKey":"addons.logging","clusterId":20}`))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d body=%s", response.Code, response.Body.String())
	}
	if len(recorder.hits) != 1 {
		t.Fatalf("hit count = %d", len(recorder.hits))
	}
	hit := recorder.hits[0]
	if hit.RouteTemplate != "/kubernetes/addons/logging" || hit.Method != "SPA_REDIRECT" || hit.ClusterID == nil || *hit.ClusterID != 20 {
		t.Fatalf("unexpected hit: %#v", hit)
	}
	if hit.ResponseStatus != http.StatusTemporaryRedirect || !hit.LastSeenAt.Equal(observedAt) {
		t.Fatalf("unexpected redirect evidence: %#v", hit)
	}
}

func TestCapabilityLegacyEntryHandlerAllowsAuthenticatedUnscopedHit(t *testing.T) {
	recorder := &memoryLegacyHitRecorder{}
	handler := newCapabilityLegacyEntryHandlerForTest(recorder, nil, time.Now)
	router := gin.New()
	router.POST("/hits", func(c *gin.Context) {
		c.Set("user_id", uint(7))
		handler.Record(c)
	})
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/hits", strings.NewReader(`{"routeKey":"addons.monitoring"}`)))
	if response.Code != http.StatusNoContent || len(recorder.hits) != 1 || recorder.hits[0].ClusterID != nil {
		t.Fatalf("unexpected response=%d hits=%#v", response.Code, recorder.hits)
	}
}

func TestCapabilityLegacyEntryHandlerRejectsUnknownOrUncontrolledInput(t *testing.T) {
	for name, body := range map[string]string{
		"unknown key":  `{"routeKey":"addons.secret"}`,
		"raw path":     `{"routeKey":"addons.logging","path":"/token?secret=yes"}`,
		"zero cluster": `{"routeKey":"addons.logging","clusterId":0}`,
	} {
		t.Run(name, func(t *testing.T) {
			recorder := &memoryLegacyHitRecorder{}
			handler := newCapabilityLegacyEntryHandlerForTest(recorder, func(context.Context, uint, uint) error { return nil }, time.Now)
			router := gin.New()
			router.POST("/hits", func(c *gin.Context) {
				c.Set("user_id", uint(7))
				handler.Record(c)
			})
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/hits", strings.NewReader(body)))
			if response.Code != http.StatusBadRequest || len(recorder.hits) != 0 {
				t.Fatalf("status=%d hits=%#v body=%s", response.Code, recorder.hits, response.Body.String())
			}
		})
	}
}

func TestCapabilityLegacyEntryHandlerChecksClusterAccess(t *testing.T) {
	recorder := &memoryLegacyHitRecorder{}
	handler := newCapabilityLegacyEntryHandlerForTest(recorder, func(context.Context, uint, uint) error {
		return errCapabilityV2ClusterReadDenied
	}, time.Now)
	router := gin.New()
	router.POST("/hits", func(c *gin.Context) {
		c.Set("user_id", uint(7))
		handler.Record(c)
	})
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/hits", strings.NewReader(`{"routeKey":"addons.logging","clusterId":20}`)))
	if response.Code != http.StatusForbidden || len(recorder.hits) != 0 {
		t.Fatalf("status=%d hits=%#v body=%s", response.Code, recorder.hits, response.Body.String())
	}

	failed := newCapabilityLegacyEntryHandlerForTest(recorder, func(context.Context, uint, uint) error {
		return errors.New("database unavailable")
	}, time.Now)
	_ = failed
}
