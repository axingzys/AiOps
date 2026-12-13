package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"path"
	"regexp"
	"strings"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/pkg/agentlogs"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const applicationLogNestedDiscoveryMinPatch = 23

func ApplicationLogBulkCapable(version string) bool {
	return applicationLogAgentAtLeast(version, 16)
}

func applicationLogAgentAtLeast(version string, minPatch int) bool {
	var major, minor, patch int
	if n, _ := fmt.Sscanf(strings.TrimSpace(version), "opshub-agent/%d.%d.%d", &major, &minor, &patch); n != 3 {
		return false
	}
	return major > 0 || minor > 2 || (minor == 2 && patch >= minPatch)
}

type ApplicationLogDiscoveryView struct {
	model.ApplicationLogDiscovery
	Result agentlogs.DiscoveryResult `json:"result"`
}

var applicationLogDiscoveryID = regexp.MustCompile(`^([0-9a-f]{32}|[0-9]{39})$`)

func newApplicationLogDiscoveryID(viaSiteGateway bool) (string, error) {
	var key [16]byte
	if _, err := rand.Read(key[:]); err != nil {
		return "", err
	}
	if viaSiteGateway {
		// Deployed gateways relay discovery results only for decimal IDs.
		return fmt.Sprintf("%039d", new(big.Int).SetBytes(key[:])), nil
	}
	return hex.EncodeToString(key[:]), nil
}

func (s *ApplicationLogService) StartDiscovery(ctx context.Context, hostID, owner uint, request agentlogs.DiscoveryRequest) (model.ApplicationLogDiscovery, error) {
	var job model.ApplicationLogDiscovery
	request, err := agentlogs.NormalizeDiscovery(request)
	if err != nil {
		return job, err
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var host assetbiz.Host
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&host, hostID).Error; err != nil {
			return err
		}
		if !ApplicationLogBulkCapable(host.AgentVersion) {
			return errors.New("请先将该主机 Agent 升级至 0.2.16 或更高版本")
		}
		if strings.Contains(request.LogSubdir, "/") && !applicationLogAgentAtLeast(host.AgentVersion, applicationLogNestedDiscoveryMinPatch) {
			return fmt.Errorf("多级日志子目录需要 Agent 0.2.%d 或更高版本", applicationLogNestedDiscoveryMinPatch)
		}
		var count int64
		if err := tx.Model(&job).Where("host_id = ? AND status = ? AND expires_at > ?", hostID, "pending", applicationLogNow()).Count(&count).Error; err != nil {
			return err
		}
		if count >= 2 {
			return errors.New("此主机已有扫描任务，请等待完成")
		}
		id, err := newApplicationLogDiscoveryID(host.AgentSiteGatewayID != 0)
		if err != nil {
			return err
		}
		body, _ := json.Marshal(request)
		job = model.ApplicationLogDiscovery{ID: id, HostID: hostID, OwnerID: owner, RequestJSON: string(body), Status: "pending", ExpiresAt: applicationLogNow().Add(10 * time.Minute)}
		return tx.Create(&job).Error
	})
	return job, err
}
func (s *ApplicationLogService) Discovery(ctx context.Context, id string) (ApplicationLogDiscoveryView, error) {
	out := ApplicationLogDiscoveryView{Result: agentlogs.DiscoveryResult{Candidates: []agentlogs.DiscoveredSource{}}}
	if !applicationLogDiscoveryID.MatchString(id) {
		return out, errors.New("扫描任务编号无效")
	}
	if err := s.db.WithContext(ctx).First(&out.ApplicationLogDiscovery, "id = ?", id).Error; err != nil {
		return out, err
	}
	if applicationLogNow().After(out.ExpiresAt) {
		out.Status = "expired"
		return out, nil
	}
	if out.ResultJSON != "" {
		if err := json.Unmarshal([]byte(out.ResultJSON), &out.Result); err != nil {
			return out, errors.New("扫描结果不可用，请重新扫描")
		}
	}
	var existing []model.ApplicationLogSource
	if err := s.db.WithContext(ctx).Where("host_id = ? AND deleted_at IS NULL", out.HostID).Find(&existing).Error; err != nil {
		return out, err
	}
	byApp := map[string]uint{}
	for _, row := range existing {
		byApp[row.Application] = row.ID
	}
	for i := range out.Result.Candidates {
		out.Result.Candidates[i].ExistingID = byApp[out.Result.Candidates[i].Application]
	}
	return out, nil
}
func (s *ApplicationLogService) ValidateDiscoveredSourceFiles(ctx context.Context, discoveryID string, owner uint, admin bool, source model.ApplicationLogSource) error {
	view, err := s.Discovery(ctx, discoveryID)
	if err != nil {
		return err
	}
	if view.HostID != source.HostID || (!admin && view.OwnerID != owner) || view.Status != "completed" {
		return errors.New("请重新扫描当前主机的日志目录")
	}
	directory := strings.TrimRight(strings.TrimSpace(source.Directory), "/")
	for _, row := range view.Result.Candidates {
		if row.Directory != directory || row.Error != "" {
			continue
		}
		available := make(map[string]bool, len(row.Files))
		for _, file := range row.Files {
			available[file.Name] = true
		}
		for _, name := range source.Files {
			if !available[name] {
				return fmt.Errorf("日志文件 %s 未在当前目录中扫描到", name)
			}
		}
		return nil
	}
	return errors.New("请重新扫描当前日志目录")
}

