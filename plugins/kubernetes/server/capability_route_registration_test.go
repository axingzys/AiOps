// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestIndependentWorkbenchRoutesRemainRegistered(t *testing.T) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	RegisterRoutes(engine.Group("/api/v1/plugins"), nil)

	registered := make(map[string]struct{})
	for _, route := range engine.Routes() {
		registered[route.Method+" "+route.Path] = struct{}{}
	}
	base := "/api/v1/plugins/kubernetes/clusters/:id"
	want := []string{
		http.MethodGet + " " + base + "/logging-workbench/status",
		http.MethodPost + " " + base + "/logging-workbench/context-query",
		http.MethodPost + " " + base + "/logging-workbench/share",
		http.MethodGet + " " + base + "/logging-workbench/shares/:shareId",
		http.MethodGet + " " + base + "/logging-workbench/history",
		http.MethodPost + " " + base + "/logging-workbench/tail/sessions",
		http.MethodGet + " " + base + "/logging-workbench/tail/sessions/:sessionId/stream",
		http.MethodDelete + " " + base + "/logging-workbench/tail/sessions/:sessionId",
		http.MethodPost + " " + base + "/network/traffic-governance/scans",
		http.MethodGet + " " + base + "/network/traffic-governance/scans/latest",
		http.MethodGet + " " + base + "/network/traffic-governance/scans/:scanId",
		http.MethodGet + " " + base + "/network/traffic-governance/overview",
		http.MethodGet + " " + base + "/network/traffic-governance/diagnostics",
		http.MethodGet + " " + base + "/network/traffic-governance/topology",
	}
	for _, route := range want {
		if _, ok := registered[route]; !ok {
			t.Errorf("workbench route is not registered: %s", route)
		}
	}
}
