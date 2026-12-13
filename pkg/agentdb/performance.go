package agentdb

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
)

const (
	MinimumVersion = "opshub-agent/0.2.19"
	ConfigPath     = "/api/v1/public/database-monitor-agent/config"
	SamplePath     = "/api/v1/public/database-monitor-agent/performance"

	StatusOK               = "ok"
	StatusUnreachable      = "unreachable"
	StatusPermissionDenied = "permission_denied"
	StatusFailed           = "sample_failed"
	StatusIdentityChanged  = "identity_mismatch"
	StatusCredentials      = "credential_missing"
)

type PerformanceTask struct {
	InstanceID      uint    `json:"instanceId"`
	Engine          string  `json:"engine,omitempty"`
	Revision        string  `json:"revision"`
	Address         string  `json:"address"`
	CredentialRef   string  `json:"credentialRef"`
	TLS             bool    `json:"tls"`
	IntervalSeconds int     `json:"intervalSeconds"`
	Trial           bool    `json:"trial,omitempty"`
	Options         Options `json:"options,omitempty"`
}

type Assignment struct {
	Performance []PerformanceTask `json:"performance"`
	Capacity    []CapacityTask    `json:"capacity,omitempty"`
}

type Performance struct {
	Status           string            `json:"status"`
	Version          string            `json:"version,omitempty"`
	Identity         string            `json:"serverUuid,omitempty"`
	ReadOnly         bool              `json:"readOnly"`
	LatencyMs        float64           `json:"latencyMs"`
	MaxConnections   uint64            `json:"maxConnections"`
	SlowLogEnabled   bool              `json:"slowLogEnabled"`
	LongQuerySeconds float64           `json:"longQuerySeconds"`
	Counters         map[string]uint64 `json:"counters,omitempty"`
	ProbeIdentity    string            `json:"probeIdentity,omitempty"`
	ClusterIdentity  string            `json:"clusterIdentity,omitempty"`
	Role             string            `json:"role,omitempty"`
	Mode             string            `json:"mode,omitempty"`
	PrimaryCount     int               `json:"primaryCount,omitempty"`
	MemoryUnlimited  bool              `json:"memoryUnlimited,omitempty"`
}

type MySQLPerformance = Performance

type PerformanceReport struct {
	InstanceID uint             `json:"instanceId"`
	Engine     string           `json:"engine,omitempty"`
	Revision   string           `json:"revision"`
	SampledAt  time.Time        `json:"sampledAt"`
	Result     MySQLPerformance `json:"result"`
}

func SupportsVersion(version, minimum string) bool {
	parse := func(value string) ([]int, bool) {
		value, ok := strings.CutPrefix(strings.TrimSpace(value), "opshub-agent/")
		parts := strings.Split(value, ".")
		if !ok || len(parts) != 3 {
			return nil, false
		}
		numbers := make([]int, len(parts))
		for i, part := range parts {
			n, err := strconv.Atoi(part)
			if err != nil || n < 0 {
				return nil, false
			}
			numbers[i] = n
		}
		return numbers, true
	}
	current, currentOK := parse(version)
	want, minimumOK := parse(minimum)
	return currentOK && minimumOK && slices.Compare(current, want) >= 0
}

const mysqlStatusQuery = `
SHOW GLOBAL STATUS WHERE Variable_name IN (
	'Uptime', 'Threads_connected', 'Threads_running', 'Questions', 'Slow_queries',
	'Bytes_received', 'Bytes_sent', 'Com_select', 'Com_insert', 'Com_update', 'Com_delete',
	'Innodb_buffer_pool_read_requests', 'Innodb_buffer_pool_reads',
	'Created_tmp_tables', 'Created_tmp_disk_tables'
)`

