package availabilityprobe

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

func AgentOnly(t string) bool { return t == "docker" || t == "system_service" || t == "pm2" }
func Passive(t string) bool   { return t == "push" || t == "manual" || t == "group" }
func NeedsExtendedAgent(c Config) bool {
	return Extended(c.Type) || len(c.Options.Conditions) > 0 || c.Options.SQLQuery != "" || c.Options.ProxyURL != "" || c.Options.OAuthURL != "" || c.AuthMethod == "x509" || c.Options.RabbitMode == "health" || len(c.Options.RabbitNodes) > 0 || c.Options.Invert || c.Options.MaxRedirects != nil
}
func Extended(t string) bool {
	return !strings.Contains("|http|http_keyword|http_json|ping|tcp|dns|push|websocket|mysql|postgres|redis|kafka|kafka_lag|rabbitmq|rabbitmq_queue|", "|"+t+"|")
}
func validateLocalType(c *Config) error {
	switch c.Type {
	case "docker", "system_service", "pm2":
		if !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.@:\\ -]{0,199}$`).MatchString(c.Target) {
			return errors.New("容器、服务或进程名称不合法")
		}
	case "group":
		if len(c.Options.MemberIDs) > 100 {
			return errors.New("聚合分组选择 1～100 项监控")
		}
	case "manual":
		if c.Options.ManualStatus != "normal" && c.Options.ManualStatus != "abnormal" {
			return errors.New("请选择人工设置的状态")
		}
	default:
		return errors.New("不支持此检测类型")
	}
	return nil
}
func validateOptions(c *Config) error {
	o := &c.Options
	if Passive(c.Type) && o.Invert {
		return errors.New("此类型不支持反向检测")
	}
	if o.ProxyURL != "" && !strings.Contains("|http|http_keyword|http_json|websocket|rabbitmq|rabbitmq_queue|", "|"+c.Type+"|") {
		return errors.New("此类型不支持独立 HTTP/SOCKS 代理")
	}
	if len(o.OAuthURL) > 2048 || len(o.OAuthScope) > 500 || len(o.OAuthAudience) > 500 || len(o.SFTPPath) > 2048 || len(o.GRPCProto) > 65536 || len(o.MongoCommand) > 16384 || len(o.BrowserSelector) > 500 || len(o.ManualReason) > 300 {
		return errors.New("检测参数超出长度限制")
	}
	if o.OAuthURL != "" {
		u, e := url.Parse(o.OAuthURL)
		if e != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
			return errors.New("OAuth2 令牌地址无效")
		}
	}
	if o.Compare {
		if err := validateCondition(Condition{Operator: o.Operator, Expected: o.Expected}); err != nil {
			return err
		}
	}
	if o.RetryInterval < 0 || o.RetryInterval > 86400 {
		return errors.New("失败重试间隔为 0～86400 秒")
	}
	if o.MaxRedirects != nil && (*o.MaxRedirects < 0 || *o.MaxRedirects > 20) {
		return errors.New("重定向次数为 0～20")
	}
	if len(o.Conditions) > 20 || (o.ConditionMode != "" && o.ConditionMode != "all" && o.ConditionMode != "any") {
		return errors.New("比较条件最多 20 条，组合方式为全部或任意")
	}
	for _, v := range o.Conditions {
		if err := validateCondition(v); err != nil {
			return err
		}
	}
	if o.ProxyURL != "" {
		u, e := url.Parse(o.ProxyURL)
		if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || !strings.Contains("|http|https|socks5|socks5h|", "|"+u.Scheme+"|") {
			return errors.New("代理地址使用 http/https/socks5，认证请绑定凭据")
		}
	}
	if o.ProxyCredentialID != 0 && o.ProxyURL == "" {
		return errors.New("代理凭据需要同时配置代理地址")
	}
	switch c.Type {
	case "ntp":
		if o.NTPMaxDispersion == 0 {
			o.NTPMaxDispersion = 500
		}
		if o.NTPMaxDispersion < 0 || o.NTPMaxDispersion > 86400000 {
			return errors.New("NTP 根离散度阈值无效")
		}
		if o.NTPMaxOffset == 0 {
			o.NTPMaxOffset = 1000
		}
		if o.NTPMaxStratum == 0 {
			o.NTPMaxStratum = 16
		}
		if o.NTPMaxOffset < 0 || o.NTPMaxOffset > 86400000 || o.NTPMaxStratum < 1 || o.NTPMaxStratum > 16 {
			return errors.New("NTP 偏差或层级阈值不合法")
		}
	case "smtp":
		if o.SMTPMode == "" {
			o.SMTPMode = "starttls"
		}
		if !strings.Contains("|plain|starttls|tls|", "|"+o.SMTPMode+"|") {
			return errors.New("SMTP 连接方式无效")
		}
	case "mqtt":
		if o.MQTTMode == "" {
			o.MQTTMode = "connect"
		}
		if o.MQTTMode != "connect" && o.MQTTMode != "message" {
			return errors.New("MQTT 检测方式无效")
		}
		if o.MQTTMode == "message" && o.Topic == "" {
			return errors.New("请填写 MQTT 订阅主题")
		}
	case "snmp":
		if o.SNMPVersion == "" {
			o.SNMPVersion = "2c"
		}
		if !strings.Contains("|1|2c|3|", "|"+o.SNMPVersion+"|") {
			return errors.New("SNMP 版本无效")
		}
		if !regexp.MustCompile(`^\.?[0-9]+(\.[0-9]+){1,63}$`).MatchString(o.SNMPOID) {
			return errors.New("请填写数字形式的 SNMP OID")
		}
		if o.SNMPLevel == "" {
			o.SNMPLevel = "authPriv"
		}
		if !strings.Contains("|noAuthNoPriv|authNoPriv|authPriv|", "|"+o.SNMPLevel+"|") {
			return errors.New("SNMPv3 安全级别无效")
		}
		if o.SNMPAuth == "" {
			o.SNMPAuth = "SHA"
		}
		if o.SNMPPrivacy == "" {
			o.SNMPPrivacy = "AES"
		}
		if !strings.Contains("|MD5|SHA|SHA256|SHA512|", "|"+o.SNMPAuth+"|") || !strings.Contains("|DES|AES|AES256|", "|"+o.SNMPPrivacy+"|") {
			return errors.New("SNMPv3 认证或加密算法无效")
		}
	case "rabbitmq":
		if o.RabbitMode != "" && o.RabbitMode != "overview" && o.RabbitMode != "health" {
			return errors.New("RabbitMQ 检测模式无效")
		}
		if len(o.RabbitNodes) > 10 {
			return errors.New("RabbitMQ 节点最多 10 个")
		}
		for _, n := range o.RabbitNodes {
			u, e := url.Parse(n)
			if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
				return errors.New("RabbitMQ 节点地址无效")
			}
		}
	case "mysql", "postgres", "sqlserver", "oracle":
		if o.SQLQuery != "" {
			if err := ValidateReadQuery(o.SQLQuery); err != nil {
				return err
			}
		}
	case "mongodb":
		if o.MongoCommand != "" {
			var m map[string]any
			if json.Unmarshal([]byte(o.MongoCommand), &m) != nil || len(m) == 0 {
				return errors.New("MongoDB 检测命令应为 JSON")
			}
			allowed := false
			for _, key := range []string{"ping", "hello", "serverStatus", "dbStats", "connectionStatus"} {
				if _, ok := m[key]; ok {
					allowed = true
				}
			}
			if !allowed {
				return errors.New("MongoDB 仅支持 ping、hello、serverStatus、dbStats、connectionStatus 只读命令")
			}
		}
	case "kafka_producer":
		if o.Topic == "" {
			return errors.New("请指定检测专用 Topic")
		}
	case "grpc":
		if o.GRPCService == "" || o.GRPCMethod == "" || o.GRPCProto == "" {
			return errors.New("请填写 gRPC 服务、方法及 Protobuf 定义")
		}
	}
	return nil
}
func validateCondition(v Condition) error {
	if len(v.Pointer) > 500 || len(v.Expected) > 4096 || (v.Pointer != "" && !strings.HasPrefix(v.Pointer, "/")) {
		return errors.New("比较字段或期望值无效")
	}
	if !strings.Contains("|eq|ne|gt|gte|lt|lte|exists|contains|not_contains|", "|"+v.Operator+"|") {
		return errors.New("比较操作无效")
	}
	if strings.Contains("|gt|gte|lt|lte|", "|"+v.Operator+"|") {
		if n, e := strconv.ParseFloat(v.Expected, 64); e != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return errors.New("数值条件需要数值期望值")
		}
	}
	return nil
}

// A deliberately small read-only grammar; the credential should also be read-only.
// No comments, multiple statements, data-changing CTEs or SELECT INTO/file output.
func ValidateReadQuery(raw string) error {
	s := strings.TrimSpace(raw)
	upper := strings.ToUpper(s)
	if !strings.HasPrefix(upper, "SELECT ") && !strings.HasPrefix(upper, "SELECT\n") && !strings.HasPrefix(upper, "SELECT\t") {
		return errors.New("检测 SQL 仅支持单条 SELECT 查询")
	}
	if strings.ContainsAny(s, ";\x00") || strings.Contains(s, "--") || strings.Contains(s, "/*") || regexp.MustCompile(`(?i)\b(INTO|OUTFILE|DUMPFILE|UPDATE|DELETE|INSERT|MERGE|COPY|CALL|EXEC|FOR\s+UPDATE|LOCK|SLEEP|BENCHMARK|PG_SLEEP|NEXTVAL|SETVAL|DBMS_LOCK|DBMS_PIPE|UTL_HTTP|Dblink)\b`).MatchString(s) {
		return errors.New("检测 SQL 包含不支持的语句或操作")
	}
	return nil
}
func scalarResult(v any, c Config, message string) Result {
	if b, ok := v.([]byte); ok {
		v = string(b)
	}
	observed := ObservedText(v)
	r := Result{Status: "normal", Message: message, Observed: observed}
	if n, e := strconv.ParseFloat(fmt.Sprint(v), 64); e == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
		r.Value = &n
	}
	if c.Options.Compare && !ScalarMatches(v, c.Options.Operator, c.Options.Expected) {
		r.Status = "abnormal"
		r.Message = "检测值不符合条件"
	}
	return r
}
func ScalarMatches(v any, op, expected string) bool {
	if op == "contains" {
		return strings.Contains(fmt.Sprint(v), expected)
	}
	if op == "not_contains" {
		return !strings.Contains(fmt.Sprint(v), expected)
	}
	b, e := json.Marshal(v)
	if e != nil {
		return false
	}
	return JSONMatches(b, Options{Operator: op, Expected: expected})
}
func MatchConditions(body []byte, o Options) bool {
	if len(o.Conditions) == 0 {
		return JSONMatches(body, o)
	}
	for _, c := range o.Conditions {
		v, exists := JSONObserved(body, Options{JSONPointer: c.Pointer})
		ok := exists && (c.Operator == "exists" || ScalarMatches(v, c.Operator, c.Expected))
		if o.ConditionMode == "any" && ok {
			return true
		}
		if o.ConditionMode != "any" && !ok {
			return false
		}
	}
	return o.ConditionMode != "any"
}
