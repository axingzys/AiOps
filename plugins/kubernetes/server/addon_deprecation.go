package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

type legacyEndpointHitRecorder interface {
	Begin(context.Context, time.Time) (legacyEndpointHitAttempt, error)
}

type legacyEndpointHitAttempt interface {
	Complete(context.Context, model.LegacyEndpointHit) error
}

type gormLegacyEndpointHitRecorder struct {
	db         *gorm.DB
	gapPending atomic.Bool
}

type gormLegacyEndpointHitAttempt struct {
	recorder    *gormLegacyEndpointHitRecorder
	attemptedAt time.Time
	completed   atomic.Bool
}

const (
	legacyTelemetryRecorderKey       = "endpoint-hits"
	legacyTelemetryPersistenceFailed = "LEGACY_TELEMETRY_PERSIST_FAILED"
	legacyTelemetryHandledContextKey = "opshub.legacy-addon-telemetry-handled"
)

func (recorder *gormLegacyEndpointHitRecorder) Begin(ctx context.Context, attemptedAt time.Time) (legacyEndpointHitAttempt, error) {
	if recorder == nil || recorder.db == nil {
		return nil, errors.New("legacy telemetry database is unavailable")
	}
	if attemptedAt.IsZero() {
		attemptedAt = time.Now().UTC()
	} else {
		attemptedAt = attemptedAt.UTC()
	}
	if recorder.gapPending.Load() {
		gapContext, gapCancel := legacyTelemetryDurableContext(ctx)
		gapErr := recorder.persistUnstartedFailure(gapContext, attemptedAt)
		gapCancel()
		if gapErr != nil {
			return nil, fmt.Errorf("persist pending legacy telemetry continuity gap: %w", gapErr)
		}
		recorder.gapPending.Store(false)
	}
	if err := recorder.beginAttempt(ctx, attemptedAt); err != nil {
		recorder.gapPending.Store(true)
		failureContext, cancel := legacyTelemetryDurableContext(ctx)
		defer cancel()
		healthErr := recorder.persistUnstartedFailure(failureContext, attemptedAt)
		if healthErr != nil {
			log.Printf("ERROR legacy addon telemetry begin and durable health update failed; PR-13 retirement evidence must be incomplete: begin=%v health=%v", err, healthErr)
			return nil, errors.Join(fmt.Errorf("begin legacy telemetry recording attempt: %w", err), fmt.Errorf("persist recorder begin failure: %w", healthErr))
		}
		recorder.gapPending.Store(false)
		log.Printf("ERROR legacy addon telemetry recorder begin failed and was durably marked unhealthy; PR-13 retirement evidence must be incomplete: %v", err)
		return nil, fmt.Errorf("begin legacy telemetry recording attempt: %w", err)
	}
	return &gormLegacyEndpointHitAttempt{recorder: recorder, attemptedAt: attemptedAt}, nil
}

