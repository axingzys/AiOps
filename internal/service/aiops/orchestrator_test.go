package aiops

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	biz "github.com/ydcloud-dy/opshub/internal/biz/aiops"
)

func TestSanitizeAndNumberBundleRedactsSecretsAndAssignsSequentialIDs(t *testing.T) {
	bundle := &biz.ContextBundle{
		Scenario:      biz.ScenarioK8sPod,
		ScenarioLabel: "Kubernetes Pod 异常穿透诊断",
		SubjectTitle:  "payment-api-7f89c (token=sk-0123456789abcdef0123456789abcdef)",
		SubjectStatus: "critical",
		Layers: []biz.LayerSummary{
			{
				Key:    biz.LayerL1Instance,
				Title:  biz.LayerTitle(biz.LayerL1Instance),
				Status: biz.LayerStatusAnomaly,
				Facts: []biz.EvidenceFact{
					{
						Category:    "pod_status",
						Severity:    "critical",
						Title:       "Pod 重启 14 次，ExitCode=1",
						DetailBlock: "DB_URL=mysql://prod_user:Sup3rS3cret!@10.10.20.15:3306/orders",
					},
				},
			},
			{
				Key:    biz.LayerL4InfraNode,
				Title:  biz.LayerTitle(biz.LayerL4InfraNode),
				Status: biz.LayerStatusHealthy,
				Facts: []biz.EvidenceFact{
					{
						Category:    "host_metrics",
						Severity:    "normal",
						Title:       "宿主机 10.10.20.8 CPU 18.2% / 内存 42.5% / IO Busy 3.1%",
						DetailBlock: "SELECT o.id, o.order_no FROM prod_db.t_orders o WHERE o.buyer_phone = ?",
					},
				},
			},
		},
	}

	raw, err := SanitizeAndNumberBundle(bundle)
	if err != nil {
		t.Fatalf("SanitizeAndNumberBundle failed: %v", err)
	}
	if len(raw) > maxPromptBundleBytes {
		t.Fatalf("expected bundle <= %d bytes, got %d", maxPromptBundleBytes, len(raw))
	}
	payload := string(raw)
	if strings.Contains(payload, "sk-0123456789abcdef0123456789abcdef") {
		t.Fatalf("expected API key sk-* to be redacted, got: %s", payload)
	}
	if strings.Contains(payload, "Sup3rS3cret!") {
		t.Fatalf("expected URL password to be redacted, got: %s", payload)
	}
	if !strings.Contains(payload, "10.10.20.15:3306") {
		t.Fatalf("expected downstream endpoint IP:Port to be preserved for L5 correlation")
	}
	if !strings.Contains(payload, "prod_db.t_orders") || !strings.Contains(payload, "o.buyer_phone") {
		t.Fatalf("expected SQL table and column names to be preserved")
	}
	if bundle.Layers[0].Facts[0].ID != "E1" || bundle.Layers[1].Facts[0].ID != "E2" {
		t.Fatalf("expected sequential evidence IDs E1, E2; got %q, %q", bundle.Layers[0].Facts[0].ID, bundle.Layers[1].Facts[0].ID)
	}
	if bundle.Fingerprint == "" {
		t.Fatalf("expected non-empty deterministic fingerprint")
	}
}

