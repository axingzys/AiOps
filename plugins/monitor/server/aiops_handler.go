package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	biz "github.com/ydcloud-dy/opshub/internal/biz/aiops"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	aiopsservice "github.com/ydcloud-dy/opshub/internal/service/aiops"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"github.com/ydcloud-dy/opshub/plugins/monitor/service"
	"gorm.io/gorm"
)

const monitorAIOpsMenuPermission = "_monitor_monitor_aiops"

type AIOpsHandler struct {
	db           *gorm.DB
	orchestrator *aiopsservice.Orchestrator
	permissions  rbacbiz.AssetPermissionRepo
	roles        rbacbiz.RoleRepo
	menuChecker  monitorMenuPermissionChecker
}

func NewAIOpsHandler(db *gorm.DB, checker monitorMenuPermissionChecker) *AIOpsHandler {
	if checker == nil {
		checker = newMonitorMenuPermissionChecker(db)
	}
	return &AIOpsHandler{
		db:           db,
		orchestrator: aiopsservice.NewOrchestrator(db),
		permissions:  rbacdata.NewAssetPermissionRepo(db),
		roles:        rbacdata.NewRoleRepo(db),
		menuChecker:  checker,
	}
}

func RegisterAIOpsRoutes(monitorGroup *gin.RouterGroup, db *gorm.DB, checker monitorMenuPermissionChecker) {
	h := NewAIOpsHandler(db, checker)
	g := monitorGroup.Group("/aiops")
	{
		g.GET("/workbench-meta", h.GetWorkbenchMeta)
		g.GET("/clusters", h.GetTopologyClusters)
		g.POST("/context", h.CollectContextOnly)
		g.POST("/diagnose", h.RunDiagnosisSync)
		g.POST("/diagnose/stream", h.RunDiagnosisStream)
		g.GET("/latest", h.GetLatestDiagnosisForTarget)
		g.GET("/runs", h.ListDiagnosisRuns)
		g.GET("/runs/:id", h.GetDiagnosisRunDetail)
		g.DELETE("/runs/:id", h.DeleteDiagnosisRun)
		g.GET("/cases", h.ListCaseMemories)
		g.POST("/cases", h.ArchiveCaseMemory)
		g.DELETE("/cases/:id", h.DeleteCaseMemory)

		// Interactive Agentic Investigation Chat & Controlled Read-Only Host SSH
		g.GET("/chat/suggestions", h.GetChatQuickSuggestions)
		g.GET("/chat/sessions", h.ListChatSessions)
		g.GET("/chat/sessions/:id", h.GetChatSessionDetail)
		g.PATCH("/chat/sessions/:id", h.RenameChatSession)
		g.DELETE("/chat/sessions/:id", h.DeleteChatSession)
		g.POST("/chat/message/stream", h.SendChatMessageStream)
		g.POST("/chat/approve/stream", h.ApproveChatSSHStream)
		g.GET("/chat/ssh-audits", h.ListHostCommandAudits)
	}
}

