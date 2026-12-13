package database

import (
	"context"
	"net"
	"strconv"
	"strings"
	"time"
)

func (uc *UseCase) collectPostgreSQLPerformance(ctx context.Context, instance *DatabaseInstance, credential *ConnectionCredential, sample *InstancePerformanceSample, started time.Time, interval time.Duration) string {
	db, err := openPostgreSQLDB(instance, credential)
	if err != nil {
		return performanceSampleFailed
	}
	defer db.Close()
	endpoint := net.JoinHostPort(strings.ToLower(strings.TrimSpace(instance.Host)), strconv.Itoa(instance.Port))
	result, at := uc.postgresPerformance.Sample(ctx, db, endpoint, started, interval)
	sample.SampledAt = at
	return applyAgentPerformance(sample, result)
}

func derivePostgreSQLPerformanceRates(current, previous *InstancePerformanceSample, elapsed float64) {
	values := current.Values
	values.CommitsPS = performanceRate(previous, current, "xact_commit", elapsed)
	values.RollbacksPS = performanceRate(previous, current, "xact_rollback", elapsed)
	values.TransactionsPS = performanceNumber(*values.CommitsPS + *values.RollbacksPS)
	values.TempBytesPS = performanceRate(previous, current, "temp_bytes", elapsed)
	values.DeadlocksDelta = performanceCounterDelta(previous.Counters, current.Counters, "deadlocks")
	values.HitsPercent = performanceHitPercent(
		performanceCounterDelta(previous.Counters, current.Counters, "blks_hit"),
		performanceCounterDelta(previous.Counters, current.Counters, "blks_read"),
	)
}
