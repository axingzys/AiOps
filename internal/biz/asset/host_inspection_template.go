package asset

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
)

var ErrInspectionTemplateConflict = errors.New("巡检模板已被修改，请刷新后重试")
var ErrInspectionTemplateForbidden = errors.New("无权修改或使用此巡检模板")
var ErrInspectionTemplateInUse = errors.New("巡检模板仍被定时计划使用，请先调整计划")
var ErrInspectionAlertSourceUnavailable = errors.New("当前告警数据源尚未启用")

var HostInspectionCategories = []string{"connectivity", "resource", "disk", "agent", "network", "process", "metric", "alert"}

type HostInspectionTemplate struct {
	MonitorMode    string `gorm:"size:20" json:"-"`
	ReportWindow   string `gorm:"size:20" json:"-"`
	AppendicesJSON string `gorm:"type:text" json:"-"`
	gorm.Model
	Name               string  `gorm:"type:varchar(120);not null" json:"name"`
	Description        string  `gorm:"type:varchar(500)" json:"description"`
	BuiltinKey         *string `gorm:"type:varchar(40);uniqueIndex" json:"-"`
	Version            int     `gorm:"not null;default:1" json:"version"`
	CategoriesJSON              string  `gorm:"type:text" json:"-"`
	ThresholdsJSON              string  `gorm:"type:text" json:"-"`
	MonitorRuleIDsJSON          string  `gorm:"type:text" json:"-"`
	AllowedExposedPortsJSON     string  `gorm:"type:text" json:"-"`
	ExcludedAppLogRuleNamesJSON string  `gorm:"type:text" json:"-"`
	CreatedBy                   uint    `gorm:"index" json:"createdBy"`
}

func (HostInspectionTemplate) TableName() string { return "asset_host_inspection_templates" }

type HostInspectionThresholds struct {
	CPUWarning                 float64 `json:"cpuWarning"`
	CPUHigh                    float64 `json:"cpuHigh"`
	MemoryWarning              float64 `json:"memoryWarning"`
	MemoryHigh                 float64 `json:"memoryHigh"`
	DiskWarning                float64 `json:"diskWarning"`
	DiskHigh                   float64 `json:"diskHigh"`
	InodeWarning               float64 `json:"inodeWarning"`
	InodeHigh                  float64 `json:"inodeHigh"`
	ProcessCPUWarning          float64 `json:"processCpuWarning"`
	ProcessMemoryWarning       float64 `json:"processMemoryWarning"`
	DiskBusyWarning            float64 `json:"diskBusyWarning"`
	DiskBusyHigh               float64 `json:"diskBusyHigh"`
	DiskAwaitWarningMS         float64 `json:"diskAwaitWarningMs"`
	DiskAwaitHighMS            float64 `json:"diskAwaitHighMs"`
	HostStaleHours             float64 `json:"hostStaleHours"`
	InventoryStaleHours        float64 `json:"inventoryStaleHours"`
	AgentHeartbeatStaleSeconds float64 `json:"agentHeartbeatStaleSeconds"`
	AgentInventoryStaleSeconds float64 `json:"agentInventoryStaleSeconds"`
}

func DefaultHostInspectionThresholds() HostInspectionThresholds {
	return HostInspectionThresholds{CPUWarning: 75, CPUHigh: 90, MemoryWarning: 75, MemoryHigh: 90, DiskWarning: 80, DiskHigh: 90,
		InodeWarning: 85, InodeHigh: 95, ProcessCPUWarning: 80, ProcessMemoryWarning: 80, DiskBusyWarning: 80, DiskBusyHigh: 95,
		DiskAwaitWarningMS: 50, DiskAwaitHighMS: 100, HostStaleHours: 24, InventoryStaleHours: 24, AgentHeartbeatStaleSeconds: 180, AgentInventoryStaleSeconds: 180}
}