// ReadMySQLPerformance uses a single physical connection for the identity and counters.
func ReadMySQLPerformance(ctx context.Context, db *sql.DB) MySQLPerformance {
	start := time.Now()
	conn, err := db.Conn(ctx)
	if err != nil {
		return MySQLPerformance{Status: MySQLStatus(err, StatusUnreachable)}
	}
	defer conn.Close()
	if err := conn.PingContext(ctx); err != nil {
		return MySQLPerformance{Status: MySQLStatus(err, StatusUnreachable)}
	}
	result := MySQLPerformance{Status: StatusOK, LatencyMs: float64(time.Since(start).Microseconds()) / 1000}
	var readOnly, superReadOnly, slowLog int
	err = conn.QueryRowContext(ctx, `
SELECT VERSION(), @@GLOBAL.server_uuid, @@GLOBAL.read_only, @@GLOBAL.super_read_only,
       @@GLOBAL.max_connections, @@GLOBAL.slow_query_log, @@GLOBAL.long_query_time`).
		Scan(&result.Version, &result.Identity, &readOnly, &superReadOnly, &result.MaxConnections, &slowLog, &result.LongQuerySeconds)
	if err != nil {
		return MySQLPerformance{Status: MySQLStatus(err, StatusFailed)}
	}
	result.ReadOnly = readOnly != 0 || superReadOnly != 0
	result.SlowLogEnabled = slowLog != 0
	rows, err := conn.QueryContext(ctx, mysqlStatusQuery)
	if err != nil {
		return MySQLPerformance{Status: MySQLStatus(err, StatusFailed)}
	}
	defer rows.Close()
	result.Counters = make(map[string]uint64, 15)
	for rows.Next() {
		var name, value string
		if err := rows.Scan(&name, &value); err != nil {
			return MySQLPerformance{Status: StatusFailed}
		}
		if number, err := strconv.ParseUint(value, 10, 64); err == nil {
			result.Counters[strings.ToLower(name)] = number
		}
	}
	if rows.Err() != nil || !result.ValidFor(EngineMySQL) {
		return MySQLPerformance{Status: StatusFailed}
	}
	return result
}

func (r PerformanceReport) Valid() bool {
	return r.Result.ValidFor(ReportEngine(r.Engine))
}

func (r Performance) ValidFor(engine string) bool {
	if !EngineSupported(engine) {
		return false
	}
	switch r.Status {
	case StatusUnreachable, StatusPermissionDenied, StatusFailed, StatusCredentials, StatusIncomplete:
		return len(r.Counters) == 0 && r.Identity == "" && r.ProbeIdentity == "" && r.ClusterIdentity == ""
	case StatusOK:
		if !r.hasCounters("uptime") || r.Version == "" || len(r.Version) > 255 ||
			r.LatencyMs < 0 || math.IsNaN(r.LatencyMs) || math.IsInf(r.LatencyMs, 0) {
			return false
		}
		switch engine {
		case EngineMySQL:
			_, identityErr := uuid.Parse(r.Identity)
			return identityErr == nil && len(r.Identity) == 36 && len(r.Counters) <= 15 && r.hasCounters("questions") &&
				r.LongQuerySeconds >= 0 && !math.IsNaN(r.LongQuerySeconds) && !math.IsInf(r.LongQuerySeconds, 0)
		case EnginePostgreSQL:
			return validHash(r.Identity) && validHash(r.ProbeIdentity) && validPGClusterIdentity(r.ClusterIdentity) &&
				(r.Role == "primary" || r.Role == "standby") && len(r.Counters) <= 9 &&
				r.hasCounters("connections", "xact_commit", "xact_rollback")
		case EngineRedis:
			return validHash(r.Identity) && r.validRedisTopology() &&
				len(r.Counters) <= 1024 && r.hasCounters("total_commands_processed", "used_memory")
		}
	default:
		return false
	}
	return false
}

func (r Performance) hasCounters(keys ...string) bool {
	for _, key := range keys {
		if _, ok := r.Counters[key]; !ok {
			return false
		}
	}
	return true
}

func validHash(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validPGClusterIdentity(value string) bool {
	if value == "" {
		return true
	}
	identifier, err := strconv.ParseUint(value, 10, 64)
	return err == nil && identifier != 0
}

func MySQLStatus(err error, fallback string) string {
	var serverError *mysql.MySQLError
	if errors.As(err, &serverError) {
		switch serverError.Number {
		case 1044, 1045, 1130, 1142, 1227, 1698:
			return StatusPermissionDenied
		}
	}
	return fallback
}
