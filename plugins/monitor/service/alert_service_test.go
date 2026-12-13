package service

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/smtp"
	"strings"
	"sync"
	"testing"
)

func TestAlertMessageScheduledHostInspectionLabels(t *testing.T) {
	message := scheduledHostInspectionAlertMessage()

	if got := message.getCategoryTitle(); got != "主机巡检通知" {
		t.Fatalf("category title = %q, want 主机巡检通知", got)
	}
	if got := message.getAlertTitle(); got != "主机巡检通知" {
		t.Fatalf("alert title = %q, want 主机巡检通知", got)
	}
	if got := message.getResourceLabel(); got != "巡检任务" {
		t.Fatalf("resource label = %q, want 巡检任务", got)
	}

	for name, value := range map[string]string{
		"category": message.getCategoryTitle(),
		"alert":    message.getAlertTitle(),
		"resource": message.getResourceLabel(),
	} {
		if strings.Contains(value, "监控告警") {
			t.Fatalf("%s label %q must not contain 监控告警", name, value)
		}
	}
}

func TestAlertMessageExistingLabelsUnchanged(t *testing.T) {
	domain := AlertMessage{AlertType: "domain_down", ResourceType: "domain", Domain: "example.com"}
	if got := domain.getCategoryTitle(); got != "域名监控告警" {
		t.Fatalf("domain category title = %q, want 域名监控告警", got)
	}
	if got := domain.getAlertTitle(); got != "域名无法访问" {
		t.Fatalf("domain alert title = %q, want 域名无法访问", got)
	}
	if got := domain.getResourceLabel(); got != "域名" {
		t.Fatalf("domain resource label = %q, want 域名", got)
	}

	host := AlertMessage{AlertType: "high_cpu_usage", ResourceType: "host", ResourceName: "web-1"}
	if got := host.getCategoryTitle(); got != "主机监控告警" {
		t.Fatalf("host category title = %q, want 主机监控告警", got)
	}
	if got := host.getAlertTitle(); got != "CPU使用率过高" {
		t.Fatalf("host alert title = %q, want CPU使用率过高", got)
	}
	if got := host.getResourceLabel(); got != "主机" {
		t.Fatalf("host resource label = %q, want 主机", got)
	}

	databaseBackup := AlertMessage{ResourceType: "database_backup", ResourceName: "postgres"}
	if got := databaseBackup.getCategoryTitle(); got != "数据库备份恢复告警" {
		t.Fatalf("database backup category title = %q, want 数据库备份恢复告警", got)
	}
	if got := databaseBackup.getResourceLabel(); got != "数据库实例" {
		t.Fatalf("database backup resource label = %q, want 数据库实例", got)
	}

	kubernetesNode := AlertMessage{ResourceType: "kubernetes_node", ResourceName: "node-1"}
	if got := kubernetesNode.getCategoryTitle(); got != "Kubernetes 监控告警" {
		t.Fatalf("kubernetes category title = %q, want Kubernetes 监控告警", got)
	}
	if got := kubernetesNode.getResourceLabel(); got != "Kubernetes 节点" {
		t.Fatalf("kubernetes resource label = %q, want Kubernetes 节点", got)
	}
}

func TestAlertServiceScheduledInspectionTextBodyOmitsDomainAndTarget(t *testing.T) {
	service := NewAlertService()
	message := scheduledHostInspectionAlertMessage()

	wechatPayload := captureAlertWebhookPayload(t, func(url string) error {
		return service.sendWeChat(message, AlertChannelConfig{WeChatWebhook: url}, nil)
	})
	wechatText := nestedString(t, wechatPayload, "text", "content")
	assertScheduledInspectionBody(t, "wechat", wechatText)

	dingtalkPayload := captureAlertWebhookPayload(t, func(url string) error {
		return service.sendDingTalk(message, AlertChannelConfig{DingTalkWebhook: url}, nil)
	})
	dingtalkText := nestedString(t, dingtalkPayload, "markdown", "text")
	assertScheduledInspectionBody(t, "dingtalk", dingtalkText)

	feishuPayload := captureAlertWebhookPayload(t, func(url string) error {
		return service.sendFeishu(message, AlertChannelConfig{FeishuWebhook: url}, nil)
	})
	feishuText := marshalPayload(t, feishuPayload)
	assertScheduledInspectionBody(t, "feishu", feishuText)

	emailBody := service.buildEmailBody(message)
	assertScheduledInspectionBody(t, "email", emailBody)
}