type HostInspectionTemplateSnapshot struct {
	MonitorMode    string                      `json:"monitorMode"`
	ReportWindow   string                      `json:"reportWindow"`
	Appendices     []string                    `json:"appendices"`
	RuleVersion    string                      `json:"ruleVersion"`
	ID             uint                        `json:"id"`
	Name           string                      `json:"name"`
	Version        int                         `json:"version"`
	Categories     []string                    `json:"categories"`
	Thresholds     HostInspectionThresholds    `json:"thresholds"`
	MonitorRuleIDs          []uint                      `json:"monitorRuleIds"`
	MonitorRules            []HostInspectionMonitorRule `json:"monitorRules,omitempty"`
	AllowedExposedPorts     []int                       `json:"allowedExposedPorts,omitempty"`
	ExcludedAppLogRuleNames []string                    `json:"excludedAppLogRuleNames,omitempty"`
}
type HostInspectionTemplateVO struct {
	HostInspectionTemplateSnapshot
	Description string `json:"description"`
	Builtin     bool   `json:"builtin"`
	BuiltinKey  string `json:"builtinKey"`
	CreatedBy   uint   `json:"createdBy"`
	UpdatedAt   string `json:"updatedAt"`
}
type HostInspectionTemplateRequest struct {
	MonitorMode    string             `json:"monitorMode"`
	ReportWindow   string             `json:"reportWindow"`
	Appendices     []string           `json:"appendices"`
	Name           string             `json:"name"`
	Description    string             `json:"description"`
	Version        int                `json:"version"`
	Categories     []string           `json:"categories"`
	Thresholds              map[string]float64 `json:"thresholds"`
	MonitorRuleIDs          []uint             `json:"monitorRuleIds"`
	AllowedExposedPorts     []int              `json:"allowedExposedPorts"`
	ExcludedAppLogRuleNames []string           `json:"excludedAppLogRuleNames"`
}

type HostInspectionTemplateRepo interface {
	EnsureInspectionTemplates(context.Context, []*HostInspectionTemplate) error
	ListInspectionTemplates(context.Context, uint) ([]*HostInspectionTemplate, error)
	GetInspectionTemplate(context.Context, uint) (*HostInspectionTemplate, error)
	CreateInspectionTemplate(context.Context, *HostInspectionTemplate) error
	UpdateInspectionTemplate(context.Context, *HostInspectionTemplate, int) error
	DeleteInspectionTemplate(context.Context, uint, uint) error
}

type HostInspectionCheckResult struct {
	CheckKey        string         `json:"checkKey"`
	ResourceKey     string         `json:"resourceKey"`
	Category        string         `json:"category"`
	Title           string         `json:"title"`
	Status          string         `json:"status"`
	Severity        string         `json:"severity"`
	CurrentValue    string         `json:"currentValue"`
	Threshold       string         `json:"threshold"`
	Source          string         `json:"source"`
	CollectedAt     *time.Time     `json:"collectedAt,omitempty"`
	Trustworthy     bool           `json:"trustworthy"`
	Reason          string         `json:"reason"`
	Evidence        map[string]any `json:"evidence"`
	MonitorRuleID   uint           `json:"monitorRuleId,omitempty"`
	MonitorObject   string         `json:"monitorObject,omitempty"`
	ObservationOnly bool           `json:"observationOnly,omitempty"`
}
type HostInspectionCoverage struct {
	Total         int     `json:"total"`
	Applicable    int     `json:"applicable"`
	Evaluated     int     `json:"evaluated"`
	Passed        int     `json:"passed"`
	Failed        int     `json:"failed"`
	Skipped       int     `json:"skipped"`
	NotApplicable int     `json:"notApplicable"`
	Percent       float64 `json:"percent"`
}

