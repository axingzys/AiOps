package service

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// ExternalTopologyPeer describes a normalized virtual middleware or external
// network dependency discovered from client/producer OpenTelemetry spans.
type ExternalTopologyPeer struct {
	Canonical      string `json:"canonical"`
	MiddlewareType string `json:"middlewareType"`
	Category       string `json:"category"`
	DisplayName    string `json:"displayName"`
	Host           string `json:"host"`
	Port           int    `json:"port,omitempty"`
	Endpoint       string `json:"endpoint"`
}

func normalizeExternalMiddlewareType(raw string, port int) string {
	typ := strings.ToLower(strings.TrimSpace(raw))
	switch typ {
	case "postgres", "pgsql", "postgresql":
		return "postgresql"
	case "mysql":
		return "mysql"
	case "mariadb":
		return "mariadb"
	case "redis":
		return "redis"
	case "elasticsearch", "es":
		return "elasticsearch"
	case "opensearch":
		return "opensearch"
	case "mongo", "mongodb":
		return "mongodb"
	case "clickhouse":
		return "clickhouse"
	case "oracle":
		return "oracle"
	case "mssql", "sqlserver":
		return "sqlserver"
	case "tidb":
		return "tidb"
	case "oceanbase":
		return "oceanbase"
	case "opengauss":
		return "opengauss"
	case "kingbase":
		return "kingbase"
	case "dameng":
		return "dameng"
	case "rabbitmq", "amqp":
		return "rabbitmq"
	case "kafka":
		return "kafka"
	case "rocketmq":
		return "rocketmq"
	case "activemq":
		return "activemq"
	case "minio", "s3", "aws-s3":
		return "minio"
	}
	switch port {
	case 5432, 54321:
		return "postgresql"
	case 6379, 7000, 7001, 7002, 7003, 7004, 7005, 7006, 7007, 7008, 7009:
		return "redis"
	case 5672, 15672:
		return "rabbitmq"
	case 9200:
		return "elasticsearch"
	case 9000:
		return "minio"
	}
	if typ != "" {
		return typ
	}
	return "http"
}

func externalMiddlewareCategory(middlewareType string) string {
	switch middlewareType {
	case "redis":
		return "cache"
	case "rabbitmq", "kafka", "rocketmq", "activemq":
		return "messaging"
	case "elasticsearch", "opensearch":
		return "search"
	case "minio":
		return "storage"
	case "postgresql", "mysql", "mariadb", "mongodb", "clickhouse", "oracle", "sqlserver", "tidb", "oceanbase", "opengauss", "kingbase", "dameng":
		return "database"
	default:
		return "http"
	}
}

func ExternalMiddlewareLabel(middlewareType string) string {
	switch middlewareType {
	case "postgresql":
		return "PostgreSQL"
	case "mysql":
		return "MySQL"
	case "mariadb":
		return "MariaDB"
	case "redis":
		return "Redis"
	case "elasticsearch":
		return "Elasticsearch"
	case "opensearch":
		return "OpenSearch"
	case "mongodb":
		return "MongoDB"
	case "clickhouse":
		return "ClickHouse"
	case "oracle":
		return "Oracle"
	case "sqlserver":
		return "SQL Server"
	case "rabbitmq":
		return "RabbitMQ"
	case "kafka":
		return "Kafka"
	case "rocketmq":
		return "RocketMQ"
	case "activemq":
		return "ActiveMQ"
	case "minio":
		return "MinIO / S3"
	default:
		return "外部 HTTP"
	}
}

func isFilteredInternalPeerHost(host string, port int, middlewareType string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" || h == "unknown" || h == "localhost" || h == "ids-dev.ks.telewave.tech" {
		return true
	}
	if strings.HasPrefix(h, "172.20.") || strings.HasPrefix(h, "127.") {
		return true
	}
	// Filter Kubernetes in-cluster default/kubernetes API VIP (10.68.0.1 / 10.96.0.1 on 443/6443)
	if middlewareType == "http" && (port == 443 || port == 6443) && (h == "10.68.0.1" || h == "10.96.0.1" || h == "kubernetes" || h == "kubernetes.default" || strings.HasPrefix(h, "kubernetes.default.svc")) {
		return true
	}
	return false
}

