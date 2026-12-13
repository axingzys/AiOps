package agentdb

const (
	EngineMySQL      = "mysql"
	EnginePostgreSQL = "postgresql"
	EngineRedis      = "redis"

	MultiEngineMinimumVersion = "opshub-agent/0.2.21"
	StatusIncomplete          = "incomplete"
)

// ReportEngine keeps the MySQL wire protocol compatible with existing Agents.
func ReportEngine(engine string) string {
	if engine == "" {
		return EngineMySQL
	}
	return engine
}

func EngineSupported(engine string) bool {
	switch engine {
	case EngineMySQL, EnginePostgreSQL, EngineRedis:
		return true
	default:
		return false
	}
}

func RequiredVersion(engine string, capacity bool) string {
	if engine != EngineMySQL {
		return MultiEngineMinimumVersion
	}
	if capacity {
		return CapacityMinimumVersion
	}
	return MinimumVersion
}

// Options contains only connection settings that are safe to include in assignments.
type Options struct {
	Database           string   `json:"database,omitempty"`
	SentinelMaster     string   `json:"sentinelMaster,omitempty"`
	SentinelAddresses  []string `json:"sentinelAddresses,omitempty"`
	InsecureSkipVerify bool     `json:"insecureSkipVerify,omitempty"`
	RedisDB            int      `json:"redisDb,omitempty"`
}