func DecodeHostInspectionChecks(report *HostInspectionReport) []HostInspectionCheckResult {
	results := []HostInspectionCheckResult{}
	if report != nil {
		_ = json.Unmarshal([]byte(report.CheckResultsJSON), &results)
		// Do not fill absent historical thresholds with today's defaults.
		var snapshot HostInspectionTemplateSnapshot
		if json.Unmarshal([]byte(report.TemplateSnapshotJSON), &snapshot) != nil {
			snapshot = HostInspectionTemplateSnapshot{}
		}
		for i := range results {
			completeInspectionCheck(&results[i], snapshot.Thresholds)
		}
	}
	return results
}
func DecodeHostInspectionCoverage(report *HostInspectionReport) *HostInspectionCoverage {
	if report == nil || report.CoverageJSON == "" {
		return nil
	}
	var coverage HostInspectionCoverage
	if json.Unmarshal([]byte(report.CoverageJSON), &coverage) != nil {
		return nil
	}
	// Keep list rows and exported/detail totals on the same inspection-sample
	// basis, including reports whose saved totals used period monitoring gaps.
	var monitoring HostInspectionMonitoringSummary
	if report.CheckResultsJSON != "" && json.Unmarshal([]byte(report.MonitoringSummaryJSON), &monitoring) == nil && monitoring.Version == 1 {
		monitoring.normalizeCoverage(report)
		coverage = inspectionPeriodCoverage(DecodeHostInspectionChecks(report), monitoring)
	}
	return &coverage
}
func DefaultHostInspectionTemplateSnapshot() HostInspectionTemplateSnapshot {
	return HostInspectionTemplateSnapshot{MonitorMode: "auto", ReportWindow: "24h", RuleVersion: hostInspectionRuleVersion, Name: "标准巡检", Version: 1, Categories: append([]string(nil), HostInspectionCategories...), Thresholds: DefaultHostInspectionThresholds()}
}
func DecodeHostInspectionTemplateSnapshot(raw string) (HostInspectionTemplateSnapshot, error) {
	snapshot := DefaultHostInspectionTemplateSnapshot()
	if strings.TrimSpace(raw) == "" {
		return snapshot, nil
	}
	snapshot.MonitorMode = "selected"
	if err := json.Unmarshal([]byte(raw), &snapshot); err != nil {
		return snapshot, fmt.Errorf("巡检模板快照无效: %w", err)
	}
	categories, err := normalizeInspectionTemplateCategories(snapshot.Categories, snapshot.MonitorMode == "auto" || snapshot.MonitorMode == "selected" || len(snapshot.MonitorRuleIDs) > 0 || len(snapshot.MonitorRules) > 0)
	if err != nil {
		return snapshot, err
	}
	snapshot.Categories = categories
	if err = validateInspectionThresholds(snapshot.Thresholds); err != nil {
		return snapshot, err
	}
	return snapshot, nil
}
func ApplyHostInspectionTemplateSnapshot(report *HostInspectionReport, snapshot HostInspectionTemplateSnapshot) {
	// Freeze one effective window for metrics, alert history and report sections.
	// An explicit task window overrides the template's default.
	snapshot.ReportWindow = inspectionTaskWindow(report.MetricWindow, snapshot.ReportWindow)
	report.MetricWindow = snapshot.ReportWindow
	// Category order is not meaningful; canonicalize it before hashing so the
	// same effective rules remain comparable regardless of the request order.
	snapshot.Categories = append([]string(nil), snapshot.Categories...)
	sort.Strings(snapshot.Categories)
	snapshot.MonitorRuleIDs = append([]uint(nil), snapshot.MonitorRuleIDs...)
	sort.Slice(snapshot.MonitorRuleIDs, func(i, j int) bool { return snapshot.MonitorRuleIDs[i] < snapshot.MonitorRuleIDs[j] })
	snapshot.MonitorRules = append([]HostInspectionMonitorRule(nil), snapshot.MonitorRules...)
	sort.Slice(snapshot.MonitorRules, func(i, j int) bool { return snapshot.MonitorRules[i].ID < snapshot.MonitorRules[j].ID })
	if ports, err := normalizeInspectionAllowedPorts(snapshot.AllowedExposedPorts); err == nil {
		if len(ports) == 0 {
			snapshot.AllowedExposedPorts = nil
		} else {
			snapshot.AllowedExposedPorts = ports
		}
	}
	if excluded, err := normalizeInspectionExcludedRuleNames(snapshot.ExcludedAppLogRuleNames); err == nil {
		if len(excluded) == 0 {
			snapshot.ExcludedAppLogRuleNames = nil
		} else {
			snapshot.ExcludedAppLogRuleNames = excluded
		}
	}
	raw, _ := json.Marshal(snapshot)
	hash := sha256.Sum256(raw)
	report.TemplateID = snapshot.ID
	report.TemplateVersion = snapshot.Version
	report.TemplateNameSnapshot = snapshot.Name
	report.TemplateSnapshotJSON = string(raw)
	report.TemplateSnapshotHash = hex.EncodeToString(hash[:])
}

