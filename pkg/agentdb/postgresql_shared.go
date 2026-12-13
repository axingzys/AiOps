package agentdb

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"sync"
	"time"
)

// PostgreSQLPerformanceSampler reuses numeric statistics within the caller's
// configured sampling interval. Every connection still authenticates and
// verifies the running PostgreSQL node with its own credentials.
type PostgreSQLPerformanceSampler struct {
	mu        sync.Mutex
	nextSweep time.Time
	reads     map[string]*postgresPerformanceRead
}

type postgresPerformanceStats struct {
	identity string
	counters map[string]uint64
	at       time.Time
}

type postgresPerformanceRead struct {
	startedAt time.Time
	done      chan struct{}
	stats     postgresPerformanceStats
	err       error
}

func (s *PostgreSQLPerformanceSampler) read(ctx context.Context, at time.Time, interval time.Duration, key string, load func() (postgresPerformanceStats, error)) (postgresPerformanceStats, error) {
	if key == "" {
		return load()
	}
	for ctx.Err() == nil {
		s.mu.Lock()
		if s.reads == nil {
			s.reads = make(map[string]*postgresPerformanceRead)
		}
		if at.After(s.nextSweep) {
			for key, read := range s.reads {
				if at.Sub(read.startedAt) >= 30*time.Second {
					delete(s.reads, key)
				}
			}
			s.nextSweep = at.Add(30 * time.Second)
		}
		previous := s.reads[key]
		if previous == nil || at.Sub(previous.startedAt) >= interval {
			reading := &postgresPerformanceRead{startedAt: at, done: make(chan struct{})}
			s.reads[key] = reading
			s.mu.Unlock()

			reading.stats, reading.err = load()
			s.mu.Lock()
			if reading.err != nil && s.reads[key] == reading {
				delete(s.reads, key)
			}
			close(reading.done)
			s.mu.Unlock()
			return reading.stats, reading.err
		}
		s.mu.Unlock()
		select {
		case <-previous.done:
			if previous.err == nil {
				return previous.stats, nil
			}
			// A different login may still be able to read this node.
		case <-ctx.Done():
			return postgresPerformanceStats{}, ctx.Err()
		}
	}
	return postgresPerformanceStats{}, ctx.Err()
}

func (s *PostgreSQLPerformanceSampler) Sample(ctx context.Context, db *sql.DB, endpoint string, scheduledAt time.Time, interval time.Duration) (Performance, time.Time) {
	started := time.Now()
	conn, err := db.Conn(ctx)
	if err != nil {
		return Performance{Status: PostgreSQLStatus(err, StatusUnreachable)}, time.Time{}
	}
	defer conn.Close()
	if err := conn.PingContext(ctx); err != nil {
		return Performance{Status: PostgreSQLStatus(err, StatusUnreachable)}, time.Time{}
	}
	result := Performance{Status: StatusOK, LatencyMs: float64(time.Since(started).Microseconds()) / 1000, Role: "primary"}
	// Keep the probe and the subsequent reads on the same backend even through
	// a transaction-pooling endpoint.
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Performance{Status: PostgreSQLStatus(err, StatusFailed)}, time.Time{}
	}
	defer tx.Rollback()

	var node postgresNode
	var address string
	var port int
	var uptime uint64
	var canReadAllSessions bool
	err = tx.QueryRowContext(ctx, `
SELECT current_setting('server_version'), pg_postmaster_start_time(), pg_is_in_recovery(),
       COALESCE(inet_server_addr()::text, ''), COALESCE(inet_server_port(), 0),
       GREATEST(0, floor(EXTRACT(EPOCH FROM clock_timestamp() - pg_postmaster_start_time())))::bigint,
       (pg_is_in_recovery() OR EXISTS (
           SELECT 1 FROM pg_catalog.pg_settings
           WHERE name = 'default_transaction_read_only' AND setting = 'on'
             AND source NOT IN ('user', 'database user', 'client', 'session')
       )), current_setting('max_connections')::bigint,
       pg_has_role(current_user, 'pg_read_all_stats', 'USAGE'),
       CASE WHEN has_function_privilege('pg_catalog.pg_control_system()', 'EXECUTE')
            THEN (SELECT system_identifier::text FROM pg_catalog.pg_control_system())
            ELSE '' END`).Scan(&result.Version, &node.start, &node.standby, &address, &port,
		&uptime, &result.ReadOnly, &result.MaxConnections, &canReadAllSessions, &node.cluster)
	if err != nil {
		return Performance{Status: PostgreSQLStatus(err, StatusFailed)}, time.Time{}
	}
	if node.standby {
		result.Role = "standby"
	}
	result.ProbeIdentity, result.ClusterIdentity = node.probeIdentity(), node.cluster
	var nodeKey string
	if endpoint != "" && address != "" && port > 0 {
		nodeKey = fmt.Sprintf("%q/%q:%d/%s/%q", endpoint, address, port, result.ProbeIdentity, result.Version)
	}
	stats, err := s.read(ctx, scheduledAt, interval, nodeKey, func() (postgresPerformanceStats, error) {
		stats, err := readPostgreSQLDatabaseStats(ctx, tx, address, node, result.Role)
		if err == nil {
			stats.counters["uptime"] = uptime
		}
		return stats, err
	})
	if err != nil {
		return Performance{Status: PostgreSQLStatus(err, StatusFailed)}, time.Time{}
	}
	result.Identity = stats.identity
	result.Counters = maps.Clone(stats.counters)
	if canReadAllSessions {
		sessions, err := s.read(ctx, scheduledAt, interval, sessionReadKey(nodeKey), func() (postgresPerformanceStats, error) {
			return readPostgresClientSessions(ctx, tx)
		})
		if err != nil {
			return Performance{Status: PostgreSQLStatus(err, StatusFailed)}, time.Time{}
		}
		maps.Copy(result.Counters, sessions.counters)
	}
	return result, stats.at
}

func sessionReadKey(nodeKey string) string {
	if nodeKey == "" {
		return ""
	}
	return nodeKey + "/sessions"
}

func readPostgresClientSessions(ctx context.Context, tx *sql.Tx) (postgresPerformanceStats, error) {
	var connections, active, unobservable uint64
	err := tx.QueryRowContext(ctx, `
SELECT count(*), count(*) FILTER (WHERE state = 'active'),
       count(*) FILTER (WHERE state IS NULL OR state = 'disabled')
FROM pg_catalog.pg_stat_activity
WHERE backend_type = 'client backend' AND pid <> pg_backend_pid()`).Scan(&connections, &active, &unobservable)
	if err != nil {
		return postgresPerformanceStats{}, err
	}
	counters := map[string]uint64{"connections": connections}
	if unobservable == 0 {
		counters["active_sessions"] = active
	}
	return postgresPerformanceStats{counters: counters}, nil
}
