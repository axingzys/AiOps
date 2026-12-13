package agentdb

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func OpenPostgreSQL(address, database, username, password string, tlsEnabled bool) (*sql.DB, error) {
	dsn := url.URL{
		Scheme:  "postgres",
		User:    url.UserPassword(username, password),
		Host:    address,
		Path:    "/" + database,
		RawPath: "/" + url.PathEscape(database),
	}
	query := dsn.Query()
	sslMode := "disable"
	if tlsEnabled {
		sslMode = "require"
	}
	query.Set("sslmode", sslMode)
	query.Set("connect_timeout", "5")
	query.Set("default_query_exec_mode", "exec")
	dsn.RawQuery = query.Encode()

	db, err := sql.Open("pgx", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(time.Minute)
	return db, nil
}

type postgresNode struct {
	start   time.Time
	standby bool
	cluster string
}

func (n postgresNode) probeIdentity() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s/%t", n.start.UTC().Format(time.RFC3339Nano), n.standby))))
}

// A cluster ID survives restarts, but primary and standby can share it.
// The probe ID verifies the running node independently of the route to it.
func readPostgresNode(ctx context.Context, db *sql.Conn) (postgresNode, error) {
	var node postgresNode
	err := db.QueryRowContext(ctx, `
SELECT pg_postmaster_start_time(), pg_is_in_recovery(),
       CASE WHEN has_function_privilege('pg_catalog.pg_control_system()', 'EXECUTE')
            THEN (SELECT system_identifier::text FROM pg_catalog.pg_control_system())
            ELSE '' END`).Scan(&node.start, &node.standby, &node.cluster)
	return node, err
}

func ReadPostgreSQLPerformance(ctx context.Context, db *sql.DB) Performance {
	start := time.Now()
	conn, err := db.Conn(ctx)
	if err != nil {
		return Performance{Status: PostgreSQLStatus(err, StatusUnreachable)}
	}
	defer conn.Close()
	if err := conn.PingContext(ctx); err != nil {
		return Performance{Status: PostgreSQLStatus(err, StatusUnreachable)}
	}
	sample := Performance{Status: StatusOK, LatencyMs: float64(time.Since(start).Microseconds()) / 1000, Role: "primary"}
	var node postgresNode
	var serverAddress string
	var uptime, connections, active, unobservable uint64
	err = conn.QueryRowContext(ctx, `
SELECT current_setting('server_version'), pg_postmaster_start_time(),
       GREATEST(0, floor(EXTRACT(EPOCH FROM clock_timestamp() - pg_postmaster_start_time())))::bigint,
       COALESCE(inet_server_addr()::text, ''), pg_is_in_recovery(),
       (pg_is_in_recovery() OR EXISTS (
           SELECT 1 FROM pg_catalog.pg_settings
           WHERE name = 'default_transaction_read_only' AND setting = 'on'
             AND source NOT IN ('user', 'database user', 'client', 'session')
       )), current_setting('max_connections')::bigint,
       count(*), count(*) FILTER (WHERE state = 'active'),
       count(*) FILTER (WHERE state IS NULL OR state = 'disabled'),
       CASE WHEN has_function_privilege('pg_catalog.pg_control_system()', 'EXECUTE')
            THEN (SELECT system_identifier::text FROM pg_catalog.pg_control_system())
            ELSE '' END
FROM pg_catalog.pg_stat_activity
WHERE backend_type = 'client backend' AND pid <> pg_backend_pid()`).
		Scan(&sample.Version, &node.start, &uptime, &serverAddress, &node.standby, &sample.ReadOnly,
			&sample.MaxConnections, &connections, &active, &unobservable, &node.cluster)
	if err != nil {
		return Performance{Status: PostgreSQLStatus(err, StatusFailed)}
	}
	if node.standby {
		sample.Role = "standby"
	}
	sample.ProbeIdentity, sample.ClusterIdentity = node.probeIdentity(), node.cluster
	stats, err := readPostgreSQLDatabaseStats(ctx, conn, serverAddress, node, sample.Role)
	if err != nil {
		return Performance{Status: PostgreSQLStatus(err, StatusFailed)}
	}
	stats.counters["connections"], stats.counters["uptime"] = connections, uptime
	if unobservable == 0 {
		stats.counters["active_sessions"] = active
	}
	sample.Identity, sample.Counters = stats.identity, stats.counters
	return sample
}

type postgresStatsQuerier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func readPostgreSQLDatabaseStats(ctx context.Context, conn postgresStatsQuerier, serverAddress string, node postgresNode, role string) (postgresPerformanceStats, error) {

	// A reset or change in the database set invalidates the aggregate interval.
	identity := sha256.New()
	fmt.Fprintf(identity, "%q/%s/%s", serverAddress, node.start.UTC().Format(time.RFC3339Nano), role)
	rows, err := conn.QueryContext(ctx, `
SELECT s.datid, s.stats_reset, s.xact_commit, s.xact_rollback,
       s.blks_read, s.blks_hit, s.temp_bytes, s.deadlocks
FROM pg_catalog.pg_stat_database s
JOIN pg_catalog.pg_database d ON d.oid = s.datid
WHERE NOT d.datistemplate
ORDER BY s.datid`)
	if err != nil {
		return postgresPerformanceStats{}, err
	}
	defer rows.Close()
	counters := make(map[string]uint64, 6)
	var databases int
	for rows.Next() {
		var id uint64
		var reset sql.NullTime
		var commits, rollbacks, reads, hits, tempBytes, deadlocks uint64
		if err := rows.Scan(&id, &reset, &commits, &rollbacks, &reads, &hits, &tempBytes, &deadlocks); err != nil {
			return postgresPerformanceStats{}, err
		}
		fmt.Fprintf(identity, "/%d:%s", id, reset.Time.UTC().Format(time.RFC3339Nano))
		counters["xact_commit"] += commits
		counters["xact_rollback"] += rollbacks
		counters["blks_read"] += reads
		counters["blks_hit"] += hits
		counters["temp_bytes"] += tempBytes
		counters["deadlocks"] += deadlocks
		databases++
	}
	if err := rows.Err(); err != nil {
		return postgresPerformanceStats{}, err
	}
	if databases == 0 {
		return postgresPerformanceStats{}, errors.New("PostgreSQL did not return database statistics")
	}
	return postgresPerformanceStats{identity: fmt.Sprintf("%x", identity.Sum(nil)), counters: counters, at: time.Now().Truncate(time.Millisecond)}, nil
}

func PostgreSQLStatus(err error, fallback string) string {
	var serverError *pgconn.PgError
	if errors.As(err, &serverError) {
		switch serverError.Code {
		case "28000", "28P01", "42501":
			return StatusPermissionDenied
		}
	}
	return fallback
}
