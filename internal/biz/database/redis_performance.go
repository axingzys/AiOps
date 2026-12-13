package database

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/ydcloud-dy/opshub/pkg/agentdb"
)

const redisPerformanceTimeout = 2 * time.Second

func collectRedisPerformance(ctx context.Context, instance *DatabaseInstance, credential *ConnectionCredential, sample *InstancePerformanceSample) string {
	params, err := parseConnectionParams(instance)
	if err != nil {
		return performanceSampleFailed
	}
	sentinel, err := parseRedisSentinelSettingsFromParams(instance, credential, params)
	if err != nil {
		return performanceSampleFailed
	}

	client := newRedisInstanceClient(instance, credential, sentinel, params, 0, redisPerformanceTimeout)
	defer client.Close()
	result := agentdb.ReadRedisPerformance(ctx, client, sentinel != nil, func(address string) (*redis.Client, error) {
		return openRedisNodeClientByAddrWithTimeout(address, instance, credential, 0, redisPerformanceTimeout)
	})
	return applyAgentPerformance(sample, result)
}

func deriveRedisPerformanceRates(current, previous *InstancePerformanceSample, elapsed float64) {
	values := current.Values
	values.ReceivedBytesPS = performanceRate(previous, current, "total_net_input_bytes", elapsed)
	values.SentBytesPS = performanceRate(previous, current, "total_net_output_bytes", elapsed)
	values.EvictedDelta = performanceCounterDelta(previous.Counters, current.Counters, "evicted_keys")
	values.ExpiredDelta = performanceCounterDelta(previous.Counters, current.Counters, "expired_keys")
	values.EvictedPS = performanceRate(previous, current, "evicted_keys", elapsed)
	values.ExpiredPS = performanceRate(previous, current, "expired_keys", elapsed)
	values.HitsPercent = performanceHitPercent(
		performanceCounterDelta(previous.Counters, current.Counters, "keyspace_hits"),
		performanceCounterDelta(previous.Counters, current.Counters, "keyspace_misses"),
	)
}