func (h *AIOpsHandler) resolveActor(c *gin.Context) (biz.ActorContext, bool) {
	userID := rbacservice.GetUserID(c)
	if userID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"code": http.StatusUnauthorized, "message": "未登录"})
		return biz.ActorContext{}, false
	}
	ctx := c.Request.Context()
	active, err := rbacdata.IsActiveUser(ctx, h.db, userID)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "账号状态校验失败")
		return biz.ActorContext{}, false
	}
	if !active {
		response.ErrorCode(c, http.StatusForbidden, "账号已禁用")
		return biz.ActorContext{}, false
	}

	roles, err := h.roles.GetByUserID(ctx, userID)
	if err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "角色权限读取失败")
		return biz.ActorContext{}, false
	}
	isPlatformAdmin := rbacbiz.HasPlatformAction(roles, rbacbiz.ActionPlatformAdminister)
	canManageAllHosts := isPlatformAdmin || rbacbiz.HasPlatformAction(roles, rbacbiz.ActionHostManageAll)

	allowedMap := map[uint]bool{}
	if !canManageAllHosts {
		ids, pErr := h.permissions.GetUserAccessibleHostIDsWithPermission(ctx, userID, rbacbiz.PermissionView)
		if pErr == nil {
			for _, id := range ids {
				allowedMap[id] = true
			}
		}
	}

	hasPerm := func(codes ...string) bool {
		if isPlatformAdmin {
			return true
		}
		if h.menuChecker == nil {
			return false
		}
		for _, code := range codes {
			if ok, cErr := h.menuChecker(ctx, userID, code); cErr == nil && ok {
				return true
			}
		}
		return false
	}

	return biz.ActorContext{
		UserID:            userID,
		Username:          rbacservice.GetUsername(c),
		ClientIP:          c.ClientIP(),
		IsPlatformAdmin:   isPlatformAdmin,
		CanManageAllHosts: canManageAllHosts,
		AllowedHostIDs:    allowedMap,
		CanViewHosts:      hasPerm(hostMonitorMenuPermission, hostManagementMenuPermission, monitorOverviewMenuPermission, monitorAIOpsMenuPermission),
		CanTerminalAudit:  hasPerm("terminal-audit", "terminal:audit"),
		CanViewTasks:      hasPerm("_task_task_history", "task-center", "_task_task"),
		CanDatabaseDiag:   hasPerm(databaseDiagnosisViewPermission, databaseInstanceViewPermission),
		CanHostInspection: hasPerm(hostInspectionMenuPermission),
	}, true
}

type workbenchOptionItem struct {
	ID       uint   `json:"id"`
	Name     string `json:"name"`
	Subtitle string `json:"subtitle,omitempty"`
	Status   string `json:"status,omitempty"`
}

func (h *AIOpsHandler) GetWorkbenchMeta(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	cfg := biz.LoadConfig(ctx, h.db)
	clustersResp := service.BuildTopologyClusters(ctx, h.db, actor.AllowedHostIDs, actor.IsPlatformAdmin || actor.CanManageAllHosts)
	service.EnrichTopologyClustersWithAPMGrayFailures(ctx, &clustersResp, actor.UserID, actor.IsPlatformAdmin)

	todayStart := time.Now().Truncate(24 * time.Hour)
	var todayRuns int64
	runQ := h.db.WithContext(ctx).Model(&biz.DiagnosisRun{}).Where("created_at >= ?", todayStart)
	if !actor.IsPlatformAdmin {
		runQ = runQ.Where("operator_id = ?", actor.UserID)
	}
	_ = runQ.Count(&todayRuns).Error

	var caseTotal int64
	_ = h.db.WithContext(ctx).Model(&biz.CaseMemory{}).Count(&caseTotal).Error

	// Quick-picker options filtered by actor permissions
	var k8sClusters []workbenchOptionItem
	type k8sRow struct {
		ID     uint   `gorm:"column:id"`
		Name   string `gorm:"column:name"`
		Status int    `gorm:"column:status"`
	}
	var rawClusters []k8sRow
	qK8s := h.db.WithContext(ctx).Table("k8s_clusters").Select("id, name, status").Where("is_deleted = 0")
	if !actor.IsPlatformAdmin {
		qK8s = qK8s.Where("EXISTS (SELECT 1 FROM k8s_user_role_bindings WHERE k8s_user_role_bindings.cluster_id = k8s_clusters.id AND k8s_user_role_bindings.user_id = ?)", actor.UserID)
	}
	_ = qK8s.Order("id ASC").Limit(50).Find(&rawClusters).Error
	for _, rc := range rawClusters {
		k8sClusters = append(k8sClusters, workbenchOptionItem{
			ID:     rc.ID,
			Name:   rc.Name,
			Status: map[bool]string{true: "online", false: "offline"}[rc.Status == 1],
		})
	}

	var hostOpts []workbenchOptionItem
	var hosts []assetbiz.Host
	_ = h.db.WithContext(ctx).Select("id, name, ip, collect_status").Where("deleted_at IS NULL").Order("collect_status DESC, id ASC").Limit(200).Find(&hosts).Error
	for _, ho := range hosts {
		if !actor.CanReadHost(ho.ID) {
			continue
		}
		hostOpts = append(hostOpts, workbenchOptionItem{
			ID:       ho.ID,
			Name:     ho.Name,
			Subtitle: ho.IP,
			Status:   ho.CollectStatus,
		})
	}

	var siteOpts []workbenchOptionItem
	var gws []assetbiz.AgentSiteGateway
	_ = h.db.WithContext(ctx).Where("enabled = ?", true).Order("id ASC").Find(&gws).Error
	now := time.Now()
	for _, gw := range gws {
		siteOpts = append(siteOpts, workbenchOptionItem{
			ID:       gw.ID,
			Name:     gw.Name,
			Subtitle: gw.URL,
			Status:   map[bool]string{true: "online", false: "offline"}[gw.Online(now)],
		})
	}

	var dbOpts []workbenchOptionItem
	if actor.IsPlatformAdmin || actor.CanDatabaseDiag {
		var dbs []dbbiz.DatabaseInstance
		_ = h.db.WithContext(ctx).Select("id, name, db_type, host, port, status").Where("deleted_at IS NULL").Order("id ASC").Limit(100).Find(&dbs).Error
		for _, di := range dbs {
			dbOpts = append(dbOpts, workbenchOptionItem{
				ID:       di.ID,
				Name:     di.Name,
				Subtitle: fmt.Sprintf("%s · %s:%d", strings.ToUpper(di.DBType), di.Host, di.Port),
				Status:   di.Status,
			})
		}
	}

	response.Success(c, gin.H{
		"modelEnabled":        cfg.Enabled,
		"provider":            cfg.Provider,
		"model":               cfg.Model,
		"enableStreaming":     cfg.EnableStreaming,
		"activeClusterCount":  clustersResp.ClusterCount,
		"rawIncidentTotal":    clustersResp.RawIncidentTotal,
		"recoverySiteCount":   len(clustersResp.RecoveryCheckList),
		"subHealthCount":      clustersResp.SubHealthTotal,
		"todayRunCount":       todayRuns,
		"caseMemoryCount":     caseTotal,
		"k8sClusters":         k8sClusters,
		"hosts":               hostOpts,
		"siteGateways":        siteOpts,
		"databaseInstances":   dbOpts,
	})
}