func inspectionTaskWindow(requested, templateDefault string) string {
	if strings.TrimSpace(requested) == "" {
		requested = templateDefault
	}
	if strings.TrimSpace(requested) == "" {
		requested = DefaultHostInspectionTemplateSnapshot().ReportWindow
	}
	return normalizeInspectionWindow(requested, false)
}

func normalizeInspectionCategories(values []string, defaultAll bool) ([]string, error) {
	if len(values) == 0 {
		if defaultAll {
			return append([]string(nil), HostInspectionCategories...), nil
		}
		return nil, fmt.Errorf("巡检模板至少选择一个检查分类")
	}
	allowed := map[string]bool{}
	for _, c := range HostInspectionCategories {
		allowed[c] = true
	}
	seen := map[string]bool{}
	result := []string{}
	for _, v := range values {
		v = strings.TrimSpace(v)
		if !allowed[v] {
			return nil, fmt.Errorf("不支持的巡检分类: %s", v)
		}
		if !seen[v] {
			seen[v] = true
			result = append(result, v)
		}
	}
	sort.Strings(result)
	return result, nil
}
func validateInspectionThresholds(t HostInspectionThresholds) error {
	raw, _ := json.Marshal(t)
	values := map[string]float64{}
	_ = json.Unmarshal(raw, &values)
	for key, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 {
			return fmt.Errorf("阈值 %s 必须大于零", key)
		}
	}
	for _, p := range [][2]float64{{t.CPUWarning, t.CPUHigh}, {t.MemoryWarning, t.MemoryHigh}, {t.DiskWarning, t.DiskHigh}, {t.InodeWarning, t.InodeHigh}, {t.DiskBusyWarning, t.DiskBusyHigh}} {
		if p[0] >= p[1] || p[1] > 100 {
			return fmt.Errorf("百分比阈值必须满足 0 < warning < high <= 100")
		}
	}
	if t.ProcessCPUWarning > 100 || t.ProcessMemoryWarning > 100 || t.DiskAwaitWarningMS >= t.DiskAwaitHighMS || t.HostStaleHours > 8760 || t.InventoryStaleHours > 8760 || t.AgentHeartbeatStaleSeconds > 31536000 || t.AgentInventoryStaleSeconds > 31536000 {
		return fmt.Errorf("巡检阈值超出有效范围")
	}
	return nil
}
func builtinInspectionTemplates() []*HostInspectionTemplate {
	defaults := DefaultHostInspectionThresholds()
	thresholds, _ := json.Marshal(defaults)
	result := []*HostInspectionTemplate{}
	for _, item := range []struct {
		key, name  string
		categories []string
	}{{"default", "标准巡检", HostInspectionCategories}, {"capacity", "容量与性能", []string{"resource", "disk", "metric"}}, {"security", "安全与连通性", []string{"connectivity", "agent", "network", "alert"}}} {
		key := item.key
		categories, _ := normalizeInspectionCategories(item.categories, false)
		raw, _ := json.Marshal(categories)
		result = append(result, &HostInspectionTemplate{Name: item.name, BuiltinKey: &key, Version: 1, MonitorMode: "auto", ReportWindow: "24h", CategoriesJSON: string(raw), ThresholdsJSON: string(thresholds)})
	}
	return result
}
func inspectionTemplateVO(model *HostInspectionTemplate) *HostInspectionTemplateVO {
	vo := &HostInspectionTemplateVO{HostInspectionTemplateSnapshot: HostInspectionTemplateSnapshot{RuleVersion: hostInspectionRuleVersion, ID: model.ID, Name: model.Name, Version: model.Version, Thresholds: DefaultHostInspectionThresholds()}, Description: model.Description, CreatedBy: model.CreatedBy, UpdatedAt: model.UpdatedAt.Format(time.RFC3339)}
	_ = json.Unmarshal([]byte(model.CategoriesJSON), &vo.Categories)
	_ = json.Unmarshal([]byte(model.ThresholdsJSON), &vo.Thresholds)
	vo.MonitorMode, vo.ReportWindow = model.MonitorMode, model.ReportWindow
	if vo.MonitorMode == "" {
		vo.MonitorMode = "selected"
		if model.BuiltinKey != nil {
			vo.MonitorMode = "auto"
		}
	}
	if vo.ReportWindow == "" {
		vo.ReportWindow = "24h"
	}
	vo.Appendices = []string{}
	_ = json.Unmarshal([]byte(model.AppendicesJSON), &vo.Appendices)
	vo.MonitorRuleIDs = []uint{}
	_ = json.Unmarshal([]byte(model.MonitorRuleIDsJSON), &vo.MonitorRuleIDs)
	vo.AllowedExposedPorts = []int{}
	_ = json.Unmarshal([]byte(model.AllowedExposedPortsJSON), &vo.AllowedExposedPorts)
	vo.ExcludedAppLogRuleNames = []string{}
	_ = json.Unmarshal([]byte(model.ExcludedAppLogRuleNamesJSON), &vo.ExcludedAppLogRuleNames)
	if model.BuiltinKey != nil {
		vo.Builtin = true
		vo.BuiltinKey = *model.BuiltinKey
	}
	return vo
}
func (uc *HostInspectionUseCase) inspectionTemplateRepo() (HostInspectionTemplateRepo, error) {
	repo, ok := uc.repo.(HostInspectionTemplateRepo)
	if !ok {
		return nil, fmt.Errorf("巡检模板存储未配置")
	}
	return repo, nil
}
func (uc *HostInspectionUseCase) ListInspectionTemplates(ctx context.Context, operatorID uint) ([]*HostInspectionTemplateVO, error) {
	repo, err := uc.inspectionTemplateRepo()
	if err != nil {
		return nil, err
	}
	if err = repo.EnsureInspectionTemplates(ctx, builtinInspectionTemplates()); err != nil {
		return nil, err
	}
	models, err := repo.ListInspectionTemplates(ctx, operatorID)
	if err != nil {
		return nil, err
	}
	result := make([]*HostInspectionTemplateVO, 0, len(models))
	for _, m := range models {
		result = append(result, inspectionTemplateVO(m))
	}
	return result, nil
}
func (uc *HostInspectionUseCase) GetInspectionTemplate(ctx context.Context, id, operatorID uint) (*HostInspectionTemplateVO, error) {
	repo, err := uc.inspectionTemplateRepo()
	if err != nil {
		return nil, err
	}
	model, err := repo.GetInspectionTemplate(ctx, id)
	if err != nil {
		return nil, err
	}
	if model.BuiltinKey == nil && model.CreatedBy != operatorID {
		return nil, ErrInspectionTemplateForbidden
	}
	return inspectionTemplateVO(model), nil
}
func (uc *HostInspectionUseCase) SaveInspectionTemplate(ctx context.Context, id uint, req HostInspectionTemplateRequest, operatorID uint) (*HostInspectionTemplateVO, error) {
	repo, err := uc.inspectionTemplateRepo()
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > 120 || len([]rune(req.Description)) > 500 {
		return nil, fmt.Errorf("模板名称不能为空且最多120字，描述最多500字")
	}
	if req.MonitorMode == "" {
		req.MonitorMode = "selected"
	}
	if req.MonitorMode != "auto" && req.MonitorMode != "selected" {
		return nil, fmt.Errorf("监控规则选择方式无效")
	}
	if req.ReportWindow == "" {
		req.ReportWindow = "24h"
	}
	switch req.ReportWindow {
	case "1h", "24h", "7d", "15d", "30d":
	default:
		return nil, fmt.Errorf("统计周期无效")
	}
	allowedAppendices := map[string]bool{"disk": true, "network": true, "process": true, "agent": true, "monitoring": true}
	for _, key := range req.Appendices {
		if !allowedAppendices[key] {
			return nil, fmt.Errorf("附录类型无效")
		}
	}
	if req.MonitorMode == "auto" {
		req.MonitorRuleIDs = nil
	}
	monitorIDs, err := normalizeInspectionMonitorIDs(req.MonitorRuleIDs)
	if err != nil {
		return nil, err
	}
	if len(monitorIDs) > 0 {
		if _, err = uc.resolveInspectionMonitorRules(ctx, monitorIDs); err != nil {
			return nil, err
		}
	}
	categories, err := normalizeInspectionTemplateCategories(req.Categories, req.MonitorMode == "auto" || len(monitorIDs) > 0)
	if err != nil {
		return nil, err
	}
	thresholds := DefaultHostInspectionThresholds()
	raw, _ := json.Marshal(thresholds)
	known := map[string]float64{}
	_ = json.Unmarshal(raw, &known)
	for k, v := range req.Thresholds {
		if _, ok := known[k]; !ok {
			return nil, fmt.Errorf("不支持的阈值: %s", k)
		}
		known[k] = v
	}
	raw, err = json.Marshal(known)
	if err != nil {
		return nil, fmt.Errorf("阈值无效")
	}
	_ = json.Unmarshal(raw, &thresholds)
	if err = validateInspectionThresholds(thresholds); err != nil {
		return nil, err
	}
	allowedPorts, err := normalizeInspectionAllowedPorts(req.AllowedExposedPorts)
	if err != nil {
		return nil, err
	}
	excludedAppLogRules, err := normalizeInspectionExcludedRuleNames(req.ExcludedAppLogRuleNames)
	if err != nil {
		return nil, err
	}
	model := &HostInspectionTemplate{Name: name, Description: strings.TrimSpace(req.Description), CreatedBy: operatorID, Version: 1}
	model.MonitorMode, model.ReportWindow, model.AppendicesJSON = req.MonitorMode, req.ReportWindow, encodeInspectionJSON(req.Appendices)
	model.CategoriesJSON = encodeInspectionJSON(categories)
	model.ThresholdsJSON = string(raw)
	model.MonitorRuleIDsJSON = encodeInspectionJSON(monitorIDs)
	model.AllowedExposedPortsJSON = encodeInspectionJSON(allowedPorts)
	model.ExcludedAppLogRuleNamesJSON = encodeInspectionJSON(excludedAppLogRules)
	if id > 0 {
		existing, e := repo.GetInspectionTemplate(ctx, id)
		if e != nil {
			return nil, e
		}
		if existing.BuiltinKey != nil || existing.CreatedBy != operatorID {
			return nil, ErrInspectionTemplateForbidden
		}
		if req.Version <= 0 {
			return nil, fmt.Errorf("更新模板必须提供版本号")
		}
		model.Model = existing.Model
		model.Version = req.Version + 1
		err = repo.UpdateInspectionTemplate(ctx, model, req.Version)
	} else {
		err = repo.CreateInspectionTemplate(ctx, model)
	}
	if err != nil {
		return nil, err
	}
	return inspectionTemplateVO(model), nil
}
func (uc *HostInspectionUseCase) DeleteInspectionTemplate(ctx context.Context, id, operatorID uint) error {
	repo, err := uc.inspectionTemplateRepo()
	if err != nil {
		return err
	}
	return repo.DeleteInspectionTemplate(ctx, id, operatorID)
}
func (uc *HostInspectionUseCase) loadInspectionTemplateSnapshot(ctx context.Context, id, operatorID uint) (HostInspectionTemplateSnapshot, error) {
	snapshot := DefaultHostInspectionTemplateSnapshot()
	if _, ok := uc.repo.(HostInspectionTemplateRepo); ok {
		if id == 0 {
			list, err := uc.ListInspectionTemplates(ctx, operatorID)
			if err != nil {
				return snapshot, err
			}
			for _, v := range list {
				if v.BuiltinKey == "default" {
					snapshot = v.HostInspectionTemplateSnapshot
					break
				}
			}
		} else {
			vo, err := uc.GetInspectionTemplate(ctx, id, operatorID)
			if err != nil {
				return snapshot, err
			}
			snapshot = vo.HostInspectionTemplateSnapshot
		}
	} else if id != 0 {
		return snapshot, fmt.Errorf("巡检模板存储未配置")
	}
	return snapshot, nil
}

