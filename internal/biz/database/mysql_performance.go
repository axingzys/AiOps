package database

import (
	"context"

	"github.com/ydcloud-dy/opshub/pkg/agentdb"
)

func collectMySQLPerformance(ctx context.Context, instance *DatabaseInstance, credential *ConnectionCredential, sample *InstancePerformanceSample) string {
	monitorTarget := *instance
	monitorTarget.DefaultDatabase = ""
	db, err := openMySQLDB(&monitorTarget, credential)
	if err != nil {
		return performanceSampleFailed
	}
	defer db.Close()
	return applyAgentPerformance(sample, agentdb.ReadMySQLPerformance(ctx, db))
}

func applyAgentPerformance(sample *InstancePerformanceSample, result agentdb.Performance) string {
	if result.Status == InstancePerformanceOK {
		sample.Summary = &InstancePerformanceSummary{
			Version: result.Version, Identity: result.Identity, ReadOnly: result.ReadOnly, LatencyMs: result.LatencyMs,
			MaxConnections: result.MaxConnections, SlowLogEnabled: result.SlowLogEnabled, LongQuerySeconds: result.LongQuerySeconds,
			ProbeIdentity: result.ProbeIdentity, ClusterIdentity: result.ClusterIdentity, Role: result.Role,
			Mode: result.Mode, PrimaryCount: result.PrimaryCount, MemoryUnlimited: result.MemoryUnlimited,
		}
		sample.Counters = result.Counters
	}
	return result.Status
}

func deriveMySQLPerformanceRates(current, previous *InstancePerformanceSample, elapsed float64) {
	values := current.Values
	questionsDelta := performanceCounterDelta(previous.Counters, current.Counters, "questions")
	values.QPS = performanceNumber(float64(*questionsDelta) / elapsed)
	rate := func(key string) *float64 {
		if delta := performanceCounterDelta(previous.Counters, current.Counters, key); delta != nil {
			return performanceNumber(float64(*delta) / elapsed)
		}
		return nil
	}
	values.ReceivedBytesPS = rate("bytes_received")
	values.SentBytesPS = rate("bytes_sent")
	values.SelectPS = rate("com_select")
	values.InsertPS = rate("com_insert")
	values.UpdatePS = rate("com_update")
	values.DeletePS = rate("com_delete")
	values.SlowQueriesDelta = performanceCounterDelta(previous.Counters, current.Counters, "slow_queries")

	if miss := performanceRatio(previous, current, "innodb_buffer_pool_reads", "innodb_buffer_pool_read_requests"); miss != nil {
		values.BufferHitPercent = performanceNumber(100 - *miss)
	}
	values.DiskTempPercent = performanceRatio(previous, current, "created_tmp_disk_tables", "created_tmp_tables")
}
