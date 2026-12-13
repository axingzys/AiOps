package aiops

import (
	"bufio"
	"bytes"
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

	biz "github.com/ydcloud-dy/opshub/internal/biz/aiops"
	systembiz "github.com/ydcloud-dy/opshub/internal/biz/system"
	assetdata "github.com/ydcloud-dy/opshub/internal/data/asset"
	"gorm.io/gorm"
)

func ValidateEndpointURL(baseURL string, allowPrivate bool) error {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return errors.New("请填写有效的 HTTP 或 HTTPS 模型服务地址")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(baseURL, "\r\n") {
		return errors.New("模型服务地址不得包含内嵌账号密码或查询参数")
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		if err := checkTargetIP(ip, allowPrivate); err != nil {
			return err
		}
	} else if !allowPrivate && strings.EqualFold(host, "localhost") {
		return errors.New("当前未开启内网推理地址访问，如需连接本地或内网 Ollama/vLLM 请开启「允许访问内网推理地址」")
	}
	return nil
}

func checkTargetIP(ip net.IP, allowPrivate bool) error {
	if ip == nil {
		return errors.New("无效的目标 IP")
	}
	if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return errors.New("禁止访问链路本地、未指定或多播地址（含云元数据地址）")
	}
	if !allowPrivate && (ip.IsLoopback() || ip.IsPrivate()) {
		return errors.New("目标解析为内网或本地地址，请开启「允许访问内网推理地址」后再连接私有模型")
	}
	return nil
}