func (uc *HostInspectionUseCase) resolveInspectionTemplate(ctx context.Context, id, operatorID uint, categories []string) (HostInspectionTemplateSnapshot, error) {
	snapshot, err := uc.loadInspectionTemplateSnapshot(ctx, id, operatorID)
	if err != nil {
		return snapshot, err
	}
	if len(categories) > 0 {
		normalized, err := normalizeInspectionCategories(categories, false)
		if err != nil {
			return snapshot, err
		}
		snapshot.Categories = normalized
	}
	if snapshot.MonitorMode == "auto" {
		if uc.monitorProvider == nil {
			return snapshot, fmt.Errorf("主机监控服务不可用")
		}
		rules, err := uc.monitorProvider.ListInspectionRules(ctx)
		if err != nil {
			return snapshot, err
		}
		snapshot.MonitorRules = nil
		snapshot.MonitorRuleIDs = nil
		for _, rule := range rules {
			if rule.Enabled {
				snapshot.MonitorRules = append(snapshot.MonitorRules, rule)
				snapshot.MonitorRuleIDs = append(snapshot.MonitorRuleIDs, rule.ID)
			}
		}
	} else if len(snapshot.MonitorRuleIDs) > 0 {
		var err error
		snapshot.MonitorRules, err = uc.resolveInspectionMonitorRules(ctx, snapshot.MonitorRuleIDs)
		if err != nil {
			return snapshot, err
		}
	}
	return snapshot, nil
}

