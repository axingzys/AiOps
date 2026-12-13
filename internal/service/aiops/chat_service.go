package aiops

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	biz "github.com/ydcloud-dy/opshub/internal/biz/aiops"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
)

const maxAgenticToolRounds = 8

var (
	chatFollowUpsBlockRe = regexp.MustCompile(`(?s)<<FOLLOWUPS:\s*(\[.*?\])\s*>>`)
	dsmlArtifactCutRe    = regexp.MustCompile(`(?s)<[｜|]+(?:DSML|tool[_▁]calls)[｜|]+.*$`)
	dsmlInvokeBlockRe    = regexp.MustCompile(`(?s)<[｜|]+DSML[｜|]+\s*invoke\s+name="([^"]+)"\s*>(.*?)</[｜|]+DSML[｜|]+\s*invoke\s*>`)
	dsmlParamBlockRe     = regexp.MustCompile(`(?s)<[｜|]+DSML[｜|]+\s*parameter\s+name="([^"]+)"(?:\s+string="(true|false)")?\s*>(.*?)</[｜|]+DSML[｜|]+\s*parameter\s*>`)
)

type ChatMessageVO struct {
	ID            uint64        `json:"id"`
	SessionID     uint64        `json:"sessionId"`
	Role          string        `json:"role"` // user | assistant | tool
	Content       string        `json:"content"`
	ReasoningText string        `json:"reasoningText,omitempty"`
	ToolCallID    string        `json:"toolCallId,omitempty"`
	ToolName      string        `json:"toolName,omitempty"`
	ToolMeta      *ChatToolMeta `json:"toolMeta,omitempty"`
	FollowUps     []string      `json:"followUps,omitempty"`
	CreatedAt     string        `json:"createdAt"`
}

type ChatSessionVO struct {
	ID              uint64              `json:"id"`
	Title           string              `json:"title"`
	AnchorScenario  string              `json:"anchorScenario,omitempty"`
	AnchorTargetKey string              `json:"anchorTargetKey,omitempty"`
	AnchorTarget    *biz.DiagnosisTarget `json:"anchorTarget,omitempty"`
	BaseRunID       uint64              `json:"baseRunId,omitempty"`
	AutoApproveSSH  bool                `json:"autoApproveSsh"`
	Status          string              `json:"status"`
	UpdatedAt       string              `json:"updatedAt"`
}

type ChatSessionDetailVO struct {
	Session          ChatSessionVO   `json:"session"`
	Messages         []ChatMessageVO `json:"messages"`
	QuickSuggestions []string        `json:"quickSuggestions"`
}

type ChatSendRequest struct {
	SessionID      uint64               `json:"sessionId,omitempty"`
	Message        string               `json:"message"`
	BaseRunID      uint64               `json:"baseRunId,omitempty"`
	AnchorTarget   *biz.DiagnosisTarget `json:"anchorTarget,omitempty"`
	AutoApproveSSH *bool                `json:"autoApproveSsh,omitempty"`
}

type ChatApproveRequest struct {
	SessionID          uint64 `json:"sessionId"`
	MessageID          uint64 `json:"messageId"`
	Approve            bool   `json:"approve"`
	AutoApproveSession bool   `json:"autoApproveSession,omitempty"`
}

func BuildInvestigationChatSystemPrompt(anchorContext string) string {
	prompt := `你是 OpsCenter 全链路智能排障与现场深潜调查专家。你可以通过受控只读工具直接检索平台资产、实时监控指标、Agent 进程/端口/磁盘快照、Kubernetes 资源与容器日志、数据库慢 SQL/锁等待、近期变更审计，并在授权 Linux 主机（含中心直连与跨网段站点网关主机）上执行单条只读 Linux 排查命令。

请严格遵守以下调查准则：
1. 事实零编造：所有指标、目录占用、进程 PID、端口连接、日志报错必须来自上下文证据或工具真实输出；若尚未获取，请直接调用对应工具核查，绝不猜测伪造。
2. 精准选工具：
   - 用户提及 IP/主机名但未知 hostId，或询问全局异常主机/告警时，先调用 find_assets_and_alerts；
   - 查看主机 CPU/内存/磁盘 IO 趋势、各挂载点分区容量、Top 进程、监听端口或目标为 Windows 主机时，调用 get_host_telemetry_and_snapshot（已包含分区使用率与端口明细，无需重复执行 df，可直接针对高占用挂载点下钻）；
   - 需要上 Linux 主机逐层下钻具体大目录(du/ls/find)、系统或应用日志文件(tail/grep/cat)、网络连接明细(ss/netstat/lsof)、服务与容器状态(systemctl status/journalctl/docker ps/docker inspect/docker logs --tail)时，调用 run_host_readonly_ssh；
   - 查询 K8s 异常 Pod、事件与容器日志时，调用 inspect_k8s_pods_and_logs；
   - 查询微服务接口变慢/高错误率、上下游调用拓扑、外部中间件虚拟节点爆炸半径、抽样慢/错调用链或按 TraceID 解包关键路径瓶颈 Span 时，调用 inspect_apm_topology_and_traces（若发现瓶颈落在关联了 Host#ID 或 DB#ID 的外部中间件，可继续联动调用 inspect_database_live_state、get_host_telemetry_and_snapshot 或 run_host_readonly_ssh 深挖底层现场！）；
   - 查询数据库锁等待、活跃会话与慢 SQL 时，调用 inspect_database_live_state。
3. 安全只读约束：调用 run_host_readonly_ssh 时，必须构造单行非阻塞只读命令，支持 ` + "`2>/dev/null`" + ` 错误流静默与最多 4 级只读过滤管道（如 ` + "`du -xh --max-depth=2 /home 2>/dev/null | sort -rh | head -n 20`" + `、` + "`docker ps -a`" + `、` + "`docker inspect <容器>`" + `、` + "`docker logs <容器> --tail 100`" + `、` + "`ss -antp | head -n 30`" + `），严禁使用 -f 持续跟随、文件写入重定向、多命令分号拼接或读取 /etc/shadow、密钥、.env 等敏感凭据路径。若目标为 Windows 主机，请直接调用 get_host_telemetry_and_snapshot，不要调用 run_host_readonly_ssh。
4. 高可读排版规范：
   - 使用结构化中文 Markdown，按 ` + "`## 【核心结论】`" + `、` + "`## 【现场核查证据】`" + `、` + "`## 【下一步建议】`" + ` 组织层次，绝不在正文中输出任何内部 DSML/XML 工具标签；
   - 当对比或展示 3 项及以上主机、容器、目录、进程或指标时，优先使用标准 Markdown 表格（` + "`| 列名 | ... |`" + `），表格前后各留一空行；
   - 在 ` + "`## 【下一步建议】`" + ` 中，不要重复罗列本轮已经执行过的相同命令；仅将尚未执行的下一步单行宿主机只读排查命令单独放入 ` + "```bash" + ` 代码块中（每块一条单行命令）；若涉及需人工进入容器或修改配置的操作，请在文字中注明需人工操作；
   - 在回答最末尾的最后一行，基于本轮真实发现的异常对象/容器/目录，附带 2~3 条尚未执行的下一步追问短句（每条 10~26 字），格式严格为：` + "`<<FOLLOWUPS: [\"追问1\", \"追问2\", \"追问3\"]>>`" + `。`

	if strings.TrimSpace(anchorContext) != "" {
		prompt += "\n\n=== 当前关联排障上下文（用户正在该对象研判现场继续追问，无需重复询问目标对象） ===\n" + anchorContext
	}
	return prompt
}