func (s *ApplicationLogService) AgentDiscoveryTasks(ctx context.Context, hostID uint) ([]agentlogs.DiscoveryTask, error) {
	var rows []model.ApplicationLogDiscovery
	err := s.db.WithContext(ctx).Where("host_id = ? AND status = ? AND expires_at > ?", hostID, "pending", applicationLogNow()).Order("created_at").Limit(2).Find(&rows).Error
	out := []agentlogs.DiscoveryTask{}
	for _, row := range rows {
		var r agentlogs.DiscoveryRequest
		if json.Unmarshal([]byte(row.RequestJSON), &r) == nil {
			out = append(out, agentlogs.DiscoveryTask{ID: row.ID, Request: r})
		}
	}
	return out, err
}
func (s *ApplicationLogService) CompleteDiscovery(ctx context.Context, hostID uint, id string, result agentlogs.DiscoveryResult) error {
	if !applicationLogDiscoveryID.MatchString(id) {
		return errors.New("扫描任务编号无效")
	}
	var job model.ApplicationLogDiscovery
	if err := s.db.WithContext(ctx).First(&job, "id = ? AND host_id = ? AND status = ? AND expires_at > ?", id, hostID, "pending", applicationLogNow()).Error; err != nil {
		return err
	}
	var request agentlogs.DiscoveryRequest
	if json.Unmarshal([]byte(job.RequestJSON), &request) != nil {
		return errors.New("扫描任务无效")
	}
	if len(result.Candidates) > 1000 || len(result.Error) > 300 {
		return errors.New("扫描结果超出范围")
	}
	seen := map[string]bool{}
	for i, row := range result.Candidates {
		matched, _ := path.Match(request.ServicePattern, row.Application)
		if !matched || !appLogName.MatchString(row.Application) || seen[row.Application] || row.Directory != path.Join(request.Root, row.Application, request.LogSubdir) || len(row.Files) > 2000 || len(row.Error) > 300 {
			return errors.New("扫描目录结果无效")
		}
		seen[row.Application] = true
		if row.Profile != "java" && row.Profile != "nginx" && row.Profile != "generic" && row.Profile != "empty" {
			return errors.New("扫描类型无效")
		}
		fileNames := map[string]bool{}
		for _, f := range row.Files {
			if !appLogFile.MatchString(f.Name) || fileNames[f.Name] || f.Size < 0 {
				return errors.New("扫描文件结果无效")
			}
			fileNames[f.Name] = true
		}
		result.Candidates[i].ExistingID = 0
	}
	body, _ := json.Marshal(result)
	if len(body) > 1<<20 {
		return errors.New("扫描结果过大，请缩小目录范围")
	}
	status := "completed"
	if result.Error != "" {
		status = "failed"
	}
	return s.db.WithContext(ctx).Model(&job).Where("status = ?", "pending").Updates(map[string]any{"status": status, "result_json": string(body)}).Error
}

type ApplicationLogBulkSelection struct {
	Application string   `json:"application"`
	Files       []string `json:"files"`
}
type ApplicationLogBulkRequest struct {
	DiscoveryID string                        `json:"discoveryId"`
	Selections  []ApplicationLogBulkSelection `json:"selections"`
	TemplateIDs map[string]uint               `json:"templateIds"`
	ChannelIDs  []uint                        `json:"channelIds"`
	Enabled     bool                          `json:"enabled"`
}
type ApplicationLogBulkResult struct {
	Application string `json:"application"`
	SourceID    uint   `json:"sourceId,omitempty"`
	Status      string `json:"status"`
	Message     string `json:"message"`
}