func (attempt *gormLegacyEndpointHitAttempt) Complete(ctx context.Context, hit model.LegacyEndpointHit) error {
	if attempt == nil || attempt.recorder == nil || attempt.recorder.db == nil {
		return errors.New("legacy telemetry attempt is unavailable")
	}
	if !attempt.completed.CompareAndSwap(false, true) {
		return errors.New("legacy telemetry attempt is already complete")
	}
	completionContext, cancel := legacyTelemetryDurableContext(ctx)
	defer cancel()
	attemptedAt := attempt.attemptedAt
	err := attempt.recorder.db.WithContext(completionContext).Transaction(func(tx *gorm.DB) error {
		var singletonKey string
		stateResult := tx.Raw(`SELECT singleton_key
FROM k8s_addon_legacy_telemetry_recorder_state
WHERE singleton_key = ?
FOR UPDATE`, legacyTelemetryRecorderKey).Scan(&singletonKey)
		if stateResult.Error != nil {
			return stateResult.Error
		}
		if stateResult.RowsAffected != 1 || singletonKey != legacyTelemetryRecorderKey {
			return errors.New("legacy telemetry recorder state is missing")
		}
		if writeErr := tx.Exec(`INSERT INTO k8s_addon_legacy_endpoint_hits
(observed_date, route_template, method, cluster_id, response_status, hit_count, first_seen_at, last_seen_at, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, 1, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE hit_count = hit_count + 1,
  first_seen_at = LEAST(first_seen_at, VALUES(first_seen_at)),
  last_seen_at = GREATEST(last_seen_at, VALUES(last_seen_at)),
  updated_at = GREATEST(updated_at, VALUES(updated_at))`,
			hit.ObservedDate, hit.RouteTemplate, hit.Method, hit.ClusterID, hit.ResponseStatus,
			hit.FirstSeenAt, hit.LastSeenAt, hit.CreatedAt, hit.UpdatedAt,
		).Error; writeErr != nil {
			return writeErr
		}
		result := tx.Exec(`UPDATE k8s_addon_legacy_telemetry_recorder_state
SET success_watermark = success_watermark + 1,
	    healthy = IF(gap_open = 0, healthy, 0),
    in_flight = IF(in_flight > 0, in_flight - 1, 0),
    last_success_at = ?,
    last_healthcheck_at = ?,
    last_error_code = NULL,
    updated_at = ?
WHERE singleton_key = ?`, attemptedAt, attemptedAt, attemptedAt, legacyTelemetryRecorderKey)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("legacy telemetry recorder state is missing")
		}
		return nil
	})
	if err == nil {
		return nil
	}

	attempt.recorder.gapPending.Store(true)
	failureContext, failureCancel := legacyTelemetryDurableContext(ctx)
	defer failureCancel()
	healthErr := attempt.recorder.finishFailure(failureContext, attemptedAt)
	if healthErr != nil {
		log.Printf("ERROR legacy addon telemetry recording and durable health update failed; PR-13 retirement evidence must be incomplete: record=%v health=%v", err, healthErr)
		return errors.Join(fmt.Errorf("record legacy endpoint hit: %w", err), fmt.Errorf("persist recorder failure: %w", healthErr))
	}
	attempt.recorder.gapPending.Store(false)
	log.Printf("ERROR legacy addon telemetry recording failed and recorder was marked unhealthy; PR-13 retirement evidence must be incomplete: %v", err)
	return fmt.Errorf("record legacy endpoint hit: %w", err)
}

func recordLegacyEndpointHit(ctx context.Context, recorder legacyEndpointHitRecorder, hit model.LegacyEndpointHit) error {
	if recorder == nil {
		return errors.New("legacy telemetry recorder is unavailable")
	}
	attemptedAt := hit.LastSeenAt
	if attemptedAt.IsZero() {
		attemptedAt = hit.FirstSeenAt
	}
	attempt, err := recorder.Begin(ctx, attemptedAt)
	if err != nil {
		return err
	}
	completionContext, cancel := legacyTelemetryDurableContext(ctx)
	defer cancel()
	return attempt.Complete(completionContext, hit)
}

func legacyTelemetryDurableContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
}

func (recorder *gormLegacyEndpointHitRecorder) beginAttempt(ctx context.Context, attemptedAt time.Time) error {
	return recorder.db.WithContext(ctx).Exec(`INSERT INTO k8s_addon_legacy_telemetry_recorder_state
(singleton_key, attempt_watermark, success_watermark, failure_watermark, in_flight, healthy, last_attempt_at, last_healthcheck_at, created_at, updated_at)
VALUES (?, 1, 0, 0, 1, 0, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE
  attempt_watermark = attempt_watermark + 1,
  in_flight = in_flight + 1,
  last_attempt_at = VALUES(last_attempt_at),
  last_healthcheck_at = VALUES(last_healthcheck_at),
  updated_at = VALUES(updated_at)`,
		legacyTelemetryRecorderKey, attemptedAt, attemptedAt, attemptedAt, attemptedAt,
	).Error
}

func (recorder *gormLegacyEndpointHitRecorder) finishFailure(ctx context.Context, attemptedAt time.Time) error {
	result := recorder.db.WithContext(ctx).Exec(`UPDATE k8s_addon_legacy_telemetry_recorder_state
SET failure_watermark = failure_watermark + 1,
	    in_flight = IF(in_flight > 0, in_flight - 1, 0),
	    gap_generation = gap_generation + 1,
	    gap_open = 1,
	    continuity_seal_digest = NULL,
	    continuity_sealed_at = NULL,
	    healthy = 0,
    last_failure_at = ?,
    last_healthcheck_at = ?,
    last_error_code = ?,
    updated_at = ?
WHERE singleton_key = ?`, attemptedAt, attemptedAt, legacyTelemetryPersistenceFailed, attemptedAt, legacyTelemetryRecorderKey)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("legacy telemetry recorder state is missing")
	}
	return nil
}

