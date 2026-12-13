// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
// FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
// COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
// IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
// CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"mime/multipart"
	"net"
	"net/http"
	"net/netip"
	"net/smtp"
	"net/textproto"
	"os"
	"strings"
	"testing"
	"time"
)

var (
	errBlockedAlertDestination       = errors.New("alert destination address is private, loopback, or reserved")
	allowLoopbackAlertTargetsForTest = testing.Testing()
)

func allowPrivateAlertDestinations() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("OPSHUB_ALLOW_PRIVATE_ALERT_WEBHOOK")), "true")
}

func allowAlertIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if allowPrivateAlertDestinations() {
		return true
	}
	if allowLoopbackAlertTargetsForTest && ip.IsLoopback() {
		return true
	}
	return allowedAvailabilityIP(ip, netip.Addr{})
}

func validateAlertTargetHost(ctx context.Context, host string) error {
	host = canonicalAvailabilityHost(strings.TrimSpace(host))
	if host == "" {
		return errBlockedAlertDestination
	}
	if allowPrivateAlertDestinations() {
		return nil
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !allowAlertIP(ip) {
			return errBlockedAlertDestination
		}
		return nil
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return errBlockedAlertDestination
	}
	for _, ip := range ips {
		if !allowAlertIP(ip) {
			return errBlockedAlertDestination
		}
	}
	return nil
}