func TestAlertServiceScheduledInspectionEmailEscapesMessage(t *testing.T) {
	service := NewAlertService()
	message := AlertMessage{
		ResourceType: "host_inspection_schedule",
		Message:      "<script>alert(\"x\")</script> & 目标\n下一行",
		Timestamp:    "2026-06-25 15:53:33",
	}

	emailBody := service.buildEmailBody(message)
	if strings.Contains(emailBody, `<script>alert("x")</script>`) {
		t.Fatalf("email body must not contain raw script tag:\n%s", emailBody)
	}
	for _, required := range []string{`&lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt;`, ` &amp; 目标<br>下一行`} {
		if !strings.Contains(emailBody, required) {
			t.Fatalf("email body must contain escaped content %q:\n%s", required, emailBody)
		}
	}
}

func TestBuildEmailMessageWithAttachment(t *testing.T) {
	service := NewAlertService()
	message := AlertMessage{
		ResourceType: "host_inspection_schedule",
		Message:      "任务...",
		Timestamp:    "2026-06-26 11:03:59",
		Attachments: []EmailAttachment{
			{
				Filename:    "HIB202606260001.docx",
				ContentType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
				Data:        []byte("docx-bytes"),
			},
		},
	}

	raw, err := service.buildEmailMessage(message, AlertChannelConfig{
		FromEmail: "alerts@example.com",
		FromName:  "OpsHub",
	}, []string{"ops@example.com"})
	if err != nil {
		t.Fatalf("build email message: %v", err)
	}
	rawMessage := string(raw)
	for _, required := range []string{
		"Content-Type: multipart/mixed;",
		"Content-Type: text/html; charset=UTF-8",
		`Content-Disposition: attachment; filename="HIB202606260001.docx"`,
		"Content-Transfer-Encoding: base64",
		"ZG9jeC1ieXRlcw==",
	} {
		if !strings.Contains(rawMessage, required) {
			t.Fatalf("raw message missing %q:\n%s", required, rawMessage)
		}
	}
}

func TestBuildEmailMessageUsesHostInspectionTemplate(t *testing.T) {
	service := NewAlertService()
	message := AlertMessage{
		AlertType:      "host_inspection_batch_email",
		ResourceType:   "host_inspection_batch",
		ResourceName:   "HIB202606260001",
		ResourceTarget: "HIB202606260001",
		Metric:         "host_inspection_batch_status",
		Status:         "success",
		Message:        "请查收批量巡检 HIB202606260001 的汇总报告附件。",
		Timestamp:      "2026-06-26 20:52:01",
		SubjectText:    "OpsHub report - HIB202606260001",
		Attachments: []EmailAttachment{{
			Filename:    "HIB202606260001.docx",
			ContentType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			Data:        []byte("docx"),
		}},
	}
	raw, err := service.buildEmailMessage(message, AlertChannelConfig{
		FromEmail: "noreply@example.com",
		FromName:  "OpsHub",
	}, []string{"ops@example.com"})
	if err != nil {
		t.Fatalf("buildEmailMessage() error = %v", err)
	}
	body := string(raw)
	if strings.Contains(body, "域名监控告警") {
		t.Fatalf("host inspection email used generic domain template: %s", body)
	}
	for _, want := range []string{"主机巡检汇总报告", "HIB202606260001", "请查收批量巡检"} {
		if !strings.Contains(body, want) {
			t.Fatalf("email body missing %q: %s", want, body)
		}
	}
}

func TestBuildEmailMessageHostInspectionEscapesRowValues(t *testing.T) {
	service := NewAlertService()
	message := AlertMessage{
		AlertType:    "host_inspection_report_email",
		ResourceType: "host_inspection_report",
		ResourceName: `<script>alert("host")</script>`,
		Status:       "<b>success</b>",
		Message:      "巡检报告已生成。",
		Timestamp:    "2026-06-26 <img src=x onerror=alert(1)>",
		SubjectText:  "OpsHub 主机巡检报告",
	}
	raw, err := service.buildEmailMessage(message, AlertChannelConfig{
		FromEmail: "noreply@example.com",
		FromName:  "OpsHub",
	}, []string{"ops@example.com"})
	if err != nil {
		t.Fatalf("buildEmailMessage() error = %v", err)
	}
	body := string(raw)
	for _, forbidden := range []string{
		`<script>alert("host")</script>`,
		"<b>success</b>",
		"<img src=x onerror=alert(1)>",
	} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("email body contains unescaped row value %q: %s", forbidden, body)
		}
	}
	for _, want := range []string{
		`&lt;script&gt;alert(&#34;host&#34;)&lt;/script&gt;`,
		"&lt;b&gt;success&lt;/b&gt;",
		"2026-06-26 &lt;img src=x onerror=alert(1)&gt;",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("email body missing escaped row value %q: %s", want, body)
		}
	}
}

