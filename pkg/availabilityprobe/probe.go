package availabilityprobe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/miekg/dns"
)

func Run(parent context.Context, c Config) Result {
	if err := Validate(&c); err != nil {
		return Result{Status: "unknown", Message: "检测配置无效"}
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(c.Timeout)*time.Second)
	defer cancel()
	started := time.Now()
	r := Result{Status: "abnormal", Message: "连接失败或请求超时"}
	switch c.Type {
	case "http", "http_keyword", "http_json", "rabbitmq", "rabbitmq_queue":
		if c.Type == "rabbitmq" && len(c.Options.RabbitNodes) > 0 {
			r = rabbitNodesProbe(ctx, c)
		} else {
			r = httpProbe(ctx, c)
		}
	case "tcp":
		conn, e := c.dialContext(ctx, "tcp", c.Target)
		if e == nil {
			conn.Close()
			r = Result{Status: "normal", Message: "TCP 连接成功"}
		}
	case "ping":
		r = ping(ctx, c.Target)
	case "dns":
		r = dnsProbe(ctx, c)
	case "websocket":
		r = websocketProbe(ctx, c)
	case "mysql", "postgres", "redis", "kafka", "kafka_lag", "kafka_producer", "sqlserver", "oracle", "mongodb":
		r = databaseProbe(ctx, c)
	case "ntp":
		r = ntpProbe(ctx, c)
	case "sftp":
		r = sftpProbe(ctx, c)
	case "smtp":
		r = smtpProbe(ctx, c)
	case "mqtt":
		r = mqttProbe(ctx, c)
	case "snmp":
		r = snmpProbe(ctx, c)
	case "grpc":
		r = grpcProbe(ctx, c)
	case "browser":
		r = browserProbe(ctx, c)
	case "docker", "system_service", "pm2":
		if !c.LocalExecution {
			return Result{Status: "unknown", Message: "此类型需要在所选主机 Agent 执行"}
		}
		r = localProbe(ctx, c)
	default:
		return Result{Status: "unknown", Message: "此类型不支持主动探测"}
	}
	if c.Options.Invert && (r.Status == "normal" || r.Status == "abnormal") {
		if r.Status == "normal" {
			r.Status = "abnormal"
			r.Message = "反向检测：目标仍可用"
		} else {
			r.Status = "normal"
			r.Message = "反向检测：目标不可用，符合条件"
		}
	}
	if r.Status == "normal" {
		ms := float64(time.Since(started).Microseconds()) / 1000
		if r.Latency == nil {
			r.Latency = &ms
		}
		if c.ResponseThreshold > 0 && *r.Latency > float64(c.ResponseThreshold) {
			r.Status = "abnormal"
			r.Message = "响应时间超过设定阈值"
		}
	}
	return r
}
func requestHeaders(c Config) http.Header {
	h := make(http.Header)
	for k, v := range c.Request.Headers {
		h.Set(k, v)
	}
	if h.Get("User-Agent") == "" {
		h.Set("User-Agent", "OpsHub-Availability/2.0")
	}
	if c.AuthMethod == "bearer" {
		h.Set("Authorization", "Bearer "+c.Password)
	}
	return h
}
func httpProbe(ctx context.Context, c Config) Result {
	target := c.Target
	if c.Type == "rabbitmq" || c.Type == "rabbitmq_queue" {
		u, _ := url.Parse(target)
		u.RawQuery = ""
		base := strings.TrimRight(u.Path, "/")
		if c.Type == "rabbitmq" {
			u.Path = base + "/api/overview"
			if c.Options.RabbitMode == "health" {
				u.Path = base + "/api/health/checks/alarms"
			}
			u.RawPath = ""
		} else {
			vh := c.Options.VHost
			if vh == "" {
				vh = "/"
			}
			u.RawPath = strings.TrimRight(u.EscapedPath(), "/") + "/api/queues/" + url.PathEscape(vh) + "/" + url.PathEscape(c.Options.Queue)
			u.Path, _ = url.PathUnescape(u.RawPath)
		}
		target = u.String()
		c.Method = "GET"
	}
	req, e := http.NewRequestWithContext(ctx, c.Method, target, strings.NewReader(c.Request.Body))
	if e != nil {
		return Result{Status: "unknown", Message: "请求配置无效"}
	}
	req.Header = requestHeaders(c)
	if c.AuthMethod == "basic" || ((c.Type == "rabbitmq" || c.Type == "rabbitmq_queue") && c.Username != "") {
		req.SetBasicAuth(c.Username, c.Password)
	}
	transport, e := probeTransport(ctx, c)
	if e != nil {
		return Result{Status: "unknown", Message: "代理或 TLS 凭据配置无效"}
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		limit := 10
		if c.Options.MaxRedirects != nil {
			limit = *c.Options.MaxRedirects
		}
		if len(via) > limit {
			return http.ErrUseLastResponse
		}
		if c.DialContext != nil && next.URL.User != nil {
			return http.ErrUseLastResponse
		}
		if len(via) > 0 && (!strings.EqualFold(next.URL.Scheme, via[0].URL.Scheme) || !strings.EqualFold(next.URL.Host, via[0].URL.Host)) {
			if c.RestrictRedirects {
				return errors.New("cross-origin probe redirect rejected")
			}
			if next.Method != "GET" && next.Method != "HEAD" {
				return http.ErrUseLastResponse
			}
			next.Header = make(http.Header)
			next.Header.Set("User-Agent", "OpsHub-Availability/2.0")
		}
		return nil
	}}
	if e = applyHTTPAuth(ctx, req, c, transport); e != nil {
		return Result{Status: "unknown", Message: "认证令牌获取失败或凭据无效"}
	}
	started := time.Now()
	resp, e := client.Do(req)
	if e != nil {
		return Result{Status: "abnormal", Message: "HTTP 连接失败或请求超时"}
	}
	defer resp.Body.Close()
	ms := float64(time.Since(started).Microseconds()) / 1000
	r := Result{Status: "normal", Message: "HTTP 检查通过", Code: resp.StatusCode, Latency: &ms}
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		r.Expiry = &resp.TLS.PeerCertificates[0].NotAfter
	}
	if !CodeAllowed(resp.StatusCode, c.AcceptedCodes) || (c.Type == "rabbitmq" && c.Options.RabbitMode == "health" && resp.StatusCode != 200) {
		r.Status = "abnormal"
		r.Message = "HTTP 状态码不符合条件"
		return r
	}
	if c.Type == "http" {
		return r
	} // Header-only checks must not wait for streaming bodies.
	body, e := io.ReadAll(io.LimitReader(resp.Body, MaxBody+1))
	if e != nil || len(body) > MaxBody {
		r.Status = "abnormal"
		r.Message = "响应体读取失败或超过 2 MB"
		return r
	}
	switch c.Type {
	case "http_keyword":
		if strings.Contains(string(body), c.Options.Keyword) == c.Options.InvertKeyword {
			r.Status = "abnormal"
			r.Message = "响应关键词不符合条件"
			r.Observed = "未匹配"
		} else {
			r.Message = "响应关键词符合条件"
			r.Observed = "匹配"
		}
	case "http_json":
		observedOptions := c.Options
		if len(c.Options.Conditions) > 0 {
			observedOptions.JSONPointer = c.Options.Conditions[0].Pointer
		}
		if observed, ok := JSONObserved(body, observedOptions); ok {
			r.Observed = ObservedText(observed)
		}
		if (len(c.Options.Conditions) > 0 && !MatchConditions(body, c.Options)) || (len(c.Options.Conditions) == 0 && !JSONMatches(body, c.Options)) {
			r.Status = "abnormal"
			r.Message = "JSON 字段不符合条件"
		} else {
			r.Message = "JSON 字段符合条件"
		}
	case "rabbitmq", "rabbitmq_queue":
		var v map[string]json.RawMessage
		if json.Unmarshal(body, &v) != nil {
			r.Status = "abnormal"
			r.Message = "RabbitMQ 管理接口返回无效"
			return r
		}
		r.Message = "RabbitMQ 管理接口正常"
		if c.Type == "rabbitmq" {
			if _, ok := v["rabbitmq_version"]; !ok && c.Options.RabbitMode != "health" {
				r.Status = "abnormal"
				r.Message = "RabbitMQ 管理接口返回无效"
			}
			if c.Options.RabbitMode == "health" {
				if resp.StatusCode != http.StatusOK {
					return Result{Status: "abnormal", Message: "RabbitMQ 集群存在健康告警", Code: resp.StatusCode, Latency: &ms}
				}
				r.Message = "RabbitMQ 集群无健康告警"
				r.Observed = "集群健康"
			}
		} else {
			var n int64
			if raw, ok := v["messages"]; !ok || json.Unmarshal(raw, &n) != nil {
				r.Status = "abnormal"
				r.Message = "未返回有效队列积压数据"
				return r
			}
			value := float64(n)
			r.Value = &value
			r.Message = fmt.Sprintf("队列积压 %d 条，阈值 %d 条", n, c.Options.MaxLag)
			if n > c.Options.MaxLag {
				r.Status = "abnormal"
			}
		}
	}
	return r
}
func dnsProbe(ctx context.Context, c Config) Result {
	resolver := c.Options.DNSResolver
	if resolver == "" {
		return systemDNSProbe(ctx, c)
	}
	msg := new(dns.Msg)
	msg.SetQuestion(dns.Fqdn(c.Target), dns.StringToType[c.Options.DNSRecord])
	client := &dns.Client{Timeout: time.Duration(c.Timeout) * time.Second}
	reply, _, e := client.ExchangeContext(ctx, msg, resolver)
	if e == nil && reply.Truncated {
		client.Net = "tcp"
		reply, _, e = client.ExchangeContext(ctx, msg, resolver)
	}
	if e != nil || reply.Rcode != dns.RcodeSuccess {
		return Result{Status: "abnormal", Message: "DNS 查询失败"}
	}
	values := []string{}
	for _, a := range reply.Answer {
		if a.Header().Rrtype != dns.StringToType[c.Options.DNSRecord] {
			continue
		}
		switch v := a.(type) {
		case *dns.A:
			values = append(values, v.A.String())
		case *dns.AAAA:
			values = append(values, v.AAAA.String())
		case *dns.CNAME:
			values = append(values, strings.TrimSuffix(v.Target, "."))
		case *dns.MX:
			values = append(values, strings.TrimSuffix(v.Mx, "."))
		case *dns.NS:
			values = append(values, strings.TrimSuffix(v.Ns, "."))
		case *dns.TXT:
			values = append(values, strings.Join(v.Txt, ""))
		}
	}
	return dnsResult(values, c.Options)
}
func systemDNSProbe(ctx context.Context, c Config) Result {
	values := []string{}
	var err error
	switch c.Options.DNSRecord {
	case "A", "AAAA":
		network := "ip4"
		if c.Options.DNSRecord == "AAAA" {
			network = "ip6"
		}
		var ips []net.IP
		ips, err = net.DefaultResolver.LookupIP(ctx, network, c.Target)
		for _, v := range ips {
			values = append(values, v.String())
		}
	case "CNAME":
		var cname string
		cname, err = net.DefaultResolver.LookupCNAME(ctx, c.Target)
		if !strings.EqualFold(strings.TrimSuffix(cname, "."), strings.TrimSuffix(c.Target, ".")) {
			values = append(values, strings.TrimSuffix(cname, "."))
		}
	case "TXT":
		values, err = net.DefaultResolver.LookupTXT(ctx, c.Target)
	case "MX":
		var rows []*net.MX
		rows, err = net.DefaultResolver.LookupMX(ctx, c.Target)
		for _, v := range rows {
			values = append(values, strings.TrimSuffix(v.Host, "."))
		}
	case "NS":
		var rows []*net.NS
		rows, err = net.DefaultResolver.LookupNS(ctx, c.Target)
		for _, v := range rows {
			values = append(values, strings.TrimSuffix(v.Host, "."))
		}
	}
	if err != nil {
		return Result{Status: "abnormal", Message: "DNS 查询失败"}
	}
	return dnsResult(values, c.Options)
}
func dnsResult(values []string, o Options) Result {
	if len(values) == 0 {
		return Result{Status: "abnormal", Message: "DNS 未返回指定类型记录"}
	}
	if o.DNSExpected != "" {
		match := false
		for _, v := range values {
			if o.DNSRecord == "TXT" {
				match = match || v == o.DNSExpected
			} else {
				match = match || strings.EqualFold(v, strings.TrimSuffix(o.DNSExpected, "."))
			}
		}
		if !match {
			return Result{Status: "abnormal", Message: "DNS 记录不符合条件", Observed: ObservedText(strings.Join(values, "、"))}
		}
	}
	return Result{Status: "normal", Message: "DNS 解析正常", Observed: ObservedText(strings.Join(values, "、"))}
}