func (recorder *gormLegacyEndpointHitRecorder) persistUnstartedFailure(ctx context.Context, attemptedAt time.Time) error {
	return recorder.db.WithContext(ctx).Exec(`INSERT INTO k8s_addon_legacy_telemetry_recorder_state
(singleton_key, attempt_watermark, success_watermark, failure_watermark, in_flight, healthy, last_attempt_at, last_failure_at, last_healthcheck_at, last_error_code, created_at, updated_at)
VALUES (?, 1, 0, 1, 0, 0, ?, ?, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE
  attempt_watermark = attempt_watermark + 1,
  failure_watermark = failure_watermark + 1,
	gap_generation = gap_generation + 1,
	gap_open = 1,
	continuity_seal_digest = NULL,
	continuity_sealed_at = NULL,
  healthy = 0,
  last_attempt_at = VALUES(last_attempt_at),
  last_failure_at = VALUES(last_failure_at),
  last_healthcheck_at = VALUES(last_healthcheck_at),
  last_error_code = VALUES(last_error_code),
  updated_at = VALUES(updated_at)`,
		legacyTelemetryRecorderKey, attemptedAt, attemptedAt, attemptedAt,
		legacyTelemetryPersistenceFailed, attemptedAt, attemptedAt,
	).Error
}

func legacyAddonDeprecationMiddleware(db *gorm.DB) gin.HandlerFunc {
	if db == nil {
		return legacyAddonDeprecationMiddlewareWithRecorder(nil, time.Now)
	}
	return legacyAddonDeprecationMiddlewareWithRecorder(&gormLegacyEndpointHitRecorder{db: db}, time.Now)
}

func legacyAddonDeprecationMiddlewareWithRecorder(recorder legacyEndpointHitRecorder, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !isLegacyAddonPath(c.Request.URL.Path) {
			c.Next()
			return
		}
		c.Set(legacyTelemetryHandledContextKey, true)
		c.Header("Deprecation", "true")
		c.Header("Link", "</api/v1/plugins/kubernetes/clusters/"+c.Param("id")+"/capabilities>; rel=\"successor-version\"")
		c.Header("Warning", `299 OpsHub "Legacy add-on API is deprecated; migrate to capability-v2"`)

		observedAt := time.Now().UTC()
		if now != nil {
			observedAt = now().UTC()
		}
		var attempt legacyEndpointHitAttempt
		if recorder != nil {
			var beginErr error
			attempt, beginErr = recorder.Begin(c.Request.Context(), observedAt)
			if beginErr != nil {
				// The handler remains compatible, but the durable recorder state or
				// externally signed continuity receipt must keep PR-13 blocked.
				c.Error(beginErr) //nolint:errcheck // surfaced to Gin's configured error observers
			}
		}
		c.Next()

		if attempt == nil {
			return
		}
		var clusterID *uint64
		if parsed, err := strconv.ParseUint(c.Param("id"), 10, 64); err == nil && parsed != 0 {
			clusterID = &parsed
		}
		routeTemplate := c.FullPath()
		if routeTemplate == "" {
			routeTemplate = "UNMATCHED_LEGACY_ADDON_ROUTE"
		}
		// Telemetry intentionally excludes raw URLs, query strings, request
		// bodies, headers, actor identifiers and response bodies.
		completionContext, cancel := legacyTelemetryDurableContext(c.Request.Context())
		defer cancel()
		if err := attempt.Complete(completionContext, model.LegacyEndpointHit{
			ObservedDate: observedAt, RouteTemplate: routeTemplate, Method: c.Request.Method,
			ClusterID: clusterID, ResponseStatus: uint16(c.Writer.Status()), HitCount: 1,
			FirstSeenAt: observedAt, LastSeenAt: observedAt,
			CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: observedAt, UpdatedAt: observedAt},
		}); err != nil {
			// The response may already have been committed. The recorder itself
			// durably marks the health gap (or emits an ERROR if the database is
			// unavailable), and the retirement gate requires that evidence.
			c.Error(err) //nolint:errcheck // surfaced to Gin's configured error observers
		}
	}
}

