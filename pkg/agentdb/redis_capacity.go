package agentdb

import (
	"context"
	"errors"
	"math"
	"net"
	"sort"
	"strconv"

	"github.com/redis/go-redis/v9"
)

const redisCapacitySampleLimit = 200

type RedisCapacity struct {
	Mode          string             `json:"mode"`
	UsedMemory    int64              `json:"usedMemory"`
	DatasetMemory int64              `json:"datasetMemory"`
	KeyCounts     map[int]int64      `json:"keyCounts"`
	Keys          []RedisCapacityKey `json:"keys"`
}

type RedisCapacityKey struct {
	DBIndex     int    `json:"dbIndex"`
	Name        string `json:"name"`
	MemoryBytes int64  `json:"memoryBytes"`
	ValueSize   int64  `json:"valueSize"`
}

func (r *RedisCapacity) valid() bool {
	if r.UsedMemory < 0 || r.DatasetMemory < 0 || r.DatasetMemory > r.UsedMemory ||
		len(r.Keys) > redisCapacitySampleLimit || len(r.KeyCounts) == 0 || len(r.KeyCounts) > MaxCapacityObjects {
		return false
	}
	switch r.Mode {
	case "standalone", "sentinel", "cluster":
	default:
		return false
	}
	var total int64
	for db, count := range r.KeyCounts {
		if db < 0 || count < 0 || total > math.MaxInt64-count || (r.Mode == "cluster" && db != 0) {
			return false
		}
		total += count
	}
	total = 0
	for _, key := range r.Keys {
		if _, ok := r.KeyCounts[key.DBIndex]; !ok || key.MemoryBytes < 0 || key.ValueSize < 0 ||
			total > math.MaxInt64-key.MemoryBytes || len(key.Name) > 1024 {
			return false
		}
		total += key.MemoryBytes
	}
	return true
}

func ReadRedisCapacity(ctx context.Context, target RedisTarget) (*RedisCapacity, string) {
	client := target.Open("", 0)
	defer client.Close()
	raw, err := client.Info(ctx).Result()
	if err != nil {
		return nil, RedisStatus(err, StatusUnreachable)
	}
	info := ParseRedisInfo(raw)
	switch {
	case info["cluster_enabled"] == "1":
		return readRedisClusterCapacity(ctx, client, target)
	case info["redis_mode"] != "standalone" || info["run_id"] == "":
		return nil, StatusIncomplete
	}
	mode := "standalone"
	if target.Options.SentinelMaster != "" {
		if normalizeRedisPerformanceRole(info["role"]) != "primary" {
			return nil, StatusIncomplete
		}
		mode = "sentinel"
	}
	memory, dataset, ok := redisMemory(info)
	if !ok || !redisHasKeyspaceSection(raw) {
		return nil, StatusIncomplete
	}
	counts := redisKeyCounts(info)
	if len(counts) == 0 {
		counts[target.Options.RedisDB] = 0
	}
	result := &RedisCapacity{Mode: mode, UsedMemory: memory, DatasetMemory: dataset, KeyCounts: counts}
	dbs := make([]int, 0, len(counts))
	for db, count := range counts {
		if count > 0 {
			dbs = append(dbs, db)
		}
	}
	sort.Ints(dbs)
	for _, db := range dbs {
		if len(result.Keys) >= redisCapacitySampleLimit {
			break
		}
		keys, status := readRedisKeyspaceCapacity(ctx, target, db, info["run_id"], redisCapacitySampleLimit-len(result.Keys))
		if status != StatusOK {
			return nil, status
		}
		result.Keys = append(result.Keys, keys...)
	}
	return result, StatusOK
}

func readRedisKeyspaceCapacity(ctx context.Context, target RedisTarget, db int, runID string, limit int) ([]RedisCapacityKey, string) {
	client := target.Open("", db)
	defer client.Close()
	raw, err := client.Info(ctx, "server").Result()
	if err != nil {
		return nil, RedisStatus(err, StatusFailed)
	}
	if ParseRedisInfo(raw)["run_id"] != runID {
		return nil, StatusIdentityChanged
	}
	keys, err := scanRedisCapacityKeys(ctx, client, db, limit)
	if err != nil {
		return nil, RedisStatus(err, StatusFailed)
	}
	return keys, StatusOK
}