func TestParseEliminationJSONValidatesDimensionsEvidenceAndReadOnlyCommands(t *testing.T) {
	bundle := &biz.ContextBundle{
		Scenario: biz.ScenarioK8sPod,
		Layers: []biz.LayerSummary{
			{
				Key:   biz.LayerL1Instance,
				Facts: []biz.EvidenceFact{{ID: "E1", Title: "ExitCode=1"}, {ID: "E2", Title: "ConfigMap updated"}},
			},
			{
				Key:   biz.LayerL4InfraNode,
				Facts: []biz.EvidenceFact{{ID: "E3", Title: "Node CPU 18%, Memory 42%"}},
			},
		},
	}

	modelOutput := "```json\n" + `{
  "verdict": "确认由 14:15 ConfigMap Redis 端口配置变更引发启动崩溃（已排除节点资源瓶颈，无需执行 kubectl delete pod 或重启宿主机）",
  "primaryCategory": "config_change",
  "confidence": "high",
  "dimensionChecks": [
    {"dimension": "config_release", "label": "配置与发版变更", "verdict": "confirmed", "reason": "发版与报错吻合", "evidenceIds": ["E2", "E999"]},
    {"dimension": "node_resource", "label": "节点与宿主机资源", "verdict": "ruled_out", "reason": "节点水位正常且非 137 OOM", "evidenceIds": ["E3"]}
  ],
  "causalChain": [
    {"step": 1, "stage": "配置变更", "text": "ConfigMap 修改", "evidenceId": "E2"},
    {"step": 2, "stage": "实例崩溃", "text": "ExitCode=1 启动失败", "evidenceId": "E1"}
  ],
  "hypotheses": [
    {"title": "Redis 端口配置错误", "confidence": "high", "evidenceIds": ["E1", "E2"], "counterOrGap": "无", "verificationStep": "核对 ConfigMap 历史版本"}
  ],
  "recommendedCommands": [
    {"env": "k8s", "purpose": "查看崩溃前日志", "command": "kubectl logs -n prod payment-api-7f89c --previous --tail=100"},
    {"env": "k8s", "purpose": "危险删除指令应被拦截", "command": "kubectl delete pod -n prod payment-api-7f89c"},
    {"env": "k8s", "purpose": "危险导出密钥应被拦截", "command": "kubectl get secret db-cred -n prod -o yaml"},
    {"env": "linux", "purpose": "查看宿主机内存与磁盘", "command": "df -Th"}
  ]
}` + "\n```"

	parsed, err := ParseEliminationJSON(modelOutput)
	if err != nil {
		t.Fatalf("ParseEliminationJSON failed: %v", err)
	}
	res := biz.ValidateAndNormalizeResult(bundle, parsed)
	if !strings.Contains(res.Verdict, "无需执行 kubectl delete pod") {
		t.Fatalf("expected Chinese verdict prose to remain intact, got %q", res.Verdict)
	}
	if len(res.DimensionChecks) != 4 {
		t.Fatalf("expected 4 normalized dimension checks, got %d", len(res.DimensionChecks))
	}
	if len(res.DimensionChecks[0].EvidenceIDs) != 1 || res.DimensionChecks[0].EvidenceIDs[0] != "E2" {
		t.Fatalf("expected hallucinated E999 pruned leaving [E2], got %v", res.DimensionChecks[0].EvidenceIDs)
	}
	if len(res.RecommendedCommands) != 2 {
		t.Fatalf("expected 2 safe read-only commands after AST filtering, got %d: %+v", len(res.RecommendedCommands), res.RecommendedCommands)
	}
	if !strings.HasPrefix(res.RecommendedCommands[0].Command, "kubectl logs") || res.RecommendedCommands[1].Command != "df -Th" {
		t.Fatalf("unexpected surviving commands: %+v", res.RecommendedCommands)
	}
}

func TestValidateEndpointURLSSRFGuard(t *testing.T) {
	if err := ValidateEndpointURL("https://api.deepseek.com/v1", false); err != nil {
		t.Fatalf("expected public HTTPS DeepSeek endpoint allowed, got: %v", err)
	}
	if err := ValidateEndpointURL("http://169.254.169.254/latest/meta-data", true); err == nil {
		t.Fatalf("expected link-local cloud metadata IP to be blocked even when allowPrivate=true")
	}
	if err := ValidateEndpointURL("http://127.0.0.1:11434/v1", false); err == nil {
		t.Fatalf("expected loopback endpoint blocked when allowPrivate=false")
	}
	if err := ValidateEndpointURL("http://127.0.0.1:11434/v1", true); err != nil {
		t.Fatalf("expected loopback Ollama endpoint allowed when allowPrivate=true, got: %v", err)
	}
}

func TestInvokeChatModelTurnReassemblesStreamingToolCallDeltas(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`{"choices":[{"delta":{"reasoning_content":"先检索主机 "}}]}`,
			`{"choices":[{"delta":{"reasoning_content":"并上机查看磁盘"}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_ssh_1","type":"function","function":{"name":"run_host_","arguments":"{\"hostIp\":"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"readonly_ssh","arguments":"\"10.101.167.152\",\"command\":\"df -Th\"}"}}]}}]}`,
			`{"choices":[],"usage":{"prompt_tokens":410,"completion_tokens":58}}`,
			`[DONE]`,
		}
		for _, c := range chunks {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", c)
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer srv.Close()

	var streamedReasoning strings.Builder
	out, err := InvokeChatModelTurn(
		context.Background(),
		nil,
		biz.Config{
			Enabled:              true,
			Provider:             "deepseek",
			BaseURL:              srv.URL,
			Model:                "deepseek-reasoner",
			AllowPrivateEndpoint: true,
			TimeoutSeconds:       15,
		},
		[]map[string]any{{"role": "user", "content": "去 10.101.167.152 看看磁盘满了没"}},
		BuildInvestigationToolSpecs(),
		true,
		func(delta string) { streamedReasoning.WriteString(delta) },
		nil,
	)
	if err != nil {
		t.Fatalf("InvokeChatModelTurn failed: %v", err)
	}
	if streamedReasoning.String() != "先检索主机 并上机查看磁盘" {
		t.Fatalf("unexpected reasoning stream: %q", streamedReasoning.String())
	}
	if len(out.ToolCalls) != 1 {
		t.Fatalf("expected 1 reassembled tool call, got %d", len(out.ToolCalls))
	}
	tc := out.ToolCalls[0]
	if tc.ID != "call_ssh_1" || tc.Function.Name != ToolRunHostReadonlySSH {
		t.Fatalf("unexpected tool call header: %+v", tc)
	}
	if tc.Function.Arguments != `{"hostIp":"10.101.167.152","command":"df -Th"}` {
		t.Fatalf("unexpected reassembled arguments: %s", tc.Function.Arguments)
	}
	if out.PromptTokens != 410 || out.CompletionTokens != 58 {
		t.Fatalf("unexpected token usage: %d / %d", out.PromptTokens, out.CompletionTokens)
	}
}

