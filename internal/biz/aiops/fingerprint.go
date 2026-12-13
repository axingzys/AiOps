package aiops

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

func TargetKey(t DiagnosisTarget) string {
	switch t.Scenario {
	case ScenarioK8sTrace:
		ns := strings.TrimSpace(t.Namespace)
		if tid := strings.TrimSpace(t.TraceID); tid != "" {
			if sid := strings.TrimSpace(t.SpanID); sid != "" {
				return fmt.Sprintf("k8s:trace:%d:%s:%s:%s", t.ClusterID, ns, tid, sid)
			}
			return fmt.Sprintf("k8s:trace:%d:%s:%s", t.ClusterID, ns, tid)
		}
		if peer := strings.TrimSpace(t.ExternalPeer); peer != "" {
			return fmt.Sprintf("k8s:apm:ext:%d:%s:%s:%s", t.ClusterID, ns, strings.TrimSpace(t.CallerService), peer)
		}
		return fmt.Sprintf("k8s:apm:svc:%d:%s:%s:%s:%s",
			t.ClusterID, ns, strings.TrimSpace(t.CallerService), strings.TrimSpace(t.ServiceName), strings.TrimSpace(t.Endpoint))
	case ScenarioK8sPod, ScenarioK8sWorkload, ScenarioK8sNode:
		if strings.TrimSpace(t.ApplicationID) != "" {
			return fmt.Sprintf("k8s:app:%s", strings.TrimSpace(t.ApplicationID))
		}
		kind := strings.TrimSpace(t.ResourceKind)
		if kind == "" {
			kind = "Pod"
		}
		return fmt.Sprintf("k8s:%d:%s:%s:%s", t.ClusterID, strings.TrimSpace(t.Namespace), kind, strings.TrimSpace(t.ResourceName))
	case ScenarioSiteTopology:
		return fmt.Sprintf("site:%d", t.SiteGatewayID)
	case ScenarioDatabaseDiagnosis:
		return fmt.Sprintf("db:%d:%s", t.DatabaseID, strings.TrimSpace(t.DatabaseName))
	case ScenarioTaskFailure:
		return fmt.Sprintf("task:%s:%d", strings.TrimSpace(t.TaskType), t.TaskID)
	case ScenarioInspectionSummary:
		mode := "single"
		if t.IsBatchInspect {
			mode = "batch"
		}
		return fmt.Sprintf("inspect:%s:%d", mode, t.InspectionID)
	default:
		if t.OccurrenceKey != "" {
			return fmt.Sprintf("host:%d:occ:%s", t.HostID, t.OccurrenceKey)
		}
		return fmt.Sprintf("host:%d", t.HostID)
	}
}

func TargetScopeKey(t DiagnosisTarget) string {
	switch t.Scenario {
	case ScenarioK8sTrace:
		if peer := strings.TrimSpace(t.ExternalPeer); peer != "" {
			return fmt.Sprintf("k8s:%d:%s:ext:%s", t.ClusterID, strings.TrimSpace(t.Namespace), peer)
		}
		if svc := strings.TrimSpace(t.ServiceName); svc != "" {
			return fmt.Sprintf("k8s:%d:%s:svc:%s", t.ClusterID, strings.TrimSpace(t.Namespace), svc)
		}
		return fmt.Sprintf("k8s:%d:%s", t.ClusterID, strings.TrimSpace(t.Namespace))
	case ScenarioK8sPod, ScenarioK8sWorkload, ScenarioK8sNode:
		if strings.TrimSpace(t.ApplicationID) != "" {
			return fmt.Sprintf("k8s:app:%s", strings.TrimSpace(t.ApplicationID))
		}
		return fmt.Sprintf("k8s:%d:%s", t.ClusterID, strings.TrimSpace(t.Namespace))
	case ScenarioSiteTopology:
		return fmt.Sprintf("site:%d", t.SiteGatewayID)
	case ScenarioDatabaseDiagnosis:
		return fmt.Sprintf("db:%d", t.DatabaseID)
	default:
		if t.HostID > 0 {
			return fmt.Sprintf("host:%d", t.HostID)
		}
		return string(t.Scenario)
	}
}