func (h *AIOpsHandler) GetTopologyClusters(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	res := service.BuildTopologyClusters(c.Request.Context(), h.db, actor.AllowedHostIDs, actor.IsPlatformAdmin || actor.CanManageAllHosts)
	service.EnrichTopologyClustersWithAPMGrayFailures(c.Request.Context(), &res, actor.UserID, actor.IsPlatformAdmin)
	response.Success(c, res)
}

func (h *AIOpsHandler) CollectContextOnly(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	var target biz.DiagnosisTarget
	if err := c.ShouldBindJSON(&target); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "诊断目标参数格式错误")
		return
	}
	bundle, _, err := h.orchestrator.CollectContext(c.Request.Context(), actor, target, nil)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	response.Success(c, bundle)
}

func (h *AIOpsHandler) RunDiagnosisSync(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	var target biz.DiagnosisTarget
	if err := c.ShouldBindJSON(&target); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "诊断目标参数格式错误")
		return
	}
	res, err := h.orchestrator.RunDiagnosis(c.Request.Context(), actor, target, false, nil)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	response.Success(c, res)
}

func (h *AIOpsHandler) RunDiagnosisStream(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	var target biz.DiagnosisTarget
	if err := c.ShouldBindJSON(&target); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "诊断目标参数格式错误")
		return
	}

	c.Writer.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	c.Writer.Header().Set("Cache-Control", "no-cache, no-transform")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(http.StatusOK)
	c.Writer.Flush()

	writeSSE := func(ev aiopsservice.StreamEvent) {
		raw, err := json.Marshal(ev.Data)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", ev.Event, string(raw))
		c.Writer.Flush()
	}

	_, err := h.orchestrator.RunDiagnosis(c.Request.Context(), actor, target, true, writeSSE)
	if err != nil {
		writeSSE(aiopsservice.StreamEvent{
			Event: "error",
			Data:  map[string]string{"message": err.Error()},
		})
	}
}