func TestBuildInvestigationToolSpecsAndQuickFollowUpSuggestions(t *testing.T) {
	specs := BuildInvestigationToolSpecs()
	if len(specs) != 7 {
		t.Fatalf("expected 7 controlled investigation tools, got %d", len(specs))
	}
	foundAPM := false
	for _, sp := range specs {
		if sp.Function.Name == ToolInspectAPMAndTraces {
			foundAPM = true
			break
		}
	}
	if !foundAPM {
		t.Fatalf("expected %s in tool specs", ToolInspectAPMAndTraces)
	}
	traceSug := BuildQuickFollowUpSuggestions(string(biz.ScenarioK8sTrace), nil)
	if len(traceSug) < 3 {
		t.Fatalf("expected contextual k8s_trace suggestions, got %v", traceSug)
	}
	tk := biz.TargetKey(biz.DiagnosisTarget{
		Scenario:     biz.ScenarioK8sTrace,
		ClusterID:    2,
		Namespace:    "prod",
		ExternalPeer: "postgresql@192.168.169.204:54321",
	})
	if !strings.Contains(tk, "k8s:apm:ext:2:prod:") {
		t.Fatalf("unexpected k8s_trace external peer target key: %s", tk)
	}
	k8sSug := BuildQuickFollowUpSuggestions(string(biz.ScenarioK8sPod), nil)
	if len(k8sSug) < 3 {
		t.Fatalf("expected contextual k8s pod suggestions, got %v", k8sSug)
	}
	globalSug := BuildQuickFollowUpSuggestions("", nil)
	if len(globalSug) < 3 {
		t.Fatalf("expected global suggestions, got %v", globalSug)
	}

	cleaned, followUps := ExtractChatFollowUps("## 【核心结论】\n- p1c 已退出\n<<FOLLOWUPS: [\"查看 p1c 最近 100 行日志\", \"统计 /home/work 各目录大小\"]>>")
	if strings.Contains(cleaned, "FOLLOWUPS") {
		t.Fatalf("expected FOLLOWUPS marker stripped, got %q", cleaned)
	}
	if len(followUps) != 2 || followUps[0] != "查看 p1c 最近 100 行日志" {
		t.Fatalf("unexpected extracted followUps: %v", followUps)
	}

	// Test DSML fallback recovery & artifact stripping (exact Session #3 pattern)
	dsmlLeak := "`/home` 下只有 `work` 目录，继续逐层下钻。\n\n<｜｜DSML｜｜ calls>\n<｜｜DSML｜｜ invoke name=\"run_host_readonly_ssh\">\n<｜｜DSML｜｜ parameter name=\"command\" string=\"true\">du -xh --max-depth=2 /home/work | sort -rh | head -n 20</｜｜DSML｜｜ parameter>\n<｜｜DSML｜｜ parameter name=\"hostId\" string=\"false\">44</｜｜DSML｜｜ parameter>\n<｜｜DSML｜｜ parameter name=\"purpose\" string=\"true\">统计 /home/work 下两级目录占用排序</｜｜DSML｜｜ parameter>\n</｜｜DSML｜｜ invoke>\n</｜｜DSML｜｜ calls>"
	cleanProse, recovered := ParseFallbackDSMLToolCalls(dsmlLeak, 3)
	if strings.Contains(cleanProse, "DSML") || cleanProse != "`/home` 下只有 `work` 目录，继续逐层下钻。" {
		t.Fatalf("unexpected cleanProse after DSML strip: %q", cleanProse)
	}
	if len(recovered) != 1 || recovered[0].Function.Name != ToolRunHostReadonlySSH || !strings.Contains(recovered[0].Function.Arguments, `"hostId":44`) {
		t.Fatalf("unexpected recovered DSML tool calls: %+v", recovered)
	}
}