func TestBuildEmailMessageHostInspectionScheduleAlertTypeUsesScheduleTitle(t *testing.T) {
	service := NewAlertService()
	message := AlertMessage{
		AlertType:    "host_inspection_schedule_email",
		ResourceName: "daily-linux-check",
		Status:       "success",
		Message:      "巡检任务已生成。",
		Timestamp:    "2026-06-26 21:30:00",
		SubjectText:  "OpsHub schedule report",
	}
	raw, err := service.buildEmailMessage(message, AlertChannelConfig{
		FromEmail: "noreply@example.com",
		FromName:  "OpsHub",
	}, []string{"ops@example.com"})
	if err != nil {
		t.Fatalf("buildEmailMessage() error = %v", err)
	}
	body := string(raw)
	if strings.Contains(body, "域名监控告警") {
		t.Fatalf("host inspection schedule email used generic domain template: %s", body)
	}
	if !strings.Contains(body, "定时巡检报告") {
		t.Fatalf("email body missing schedule title: %s", body)
	}
}

func TestBuildEmailMessageHostInspectionScheduleUsesOpscenterAndStructuredSummary(t *testing.T) {
	service := NewAlertService()
	message := AlertMessage{
		AlertType:    "host_inspection_schedule_email",
		ResourceType: "host_inspection_schedule",
		ResourceName: "Codex 自动邮件验证 20260627",
		Status:       "success",
		Message:      "任务：Codex 自动邮件验证 20260627 批次：HIB20260626155315058739 结果：成功 数据范围：最近 24 小时",
		Timestamp:    "2026-06-27 19:24:46",
		SubjectText:  "opscenter 定时主机巡检报告 - Codex 自动邮件验证 20260627 - HIB20260626155315058739",
		Inspection: &HostInspectionScheduleAlertCardData{
			TaskName:      "Codex 自动邮件验证 20260627",
			BatchNo:       "HIB20260626155315058739",
			Result:        "成功",
			MetricWindow:  "最近 24 小时",
			Duration:      "163毫秒",
			FinishedAt:    "2026-06-26 15:53:20",
			TotalHosts:    1,
			SuccessCount:  1,
			FailedCount:   0,
			RunningCount:  0,
			SkippedCount:  0,
			HostIPs:       []string{"192.168.1.88"},
			CriticalCount: 0,
			HighCount:     2,
			WarningCount:  2,
			InfoCount:     0,
			PriorityFindings: []HostInspectionScheduleAlertFindingData{{
				HostName: "192.168.1.88",
				HostIP:   "192.168.1.88",
				Severity: "高危",
				Title:    "SSH 敏感端口监听范围较大",
			}},
		},
		Attachments: []EmailAttachment{{
			Filename:    "HIB20260626155315058739.docx",
			ContentType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			Data:        []byte("docx"),
		}},
	}
	raw, err := service.buildEmailMessage(message, AlertChannelConfig{
		FromEmail: "noreply@example.com",
		FromName:  "opscenter",
	}, []string{"ops@example.com"})
	if err != nil {
		t.Fatalf("buildEmailMessage() error = %v", err)
	}
	body := string(raw)
	for _, forbidden := range []string{"OpsHub", "任务：Codex 自动邮件验证 20260627 批次："} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("email body contains forbidden content %q: %s", forbidden, body)
		}
	}
	for _, want := range []string{
		"opscenter 定时主机巡检报告",
		"此邮件由 opscenter 自动发送",
		`<td style="width:96px;padding:8px 10px;color:#6b7280;vertical-align:top;">任务</td>`,
		"Codex 自动邮件验证 20260627",
		`<td style="width:96px;padding:8px 10px;color:#6b7280;vertical-align:top;">结果</td>`,
		"主机结果",
		"总数 1",
		"风险统计",
		"严重 0",
		"SSH 敏感端口监听范围较大",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("email body missing %q: %s", want, body)
		}
	}
}

