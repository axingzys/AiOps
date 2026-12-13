// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const maximumLegacyEntryHitRequestBytes int64 = 2048

var legacyEntryRouteTemplates = map[string]string{
	"addons.monitoring":            "/kubernetes/addons/monitoring",
	"addons.metrics-api":           "/kubernetes/addons/metrics-api",
	"addons.prometheus-datasource": "/kubernetes/addons/prometheus-datasource",
	"addons.grafana":               "/kubernetes/addons/grafana",
	"addons.logging":               "/kubernetes/addons/logging",
	"addons.traffic-gateway":       "/kubernetes/addons/traffic-gateway",
}

type legacyEntryHitRequest struct {
	RouteKey  string  `json:"routeKey"`
	ClusterID *uint64 `json:"clusterId,omitempty"`
}

// CapabilityLegacyEntryHandler records a supplemental SPA redirect signal with
// only a controlled route identifier and an optional, access-checked cluster
// identifier. This best-effort client signal is never an authoritative PR-13
// gate fact; the server-side /addons middleware is. The endpoint deliberately
// never accepts a raw URL, query string, referrer, actor identifier, or arbitrary
// metadata.
type CapabilityLegacyEntryHandler struct {
	recorder           legacyEndpointHitRecorder
	checkClusterAccess func(context.Context, uint, uint) error
	now                func() time.Time
}

func NewCapabilityLegacyEntryHandler(db *gorm.DB) *CapabilityLegacyEntryHandler {
	var recorder legacyEndpointHitRecorder
	if db != nil {
		recorder = &gormLegacyEndpointHitRecorder{db: db}
	}
	return &CapabilityLegacyEntryHandler{
		recorder: recorder,
		checkClusterAccess: func(ctx context.Context, clusterID, userID uint) error {
			return checkCapabilityV2ClusterReadAccess(ctx, db, clusterID, userID)
		},
		now: func() time.Time { return time.Now().UTC() },
	}
}

func newCapabilityLegacyEntryHandlerForTest(
	recorder legacyEndpointHitRecorder,
	checkClusterAccess func(context.Context, uint, uint) error,
	now func() time.Time,
) *CapabilityLegacyEntryHandler {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &CapabilityLegacyEntryHandler{recorder: recorder, checkClusterAccess: checkClusterAccess, now: now}
}

func (handler *CapabilityLegacyEntryHandler) Record(c *gin.Context) {
	setCapabilityV2ReadHeaders(c)
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	request, err := decodeLegacyEntryHitRequest(c)
	if err != nil {
		writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_LEGACY_ENTRY_HIT", "旧入口遥测请求无效", nil)
		return
	}
	routeTemplate, allowed := legacyEntryRouteTemplates[request.RouteKey]
	if !allowed {
		writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_LEGACY_ENTRY_KEY", "未知的旧入口标识", nil)
		return
	}
	if request.ClusterID != nil {
		if *request.ClusterID == 0 || uint64(uint(*request.ClusterID)) != *request.ClusterID {
			writeCapabilityV2Error(c, http.StatusBadRequest, "INVALID_CLUSTER_ID", "无效的集群ID", nil)
			return
		}
		if handler.checkClusterAccess == nil {
			writeCapabilityV2Error(c, http.StatusServiceUnavailable, "CLUSTER_ACCESS_UNAVAILABLE", "暂时无法验证集群读取权限", nil)
			return
		}
		if err := handler.checkClusterAccess(c.Request.Context(), uint(*request.ClusterID), userID); err != nil {
			writeCapabilityV2ClusterAccessError(c, err)
			return
		}
	}
	if handler.recorder == nil {
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "LEGACY_TELEMETRY_UNAVAILABLE", "旧入口遥测暂时不可用", nil)
		return
	}
	observedAt := handler.now().UTC()
	if err := recordLegacyEndpointHit(c.Request.Context(), handler.recorder, model.LegacyEndpointHit{
		ObservedDate:           observedAt,
		RouteTemplate:          routeTemplate,
		Method:                 "SPA_REDIRECT",
		ClusterID:              request.ClusterID,
		ResponseStatus:         http.StatusTemporaryRedirect,
		HitCount:               1,
		FirstSeenAt:            observedAt,
		LastSeenAt:             observedAt,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: observedAt, UpdatedAt: observedAt},
	}); err != nil {
		writeCapabilityV2Error(c, http.StatusServiceUnavailable, "LEGACY_TELEMETRY_UNAVAILABLE", "旧入口遥测暂时不可用", nil)
		return
	}
	c.Status(http.StatusNoContent)
}

func decodeLegacyEntryHitRequest(c *gin.Context) (legacyEntryHitRequest, error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maximumLegacyEntryHitRequestBytes)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var request legacyEntryHitRequest
	if err := decoder.Decode(&request); err != nil {
		return legacyEntryHitRequest{}, err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return legacyEntryHitRequest{}, errors.New("request must contain one JSON object")
	}
	return request, nil
}