// ParseExternalTopologyPeer parses a canonical virtual peer identity emitted by
// the signals collector ("<type>@<host>" or "<type>@<host>:<port>").
func ParseExternalTopologyPeer(raw string) (ExternalTopologyPeer, bool) {
	trimmed := strings.TrimSpace(raw)
	rawType, addr, ok := strings.Cut(trimmed, "@")
	if !ok || rawType == "" || addr == "" {
		return ExternalTopologyPeer{}, false
	}
	host, port := splitHostOptionalPort(addr)
	if host == "" {
		return ExternalTopologyPeer{}, false
	}
	mType := normalizeExternalMiddlewareType(rawType, port)
	if isFilteredInternalPeerHost(host, port, mType) {
		return ExternalTopologyPeer{}, false
	}
	// Redis collapses per-node ports on the same host to prevent Redis Cluster edge explosion.
	canonicalPort := port
	if mType == "redis" {
		canonicalPort = 0
	}
	endpoint := host
	canonical := mType + "@" + host
	if canonicalPort > 0 {
		endpoint = fmt.Sprintf("%s:%d", host, canonicalPort)
		canonical = fmt.Sprintf("%s@%s:%d", mType, host, canonicalPort)
	}
	label := ExternalMiddlewareLabel(mType)
	display := fmt.Sprintf("%s · %s", label, endpoint)
	return ExternalTopologyPeer{
		Canonical:      canonical,
		MiddlewareType: mType,
		Category:       externalMiddlewareCategory(mType),
		DisplayName:    display,
		Host:           host,
		Port:           canonicalPort,
		Endpoint:       endpoint,
	}, true
}

func splitHostOptionalPort(addr string) (string, int) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "", 0
	}
	if h, pStr, err := net.SplitHostPort(addr); err == nil {
		p, pErr := strconv.Atoi(pStr)
		if pErr == nil && p > 0 && p <= 65535 {
			return strings.Trim(h, "[]"), p
		}
		return strings.Trim(h, "[]"), 0
	}
	return strings.Trim(addr, "[]"), 0
}

func spanAttrString(attrs map[string]any, keys ...string) string {
	for _, k := range keys {
		switch v := attrs[k].(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		case int64:
			return strconv.FormatInt(v, 10)
		case float64:
			return strconv.FormatInt(int64(v), 10)
		}
	}
	return ""
}

func spanAttrPort(attrs map[string]any, keys ...string) int {
	raw := spanAttrString(attrs, keys...)
	if raw == "" {
		return 0
	}
	p, err := strconv.Atoi(raw)
	if err != nil || p <= 0 || p > 65535 {
		return 0
	}
	return p
}

// ExtractSpanExternalPeer applies the same normalization rules as OTel
// transform/graph_peers to extract a canonical external peer from a TraceSpan.
func ExtractSpanExternalPeer(span TraceSpan) (ExternalTopologyPeer, bool) {
	if span.Kind != "client" && span.Kind != "producer" {
		return ExternalTopologyPeer{}, false
	}
	if span.ResourceAttributes["ids.telemetry.role"] == "browser" {
		return ExternalTopologyPeer{}, false
	}
	attrs := span.Attributes
	if target := spanAttrString(attrs, "opshub.peer.target"); target != "" {
		return ParseExternalTopologyPeer(target)
	}
	host := spanAttrString(attrs, "server.address", "net.peer.name", "network.peer.address", "net.sock.peer.addr", "net.peer.ip")
	port := spanAttrPort(attrs, "server.port", "net.peer.port", "network.peer.port", "net.sock.peer.port")
	if host == "" || port == 0 {
		for _, uKey := range []string{"db.connection_string", "url.full", "http.url"} {
			rawURL := spanAttrString(attrs, uKey)
			if rawURL == "" || !strings.Contains(rawURL, "://") {
				continue
			}
			parsed, err := url.Parse(rawURL)
			if err != nil || parsed.Host == "" {
				continue
			}
			uHost, uPort := splitHostOptionalPort(parsed.Host)
			if host == "" && uHost != "" {
				host = uHost
			}
			if port == 0 && uPort > 0 {
				port = uPort
			}
			if host != "" {
				break
			}
		}
	}
	if host == "" {
		return ExternalTopologyPeer{}, false
	}
	rawType := spanAttrString(attrs, "db.system", "messaging.system")
	if rawType == "" {
		if spanAttrString(attrs, "rpc.system") == "aws-api" || strings.EqualFold(spanAttrString(attrs, "aws.service"), "s3") {
			rawType = "minio"
		}
	}
	mType := normalizeExternalMiddlewareType(rawType, port)
	if isFilteredInternalPeerHost(host, port, mType) {
		return ExternalTopologyPeer{}, false
	}
	rawCanonical := mType + "@" + host
	if port > 0 && mType != "redis" {
		rawCanonical = fmt.Sprintf("%s@%s:%d", mType, host, port)
	}
	return ParseExternalTopologyPeer(rawCanonical)
}
