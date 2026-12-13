package agentdb

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPostgreSQLSamplerSharesConcurrentReadsAndRespectsInterval(t *testing.T) {
	var sampler PostgreSQLPerformanceSampler
	var calls atomic.Int32
	ctx := context.Background()
	at := time.Now()
	started, release := make(chan struct{}), make(chan struct{})
	read := func() (postgresPerformanceStats, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return postgresPerformanceStats{at: at}, nil
	}

	var workers sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			stats, err := sampler.read(ctx, at, 10*time.Second, "node-a", read)
			if err != nil || !stats.at.Equal(at) {
				t.Errorf("shared read = %v, %v", stats.at, err)
			}
		})
	}
	<-started
	close(release)
	workers.Wait()
	_, _ = sampler.read(ctx, at.Add(12*time.Second), 30*time.Second, "node-a", read)
	if got := calls.Load(); got != 1 {
		t.Fatalf("read a fresh shared sample %d times", got)
	}
	_, _ = sampler.read(ctx, at.Add(12*time.Second), 10*time.Second, "node-a", read)
	_, _ = sampler.read(ctx, at.Add(12*time.Second), 30*time.Second, "node-b", read)
	if got := calls.Load(); got != 3 {
		t.Fatalf("stale readings and distinct nodes must be sampled independently, got %d reads", got)
	}
}

func TestPostgreSQLSamplerDoesNotCacheFailedReads(t *testing.T) {
	var sampler PostgreSQLPerformanceSampler
	ctx := context.Background()
	at := time.Now()
	if _, err := sampler.read(ctx, at, 10*time.Second, "node", func() (postgresPerformanceStats, error) {
		return postgresPerformanceStats{}, errors.New("query denied")
	}); err == nil {
		t.Fatal("expected query failure")
	}
	if _, err := sampler.read(ctx, at, 10*time.Second, "node", func() (postgresPerformanceStats, error) {
		return postgresPerformanceStats{at: at}, nil
	}); err != nil {
		t.Fatal(err)
	}
}
