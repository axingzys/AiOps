package capability

import "testing"

func TestDefinitionsAreStableAndDefensive(t *testing.T) {
	got := Definitions()
	if len(got) != 2 || got[0].Key != "observability" || got[1].Key != "logging" {
		t.Fatalf("unexpected definitions: %#v", got)
	}
	got[0].Composition[0].Key = "changed"
	again, ok := DefinitionByKey("OBSERVABILITY")
	if !ok || again.Composition[0].Key != "metrics-api" {
		t.Fatalf("catalog definition must be immutable to callers: %#v", again)
	}
}

func TestAggregateHealthFailsClosedOnStaleEvidence(t *testing.T) {
	got := AggregateHealth(true, []HealthParticipant{{
		Required: true, Present: true, Freshness: FreshnessStale, Health: HealthHealthy,
	}})
	if got != HealthUnknown {
		t.Fatalf("stale healthy participant must aggregate Unknown, got %s", got)
	}
}

func TestAggregateHealthRequiredMissingIsDegraded(t *testing.T) {
	got := AggregateHealth(true, []HealthParticipant{{
		Required: true, Freshness: FreshnessFresh, Health: HealthUnknown,
	}})
	if got != HealthDegraded {
		t.Fatalf("missing required participant must aggregate Degraded, got %s", got)
	}
}

func TestAggregateHealthIgnoresAbsentOptional(t *testing.T) {
	got := AggregateHealth(true, []HealthParticipant{
		{Required: true, Present: true, Freshness: FreshnessFresh, Health: HealthHealthy},
		{Required: false, Present: false, Configured: false, Freshness: FreshnessUnknown, Health: HealthUnknown},
	})
	if got != HealthHealthy {
		t.Fatalf("absent optional participant must not degrade aggregate, got %s", got)
	}
}

func TestAggregateCompatibilityEntryPaths(t *testing.T) {
	if got := AggregateCompatibility(false, nil, []CompatibilityStatus{CompatibilityIncompatible, CompatibilityCompatible}); got != CompatibilityCompatible {
		t.Fatalf("one compatible entry path should win, got %s", got)
	}
	if got := AggregateCompatibility(false, nil, []CompatibilityStatus{CompatibilityIncompatible, CompatibilityUnknown}); got != CompatibilityUnknown {
		t.Fatalf("unknown entry path should win over all-incompatible result, got %s", got)
	}
	if got := AggregateCompatibility(true, []CompatibilityStatus{CompatibilityCompatible, CompatibilityIncompatible}, nil); got != CompatibilityIncompatible {
		t.Fatalf("configured incompatible participant must fail aggregate, got %s", got)
	}
}
