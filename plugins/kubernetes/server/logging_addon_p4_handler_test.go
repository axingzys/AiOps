package server

import "testing"

func TestRecommendLoggingScaleMode(t *testing.T) {
	mode, reasons := recommendLoggingScaleMode(5, 1, "99.5", "filesystem", 5)
	if mode != loggingP4ModeMonolithic {
		t.Fatalf("expected monolithic, got %s", mode)
	}
	if len(reasons) == 0 {
		t.Fatalf("expected recommendation reasons")
	}

	mode, _ = recommendLoggingScaleMode(80, 4, "99.9", "s3", 30)
	if mode != loggingP4ModeSimpleScalable {
		t.Fatalf("expected simple scalable, got %s", mode)
	}

	mode, _ = recommendLoggingScaleMode(500, 40, "99.99", "s3", 120)
	if mode != loggingP4ModeMicroservices {
		t.Fatalf("expected microservices, got %s", mode)
	}
}

func TestLoggingTraceQueryCandidatesSanitizeLabels(t *testing.T) {
	candidates := loggingTraceQueryCandidates(loggingTraceLinkRequest{
		TraceID:   "abc123456789",
		Namespace: "default",
	}, []string{"trace_id", "bad-label", "traceID"})

	if len(candidates) != 3 {
		t.Fatalf("expected content + two safe labels, got %d", len(candidates))
	}
	for _, candidate := range candidates {
		if candidate.Query == `{bad-label="abc123456789"}` {
			t.Fatalf("unsafe label should not be used in query candidate")
		}
	}
}

func TestLoggingCostAnalysis(t *testing.T) {
	resp := loggingCostAnalysis(loggingCostAnalysisRequest{
		Retention:                "30d",
		DailyIngestGB:            10,
		CompressionRatio:         0.5,
		ReplicationFactor:        2,
		StorageUnitCostGBMonth:   0.2,
		IngestUnitCostGB:         0.03,
		QueryUnitCostPerThousand: 0.01,
		MonthlyQueries:           10000,
		EgressGB:                 20,
		EgressUnitCostGB:         0.05,
		Currency:                 "CNY",
	})
	if resp.EstimatedStorageGB != 300 {
		t.Fatalf("expected 300GiB estimated storage, got %.2f", resp.EstimatedStorageGB)
	}
	if resp.Breakdown.Total <= 0 {
		t.Fatalf("expected positive total cost")
	}
	if resp.Currency != "CNY" {
		t.Fatalf("unexpected currency %s", resp.Currency)
	}
}

func TestLoggingGovernancePolicies(t *testing.T) {
	policies := loggingGovernancePolicies()
	if len(policies) < 4 {
		t.Fatalf("expected at least four governance policies")
	}
	for _, policy := range policies {
		if policy.Key == "" || policy.Name == "" || len(policy.Actions) == 0 {
			t.Fatalf("policy should include key, name and actions: %+v", policy)
		}
	}
}
