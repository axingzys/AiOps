package availabilityprobe

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const Path = "/api/v1/availability/probe"
const MaxBody = 2 << 20

type Options struct {
	Keyword           string      `json:"keyword"`
	InvertKeyword     bool        `json:"invertKeyword"`
	JSONPointer       string      `json:"jsonPointer"`
	Operator          string      `json:"operator"`
	Expected          string      `json:"expected"`
	DNSRecord         string      `json:"dnsRecord"`
	DNSResolver       string      `json:"dnsResolver"`
	DNSExpected       string      `json:"dnsExpected"`
	Database          string      `json:"database"`
	TLSEnabled        bool        `json:"tlsEnabled"`
	Topic             string      `json:"topic"`
	ConsumerGroup     string      `json:"consumerGroup"`
	VHost             string      `json:"vhost"`
	Queue             string      `json:"queue"`
	MaxLag            int64       `json:"maxLag"`
	RetryInterval     int         `json:"retryInterval,omitempty"`
	Invert            bool        `json:"invert,omitempty"`
	MaxRedirects      *int        `json:"maxRedirects,omitempty"`
	ProxyURL          string      `json:"proxyUrl,omitempty"`
	ProxyCredentialID uint        `json:"proxyCredentialId,omitempty"`
	OAuthURL          string      `json:"oauthUrl,omitempty"`
	OAuthScope        string      `json:"oauthScope,omitempty"`
	OAuthAudience     string      `json:"oauthAudience,omitempty"`
	Conditions        []Condition `json:"conditions,omitempty"`
	ConditionMode     string      `json:"conditionMode,omitempty"`
	NTPMaxOffset      float64     `json:"ntpMaxOffset,omitempty"`
	NTPMaxStratum     int         `json:"ntpMaxStratum,omitempty"`
	NTPMaxDispersion  float64     `json:"ntpMaxDispersion,omitempty"`
	SFTPPath          string      `json:"sftpPath,omitempty"`
	SSHHostKey        string      `json:"sshHostKey,omitempty"`
	SMTPMode          string      `json:"smtpMode,omitempty"`
	MQTTMode          string      `json:"mqttMode,omitempty"`
	SNMPVersion       string      `json:"snmpVersion,omitempty"`
	SNMPOID           string      `json:"snmpOid,omitempty"`
	SNMPLevel         string      `json:"snmpLevel,omitempty"`
	SNMPAuth          string      `json:"snmpAuth,omitempty"`
	SNMPPrivacy       string      `json:"snmpPrivacy,omitempty"`
	SNMPContext       string      `json:"snmpContext,omitempty"`
	Compare           bool        `json:"compare,omitempty"`
	RabbitMode        string      `json:"rabbitMode,omitempty"`
	RabbitNodes       []string    `json:"rabbitNodes,omitempty"`
	SQLQuery          string      `json:"sqlQuery,omitempty"`
	MongoCommand      string      `json:"mongoCommand,omitempty"`
	GRPCService       string      `json:"grpcService,omitempty"`
	GRPCMethod        string      `json:"grpcMethod,omitempty"`
	GRPCProto         string      `json:"grpcProto,omitempty"`
	BrowserSelector   string      `json:"browserSelector,omitempty"`
	MemberIDs         []uint      `json:"memberIds,omitempty"`
	ManualStatus      string      `json:"manualStatus,omitempty"`
	ManualReason      string      `json:"manualReason,omitempty"`
}
type Condition struct {
	Pointer  string `json:"pointer"`
	Operator string `json:"operator"`
	Expected string `json:"expected"`
}
type Request struct {
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}
type Config struct {
	// Server controls are never accepted from or sent to a remote probe node.
	DialContext       DialContextFunc `json:"-"`
	RestrictRedirects bool            `json:"-"`
	ServerName        string          `json:"-"`
	LocalExecution    bool            `json:"-"`
	Type              string          `json:"type"`
	Target            string          `json:"target"`
	Timeout           int             `json:"timeout"`
	Method            string          `json:"method"`
	AcceptedCodes     string          `json:"acceptedCodes"`
	VerifyTLS         bool            `json:"verifyTLS"`
	ResponseThreshold int             `json:"responseThreshold"`
	Options           Options         `json:"options"`
	Request           Request         `json:"request"`
	AuthMethod        string          `json:"authMethod,omitempty"`
	Username          string          `json:"username,omitempty"`
	Password          string          `json:"password,omitempty"`
	PrivateKey        string          `json:"privateKey,omitempty"`
	Passphrase        string          `json:"passphrase,omitempty"`
	ProxyUsername     string          `json:"proxyUsername,omitempty"`
	ProxyPassword     string          `json:"proxyPassword,omitempty"`
}
type Result struct {
	Observed string     `json:"observed"`
	Status   string     `json:"status"`
	Latency  *float64   `json:"responseTime"`
	Code     int        `json:"statusCode"`
	Message  string     `json:"message"`
	Expiry   *time.Time `json:"sslExpiry"`
	Value    *float64   `json:"value"`
}

