package service

import (
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func TestObservationSuccessDelayHasTwentyPercentJitter(t *testing.T) {
	if got := observationSuccessDelay(0); got != 4*time.Minute {
		t.Fatalf("minimum delay = %s", got)
	}
	if got := observationSuccessDelay(0.5); got != 5*time.Minute {
		t.Fatalf("middle delay = %s", got)
	}
	if got := observationSuccessDelay(1); got != 6*time.Minute {
		t.Fatalf("maximum delay = %s", got)
	}
}

func TestObservationFailureBackoffIsBounded(t *testing.T) {
	want := []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 30 * time.Minute, 30 * time.Minute}
	for index, expected := range want {
		if got := observationFailureDelay(uint32(index + 1)); got != expected {
			t.Fatalf("failure %d delay=%s want=%s", index+1, got, expected)
		}
	}
}

func TestEffectiveObservationStateFailsClosedWhenExpired(t *testing.T) {
	now := time.Now().UTC()
	observed := now.Add(-time.Minute)
	expired := now.Add(-time.Second)
	observation := model.ComponentObservation{ObservedAt: &observed, ExpiresAt: &expired, HealthStatus: string(capability.HealthHealthy)}
	freshness, health := EffectiveObservationState(observation, now)
	if freshness != capability.FreshnessStale || health != capability.HealthUnknown {
		t.Fatalf("expired state = %s/%s", freshness, health)
	}

	future := now.Add(time.Minute)
	observation.ExpiresAt = &future
	freshness, health = EffectiveObservationState(observation, now)
	if freshness != capability.FreshnessFresh || health != capability.HealthHealthy {
		t.Fatalf("fresh state = %s/%s", freshness, health)
	}

	futureObserved := now.Add(time.Second)
	observation.ObservedAt = &futureObserved
	freshness, health = EffectiveObservationState(observation, now)
	if freshness != capability.FreshnessStale || health != capability.HealthUnknown {
		t.Fatalf("future observation state = %s/%s", freshness, health)
	}
}