func ComputeFingerprint(b *ContextBundle) string {
	if b == nil {
		return ""
	}
	var parts []string
	parts = append(parts, string(b.Scenario), b.TargetScope)
	for _, layer := range b.Layers {
		for _, f := range layer.Facts {
			if f.Severity == "critical" || f.Severity == "warning" {
				parts = append(parts, string(layer.Key)+":"+f.Category)
				if len(parts) >= 8 {
					break
				}
			}
		}
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return fmt.Sprintf("%s:%s", b.Scenario, hex.EncodeToString(sum[:12]))
}

func CategoryLabel(cat string) string {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case "config_change", "config_release":
		return "配置与发版变更"
	case "node_resource":
		return "节点与宿主机资源瓶颈"
	case "network_dependency":
		return "网络与下游依赖故障"
	case "app_runtime":
		return "应用代码与运行时异常"
	case "hardware_storage":
		return "存储与硬件异常"
	case "external_third_party":
		return "外部第三方服务异常"
	case "false_positive":
		return "监控阈值误报或瞬时毛刺"
	default:
		return "综合或待进一步确认"
	}
}

var standardDimensions = []struct {
	Key   string
	Label string
}{
	{Key: "config_release", Label: "配置与发版变更"},
	{Key: "node_resource", Label: "节点与宿主机资源"},
	{Key: "network_dependency", Label: "网络与下游依赖"},
	{Key: "app_runtime", Label: "应用代码与运行时"},
}

// ValidateAndNormalizeResult validates evidence IDs against real facts in bundle,
// normalizes the 4-dimension elimination matrix, and runs AST read-only validation ONLY
// on recommendedCommands — NEVER deleting or censoring Chinese natural language explanations!
func ValidateAndNormalizeResult(bundle *ContextBundle, raw EliminationResult) EliminationResult {
	validFactIDs := map[string]bool{}
	if bundle != nil {
		for _, l := range bundle.Layers {
			for _, f := range l.Facts {
				if f.ID != "" {
					validFactIDs[f.ID] = true
				}
			}
		}
	}

	filterIDs := func(ids []string) []string {
		var out []string
		seen := map[string]bool{}
		for _, id := range ids {
			clean := strings.ToUpper(strings.TrimSpace(id))
			if validFactIDs[clean] && !seen[clean] {
				seen[clean] = true
				out = append(out, clean)
			}
		}
		return out
	}

	normConfidence := func(c string) string {
		switch strings.ToLower(strings.TrimSpace(c)) {
		case "high", "高":
			return "high"
		case "medium", "中":
			return "medium"
		default:
			return "low"
		}
	}

	normVerdict := func(v string) string {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "confirmed", "已确认":
			return "confirmed"
		case "suspected", "高度疑似", "疑似":
			return "suspected"
		case "ruled_out", "已排除":
			return "ruled_out"
		default:
			return "insufficient"
		}
	}

	out := EliminationResult{
		Verdict:             SafeTruncateUTF8(RedactText(raw.Verdict), 800),
		PrimaryCategory:     normalizePrimaryCategory(raw.PrimaryCategory),
		Confidence:          normConfidence(raw.Confidence),
		DimensionChecks:     make([]DimensionCheck, 0, 4),
		CausalChain:         make([]CausalStep, 0, len(raw.CausalChain)),
		Hypotheses:          make([]HypothesisItem, 0, len(raw.Hypotheses)),
		RecommendedCommands: make([]RecommendedCommand, 0, 4),
	}
	out.PrimaryCategoryText = CategoryLabel(out.PrimaryCategory)

	byDim := map[string]DimensionCheck{}
	for _, d := range raw.DimensionChecks {
		key := normalizeDimensionKey(d.Dimension, d.Label)
		if key != "" {
			byDim[key] = d
		}
	}
	for _, std := range standardDimensions {
		if d, ok := byDim[std.Key]; ok && strings.TrimSpace(d.Reason) != "" {
			eids := filterIDs(d.EvidenceIDs)
			verdict := normVerdict(d.Verdict)
			if len(eids) == 0 && (verdict == "confirmed" || verdict == "ruled_out") && len(validFactIDs) > 0 {
				verdict = "insufficient"
			}
			out.DimensionChecks = append(out.DimensionChecks, DimensionCheck{
				Dimension:   std.Key,
				Label:       std.Label,
				Verdict:     verdict,
				Reason:      SafeTruncateUTF8(RedactText(d.Reason), 480),
				EvidenceIDs: eids,
			})
		} else {
			out.DimensionChecks = append(out.DimensionChecks, DimensionCheck{
				Dimension:   std.Key,
				Label:       std.Label,
				Verdict:     "insufficient",
				Reason:      "当前时间窗口内暂无足够直接证据对该维度下定论。",
				EvidenceIDs: []string{},
			})
		}
	}

	for idx, step := range raw.CausalChain {
		txt := SafeTruncateUTF8(RedactText(step.Text), 320)
		if txt == "" {
			continue
		}
		eid := strings.ToUpper(strings.TrimSpace(step.EvidenceID))
		if !validFactIDs[eid] {
			eid = ""
		}
		stage := SafeTruncateUTF8(step.Stage, 40)
		if stage == "" {
			stage = fmt.Sprintf("阶段 %d", idx+1)
		}
		out.CausalChain = append(out.CausalChain, CausalStep{
			Step:       len(out.CausalChain) + 1,
			Stage:      stage,
			Text:       txt,
			EvidenceID: eid,
		})
		if len(out.CausalChain) >= 6 {
			break
		}
	}

	for _, h := range raw.Hypotheses {
		title := SafeTruncateUTF8(RedactText(h.Title), 400)
		if title == "" {
			continue
		}
		eids := filterIDs(h.EvidenceIDs)
		conf := normConfidence(h.Confidence)
		if len(eids) == 0 && len(validFactIDs) > 0 {
			conf = "low"
		}
		out.Hypotheses = append(out.Hypotheses, HypothesisItem{
			Title:            title,
			Confidence:       conf,
			EvidenceIDs:      eids,
			CounterOrGap:     SafeTruncateUTF8(RedactText(h.CounterOrGap), 360),
			VerificationStep: SafeTruncateUTF8(RedactText(h.VerificationStep), 360),
		})
		if len(out.Hypotheses) >= 4 {
			break
		}
	}

	seenCmd := map[string]bool{}
	for _, rc := range raw.RecommendedCommands {
		cleanCmd, ok := ValidateReadOnlyCommand(rc.Command)
		if !ok || seenCmd[cleanCmd] {
			continue
		}
		seenCmd[cleanCmd] = true
		env := strings.ToLower(strings.TrimSpace(rc.Env))
		if env != "k8s" && env != "linux" {
			if strings.HasPrefix(cleanCmd, "kubectl ") {
				env = "k8s"
			} else {
				env = "linux"
			}
		}
		purpose := SafeTruncateUTF8(RedactText(rc.Purpose), 140)
		if purpose == "" {
			purpose = "只读现场核验"
		}
		out.RecommendedCommands = append(out.RecommendedCommands, RecommendedCommand{
			Env:     env,
			Purpose: purpose,
			Command: cleanCmd,
		})
		if len(out.RecommendedCommands) >= 5 {
			break
		}
	}

	if out.Verdict == "" && len(out.Hypotheses) > 0 {
		out.Verdict = out.Hypotheses[0].Title
	}
	return out
}