func newSafeAlertDialContext(timeout time.Duration) func(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: timeout}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if allowPrivateAlertDestinations() {
			return dialer.DialContext(ctx, network, addr)
		}
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		host = canonicalAvailabilityHost(host)
		if ip, parseErr := netip.ParseAddr(host); parseErr == nil {
			if !allowAlertIP(ip) {
				return nil, errBlockedAlertDestination
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil || len(ips) == 0 {
			return nil, errBlockedAlertDestination
		}
		for _, ip := range ips {
			if !allowAlertIP(ip) {
				return nil, errBlockedAlertDestination
			}
		}
		var lastErr error
		for _, ip := range ips {
			conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, errBlockedAlertDestination
	}
}

const hostInspectionEmailBrand = "opscenter"

// AlertService 告警服务
type AlertService struct {
	testDelivery *alertChannelTestDelivery
}

// NewAlertService 创建告警服务
func NewAlertService() *AlertService {
	return &AlertService{}
}

// AlertMessage 告警消息
type AlertMessage struct {
	IdempotencyKey string                               `json:"-"`
	AlertType      string                               `json:"alertType"` // 告警类型
	ResourceType   string                               `json:"resourceType"`
	ResourceID     uint                                 `json:"resourceId"`
	ResourceName   string                               `json:"resourceName"`
	ResourceTarget string                               `json:"resourceTarget"`
	Metric         string                               `json:"metric"`
	Severity       string                               `json:"severity"`
	CurrentValue   *float64                             `json:"currentValue"`
	ThresholdValue *float64                             `json:"thresholdValue"`
	AlertRuleID    *uint                                `json:"alertRuleId"`
	Domain         string                               `json:"domain"`  // 域名
	Status         string                               `json:"status"`  // 状态
	Message        string                               `json:"message"` // 消息内容
	ResponseTime   int                                  `json:"responseTime"`
	SSLExpiry      string                               `json:"sslExpiry"`
	Timestamp      string                               `json:"timestamp"`
	Inspection     *HostInspectionScheduleAlertCardData `json:"inspection,omitempty"`
	HostAlert      *HostAlertCardData                   `json:"hostAlert,omitempty"`
	Attachments    []EmailAttachment                    `json:"attachments,omitempty"`
	SubjectText    string                               `json:"subjectText,omitempty"`
	DirectEmails   []string                             `json:"directEmails,omitempty"`
}

type EmailAttachment struct {
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	Data        []byte `json:"data"`
}

type HostInspectionScheduleAlertCardData struct {
	TaskName             string                                      `json:"taskName"`
	BatchNo              string                                      `json:"batchNo"`
	Result               string                                      `json:"result"`
	MetricWindow         string                                      `json:"metricWindow"`
	Duration             string                                      `json:"duration"`
	FinishedAt           string                                      `json:"finishedAt"`
	TotalHosts           int                                         `json:"totalHosts"`
	SuccessCount         int                                         `json:"successCount"`
	FailedCount          int                                         `json:"failedCount"`
	RunningCount         int                                         `json:"runningCount"`
	SkippedCount         int                                         `json:"skippedCount"`
	HostIPs              []string                                    `json:"hostIps"`
	CriticalCount        int                                         `json:"criticalCount"`
	HighCount            int                                         `json:"highCount"`
	WarningCount         int                                         `json:"warningCount"`
	InfoCount            int                                         `json:"infoCount"`
	PriorityFindings     []HostInspectionScheduleAlertFindingData    `json:"priorityFindings"`
	FailedHosts          []HostInspectionScheduleAlertFailedHostData `json:"failedHosts"`
	PriorityFindingTotal int                                         `json:"priorityFindingTotal"`
	FailedHostTotal      int                                         `json:"failedHostTotal"`
}

type HostInspectionScheduleAlertFindingData struct {
	HostName string `json:"hostName"`
	HostIP   string `json:"hostIp"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
}

type HostInspectionScheduleAlertFailedHostData struct {
	HostName string `json:"hostName"`
	HostIP   string `json:"hostIp"`
	Status   string `json:"status"`
	Reason   string `json:"reason"`
}

// ReceiverInfo 接收人信息（用于告警发送）
type ReceiverInfo struct {
	ID         uint   `json:"id"`
	Name       string `json:"name"`
	Email      string `json:"email"`
	Phone      string `json:"phone"`
	FeishuID   string `json:"feishuId"`
	DingTalkID string `json:"dingtalkId"`
	WeChatID   string `json:"wechatId"`
}

// ReceiverChannelRelation 接收人与通道的关联信息
type ReceiverChannelRelation struct {
	ReceiverID    uint         `json:"receiverId"`
	ChannelID     uint         `json:"channelId"`
	ChannelType   string       `json:"channelType"`
	Receiver      ReceiverInfo `json:"receiver"`
	ChannelConfig string       `json:"channelConfig"` // 关联时的特定配置（如@信息）
}

// AlertChannelConfig 告警通道配置
type AlertChannelConfig struct {
	// 邮件配置
	SMTPHost     string `json:"smtpHost"`
	SMTPPort     int    `json:"smtpPort"`
	SMTPSecurity string `json:"smtpSecurity"`
	SMTPUser     string `json:"smtpUser"`
	SMTPPassword string `json:"smtpPassword"`
	FromEmail    string `json:"fromEmail"`
	FromName     string `json:"fromName"`

	// Webhook配置
	WebhookURL string `json:"webhookUrl"`

	// 企业微信配置
	WeChatWebhook string `json:"wechatWebhook"`

	// 钉钉配置
	DingTalkWebhook string `json:"dingtalkWebhook"`
	DingTalkSecret  string `json:"dingtalkSecret"`

	// 飞书配置
	FeishuWebhook string `json:"feishuWebhook"`
}

// SendAlert 发送告警（支持接收人-通道关联）
// 如果receiverChannels不为空，使用接收人-通道关联关系发送；否则使用旧的方式发送
func (s *AlertService) SendAlert(message AlertMessage, config AlertChannelConfig, receivers []string, receiverChannels ...[]ReceiverChannelRelation) error {
	var errors []error
	var successCount int

	// 如果提供了接收人-通道关联信息，使用新的发送方式
	if len(receiverChannels) > 0 && len(receiverChannels[0]) > 0 {
		return s.sendAlertWithReceiverChannels(message, config, receiverChannels[0])
	}

	// 否则使用旧的方式发送（向后兼容）
	// 邮件通知
	if config.SMTPHost != "" && len(receivers) > 0 {
		if err := s.sendEmail(message, config, receivers); err != nil {
			errors = append(errors, fmt.Errorf("邮件发送失败: %w", err))
		} else {
			successCount++
		}
	}

	// 企业微信通知
	if config.WeChatWebhook != "" {
		if err := s.sendWeChat(message, config, nil); err != nil {
			errors = append(errors, fmt.Errorf("企业微信发送失败: %w", err))
		} else {
			successCount++
		}
	}

	// 钉钉通知
	if config.DingTalkWebhook != "" {
		if err := s.sendDingTalk(message, config, nil); err != nil {
			errors = append(errors, fmt.Errorf("钉钉发送失败: %w", err))
		} else {
			successCount++
		}
	}

	// 飞书通知
	if config.FeishuWebhook != "" {
		if err := s.sendFeishu(message, config, nil); err != nil {
			errors = append(errors, fmt.Errorf("飞书发送失败: %w", err))
		} else {
			successCount++
		}
	}

	// Webhook通知
	if config.WebhookURL != "" {
		if err := s.sendWebhook(message, config); err != nil {
			errors = append(errors, fmt.Errorf("Webhook发送失败: %w", err))
		} else {
			successCount++
		}
	}

	// 如果所有发送都失败，返回错误
	if successCount == 0 && len(errors) > 0 {
		return fmt.Errorf("所有告警通道发送失败: %v", errors)
	}

	return nil
}

// sendAlertWithReceiverChannels 基于接收人-通道关联发送告警
func (s *AlertService) sendAlertWithReceiverChannels(message AlertMessage, config AlertChannelConfig, relations []ReceiverChannelRelation) error {
	var errors []error
	var successCount int

	// 按通道类型分组接收人
	emailReceivers := make([]string, 0)
	feishuReceivers := make([]ReceiverInfo, 0)
	dingtalkReceivers := make([]ReceiverInfo, 0)
	wechatReceivers := make([]ReceiverInfo, 0)

	for _, relation := range relations {
		switch relation.ChannelType {
		case "email":
			if relation.Receiver.Email != "" {
				emailReceivers = append(emailReceivers, relation.Receiver.Email)
			}
		case "feishu":
			if relation.Receiver.FeishuID != "" {
				feishuReceivers = append(feishuReceivers, relation.Receiver)
			}
		case "dingtalk":
			if relation.Receiver.DingTalkID != "" {
				dingtalkReceivers = append(dingtalkReceivers, relation.Receiver)
			}
		case "wechat":
			if relation.Receiver.WeChatID != "" {
				wechatReceivers = append(wechatReceivers, relation.Receiver)
			}
		}
	}

	// 发送邮件
	if config.SMTPHost != "" && len(emailReceivers) > 0 {
		if err := s.sendEmail(message, config, emailReceivers); err != nil {
			errors = append(errors, fmt.Errorf("邮件发送失败: %w", err))
		} else {
			successCount++
		}
	}

	// 发送飞书
	if config.FeishuWebhook != "" && len(feishuReceivers) > 0 {
		if err := s.sendFeishu(message, config, &feishuReceivers); err != nil {
			errors = append(errors, fmt.Errorf("飞书发送失败: %w", err))
		} else {
			successCount++
		}
	}

	// 发送钉钉
	if config.DingTalkWebhook != "" && len(dingtalkReceivers) > 0 {
		if err := s.sendDingTalk(message, config, &dingtalkReceivers); err != nil {
			errors = append(errors, fmt.Errorf("钉钉发送失败: %w", err))
		} else {
			successCount++
		}
	}

	// 发送企业微信
	if config.WeChatWebhook != "" && len(wechatReceivers) > 0 {
		if err := s.sendWeChat(message, config, &wechatReceivers); err != nil {
			errors = append(errors, fmt.Errorf("企业微信发送失败: %w", err))
		} else {
			successCount++
		}
	}

	// 如果所有发送都失败，返回错误
	if successCount == 0 && len(errors) > 0 {
		return fmt.Errorf("所有告警通道发送失败: %v", errors)
	}

	return nil
}

// sendEmail 发送邮件
func (s *AlertService) sendEmail(message AlertMessage, config AlertChannelConfig, receivers []string) error {
	if config.SMTPHost == "" || len(receivers) == 0 {
		return fmt.Errorf("邮件配置不完整")
	}

	raw, err := s.buildEmailMessage(message, config, receivers)
	if err != nil {
		return err
	}

	var auth smtp.Auth
	if strings.TrimSpace(config.SMTPUser) != "" {
		auth = smtp.PlainAuth("", config.SMTPUser, config.SMTPPassword, config.SMTPHost)
	}

	addr := fmt.Sprintf("%s:%d", config.SMTPHost, config.SMTPPort)
	return s.sendSMTP(addr, config, receivers, raw, auth)
}

func normalizeSMTPSecurity(value string, port int) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "ssl":
		return "ssl"
	case "starttls":
		return "starttls"
	case "none":
		return "none"
	}
	if port == 465 {
		return "ssl"
	}
	return "starttls"
}

func (s *AlertService) sendSMTP(addr string, config AlertChannelConfig, receivers []string, raw []byte, auth smtp.Auth) error {
	tlsConfig := &tls.Config{
		ServerName: config.SMTPHost,
		MinVersion: tls.VersionTLS12,
	}

	security := normalizeSMTPSecurity(config.SMTPSecurity, config.SMTPPort)
	explicitStartTLS := strings.EqualFold(strings.TrimSpace(config.SMTPSecurity), "starttls")
	var client *smtp.Client
	var err error
	safeDial := newSafeAlertDialContext(20 * time.Second)
	ctx := context.Background()
	if s.testDelivery != nil {
		ctx = s.testDelivery.ctx
	}
	var stopCancel func() bool
	setDeadline := func(conn net.Conn) {
		deadline := time.Now().Add(time.Minute)
		if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
			deadline = end
		}
		_ = conn.SetDeadline(deadline)
		if s.testDelivery != nil {
			stopCancel = context.AfterFunc(ctx, func() { _ = conn.Close() })
		}
	}
	defer func() {
		if stopCancel != nil {
			stopCancel()
		}
	}()
	dialPlain := func() (*smtp.Client, error) {
		conn, err := safeDial(ctx, "tcp", addr)
		if err != nil {
			return nil, err
		}
		setDeadline(conn)
		client, err := smtp.NewClient(conn, config.SMTPHost)
		if err != nil {
			_ = conn.Close()
		}
		return client, err
	}

	switch security {
	case "ssl":
		rawConn, err := safeDial(ctx, "tcp", addr)
		if err != nil {
			return err
		}
		tlsConn := tls.Client(rawConn, tlsConfig)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = rawConn.Close()
			return err
		}
		setDeadline(tlsConn)
		client, err = smtp.NewClient(tlsConn, config.SMTPHost)
		if err != nil {
			_ = tlsConn.Close()
			return err
		}
	case "none":
		client, err = dialPlain()
		if err != nil {
			return err
		}
	case "starttls":
		client, err = dialPlain()
		if err != nil {
			return err
		}
		if ok, _ := client.Extension("STARTTLS"); !ok {
			if explicitStartTLS {
				_ = client.Close()
				return fmt.Errorf("SMTP server does not support STARTTLS")
			}
			break
		}
		if err := client.StartTLS(tlsConfig); err != nil {
			_ = client.Close()
			return err
		}
	default:
		return fmt.Errorf("unsupported SMTP security mode: %s", security)
	}
	defer client.Close()

	return sendSMTPWithClient(client, auth, config.FromEmail, receivers, raw, s.testDelivery == nil)
}

func sendSMTPWithClient(client *smtp.Client, auth smtp.Auth, from string, receivers []string, raw []byte, requireQuit bool) error {
	if auth != nil {
		if ok, _ := client.Extension("AUTH"); ok {
			if err := client.Auth(auth); err != nil {
				return err
			}
		} else {
			return fmt.Errorf("SMTP server does not support AUTH")
		}
	}
	if err := client.Mail(from); err != nil {
		return err
	}
	for _, receiver := range receivers {
		if err := client.Rcpt(receiver); err != nil {
			return err
		}
	}
	writer, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := writer.Write(raw); err != nil {
		_ = writer.Close()
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	if requireQuit {
		return client.Quit()
	}
	// The server accepted DATA. A channel test can report acceptance now.
	return nil
}

func (s *AlertService) buildEmailMessage(message AlertMessage, config AlertChannelConfig, receivers []string) ([]byte, error) {
	if len(receivers) == 0 {
		return nil, fmt.Errorf("邮件接收人不能为空")
	}

	fromName := strings.TrimSpace(config.FromName)
	if fromName == "" {
		if isHostInspectionEmailMessage(message) {
			fromName = hostInspectionEmailBrand
		} else {
			fromName = "OpsHub"
		}
	}
	subject := strings.TrimSpace(message.SubjectText)
	if subject == "" {
		subject = fmt.Sprintf("[%s] %s - %s", message.getCategoryTitle(), message.displayResourceName(), message.getAlertTitle())
	}

	headers := []struct {
		key   string
		value string
	}{
		{"From", fmt.Sprintf("%s <%s>", fromName, config.FromEmail)},
		{"To", strings.Join(receivers, ", ")},
		{"Subject", subject},
		{"MIME-Version", "1.0"},
	}

	if message.IdempotencyKey != "" {
		headers = append(headers, struct{ key, value string }{"Message-ID", fmt.Sprintf("<%x@opshub.inspection>", sha256.Sum256([]byte(message.IdempotencyKey)))})
	}
	var buf bytes.Buffer
	for _, header := range headers {
		buf.WriteString(header.key)
		buf.WriteString(": ")
		buf.WriteString(sanitizeEmailHeader(header.value))
		buf.WriteString("\r\n")
	}

	body := s.buildEmailBody(message)
	if isHostInspectionEmailMessage(message) {
		body = buildHostInspectionEmailHTML(message)
	}
	if len(message.Attachments) == 0 {
		buf.WriteString("Content-Type: text/html; charset=UTF-8\r\n")
		buf.WriteString("\r\n")
		buf.WriteString(body)
		return buf.Bytes(), nil
	}

	writer := multipart.NewWriter(&buf)
	buf.WriteString("Content-Type: multipart/mixed; boundary=\"")
	buf.WriteString(writer.Boundary())
	buf.WriteString("\"\r\n")
	buf.WriteString("\r\n")

	htmlHeader := textproto.MIMEHeader{}
	htmlHeader.Set("Content-Type", "text/html; charset=UTF-8")
	htmlPart, err := writer.CreatePart(htmlHeader)
	if err != nil {
		return nil, err
	}
	if _, err := htmlPart.Write([]byte(body)); err != nil {
		return nil, err
	}

	for _, attachment := range message.Attachments {
		filename := sanitizeAttachmentFilename(attachment.Filename)
		contentType := strings.TrimSpace(sanitizeEmailHeader(attachment.ContentType))
		if contentType == "" {
			contentType = "application/octet-stream"
		}

		attachmentHeader := textproto.MIMEHeader{}
		attachmentHeader.Set("Content-Type", contentType)
		attachmentHeader.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
		attachmentHeader.Set("Content-Transfer-Encoding", "base64")
		part, err := writer.CreatePart(attachmentHeader)
		if err != nil {
			return nil, err
		}
		if _, err := part.Write([]byte(wrapBase64(attachment.Data))); err != nil {
			return nil, err
		}
	}

	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func isHostInspectionEmailMessage(message AlertMessage) bool {
	switch strings.TrimSpace(message.ResourceType) {
	case "host_inspection_report", "host_inspection_batch", "host_inspection_schedule":
		return true
	default:
		return strings.HasPrefix(strings.TrimSpace(message.AlertType), "host_inspection_")
	}
}

func buildHostInspectionEmailHTML(message AlertMessage) string {
	resourceType := strings.TrimSpace(message.ResourceType)
	alertType := strings.TrimSpace(message.AlertType)
	title := "主机巡检报告"
	switch resourceType {
	case "host_inspection_batch":
		title = "主机巡检汇总报告"
	case "host_inspection_schedule":
		title = "定时巡检报告"
	default:
		if strings.HasPrefix(alertType, "host_inspection_batch") {
			title = "主机巡检汇总报告"
		}
		if strings.HasPrefix(alertType, "host_inspection_schedule") {
			title = "定时巡检报告"
		}
	}
	rows := []struct {
		label string
		value string
	}{
		{"报告对象", html.EscapeString(firstNonEmptyMonitorField(message.ResourceName, message.ResourceTarget, "-"))},
		{"状态", html.EscapeString(firstNonEmptyMonitorField(message.Status, "-"))},
		{"时间", html.EscapeString(firstNonEmptyMonitorField(message.Timestamp, "-"))},
	}
	if len(message.Attachments) > 0 {
		names := make([]string, 0, len(message.Attachments))
		for _, item := range message.Attachments {
			names = append(names, html.EscapeString(item.Filename))
		}
		rows = append(rows, struct {
			label string
			value string
		}{"附件", strings.Join(names, "<br>")})
	}
	var body strings.Builder
	body.WriteString(`<div style="font-family:Arial,'Microsoft YaHei',sans-serif;max-width:680px;margin:0 auto;border:1px solid #e5e7eb;border-radius:8px;overflow:hidden;">`)
	body.WriteString(`<div style="background:#2563eb;color:#fff;padding:18px 24px;font-size:20px;font-weight:700;">` + html.EscapeString(title) + `</div>`)
	body.WriteString(`<div style="padding:20px 24px;background:#fff;">`)
	if message.Inspection != nil {
		body.WriteString(buildHostInspectionScheduleSummaryHTML(message.Inspection))
	} else {
		body.WriteString(`<div style="margin-bottom:16px;line-height:1.7;color:#374151;">` + escapeEmailText(message.Message) + `</div>`)
	}
	body.WriteString(`<table style="width:100%;border-collapse:collapse;">`)
	for _, row := range rows {
		body.WriteString(`<tr>`)
		body.WriteString(`<td style="width:110px;padding:10px;border-bottom:1px solid #f1f5f9;color:#6b7280;">` + html.EscapeString(row.label) + `</td>`)
		body.WriteString(`<td style="padding:10px;border-bottom:1px solid #f1f5f9;color:#111827;">` + row.value + `</td>`)
		body.WriteString(`</tr>`)
	}
	body.WriteString(`</table>`)
	body.WriteString(`<div style="margin-top:18px;color:#9ca3af;font-size:12px;">此邮件由 ` + hostInspectionEmailBrand + ` 自动发送，请勿回复。</div>`)
	body.WriteString(`</div></div>`)
	return body.String()
}

func buildHostInspectionScheduleSummaryHTML(card *HostInspectionScheduleAlertCardData) string {
	if card == nil {
		return ""
	}
	var body strings.Builder
	body.WriteString(`<table style="width:100%;border-collapse:collapse;margin-bottom:16px;background:#f9fafb;border:1px solid #eef2f7;">`)
	writeHostInspectionSummaryRow(&body, "任务", escapeEmailValue(card.TaskName))
	writeHostInspectionSummaryRow(&body, "批次", escapeEmailValue(card.BatchNo))
	writeHostInspectionSummaryRow(&body, "结果", escapeEmailValue(card.Result))
	writeHostInspectionSummaryRow(&body, "数据范围", escapeEmailValue(card.MetricWindow))
	writeHostInspectionSummaryRow(&body, "耗时", escapeEmailValue(card.Duration))
	writeHostInspectionSummaryRow(&body, "完成时间", escapeEmailValue(card.FinishedAt))
	writeHostInspectionSummaryRow(&body, "主机结果", html.EscapeString(fmt.Sprintf("总数 %d，成功 %d，失败 %d，运行中 %d，跳过 %d", card.TotalHosts, card.SuccessCount, card.FailedCount, card.RunningCount, card.SkippedCount)))
	writeHostInspectionSummaryRow(&body, "巡检主机", escapeEmailValue(hostInspectionNoticeHostList(card)))
	writeHostInspectionSummaryRow(&body, "风险统计", html.EscapeString(fmt.Sprintf("严重 %d，高危 %d，警告 %d，信息 %d", card.CriticalCount, card.HighCount, card.WarningCount, card.InfoCount)))
	writeHostInspectionSummaryRow(&body, "重点风险", buildHostInspectionFindingSummaryHTML(card.PriorityFindings, card.PriorityFindingTotal))
	if len(card.FailedHosts) > 0 || card.FailedHostTotal > 0 {
		writeHostInspectionSummaryRow(&body, "失败主机", buildHostInspectionFailedHostSummaryHTML(card.FailedHosts, card.FailedHostTotal))
	}
	body.WriteString(`</table>`)
	return body.String()
}

func writeHostInspectionSummaryRow(body *strings.Builder, label, valueHTML string) {
	body.WriteString(`<tr>`)
	body.WriteString(`<td style="width:96px;padding:8px 10px;color:#6b7280;vertical-align:top;">` + html.EscapeString(label) + `</td>`)
	body.WriteString(`<td style="padding:8px 10px;color:#111827;line-height:1.7;border-bottom:1px solid #edf2f7;">` + valueHTML + `</td>`)
	body.WriteString(`</tr>`)
}

func buildHostInspectionFindingSummaryHTML(findings []HostInspectionScheduleAlertFindingData, totals ...int) string {
	total := inspectionNoticeTotal(len(findings), totals)
	if len(findings) == 0 {
		if total > 0 {
			return fmt.Sprintf("%d 条，明细请查看巡检报告", total)
		}
		return "无"
	}
	lines := make([]string, 0, len(findings))
	for index, finding := range findings {
		if index >= feishuCardFindingLimit {
			break
		}
		target := strings.TrimSpace(strings.Join(compactEmailParts(finding.HostIP, finding.HostName), " / "))
		if target == "" {
			target = "-"
		}
		lines = append(lines, html.EscapeString(fmt.Sprintf("%d. %s：%s（%s）", index+1, target, firstNonEmptyMonitorField(finding.Title, "-"), firstNonEmptyMonitorField(finding.Severity, "-"))))
	}
	if remaining := total - min(len(findings), feishuCardFindingLimit); remaining > 0 {
		lines = append(lines, fmt.Sprintf("另有 %d 条重点风险", remaining))
	}
	return strings.Join(lines, "<br>")
}

func buildHostInspectionFailedHostSummaryHTML(hosts []HostInspectionScheduleAlertFailedHostData, totals ...int) string {
	total := inspectionNoticeTotal(len(hosts), totals)
	if len(hosts) == 0 && total > 0 {
		return fmt.Sprintf("%d 台，明细请查看巡检报告", total)
	}
	lines := make([]string, 0, len(hosts))
	for index, host := range hosts {
		if index >= feishuCardFailedHostLimit {
			break
		}
		target := strings.TrimSpace(strings.Join(compactEmailParts(host.HostIP, host.HostName), " / "))
		if target == "" {
			target = "-"
		}
		reason := firstNonEmptyMonitorField(host.Reason, host.Status, "-")
		lines = append(lines, html.EscapeString(fmt.Sprintf("%d. %s：%s", index+1, target, reason)))
	}
	if remaining := total - min(len(hosts), feishuCardFailedHostLimit); remaining > 0 {
		lines = append(lines, fmt.Sprintf("另有 %d 台失败主机", remaining))
	}
	return strings.Join(lines, "<br>")
}

func compactEmailParts(values ...string) []string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && value != "-" {
			parts = append(parts, value)
		}
	}
	return parts
}

func escapeEmailValue(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		value = "-"
	}
	return escapeEmailText(value)
}

func escapeEmailText(value string) string {
	value = strings.ReplaceAll(html.EscapeString(value), "\r\n", "\n")
	value = strings.ReplaceAll(value, "\r", "\n")
	return strings.ReplaceAll(value, "\n", "<br>")
}

func firstNonEmptyMonitorField(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func sanitizeEmailHeader(value string) string {
	value = strings.ReplaceAll(value, "\r", "")
	value = strings.ReplaceAll(value, "\n", "")
	return value
}

func sanitizeAttachmentFilename(filename string) string {
	filename = sanitizeEmailHeader(strings.TrimSpace(filename))
	filename = strings.NewReplacer("/", "_", "\\", "_", `"`, "_").Replace(filename)
	if filename == "" {
		return "attachment.bin"
	}
	return filename
}

func wrapBase64(data []byte) string {
	encoded := base64.StdEncoding.EncodeToString(data)
	if len(encoded) <= 76 {
		return encoded
	}

	var wrapped strings.Builder
	for len(encoded) > 76 {
		wrapped.WriteString(encoded[:76])
		wrapped.WriteString("\r\n")
		encoded = encoded[76:]
	}
	wrapped.WriteString(encoded)
	return wrapped.String()
}

// buildEmailBody 构建邮件内容
func (s *AlertService) buildEmailBody(message AlertMessage) string {
	if message.isHostInspectionSchedule() {
		return s.buildHostInspectionScheduleEmailBody(message)
	}

	return fmt.Sprintf(`
<!DOCTYPE html>
<html>
<head>
    <meta charset="UTF-8">
    <style>
        body { font-family: Arial, sans-serif; line-height: 1.6; color: #333; }
        .container { max-width: 600px; margin: 0 auto; padding: 20px; }
        .header { background: #f44336; color: white; padding: 20px; text-align: center; }
        .content { background: #f9f9f9; padding: 20px; border-radius: 5px; margin-top: 20px; }
        .info-item { margin: 10px 0; padding: 10px; background: white; border-left: 4px solid #f44336; }
        .footer { text-align: center; margin-top: 20px; color: #999; font-size: 12px; }
    </style>
</head>
<body>
    <div class="container">
        <div class="header">
            <h2>%s</h2>
        </div>
        <div class="content">
            <h3>%s</h3>
            <div class="info-item"><strong>%s:</strong> %s</div>
            <div class="info-item"><strong>目标:</strong> %s</div>
            <div class="info-item"><strong>状态:</strong> %s</div>
            <div class="info-item"><strong>消息:</strong> %s</div>
            <div class="info-item"><strong>时间:</strong> %s</div>
            %s
        </div>
        <div class="footer">
            <p>此邮件由系统自动发送，请勿回复。</p>
        </div>
    </div>
</body>
</html>
`, message.getCategoryTitle(), message.getAlertTitle(), message.getResourceLabel(), message.displayResourceName(), message.displayResourceTarget(), message.getStatusText(), message.Message, message.Timestamp, s.getDetailInfo(message))
}

func (s *AlertService) buildHostInspectionScheduleEmailBody(message AlertMessage) string {
	escapedMessage := strings.ReplaceAll(html.EscapeString(message.Message), "\n", "<br>")
	escapedTimestamp := html.EscapeString(message.Timestamp)

	return fmt.Sprintf(`
<!DOCTYPE html>
<html>
<head>
    <meta charset="UTF-8">
    <style>
        body { font-family: Arial, sans-serif; line-height: 1.6; color: #333; }
        .container { max-width: 600px; margin: 0 auto; padding: 20px; }
        .header { background: #1677ff; color: white; padding: 20px; text-align: center; }
        .content { background: #f9f9f9; padding: 20px; border-radius: 5px; margin-top: 20px; }
        .info-item { margin: 10px 0; padding: 10px; background: white; border-left: 4px solid #1677ff; }
        .footer { text-align: center; margin-top: 20px; color: #999; font-size: 12px; }
    </style>
</head>
<body>
    <div class="container">
        <div class="header">
            <h2>主机巡检通知</h2>
        </div>
        <div class="content">
            <div class="info-item">%s</div>
            <div class="info-item">时间：%s</div>
        </div>
        <div class="footer">
            <p>此邮件由系统自动发送，请勿回复。</p>
        </div>
    </div>
</body>
</html>
`, escapedMessage, escapedTimestamp)
}

// sendWeChat 发送企业微信通知
func (s *AlertService) sendWeChat(message AlertMessage, config AlertChannelConfig, receivers *[]ReceiverInfo) error {
	if config.WeChatWebhook == "" {
		return fmt.Errorf("企业微信Webhook未配置")
	}

	content := fmt.Sprintf("**%s**\n\n**%s**: %s\n**目标**: %s\n**状态**: %s\n**消息**: %s\n**时间**: %s",
		message.getCategoryTitle(), message.getResourceLabel(), message.displayResourceName(), message.displayResourceTarget(), message.getStatusText(), message.Message, message.Timestamp)
	if message.isHostInspectionSchedule() {
		content = formatHostInspectionScheduleAlertText(message, "**%s**")
	}

	// 如果提供了接收人，添加@提醒
	if receivers != nil && len(*receivers) > 0 {
		content += "\n\n**告知对象**: "
		for i, receiver := range *receivers {
			if i > 0 {
				content += ", "
			}
			content += "<@" + receiver.WeChatID + ">"
		}
	}

	webhookData := map[string]interface{}{
		"msgtype": "text",
		"text": map[string]string{
			"content": content,
		},
	}

	return s.sendWebhookRequest(config.WeChatWebhook, webhookData)
}

// sendDingTalk 发送钉钉通知
func (s *AlertService) sendDingTalk(message AlertMessage, config AlertChannelConfig, receivers *[]ReceiverInfo) error {
	if config.DingTalkWebhook == "" {
		return fmt.Errorf("钉钉Webhook未配置")
	}

	content := fmt.Sprintf("## %s\n\n**%s**: %s\n**目标**: %s\n**状态**: %s\n**消息**: %s\n**时间**: %s",
		message.getCategoryTitle(), message.getResourceLabel(), message.displayResourceName(), message.displayResourceTarget(), message.getStatusText(), message.Message, message.Timestamp)
	if message.isHostInspectionSchedule() {
		content = formatHostInspectionScheduleAlertText(message, "## %s")
	}

	// 如果提供了接收人，添加@提醒
	var atMobiles []string
	if receivers != nil && len(*receivers) > 0 {
		content += "\n\n**告知对象**: "
		for i, receiver := range *receivers {
			if i > 0 {
				content += ", "
			}
			content += "@" + receiver.DingTalkID
			if receiver.Phone != "" {
				atMobiles = append(atMobiles, receiver.Phone)
			}
		}
	}

	webhookData := map[string]interface{}{
		"msgtype": "markdown",
		"markdown": map[string]interface{}{
			"title": message.getAlertTitle(),
			"text":  content,
		},
	}

	// 添加@提醒信息
	if len(atMobiles) > 0 {
		webhookData["at"] = map[string]interface{}{
			"atMobiles": atMobiles,
			"isAtAll":   false,
		}
	}

	return s.sendWebhookRequest(config.DingTalkWebhook, webhookData)
}

// sendFeishu 发送飞书通知
func (s *AlertService) sendFeishu(message AlertMessage, config AlertChannelConfig, receivers *[]ReceiverInfo) error {
	if config.FeishuWebhook == "" {
		return fmt.Errorf("飞书Webhook未配置")
	}

	if message.isHostInspectionSchedule() {
		webhookData := buildHostInspectionScheduleFeishuCard(message, receivers)
		return s.sendWebhookRequest(config.FeishuWebhook, webhookData)
	}
	if strings.TrimSpace(message.ResourceType) == "host" {
		return s.sendWebhookRequest(config.FeishuWebhook, buildHostAlertFeishuCard(message, receivers))
	}

	// 构建富文本内容
	textElements := buildFeishuTextElements(message)

	// 如果提供了接收人，添加@提醒
	if receivers != nil && len(*receivers) > 0 {
		textElements = append(textElements, map[string]interface{}{
			"tag": "text", "text": "\n\n告知对象: ",
		})
		for _, receiver := range *receivers {
			if receiver.FeishuID != "" {
				textElements = append(textElements, map[string]interface{}{
					"tag":     "at",
					"user_id": receiver.FeishuID,
				})
				textElements = append(textElements, map[string]interface{}{
					"tag":  "text",
					"text": " ",
				})
			}
		}
	}

	webhookData := map[string]interface{}{
		"msg_type": "post",
		"content": map[string]interface{}{
			"post": map[string]interface{}{
				"zh_cn": map[string]interface{}{
					"title":   message.getAlertTitle(),
					"content": [][]map[string]interface{}{textElements},
				},
			},
		},
	}

	jsonData, _ := json.MarshalIndent(webhookData, "", "  ")
	_ = jsonData // Keep marshaled data for webhook

	err := s.sendWebhookRequest(config.FeishuWebhook, webhookData)
	return err
}

const (
	feishuCardTextLimit       = 500
	feishuCardFindingLimit    = 5
	feishuCardFailedHostLimit = 5
)

func buildHostInspectionScheduleFeishuCard(message AlertMessage, receivers *[]ReceiverInfo) map[string]interface{} {
	elements := buildHostInspectionScheduleFeishuCardElements(message)
	if receiverText := buildFeishuCardReceiverText(receivers); receiverText != "" {
		elements = append(elements, map[string]interface{}{
			"tag": "div",
			"text": map[string]interface{}{
				"tag":     "lark_md",
				"content": receiverText,
			},
		})
	}
	if strings.TrimSpace(message.Timestamp) != "" {
		elements = append(elements, map[string]interface{}{
			"tag": "note",
			"elements": []map[string]interface{}{
				{"tag": "plain_text", "content": "通知时间：" + strings.TrimSpace(message.Timestamp)},
			},
		})
	}
	return map[string]interface{}{
		"msg_type": "interactive",
		"card": map[string]interface{}{
			"config": map[string]interface{}{
				"wide_screen_mode": true,
			},
			"header": map[string]interface{}{
				"template": feishuHostInspectionCardTemplate(message),
				"title": map[string]interface{}{
					"tag":     "plain_text",
					"content": "主机巡检通知",
				},
			},
			"elements": elements,
		},
	}
}

func buildHostInspectionScheduleFeishuCardElements(message AlertMessage) []map[string]interface{} {
	card := message.Inspection
	if card == nil {
		content := limitFeishuCardText(strings.TrimSpace(message.Message))
		if content == "" {
			content = "暂无巡检详情"
			if strings.TrimSpace(message.ResourceName) != "" {
				content = fmt.Sprintf("巡检任务：%s\n%s", strings.TrimSpace(message.ResourceName), content)
			}
		}
		return []map[string]interface{}{
			{
				"tag": "div",
				"text": map[string]interface{}{
					"tag":     "lark_md",
					"content": content,
				},
			},
		}
	}
	elements := []map[string]interface{}{
		{
			"tag": "div",
			"fields": []map[string]interface{}{
				feishuCardField("任务", card.TaskName),
				feishuCardField("结果", card.Result),
				feishuCardField("批次", card.BatchNo),
				feishuCardField("数据范围", card.MetricWindow),
				feishuCardField("耗时", card.Duration),
				feishuCardField("完成时间", card.FinishedAt),
			},
		},
		{"tag": "hr"},
		{
			"tag": "div",
			"text": map[string]interface{}{
				"tag": "lark_md",
				"content": fmt.Sprintf("**主机结果**\n总数 %d｜成功 %d｜失败 %d｜运行中 %d｜跳过 %d\n**巡检主机**\n%s",
					card.TotalHosts,
					card.SuccessCount,
					card.FailedCount,
					card.RunningCount,
					card.SkippedCount,
					limitFeishuCardText(hostInspectionNoticeHostList(card)),
				),
			},
		},
		{
			"tag": "div",
			"text": map[string]interface{}{
				"tag": "lark_md",
				"content": fmt.Sprintf("**风险统计**\n严重 %d｜高危 %d｜警告 %d｜信息 %d",
					card.CriticalCount,
					card.HighCount,
					card.WarningCount,
					card.InfoCount,
				),
			},
		},
		{
			"tag": "div",
			"text": map[string]interface{}{
				"tag":     "lark_md",
				"content": buildFeishuCardPriorityFindingText(card.PriorityFindings, card.PriorityFindingTotal),
			},
		},
	}
	if len(card.FailedHosts) > 0 || card.FailedHostTotal > 0 {
		elements = append(elements, map[string]interface{}{
			"tag": "div",
			"text": map[string]interface{}{
				"tag":     "lark_md",
				"content": buildFeishuCardFailedHostText(card.FailedHosts, card.FailedHostTotal),
			},
		})
	}
	return elements
}

func feishuCardField(label string, value string) map[string]interface{} {
	return map[string]interface{}{
		"is_short": true,
		"text": map[string]interface{}{
			"tag":     "lark_md",
			"content": fmt.Sprintf("**%s**\n%s", label, firstNonEmptyString(limitFeishuCardText(value), "-")),
		},
	}
}

func buildFeishuCardPriorityFindingText(findings []HostInspectionScheduleAlertFindingData, totals ...int) string {
	total := inspectionNoticeTotal(len(findings), totals)
	if len(findings) == 0 {
		if total > 0 {
			return fmt.Sprintf("**重点风险**\n%d 条，明细请查看巡检报告", total)
		}
		return "**重点风险**\n无"
	}
	lines := []string{"**重点风险**"}
	for i, finding := range findings {
		if i >= feishuCardFindingLimit {
			break
		}
		lines = append(lines, fmt.Sprintf("%d. %s / %s：%s（%s）",
			i+1,
			firstNonEmptyString(finding.HostIP, "-"),
			firstNonEmptyString(finding.HostName, "-"),
			firstNonEmptyString(limitFeishuCardText(finding.Title), "-"),
			firstNonEmptyString(finding.Severity, "-"),
		))
	}
	if remaining := total - min(len(findings), feishuCardFindingLimit); remaining > 0 {
		lines = append(lines, fmt.Sprintf("另有 %d 条重点风险", remaining))
	}
	return strings.Join(lines, "\n")
}

func buildFeishuCardFailedHostText(failedHosts []HostInspectionScheduleAlertFailedHostData, totals ...int) string {
	total := inspectionNoticeTotal(len(failedHosts), totals)
	if len(failedHosts) == 0 && total > 0 {
		return fmt.Sprintf("**失败主机**\n%d 台，明细请查看巡检报告", total)
	}
	lines := []string{"**失败主机**"}
	for i, failed := range failedHosts {
		if i >= feishuCardFailedHostLimit {
			break
		}
		lines = append(lines, fmt.Sprintf("%d. %s / %s：%s",
			i+1,
			firstNonEmptyString(failed.HostIP, "-"),
			firstNonEmptyString(failed.HostName, "-"),
			firstNonEmptyString(limitFeishuCardText(failed.Reason), failed.Status),
		))
	}
	if remaining := total - min(len(failedHosts), feishuCardFailedHostLimit); remaining > 0 {
		lines = append(lines, fmt.Sprintf("另有 %d 台失败主机", remaining))
	}
	return strings.Join(lines, "\n")
}

func inspectionNoticeTotal(known int, totals []int) int {
	if len(totals) > 0 {
		return max(known, totals[0])
	}
	return known
}

func hostInspectionNoticeHostList(card *HostInspectionScheduleAlertCardData) string {
	if len(card.HostIPs) == 0 {
		return "-"
	}
	ips := card.HostIPs[:min(len(card.HostIPs), 10)]
	text := strings.Join(ips, "、")
	if total := max(card.TotalHosts, len(card.HostIPs)); total > len(ips) && len(ips) == 10 {
		text += fmt.Sprintf(" 等 %d 台", total)
	}
	return text
}

func buildFeishuCardReceiverText(receivers *[]ReceiverInfo) string {
	if receivers == nil || len(*receivers) == 0 {
		return ""
	}
	mentions := make([]string, 0, len(*receivers))
	for _, receiver := range *receivers {
		feishuID := strings.TrimSpace(receiver.FeishuID)
		if !isSafeFeishuMentionID(feishuID) {
			continue
		}
		mentions = append(mentions, fmt.Sprintf("<at id=%s></at>", feishuID))
	}
	if len(mentions) == 0 {
		return ""
	}
	return "**告知对象**：" + strings.Join(mentions, " ")
}

func isSafeFeishuMentionID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func feishuHostInspectionCardTemplate(message AlertMessage) string {
	switch strings.ToLower(strings.TrimSpace(message.Severity)) {
	case "critical", "error", "failed", "timeout", "canceled":
		return "red"
	case "warning", "high", "partial_failed":
		return "orange"
	case "info", "success":
		return "green"
	default:
		switch strings.ToLower(strings.TrimSpace(message.Status)) {
		case "failed", "timeout", "canceled":
			return "red"
		case "partial_failed", "warning":
			return "orange"
		case "success":
			return "green"
		default:
			return "blue"
		}
	}
}

func limitFeishuCardText(value string) string {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\r\n", "\n"))
	value = strings.ReplaceAll(value, "\r", "\n")
	if len([]rune(value)) <= feishuCardTextLimit {
		return value
	}
	runes := []rune(value)
	return string(runes[:feishuCardTextLimit]) + "..."
}

func buildFeishuTextElements(message AlertMessage) []map[string]interface{} {
	textElements := []map[string]interface{}{
		{"tag": "text", "text": fmt.Sprintf("%s: %s\n", message.getResourceLabel(), message.displayResourceName())},
		{"tag": "text", "text": fmt.Sprintf("目标: %s\n", message.displayResourceTarget())},
		{"tag": "text", "text": fmt.Sprintf("状态: %s\n", message.getStatusText())},
		{"tag": "text", "text": fmt.Sprintf("消息: %s\n", message.Message)},
		{"tag": "text", "text": fmt.Sprintf("时间: %s", message.Timestamp)},
	}

	// 如果有响应时间，添加该信息
	if message.ResponseTime > 0 {
		textElements = append(textElements, map[string]interface{}{
			"tag": "text", "text": fmt.Sprintf("\n响应时间: %d ms", message.ResponseTime),
		})
	}

	// 如果有SSL过期时间，添加该信息
	if message.SSLExpiry != "" {
		textElements = append(textElements, map[string]interface{}{
			"tag": "text", "text": fmt.Sprintf("\nSSL过期时间: %s", message.SSLExpiry),
		})
	}

	return textElements
}

func formatHostInspectionScheduleAlertText(message AlertMessage, headingFormat string) string {
	return fmt.Sprintf("%s\n\n%s\n\n时间：%s",
		fmt.Sprintf(headingFormat, "主机巡检通知"),
		message.Message,
		message.Timestamp)
}

// sendWebhook 发送自定义Webhook
func (s *AlertService) sendWebhook(message AlertMessage, config AlertChannelConfig) error {
	if config.WebhookURL == "" {
		return fmt.Errorf("Webhook URL未配置")
	}

	webhookData := map[string]interface{}{
		"alertType":      message.AlertType,
		"resourceType":   message.ResourceType,
		"resourceId":     message.ResourceID,
		"resourceName":   message.displayResourceName(),
		"resourceTarget": message.displayResourceTarget(),
		"metric":         message.Metric,
		"severity":       message.Severity,
		"currentValue":   message.CurrentValue,
		"thresholdValue": message.ThresholdValue,
		"domain":         message.Domain,
		"status":         message.Status,
		"message":        message.Message,
		"responseTime":   message.ResponseTime,
		"sslExpiry":      message.SSLExpiry,
		"timestamp":      message.Timestamp,
	}
	if message.Inspection != nil {
		webhookData["inspection"] = message.Inspection
	}

	return s.sendWebhookRequestWithKey(config.WebhookURL, webhookData, message.IdempotencyKey)
}

// sendWebhookRequest 发送Webhook请求
func (s *AlertService) sendWebhookRequest(url string, data interface{}) error {
	return s.sendWebhookRequestWithKey(url, data, "")
}

func (s *AlertService) sendWebhookRequestWithKey(url string, data interface{}, key string) error {
	jsonData, err := json.Marshal(data)
	if err != nil {
		return err
	}

	ctx := context.Background()
	if s.testDelivery != nil {
		ctx = s.testDelivery.ctx
	}
	insecureTLS := strings.EqualFold(strings.TrimSpace(os.Getenv("OPSHUB_ALLOW_INSECURE_ALERT_WEBHOOK_TLS")), "true")
	client := &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			DialContext: newSafeAlertDialContext(10 * time.Second),
			TLSClientConfig: &tls.Config{
				MinVersion:         tls.VersionTLS12,
				InsecureSkipVerify: insecureTLS,
			},
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewBuffer(jsonData))
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("HTTP请求失败: %w", err)
	}
	defer resp.Body.Close()
	if s.testDelivery != nil {
		return checkAlertChannelTestReceipt(resp, s.testDelivery.channelType)
	}

	// 读取响应体以获取更多信息
	body := make([]byte, 1024)
	n, _ := resp.Body.Read(body)
	if n > 0 {
		var respData map[string]interface{}
		if err := json.Unmarshal(body[:n], &respData); err == nil {
			// 飞书返回的格式: {"code": 0, "msg": "success"}
			if code, ok := respData["code"].(float64); ok && code != 0 {
				return fmt.Errorf("API返回错误: code=%v, msg=%v", code, respData["msg"])
			}
		}
	}

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Webhook返回错误状态: %d, body: %s", resp.StatusCode, string(body[:n]))
	}

	return nil
}