func readRedisClusterCapacity(ctx context.Context, entry *redis.Client, target RedisTarget) (*RedisCapacity, string) {
	slots, err := entry.ClusterSlots(ctx).Result()
	if err != nil {
		return nil, RedisStatus(err, StatusIncomplete)
	}
	primaries := RedisSlotOwners(slots)
	if len(primaries) == 0 {
		return nil, StatusIncomplete
	}
	nodes := make(map[string]string)
	for _, slot := range slots {
		for _, node := range slot.Nodes {
			host, port, err := net.SplitHostPort(node.Addr)
			if err != nil || host == "" || host == "?" || port == "0" || node.ID == "" {
				return nil, StatusIncomplete
			}
			if addr, seen := nodes[node.ID]; seen && addr != node.Addr {
				return nil, StatusIncomplete
			}
			nodes[node.ID] = node.Addr
		}
	}
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	result := &RedisCapacity{Mode: "cluster", KeyCounts: map[int]int64{0: 0}}
	for _, id := range ids {
		client := target.Open(nodes[id], 0)
		status := addRedisNodeCapacity(ctx, client, primaries[id] != "", result)
		client.Close()
		if status != StatusOK {
			return nil, status
		}
	}
	return result, StatusOK
}

func addRedisNodeCapacity(ctx context.Context, client *redis.Client, primary bool, result *RedisCapacity) string {
	raw, err := client.Info(ctx).Result()
	if err != nil {
		return RedisStatus(err, StatusIncomplete)
	}
	info := ParseRedisInfo(raw)
	expectedRole := "replica"
	if primary {
		expectedRole = "primary"
	}
	memory, dataset, ok := redisMemory(info)
	if !ok || info["cluster_enabled"] != "1" || normalizeRedisPerformanceRole(info["role"]) != expectedRole ||
		result.UsedMemory > math.MaxInt64-memory {
		return StatusIncomplete
	}
	result.UsedMemory += memory
	result.DatasetMemory += dataset
	if !primary {
		return StatusOK
	}
	if !redisHasKeyspaceSection(raw) {
		return StatusIncomplete
	}
	keysCount := redisKeyCounts(info)[0]
	if result.KeyCounts[0] > math.MaxInt64-keysCount {
		return StatusIncomplete
	}
	result.KeyCounts[0] += keysCount
	if keysCount > 0 && len(result.Keys) < redisCapacitySampleLimit {
		keys, err := scanRedisCapacityKeys(ctx, client, 0, redisCapacitySampleLimit-len(result.Keys))
		if err != nil {
			return RedisStatus(err, StatusIncomplete)
		}
		result.Keys = append(result.Keys, keys...)
	}
	return StatusOK
}

func redisMemory(info map[string]string) (used, dataset int64, ok bool) {
	used, err := strconv.ParseInt(info["used_memory"], 10, 64)
	if err != nil || used < 0 {
		return 0, 0, false
	}
	dataset, _ = strconv.ParseInt(info["used_memory_dataset"], 10, 64)
	if dataset <= 0 || dataset > used {
		dataset = used
	}
	return used, dataset, true
}

func scanRedisCapacityKeys(ctx context.Context, client *redis.Client, db, limit int) ([]RedisCapacityKey, error) {
	keys := make([]RedisCapacityKey, 0, limit)
	seen := make(map[string]struct{}, limit)
	var cursor uint64
	for range 16 {
		page, next, err := client.Scan(ctx, cursor, "", redisCapacitySampleLimit).Result()
		if err != nil {
			return nil, err
		}
		for _, name := range page {
			if _, exists := seen[name]; exists || len(name) > 1024 {
				continue
			}
			seen[name] = struct{}{}
			memory, err := client.MemoryUsage(ctx, name).Result()
			if errors.Is(err, redis.Nil) {
				continue
			}
			if err != nil {
				return nil, err
			}
			size, err := redisCapacityKeySize(ctx, client, name)
			if err != nil {
				return nil, err
			}
			keys = append(keys, RedisCapacityKey{DBIndex: db, Name: name, MemoryBytes: memory, ValueSize: size})
			if len(keys) == limit {
				return keys, nil
			}
		}
		if next == 0 {
			break
		}
		cursor = next
	}
	return keys, nil
}

func redisCapacityKeySize(ctx context.Context, client *redis.Client, key string) (int64, error) {
	kind, err := client.Type(ctx, key).Result()
	if err != nil {
		return 0, err
	}
	switch kind {
	case "string":
		return client.StrLen(ctx, key).Result()
	case "hash":
		return client.HLen(ctx, key).Result()
	case "list":
		return client.LLen(ctx, key).Result()
	case "set":
		return client.SCard(ctx, key).Result()
	case "zset":
		return client.ZCard(ctx, key).Result()
	case "stream":
		return client.XLen(ctx, key).Result()
	default:
		return 0, nil
	}
}