func (h *AIOpsHandler) GetLatestDiagnosisForTarget(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	targetKey := strings.TrimSpace(c.Query("targetKey"))
	if targetKey == "" {
		response.Success(c, nil)
		return
	}
	q := h.db.WithContext(c.Request.Context()).Where("target_key = ? AND status = 'completed'", targetKey)
	if !actor.IsPlatformAdmin {
		q = q.Where("operator_id = ?", actor.UserID)
	}
	var run biz.DiagnosisRun
	if err := q.Order("id DESC").Limit(1).Find(&run).Error; err != nil || run.ID == 0 {
		response.Success(c, nil)
		return
	}
	detail, err := decodeRunDetail(run)
	if err != nil {
		response.Success(c, nil)
		return
	}
	response.Success(c, detail)
}

func (h *AIOpsHandler) ListDiagnosisRuns(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "15"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 15
	}
	q := h.db.WithContext(c.Request.Context()).Model(&biz.DiagnosisRun{})
	if !actor.IsPlatformAdmin {
		q = q.Where("operator_id = ?", actor.UserID)
	}
	if sc := strings.TrimSpace(c.Query("scenario")); sc != "" {
		q = q.Where("scenario = ?", sc)
	}
	if kw := strings.TrimSpace(c.Query("keyword")); kw != "" {
		q = q.Where("subject_title LIKE ? OR verdict_summary LIKE ?", "%"+kw+"%", "%"+kw+"%")
	}
	var total int64
	var rows []biz.DiagnosisRun
	_ = q.Count(&total).Error
	_ = q.Select("id, scenario, target_key, subject_title, status, primary_category, verdict_summary, provider, model, context_cost_ms, llm_latency_ms, prompt_tokens, completion_tokens, error_message, operator_name, created_at").
		Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&rows).Error

	items := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		items = append(items, gin.H{
			"id":               r.ID,
			"scenario":         r.Scenario,
			"scenarioLabel":    biz.ScenarioLabel(biz.ScenarioType(r.Scenario)),
			"targetKey":        r.TargetKey,
			"subjectTitle":     r.SubjectTitle,
			"status":           r.Status,
			"primaryCategory":  r.PrimaryCategory,
			"categoryLabel":    biz.CategoryLabel(r.PrimaryCategory),
			"verdictSummary":   r.VerdictSummary,
			"provider":         r.Provider,
			"model":            r.Model,
			"contextCostMs":    r.ContextCostMs,
			"llmLatencyMs":     r.LLMLatencyMs,
			"promptTokens":     r.PromptTokens,
			"completionTokens": r.CompletionTokens,
			"errorMessage":     r.ErrorMessage,
			"operatorName":     r.OperatorName,
			"createdAt":        r.CreatedAt.Local().Format("2006-01-02 15:04:05"),
		})
	}
	response.Pagination(c, total, page, pageSize, items)
}

func (h *AIOpsHandler) GetDiagnosisRunDetail(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的记录 ID")
		return
	}
	var run biz.DiagnosisRun
	if err := h.db.WithContext(c.Request.Context()).Where("id = ?", id).Limit(1).Find(&run).Error; err != nil || run.ID == 0 {
		response.ErrorCode(c, http.StatusNotFound, "研判记录不存在")
		return
	}
	if !actor.IsPlatformAdmin && run.OperatorID != actor.UserID {
		response.ErrorCode(c, http.StatusForbidden, "无权查看他人的研判记录详情")
		return
	}
	detail, dErr := decodeRunDetail(run)
	if dErr != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "解析历史研判记录失败")
		return
	}
	response.Success(c, detail)
}

func (h *AIOpsHandler) DeleteDiagnosisRun(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的记录 ID")
		return
	}
	var run biz.DiagnosisRun
	if err := h.db.WithContext(c.Request.Context()).Where("id = ?", id).Limit(1).Find(&run).Error; err != nil || run.ID == 0 {
		response.ErrorCode(c, http.StatusNotFound, "研判记录不存在")
		return
	}
	if !actor.IsPlatformAdmin && run.OperatorID != actor.UserID {
		response.ErrorCode(c, http.StatusForbidden, "仅管理员或发起人本人可删除该研判记录")
		return
	}
	if err := h.db.WithContext(c.Request.Context()).Delete(&biz.DiagnosisRun{}, id).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "删除研判记录失败")
		return
	}
	response.Success(c, gin.H{"deleted": id})
}

