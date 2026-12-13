package server

import (
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	loggingP4ModeMonolithic     = "monolithic"
	loggingP4ModeSimpleScalable = "simple_scalable"
	loggingP4ModeMicroservices  = "microservices"
)

var loggingTraceIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{7,127}$`)

type loggingScaleProfile struct {
	Mode             string   `json:"mode"`
	CurrentMode      string   `json:"currentMode"`
	DailyIngestGB    float64  `json:"dailyIngestGb"`
	Retention        string   `json:"retention"`
	Tenants          int      `json:"tenants"`
	Availability     string   `json:"availability"`
	StorageBackend   string   `json:"storageBackend"`
	QueryConcurrency int      `json:"queryConcurrency"`
	Reasons          []string `json:"reasons"`
	Warnings         []string `json:"warnings,omitempty"`
}

type loggingScalePlanRequest struct {
	DesiredMode      string  `json:"desiredMode"`
	DailyIngestGB    float64 `json:"dailyIngestGb"`
	Retention        string  `json:"retention"`
	Tenants          int     `json:"tenants"`
	Availability     string  `json:"availability"`
	StorageBackend   string  `json:"storageBackend"`
	QueryConcurrency int     `json:"queryConcurrency"`
}

type loggingScaleComponentPlan struct {
	Component string `json:"component"`
	Replicas  int    `json:"replicas"`
	Role      string `json:"role"`
	Notes     string `json:"notes,omitempty"`
}

type loggingScalePlanResponse struct {
	Profile         loggingScaleProfile         `json:"profile"`
	RecommendedMode string                      `json:"recommendedMode"`
	Components      []loggingScaleComponentPlan `json:"components"`
	MigrationSteps  []string                    `json:"migrationSteps"`
	Validation      []string                    `json:"validation"`
	Risks           []string                    `json:"risks"`
	PreviewOnly     bool                        `json:"previewOnly"`
	GeneratedAt     string                      `json:"generatedAt"`
}

type loggingFederationPlanRequest struct {
	ClusterIDs []uint                     `json:"clusterIds"`
	Query      loggingContextQueryRequest `json:"query"`
}

type loggingFederationClusterPlan struct {
	ClusterID    uint                `json:"clusterId"`
	Ready        bool                `json:"ready"`
	Status       string              `json:"status"`
	Mode         string              `json:"mode"`
	QueryMode    string              `json:"queryMode,omitempty"`
	LogicalURL   string              `json:"logicalUrl,omitempty"`
	MaxLines     int                 `json:"maxLines,omitempty"`
	MaxRangeSec  int                 `json:"maxRangeSeconds,omitempty"`
	Capabilities loggingCapabilities `json:"capabilities"`
	Warnings     []string            `json:"warnings,omitempty"`
}

type loggingFederationPlanResponse struct {
	ReadyClusters int                            `json:"readyClusters"`
	TotalClusters int                            `json:"totalClusters"`
	Clusters      []loggingFederationClusterPlan `json:"clusters"`
	Query         loggingContextQueryRequest     `json:"query"`
	Strategy      string                         `json:"strategy"`
	Warnings      []string                       `json:"warnings,omitempty"`
	GeneratedAt   string                         `json:"generatedAt"`
}

type loggingTraceLinkRequest struct {
	TraceID      string   `json:"traceId"`
	Namespace    string   `json:"namespace"`
	WorkloadKind string   `json:"workloadKind"`
	WorkloadName string   `json:"workloadName"`
	Pod          string   `json:"pod"`
	Container    string   `json:"container"`
	Start        string   `json:"start"`
	End          string   `json:"end"`
	LabelNames   []string `json:"labelNames"`
}

type loggingTraceQueryCandidate struct {
	Name        string `json:"name"`
	Mode        string `json:"mode"`
	Query       string `json:"query"`
	Description string `json:"description"`
}

type loggingTraceLinkResponse struct {
	TraceID     string                       `json:"traceId"`
	Supported   bool                         `json:"supported"`
	Candidates  []loggingTraceQueryCandidate `json:"candidates"`
	Warnings    []string                     `json:"warnings,omitempty"`
	GeneratedAt string                       `json:"generatedAt"`
}

type loggingCostAnalysisRequest struct {
	Retention                string  `json:"retention"`
	DailyIngestGB            float64 `json:"dailyIngestGb"`
	CompressionRatio         float64 `json:"compressionRatio"`
	ReplicationFactor        int     `json:"replicationFactor"`
	StorageUnitCostGBMonth   float64 `json:"storageUnitCostGbMonth"`
	IngestUnitCostGB         float64 `json:"ingestUnitCostGb"`
	QueryUnitCostPerThousand float64 `json:"queryUnitCostPerThousand"`
	MonthlyQueries           int     `json:"monthlyQueries"`
	EgressGB                 float64 `json:"egressGb"`
	EgressUnitCostGB         float64 `json:"egressUnitCostGb"`
	Currency                 string  `json:"currency"`
}

type loggingCostBreakdown struct {
	Storage float64 `json:"storage"`
	Ingest  float64 `json:"ingest"`
	Query   float64 `json:"query"`
	Egress  float64 `json:"egress"`
	Total   float64 `json:"total"`
}

type loggingCostAnalysisResponse struct {
	RetentionDays      float64              `json:"retentionDays"`
	EstimatedStorageGB float64              `json:"estimatedStorageGb"`
	MonthlyIngestGB    float64              `json:"monthlyIngestGb"`
	Currency           string               `json:"currency"`
	Breakdown          loggingCostBreakdown `json:"breakdown"`
	Drivers            []string             `json:"drivers"`
	Recommendations    []string             `json:"recommendations"`
	GeneratedAt        string               `json:"generatedAt"`
}

type loggingGovernancePolicy struct {
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Category    string   `json:"category"`
	Severity    string   `json:"severity"`
	Description string   `json:"description"`
	Signals     []string `json:"signals"`
	Actions     []string `json:"actions"`
}

func (h *AddonHandler) GetLoggingScaleStatus(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	if _, ok := GetCurrentUserID(c); !ok {
		return
	}
	cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取日志套件配置失败: " + err.Error()})
		return
	}
	profile := loggingScaleProfileFromConfig(cfg, loggingScalePlanRequest{})
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": loggingScalePlanResponse{
		Profile:         profile,
		RecommendedMode: profile.Mode,
		Components:      loggingScaleComponents(profile.Mode),
		MigrationSteps:  loggingScaleMigrationSteps(profile.CurrentMode, profile.Mode),
		Validation:      loggingScaleValidation(profile.Mode),
		Risks:           profile.Warnings,
		PreviewOnly:     true,
		GeneratedAt:     time.Now().UTC().Format(time.RFC3339),
	}})
}

func (h *AddonHandler) PlanLoggingScale(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	if _, ok := GetCurrentUserID(c); !ok {
		return
	}
	var req loggingScalePlanRequest
	if err := c.ShouldBindJSON(&req); err != nil && err.Error() != "EOF" {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "请求参数错误: "+err.Error())
		return
	}
	cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), clusterID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "读取日志套件配置失败: " + err.Error()})
		return
	}
	profile := loggingScaleProfileFromConfig(cfg, req)
	mode := profile.Mode
	if req.DesiredMode != "" && req.DesiredMode != "auto" {
		mode = normalizeLoggingScaleMode(req.DesiredMode)
		profile.Reasons = append(profile.Reasons, "使用用户指定的部署模式进行预览。")
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": loggingScalePlanResponse{
		Profile:         profile,
		RecommendedMode: mode,
		Components:      loggingScaleComponents(mode),
		MigrationSteps:  loggingScaleMigrationSteps(profile.CurrentMode, mode),
		Validation:      loggingScaleValidation(mode),
		Risks:           loggingScaleRisks(profile, mode),
		PreviewOnly:     true,
		GeneratedAt:     time.Now().UTC().Format(time.RFC3339),
	}})
}

func (h *AddonHandler) PlanLoggingFederationQuery(c *gin.Context) {
	if rejectP0ManagedAddonMutation(c) {
		return
	}
	clusterID, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	if _, ok := GetCurrentUserID(c); !ok {
		return
	}
	var req loggingFederationPlanRequest
	if err := c.ShouldBindJSON(&req); err != nil && err.Error() != "EOF" {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "请求参数错误: "+err.Error())
		return
	}
	clusterIDs := uniqueLoggingClusterIDs(append([]uint{clusterID}, req.ClusterIDs...))
	plans := make([]loggingFederationClusterPlan, 0, len(clusterIDs))
	ready := 0
	warnings := []string{}
	for _, targetID := range clusterIDs {
		cfg, _, err := h.loadLoggingAddonConfig(c.Request.Context(), targetID)
		plan := loggingFederationClusterPlan{ClusterID: targetID}
		if err != nil {
			plan.Status = "error"
			plan.Warnings = []string{"读取日志套件配置失败: " + err.Error()}
			warnings = append(warnings, fmt.Sprintf("集群 %d 配置读取失败。", targetID))
			plans = append(plans, plan)
			continue
		}
		plan.Status = loggingAddonStatus(cfg)
		plan.Mode = cfg.Mode
		plan.QueryMode = cfg.QueryMode
		plan.LogicalURL = firstNonEmpty(cfg.Endpoint.LogicalURL, cfg.Endpoint.URL)
		plan.MaxLines = normalizeLoggingQueryLimits(cfg.QueryLimits).MaxLines
		plan.MaxRangeSec = normalizeLoggingQueryLimits(cfg.QueryLimits).MaxRangeSeconds
		plan.Capabilities = cfg.Capabilities
		plan.Ready = cfg.Bound && (plan.Status == "Ready" || plan.Status == "ExternalBound" || plan.Status == "Degraded")
		if !cfg.Bound {
			plan.Warnings = append(plan.Warnings, "该集群未配置 Loki。")
		}
		if cfg.Bound && !cfg.Capabilities.HasNamespaceLabel {
			plan.Warnings = append(plan.Warnings, "缺少 namespace 标签，无法纳入普通用户跨集群查询。")
		}
		if plan.Ready {
			ready++
		}
		plans = append(plans, plan)
	}
	sort.Slice(plans, func(i, j int) bool { return plans[i].ClusterID < plans[j].ClusterID })
	strategy := "fanout_backend_merge"
	if ready == 0 {
		strategy = "blocked"
		warnings = append(warnings, "没有可用的 Loki 集群，跨集群查询计划不可执行。")
	} else if ready < len(plans) {
		strategy = "partial_fanout"
		warnings = append(warnings, "部分集群不可用，执行时应返回部分结果和集群级 warning。")
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": loggingFederationPlanResponse{
		ReadyClusters: ready,
		TotalClusters: len(plans),
		Clusters:      plans,
		Query:         req.Query,
		Strategy:      strategy,
		Warnings:      warnings,
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
	}})
}

func (h *AddonHandler) BuildLoggingTraceLink(c *gin.Context) {
	if _, ok := parseClusterIDParam(c, "clusterId"); !ok {
		return
	}
	if _, ok := GetCurrentUserID(c); !ok {
		return
	}
	var req loggingTraceLinkRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "请求参数错误: "+err.Error())
		return
	}
	req.TraceID = strings.TrimSpace(req.TraceID)
	if !loggingTraceIDPattern.MatchString(req.TraceID) {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "traceId 格式不合法")
		return
	}
	labels := req.LabelNames
	if len(labels) == 0 {
		labels = []string{"trace_id", "traceID", "traceid"}
	}
	candidates := loggingTraceQueryCandidates(req, labels)
	warnings := []string{"Trace 关联仅生成受控 LogQL 候选，不直接访问 Tempo/Jaeger。", "普通用户执行查询时仍会由 context-query 强制校验 namespace / workload / pod 权限。"}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": loggingTraceLinkResponse{
		TraceID:     req.TraceID,
		Supported:   len(candidates) > 0,
		Candidates:  candidates,
		Warnings:    warnings,
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
	}})
}

func (h *AddonHandler) AnalyzeLoggingCost(c *gin.Context) {
	if _, ok := parseClusterIDParam(c, "clusterId"); !ok {
		return
	}
	if _, ok := GetCurrentUserID(c); !ok {
		return
	}
	var req loggingCostAnalysisRequest
	if err := c.ShouldBindJSON(&req); err != nil && err.Error() != "EOF" {
		writeLoggingError(c, http.StatusBadRequest, errorCodeLoggingInvalid, "请求参数错误: "+err.Error())
		return
	}
	resp := loggingCostAnalysis(req)
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": resp})
}

func (h *AddonHandler) GetLoggingGovernancePolicies(c *gin.Context) {
	if _, ok := parseClusterIDParam(c, "clusterId"); !ok {
		return
	}
	if _, ok := GetCurrentUserID(c); !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": gin.H{"items": loggingGovernancePolicies(), "generatedAt": time.Now().UTC().Format(time.RFC3339)}})
}

func loggingScaleProfileFromConfig(cfg loggingAddonConfig, req loggingScalePlanRequest) loggingScaleProfile {
	policy := loggingProductionPolicyFromConfig(cfg)
	daily := req.DailyIngestGB
	if daily <= 0 {
		daily = policy.Capacity.DailyIngestGB
	}
	retention := firstNonEmpty(req.Retention, policy.Retention.Period, managedLoggingDefaultRetention)
	tenants := req.Tenants
	if tenants <= 0 {
		if policy.Tenant.Mode == "disabled" {
			tenants = 1
		} else {
			tenants = 3
		}
	}
	availability := firstNonEmpty(req.Availability, "99.5")
	storage := firstNonEmpty(req.StorageBackend, policy.ObjectStorage.Provider)
	if storage == "" {
		storage = "filesystem"
	}
	queryConcurrency := req.QueryConcurrency
	if queryConcurrency <= 0 {
		queryConcurrency = 10
	}
	current := "not_configured"
	if cfg.Mode == loggingModeManaged {
		current = loggingP4ModeMonolithic
	} else if cfg.Bound {
		current = "external"
	}
	mode, reasons := recommendLoggingScaleMode(daily, tenants, availability, storage, queryConcurrency)
	warnings := []string{}
	if mode != loggingP4ModeMonolithic && storage == "filesystem" {
		warnings = append(warnings, "simple scalable / microservices 模式应使用对象存储，filesystem 不适合多副本共享块存储。")
	}
	if current == loggingP4ModeMonolithic && mode != loggingP4ModeMonolithic {
		warnings = append(warnings, "从 monolithic 迁移到分布式形态需要独立变更窗口和数据迁移计划，P4 只生成预览。")
	}
	return loggingScaleProfile{
		Mode:             mode,
		CurrentMode:      current,
		DailyIngestGB:    roundFloat(daily, 2),
		Retention:        retention,
		Tenants:          tenants,
		Availability:     availability,
		StorageBackend:   storage,
		QueryConcurrency: queryConcurrency,
		Reasons:          reasons,
		Warnings:         warnings,
	}
}

func recommendLoggingScaleMode(daily float64, tenants int, availability string, storage string, queryConcurrency int) (string, []string) {
	reasons := []string{}
	mode := loggingP4ModeMonolithic
	if daily > 20 || tenants > 5 || queryConcurrency > 20 || strings.HasPrefix(availability, "99.9") {
		mode = loggingP4ModeSimpleScalable
		reasons = append(reasons, "写入量、租户数或可用性目标已经超过单实例舒适区。")
	} else {
		reasons = append(reasons, "写入量较小，monolithic 仍可作为低复杂度方案。")
	}
	if daily > 200 || tenants > 30 || queryConcurrency > 100 {
		mode = loggingP4ModeMicroservices
		reasons = append(reasons, "规模已经接近需要独立拆分 read/write/backend 组件和缓存层的区间。")
	}
	if storage != "" && storage != "filesystem" && mode == loggingP4ModeMonolithic && daily > 10 {
		mode = loggingP4ModeSimpleScalable
		reasons = append(reasons, "已规划对象存储，可优先评估 simple scalable 形态。")
	}
	return mode, reasons
}

func normalizeLoggingScaleMode(value string) string {
	switch strings.TrimSpace(value) {
	case loggingP4ModeSimpleScalable, "simple-scalable":
		return loggingP4ModeSimpleScalable
	case loggingP4ModeMicroservices:
		return loggingP4ModeMicroservices
	default:
		return loggingP4ModeMonolithic
	}
}

func loggingScaleComponents(mode string) []loggingScaleComponentPlan {
	switch mode {
	case loggingP4ModeMicroservices:
		return []loggingScaleComponentPlan{
			{Component: "distributor", Replicas: 3, Role: "write", Notes: "接收日志写入并分发到 ingester"},
			{Component: "ingester", Replicas: 3, Role: "write", Notes: "需要 WAL 和 ring 配置"},
			{Component: "querier", Replicas: 3, Role: "read", Notes: "按查询并发水平横向扩展"},
			{Component: "query-frontend", Replicas: 2, Role: "read", Notes: "负责查询排队、拆分和缓存"},
			{Component: "compactor", Replicas: 1, Role: "retention", Notes: "retention 和 delete request 由 compactor 处理"},
			{Component: "ruler", Replicas: 2, Role: "alerting", Notes: "执行 LogQL alerting / recording rules"},
		}
	case loggingP4ModeSimpleScalable:
		return []loggingScaleComponentPlan{
			{Component: "write", Replicas: 3, Role: "write", Notes: "distributor + ingester 聚合形态"},
			{Component: "read", Replicas: 3, Role: "read", Notes: "querier + query-frontend 聚合形态"},
			{Component: "backend", Replicas: 3, Role: "backend", Notes: "compactor / ruler / index gateway 等后台组件"},
		}
	default:
		return []loggingScaleComponentPlan{
			{Component: "loki", Replicas: 1, Role: "single", Notes: "适合低写入量和低运维复杂度场景"},
			{Component: "alloy", Replicas: 0, Role: "collector", Notes: "DaemonSet，副本数由节点数决定"},
		}
	}
}

func loggingScaleMigrationSteps(current string, target string) []string {
	if target == loggingP4ModeMonolithic || current == target {
		return []string{"保持当前部署形态，优先优化 retention、标签策略和容量。"}
	}
	return []string{
		"创建独立变更窗口，冻结 Loki 版本和对象存储配置。",
		"先在预发或影子集群部署目标形态，复用相同标签契约和 retention 策略。",
		"双写或短期并行采集，验证 labels / context-query / Grafana datasource。",
		"切换查询入口到目标 Loki，保留旧 Loki 只读窗口。",
		"确认 retention 和告警后再下线旧 monolithic 资源。",
	}
}

func loggingScaleValidation(mode string) []string {
	items := []string{"labels API 可用", "query-range 在最大时间范围内稳定返回", "context-query 权限校验不被绕过", "retention compactor 生效"}
	if mode != loggingP4ModeMonolithic {
		items = append(items, "对象存储读写探测成功", "组件副本跨节点调度", "读写路径压测通过", "query-frontend 队列和超时符合限制")
	}
	return items
}

func loggingScaleRisks(profile loggingScaleProfile, mode string) []string {
	risks := append([]string{}, profile.Warnings...)
	if mode != loggingP4ModeMonolithic {
		risks = append(risks, "P4 当前只生成规划，不自动创建 microservices 资源。")
	}
	if profile.Tenants > 1 {
		risks = append(risks, "多租户必须确认 X-Scope-OrgID 来源可信，不能由普通用户任意覆盖。")
	}
	return risks
}

func uniqueLoggingClusterIDs(values []uint) []uint {
	seen := map[uint]bool{}
	out := []uint{}
	for _, value := range values {
		if value == 0 || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func loggingTraceQueryCandidates(req loggingTraceLinkRequest, labelNames []string) []loggingTraceQueryCandidate {
	matchers := []string{}
	if req.Namespace != "" {
		matchers = append(matchers, fmt.Sprintf(`namespace=%q`, req.Namespace))
	}
	if req.WorkloadName != "" {
		matchers = append(matchers, fmt.Sprintf(`workload=%q`, req.WorkloadName))
	}
	if req.WorkloadKind != "" {
		matchers = append(matchers, fmt.Sprintf(`workload_kind=%q`, req.WorkloadKind))
	}
	if req.Pod != "" {
		matchers = append(matchers, fmt.Sprintf(`pod=%q`, req.Pod))
	}
	if req.Container != "" {
		matchers = append(matchers, fmt.Sprintf(`container=%q`, req.Container))
	}
	selector := "{" + strings.Join(matchers, ",") + "}"
	if selector == "{}" {
		selector = `{namespace=~".+"}`
	}
	candidates := []loggingTraceQueryCandidate{
		{
			Name:        "日志内容匹配 traceId",
			Mode:        "content",
			Query:       fmt.Sprintf(`%s |= %q`, selector, req.TraceID),
			Description: "适用于 traceId 只写在日志正文里的应用。",
		},
	}
	for _, label := range labelNames {
		label = strings.TrimSpace(label)
		if !loggingSafeLabelName.MatchString(label) {
			continue
		}
		candidates = append(candidates, loggingTraceQueryCandidate{
			Name:        "标签匹配 " + label,
			Mode:        "label",
			Query:       fmt.Sprintf(`{%s=%q}`, label, req.TraceID),
			Description: "仅在 Loki 中已将该字段作为低风险 label 或 structured metadata 查询字段时使用。",
		})
	}
	return candidates
}

func loggingCostAnalysis(req loggingCostAnalysisRequest) loggingCostAnalysisResponse {
	policy := defaultLoggingProductionPolicy()
	retention := firstNonEmpty(req.Retention, managedLoggingDefaultRetention)
	hours, err := managedLoggingRetentionHours(retention)
	if err != nil {
		hours, _ = managedLoggingRetentionHours(managedLoggingDefaultRetention)
	}
	days := float64(hours) / 24
	daily := req.DailyIngestGB
	if daily <= 0 {
		daily = policy.Capacity.DailyIngestGB
	}
	compression := req.CompressionRatio
	if compression <= 0 || compression > 1 {
		compression = policy.Capacity.CompressionRatio
	}
	replicas := req.ReplicationFactor
	if replicas <= 0 {
		replicas = policy.Capacity.ReplicationFactor
	}
	storageGB := daily * days * compression * float64(replicas)
	monthlyIngest := daily * 30
	currency := firstNonEmpty(strings.TrimSpace(req.Currency), "CNY")
	breakdown := loggingCostBreakdown{
		Storage: roundFloat(storageGB*req.StorageUnitCostGBMonth, 2),
		Ingest:  roundFloat(monthlyIngest*req.IngestUnitCostGB, 2),
		Query:   roundFloat(float64(req.MonthlyQueries)/1000*req.QueryUnitCostPerThousand, 2),
		Egress:  roundFloat(req.EgressGB*req.EgressUnitCostGB, 2),
	}
	breakdown.Total = roundFloat(breakdown.Storage+breakdown.Ingest+breakdown.Query+breakdown.Egress, 2)
	drivers := []string{"每日写入量", "retention 周期", "副本系数", "对象存储单价"}
	recommendations := []string{}
	if days > 30 {
		recommendations = append(recommendations, "超过 30 天的热日志建议评估分层存储或降低保留周期。")
	}
	if replicas > 1 {
		recommendations = append(recommendations, "副本系数会线性放大存储成本，应结合可用性目标设置。")
	}
	if req.MonthlyQueries > 100000 {
		recommendations = append(recommendations, "查询量较高，建议启用 query-frontend 缓存和查询模板治理。")
	}
	return loggingCostAnalysisResponse{
		RetentionDays:      roundFloat(days, 2),
		EstimatedStorageGB: roundFloat(storageGB, 2),
		MonthlyIngestGB:    roundFloat(monthlyIngest, 2),
		Currency:           currency,
		Breakdown:          breakdown,
		Drivers:            drivers,
		Recommendations:    recommendations,
		GeneratedAt:        time.Now().UTC().Format(time.RFC3339),
	}
}

func loggingGovernancePolicies() []loggingGovernancePolicy {
	return []loggingGovernancePolicy{
		{
			Key:         "label_cardinality_guard",
			Name:        "高基数标签治理",
			Category:    "labels",
			Severity:    "critical",
			Description: "避免把 pod_uid、container_id、request_id、user_id 等动态字段默认提升为 Loki index label。",
			Signals:     []string{"labels 数量持续增长", "单 namespace stream 数异常", "查询命中大量 tiny streams"},
			Actions:     []string{"保留 namespace/pod/container/workload 等排障标签", "高基数字段转为 structured metadata 或日志内容过滤", "在 Alloy relabel 阶段 drop 动态 label"},
		},
		{
			Key:         "query_budget_guard",
			Name:        "查询预算保护",
			Category:    "query",
			Severity:    "warning",
			Description: "为 namespace、用户和 raw LogQL 设置时间范围、行数、并发和超时限制。",
			Signals:     []string{"Loki timeout 增加", "query frontend queue 增长", "单用户频繁大范围查询"},
			Actions:     []string{"普通用户使用 context-query", "管理员 raw LogQL 仍受 maxRange/maxLines 限制", "导出任务限制最大体积"},
		},
		{
			Key:         "retention_tiering",
			Name:        "Retention 分层治理",
			Category:    "retention",
			Severity:    "info",
			Description: "按环境、namespace 或租户建立热日志和冷归档边界，避免所有日志统一长期保留。",
			Signals:     []string{"PVC 使用率持续高于 80%", "低价值 namespace 占用大量容量", "保留周期超过排障需要"},
			Actions:     []string{"生产 namespace 使用更长 retention", "开发测试 namespace 缩短 retention", "长期审计日志转对象存储或专用审计系统"},
		},
		{
			Key:         "sensitive_log_hygiene",
			Name:        "敏感日志治理",
			Category:    "security",
			Severity:    "critical",
			Description: "识别 token、password、authorization、身份证号等敏感内容进入应用日志的风险。",
			Signals:     []string{"日志中出现 Authorization/Bearer", "日志中出现 password/token 字段", "导出日志包含疑似个人信息"},
			Actions:     []string{"应用侧脱敏优先", "采集侧增加 drop/mask 规则", "导出和分享保留审计记录"},
		},
	}
}
