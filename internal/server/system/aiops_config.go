package system

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	biz "github.com/ydcloud-dy/opshub/internal/biz/aiops"
	aiopsservice "github.com/ydcloud-dy/opshub/internal/service/aiops"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"gorm.io/gorm"
)

type aiopsConfigSaveRequest struct {
	biz.Config
	APIKey      string `json:"apiKey"`
	ClearAPIKey bool   `json:"clearApiKey"`
}

type aiopsAuditRowVO struct {
	ID               uint64 `json:"id"`
	Scenario         string `json:"scenario"`
	ScenarioLabel    string `json:"scenarioLabel"`
	SubjectTitle     string `json:"subjectTitle"`
	Status           string `json:"status"`
	StatusLabel      string `json:"statusLabel"`
	PrimaryCategory  string `json:"primaryCategory"`
	CategoryLabel    string `json:"categoryLabel"`
	VerdictSummary   string `json:"verdictSummary"`
	Provider         string `json:"provider"`
	Model            string `json:"model"`
	ContextCostMs    int64  `json:"contextCostMs"`
	LLMLatencyMs     int64  `json:"llmLatencyMs"`
	PromptTokens     int    `json:"promptTokens"`
	CompletionTokens int    `json:"completionTokens"`
	ErrorMessage     string `json:"errorMessage,omitempty"`
	OperatorName     string `json:"operatorName"`
	CreatedAt        string `json:"createdAt"`
}

func runStatusLabel(st string) string {
	switch st {
	case "completed":
		return "研判完成"
	case "cached":
		return "命中短期缓存"
	case "context_only":
		return "仅本地取证"
	case "degraded":
		return "模型降级(已保留现场)"
	case "failed":
		return "调用失败"
	default:
		return st
	}
}

func (s *HTTPServer) registerAIOpsConfigRoutes(configGroup *gin.RouterGroup, requireAdmin gin.HandlerFunc, db *gorm.DB) {
	configGroup.GET("/aiops", func(c *gin.Context) {
		cfg := biz.LoadConfig(c.Request.Context(), db)
		cfg.KeyCipher = ""
		response.Success(c, cfg)
	})

	configGroup.PUT("/aiops", requireAdmin, func(c *gin.Context) {
		req := aiopsConfigSaveRequest{Config: biz.LoadConfig(c.Request.Context(), db)}
		if err := c.ShouldBindJSON(&req); err != nil {
			response.ErrorCode(c, http.StatusBadRequest, "请求参数格式错误")
			return
		}
		saved, err := aiopsservice.PrepareAndSaveConfig(c.Request.Context(), db, req.Config, req.APIKey, req.ClearAPIKey)
		if err != nil {
			response.ErrorCode(c, http.StatusBadRequest, err.Error())
			return
		}
		response.Success(c, saved)
	})

	configGroup.POST("/aiops/test", requireAdmin, func(c *gin.Context) {
		req := aiopsConfigSaveRequest{Config: biz.LoadConfig(c.Request.Context(), db)}
		if err := c.ShouldBindJSON(&req); err != nil {
			response.ErrorCode(c, http.StatusBadRequest, "请求参数格式错误")
			return
		}
		res, err := aiopsservice.TestModelConnectivity(c.Request.Context(), db, req.Config, req.APIKey)
		if err != nil {
			response.ErrorCode(c, http.StatusBadRequest, err.Error())
			return
		}
		response.Success(c, res)
	})

	configGroup.GET("/aiops/runs", requireAdmin, func(c *gin.Context) {
		page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
		pageSize, _ := strconv.Atoi(c.DefaultQuery("pageSize", "15"))
		if page < 1 {
			page = 1
		}
		if pageSize < 1 || pageSize > 100 {
			pageSize = 15
		}
		var total int64
		var rows []biz.DiagnosisRun
		q := db.WithContext(c.Request.Context()).Model(&biz.DiagnosisRun{})
		if st := c.Query("status"); st != "" {
			q = q.Where("status = ?", st)
		}
		if sc := c.Query("scenario"); sc != "" {
			q = q.Where("scenario = ?", sc)
		}
		_ = q.Count(&total).Error
		_ = q.Select("id, scenario, subject_title, status, primary_category, verdict_summary, provider, model, context_cost_ms, llm_latency_ms, prompt_tokens, completion_tokens, error_message, operator_name, created_at").
			Order("id DESC").
			Offset((page - 1) * pageSize).
			Limit(pageSize).
			Find(&rows).Error

		items := make([]aiopsAuditRowVO, 0, len(rows))
		for _, r := range rows {
			items = append(items, aiopsAuditRowVO{
				ID:               r.ID,
				Scenario:         r.Scenario,
				ScenarioLabel:    biz.ScenarioLabel(biz.ScenarioType(r.Scenario)),
				SubjectTitle:     r.SubjectTitle,
				Status:           r.Status,
				StatusLabel:      runStatusLabel(r.Status),
				PrimaryCategory:  r.PrimaryCategory,
				CategoryLabel:    biz.CategoryLabel(r.PrimaryCategory),
				VerdictSummary:   r.VerdictSummary,
				Provider:         r.Provider,
				Model:            r.Model,
				ContextCostMs:    r.ContextCostMs,
				LLMLatencyMs:     r.LLMLatencyMs,
				PromptTokens:     r.PromptTokens,
				CompletionTokens: r.CompletionTokens,
				ErrorMessage:     r.ErrorMessage,
				OperatorName:     r.OperatorName,
				CreatedAt:        r.CreatedAt.Format("2006-01-02 15:04:05"),
			})
		}
		response.Pagination(c, total, page, pageSize, items)
	})
}
