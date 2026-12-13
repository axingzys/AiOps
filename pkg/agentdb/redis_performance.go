package agentdb

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

func ReadRedisPerformance(ctx context.Context, client *redis.Client, sentinel bool, openNode func(string) (*redis.Client, error)) Performance {
	start := time.Now()
	if err := client.Ping(ctx).Err(); err != nil {
		return Performance{Status: RedisStatus(err, StatusUnreachable)}
	}
	summary := Performance{Status: StatusOK, LatencyMs: float64(time.Since(start).Microseconds()) / 1000}
	raw, err := client.Info(ctx).Result()
	if err != nil {
		return Performance{Status: RedisStatus(err, StatusFailed)}
	}
	info := ParseRedisInfo(raw)
	summary.Role = normalizeRedisPerformanceRole(info["role"])
	summary.Mode = info["redis_mode"]
	if sentinel {
		summary.Mode = "sentinel"
		if summary.Role != "primary" {
			return Performance{Status: StatusIncomplete}
		}
	}

	nodes := []redisPerformanceNode{{id: "entry", info: info, keyspace: redisHasKeyspaceSection(raw)}}
	if summary.Mode == "cluster" || info["cluster_enabled"] == "1" {
		summary.Mode, summary.Role = "cluster", ""
		coverage := collectRedisPerformancePrimaries(ctx, client, openNode)
		if coverage.status != StatusOK {
			return Performance{Status: coverage.status}
		}
		nodes = coverage.nodes
		summary.PrimaryCount = len(nodes)
	} else if summary.Role == "" {
		return Performance{Status: StatusFailed}
	}

	counters, identity, version, unlimited := aggregateRedisPerformance(nodes)
	if counters == nil {
		return Performance{Status: StatusIncomplete}
	}
	summary.Identity, summary.Version, summary.MemoryUnlimited = identity, version, unlimited
	summary.MaxConnections = counters["maxclients"]
	summary.Counters = counters
	return summary
}

type redisPerformanceNode struct {
	id       string
	info     map[string]string
	keyspace bool
}

type redisPerformanceCoverage struct {
	nodes  []redisPerformanceNode
	status string
}

