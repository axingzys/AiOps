package service

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

const (
	observationSuccessInterval = 5 * time.Minute
	observationFreshnessWindow = 10 * time.Minute
	observationClaimTTL        = 2 * time.Minute
	observationBatchSize       = 32
)

type ComponentObservationResult struct {
	PresenceStatus       string
	Health               capability.HealthStatus
	Version              *string
	CapabilitiesJSON     json.RawMessage
	EvidenceJSONRedacted json.RawMessage
	DetectorVersion      string
}

type ComponentDetector interface {
	Observe(ctx context.Context, clusterID uint64, componentKey string) (ComponentObservationResult, error)
}

type ObservationScheduler struct {
	db        *gorm.DB
	detectors map[string]ComponentDetector
	random    *rand.Rand
	randomMu  sync.Mutex
	now       func() time.Time
}

func NewObservationScheduler(db *gorm.DB, detectors map[string]ComponentDetector) *ObservationScheduler {
	copyOfDetectors := make(map[string]ComponentDetector, len(detectors))
	for key, detector := range detectors {
		copyOfDetectors[key] = detector
	}
	return &ObservationScheduler{
		db: db, detectors: copyOfDetectors,
		random: rand.New(rand.NewSource(time.Now().UnixNano())),
		now:    time.Now,
	}
}

// Run polls durable observation schedules. It never creates a lifecycle
// mutation; detectors must be read-only and are registered explicitly.
func (s *ObservationScheduler) Run(ctx context.Context, pollInterval time.Duration) error {
	if pollInterval <= 0 {
		return errors.New("observation poll interval must be positive")
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		if err := s.RunOnce(ctx); err != nil && (errors.Is(err, context.Canceled) || ctx.Err() != nil) {
			return ctx.Err()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (s *ObservationScheduler) RunOnce(ctx context.Context) error {
	if s.db == nil {
		return errors.New("observation scheduler database is nil")
	}
	now := s.now().UTC().Truncate(time.Millisecond)
	var candidates []model.ComponentObservation
	if err := s.db.WithContext(ctx).
		Where("next_probe_at <= ?", now).
		Order("next_probe_at ASC, id ASC").
		Limit(observationBatchSize).
		Find(&candidates).Error; err != nil {
		return err
	}
	for index := range candidates {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.observeOne(ctx, &candidates[index], now); err != nil {
			return err
		}
	}
	return nil
}

func (s *ObservationScheduler) observeOne(ctx context.Context, observation *model.ComponentObservation, now time.Time) error {
	claimUntil := now.Add(observationClaimTTL).Truncate(time.Millisecond)
	claim := s.db.WithContext(ctx).Model(&model.ComponentObservation{}).
		Where("id = ? AND detector_generation = ? AND next_probe_at <= ?", observation.ID, observation.DetectorGeneration, now).
		Update("next_probe_at", claimUntil)
	if claim.Error != nil || claim.RowsAffected == 0 {
		return claim.Error
	}
	detector, ok := s.detectors[observation.DetectorKey]
	if !ok || detector == nil {
		return s.recordObservationFailure(ctx, observation, claimUntil, now, "DETECTOR_NOT_REGISTERED")
	}
	result, err := detector.Observe(ctx, observation.ClusterID, observation.ComponentKey)
	if err != nil {
		return s.recordObservationFailure(ctx, observation, claimUntil, now, "OBSERVATION_FAILED")
	}
	if !json.Valid(defaultJSONObject(result.CapabilitiesJSON)) || !json.Valid(defaultJSONObject(result.EvidenceJSONRedacted)) {
		return s.recordObservationFailure(ctx, observation, claimUntil, now, "INVALID_OBSERVATION_EVIDENCE")
	}
	nextProbe := now.Add(s.successDelay()).Truncate(time.Millisecond)
	expiresAt := now.Add(observationFreshnessWindow).Truncate(time.Millisecond)
	updates := map[string]interface{}{
		"presence_status":        result.PresenceStatus,
		"health_status":          normalizedObservedHealth(result.Health),
		"version":                result.Version,
		"capabilities_json":      string(defaultJSONObject(result.CapabilitiesJSON)),
		"evidence_json_redacted": string(defaultJSONObject(result.EvidenceJSONRedacted)),
		"detector_version":       result.DetectorVersion,
		"observed_at":            now,
		"expires_at":             expiresAt,
		"consecutive_failures":   0,
		"next_probe_at":          nextProbe,
		"last_error_code":        nil,
		"last_error_message":     nil,
		"updated_at":             now,
	}
	return s.db.WithContext(ctx).Model(&model.ComponentObservation{}).
		Where("id = ? AND detector_generation = ? AND next_probe_at = ?", observation.ID, observation.DetectorGeneration, claimUntil).
		Updates(updates).Error
}

func (s *ObservationScheduler) recordObservationFailure(
	ctx context.Context,
	observation *model.ComponentObservation,
	claimUntil time.Time,
	now time.Time,
	code string,
) error {
	failures := observation.ConsecutiveFailures + 1
	updates := map[string]interface{}{
		"consecutive_failures": failures,
		"next_probe_at":        now.Add(observationFailureDelay(failures)).Truncate(time.Millisecond),
		"last_error_code":      code,
		"last_error_message":   "组件状态观测失败，已安排安全重试",
		"updated_at":           now,
	}
	if observation.ExpiresAt == nil || !observation.ExpiresAt.After(now) {
		updates["health_status"] = capability.HealthUnknown
	}
	return s.db.WithContext(ctx).Model(&model.ComponentObservation{}).
		Where("id = ? AND detector_generation = ? AND next_probe_at = ?", observation.ID, observation.DetectorGeneration, claimUntil).
		Updates(updates).Error
}

func (s *ObservationScheduler) successDelay() time.Duration {
	s.randomMu.Lock()
	unit := s.random.Float64()
	s.randomMu.Unlock()
	return observationSuccessDelay(unit)
}

func observationSuccessDelay(unit float64) time.Duration {
	if unit < 0 {
		unit = 0
	}
	if unit > 1 {
		unit = 1
	}
	factor := 0.8 + unit*0.4
	return time.Duration(float64(observationSuccessInterval) * factor)
}

func observationFailureDelay(failures uint32) time.Duration {
	switch failures {
	case 0, 1:
		return 5 * time.Minute
	case 2:
		return 10 * time.Minute
	case 3:
		return 20 * time.Minute
	default:
		return 30 * time.Minute
	}
}

func defaultJSONObject(value json.RawMessage) json.RawMessage {
	if len(value) == 0 {
		return json.RawMessage(`{}`)
	}
	return value
}

func normalizedObservedHealth(value capability.HealthStatus) capability.HealthStatus {
	switch value {
	case capability.HealthHealthy, capability.HealthProgressing, capability.HealthDegraded, capability.HealthSuspended:
		return value
	default:
		return capability.HealthUnknown
	}
}

func EffectiveObservationState(observation model.ComponentObservation, now time.Time) (capability.FreshnessStatus, capability.HealthStatus) {
	now = now.UTC()
	if observation.ObservedAt == nil || observation.ExpiresAt == nil || observation.ObservedAt.After(now) || !observation.ExpiresAt.After(now) {
		return capability.FreshnessStale, capability.HealthUnknown
	}
	return capability.FreshnessFresh, normalizedObservedHealth(capability.HealthStatus(observation.HealthStatus))
}