func normalizePrimaryCategory(cat string) string {
	c := strings.ToLower(strings.TrimSpace(cat))
	switch {
	case strings.Contains(c, "config") || strings.Contains(c, "release") || strings.Contains(c, "change"):
		return "config_change"
	case strings.Contains(c, "node") || strings.Contains(c, "resource") || strings.Contains(c, "host") || strings.Contains(c, "disk") || strings.Contains(c, "oom"):
		return "node_resource"
	case strings.Contains(c, "net") || strings.Contains(c, "dep") || strings.Contains(c, "db") || strings.Contains(c, "gateway"):
		return "network_dependency"
	case strings.Contains(c, "app") || strings.Contains(c, "runtime") || strings.Contains(c, "code"):
		return "app_runtime"
	default:
		return "unknown"
	}
}

func normalizeDimensionKey(dim, label string) string {
	combined := strings.ToLower(strings.TrimSpace(dim + " " + label))
	switch {
	case strings.Contains(combined, "config") || strings.Contains(combined, "release") || strings.Contains(combined, "配置") || strings.Contains(combined, "变更") || strings.Contains(combined, "发版"):
		return "config_release"
	case strings.Contains(combined, "node") || strings.Contains(combined, "resource") || strings.Contains(combined, "节点") || strings.Contains(combined, "宿主机"):
		return "node_resource"
	case strings.Contains(combined, "network") || strings.Contains(combined, "dep") || strings.Contains(combined, "网络") || strings.Contains(combined, "下游") || strings.Contains(combined, "依赖"):
		return "network_dependency"
	case strings.Contains(combined, "app") || strings.Contains(combined, "runtime") || strings.Contains(combined, "应用") || strings.Contains(combined, "代码") || strings.Contains(combined, "运行时"):
		return "app_runtime"
	default:
		return ""
	}
}
