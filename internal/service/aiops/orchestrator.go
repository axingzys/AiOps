package aiops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	biz "github.com/ydcloud-dy/opshub/internal/biz/aiops"
	"gorm.io/gorm"
)

type Orchestrator struct {
	db *gorm.DB
}

func NewOrchestrator(db *gorm.DB) *Orchestrator {
	return &Orchestrator{db: db}
}

type LayerProgressCallback func(layer biz.LayerSummary)

// CollectContext runs the full 5-layer cross-domain context collection pipeline with bounded timeouts.
func (o *Orchestrator) CollectContext(
	ctx context.Context,
	actor biz.ActorContext,
	target biz.DiagnosisTarget,
	onLayer LayerProgressCallback,
) (*biz.ContextBundle, []byte, error) {
	if !biz.ValidScenario(target.Scenario) {
		return nil, nil, errors.New("不支持的智能研判场景类型")
	}

	winMin := target.WindowMinutes
	if winMin < 10 || winMin > 720 {
		winMin = 45
	}
	now := time.Now()
	winStart := now.Add(-time.Duration(winMin) * time.Minute)

	collectCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	t0 := time.Now()
	var bundle *biz.ContextBundle
	var err error

	switch target.Scenario {
	case biz.ScenarioK8sPod, biz.ScenarioK8sWorkload, biz.ScenarioK8sNode, biz.ScenarioK8sTrace:
		k8sProv := biz.GetKubernetesProvider()
		if k8sProv == nil {
			return nil, nil, errors.New("Kubernetes 插件取证服务未启用")
		}
		title, status, meta, actions, topo, l1, l2, l3, l5Partial, nodeLink, kErr := k8sProv.CollectK8sContext(collectCtx, actor, target, winStart, now)
		if kErr != nil {
			return nil, nil, kErr
		}
		if onLayer != nil {
			onLayer(l1)
			onLayer(l2)
			onLayer(l3)
		}
		l4, l5, hostTopo, hostActions := penetrateHostAndDependencies(collectCtx, o.db, actor, nodeLink, nil, l5Partial, winStart, now)
		if onLayer != nil {
			onLayer(l4)
			onLayer(l5)
		}
		bundle = &biz.ContextBundle{
			Scenario:      target.Scenario,
			ScenarioLabel: biz.ScenarioLabel(target.Scenario),
			TargetKey:     biz.TargetKey(target),
			TargetScope:   biz.TargetScopeKey(target),
			SubjectTitle:  title,
			SubjectStatus: status,
			SubjectMeta:   meta,
			QuickActions:  append(actions, hostActions...),
			WindowStart:   winStart,
			WindowEnd:     now,
			TopologyChain: append(topo, hostTopo...),
			Layers:        []biz.LayerSummary{l1, l2, l3, l4, l5},
		}

	case biz.ScenarioHostIncident:
		bundle, err = collectHostIncidentContext(collectCtx, o.db, actor, target, winStart, now)
	case biz.ScenarioSiteTopology:
		bundle, err = collectSiteTopologyContext(collectCtx, o.db, actor, target, winStart, now)
	case biz.ScenarioDatabaseDiagnosis:
		bundle, err = collectDatabaseContext(collectCtx, o.db, actor, target, winStart, now)
	case biz.ScenarioTaskFailure:
		bundle, err = collectTaskFailureContext(collectCtx, o.db, actor, target, winStart, now)
	case biz.ScenarioInspectionSummary:
		bundle, err = collectInspectionSummaryContext(collectCtx, o.db, actor, target, winStart, now)
	default:
		return nil, nil, errors.New("未知研判场景")
	}

	if err != nil {
		return nil, nil, err
	}
	if target.Scenario != biz.ScenarioK8sPod && target.Scenario != biz.ScenarioK8sWorkload && target.Scenario != biz.ScenarioK8sNode && target.Scenario != biz.ScenarioK8sTrace && onLayer != nil {
		for _, l := range bundle.Layers {
			onLayer(l)
		}
	}

	bundle.CollectedAt = time.Now()
	bundle.TotalCostMs = time.Since(t0).Milliseconds()
	bundle.BundleID = fmt.Sprintf("ctx-%d", bundle.CollectedAt.UnixMilli())

	// Sanitize, assign sequential E1..En IDs, and compute Fingerprint
	promptJSON, sErr := SanitizeAndNumberBundle(bundle)
	if sErr != nil {
		return nil, nil, sErr
	}

	// Match historical verified cases from `aiops_case_memories`
	bundle.MatchedCases = o.matchCaseMemories(collectCtx, bundle.Fingerprint, bundle.TargetScope)
	if len(bundle.MatchedCases) > 0 {
		// Re-serialize so LLM also receives MatchedCases!
		promptJSON, _ = SanitizeAndNumberBundle(bundle)
	}

	return bundle, promptJSON, nil
}