func (s *ApplicationLogService) BulkCreate(ctx context.Context, owner uint, request ApplicationLogBulkRequest, templates map[uint]model.ApplicationLogTemplate) ([]ApplicationLogBulkResult, error) {
	view, err := s.Discovery(ctx, request.DiscoveryID)
	if err != nil {
		return nil, err
	}
	if view.Status != "completed" {
		return nil, errors.New("请重新扫描并等待结果")
	}
	if len(request.Selections) == 0 || len(request.Selections) > agentlogs.MaxSources {
		return nil, errors.New("请选择 1 至 128 个应用")
	}
	candidates := map[string]agentlogs.DiscoveredSource{}
	for _, c := range view.Result.Candidates {
		candidates[c.Application] = c
	}
	out := []ApplicationLogBulkResult{}
	seen := map[string]bool{}
	for _, selection := range request.Selections {
		result := ApplicationLogBulkResult{Application: selection.Application, Status: "failed"}
		candidate, ok := candidates[selection.Application]
		if !ok || candidate.Error != "" || candidate.Profile == "empty" || seen[selection.Application] {
			result.Message = "请从扫描结果选择可接入的应用"
			out = append(out, result)
			continue
		}
		seen[selection.Application] = true
		allowed := map[string]bool{}
		for _, f := range candidate.Files {
			allowed[f.Name] = true
		}
		valid := len(selection.Files) > 0 && len(selection.Files) <= 8
		fileSeen := map[string]bool{}
		for _, name := range selection.Files {
			if !allowed[name] || fileSeen[name] {
				valid = false
			}
			fileSeen[name] = true
		}
		if !valid {
			result.Message = "请选择扫描结果中的 1 至 8 个日志文件"
			out = append(out, result)
			continue
		}
		templateID := request.TemplateIDs[candidate.Profile]
		t := templates[templateID]
		if templateID != 0 && (t.ID == 0 || t.Profile != candidate.Profile) {
			result.Message = "规则模板与日志类型不匹配"
			out = append(out, result)
			continue
		}
		err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var host assetbiz.Host
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&host, view.HostID).Error; err != nil {
				return err
			}
			if !ApplicationLogBulkCapable(host.AgentVersion) {
				return errors.New("Agent 版本不支持批量接入")
			}
			var existing model.ApplicationLogSource
			err := tx.Where("host_id = ? AND application = ? AND deleted_at IS NULL", view.HostID, selection.Application).First(&existing).Error
			if err == nil {
				result.SourceID = existing.ID
				result.Status = "skipped"
				result.Message = "已接入，保留现有配置"
				return nil
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			format := ""
			if candidate.Profile != "java" {
				format = "line"
			}
			txsvc := NewApplicationLogService(tx)
			source, err := txsvc.SaveSource(ctx, 0, owner, model.ApplicationLogSource{HostID: view.HostID, Name: selection.Application, Application: selection.Application, Directory: candidate.Directory, Files: selection.Files, CollectorMode: "agent", Format: format, Enabled: request.Enabled})
			if err != nil {
				return err
			}
			if templateID != 0 {
				if err := txsvc.ApplyTemplate(ctx, source.ID, t, request.ChannelIDs); err != nil {
					return err
				}
			}
			result.SourceID = source.ID
			result.Status = "created"
			result.Message = "已创建"
			return nil
		})
		if err != nil {
			result.Status = "failed"
			result.SourceID = 0
			result.Message = applicationLogError(err)
		}
		out = append(out, result)
	}
	return out, nil
}