func newSafeHTTPClient(timeout time.Duration, allowPrivate bool) *http.Client {
	dialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy: nil, // Explicit direct connection, do not leak model keys to ambient proxies
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil || len(ips) == 0 {
				return nil, fmt.Errorf("解析模型域名失败: %w", err)
			}
			for _, candidate := range ips {
				if err := checkTargetIP(candidate.IP, allowPrivate); err != nil {
					return nil, err
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: timeout,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   timeout + 5*time.Second,
	}
}

// PrepareAndSaveConfig validates, encrypts (or safely retains) the API key, and persists to sys_config.
func PrepareAndSaveConfig(ctx context.Context, db *gorm.DB, incoming biz.Config, plainKey string, clearKey bool) (biz.Config, error) {
	existing := biz.LoadConfig(ctx, db)

	incoming.Provider = strings.TrimSpace(incoming.Provider)
	if incoming.Provider == "" {
		incoming.Provider = "deepseek"
	}
	incoming.BaseURL = strings.TrimRight(strings.TrimSpace(incoming.BaseURL), "/")
	incoming.Model = strings.TrimSpace(incoming.Model)

	if incoming.TimeoutSeconds < 10 || incoming.TimeoutSeconds > 120 {
		return incoming, errors.New("模型超时时间需在 10 ~ 120 秒之间")
	}
	if incoming.SnapshotRetentionDays < 3 || incoming.SnapshotRetentionDays > 180 {
		incoming.SnapshotRetentionDays = 30
	}
	if incoming.RunAuditRetentionDays < 7 || incoming.RunAuditRetentionDays > 365 {
		incoming.RunAuditRetentionDays = 90
	}

	if incoming.Enabled || incoming.BaseURL != "" {
		if incoming.BaseURL == "" {
			return incoming, errors.New("启用智能研判模型时必须填写服务地址 BaseURL")
		}
		if err := ValidateEndpointURL(incoming.BaseURL, incoming.AllowPrivateEndpoint); err != nil {
			return incoming, err
		}
	}
	if incoming.Enabled && incoming.Model == "" {
		return incoming, errors.New("启用智能研判模型时必须填写模型名称（如 deepseek-chat）")
	}

	trimmedKey := strings.TrimSpace(plainKey)
	switch {
	case clearKey:
		incoming.KeyCipher = ""
	case trimmedKey != "" && trimmedKey != "******":
		if incoming.BaseURL == "" {
			return incoming, errors.New("保存密钥前请先填写模型服务地址")
		}
		cipher, err := assetdata.EncryptResourceSecret(ctx, db, biz.SecretKeyNamespace, 1, trimmedKey)
		if err != nil {
			return incoming, fmt.Errorf("加密保存模型密钥失败: %w", err)
		}
		incoming.KeyCipher = cipher
	default:
		// Retain existing key unless BaseURL host changed!
		if existing.KeyCipher != "" && existing.BaseURL != "" && incoming.BaseURL != existing.BaseURL {
			uOld, _ := url.Parse(existing.BaseURL)
			uNew, _ := url.Parse(incoming.BaseURL)
			if uOld == nil || uNew == nil || !strings.EqualFold(uOld.Host, uNew.Host) {
				return incoming, errors.New("更换模型服务域名时，请重新输入新服务的 API Key 或勾选清除旧密钥")
			}
		}
		incoming.KeyCipher = existing.KeyCipher
	}
	incoming.KeyConfigured = incoming.KeyCipher != ""

	stored := incoming
	rawBytes, err := json.Marshal(stored)
	if err != nil {
		return incoming, err
	}

	var row systembiz.SysConfig
	tx := db.WithContext(ctx)
	err = tx.Unscoped().Where("`key` = ?", biz.ConfigKey).Limit(1).Find(&row).Error
	if err != nil {
		return incoming, err
	}
	if row.ID == 0 {
		row = systembiz.SysConfig{
			Key:    biz.ConfigKey,
			Value:  string(rawBytes),
			Type:   "json",
			Group:  "aiops",
			Remark: "全链路智能运维(AIOps)配置",
		}
		if err := tx.Create(&row).Error; err != nil {
			return incoming, err
		}
	} else {
		if err := tx.Unscoped().Model(&systembiz.SysConfig{}).Where("id = ?", row.ID).Updates(map[string]any{
			"value":      string(rawBytes),
			"type":       "json",
			"group":      "aiops",
			"deleted_at": nil,
		}).Error; err != nil {
			return incoming, err
		}
	}

	incoming.KeyCipher = ""
	return incoming, nil
}

func resolveAPIKey(ctx context.Context, db *gorm.DB, cfg biz.Config, overridePlainKey string) (string, error) {
	if k := strings.TrimSpace(overridePlainKey); k != "" && k != "******" {
		return k, nil
	}
	if cfg.KeyCipher == "" {
		return "", nil
	}
	plain, err := assetdata.DecryptResourceSecret(ctx, db, biz.SecretKeyNamespace, 1, cfg.KeyCipher)
	if err != nil {
		return "", errors.New("解密已保存的模型密钥失败，请重新录入密钥")
	}
	return plain, nil
}

func isReasonerModel(modelName string) bool {
	low := strings.ToLower(strings.TrimSpace(modelName))
	return strings.Contains(low, "reasoner") || strings.Contains(low, "-r1") || strings.HasSuffix(low, "r1") || strings.Contains(low, "qwq")
}

type LLMCallOutput struct {
	RawContent       string
	ReasoningText    string
	PromptTokens     int
	CompletionTokens int
	LatencyMs        int64
}

func InvokeModel(
	ctx context.Context,
	db *gorm.DB,
	cfg biz.Config,
	overridePlainKey string,
	bundleJSON []byte,
	scenario biz.ScenarioType,
	stream bool,
	onReasoningDelta func(delta string),
) (LLMCallOutput, error) {
	var out LLMCallOutput
	if err := ValidateEndpointURL(cfg.BaseURL, cfg.AllowPrivateEndpoint); err != nil {
		return out, err
	}
	apiKey, err := resolveAPIKey(ctx, db, cfg, overridePlainKey)
	if err != nil {
		return out, err
	}

	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout < 10*time.Second {
		timeout = 45 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	endpoint := strings.TrimRight(cfg.BaseURL, "/") + "/chat/completions"
	reasoner := isReasonerModel(cfg.Model)

	reqBody := map[string]any{
		"model": cfg.Model,
		"messages": []map[string]string{
			{"role": "system", "content": BuildSystemPrompt(scenario)},
			{"role": "user", "content": string(bundleJSON)},
		},
		"max_tokens": 1800,
		"stream":     stream,
	}
	if !reasoner {
		reqBody["temperature"] = 0.1
		if strings.EqualFold(cfg.Provider, "deepseek") || strings.EqualFold(cfg.Provider, "openai") || strings.EqualFold(cfg.Provider, "qwen") {
			reqBody["response_format"] = map[string]string{"type": "json_object"}
		}
	} else {
		reqBody["max_tokens"] = 3200
	}

	encoded, err := json.Marshal(reqBody)
	if err != nil {
		return out, err
	}

	start := time.Now()
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(encoded))
	if err != nil {
		return out, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if stream {
		httpReq.Header.Set("Accept", "text/event-stream")
	}
	if apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	}

	client := newSafeHTTPClient(timeout, cfg.AllowPrivateEndpoint)
	resp, err := client.Do(httpReq)
	if err != nil {
		out.LatencyMs = time.Since(start).Milliseconds()
		return out, fmt.Errorf("连接模型服务失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errSnippet, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		out.LatencyMs = time.Since(start).Milliseconds()
		return out, fmt.Errorf("模型服务返回 HTTP %d: %s", resp.StatusCode, biz.SafeTruncateUTF8(biz.RedactText(string(errSnippet)), 240))
	}

	if !stream || !strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		rawResp, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
		out.LatencyMs = time.Since(start).Milliseconds()
		if err != nil {
			return out, err
		}
		var parsed struct {
			Choices []struct {
				Message struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
				} `json:"message"`
			} `json:"choices"`
			Usage struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal(rawResp, &parsed); err != nil || len(parsed.Choices) == 0 {
			return out, errors.New("解析模型响应失败")
		}
		out.RawContent = parsed.Choices[0].Message.Content
		out.ReasoningText = biz.SafeTruncateUTF8(parsed.Choices[0].Message.ReasoningContent, 16<<10)
		out.PromptTokens = parsed.Usage.PromptTokens
		out.CompletionTokens = parsed.Usage.CompletionTokens
		if out.ReasoningText != "" && onReasoningDelta != nil {
			onReasoningDelta(out.ReasoningText)
		}
		return out, nil
	}

	// Parse SSE stream chunks
	var contentBuf strings.Builder
	var reasonBuf strings.Builder
	scanner := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	scanner.Buffer(make([]byte, 0, 64<<10), 256<<10)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage,omitempty"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue
		}
		if chunk.Usage != nil {
			out.PromptTokens = chunk.Usage.PromptTokens
			out.CompletionTokens = chunk.Usage.CompletionTokens
		}
		if len(chunk.Choices) > 0 {
			d := chunk.Choices[0].Delta
			if d.ReasoningContent != "" {
				if reasonBuf.Len() < 16<<10 {
					reasonBuf.WriteString(d.ReasoningContent)
				}
				if onReasoningDelta != nil {
					onReasoningDelta(d.ReasoningContent)
				}
			}
			if d.Content != "" && contentBuf.Len() < 128<<10 {
				contentBuf.WriteString(d.Content)
			}
		}
	}
	out.LatencyMs = time.Since(start).Milliseconds()
	if err := scanner.Err(); err != nil {
		return out, fmt.Errorf("读取流式响应中断: %w", err)
	}
	out.RawContent = contentBuf.String()
	out.ReasoningText = biz.SafeTruncateUTF8(reasonBuf.String(), 16<<10)
	return out, nil
}

