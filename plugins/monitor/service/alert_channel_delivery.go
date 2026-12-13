package service

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/textproto"
	"net/url"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

const alertChannelTestType = "alert_channel_test"

// A test uses one sender scoped to the request and one saved channel.
type alertChannelTestDelivery struct {
	ctx         context.Context
	channelType string
}

// AlertChannelTestError is safe to return to the caller. Provider bodies and
// transport errors can echo webhook tokens, usernames or connection strings.
type AlertChannelTestError struct {
	Status  int
	Message string
}

func (e *AlertChannelTestError) Error() string { return e.Message }

func SendAlertChannelTest(ctx context.Context, channel model.AlertChannel, recipient string) *AlertChannelTestError {
	var config AlertChannelConfig
	if err := applyAlertChannelConfig(&config, &channel); err != nil {
		return &AlertChannelTestError{http.StatusBadRequest, "通道配置格式无效，请检查并重新保存"}
	}
	recipient = strings.TrimSpace(recipient)
	if channel.ChannelType == "email" {
		if !validTestEmail(recipient) {
			return &AlertChannelTestError{http.StatusBadRequest, "请输入一个有效的测试收件邮箱"}
		}
		if strings.TrimSpace(config.SMTPHost) == "" || config.SMTPPort < 1 || config.SMTPPort > 65535 || !validTestEmail(config.FromEmail) {
			return &AlertChannelTestError{http.StatusBadRequest, "请检查通道的 SMTP 服务器、端口和发件人邮箱"}
		}
		if err := validateAlertTargetHost(ctx, config.SMTPHost); err != nil {
			return &AlertChannelTestError{http.StatusBadRequest, "告警通道 SMTP 目标地址受保护或不可达"}
		}
	} else {
		if recipient != "" {
			return &AlertChannelTestError{http.StatusBadRequest, "该通道使用已保存的接收地址"}
		}
		target, supported := map[string]string{
			"webhook":  config.WebhookURL,
			"wechat":   config.WeChatWebhook,
			"dingtalk": config.DingTalkWebhook,
			"feishu":   config.FeishuWebhook,
		}[channel.ChannelType]
		if !supported {
			return &AlertChannelTestError{http.StatusBadRequest, "不支持测试此通道类型"}
		}
		if err := validateAlertChannelTestURL(ctx, target); err != nil {
			return err
		}
	}

	msg := AlertMessage{
		AlertType:      alertChannelTestType,
		ResourceType:   "alert_channel",
		ResourceID:     channel.ID,
		ResourceName:   channel.Name,
		ResourceTarget: channel.ChannelType,
		Status:         "测试",
		Message:        "【测试】这是一条 OpsCenter 告警通道测试通知。",
		Timestamp:      time.Now().Format("2006-01-02 15:04:05"),
	}
	msg.SubjectText = msg.getAlertTitle()
	s := &AlertService{testDelivery: &alertChannelTestDelivery{ctx: ctx, channelType: channel.ChannelType}}

	var err error
	switch channel.ChannelType {
	case "email":
		err = s.sendEmail(msg, config, []string{recipient})
	case "webhook":
		err = s.sendWebhook(msg, config)
	case "wechat":
		err = s.sendWeChat(msg, config, nil)
	case "dingtalk":
		err = s.sendDingTalk(msg, config, nil)
	case "feishu":
		err = s.sendFeishu(msg, config, nil)
	}
	if err == nil {
		return nil
	}
	return describeAlertChannelTestError(ctx, channel.ChannelType, err)
}

func validTestEmail(value string) bool {
	address, err := mail.ParseAddress(value)
	return err == nil && address.Address == value && len(value) <= 254
}

func validateAlertChannelTestURL(ctx context.Context, raw string) *AlertChannelTestError {
	target, err := url.Parse(raw)
	if err != nil || target.Hostname() == "" || target.User != nil || (target.Scheme != "https" && target.Scheme != "http") {
		return &AlertChannelTestError{http.StatusBadRequest, "请检查通道保存的 Webhook 地址"}
	}
	if err := validateAlertTargetHost(ctx, target.Hostname()); err != nil {
		return &AlertChannelTestError{http.StatusBadRequest, "告警通道 Webhook 目标地址受保护或不可达"}
	}
	return nil
}

func checkAlertChannelTestReceipt(resp *http.Response, channelType string) error {
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &AlertChannelTestError{http.StatusBadGateway, fmt.Sprintf("通知服务返回 HTTP %d", resp.StatusCode)}
	}
	if channelType == "webhook" {
		return nil
	}

	const maxReceiptBytes = 16 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReceiptBytes+1))
	if err != nil {
		return err
	}
	var receipt map[string]json.RawMessage
	if len(body) > maxReceiptBytes || json.Unmarshal(body, &receipt) != nil {
		return &AlertChannelTestError{http.StatusBadGateway, "通知服务返回的回执格式无效"}
	}
	keys := []string{"errcode"}
	if channelType == "feishu" {
		keys = []string{"code", "StatusCode"}
	}
	received := false
	for _, key := range keys {
		value, ok := receipt[key]
		if !ok {
			continue
		}
		var code *int
		if json.Unmarshal(value, &code) != nil || code == nil {
			return &AlertChannelTestError{http.StatusBadGateway, "通知服务返回的回执格式无效"}
		}
		if *code != 0 {
			return &AlertChannelTestError{http.StatusBadGateway, fmt.Sprintf("通知服务拒收（业务码 %d），请核对机器人配置", *code)}
		}
		received = true
	}
	if !received {
		return &AlertChannelTestError{http.StatusBadGateway, "通知服务回执缺少结果码"}
	}
	return nil
}

func describeAlertChannelTestError(ctx context.Context, channelType string, err error) *AlertChannelTestError {
	var testError *AlertChannelTestError
	if errors.As(err, &testError) {
		return testError
	}
	var networkError net.Error
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || (errors.As(err, &networkError) && networkError.Timeout()) {
		return &AlertChannelTestError{http.StatusGatewayTimeout, "发送超时，请先检查测试目标是否已收到消息"}
	}
	var tlsError *tls.CertificateVerificationError
	if errors.As(err, &tlsError) {
		return &AlertChannelTestError{http.StatusBadGateway, "通知服务的 TLS 证书校验失败"}
	}
	if channelType == "email" {
		var smtpError *textproto.Error
		if errors.As(err, &smtpError) {
			switch smtpError.Code {
			case 530, 534, 535:
				return &AlertChannelTestError{http.StatusBadGateway, fmt.Sprintf("SMTP 认证失败（状态码 %d）", smtpError.Code)}
			default:
				return &AlertChannelTestError{http.StatusBadGateway, fmt.Sprintf("SMTP 服务器拒收（状态码 %d）", smtpError.Code)}
			}
		}
		return &AlertChannelTestError{http.StatusBadGateway, "SMTP 连接或投递失败，请检查服务器和发件配置"}
	}
	return &AlertChannelTestError{http.StatusBadGateway, "连接通知服务失败，请检查通道地址和网络"}
}