// 辅助方法
func (m AlertMessage) isHostInspectionSchedule() bool {
	return m.ResourceType == "host_inspection_schedule"
}

func (m AlertMessage) getAlertTitle() string {
	if m.isHostInspectionSchedule() {
		return "主机巡检通知"
	}

	switch m.AlertType {
	case alertChannelTestType:
		return "【测试】OpsCenter 告警通道"
	case "availability_down":
		return "服务不可用"
	case "availability_repeat":
		return "服务持续不可用"
	case "availability_recovered":
		return "服务已恢复"
	case "availability_certificate":
		return "服务证书即将到期"
	case "domain_down":
		return "域名无法访问"
	case "high_response_time":
		return "响应时间过高"
	case "ssl_expiring":
		return "SSL证书即将过期"
	case "ssl_expired":
		return "SSL证书已过期"
	case "ssl_invalid":
		return "SSL证书无效"
	case "high_cpu_usage":
		return "CPU使用率过高"
	case "high_memory_usage":
		return "内存使用率过高"
	case "high_disk_usage":
		return "磁盘使用率过高"
	case "agent_offline":
		return "Agent离线"
	case "database_backup_schedule_failed":
		return "数据库备份调度失败"
	case "database_backup_cleanup_failed":
		return "数据库备份清理失败"
	case "database_backup_failed":
		return "数据库备份失败"
	case "database_backup_no_recent_success":
		return "无近期成功备份"
	case "database_backup_missing_full":
		return "缺少全量基线"
	case "database_backup_chain_broken":
		return "备份链异常"
	case "database_backup_rpo_breached":
		return "RPO 超时"
	case "database_backup_log_gap":
		return "日志链缺口"
	case "database_restore_drill_stale":
		return "恢复演练过期"
	case "database_restore_drill_failed":
		return "恢复演练失败"
	case "database_backup_runner_unavailable":
		return "Runner 不可用"
	case "database_backup_runner_tool_failed":
		return "Runner 工具异常"
	case "database_backup_storage_failed":
		return "存储姿态异常"
	case "database_backup_alert_test":
		return "数据库告警测试"
	case "kubernetes_node_not_ready":
		return "节点 NotReady"
	case "kubernetes_node_cpu_high":
		return "节点 CPU 使用率过高"
	case "kubernetes_node_memory_high":
		return "节点内存使用率过高"
	case "kubernetes_pod_restarts_high":
		return "Pod 重启增长"
	case "kubernetes_workload_unavailable_replicas":
		return "工作负载不可用副本"
	case "kubernetes_target_down":
		return "Prometheus Target Down"
	default:
		if m.ResourceType == "database_backup" {
			return "数据库备份恢复告警"
		}
		if m.ResourceType == "host" {
			return "主机监控告警"
		}
		if strings.HasPrefix(m.ResourceType, "kubernetes_") {
			return "Kubernetes 监控告警"
		}
		return "监控告警"
	}
}