func TestBuildEmailMessageHostInspectionMissingTimestampUsesDash(t *testing.T) {
	service := NewAlertService()
	message := AlertMessage{
		AlertType:    "host_inspection_report_email",
		ResourceName: "host-1",
		Status:       "success",
		Message:      "巡检报告已生成。",
		SubjectText:  "OpsHub report",
	}
	raw, err := service.buildEmailMessage(message, AlertChannelConfig{
		FromEmail: "noreply@example.com",
		FromName:  "OpsHub",
	}, []string{"ops@example.com"})
	if err != nil {
		t.Fatalf("buildEmailMessage() error = %v", err)
	}
	body := string(raw)
	wantTimeRow := `<td style="width:110px;padding:10px;border-bottom:1px solid #f1f5f9;color:#6b7280;">时间</td><td style="padding:10px;border-bottom:1px solid #f1f5f9;color:#111827;">-</td>`
	if !strings.Contains(body, wantTimeRow) {
		t.Fatalf("email body missing dash timestamp row: %s", body)
	}
}

func TestBuildEmailMessageHostInspectionTitleSelectionTrimsFields(t *testing.T) {
	tests := []struct {
		name         string
		alertType    string
		resourceType string
		wantTitle    string
	}{
		{name: "batch resource type", resourceType: " host_inspection_batch ", wantTitle: "主机巡检汇总报告"},
		{name: "schedule resource type", resourceType: "\thost_inspection_schedule\n", wantTitle: "定时巡检报告"},
		{name: "batch alert type", alertType: " host_inspection_batch_email ", resourceType: "custom", wantTitle: "主机巡检汇总报告"},
		{name: "schedule alert type", alertType: "\nhost_inspection_schedule_email\t", resourceType: "custom", wantTitle: "定时巡检报告"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := NewAlertService()
			message := AlertMessage{
				AlertType:    tt.alertType,
				ResourceType: tt.resourceType,
				ResourceName: "host-1",
				Status:       "success",
				Message:      "巡检报告已生成。",
				Timestamp:    "2026-06-26 22:00:00",
				SubjectText:  "OpsHub report",
			}
			raw, err := service.buildEmailMessage(message, AlertChannelConfig{
				FromEmail: "noreply@example.com",
				FromName:  "OpsHub",
			}, []string{"ops@example.com"})
			if err != nil {
				t.Fatalf("buildEmailMessage() error = %v", err)
			}
			body := string(raw)
			if strings.Contains(body, "域名监控告警") {
				t.Fatalf("host inspection email used generic domain template: %s", body)
			}
			if !strings.Contains(body, tt.wantTitle) {
				t.Fatalf("email body missing title %q: %s", tt.wantTitle, body)
			}
		})
	}
}

func TestBuildEmailMessageSanitizesAttachmentFilenameQuotes(t *testing.T) {
	service := NewAlertService()
	message := AlertMessage{
		ResourceType: "host_inspection_schedule",
		Message:      "任务...",
		Timestamp:    "2026-06-26 11:03:59",
		Attachments: []EmailAttachment{
			{
				Filename:    `report"; x=".docx`,
				ContentType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
				Data:        []byte("docx-bytes"),
			},
		},
	}

	raw, err := service.buildEmailMessage(message, AlertChannelConfig{
		FromEmail: "alerts@example.com",
		FromName:  "OpsHub",
	}, []string{"ops@example.com"})
	if err != nil {
		t.Fatalf("build email message: %v", err)
	}
	rawMessage := string(raw)
	if strings.Contains(rawMessage, `report"; x=".docx`) {
		t.Fatalf("raw message contains unsanitized filename:\n%s", rawMessage)
	}
	if !strings.Contains(rawMessage, `Content-Disposition: attachment; filename="report_; x=_.docx"`) {
		t.Fatalf("raw message missing sanitized filename:\n%s", rawMessage)
	}
}

func TestNormalizeSMTPSecurity(t *testing.T) {
	tests := []struct {
		name  string
		value string
		port  int
		want  string
	}{
		{name: "empty 465", value: "", port: 465, want: "ssl"},
		{name: "auto 587", value: "auto", port: 587, want: "starttls"},
		{name: "none 465", value: "none", port: 465, want: "none"},
		{name: "ssl 587", value: "ssl", port: 587, want: "ssl"},
		{name: "starttls 25", value: "starttls", port: 25, want: "starttls"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := normalizeSMTPSecurity(tt.value, tt.port); got != tt.want {
				t.Fatalf("normalizeSMTPSecurity(%q, %d) = %q, want %q", tt.value, tt.port, got, tt.want)
			}
		})
	}
}