func (o *Orchestrator) matchCaseMemories(ctx context.Context, fingerprint, targetScope string) []biz.CaseMemoryBrief {
	if o.db == nil {
		return nil
	}
	var rows []biz.CaseMemory
	_ = o.db.WithContext(ctx).
		Where("fingerprint = ? OR target_scope = ?", fingerprint, targetScope).
		Order("CASE WHEN fingerprint = " + quoteSQLSimple(fingerprint) + " THEN 0 ELSE 1 END, updated_at DESC").
		Limit(3).
		Find(&rows).Error
	if len(rows) == 0 {
		return nil
	}
	out := make([]biz.CaseMemoryBrief, 0, len(rows))
	var hitIDs []uint64
	for _, r := range rows {
		reason := "同一资源/作用域历史归档案例"
		if r.Fingerprint == fingerprint {
			reason = "相同异常特征指纹精准命中"
		}
		hitIDs = append(hitIDs, r.ID)
		out = append(out, biz.CaseMemoryBrief{
			ID:                r.ID,
			SymptomTitle:      r.SymptomTitle,
			RootCauseCategory: biz.CategoryLabel(r.RootCauseCategory),
			ConfirmedCause:    r.ConfirmedCause,
			ResolutionAction:  r.ResolutionAction,
			ConfirmedBy:       r.ConfirmedBy,
			CreatedAt:         r.CreatedAt.Local().Format("2006-01-02 15:04"),
			MatchReason:       reason,
		})
	}
	if len(hitIDs) > 0 {
		_ = o.db.WithContext(ctx).Model(&biz.CaseMemory{}).
			Where("id IN ?", hitIDs).
			UpdateColumn("hit_count", gorm.Expr("hit_count + 1")).Error
	}
	return out
}

