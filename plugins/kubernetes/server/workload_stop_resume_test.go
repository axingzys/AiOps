package server

import "testing"

func TestWorkloadStopAndResumeReplicasIdempotent(t *testing.T) {
	three := int32(3)
	ann, replicas := applyWorkloadStopReplicas(nil, &three)
	if replicas == nil || *replicas != 0 {
		t.Fatalf("expected first stop to scale to 0, got %v", replicas)
	}
	if ann[workloadOriginalReplicasAnnotation] != "3" {
		t.Fatalf("expected original replicas annotation 3, got %q", ann[workloadOriginalReplicasAnnotation])
	}

	// Stopping a second time must keep original replicas = 3 instead of overwriting with 0
	ann, replicas = applyWorkloadStopReplicas(ann, replicas)
	if replicas == nil || *replicas != 0 {
		t.Fatalf("expected second stop to stay at 0, got %v", replicas)
	}
	if ann[workloadOriginalReplicasAnnotation] != "3" {
		t.Fatalf("expected second stop to preserve annotation 3, got %q", ann[workloadOriginalReplicasAnnotation])
	}

	// Resuming restores 3 and removes annotation
	ann, replicas = applyWorkloadResumeReplicas(ann, replicas, false)
	if replicas == nil || *replicas != 3 {
		t.Fatalf("expected resume to restore 3 replicas, got %v", replicas)
	}
	if _, exists := ann[workloadOriginalReplicasAnnotation]; exists {
		t.Fatalf("expected original replicas annotation to be cleaned up")
	}
}

func TestWorkloadOriginallyZeroReplicasPreservesZeroOnResume(t *testing.T) {
	zero := int32(0)
	ann, replicas := applyWorkloadStopReplicas(nil, &zero)
	if ann[workloadOriginalReplicasAnnotation] != "0" || *replicas != 0 {
		t.Fatalf("unexpected stop state for zero-replica workload: ann=%v replicas=%d", ann, *replicas)
	}
	ann, replicas = applyWorkloadResumeReplicas(ann, replicas, false)
	if *replicas != 0 {
		t.Fatalf("expected originally-zero workload to stay 0 on resume, got %d", *replicas)
	}
	if _, exists := ann[workloadOriginalReplicasAnnotation]; exists {
		t.Fatalf("expected annotation cleanup after resume")
	}
}