func TestSendSMTPAutoFallsBackToPlainWhenStartTLSUnsupported(t *testing.T) {
	server := newFakeSMTPServer(t, fakeSMTPOptions{})
	service := NewAlertService()

	err := service.sendSMTP(server.addr, AlertChannelConfig{
		SMTPHost:     "127.0.0.1",
		SMTPPort:     587,
		SMTPSecurity: "auto",
		FromEmail:    "alerts@example.com",
	}, []string{"ops@example.com"}, []byte("Subject: test\r\n\r\nbody"), nil)
	if err != nil {
		t.Fatalf("sendSMTP auto without STARTTLS: %v", err)
	}

	server.assertCommand(t, "MAIL FROM:")
	server.assertCommand(t, "RCPT TO:")
	server.assertCommand(t, "DATA")
}

func TestSendSMTPExplicitStartTLSRequiresStartTLS(t *testing.T) {
	server := newFakeSMTPServer(t, fakeSMTPOptions{})
	service := NewAlertService()

	err := service.sendSMTP(server.addr, AlertChannelConfig{
		SMTPHost:     "127.0.0.1",
		SMTPPort:     587,
		SMTPSecurity: "starttls",
		FromEmail:    "alerts@example.com",
	}, []string{"ops@example.com"}, []byte("Subject: test\r\n\r\nbody"), nil)
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("sendSMTP explicit starttls error = %v, want STARTTLS error", err)
	}

	server.assertNoCommand(t, "DATA")
}

func TestSendSMTPAuthConfiguredRequiresAUTHExtension(t *testing.T) {
	server := newFakeSMTPServer(t, fakeSMTPOptions{})
	service := NewAlertService()

	err := service.sendSMTP(server.addr, AlertChannelConfig{
		SMTPHost:     "127.0.0.1",
		SMTPPort:     25,
		SMTPSecurity: "none",
		FromEmail:    "alerts@example.com",
	}, []string{"ops@example.com"}, []byte("Subject: test\r\n\r\nbody"), smtpPlainAuth("user", "password", "127.0.0.1"))
	if err == nil || !strings.Contains(err.Error(), "AUTH") {
		t.Fatalf("sendSMTP auth without AUTH extension error = %v, want AUTH error", err)
	}

	server.assertNoCommand(t, "DATA")
}

type fakeSMTPOptions struct {
	startTLS       bool
	auth           bool
	recipientReply string
	stallGreeting  bool
}

type fakeSMTPServer struct {
	addr     string
	done     chan struct{}
	commands []string
	mu       sync.Mutex
}

func newFakeSMTPServer(t *testing.T, options fakeSMTPOptions) *fakeSMTPServer {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen fake smtp: %v", err)
	}

	server := &fakeSMTPServer{
		addr: listener.Addr().String(),
		done: make(chan struct{}),
	}
	t.Cleanup(func() {
		_ = listener.Close()
		<-server.done
	})

	go server.serve(listener, options)
	return server
}

func (s *fakeSMTPServer) serve(listener net.Listener, options fakeSMTPOptions) {
	defer close(s.done)

	conn, err := listener.Accept()
	if err != nil {
		return
	}
	defer conn.Close()
	if options.stallGreeting {
		_, _ = io.Copy(io.Discard, conn)
		return
	}

	reader := bufio.NewReader(conn)
	writeLine := func(format string, args ...interface{}) bool {
		_, err := fmt.Fprintf(conn, format+"\r\n", args...)
		return err == nil
	}
	if !writeLine("220 fake smtp") {
		return
	}

	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		command := strings.TrimRight(line, "\r\n")
		s.record(command)
		upper := strings.ToUpper(command)

		switch {
		case strings.HasPrefix(upper, "EHLO"):
			capabilities := []string{"250-fake"}
			if options.startTLS {
				capabilities = append(capabilities, "250-STARTTLS")
			}
			if options.auth {
				capabilities = append(capabilities, "250-AUTH PLAIN")
			}
			for _, capability := range capabilities {
				if !writeLine(capability) {
					return
				}
			}
			if !writeLine("250 OK") {
				return
			}
		case strings.HasPrefix(upper, "HELO"):
			if !writeLine("250 OK") {
				return
			}
		case strings.HasPrefix(upper, "AUTH"):
			if !writeLine("235 Authentication successful") {
				return
			}
		case strings.HasPrefix(upper, "MAIL FROM:"):
			if !writeLine("250 OK") {
				return
			}
		case strings.HasPrefix(upper, "RCPT TO:"):
			reply := options.recipientReply
			if reply == "" {
				reply = "250 OK"
			}
			if !writeLine("%s", reply) {
				return
			}
		case upper == "DATA":
			if !writeLine("354 End data with <CR><LF>.<CR><LF>") {
				return
			}
			for {
				dataLine, err := reader.ReadString('\n')
				if err != nil {
					return
				}
				if strings.TrimRight(dataLine, "\r\n") == "." {
					break
				}
			}
			if !writeLine("250 OK") {
				return
			}
		case upper == "QUIT":
			_ = writeLine("221 Bye")
			return
		default:
			if !writeLine("250 OK") {
				return
			}
		}
	}
}