func decodeRunDetail(run biz.DiagnosisRun) (biz.DiagnosisResponse, error) {
	var bundle biz.ContextBundle
	if err := json.Unmarshal([]byte(run.BundleJSON), &bundle); err != nil {
		return biz.DiagnosisResponse{}, err
	}
	out := biz.DiagnosisResponse{
		RunID:         run.ID,
		Status:        run.Status,
		ModelEnabled:  run.Provider != "",
		Provider:      run.Provider,
		Model:         run.Model,
		ContextCostMs: run.ContextCostMs,
		LLMLatencyMs:  run.LLMLatencyMs,
		ReasoningText: run.ReasoningText,
		ErrorMessage:  run.ErrorMessage,
		Bundle:        bundle,
	}
	if run.ResultJSON != "" && run.ResultJSON != "{}" {
		var res biz.EliminationResult
		if json.Unmarshal([]byte(run.ResultJSON), &res) == nil && res.Verdict != "" {
			out.Result = &res
		}
	}
	return out, nil
}

func (h *AIOpsHandler) ListCaseMemories(c *gin.Context) {
	_, ok := h.resolveActor(c)
	if !ok {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "15"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 15
	}
	q := h.db.WithContext(c.Request.Context()).Model(&biz.CaseMemory{})
	if sc := strings.TrimSpace(c.Query("scenario")); sc != "" {
		q = q.Where("scenario = ?", sc)
	}
	if cat := strings.TrimSpace(c.Query("category")); cat != "" {
		q = q.Where("root_cause_category = ?", cat)
	}
	if kw := strings.TrimSpace(c.Query("keyword")); kw != "" {
		q = q.Where("symptom_title LIKE ? OR confirmed_cause LIKE ? OR resolution_action LIKE ?", "%"+kw+"%", "%"+kw+"%", "%"+kw+"%")
	}
	var total int64
	var rows []biz.CaseMemory
	_ = q.Count(&total).Error
	_ = q.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&rows).Error

	items := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		items = append(items, gin.H{
			"id":                r.ID,
			"scenario":          r.Scenario,
			"scenarioLabel":     biz.ScenarioLabel(biz.ScenarioType(r.Scenario)),
			"targetScope":       r.TargetScope,
			"fingerprint":       r.Fingerprint,
			"symptomTitle":      r.SymptomTitle,
			"rootCauseCategory": r.RootCauseCategory,
			"categoryLabel":     biz.CategoryLabel(r.RootCauseCategory),
			"confirmedCause":    r.ConfirmedCause,
			"resolutionAction":  r.ResolutionAction,
			"sourceRunId":       r.SourceRunID,
			"hitCount":          r.HitCount,
			"confirmedBy":       r.ConfirmedBy,
			"createdAt":         r.CreatedAt.Local().Format("2006-01-02 15:04:05"),
		})
	}
	response.Pagination(c, total, page, pageSize, items)
}

func (h *AIOpsHandler) ArchiveCaseMemory(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	var req aiopsservice.ArchiveCaseRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorCode(c, http.StatusBadRequest, "请求参数格式错误")
		return
	}
	saved, err := h.orchestrator.ArchiveCaseMemory(c.Request.Context(), actor, req)
	if err != nil {
		response.ErrorCode(c, http.StatusBadRequest, err.Error())
		return
	}
	response.Success(c, saved)
}

func (h *AIOpsHandler) DeleteCaseMemory(c *gin.Context) {
	actor, ok := h.resolveActor(c)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.ErrorCode(c, http.StatusBadRequest, "无效的案例 ID")
		return
	}
	var row biz.CaseMemory
	if err := h.db.WithContext(c.Request.Context()).Where("id = ?", id).Limit(1).Find(&row).Error; err != nil || row.ID == 0 {
		response.ErrorCode(c, http.StatusNotFound, "案例不存在")
		return
	}
	if !actor.IsPlatformAdmin && row.ConfirmedBy != actor.Username {
		response.ErrorCode(c, http.StatusForbidden, "仅管理员或归档人本人可删除该案例")
		return
	}
	if err := h.db.WithContext(c.Request.Context()).Delete(&biz.CaseMemory{}, id).Error; err != nil {
		response.ErrorCode(c, http.StatusInternalServerError, "删除案例失败")
		return
	}
	response.Success(c, gin.H{"deleted": id})
}