func (m AlertMessage) getStatusText() string {
	switch m.Status {
	case "normal":
		return "正常"
	case "abnormal":
		return "异常"
	case "warning":
		return "告警"
	case "critical":
		return "严重"
	case "offline":
		return "离线"
	case "failed":
		return "失败"
	case "success":
		return "成功"
	case "resolved":
		return "已恢复"
	case "firing":
		return "告警中"
	default:
		if m.Status != "" {
			return m.Status
		}
		return "未知"
	}
}

func (s *AlertService) getDetailInfo(message AlertMessage) string {
	var detail string
	if message.CurrentValue != nil {
		detail += fmt.Sprintf(`<div class="info-item"><strong>当前值:</strong> %s</div>`, message.getValueText(*message.CurrentValue))
	}
	if message.ThresholdValue != nil {
		detail += fmt.Sprintf(`<div class="info-item"><strong>阈值:</strong> %s</div>`, message.getValueText(*message.ThresholdValue))
	}
	if message.Metric != "" {
		detail += fmt.Sprintf(`<div class="info-item"><strong>指标:</strong> %s</div>`, message.getMetricLabel())
	}
	if message.ResponseTime > 0 {
		detail += fmt.Sprintf(`<div class="info-item"><strong>响应时间:</strong> %d ms</div>`, message.ResponseTime)
	}
	if message.SSLExpiry != "" {
		detail += fmt.Sprintf(`<div class="info-item"><strong>SSL过期时间:</strong> %s</div>`, message.SSLExpiry)
	}
	return detail
}