func (s *fakeSMTPServer) record(command string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commands = append(s.commands, command)
}

func (s *fakeSMTPServer) assertCommand(t *testing.T, prefix string) {
	t.Helper()

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, command := range s.commands {
		if strings.HasPrefix(strings.ToUpper(command), strings.ToUpper(prefix)) {
			return
		}
	}
	t.Fatalf("commands missing %q prefix: %#v", prefix, s.commands)
}

func (s *fakeSMTPServer) assertNoCommand(t *testing.T, prefix string) {
	t.Helper()

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, command := range s.commands {
		if strings.HasPrefix(strings.ToUpper(command), strings.ToUpper(prefix)) {
			t.Fatalf("commands unexpectedly contain %q prefix: %#v", prefix, s.commands)
		}
	}
}

func smtpPlainAuth(username, password, host string) smtp.Auth {
	return smtp.PlainAuth("", username, password, host)
}

func TestAlertServiceWebhookIncludesScheduledInspectionCardData(t *testing.T) {
	service := NewAlertService()
	message := scheduledHostInspectionAlertMessage()
	message.Inspection = &HostInspectionScheduleAlertCardData{
		TaskName:      "test",
		BatchNo:       "HIB20260626110337332806",
		Result:        "成功",
		MetricWindow:  "最近 24 小时",
		Duration:      "167毫秒",
		FinishedAt:    "2026-06-26 11:03:39",
		TotalHosts:    1,
		SuccessCount:  1,
		HostIPs:       []string{"192.168.1.88"},
		CriticalCount: 0,
		HighCount:     2,
		WarningCount:  2,
		PriorityFindings: []HostInspectionScheduleAlertFindingData{
			{HostName: "192.168.1.88", HostIP: "192.168.1.88", Severity: "高危", Title: "SSH 敏感端口监听范围较大"},
		},
	}

	payload := captureAlertWebhookPayload(t, func(url string) error {
		return service.sendWebhook(message, AlertChannelConfig{WebhookURL: url})
	})
	inspection, ok := payload["inspection"].(map[string]interface{})
	if !ok {
		t.Fatalf("inspection = %#v, want object", payload["inspection"])
	}
	if inspection["taskName"] != "test" || inspection["batchNo"] != "HIB20260626110337332806" || inspection["result"] != "成功" {
		t.Fatalf("inspection basic fields = %#v", inspection)
	}
	hostIPs, ok := inspection["hostIps"].([]interface{})
	if !ok || len(hostIPs) != 1 || hostIPs[0] != "192.168.1.88" {
		t.Fatalf("inspection hostIps = %#v", inspection["hostIps"])
	}
	findings, ok := inspection["priorityFindings"].([]interface{})
	if !ok || len(findings) != 1 {
		t.Fatalf("inspection priorityFindings = %#v", inspection["priorityFindings"])
	}
}