type ConnectivityTestResult struct {
	Success   bool   `json:"success"`
	LatencyMs int64  `json:"latencyMs"`
	Model     string `json:"model"`
	Verdict   string `json:"verdict"`
	Message   string `json:"message"`
}

func TestModelConnectivity(ctx context.Context, db *gorm.DB, incoming biz.Config, plainKey string) (ConnectivityTestResult, error) {
	saved := biz.LoadConfig(ctx, db)
	if incoming.KeyCipher == "" {
		incoming.KeyCipher = saved.KeyCipher
	}
	incoming.BaseURL = strings.TrimRight(strings.TrimSpace(incoming.BaseURL), "/")
	incoming.Model = strings.TrimSpace(incoming.Model)
	if incoming.BaseURL == "" || incoming.Model == "" {
		return ConnectivityTestResult{}, errors.New("请先填写模型服务地址与模型名称")
	}
	if incoming.TimeoutSeconds < 10 || incoming.TimeoutSeconds > 120 {
		incoming.TimeoutSeconds = 30
	}

	now := time.Now()
	probe := biz.ContextBundle{
		Scenario:      biz.ScenarioK8sPod,
		ScenarioLabel: "模型连通性与结构化输出自检",
		SubjectTitle:  "connectivity-probe-pod",
		SubjectStatus: "warning",
		WindowStart:   now.Add(-5 * time.Minute),
		WindowEnd:     now,
		Layers: []biz.LayerSummary{
			{
				Key:      biz.LayerL1Instance,
				Title:    biz.LayerTitle(biz.LayerL1Instance),
				Status:   biz.LayerStatusAnomaly,
				Headline: "自检样例：Pod 启动读取配置失败退出 (exitCode=1)",
				Facts: []biz.EvidenceFact{
					{ID: "E1", Layer: biz.LayerL1Instance, Category: "容器状态", Severity: "warning", Title: "容器 exitCode=1，非 137 OOMKilled"},
				},
			},
			{
				Key:      biz.LayerL4InfraNode,
				Title:    biz.LayerTitle(biz.LayerL4InfraNode),
				Status:   biz.LayerStatusHealthy,
				Headline: "自检样例：所在节点 CPU 18% / 内存 42% / 磁盘 IO 正常",
				Facts: []biz.EvidenceFact{
					{ID: "E2", Layer: biz.LayerL4InfraNode, Category: "节点资源", Severity: "normal", Title: "节点 CPU 18%，内存 42%，无压力"},
				},
			},
		},
	}
	rawBundle, err := SanitizeAndNumberBundle(&probe)
	if err != nil {
		return ConnectivityTestResult{}, err
	}
	callOut, err := InvokeModel(ctx, db, incoming, plainKey, rawBundle, biz.ScenarioK8sPod, false, nil)
	if err != nil {
		return ConnectivityTestResult{
			Success:   false,
			LatencyMs: callOut.LatencyMs,
			Model:     incoming.Model,
			Message:   err.Error(),
		}, err
	}
	parsed, err := ParseEliminationJSON(callOut.RawContent)
	if err != nil {
		return ConnectivityTestResult{
			Success:   false,
			LatencyMs: callOut.LatencyMs,
			Model:     incoming.Model,
			Message:   "连接成功但结构化 JSON 解析失败: " + err.Error(),
		}, err
	}
	normalized := biz.ValidateAndNormalizeResult(&probe, parsed)
	return ConnectivityTestResult{
		Success:   true,
		LatencyMs: callOut.LatencyMs,
		Model:     incoming.Model,
		Verdict:   normalized.Verdict,
		Message:   fmt.Sprintf("模型连接正常，四维结构化 JSON 校验通过（耗时 %d ms）", callOut.LatencyMs),
	}, nil
}
