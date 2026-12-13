package database

import (
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/ydcloud-dy/opshub/pkg/agentdb"
)

func TestRedisPerformanceHistoryRequiresEveryPrimaryAndBreaksOnIndividualReset(t *testing.T) {
	slots := []redis.ClusterSlot{
		{Start: 0, End: 8191, Nodes: []redis.ClusterNode{{ID: "a", Addr: "a:6379"}, {ID: "replica", Addr: "replica:6379"}}},
		{Start: 8192, End: 16383, Nodes: []redis.ClusterNode{{ID: "b", Addr: "b:6379"}}},
	}
	if owners := agentdb.RedisSlotOwners(slots); len(owners) != 2 || owners["replica"] != "" {
		t.Fatalf("invalid set of owners: %v", owners)
	}
	slots[1].Start++
	if owners := agentdb.RedisSlotOwners(slots); owners != nil {
		t.Fatal("a partial slot map was treated as complete")
	}

	at := time.Now()
	config := InstancePerformanceConfig{IntervalSeconds: 10, ChangedAt: at}
	previous := &InstancePerformanceSample{
		SampledAt: at, Status: InstancePerformanceOK, Summary: &InstancePerformanceSummary{Identity: "unchanged"},
		Counters: map[string]uint64{"uptime": 20, "total_commands_processed": 100, "commands:a": 70, "commands:b": 30},
	}
	current := &InstancePerformanceSample{
		SampledAt: at.Add(10 * time.Second), Status: InstancePerformanceOK, Summary: &InstancePerformanceSummary{Identity: "unchanged"},
		Counters: map[string]uint64{"uptime": 30, "total_commands_processed": 103, "commands:a": 3, "commands:b": 100, "used_memory": 2048},
	}
	deriveInstancePerformanceValues(DBTypeRedis, current, previous, config)
	if !current.BreakBefore || current.Values.WindowSeconds != 0 || current.Values.UsedMemoryBytes == nil {
		t.Fatalf("expected a fresh memory gauge and a clean interval break after counter reset: %+v", current)
	}
}