func TestAlertServiceScheduledInspectionFeishuUsesInteractiveCard(t *testing.T) {
	service := NewAlertService()
	message := scheduledHostInspectionAlertMessage()
	message.Severity = "warning"
	message.Inspection = &HostInspectionScheduleAlertCardData{
		TaskName:      "test",
		BatchNo:       "HIB20260626110337332806",
		Result:        "成功",
		MetricWindow:  "最近 24 小时",
		Duration:      "167毫秒",
		FinishedAt:    "2026-06-26 11:03:39",
		TotalHosts:    1,
		SuccessCount:  1,
		FailedCount:   0,
		RunningCount:  0,
		SkippedCount:  0,
		HostIPs:       []string{"192.168.1.88"},
		CriticalCount: 0,
		HighCount:     2,
		WarningCount:  2,
		InfoCount:     0,
		PriorityFindings: []HostInspectionScheduleAlertFindingData{
			{HostName: "192.168.1.88", HostIP: "192.168.1.88", Severity: "高危", Title: "SSH 敏感端口监听范围较大"},
		},
		FailedHosts: []HostInspectionScheduleAlertFailedHostData{
			{HostName: "api-01", HostIP: "192.168.1.89", Status: "失败", Reason: "采集超时"},
		},
	}

	receivers := []ReceiverInfo{{FeishuID: "ou_test"}}
	payload := captureAlertWebhookPayload(t, func(url string) error {
		return service.sendFeishu(message, AlertChannelConfig{FeishuWebhook: url}, &receivers)
	})
	if got := payload["msg_type"]; got != "interactive" {
		t.Fatalf("msg_type = %#v, want interactive", got)
	}
	if _, exists := payload["content"]; exists {
		t.Fatalf("interactive card payload must not use post content: %#v", payload["content"])
	}
	card, ok := payload["card"].(map[string]interface{})
	if !ok {
		t.Fatalf("card = %#v, want object", payload["card"])
	}
	header := card["header"].(map[string]interface{})
	if header["template"] != "orange" {
		t.Fatalf("header.template = %#v, want orange", header["template"])
	}
	cardJSON := marshalPayload(t, payload)
	for _, want := range []string{
		"主机巡检通知",
		"test",
		"HIB20260626110337332806",
		"成功",
		"最近 24 小时",
		"167毫秒",
		"192.168.1.88",
		"严重 0｜高危 2｜警告 2｜信息 0",
		"SSH 敏感端口监听范围较大",
		"失败主机",
		"采集超时",
		"ou_test",
	} {
		if !strings.Contains(cardJSON, want) {
			t.Fatalf("card JSON missing %q:\n%s", want, cardJSON)
		}
	}
	for _, forbidden := range []string{"域名监控告警", "主机监控告警", "\n目标: ", "\n**目标**:"} {
		if strings.Contains(cardJSON, forbidden) {
			t.Fatalf("card JSON contains forbidden text %q:\n%s", forbidden, cardJSON)
		}
	}
}

func TestFeishuHostInspectionCardTemplateMapsFailureSeverities(t *testing.T) {
	tests := []struct {
		name     string
		message  AlertMessage
		template string
	}{
		{name: "severity failed", message: AlertMessage{Severity: "failed"}, template: "red"},
		{name: "severity timeout", message: AlertMessage{Severity: "timeout"}, template: "red"},
		{name: "severity canceled", message: AlertMessage{Severity: "canceled"}, template: "red"},
		{name: "severity partial failed", message: AlertMessage{Severity: "partial_failed"}, template: "orange"},
		{name: "status failed fallback", message: AlertMessage{Status: "failed"}, template: "red"},
		{name: "status partial failed fallback", message: AlertMessage{Status: "partial_failed"}, template: "orange"},
		{name: "status success fallback", message: AlertMessage{Status: "success"}, template: "green"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := feishuHostInspectionCardTemplate(tt.message); got != tt.template {
				t.Fatalf("template = %q, want %q", got, tt.template)
			}
		})
	}
}

func TestAlertServiceScheduledInspectionFeishuCardFallbackUsesMessage(t *testing.T) {
	service := NewAlertService()
	message := AlertMessage{
		ResourceType: "host_inspection_schedule",
		ResourceName: "daily-check",
		Severity:     "info",
		Message:      "任务：daily-check\n巡检主机：192.168.1.12\n重点风险：无",
		Timestamp:    "2026-06-26 11:03:59",
	}

	payload := captureAlertWebhookPayload(t, func(url string) error {
		return service.sendFeishu(message, AlertChannelConfig{FeishuWebhook: url}, nil)
	})
	if got := payload["msg_type"]; got != "interactive" {
		t.Fatalf("msg_type = %#v, want interactive", got)
	}
	cardJSON := marshalPayload(t, payload)
	for _, want := range []string{"主机巡检通知", "任务：daily-check", "巡检主机：192.168.1.12", "通知时间：2026-06-26 11:03:59"} {
		if !strings.Contains(cardJSON, want) {
			t.Fatalf("fallback card missing %q:\n%s", want, cardJSON)
		}
	}
}

func TestAlertServiceScheduledInspectionFeishuCardFallbackUsesResourceNameWhenMessageEmpty(t *testing.T) {
	service := NewAlertService()
	message := AlertMessage{
		ResourceType: "host_inspection_schedule",
		ResourceName: "daily-check",
		Severity:     "info",
		Message:      "   ",
		Timestamp:    "2026-06-26 11:03:59",
	}

	payload := captureAlertWebhookPayload(t, func(url string) error {
		return service.sendFeishu(message, AlertChannelConfig{FeishuWebhook: url}, nil)
	})
	if got := payload["msg_type"]; got != "interactive" {
		t.Fatalf("msg_type = %#v, want interactive", got)
	}
	cardJSON := marshalPayload(t, payload)
	for _, want := range []string{"主机巡检通知", "巡检任务：daily-check", "暂无巡检详情"} {
		if !strings.Contains(cardJSON, want) {
			t.Fatalf("empty-message fallback card missing %q:\n%s", want, cardJSON)
		}
	}
}