func BuildQuickFollowUpSuggestions(scenario string, target *biz.DiagnosisTarget) []string {
	switch biz.ScenarioType(scenario) {
	case biz.ScenarioHostIncident:
		return []string{
			"上机查看根分区与 /var 下占用空间最大的目录明细",
			"查看该主机当前 TCP 连接状态分布与主要监听端口",
			"核查该主机最近 60 条系统内核与关键服务错误日志",
		}
	case biz.ScenarioK8sTrace:
		return []string{
			"抽样当前最慢或报错的调用链，拆解独占耗时最高的瓶颈 Span",
			"排查下游外部中间件依赖的爆炸半径，并穿透查看关联宿主机与数据库负载",
			"核查该服务所在命名空间近期的发版记录与同 TraceID 容器报错日志",
		}
	case biz.ScenarioK8sPod, biz.ScenarioK8sWorkload:
		return []string{
			"查询该服务的 APM 调用拓扑、P95 延迟与下游外部中间件依赖健康度",
			"拉取异常容器最近 120 行错误与异常堆栈日志明细",
			"穿透核查该 Pod 所在宿主机的实时负载与 Top 进程",
		}
	case biz.ScenarioK8sNode:
		return []string{
			"上该节点宿主机查看 kubelet 与 containerd/docker 服务状态及近期错误日志",
			"核查该节点磁盘空间与高内存/高 IO 占用进程明细",
			"列出当前集群所有节点状态并对比异常节点差异",
		}
	case biz.ScenarioDatabaseDiagnosis:
		return []string{
			"深入分析当前慢 SQL 涉及的表与过滤字段，给出索引核查建议",
			"穿透查看该数据库所在宿主机的磁盘 IO、内存与进程争抢情况",
			"检查该主机近期是否有备份任务或大批量变更操作",
		}
	case biz.ScenarioSiteTopology:
		return []string{
			"列出该站点下所有主机的在线状态、活跃告警与未恢复明细",
			"上该站点内已在线的 Linux 主机测试网络路由与连通情况",
			"查看该站点近期主机变更与任务执行记录",
		}
	default:
		_ = target
		return []string{
			"帮我查一下当前平台有哪些异常告警或离线主机？",
			"查询 K8s 集群 APM 服务黄金指标，排查是否有高延迟或报错的调用链",
			"扫描 Kubernetes 集群中存在重启或未就绪的异常 Pod",
			"列出平台纳管的数据库实例并排查是否存在慢 SQL 或锁等待",
		}
	}
}

type chatModelTurnOutput struct {
	Content          string
	ReasoningContent string
	ToolCalls        []LLMToolCall
	PromptTokens     int
	CompletionTokens int
	LatencyMs        int64
}

func InvokeChatModelTurn(
	ctx context.Context,
	db *gorm.DB,
	cfg biz.Config,
	messages []map[string]any,
	tools []LLMToolDefinition,
	stream bool,
	onReasoningDelta func(string),
	onContentDelta func(string),
) (chatModelTurnOutput, error) {
	return InvokeChatModelTurnWithChoice(ctx, db, cfg, messages, tools, "auto", stream, onReasoningDelta, onContentDelta)
}