func (m AlertMessage) getCategoryTitle() string {
	if m.AlertType == alertChannelTestType {
		return m.getAlertTitle()
	}
	if m.ResourceType == "availability" {
		return "可用性监控通知"
	}
	if m.isHostInspectionSchedule() {
		return "主机巡检通知"
	}

	if m.ResourceType == "database_backup" {
		return "数据库备份恢复告警"
	}
	if m.ResourceType == "host" {
		return "主机监控告警"
	}
	if strings.HasPrefix(m.ResourceType, "kubernetes_") {
		return "Kubernetes 监控告警"
	}
	return "域名监控告警"
}

func (m AlertMessage) getResourceLabel() string {
	if m.AlertType == alertChannelTestType {
		return "通道"
	}
	if m.ResourceType == "availability" {
		return "监控目标"
	}
	if m.isHostInspectionSchedule() {
		return "巡检任务"
	}

	if m.ResourceType == "database_backup" {
		return "数据库实例"
	}
	if m.ResourceType == "host" {
		return "主机"
	}
	switch m.ResourceType {
	case "kubernetes_cluster":
		return "Kubernetes 集群"
	case "kubernetes_node":
		return "Kubernetes 节点"
	case "kubernetes_namespace":
		return "Kubernetes 命名空间"
	case "kubernetes_workload":
		return "Kubernetes 工作负载"
	case "kubernetes_pod":
		return "Kubernetes Pod"
	}
	return "域名"
}