func TestBuildFeishuCardReceiverTextSkipsUnsafeIDs(t *testing.T) {
	receivers := []ReceiverInfo{
		{FeishuID: "ou_valid_123"},
		{FeishuID: "ou_bad\"><at id=all></at>"},
		{FeishuID: "bad id"},
		{FeishuID: ""},
	}

	text := buildFeishuCardReceiverText(&receivers)
	if !strings.Contains(text, "<at id=ou_valid_123></at>") {
		t.Fatalf("receiver text missing valid mention: %s", text)
	}
	for _, forbidden := range []string{"ou_bad", "all", "bad id"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("receiver text contains unsafe ID fragment %q: %s", forbidden, text)
		}
	}
}

func TestAlertServiceExistingFeishuAlertStillUsesPost(t *testing.T) {
	service := NewAlertService()
	message := AlertMessage{
		AlertType:      "domain_down",
		ResourceType:   "domain",
		ResourceName:   "example.com",
		ResourceTarget: "https://example.com",
		Domain:         "example.com",
		Status:         "failed",
		Message:        "访问失败",
		Timestamp:      "2026-06-26 11:03:59",
	}

	payload := captureAlertWebhookPayload(t, func(url string) error {
		return service.sendFeishu(message, AlertChannelConfig{FeishuWebhook: url}, nil)
	})
	if got := payload["msg_type"]; got != "post" {
		t.Fatalf("msg_type = %#v, want post", got)
	}
	if _, exists := payload["card"]; exists {
		t.Fatalf("existing Feishu alert must not send interactive card: %#v", payload["card"])
	}
	contentJSON := marshalPayload(t, payload)
	for _, want := range []string{"域名无法访问", "域名", "example.com", "目标"} {
		if !strings.Contains(contentJSON, want) {
			t.Fatalf("existing Feishu payload missing %q:\n%s", want, contentJSON)
		}
	}
}

func scheduledHostInspectionAlertMessage() AlertMessage {
	return AlertMessage{
		ResourceType: "host_inspection_schedule",
		ResourceName: "daily-check",
		Message:      "任务：test\n任务：目标巡检\n巡检主机：192.168.1.12\n重点风险：目标：业务服务不可达\n备注：历史监控告警已纳入巡检",
		Timestamp:    "2026-06-25 15:53:33",
	}
}

func captureAlertWebhookPayload(t *testing.T, send func(url string) error) map[string]interface{} {
	t.Helper()

	var payload map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode webhook payload: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"msg":"success"}`))
	}))
	defer server.Close()

	if err := send(server.URL); err != nil {
		t.Fatalf("send webhook: %v", err)
	}
	if payload == nil {
		t.Fatal("webhook payload was not captured")
	}
	return payload
}

func nestedString(t *testing.T, payload map[string]interface{}, firstKey, secondKey string) string {
	t.Helper()

	nested, ok := payload[firstKey].(map[string]interface{})
	if !ok {
		t.Fatalf("payload[%q] = %#v, want object", firstKey, payload[firstKey])
	}
	value, ok := nested[secondKey].(string)
	if !ok {
		t.Fatalf("payload[%q][%q] = %#v, want string", firstKey, secondKey, nested[secondKey])
	}
	return value
}

func marshalPayload(t *testing.T, payload map[string]interface{}) string {
	t.Helper()

	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return string(data)
}

func assertScheduledInspectionBody(t *testing.T, channel string, body string) {
	t.Helper()

	for _, forbidden := range []string{
		"\n**目标**:",
		"\n目标: ",
		"\n目标： ",
		"<strong>目标:</strong>",
		"\n**域名**:",
		"\n域名: ",
		"\n域名： ",
		"<strong>域名:</strong>",
		"**监控告警**",
		"## 监控告警",
		"<h2>监控告警</h2>",
		"域名监控告警",
		"主机监控告警",
	} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("%s body must not contain %q:\n%s", channel, forbidden, body)
		}
	}
	for _, required := range []string{"主机巡检通知", "任务：test", "巡检主机：192.168.1.12", "时间：2026-06-25 15:53:33"} {
		if !strings.Contains(body, required) {
			t.Fatalf("%s body must contain %q:\n%s", channel, required, body)
		}
	}
}
