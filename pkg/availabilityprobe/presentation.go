package availabilityprobe

import (
	"fmt"
	"strings"
)

func conditionText(v Condition) string {
	op := map[string]string{"eq": "=", "ne": "≠", "gt": ">", "gte": "≥", "lt": "<", "lte": "≤", "contains": "包含", "not_contains": "不包含", "exists": "存在"}[v.Operator]
	return strings.TrimSpace(v.Pointer + " " + op + " " + v.Expected)
}
func Describe(c Config) string {
	o := c.Options
	condition := "连接正常"
	switch c.Type {
	case "http":
		condition = "HTTP " + c.AcceptedCodes
	case "http_keyword":
		condition = "HTTP " + c.AcceptedCodes + "；响应包含指定关键词"
		if o.InvertKeyword {
			condition = "响应不包含指定关键词"
		}
	case "http_json":
		condition = "JSON " + conditionText(Condition{Pointer: o.JSONPointer, Operator: o.Operator, Expected: o.Expected})
	case "dns":
		condition = "DNS " + o.DNSRecord
		if o.DNSExpected != "" {
			condition += " = " + o.DNSExpected
		}
	case "ntp":
		condition = fmt.Sprintf("时间偏差绝对值 < %.0f ms，层级 < %d，根离散度 < %.0f ms", o.NTPMaxOffset, o.NTPMaxStratum, o.NTPMaxDispersion) + fmt.Sprintf("，根离散度 < %.0f ms", o.NTPMaxDispersion)
	case "sftp":
		condition = "SFTP 登录成功"
		if o.SFTPPath != "" {
			condition += "且路径存在：" + o.SFTPPath
		}
	case "smtp":
		condition = "SMTP " + o.SMTPMode + " 协议检查成功"
	case "mqtt":
		condition = "MQTT 连接认证成功"
		if o.MQTTMode == "message" {
			condition = "收到主题 " + o.Topic + " 的消息"
			if o.Keyword != "" {
				condition += "且内容符合条件"
			}
		}
	case "snmp":
		condition = "SNMP OID " + o.SNMPOID + " 可读取"
	case "mysql", "postgres", "sqlserver", "oracle":
		condition = "只读查询成功"
		if o.SQLQuery == "" {
			condition = "SELECT 1 返回成功"
			if c.Type == "oracle" {
				condition = "SELECT 1 FROM DUAL 返回成功"
			}
		} else {
			condition = ObservedText(o.SQLQuery) + " 返回成功"
		}
	case "mongodb":
		condition = "MongoDB 只读命令成功"
	case "redis":
		condition = "PING 返回成功"
	case "kafka":
		condition = "Kafka 元数据查询成功"
	case "kafka_producer":
		condition = "检测消息写入 Topic " + o.Topic + " 并确认成功"
	case "kafka_lag", "rabbitmq_queue":
		condition = fmt.Sprintf("积压 ≤ %d 条", o.MaxLag)
	case "rabbitmq":
		condition = "RabbitMQ 管理接口正常"
		if o.RabbitMode == "health" {
			condition = "RabbitMQ 集群无健康告警"
		}
	case "websocket":
		condition = "WebSocket 连接正常"
		if o.Keyword != "" {
			condition += "且响应符合条件"
		}
	case "grpc":
		condition = "gRPC " + o.GRPCService + "/" + o.GRPCMethod + " 调用成功"
	case "browser":
		condition = "浏览器页面加载成功"
		if o.BrowserSelector != "" {
			condition += "且元素可见：" + o.BrowserSelector
		}
		if o.Keyword != "" {
			condition += "且内容符合条件"
		}
	case "docker":
		condition = "容器运行，已配置的健康检查通过"
	case "system_service":
		condition = "系统服务运行中"
	case "pm2":
		condition = "PM2 进程 online"
	case "group":
		condition = "所有启用的成员监控正常"
	case "manual":
		condition = "人工设置的状态"
	}
	if o.Compare {
		condition += "；返回值 " + conditionText(Condition{Operator: o.Operator, Expected: o.Expected})
	}
	if len(o.Conditions) > 0 {
		parts := []string{}
		for _, v := range o.Conditions {
			parts = append(parts, conditionText(v))
		}
		join := " 且 "
		if o.ConditionMode == "any" {
			join = " 或 "
		}
		condition += "；" + strings.Join(parts, join)
	}
	if o.Invert {
		condition = "反向检测：" + condition
	}
	return condition
}
func Object(c Config) string {
	target := c.Target
	switch c.Type {
	case "mqtt", "kafka", "kafka_producer", "kafka_lag":
		if c.Options.Topic != "" {
			target += " / " + c.Options.Topic
		}
	case "snmp":
		target += " / " + c.Options.SNMPOID
	case "sftp":
		if c.Options.SFTPPath != "" {
			target += " " + c.Options.SFTPPath
		}
	case "rabbitmq_queue":
		target += " / " + c.Options.VHost + " / " + c.Options.Queue
	}
	return target
}
func Unit(t string) string {
	switch t {
	case "kafka_lag", "rabbitmq_queue":
		return "条"
	case "ntp":
		return "ms"
	}
	return ""
}