func (s *ApplicationLogService) EnsureTemplates(ctx context.Context) error {
	rule := func(name, level, pattern string, regex bool, threshold int64, manual bool) model.ApplicationLogRule {
		return model.ApplicationLogRule{Name: name, Level: level, Pattern: pattern, Regex: regex, WindowSeconds: 300, Threshold: threshold, TriggerCount: 1, RecoverThreshold: 0, RecoverCount: 2, Severity: "warning", RepeatSeconds: 600, ManualRecovery: manual, Enabled: true}
	}
	java := []model.ApplicationLogTemplateRule{{Key: "error", Rule: rule("错误日志持续增多", "ERROR", "", false, 20, false)}, {Key: "timeout", Rule: rule("请求超时频繁", "", "SocketTimeoutException|Read timed out|ConnectTimeoutException", true, 10, false)}, {Key: "connection", Rule: rule("下游连接失败", "", "ConnectException|Connection refused", true, 5, false)}, {Key: "oom", Rule: rule("JVM 内存溢出", "", "OutOfMemoryError", false, 1, true)}}
	java[3].Rule.Severity = "critical"
	nginx := []model.ApplicationLogTemplateRule{{Key: "error", Rule: rule("Nginx 错误增多", "ERROR", "", false, 20, false)}, {Key: "upstream", Rule: rule("上游连接异常", "", "upstream timed out|connect\\(\\) failed|no live upstreams", true, 5, false)}}
	for _, t := range []model.ApplicationLogTemplate{{Name: "Java 微服务", Profile: "java", Rules: java, Revision: 1}, {Name: "Nginx 服务", Profile: "nginx", Rules: nginx, Revision: 1}} {
		if err := s.db.WithContext(ctx).Where("owner_id = ? AND name = ?", 0, t.Name).FirstOrCreate(&t).Error; err != nil {
			return err
		}
	}
	return nil
}
func (s *ApplicationLogService) SaveTemplate(ctx context.Context, owner uint, in model.ApplicationLogTemplate, admin bool) (model.ApplicationLogTemplate, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 120 || (in.Profile != "java" && in.Profile != "nginx" && in.Profile != "generic") || len(in.Rules) == 0 || len(in.Rules) > 12 {
		return in, errors.New("请填写模板名称、类型和 1 至 12 条规则")
	}
	seen := map[string]bool{}
	for i := range in.Rules {
		r := &in.Rules[i]
		if !appLogName.MatchString(r.Key) || len(r.Key) > 80 || seen[r.Key] {
			return in, errors.New("模板规则标识无效或重复")
		}
		seen[r.Key] = true
		if err := ValidateApplicationLogRule(&r.Rule); err != nil {
			return in, err
		}
		// Bindings and runtime state never come from template input.
		r.Rule = model.ApplicationLogRule{Name: r.Rule.Name, Level: r.Rule.Level, Pattern: r.Rule.Pattern, Regex: r.Rule.Regex, Exclude: r.Rule.Exclude, WindowSeconds: r.Rule.WindowSeconds, Threshold: r.Rule.Threshold, TriggerCount: r.Rule.TriggerCount, RecoverThreshold: r.Rule.RecoverThreshold, RecoverCount: r.Rule.RecoverCount, Severity: r.Rule.Severity, RepeatSeconds: r.Rule.RepeatSeconds, ManualRecovery: r.Rule.ManualRecovery, Enabled: r.Rule.Enabled, ChannelIDs: []uint{}}
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if in.ID != 0 {
			var old model.ApplicationLogTemplate
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&old, in.ID).Error; err != nil {
				return err
			}
			if old.OwnerID == 0 || (!admin && old.OwnerID != owner) {
				return errors.New("内置模板请另存为自定义模板")
			}
			if old.Revision != in.Revision {
				return errors.New("模板已被修改，请刷新后重试")
			}
			if old.Profile != in.Profile {
				return errors.New("模板类型不可更改")
			}
			in.OwnerID = old.OwnerID
			in.CreatedAt = old.CreatedAt
			in.Revision = old.Revision + 1
		} else {
			in.OwnerID = owner
			in.Revision = 1
		}
		return tx.Save(&in).Error
	})
	return in, err
}

// ApplyTemplate is explicit: a template edit alone never changes live rules.
// Manual rules have no template binding and are untouched, including their events.
func (s *ApplicationLogService) ApplyTemplate(ctx context.Context, sourceID uint, t model.ApplicationLogTemplate, channels []uint) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var src model.ApplicationLogSource
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("deleted_at IS NULL").First(&src, sourceID).Error; err != nil {
			return err
		}
		if (t.Profile == "java" && src.Format == "line") || (t.Profile != "java" && src.Format != "line") {
			return errors.New("模板与日志格式不匹配")
		}
		var rules []model.ApplicationLogRule
		if err := tx.Where("source_id = ? AND template_id = ? AND deleted_at IS NULL", sourceID, t.ID).Find(&rules).Error; err != nil {
			return err
		}
		byKey := map[string]model.ApplicationLogRule{}
		for _, r := range rules {
			byKey[r.TemplateKey] = r
		}
		txsvc := NewApplicationLogService(tx)
		wanted := map[string]bool{}
		for _, item := range t.Rules {
			wanted[item.Key] = true
			r := item.Rule
			binding := model.ApplicationLogRule{TemplateID: t.ID, TemplateKey: item.Key, TemplateRevision: t.Revision}
			if old, ok := byKey[item.Key]; ok {
				if old.TemplateRevision == t.Revision {
					continue
				}
				r.ID = old.ID
				r.Revision = old.Revision
				r.ChannelIDs = old.ChannelIDs
			} else {
				r.ID = 0
				r.ChannelIDs = channels
			}
			if _, err := txsvc.saveRule(ctx, sourceID, r.ID, r, &binding); err != nil {
				return err
			}
		}
		for _, r := range rules {
			if !wanted[r.TemplateKey] {
				if err := txsvc.DeleteRule(ctx, sourceID, r.ID); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