func (m AlertMessage) displayResourceName() string {
	if m.ResourceName != "" {
		return m.ResourceName
	}
	if m.Domain != "" {
		return m.Domain
	}
	return "-"
}

func (m AlertMessage) displayResourceTarget() string {
	if m.ResourceTarget != "" {
		return m.ResourceTarget
	}
	if m.Domain != "" {
		return m.Domain
	}
	return "-"
}

func (m AlertMessage) getMetricLabel() string {
	switch m.Metric {
	case "cpu_usage":
		return "CPU使用率"
	case "memory_usage":
		return "内存使用率"
	case "disk_usage":
		return "磁盘使用率"
	case "agent_offline":
		return "Agent上报时延"
	case "backup_failed":
		return "备份失败"
	case "backup_success_gap":
		return "成功备份间隔"
	case "rpo_lag":
		return "RPO 延迟"
	case "restore_drill_stale":
		return "恢复演练"
	case "runner_status":
		return "Runner 状态"
	case "barman_status":
		return "Barman 状态"
	case "storage_posture":
		return "存储姿态"
	case "log_archive_status":
		return "日志归档状态"
	case "backup_alert_test":
		return "告警通道测试"
	case "backup_risk":
		return "备份链路风险"
	case "node_ready":
		return "节点 Ready"
	case "unavailable_replicas":
		return "不可用副本"
	case "restart_count":
		return "重启次数"
	case "target_up":
		return "Target Down 数量"
	default:
		if m.Metric != "" {
			return m.Metric
		}
		return "-"
	}
}

func (m AlertMessage) getValueText(value float64) string {
	if m.Metric == "agent_offline" {
		return fmt.Sprintf("%.0f 秒", value)
	}
	if m.Metric == "node_ready" {
		if value >= 1 {
			return "正常"
		}
		return "异常"
	}
	if m.Metric == "target_up" {
		return fmt.Sprintf("%.0f 个 Down", value)
	}
	if m.Metric == "unavailable_replicas" {
		return fmt.Sprintf("%.0f 个", value)
	}
	if m.Metric == "restart_count" {
		return fmt.Sprintf("%.0f 次", value)
	}
	return fmt.Sprintf("%.2f%%", value)
}