func quoteSQLSimple(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

type StreamEvent struct {
	Event string `json:"event"` // layer_progress | context_ready | reasoning_delta | result_ready | error
	Data  any    `json:"data"`
}

// RunDiagnosis executes full-chain context collection + optional LLM cross-layer elimination
// (supporting both synchronous and SSE streaming callbacks).
func (o *Orchestrator) RunDiagnosis(
	ctx context.Context,
	actor biz.ActorContext,
	target biz.DiagnosisTarget,
	streamMode bool,
	emit func(ev StreamEvent),
) (biz.DiagnosisResponse, error) {
	var resp biz.DiagnosisResponse

	bundle, promptJSON, err := o.CollectContext(ctx, actor, target, func(layer biz.LayerSummary) {
		if emit != nil {
			emit(StreamEvent{
				Event: "layer_progress",
				Data: map[string]any{
					"layer":      layer.Key,
					"title":      layer.Title,
					"status":     layer.Status,
					"headline":   layer.Headline,
					"durationMs": layer.DurationMs,
					"factCount":  len(layer.Facts),
				},
			})
		}
	})
	if err != nil {
		return resp, err
	}

	resp.Bundle = *bundle
	resp.ContextCostMs = bundle.TotalCostMs
	if emit != nil {
		emit(StreamEvent{Event: "context_ready", Data: bundle})
	}

	cfg := biz.LoadConfig(ctx, o.db)
	resp.ModelEnabled = cfg.Enabled
	resp.Provider = cfg.Provider
	resp.Model = cfg.Model

	bundleStoredJSON, _ := json.Marshal(bundle)
	hashInput := fmt.Sprintf("%d|%s|%s|%s|", actor.UserID, cfg.Provider, cfg.BaseURL, cfg.Model)
	sum := sha256.Sum256(append([]byte(hashInput), promptJSON...))
	bundleHash := hex.EncodeToString(sum[:])

	// If model is not enabled, persist context_only run and return complete 5-layer workbench immediately
	if !cfg.Enabled || strings.TrimSpace(cfg.BaseURL) == "" || strings.TrimSpace(cfg.Model) == "" {
		resp.Status = "context_only"
		run := biz.DiagnosisRun{
			Scenario:      string(target.Scenario),
			TargetKey:     bundle.TargetKey,
			SubjectTitle:  bundle.SubjectTitle,
			Fingerprint:   bundle.Fingerprint,
			BundleHash:    bundleHash,
			Status:        "context_only",
			ContextCostMs: bundle.TotalCostMs,
			BundleJSON:    string(bundleStoredJSON),
			ResultJSON:    "{}",
			OperatorID:    actor.UserID,
			OperatorName:  actor.Username,
			CreatedAt:     time.Now(),
		}
		if o.db != nil {
			_ = o.db.WithContext(ctx).Create(&run).Error
			resp.RunID = run.ID
		}
		if emit != nil {
			emit(StreamEvent{Event: "result_ready", Data: resp})
		}
		return resp, nil
	}

	// Check 3-minute short-term idempotent cache unless ForceRefresh requested
	if !target.ForceRefresh && o.db != nil {
		var cachedRun biz.DiagnosisRun
		if err := o.db.WithContext(ctx).
			Where("bundle_hash = ? AND operator_id = ? AND status = 'completed' AND created_at >= ?",
				bundleHash, actor.UserID, time.Now().Add(-3*time.Minute)).
			Order("id DESC").Limit(1).Find(&cachedRun).Error; err == nil && cachedRun.ID != 0 && cachedRun.ResultJSON != "" {
			var cachedRes biz.EliminationResult
			if json.Unmarshal([]byte(cachedRun.ResultJSON), &cachedRes) == nil && cachedRes.Verdict != "" {
				resp.RunID = cachedRun.ID
				resp.Status = "completed"
				resp.Cached = true
				resp.LLMLatencyMs = cachedRun.LLMLatencyMs
				resp.ReasoningText = cachedRun.ReasoningText
				resp.Result = &cachedRes
				if emit != nil {
					emit(StreamEvent{Event: "result_ready", Data: resp})
				}
				return resp, nil
			}
		}
	}

	useStream := streamMode && cfg.EnableStreaming
	llmOut, llmErr := InvokeModel(ctx, o.db, cfg, "", promptJSON, target.Scenario, useStream, func(delta string) {
		if emit != nil && delta != "" {
			emit(StreamEvent{Event: "reasoning_delta", Data: map[string]string{"delta": delta}})
		}
	})
	resp.LLMLatencyMs = llmOut.LatencyMs
	resp.ReasoningText = llmOut.ReasoningText

	run := biz.DiagnosisRun{
		Scenario:         string(target.Scenario),
		TargetKey:        bundle.TargetKey,
		SubjectTitle:     bundle.SubjectTitle,
		Fingerprint:      bundle.Fingerprint,
		BundleHash:       bundleHash,
		Provider:         cfg.Provider,
		Model:            cfg.Model,
		ContextCostMs:    bundle.TotalCostMs,
		LLMLatencyMs:     llmOut.LatencyMs,
		PromptTokens:     llmOut.PromptTokens,
		CompletionTokens: llmOut.CompletionTokens,
		BundleJSON:       string(bundleStoredJSON),
		ReasoningText:    llmOut.ReasoningText,
		OperatorID:       actor.UserID,
		OperatorName:     actor.Username,
		CreatedAt:        time.Now(),
	}

	if llmErr != nil {
		resp.Status = "degraded"
		resp.ErrorMessage = llmErr.Error()
		run.Status = "degraded"
		run.ErrorMessage = biz.SafeTruncateUTF8(llmErr.Error(), 480)
		run.ResultJSON = "{}"
	} else {
		parsed, pErr := ParseEliminationJSON(llmOut.RawContent)
		if pErr != nil {
			resp.Status = "degraded"
			resp.ErrorMessage = pErr.Error()
			run.Status = "degraded"
			run.ErrorMessage = biz.SafeTruncateUTF8(pErr.Error(), 480)
			run.ResultJSON = "{}"
		} else {
			normalized := biz.ValidateAndNormalizeResult(bundle, parsed)
			resp.Status = "completed"
			resp.Result = &normalized
			resBytes, _ := json.Marshal(normalized)
			run.Status = "completed"
			run.PrimaryCategory = normalized.PrimaryCategory
			run.VerdictSummary = biz.SafeTruncateUTF8(normalized.Verdict, 500)
			run.ResultJSON = string(resBytes)
		}
	}

	if o.db != nil {
		_ = o.db.WithContext(ctx).Create(&run).Error
		resp.RunID = run.ID
	}
	if emit != nil {
		emit(StreamEvent{Event: "result_ready", Data: resp})
	}
	return resp, nil
}

type ArchiveCaseRequest struct {
	RunID             uint64           `json:"runId"`
	Scenario          biz.ScenarioType `json:"scenario"`
	TargetScope       string           `json:"targetScope"`
	Fingerprint       string           `json:"fingerprint"`
	SymptomTitle      string           `json:"symptomTitle"`
	RootCauseCategory string           `json:"rootCauseCategory"`
	ConfirmedCause    string           `json:"confirmedCause"`
	ResolutionAction  string           `json:"resolutionAction"`
}

func (o *Orchestrator) ArchiveCaseMemory(ctx context.Context, actor biz.ActorContext, req ArchiveCaseRequest) (biz.CaseMemory, error) {
	var row biz.CaseMemory
	cause := biz.SafeTruncateUTF8(biz.RedactText(strings.TrimSpace(req.ConfirmedCause)), 480)
	action := biz.SafeTruncateUTF8(biz.RedactText(strings.TrimSpace(req.ResolutionAction)), 480)
	if cause == "" || action == "" {
		return row, errors.New("请填写已确认的真实故障原因与恢复处置措施")
	}

	// Enrich from source RunID if provided
	if req.RunID > 0 && o.db != nil {
		var run biz.DiagnosisRun
		if o.db.WithContext(ctx).Where("id = ?", req.RunID).Limit(1).Find(&run).Error == nil && run.ID != 0 {
			if req.Scenario == "" {
				req.Scenario = biz.ScenarioType(run.Scenario)
			}
			if req.Fingerprint == "" {
				req.Fingerprint = run.Fingerprint
			}
			if req.SymptomTitle == "" {
				req.SymptomTitle = run.SubjectTitle
			}
			if req.TargetScope == "" {
				req.TargetScope = run.TargetKey
			}
		}
	}
	if req.SymptomTitle == "" {
		req.SymptomTitle = "运维排障归档案例"
	}
	if req.RootCauseCategory == "" {
		req.RootCauseCategory = "unknown"
	}
	now := time.Now()
	row = biz.CaseMemory{
		Scenario:          string(req.Scenario),
		TargetScope:       biz.SafeTruncateUTF8(req.TargetScope, 155),
		Fingerprint:       biz.SafeTruncateUTF8(req.Fingerprint, 92),
		SymptomTitle:      biz.SafeTruncateUTF8(biz.RedactText(req.SymptomTitle), 245),
		RootCauseCategory: biz.SafeTruncateUTF8(req.RootCauseCategory, 38),
		ConfirmedCause:    cause,
		ResolutionAction:  action,
		SourceRunID:       req.RunID,
		ConfirmedBy:       actor.Username,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	if err := o.db.WithContext(ctx).Create(&row).Error; err != nil {
		return row, err
	}
	return row, nil
}