func normalizeInspectionTemplateCategories(categories []string, hasMonitorRules bool) ([]string, error) {
	if len(categories) == 0 && hasMonitorRules {
		return []string{}, nil
	}
	return normalizeInspectionCategories(categories, false)
}

func normalizeInspectionAllowedPorts(values []int) ([]int, error) {
	if len(values) == 0 {
		return []int{}, nil
	}
	seen := make(map[int]struct{}, len(values))
	result := make([]int, 0, len(values))
	for _, port := range values {
		if port < 1 || port > 65535 {
			return nil, fmt.Errorf("放行端口 %d 无效，范围应为 1-65535", port)
		}
		if _, ok := seen[port]; ok {
			continue
		}
		seen[port] = struct{}{}
		result = append(result, port)
	}
	sort.Ints(result)
	return result, nil
}

func normalizeInspectionExcludedRuleNames(values []string) ([]string, error) {
	if len(values) == 0 {
		return []string{}, nil
	}
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, raw := range values {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if len([]rune(name)) > 120 {
			return nil, fmt.Errorf("排除的应用日志规则名称最多 120 字")
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		result = append(result, name)
	}
	if len(result) > 100 {
		return nil, fmt.Errorf("排除的应用日志规则名称最多 100 项")
	}
	sort.Strings(result)
	return result, nil
}

func inspectionAllowedExposedPortSet(ports []int) map[int]bool {
	if len(ports) == 0 {
		return nil
	}
	set := make(map[int]bool, len(ports))
	for _, port := range ports {
		if port >= 1 && port <= 65535 {
			set[port] = true
		}
	}
	return set
}

func inspectionExcludedRuleNameSet(names []string) map[string]bool {
	if len(names) == 0 {
		return nil
	}
	set := make(map[string]bool, len(names))
	for _, name := range names {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			set[trimmed] = true
		}
	}
	return set
}