func IsHTTP(t string) bool {
	return t == "http" || t == "http_keyword" || t == "http_json" || t == "rabbitmq" || t == "rabbitmq_queue"
}
func HasRequest(t string) bool {
	return IsHTTP(t) || t == "websocket" || t == "grpc" || t == "kafka_producer" || t == "browser"
}
func Hostname(h string) bool {
	if net.ParseIP(h) != nil {
		return true
	}
	if h == "" || len(h) > 253 {
		return false
	}
	for _, c := range h {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
func Validate(c *Config) error {
	if c.Timeout < 1 || c.Timeout > 120 {
		return errors.New("超时应为 1～120 秒")
	}
	if len(c.Request.Body) > 1<<20 || len(c.Request.Headers) > 50 {
		return errors.New("请求配置过大")
	}
	for k, v := range c.Request.Headers {
		if k == "" || len(k) > 256 || len(v) > 8192 || strings.ContainsAny(v, "\r\n") {
			return errors.New("请求头无效")
		}
		for _, r := range k {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", r)) {
				return errors.New("请求头无效")
			}
		}
	}
	o := &c.Options
	if err := validateOptions(c); err != nil {
		return err
	}
	if len(o.Keyword) > 4096 || len(o.JSONPointer) > 500 || len(o.Expected) > 4096 || len(o.Database) > 100 || len(o.Topic) > 249 || len(o.ConsumerGroup) > 249 || len(o.Queue) > 255 || len(o.VHost) > 255 || o.MaxLag < 0 {
		return errors.New("检测条件长度或积压阈值不合法")
	}
	switch c.Type {
	case "http", "http_keyword", "http_json", "websocket", "rabbitmq", "rabbitmq_queue", "browser":
		u, e := url.Parse(c.Target)
		if e != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
			return errors.New("地址不合法，认证请绑定凭据")
		}
		if c.Type == "websocket" {
			if u.Scheme != "ws" && u.Scheme != "wss" {
				return errors.New("WebSocket 地址必须使用 ws 或 wss")
			}
		} else if u.Scheme != "http" && u.Scheme != "https" {
			return errors.New("请输入完整 HTTP/HTTPS 地址")
		}
		if c.Method == "" {
			c.Method = "GET"
		}
		c.Method = strings.ToUpper(c.Method)
		if !strings.Contains("|GET|HEAD|POST|PUT|PATCH|DELETE|OPTIONS|", "|"+c.Method+"|") {
			return errors.New("不支持此请求方法")
		}
		if c.AcceptedCodes == "" {
			c.AcceptedCodes = "200-399"
		}
		if _, e := CodeRanges(c.AcceptedCodes); e != nil {
			return e
		}
		if c.Type == "http_keyword" && c.Method == "HEAD" {
			return errors.New("关键词检测不能使用 HEAD")
		}
		if c.Type == "http_keyword" && o.Keyword == "" {
			return errors.New("请填写响应关键词")
		}
		if c.Type == "http_json" {
			if o.JSONPointer != "" && !strings.HasPrefix(o.JSONPointer, "/") {
				return errors.New("JSON 字段使用 /data/status 形式的 JSON Pointer")
			}
			for i := 0; i < len(o.JSONPointer); i++ {
				if o.JSONPointer[i] == '~' && (i+1 >= len(o.JSONPointer) || (o.JSONPointer[i+1] != '0' && o.JSONPointer[i+1] != '1')) {
					return errors.New("JSON Pointer 转义无效")
				}
			}
			if o.Operator == "" {
				o.Operator = "eq"
			}
			if !strings.Contains("|eq|ne|gt|gte|lt|lte|exists|", "|"+o.Operator+"|") {
				return errors.New("JSON 比较条件无效")
			}
			if strings.Contains("|gt|gte|lt|lte|", "|"+o.Operator+"|") {
				if _, e := strconv.ParseFloat(o.Expected, 64); e != nil {
					return errors.New("数值比较需要数值期望值")
				}
			}
			if c.Method == "HEAD" {
				return errors.New("JSON 检测不能使用 HEAD")
			}
		}
		if c.Type == "rabbitmq_queue" && o.Queue == "" {
			return errors.New("请填写队列名称")
		}
	case "tcp", "mysql", "postgres", "redis", "kafka", "kafka_lag", "kafka_producer", "ntp", "sftp", "smtp", "mqtt", "snmp", "sqlserver", "mongodb", "oracle", "grpc":
		host, p, e := net.SplitHostPort(c.Target)
		n, err := strconv.Atoi(p)
		if e != nil || err != nil || n < 1 || n > 65535 || !Hostname(host) {
			return errors.New("目标格式为主机:端口，IPv6 使用 [地址]:端口")
		}
		if c.Type == "redis" && o.Database != "" {
			n, e := strconv.Atoi(o.Database)
			if e != nil || n < 0 || n > 2147483647 {
				return errors.New("Redis 数据库编号无效")
			}
		}
		if c.Type == "kafka_lag" && (o.Topic == "" || o.ConsumerGroup == "") {
			return errors.New("消费积压检测需要主题和消费组")
		}
	case "ping", "dns":
		if !Hostname(c.Target) {
			return errors.New("目标应为 IP 或主机名")
		}
		if c.Type == "dns" {
			o.DNSRecord = strings.ToUpper(o.DNSRecord)
			if o.DNSRecord == "" {
				o.DNSRecord = "A"
			}
			if !strings.Contains("|A|AAAA|CNAME|MX|TXT|NS|", "|"+o.DNSRecord+"|") {
				return errors.New("不支持此 DNS 记录类型")
			}
			if o.DNSResolver != "" {
				h, p, e := net.SplitHostPort(o.DNSResolver)
				n, err := strconv.Atoi(p)
				if e != nil || err != nil || n < 1 || n > 65535 || !Hostname(h) {
					return errors.New("DNS 服务器格式为主机:端口")
				}
			}
			if len(o.DNSExpected) > 500 {
				return errors.New("DNS 期望记录过长")
			}
		}
	case "push":
		if len(c.Target) > 200 {
			return errors.New("心跳标识过长")
		}
	default:
		if err := validateLocalType(c); err != nil {
			return err
		}
	}
	return nil
}
func CodeRanges(raw string) ([][2]int, error) {
	out := [][2]int{}
	for _, part := range strings.Split(raw, ",") {
		p := strings.Split(strings.TrimSpace(part), "-")
		if len(p) < 1 || len(p) > 2 {
			return nil, errors.New("允许状态码格式无效")
		}
		lo, e := strconv.Atoi(p[0])
		hi := lo
		if len(p) == 2 {
			hi, _ = strconv.Atoi(p[1])
		}
		if e != nil || lo < 100 || hi > 599 || hi < lo {
			return nil, errors.New("允许状态码格式无效")
		}
		out = append(out, [2]int{lo, hi})
	}
	return out, nil
}
func CodeAllowed(code int, raw string) bool {
	rs, e := CodeRanges(raw)
	if e != nil {
		return false
	}
	for _, r := range rs {
		if code >= r[0] && code <= r[1] {
			return true
		}
	}
	return false
}
func JSONObserved(body []byte, o Options) (any, bool) {
	var v any
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.UseNumber()
	if !json.Valid(body) || decoder.Decode(&v) != nil {
		return nil, false
	}
	if o.JSONPointer != "" {
		for _, p := range strings.Split(strings.TrimPrefix(o.JSONPointer, "/"), "/") {
			p = strings.ReplaceAll(strings.ReplaceAll(p, "~1", "/"), "~0", "~")
			switch node := v.(type) {
			case map[string]any:
				var ok bool
				v, ok = node[p]
				if !ok {
					return nil, false
				}
			case []any:
				i, e := strconv.Atoi(p)
				if e != nil || i < 0 || i >= len(node) {
					return nil, false
				}
				v = node[i]
			default:
				return nil, false
			}
		}
	}
	return v, true
}
func JSONMatches(body []byte, o Options) bool {
	v, ok := JSONObserved(body, o)
	if !ok {
		return false
	}

	if o.Operator == "exists" {
		return true
	}
	text := ""
	switch x := v.(type) {
	case string:
		text = x
	default:
		b, _ := json.Marshal(x)
		text = string(b)
	}
	if o.Operator == "eq" || o.Operator == "" {
		return text == o.Expected
	}
	if o.Operator == "ne" {
		return text != o.Expected
	}
	a, e := strconv.ParseFloat(text, 64)
	b, err := strconv.ParseFloat(o.Expected, 64)
	if e != nil || err != nil {
		return false
	}
	switch o.Operator {
	case "gt":
		return a > b
	case "gte":
		return a >= b
	case "lt":
		return a < b
	case "lte":
		return a <= b
	}
	return false
}

func ObservedText(v any) string {
	var text string
	switch x := v.(type) {
	case string:
		text = x
	default:
		raw, _ := json.Marshal(x)
		text = string(raw)
	}
	runes := []rune(text)
	if len(runes) > 100 {
		runes = runes[:100]
	}
	return string(runes)
}

// DialContextFunc implements the dial interfaces used by the probe clients.
type DialContextFunc func(context.Context, string, string) (net.Conn, error)

func (fn DialContextFunc) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	return fn(ctx, network, address)
}

func (c Config) dialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if c.DialContext != nil {
		return c.DialContext(ctx, network, address)
	}
	return (&net.Dialer{}).DialContext(ctx, network, address)
}
