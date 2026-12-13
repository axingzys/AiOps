package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func dashboardTestDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: raw, SkipInitializeWithVersion: true}), &gorm.Config{
		SkipDefaultTransaction: true,
		Logger:                 logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	return db, mock
}

func TestBuildEmptySevenDayTrendAndGovernanceRanking(t *testing.T) {
	anchor := time.Date(2026, 12, 13, 12, 30, 0, 0, time.UTC)
	trend := buildEmptySevenDayTrend(anchor)
	if len(trend) != 7 {
		t.Fatalf("expected 7 trend days, got %d", len(trend))
	}
	if trend[0].FullDate != "2026-12-07" || trend[6].FullDate != "2026-12-13" || trend[6].Date != "12/13" {
		t.Fatalf("unexpected trend bounds: first=%+v last=%+v", trend[0], trend[6])
	}

	items := []DashboardGovernanceItem{
		{Key: "info-1", Severity: "info", sortPriority: 3, sortTime: anchor},
		{Key: "warn-older", Severity: "warning", sortPriority: 2, sortTime: anchor.Add(-2 * time.Hour)},
		{Key: "crit-1", Severity: "critical", sortPriority: 1, sortTime: anchor.Add(-3 * time.Hour)},
		{Key: "warn-newer", Severity: "warning", sortPriority: 2, sortTime: anchor.Add(-1 * time.Hour)},
	}
	ranked := rankAndCapGovernance(items, 3)
	if len(ranked) != 3 {
		t.Fatalf("expected 3 items after cap, got %d", len(ranked))
	}
	if ranked[0].Key != "crit-1" || ranked[1].Key != "warn-newer" || ranked[2].Key != "warn-older" {
		t.Fatalf("unexpected governance order: %+v", ranked)
	}

	fps := []DashboardFootprintItem{
		{Key: "older", sortTime: anchor.Add(-30 * time.Minute)},
		{Key: "newer", sortTime: anchor.Add(-5 * time.Minute)},
	}
	orderedFps := rankAndCapFootprints(fps, 5)
	if len(orderedFps) != 2 || orderedFps[0].Key != "newer" {
		t.Fatalf("unexpected footprint order: %+v", orderedFps)
	}

	cleaned := compactInspectionSummary("检查项 324    正常 322    异常 2    数据不足 0；共 0 次    告警中 0    已恢复 0    已关闭 0", 1, 1, 0)
	if cleaned != "检查项 324 · 正常 322 · 异常 2" {
		t.Fatalf("unexpected cleaned inspection summary: %q", cleaned)
	}

	deduped := deduplicateSSHFootprints([]assetbiz.TerminalSession{
		{ID: 405, HostID: 101, HostName: "珠海消防-10.42.188.95", HostIP: "10.42.188.95", CreatedAt: anchor},
		{ID: 404, HostID: 86, HostName: "192.168.173.198", HostIP: "192.168.173.198", CreatedAt: anchor.Add(-time.Minute)},
		{ID: 403, HostID: 101, HostName: "珠海消防-10.42.188.95", HostIP: "10.42.188.95", CreatedAt: anchor.Add(-5 * time.Minute)},
	}, 4)
	if len(deduped) != 2 || deduped[0].HostID != 101 || deduped[0].Subtitle != "10.42.188.95 · 近期连接 2 次" {
		t.Fatalf("unexpected deduplicated SSH footprints: %+v", deduped)
	}
}

func TestDashboardSummaryRejectsAnonymousAndScopesUnauthorizedDomains(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, mock := dashboardTestDB(t)
	mock.MatchExpectationsInOrder(false)

	handler := NewDashboardSummaryHandler(db, nil, func(string) bool { return true })
	fixedNow := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	handler.nowFunc = func() time.Time { return fixedNow }

	// 1. Anonymous request -> business code 401
	router := gin.New()
	router.GET("/api/v1/dashboard/summary", handler.GetSummary)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/summary", nil))
	var anonBody struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &anonBody); err != nil || anonBody.Code != http.StatusUnauthorized {
		t.Fatalf("expected business code 401 for anonymous caller, got %d (%s)", anonBody.Code, rec.Body.String())
	}

	// 2. Scoped user with zero menu grants: unauthorized domains must remain closed
	summary := handler.buildSummary(context.Background(), dashboardActor{
		UserID:            42,
		IsPlatformAdmin:   false,
		CanManageAllHosts: false,
		AllowedHostIDs:    []uint{},
	})
	if summary.Domains.Compute.Authorized ||
		summary.Domains.Kubernetes.Authorized ||
		summary.Domains.DataAndVirt.Authorized ||
		summary.Domains.NetworkAndCerts.Authorized ||
		summary.Domains.CloudAndBilling.Authorized ||
		summary.ActivityPulse.Authorized {
		t.Fatalf("expected all restricted domains to stay unauthorized, got %+v", summary.Domains)
	}
	if len(summary.ActivityPulse.Trend) != 7 {
		t.Fatalf("expected 7-day baseline trend skeleton, got %d", len(summary.ActivityPulse.Trend))
	}
}