// LegacyAddonNotFoundTelemetryMiddleware is mounted on the Gin engine, not on
// the Kubernetes RouterGroup. Group middleware is not invoked for an unknown
// path or method, so without this narrow fallback an old /addons caller could
// receive 404/405 without entering the PR-13 retirement telemetry. Known
// routes mark the context and remain recorded by the normal middleware.
func LegacyAddonNotFoundTelemetryMiddleware(db *gorm.DB) gin.HandlerFunc {
	if db == nil {
		return legacyAddonNotFoundTelemetryMiddlewareWithRecorder(nil, time.Now)
	}
	return legacyAddonNotFoundTelemetryMiddlewareWithRecorder(&gormLegacyEndpointHitRecorder{db: db}, time.Now)
}

func legacyAddonNotFoundTelemetryMiddlewareWithRecorder(recorder legacyEndpointHitRecorder, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !isLegacyAddonPath(c.Request.URL.Path) {
			c.Next()
			return
		}

		// Gin resolves a registered route before entering the engine middleware,
		// so a non-empty FullPath belongs to the normal RouterGroup recorder.
		// The context marker is checked again after c.Next for defense in depth.
		if c.FullPath() != "" {
			c.Next()
			return
		}

		clusterID, clusterIDText := legacyClusterIDFromPath(c.Request.URL.Path)
		c.Header("Deprecation", "true")
		c.Header("Warning", `299 OpsHub "Legacy add-on API is deprecated; migrate to capability-v2"`)
		if clusterIDText != "" {
			c.Header("Link", "</api/v1/plugins/kubernetes/clusters/"+clusterIDText+"/capabilities>; rel=\"successor-version\"")
		}
		observedAt := time.Now().UTC()
		if now != nil {
			observedAt = now().UTC()
		}
		var attempt legacyEndpointHitAttempt
		if recorder != nil {
			var err error
			attempt, err = recorder.Begin(c.Request.Context(), observedAt)
			if err != nil {
				c.Error(err) //nolint:errcheck // retirement gate observes the durable health gap
			}
		}

		c.Next()
		if handled, _ := c.Get(legacyTelemetryHandledContextKey); handled == true || attempt == nil {
			return
		}
		completionContext, cancel := legacyTelemetryDurableContext(c.Request.Context())
		defer cancel()
		if err := attempt.Complete(completionContext, model.LegacyEndpointHit{
			ObservedDate: observedAt, RouteTemplate: "UNMATCHED_LEGACY_ADDON_ROUTE", Method: c.Request.Method,
			ClusterID: clusterID, ResponseStatus: uint16(c.Writer.Status()), HitCount: 1,
			FirstSeenAt: observedAt, LastSeenAt: observedAt,
			CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: observedAt, UpdatedAt: observedAt},
		}); err != nil {
			c.Error(err) //nolint:errcheck // recorder marks the continuity gap durably
		}
	}
}

func legacyClusterIDFromPath(path string) (*uint64, string) {
	segments := strings.Split(strings.Trim(strings.TrimSpace(path), "/"), "/")
	for index := 0; index+2 < len(segments); index++ {
		if strings.EqualFold(segments[index], "clusters") && strings.EqualFold(segments[index+2], "addons") {
			parsed, err := strconv.ParseUint(segments[index+1], 10, 64)
			if err == nil && parsed != 0 {
				return &parsed, strconv.FormatUint(parsed, 10)
			}
			return nil, ""
		}
	}
	return nil, ""
}

func isLegacyAddonPath(path string) bool {
	cleaned := strings.ToLower(strings.TrimSpace(path))
	segments := strings.Split(strings.Trim(cleaned, "/"), "/")
	for index := 0; index+2 < len(segments); index++ {
		if segments[index] == "clusters" && segments[index+1] != "" && segments[index+2] == "addons" {
			return true
		}
	}
	return false
}

var _ legacyEndpointHitRecorder = (*gormLegacyEndpointHitRecorder)(nil)
var _ legacyEndpointHitAttempt = (*gormLegacyEndpointHitAttempt)(nil)