func websocketProbe(ctx context.Context, c Config) Result {
	tr, e := probeTransport(ctx, c)
	if e != nil {
		return Result{Status: "unknown", Message: "代理或 TLS 凭据无效"}
	}
	defer tr.CloseIdleConnections()
	d := websocket.Dialer{HandshakeTimeout: time.Duration(c.Timeout) * time.Second, TLSClientConfig: tr.TLSClientConfig, Proxy: tr.Proxy, NetDialContext: tr.DialContext}
	h := requestHeaders(c)
	if c.AuthMethod == "basic" {
		req := &http.Request{Header: h}
		req.SetBasicAuth(c.Username, c.Password)
	}
	if c.AuthMethod == "oauth2" {
		req := &http.Request{Header: h}
		if applyHTTPAuth(ctx, req, c, tr) != nil {
			return Result{Status: "unknown", Message: "认证令牌获取失败"}
		}
	}
	conn, resp, e := d.DialContext(ctx, c.Target, h)
	if resp != nil && resp.Body != nil {
		defer resp.Body.Close()
	}
	if e != nil {
		return Result{Status: "abnormal", Message: "WebSocket 握手失败"}
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	conn.SetWriteDeadline(deadline)
	conn.SetReadDeadline(deadline)
	conn.SetReadLimit(MaxBody)
	if c.Request.Body != "" {
		if e := conn.WriteMessage(websocket.TextMessage, []byte(c.Request.Body)); e != nil {
			return Result{Status: "abnormal", Message: "WebSocket 消息发送失败"}
		}
	}
	if c.Options.Keyword != "" {
		_, b, e := conn.ReadMessage()
		if e != nil || strings.Contains(string(b), c.Options.Keyword) == c.Options.InvertKeyword {
			return Result{Status: "abnormal", Message: "WebSocket 响应不符合条件"}
		}
	}
	return Result{Status: "normal", Code: 101, Message: "WebSocket 连接正常", Observed: "连接成功"}
}