func collectRedisPerformancePrimaries(ctx context.Context, entry *redis.Client, openNode func(string) (*redis.Client, error)) redisPerformanceCoverage {
	slots, err := entry.ClusterSlots(ctx).Result()
	if err != nil {
		return redisPerformanceCoverage{status: RedisStatus(err, StatusIncomplete)}
	}
	addresses := RedisSlotOwners(slots)
	if len(addresses) == 0 {
		return redisPerformanceCoverage{status: StatusIncomplete}
	}
	ids := make([]string, 0, len(addresses))
	for id := range addresses {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	nodes := make([]redisPerformanceNode, 0, len(ids))
	for _, id := range ids {
		client, err := openNode(addresses[id])
		if err != nil {
			return redisPerformanceCoverage{status: StatusIncomplete}
		}
		raw, err := client.Info(ctx).Result()
		_ = client.Close()
		if err != nil {
			return redisPerformanceCoverage{status: RedisStatus(err, StatusIncomplete)}
		}
		info := ParseRedisInfo(raw)
		if normalizeRedisPerformanceRole(info["role"]) != "primary" || info["cluster_enabled"] != "1" {
			return redisPerformanceCoverage{status: StatusIncomplete}
		}
		nodes = append(nodes, redisPerformanceNode{id: id, info: info, keyspace: redisHasKeyspaceSection(raw)})
	}
	return redisPerformanceCoverage{nodes: nodes, status: StatusOK}
}

func RedisSlotOwners(slots []redis.ClusterSlot) map[string]string {
	sort.Slice(slots, func(i, j int) bool { return slots[i].Start < slots[j].Start })
	owners := make(map[string]string)
	idsByAddress := make(map[string]string)
	next := 0
	for _, slot := range slots {
		if slot.Start != next || slot.End < slot.Start || slot.End >= 16384 || len(slot.Nodes) == 0 {
			return nil
		}
		node := slot.Nodes[0]
		host, port, err := net.SplitHostPort(node.Addr)
		if err != nil || host == "" || host == "?" || port == "0" || node.ID == "" {
			return nil
		}
		if address, seen := owners[node.ID]; seen && address != node.Addr {
			return nil
		}
		if id, seen := idsByAddress[node.Addr]; seen && id != node.ID {
			return nil
		}
		idsByAddress[node.Addr] = node.ID
		owners[node.ID] = node.Addr
		next = slot.End + 1
	}
	if next != 16384 {
		return nil
	}
	return owners
}

var redisPerformanceCounters = []string{
	"total_commands_processed", "instantaneous_ops_per_sec", "connected_clients", "blocked_clients", "maxclients",
	"used_memory", "maxmemory", "keyspace_hits", "keyspace_misses", "evicted_keys", "expired_keys",
	"total_net_input_bytes", "total_net_output_bytes",
}

func aggregateRedisPerformance(nodes []redisPerformanceNode) (map[string]uint64, string, string, bool) {
	totals := make(map[string]uint64)
	coverage := make(map[string]int)
	versionSet := make(map[string]struct{})
	seenRuns := make(map[string]struct{})
	identity := sha256.New()
	var uptime, keys uint64
	var keysCovered int
	var memoryUnlimited bool
	for index, node := range nodes {
		runID, version := node.info["run_id"], node.info["redis_version"]
		nodeUptime, err := strconv.ParseUint(node.info["uptime_in_seconds"], 10, 64)
		if runID == "" || version == "" || err != nil {
			return nil, "", "", false
		}
		if _, duplicate := seenRuns[runID]; duplicate {
			return nil, "", "", false
		}
		seenRuns[runID] = struct{}{}
		fmt.Fprintf(identity, "%q/%q/%q;", node.id, runID, node.info["role"])
		versionSet[version] = struct{}{}
		if index == 0 || uptime > nodeUptime {
			uptime = nodeUptime
		}
		for _, key := range redisPerformanceCounters {
			value, err := strconv.ParseUint(node.info[key], 10, 64)
			if err != nil {
				continue
			}
			totals[key] += value
			coverage[key]++
			if key == "total_commands_processed" {
				totals["commands:"+node.id] = value
			}
			if key == "maxmemory" && value == 0 {
				memoryUnlimited = true
			}
		}
		if node.keyspace {
			keysCovered++
			for _, count := range redisKeyCounts(node.info) {
				keys += uint64(count)
			}
		}
	}
	for _, key := range redisPerformanceCounters {
		if coverage[key] != len(nodes) {
			delete(totals, key)
		}
	}
	if coverage["total_commands_processed"] != len(nodes) || coverage["used_memory"] != len(nodes) {
		return nil, "", "", false
	}
	if memoryUnlimited {
		delete(totals, "maxmemory")
	}
	if keysCovered == len(nodes) {
		totals["keys"] = keys
	}
	totals["uptime"] = uptime
	versions := make([]string, 0, len(versionSet))
	for version := range versionSet {
		versions = append(versions, version)
	}
	sort.Strings(versions)
	return totals, fmt.Sprintf("%x", identity.Sum(nil)), strings.Join(versions, " / "), memoryUnlimited
}

func redisHasKeyspaceSection(info string) bool {
	return strings.Contains(info, "\n# Keyspace\r\n") || strings.Contains(info, "\n# Keyspace\n")
}

func normalizeRedisPerformanceRole(role string) string {
	switch role {
	case "master":
		return "primary"
	case "slave", "replica":
		return "replica"
	default:
		return ""
	}
}

func RedisStatus(err error, fallback string) string {
	if redis.HasErrorPrefix(err, "NOAUTH") || redis.HasErrorPrefix(err, "WRONGPASS") ||
		redis.HasErrorPrefix(err, "NOPERM") {
		return StatusPermissionDenied
	}
	return fallback
}

func ParseRedisInfo(infoText string) map[string]string {
	result := make(map[string]string)
	for _, line := range strings.Split(infoText, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		result[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
	}
	return result
}

func redisKeyCounts(info map[string]string) map[int]int64 {
	counts := make(map[int]int64)
	for key, entry := range info {
		index, err := strconv.Atoi(strings.TrimPrefix(key, "db"))
		if !strings.HasPrefix(key, "db") || err != nil || index < 0 {
			continue
		}
		for _, field := range strings.Split(entry, ",") {
			if raw, ok := strings.CutPrefix(field, "keys="); ok {
				count, err := strconv.ParseInt(raw, 10, 64)
				if err == nil && count >= 0 {
					counts[index] = count
				}
				break
			}
		}
	}
	return counts
}

func (r Performance) validRedisTopology() bool {
	switch r.Mode {
	case "cluster":
		return r.Role == "" && r.PrimaryCount > 0
	case "sentinel":
		return r.Role == "primary" && r.PrimaryCount == 0
	case "standalone":
		return (r.Role == "primary" || r.Role == "replica") && r.PrimaryCount == 0
	default:
		return false
	}
}