func InvokeChatModelTurnWithChoice(
	ctx context.Context,
	db *gorm.DB,
	cfg biz.Config,
	messages []map[string]any,
	tools []LLMToolDefinition,
	toolChoice string,
	stream bool,
	onReasoningDelta func(string),
	onContentDelta func(string),
) (chatModelTurnOutput, error) {
	var out chatModelTurnOutput
	if err := ValidateEndpointURL(cfg.BaseURL, cfg.AllowPrivateEndpoint); err != nil {
		return out, err
	}
	apiKey, err := resolveAPIKey(ctx, db, cfg, "")
	if err != nil {
		return out, err
	}
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout < 15*time.Second {
		timeout = 60 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	endpoint := strings.TrimRight(cfg.BaseURL, "/") + "/chat/completions"
	modelName := strings.TrimSpace(cfg.Model)
	// Ensure seamless Function Calling when DeepSeek R1 reasoner is selected globally
	if len(tools) > 0 && strings.EqualFold(cfg.Provider, "deepseek") && strings.EqualFold(modelName, "deepseek-reasoner") {
		modelName = "deepseek-chat"
	}
	reasoner := isReasonerModel(modelName)

	reqBody := map[string]any{
		"model":      modelName,
		"messages":   messages,
		"max_tokens": 3200,
		"stream":     stream,
	}
	if !reasoner {
		reqBody["temperature"] = 0.2
	}
	if len(tools) > 0 {
		reqBody["tools"] = tools
		if toolChoice == "" {
			toolChoice = "auto"
		}
		reqBody["tool_choice"] = toolChoice
	}

	encoded, err := json.Marshal(reqBody)
	if err != nil {
		return out, err
	}

	t0 := time.Now()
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
		out.LatencyMs = time.Since(t0).Milliseconds()
		return out, fmt.Errorf("连接模型服务失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errSnippet, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		out.LatencyMs = time.Since(t0).Milliseconds()
		return out, fmt.Errorf("模型服务返回 HTTP %d: %s", resp.StatusCode, biz.SafeTruncateUTF8(biz.RedactText(string(errSnippet)), 260))
	}

	if !stream || !strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		rawResp, rErr := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
		out.LatencyMs = time.Since(t0).Milliseconds()
		if rErr != nil {
			return out, rErr
		}
		var parsed struct {
			Choices []struct {
				Message struct {
					Content          string        `json:"content"`
					ReasoningContent string        `json:"reasoning_content"`
					ToolCalls        []LLMToolCall `json:"tool_calls"`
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
		m := parsed.Choices[0].Message
		out.Content = m.Content
		out.ReasoningContent = biz.SafeTruncateUTF8(m.ReasoningContent, 16<<10)
		out.ToolCalls = m.ToolCalls
		out.PromptTokens = parsed.Usage.PromptTokens
		out.CompletionTokens = parsed.Usage.CompletionTokens
		if out.ReasoningContent != "" && onReasoningDelta != nil {
			onReasoningDelta(out.ReasoningContent)
		}
		if out.Content != "" && onContentDelta != nil {
			onContentDelta(out.Content)
		}
		return out, nil
	}

	var contentBuf strings.Builder
	var reasonBuf strings.Builder
	type partialToolCall struct {
		Index int
		ID    string
		Name  string
		Args  strings.Builder
	}
	tcByIdx := map[int]*partialToolCall{}

	scanner := bufio.NewScanner(io.LimitReader(resp.Body, 2<<20))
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
					ToolCalls        []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Type     string `json:"type"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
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
		if len(chunk.Choices) == 0 {
			continue
		}
		d := chunk.Choices[0].Delta
		if d.ReasoningContent != "" {
			if reasonBuf.Len() < 16<<10 {
				reasonBuf.WriteString(d.ReasoningContent)
			}
			if onReasoningDelta != nil {
				onReasoningDelta(d.ReasoningContent)
			}
		}
		if d.Content != "" {
			if contentBuf.Len() < 128<<10 {
				contentBuf.WriteString(d.Content)
			}
			curText := contentBuf.String()
			// Suppress streaming raw internal protocol markers (DSML or FOLLOWUPS) to the browser
			if onContentDelta != nil && !dsmlArtifactCutRe.MatchString(curText) && !strings.Contains(curText, "<<FOLLOWUPS") {
				onContentDelta(d.Content)
			}
		}
		for _, tc := range d.ToolCalls {
			entry, exists := tcByIdx[tc.Index]
			if !exists {
				entry = &partialToolCall{Index: tc.Index}
				tcByIdx[tc.Index] = entry
			}
			if tc.ID != "" {
				entry.ID = tc.ID
			}
			if tc.Function.Name != "" {
				entry.Name += tc.Function.Name
			}
			if tc.Function.Arguments != "" && entry.Args.Len() < 16<<10 {
				entry.Args.WriteString(tc.Function.Arguments)
			}
		}
	}
	out.LatencyMs = time.Since(t0).Milliseconds()
	if err := scanner.Err(); err != nil {
		return out, fmt.Errorf("读取对话流响应中断: %w", err)
	}
	out.Content = contentBuf.String()
	out.ReasoningContent = biz.SafeTruncateUTF8(reasonBuf.String(), 16<<10)

	if len(tcByIdx) > 0 {
		indices := make([]int, 0, len(tcByIdx))
		for k := range tcByIdx {
			indices = append(indices, k)
		}
		sort.Ints(indices)
		for _, idx := range indices {
			item := tcByIdx[idx]
			callID := item.ID
			if callID == "" {
				callID = fmt.Sprintf("call_%d_%d", time.Now().UnixNano(), idx)
			}
			var call LLMToolCall
			call.ID = callID
			call.Type = "function"
			call.Function.Name = strings.TrimSpace(item.Name)
			call.Function.Arguments = item.Args.String()
			if call.Function.Arguments == "" {
				call.Function.Arguments = "{}"
			}
			if call.Function.Name != "" {
				out.ToolCalls = append(out.ToolCalls, call)
			}
		}
	}
	return out, nil
}

func toChatSessionVO(s biz.ChatSession) ChatSessionVO {
	vo := ChatSessionVO{
		ID:              s.ID,
		Title:           s.Title,
		AnchorScenario:  s.AnchorScenario,
		AnchorTargetKey: s.AnchorTargetKey,
		BaseRunID:       s.BaseRunID,
		AutoApproveSSH:  s.AutoApproveSSH,
		Status:          s.Status,
		UpdatedAt:       s.UpdatedAt.Local().Format("2006-01-02 15:04:05"),
	}
	if strings.TrimSpace(s.AnchorTargetJSON) != "" {
		var t biz.DiagnosisTarget
		if json.Unmarshal([]byte(s.AnchorTargetJSON), &t) == nil && t.Scenario != "" {
			vo.AnchorTarget = &t
		}
	}
	return vo
}

// StripDSMLArtifacts removes any leaked internal DeepSeek `<｜DSML｜...>` or `<|tool_calls...>` blocks.
func StripDSMLArtifacts(raw string) string {
	if raw == "" {
		return ""
	}
	cleaned := dsmlArtifactCutRe.ReplaceAllString(raw, "")
	return strings.TrimSpace(cleaned)
}

// ParseFallbackDSMLToolCalls recovers structured LLMToolCall entries if an OpenAI-compatible provider
// ever emits raw DeepSeek `<｜DSML｜invoke name="...">` XML inside `content` instead of `tool_calls`.
func ParseFallbackDSMLToolCalls(raw string, round int) (string, []LLMToolCall) {
	if !strings.Contains(raw, "DSML") {
		return raw, nil
	}
	invokes := dsmlInvokeBlockRe.FindAllStringSubmatch(raw, -1)
	if len(invokes) == 0 {
		return StripDSMLArtifacts(raw), nil
	}
	var calls []LLMToolCall
	for idx, inv := range invokes {
		fnName := strings.TrimSpace(inv[1])
		body := inv[2]
		if fnName == "" {
			continue
		}
		argsMap := map[string]any{}
		params := dsmlParamBlockRe.FindAllStringSubmatch(body, -1)
		for _, pm := range params {
			pName := strings.TrimSpace(pm[1])
			isStr := pm[2]
			pVal := strings.TrimSpace(pm[3])
			if pName == "" {
				continue
			}
			if isStr == "false" {
				if pVal == "true" {
					argsMap[pName] = true
				} else if pVal == "false" {
					argsMap[pName] = false
				} else if n, err := strconv.ParseInt(pVal, 10, 64); err == nil {
					argsMap[pName] = n
				} else if f, err := strconv.ParseFloat(pVal, 64); err == nil {
					argsMap[pName] = f
				} else {
					argsMap[pName] = pVal
				}
			} else {
				argsMap[pName] = pVal
			}
		}
		rawArgs, _ := json.Marshal(argsMap)
		var tc LLMToolCall
		tc.ID = fmt.Sprintf("call_dsml_%d_%d", round, idx)
		tc.Type = "function"
		tc.Function.Name = fnName
		tc.Function.Arguments = string(rawArgs)
		calls = append(calls, tc)
	}
	return StripDSMLArtifacts(raw), calls
}

// ExtractChatFollowUps strips any trailing <<FOLLOWUPS: [...]>> or leaked DSML block from assistant text
// and returns the cleaned Markdown along with up to 3 validated follow-up suggestions.
func ExtractChatFollowUps(raw string) (string, []string) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	var followUps []string
	matches := chatFollowUpsBlockRe.FindAllStringSubmatch(raw, -1)
	for _, m := range matches {
		if len(m) >= 2 {
			var arr []string
			if json.Unmarshal([]byte(m[1]), &arr) == nil {
				for _, item := range arr {
					t := biz.SafeTruncateUTF8(strings.TrimSpace(item), 80)
					if t != "" && len(followUps) < 3 {
						followUps = append(followUps, t)
					}
				}
			}
		}
	}
	cleaned := chatFollowUpsBlockRe.ReplaceAllString(raw, "")
	if idx := strings.Index(cleaned, "<<FOLLOWUPS"); idx >= 0 {
		cleaned = cleaned[:idx]
	}
	cleaned = StripDSMLArtifacts(cleaned)
	return strings.TrimSpace(cleaned), followUps
}

func toChatMessageVO(m biz.ChatMessage) ChatMessageVO {
	content := m.Content
	var followUps []string
	if m.Role == "assistant" {
		content, followUps = ExtractChatFollowUps(m.Content)
	}
	vo := ChatMessageVO{
		ID:            m.ID,
		SessionID:     m.SessionID,
		Role:          m.Role,
		Content:       content,
		ReasoningText: m.ReasoningText,
		ToolCallID:    m.ToolCallID,
		ToolName:      m.ToolName,
		FollowUps:     followUps,
		CreatedAt:     m.CreatedAt.Local().Format("15:04:05"),
	}
	if strings.TrimSpace(m.ToolMetaJSON) != "" {
		var meta ChatToolMeta
		if json.Unmarshal([]byte(m.ToolMetaJSON), &meta) == nil {
			vo.ToolMeta = &meta
		}
	}
	return vo
}

func (o *Orchestrator) ListChatSessions(ctx context.Context, actor biz.ActorContext, baseRunID uint64, keyword string, limit int) ([]ChatSessionVO, error) {
	if limit <= 0 || limit > 50 {
		limit = 25
	}
	q := o.db.WithContext(ctx).Where("user_id = ?", actor.UserID)
	if baseRunID > 0 {
		q = q.Where("base_run_id = ?", baseRunID)
	}
	if kw := strings.TrimSpace(keyword); kw != "" {
		q = q.Where("title LIKE ? OR anchor_target_key LIKE ?", "%"+kw+"%", "%"+kw+"%")
	}
	var rows []biz.ChatSession
	if err := q.Order("updated_at DESC, id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]ChatSessionVO, 0, len(rows))
	for _, r := range rows {
		out = append(out, toChatSessionVO(r))
	}
	return out, nil
}

func (o *Orchestrator) RenameChatSession(ctx context.Context, actor biz.ActorContext, sessionID uint64, newTitle string) (*ChatSessionVO, error) {
	title := biz.SafeTruncateUTF8(strings.TrimSpace(newTitle), 80)
	if title == "" {
		return nil, errors.New("会话标题不能为空")
	}
	var sess biz.ChatSession
	if err := o.db.WithContext(ctx).Where("id = ? AND user_id = ?", sessionID, actor.UserID).First(&sess).Error; err != nil {
		return nil, errors.New("未找到该调查对话或无权修改")
	}
	sess.Title = title
	sess.UpdatedAt = time.Now()
	if err := o.db.WithContext(ctx).Save(&sess).Error; err != nil {
		return nil, err
	}
	vo := toChatSessionVO(sess)
	return &vo, nil
}

func (o *Orchestrator) GetChatSessionDetail(ctx context.Context, actor biz.ActorContext, sessionID uint64) (*ChatSessionDetailVO, error) {
	var sess biz.ChatSession
	if err := o.db.WithContext(ctx).Where("id = ? AND user_id = ?", sessionID, actor.UserID).First(&sess).Error; err != nil {
		return nil, errors.New("未找到该调查对话会话或无访问权限")
	}
	var msgs []biz.ChatMessage
	if err := o.db.WithContext(ctx).Where("session_id = ?", sess.ID).Order("id ASC").Find(&msgs).Error; err != nil {
		return nil, err
	}
	voSession := toChatSessionVO(sess)
	voMsgs := make([]ChatMessageVO, 0, len(msgs))
	for _, m := range msgs {
		// Hide internal assistant tool-call-only empty wrapper messages if they have no text,
		// because each tool call renders directly from its own role="tool" message card!
		if m.Role == "assistant" && strings.TrimSpace(m.Content) == "" && strings.TrimSpace(m.ToolCallsJSON) != "" {
			continue
		}
		voMsgs = append(voMsgs, toChatMessageVO(m))
	}
	return &ChatSessionDetailVO{
		Session:          voSession,
		Messages:         voMsgs,
		QuickSuggestions: BuildQuickFollowUpSuggestions(sess.AnchorScenario, voSession.AnchorTarget),
	}, nil
}

func (o *Orchestrator) DeleteChatSession(ctx context.Context, actor biz.ActorContext, sessionID uint64) error {
	var sess biz.ChatSession
	if err := o.db.WithContext(ctx).Where("id = ? AND user_id = ?", sessionID, actor.UserID).First(&sess).Error; err != nil {
		return errors.New("会话不存在或无权删除")
	}
	return o.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("session_id = ?", sess.ID).Delete(&biz.ChatMessage{}).Error; err != nil {
			return err
		}
		return tx.Delete(&sess).Error
	})
}

func (o *Orchestrator) SendChatMessageStream(
	ctx context.Context,
	actor biz.ActorContext,
	req ChatSendRequest,
	emit func(StreamEvent),
) error {
	cfg := biz.LoadConfig(ctx, o.db)
	if !cfg.Enabled || strings.TrimSpace(cfg.BaseURL) == "" || strings.TrimSpace(cfg.Model) == "" {
		return errors.New("尚未启用智能运维模型服务，请先在「系统管理 → 系统配置 → 智能运维配置」中启用并配置模型")
	}
	userText := biz.SafeTruncateUTF8(strings.TrimSpace(req.Message), 4000)
	if userText == "" {
		return errors.New("提问内容不能为空")
	}

	now := time.Now()
	var sess biz.ChatSession
	if req.SessionID > 0 {
		if err := o.db.WithContext(ctx).Where("id = ? AND user_id = ?", req.SessionID, actor.UserID).First(&sess).Error; err != nil {
			return errors.New("对话会话不存在或无权访问")
		}
		if req.AutoApproveSSH != nil {
			sess.AutoApproveSSH = *req.AutoApproveSSH
		}
		// If a previous pending approval was abandoned when user typed a new question, mark old pending tool cards skipped so message history stays valid!
		o.skipAbandonedPendingToolCalls(ctx, sess.ID)
		sess.Status = "idle"
		sess.UpdatedAt = now
		_ = o.db.WithContext(ctx).Save(&sess).Error
	} else {
		autoSSH := false
		if req.AutoApproveSSH != nil {
			autoSSH = *req.AutoApproveSSH
		}
		anchorScenario := ""
		anchorTargetKey := ""
		anchorTargetJSON := ""
		if req.BaseRunID > 0 {
			var run biz.DiagnosisRun
			if o.db.WithContext(ctx).Where("id = ?", req.BaseRunID).First(&run).Error == nil {
				anchorScenario = run.Scenario
				anchorTargetKey = run.TargetKey
			}
		}
		if req.AnchorTarget != nil && req.AnchorTarget.Scenario != "" {
			anchorScenario = string(req.AnchorTarget.Scenario)
			anchorTargetKey = biz.TargetKey(*req.AnchorTarget)
			rawT, _ := json.Marshal(req.AnchorTarget)
			anchorTargetJSON = string(rawT)
		}
		sess = biz.ChatSession{
			UserID:           actor.UserID,
			Username:         actor.Username,
			Title:            biz.SafeTruncateUTF8(userText, 60),
			AnchorScenario:   anchorScenario,
			AnchorTargetKey:  anchorTargetKey,
			AnchorTargetJSON: anchorTargetJSON,
			BaseRunID:        req.BaseRunID,
			AutoApproveSSH:   autoSSH,
			Status:           "idle",
			CreatedAt:        now,
			UpdatedAt:        now,
		}
		if err := o.db.WithContext(ctx).Create(&sess).Error; err != nil {
			return fmt.Errorf("创建调查对话失败: %w", err)
		}
	}

	userMsg := biz.ChatMessage{
		SessionID: sess.ID,
		Role:      "user",
		Content:   biz.RedactText(userText),
		CreatedAt: time.Now(),
	}
	if err := o.db.WithContext(ctx).Create(&userMsg).Error; err != nil {
		return err
	}

	if emit != nil {
		emit(StreamEvent{
			Event: "session_init",
			Data: map[string]any{
				"session":     toChatSessionVO(sess),
				"userMessage": toChatMessageVO(userMsg),
			},
		})
	}

	return o.runAgenticChatLoop(ctx, actor, &sess, cfg, emit)
}

func (o *Orchestrator) ApproveChatSSHStream(
	ctx context.Context,
	actor biz.ActorContext,
	req ChatApproveRequest,
	emit func(StreamEvent),
) error {
	cfg := biz.LoadConfig(ctx, o.db)
	if !cfg.Enabled {
		return errors.New("智能运维模型未启用")
	}
	var sess biz.ChatSession
	if err := o.db.WithContext(ctx).Where("id = ? AND user_id = ?", req.SessionID, actor.UserID).First(&sess).Error; err != nil {
		return errors.New("会话不存在或无权操作")
	}
	if req.AutoApproveSession && !sess.AutoApproveSSH {
		sess.AutoApproveSSH = true
		_ = o.db.WithContext(ctx).Model(&sess).Update("auto_approve_ssh", true).Error
	}

	var msg biz.ChatMessage
	if err := o.db.WithContext(ctx).Where("id = ? AND session_id = ? AND role = 'tool'", req.MessageID, sess.ID).First(&msg).Error; err != nil {
		return errors.New("未找到待确认的上机命令卡片")
	}
	var meta ChatToolMeta
	_ = json.Unmarshal([]byte(msg.ToolMetaJSON), &meta)
	if meta.ApprovalStatus != "pending" {
		return errors.New("该命令卡片已处理，请勿重复提交")
	}

	if req.Approve {
		h, err := resolveAuthorizedHost(ctx, o.db, actor, meta.HostID, meta.HostIP)
		if err != nil {
			return err
		}
		cleanCmd, reason, ok := biz.ValidateReadOnlyHostSSHCommand(meta.Command)
		if !ok {
			return fmt.Errorf("安全护栏拒绝执行: %s", reason)
		}
		if emit != nil {
			runningMeta := meta
			runningMeta.ApprovalStatus = "running"
			emit(StreamEvent{Event: "tool_start", Data: runningMeta})
		}
		outTxt, doneMeta := o.ExecuteValidatedHostSSH(ctx, sess.ID, actor, h, meta.ViaSiteGateway, cleanCmd, meta.Purpose, "manual_approved", msg.ToolCallID)
		rawMeta, _ := json.Marshal(doneMeta)
		msg.Content = outTxt
		msg.ToolMetaJSON = string(rawMeta)
		_ = o.db.WithContext(ctx).Save(&msg).Error
		if emit != nil {
			emit(StreamEvent{Event: "tool_done", Data: toChatMessageVO(msg)})
		}
	} else {
		meta.ApprovalStatus = "skipped"
		meta.Summary = "运维人员已跳过执行该上机命令"
		rawMeta, _ := json.Marshal(meta)
		msg.Content = "运维人员选择跳过执行该命令，请基于已有证据总结分析或提供其他无需执行该命令的排查建议。"
		msg.ToolMetaJSON = string(rawMeta)
		_ = o.db.WithContext(ctx).Save(&msg).Error
		_ = o.db.WithContext(ctx).Create(&biz.HostCommandAudit{
			SessionID:      sess.ID,
			UserID:         actor.UserID,
			Username:       actor.Username,
			ClientIP:       actor.ClientIP,
			HostID:         meta.HostID,
			HostName:       meta.HostName,
			HostIP:         meta.HostIP,
			ViaSiteGateway: meta.ViaSiteGateway,
			Command:        meta.Command,
			Purpose:        meta.Purpose,
			ApprovalMode:   "skipped",
			CreatedAt:      time.Now(),
		}).Error
		if emit != nil {
			emit(StreamEvent{Event: "tool_done", Data: toChatMessageVO(msg)})
		}
	}

	// Check if there are any remaining sibling pending SSH tool calls in this session
	var allToolMsgs []biz.ChatMessage
	_ = o.db.WithContext(ctx).Where("session_id = ? AND role = 'tool'", sess.ID).Order("id ASC").Find(&allToolMsgs).Error
	for i := range allToolMsgs {
		var m ChatToolMeta
		if json.Unmarshal([]byte(allToolMsgs[i].ToolMetaJSON), &m) == nil && m.ApprovalStatus == "pending" {
			if sess.AutoApproveSSH {
				// Auto-execute remaining pending sibling SSH tool call now that session auto-approve was enabled!
				h, hErr := resolveAuthorizedHost(ctx, o.db, actor, m.HostID, m.HostIP)
				cleanCmd, _, ok := biz.ValidateReadOnlyHostSSHCommand(m.Command)
				if hErr == nil && ok {
					outTxt, doneMeta := o.ExecuteValidatedHostSSH(ctx, sess.ID, actor, h, m.ViaSiteGateway, cleanCmd, m.Purpose, "session_auto", allToolMsgs[i].ToolCallID)
					rawM, _ := json.Marshal(doneMeta)
					allToolMsgs[i].Content = outTxt
					allToolMsgs[i].ToolMetaJSON = string(rawM)
					_ = o.db.WithContext(ctx).Save(&allToolMsgs[i]).Error
					if emit != nil {
						emit(StreamEvent{Event: "tool_done", Data: toChatMessageVO(allToolMsgs[i])})
					}
					continue
				}
			}
			if emit != nil {
				emit(StreamEvent{Event: "pending_approval", Data: toChatMessageVO(allToolMsgs[i])})
			}
			return nil
		}
	}

	sess.Status = "idle"
	sess.UpdatedAt = time.Now()
	_ = o.db.WithContext(ctx).Save(&sess).Error
	return o.runAgenticChatLoop(ctx, actor, &sess, cfg, emit)
}

func (o *Orchestrator) skipAbandonedPendingToolCalls(ctx context.Context, sessionID uint64) {
	var toolMsgs []biz.ChatMessage
	_ = o.db.WithContext(ctx).Where("session_id = ? AND role = 'tool'", sessionID).Find(&toolMsgs).Error
	for i := range toolMsgs {
		var meta ChatToolMeta
		if json.Unmarshal([]byte(toolMsgs[i].ToolMetaJSON), &meta) == nil && meta.ApprovalStatus == "pending" {
			meta.ApprovalStatus = "skipped"
			meta.Summary = "已被新提问跳过"
			rawMeta, _ := json.Marshal(meta)
			toolMsgs[i].ToolMetaJSON = string(rawMeta)
			toolMsgs[i].Content = "该待确认命令已被用户跳过，继续响应最新提问。"
			_ = o.db.WithContext(ctx).Save(&toolMsgs[i]).Error
		}
	}
}

func (o *Orchestrator) loadAnchorContextText(ctx context.Context, actor biz.ActorContext, sess *biz.ChatSession) string {
	if sess.BaseRunID > 0 {
		var run biz.DiagnosisRun
		if o.db.WithContext(ctx).Where("id = ?", sess.BaseRunID).First(&run).Error == nil {
			if !actor.IsPlatformAdmin && run.OperatorID != actor.UserID {
				return ""
			}
			var sb strings.Builder
			sb.WriteString(fmt.Sprintf("研判对象: %s (targetKey=%s, scenario=%s)\n", run.SubjectTitle, run.TargetKey, run.Scenario))
			if run.VerdictSummary != "" {
				sb.WriteString(fmt.Sprintf("首诊核心结论 [%s]: %s\n", run.PrimaryCategory, run.VerdictSummary))
			}
			if run.BundleJSON != "" {
				sb.WriteString("五层取证摘要 JSON:\n")
				sb.WriteString(biz.SafeTruncateUTF8(run.BundleJSON, 14000))
			}
			return sb.String()
		}
	}
	if strings.TrimSpace(sess.AnchorTargetJSON) != "" {
		return "当前页面锚定目标: " + biz.SafeTruncateUTF8(sess.AnchorTargetJSON, 1000)
	}
	return ""
}

func (o *Orchestrator) buildLLMConversationHistory(ctx context.Context, actor biz.ActorContext, sess *biz.ChatSession) []map[string]any {
	anchorTxt := o.loadAnchorContextText(ctx, actor, sess)
	messages := []map[string]any{
		{"role": "system", "content": BuildInvestigationChatSystemPrompt(anchorTxt)},
	}

	var dbMsgs []biz.ChatMessage
	_ = o.db.WithContext(ctx).Where("session_id = ?", sess.ID).Order("id ASC").Limit(40).Find(&dbMsgs).Error

	for _, m := range dbMsgs {
		switch m.Role {
		case "user":
			messages = append(messages, map[string]any{
				"role":    "user",
				"content": m.Content,
			})
		case "assistant":
			msgObj := map[string]any{
				"role":    "assistant",
				"content": m.Content,
			}
			if strings.TrimSpace(m.ToolCallsJSON) != "" {
				var tcs []LLMToolCall
				if json.Unmarshal([]byte(m.ToolCallsJSON), &tcs) == nil && len(tcs) > 0 {
					msgObj["tool_calls"] = tcs
				}
			}
			messages = append(messages, msgObj)
		case "tool":
			content := m.Content
			if strings.TrimSpace(content) == "" {
				content = "(无输出)"
			}
			messages = append(messages, map[string]any{
				"role":         "tool",
				"tool_call_id": m.ToolCallID,
				"content":      biz.SafeTruncateUTF8(content, 12000),
			})
		}
	}
	return messages
}

func (o *Orchestrator) runAgenticChatLoop(
	ctx context.Context,
	actor biz.ActorContext,
	sess *biz.ChatSession,
	cfg biz.Config,
	emit func(StreamEvent),
) error {
	toolSpecs := BuildInvestigationToolSpecs()

	for round := 0; round < maxAgenticToolRounds; round++ {
		llmMsgs := o.buildLLMConversationHistory(ctx, actor, sess)
		toolChoice := "auto"
		if round == maxAgenticToolRounds-1 {
			// On final cap round, KEEP tools schema with tool_choice="none" so DeepSeek's constrained
			// decoder forbids raw <｜DSML｜> tags and synthesizes a complete final report cleanly!
			toolChoice = "none"
			llmMsgs = append(llmMsgs, map[string]any{
				"role":    "system",
				"content": "已达到单轮最大自动下钻步数。请勿再调用任何工具或输出 DSML/XML 标签，立即汇总目前已获取的全部真实现场证据，输出完整的结构化中文 Markdown 排障报告（包含【核心结论】【现场核查证据】【下一步建议】），并在下一步建议代码块及末尾 FOLLOWUPS 中给出剩余尚未执行的具体只读命令。",
			})
		}

		turnOut, err := InvokeChatModelTurnWithChoice(
			ctx,
			o.db,
			cfg,
			llmMsgs,
			toolSpecs,
			toolChoice,
			cfg.EnableStreaming && emit != nil,
			func(rDelta string) {
				if emit != nil {
					emit(StreamEvent{Event: "reasoning_delta", Data: map[string]string{"delta": rDelta}})
				}
			},
			func(cDelta string) {
				if emit != nil {
					emit(StreamEvent{Event: "content_delta", Data: map[string]string{"delta": cDelta}})
				}
			},
		)
		if err != nil {
			return err
		}

		// Fallback recovery if a model/proxy ever emitted DSML tool invocations inside content on a tool-enabled round
		if len(turnOut.ToolCalls) == 0 && round < maxAgenticToolRounds-1 && strings.Contains(turnOut.Content, "DSML") {
			cleanProse, recovered := ParseFallbackDSMLToolCalls(turnOut.Content, round)
			if len(recovered) > 0 {
				turnOut.Content = cleanProse
				turnOut.ToolCalls = recovered
			}
		}
		turnOut.Content = StripDSMLArtifacts(turnOut.Content)

		// Case 1: Final assistant answer (no tool calls)
		if len(turnOut.ToolCalls) == 0 {
			finalText := strings.TrimSpace(turnOut.Content)
			if finalText == "" {
				finalText = "已完成现场工具核查，请查看上方工具输出详情。"
			}
			assistantMsg := biz.ChatMessage{
				SessionID:     sess.ID,
				Role:          "assistant",
				Content:       finalText,
				ReasoningText: turnOut.ReasoningContent,
				CreatedAt:     time.Now(),
			}
			if err := o.db.WithContext(ctx).Create(&assistantMsg).Error; err != nil {
				return err
			}
			sess.Status = "idle"
			sess.UpdatedAt = time.Now()
			_ = o.db.WithContext(ctx).Save(sess).Error
			if emit != nil {
				emit(StreamEvent{
					Event: "turn_done",
					Data: map[string]any{
						"session": toChatSessionVO(*sess),
						"message": toChatMessageVO(assistantMsg),
					},
				})
			}
			return nil
		}

		// Case 2: Assistant requested 1..N tool calls
		rawTC, _ := json.Marshal(turnOut.ToolCalls)
		assistantCallMsg := biz.ChatMessage{
			SessionID:     sess.ID,
			Role:          "assistant",
			Content:       strings.TrimSpace(turnOut.Content),
			ReasoningText: turnOut.ReasoningContent,
			ToolCallsJSON: string(rawTC),
			CreatedAt:     time.Now(),
		}
		if err := o.db.WithContext(ctx).Create(&assistantCallMsg).Error; err != nil {
			return err
		}

		var pendingApprovalCards []ChatMessageVO

		for _, tc := range turnOut.ToolCalls {
			if tc.Function.Name != ToolRunHostReadonlySSH {
				if emit != nil {
					emit(StreamEvent{
						Event: "tool_start",
						Data: ChatToolMeta{
							ToolCallID:     tc.ID,
							ToolName:       tc.Function.Name,
							ToolLabel:      ToolDisplayLabel(tc.Function.Name),
							ApprovalStatus: "running",
						},
					})
				}
				outTxt, meta := o.ExecuteNonSSHTool(ctx, actor, tc)
				rawMeta, _ := json.Marshal(meta)
				toolMsg := biz.ChatMessage{
					SessionID:    sess.ID,
					Role:         "tool",
					Content:      outTxt,
					ToolCallID:   tc.ID,
					ToolName:     tc.Function.Name,
					ToolMetaJSON: string(rawMeta),
					CreatedAt:    time.Now(),
				}
				_ = o.db.WithContext(ctx).Create(&toolMsg).Error
				if emit != nil {
					emit(StreamEvent{Event: "tool_done", Data: toChatMessageVO(toolMsg)})
				}
				continue
			}

			// SSH read-only host command: validate RBAC + AST + sensitive paths first!
			host, viaGW, cleanCmd, purpose, rejectReason := o.PrepareReadOnlySSHTool(ctx, actor, tc)
			// Smart Windows Host Auto-Routing: seamlessly fall back to Agent live telemetry & snapshot instead of a hard failure
			if host != nil && strings.EqualFold(strings.TrimSpace(host.OSType), assetbiz.OSTypeWindows) {
				winArgs, _ := json.Marshal(map[string]any{"hostId": host.ID, "windowMinutes": 45})
				winTC := tc
				winTC.Function.Name = ToolGetHostTelemetry
				winTC.Function.Arguments = string(winArgs)
				outTxt, meta := o.ExecuteNonSSHTool(ctx, actor, winTC)
				meta.ToolCallID = tc.ID
				meta.ToolName = ToolGetHostTelemetry
				meta.ToolLabel = "Windows 主机自动分流 · 读取 Agent 实时快照"
				meta.Summary = fmt.Sprintf("目标 [%s] 为 Windows 系统，已自动切换至 Agent 进程/端口/磁盘快照通道", host.Name)
				rawMeta, _ := json.Marshal(meta)
				toolMsg := biz.ChatMessage{
					SessionID:    sess.ID,
					Role:         "tool",
					Content:      "[系统自动分流提示: 该主机为 Windows 系统，已自动读取其最新 Agent 实时指标、进程、端口与磁盘快照]\n" + outTxt,
					ToolCallID:   tc.ID,
					ToolName:     ToolGetHostTelemetry,
					ToolMetaJSON: string(rawMeta),
					CreatedAt:    time.Now(),
				}
				_ = o.db.WithContext(ctx).Create(&toolMsg).Error
				if emit != nil {
					emit(StreamEvent{Event: "tool_done", Data: toChatMessageVO(toolMsg)})
				}
				continue
			}
			if rejectReason != "" {
				blockedMeta := ChatToolMeta{
					ToolCallID:     tc.ID,
					ToolName:       ToolRunHostReadonlySSH,
					ToolLabel:      ToolDisplayLabel(ToolRunHostReadonlySSH),
					ViaSiteGateway: viaGW,
					Command:        biz.SafeTruncateUTF8(cleanCmd, 300),
					Purpose:        purpose,
					ApprovalStatus: "blocked",
					Summary:        rejectReason,
				}
				if host != nil {
					blockedMeta.HostID = host.ID
					blockedMeta.HostName = host.Name
					blockedMeta.HostIP = host.IP
					blockedMeta.TargetLabel = fmt.Sprintf("%s (%s)", host.Name, host.IP)
					_ = o.db.WithContext(ctx).Create(&biz.HostCommandAudit{
						SessionID:      sess.ID,
						UserID:         actor.UserID,
						Username:       actor.Username,
						ClientIP:       actor.ClientIP,
						HostID:         host.ID,
						HostName:       host.Name,
						HostIP:         host.IP,
						ViaSiteGateway: viaGW,
						Command:        biz.SafeTruncateUTF8(cleanCmd, 480),
						Purpose:        purpose,
						ApprovalMode:   "blocked",
						ErrorMessage:   biz.SafeTruncateUTF8(rejectReason, 480),
						CreatedAt:      time.Now(),
					}).Error
				}
				rawMeta, _ := json.Marshal(blockedMeta)
				toolMsg := biz.ChatMessage{
					SessionID:    sess.ID,
					Role:         "tool",
					Content:      "未能执行该 SSH 命令: " + rejectReason,
					ToolCallID:   tc.ID,
					ToolName:     ToolRunHostReadonlySSH,
					ToolMetaJSON: string(rawMeta),
					CreatedAt:    time.Now(),
				}
				_ = o.db.WithContext(ctx).Create(&toolMsg).Error
				if emit != nil {
					emit(StreamEvent{Event: "tool_done", Data: toChatMessageVO(toolMsg)})
				}
				continue
			}

			// Validated read-only SSH command!
			if sess.AutoApproveSSH {
				if emit != nil {
					emit(StreamEvent{
						Event: "tool_start",
						Data: ChatToolMeta{
							ToolCallID:     tc.ID,
							ToolName:       ToolRunHostReadonlySSH,
							ToolLabel:      ToolDisplayLabel(ToolRunHostReadonlySSH),
							HostID:         host.ID,
							HostName:       host.Name,
							HostIP:         host.IP,
							ViaSiteGateway: viaGW,
							TargetLabel:    fmt.Sprintf("%s (%s)", host.Name, host.IP),
							Command:        cleanCmd,
							Purpose:        purpose,
							ApprovalStatus: "running",
						},
					})
				}
				outTxt, doneMeta := o.ExecuteValidatedHostSSH(ctx, sess.ID, actor, host, viaGW, cleanCmd, purpose, "session_auto", tc.ID)
				rawMeta, _ := json.Marshal(doneMeta)
				toolMsg := biz.ChatMessage{
					SessionID:    sess.ID,
					Role:         "tool",
					Content:      outTxt,
					ToolCallID:   tc.ID,
					ToolName:     ToolRunHostReadonlySSH,
					ToolMetaJSON: string(rawMeta),
					CreatedAt:    time.Now(),
				}
				_ = o.db.WithContext(ctx).Create(&toolMsg).Error
				if emit != nil {
					emit(StreamEvent{Event: "tool_done", Data: toChatMessageVO(toolMsg)})
				}
			} else {
				pendingMeta := ChatToolMeta{
					ToolCallID:     tc.ID,
					ToolName:       ToolRunHostReadonlySSH,
					ToolLabel:      ToolDisplayLabel(ToolRunHostReadonlySSH),
					HostID:         host.ID,
					HostName:       host.Name,
					HostIP:         host.IP,
					ViaSiteGateway: viaGW,
					TargetLabel:    fmt.Sprintf("%s (%s)", host.Name, host.IP),
					Command:        cleanCmd,
					Purpose:        purpose,
					ApprovalStatus: "pending",
					Summary:        "只读语法与敏感路径校验通过，等待人工批准上机执行",
				}
				rawMeta, _ := json.Marshal(pendingMeta)
				pendingMsg := biz.ChatMessage{
					SessionID:    sess.ID,
					Role:         "tool",
					Content:      "",
					ToolCallID:   tc.ID,
					ToolName:     ToolRunHostReadonlySSH,
					ToolMetaJSON: string(rawMeta),
					CreatedAt:    time.Now(),
				}
				_ = o.db.WithContext(ctx).Create(&pendingMsg).Error
				pendingApprovalCards = append(pendingApprovalCards, toChatMessageVO(pendingMsg))
			}
		}

		if len(pendingApprovalCards) > 0 {
			sess.Status = "awaiting_approval"
			sess.UpdatedAt = time.Now()
			_ = o.db.WithContext(ctx).Save(sess).Error
			if emit != nil {
				emit(StreamEvent{
					Event: "pending_approval",
					Data:  pendingApprovalCards[0],
				})
			}
			return nil
		}
	}
	return nil
}
