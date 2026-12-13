package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	assetdata "github.com/ydcloud-dy/opshub/internal/data/asset"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrAvailabilityBusy = errors.New("监控正在执行，请稍后刷新")

type AvailabilityActor struct {
	UserID uint
	Admin  bool
}
type AvailabilityRequest struct {
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}
type AvailabilityInput struct {
	Options             availabilityprobe.Options  `json:"options"`
	ProbeNodeID         uint                       `json:"probeNodeId"`
	Dependencies        []uint                     `json:"dependencies"`
	MaintenanceSchedule model.AvailabilitySchedule `json:"maintenanceSchedule"`
	Name                string                     `json:"name"`
	Type                string                     `json:"type"`
	Target              string                     `json:"target"`
	GroupID             uint                       `json:"groupId"`
	HostID              uint                       `json:"hostId"`
	Tags                string                     `json:"tags"`
	Enabled             bool                       `json:"enabled"`
	Interval            int                        `json:"interval"`
	Timeout             int                        `json:"timeout"`
	FailureThreshold    int                        `json:"failureThreshold"`
	RecoveryThreshold   int                        `json:"recoveryThreshold"`
	RepeatInterval      int                        `json:"repeatInterval"`
	Notify              bool                       `json:"notify"`
	NotifyRecovery      bool                       `json:"notifyRecovery"`
	ChannelIDs          []uint                     `json:"channelIds"`
	Method              string                     `json:"method"`
	AcceptedCodes       string                     `json:"acceptedCodes"`
	VerifyTLS           bool                       `json:"verifyTLS"`
	SSLWarningDays      int                        `json:"sslWarningDays"`
	ResponseThreshold   int                        `json:"responseThreshold"`
	CredentialID        uint                       `json:"credentialId"`
	Request             *AvailabilityRequest       `json:"request,omitempty"`
	MaintenanceStart    *time.Time                 `json:"maintenanceStart"`
	MaintenanceEnd      *time.Time                 `json:"maintenanceEnd"`
	Revision            uint                       `json:"revision"`
}
type AvailabilityService struct{ db *gorm.DB }

func NewAvailabilityService(db *gorm.DB) *AvailabilityService { return &AvailabilityService{db: db} }
func availabilityToken() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic("无法生成监控任务随机标识")
	}
	return hex.EncodeToString(b)
}
func availabilityNow() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
func availabilityScope(db *gorm.DB, actor AvailabilityActor) *gorm.DB {
	if actor.Admin {
		return db
	}
	return db.Where("owner_id IN ?", []uint{0, actor.UserID})
}
func availabilityOwned(db *gorm.DB, actor AvailabilityActor) *gorm.DB {
	if actor.Admin {
		return db
	}
	return db.Where("owner_id = ?", actor.UserID)
}
func (s *AvailabilityService) Get(ctx context.Context, actor AvailabilityActor, id uint) (*model.AvailabilityMonitor, error) {
	var m model.AvailabilityMonitor
	err := availabilityScope(s.db.WithContext(ctx), actor).First(&m, id).Error
	return &m, err
}
func availabilityInMaintenance(m *model.AvailabilityMonitor, at time.Time) bool {
	return availabilityMaintenanceEnd(m, at) != nil
}
func availabilityFreshness(m *model.AvailabilityMonitor) time.Duration {
	return time.Duration(m.Interval+min(30, max(5, m.Interval/2))) * time.Second
}
func AvailabilityDisplayStatus(m *model.AvailabilityMonitor, at time.Time) string {
	if !m.Enabled {
		return "paused"
	}
	if availabilityInMaintenance(m, at) {
		return "maintenance"
	}
	if m.LastCheck == nil {
		return "unknown"
	}
	if at.Sub(*m.LastCheck) > availabilityFreshness(m) {
		return "unknown"
	}
	return m.Status
}
func (s *AvailabilityService) Validate(ctx context.Context, actor AvailabilityActor, in *AvailabilityInput) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Target = strings.TrimSpace(in.Target)
	in.Type = strings.ToLower(strings.TrimSpace(in.Type))
	if in.Type == "manual" || in.Type == "group" {
		in.Target = in.Name
	}
	if in.Type == "group" && in.Enabled && len(in.Options.MemberIDs) == 0 {
		return errors.New("请为聚合服务选择成员监控")
	}
	if in.Type == "manual" {
		in.FailureThreshold = 1
		in.RecoveryThreshold = 1
	}
	if in.Name == "" || len(in.Name) > 200 || len(in.Target) > 2048 || len(in.Tags) > 500 {
		return errors.New("名称、目标或标签长度不合法")
	}
	if in.Interval == 0 {
		in.Interval = 60
	}
	if in.Timeout == 0 {
		in.Timeout = 10
	}
	if in.FailureThreshold == 0 {
		in.FailureThreshold = 3
	}
	if in.RecoveryThreshold == 0 {
		in.RecoveryThreshold = 2
	}
	if in.Interval < 10 || in.Interval > 86400 || in.Timeout < 1 || in.Timeout > 120 || in.Timeout > in.Interval {
		return errors.New("检测间隔为 10～86400 秒，超时为 1～120 秒且不能大于间隔")
	}
	if in.FailureThreshold < 1 || in.FailureThreshold > 100 || in.RecoveryThreshold < 1 || in.RecoveryThreshold > 100 || in.RepeatInterval < 0 || in.RepeatInterval > 604800 {
		return errors.New("触发、恢复次数或重复通知间隔不合法")
	}
	if in.ResponseThreshold < 0 || in.ResponseThreshold > 120000 || in.SSLWarningDays < 0 || in.SSLWarningDays > 365 {
		return errors.New("响应时间或证书提醒阈值不合法")
	}
	c := availabilityprobe.Config{Type: in.Type, Target: in.Target, Timeout: in.Timeout, Method: in.Method, AcceptedCodes: in.AcceptedCodes, VerifyTLS: in.VerifyTLS, Options: in.Options}
	if err := availabilityprobe.Validate(&c); err != nil {
		return err
	}
	in.Method, in.AcceptedCodes, in.Options = c.Method, c.AcceptedCodes, c.Options
	if !availabilityprobe.HasRequest(in.Type) && in.Request != nil {
		return errors.New("此检测类型不支持请求头与请求体")
	}
	if err := validateAvailabilitySchedule(in.MaintenanceSchedule); err != nil {
		return err
	}
	if len(in.Dependencies) > 20 {
		return errors.New("最多选择 20 项上游依赖")
	}
	if availabilityprobe.Passive(in.Type) && in.ProbeNodeID != 0 {
		return errors.New("此类型不需要探测节点")
	}
	if in.Enabled && availabilityprobe.AgentOnly(in.Type) && in.ProbeNodeID == 0 {
		return errors.New("请选择执行此检查的主机 Agent")
	}
	if in.ProbeNodeID != 0 {
		var node model.AvailabilityProbeNode
		if availabilityScope(s.db.WithContext(ctx), actor).Where("enabled = ?", true).First(&node, in.ProbeNodeID).Error != nil {
			return errors.New("探测节点不存在、已停用或无权使用")
		}
		if availabilityprobe.AgentOnly(in.Type) {
			if in.Type == "pm2" {
				var h assetbiz.Host
				if s.db.WithContext(ctx).Select("id,os_type").First(&h, node.HostID).Error != nil || h.OSType != "linux" {
					return errors.New("PM2 检测请选择 Linux Agent")
				}
			}
			if in.HostID == 0 {
				in.HostID = node.HostID
			}
			if in.HostID != node.HostID {
				return errors.New("关联主机必须与执行节点一致")
			}
		}
	}
	if (in.MaintenanceStart == nil) != (in.MaintenanceEnd == nil) {
		return errors.New("请同时填写维护开始和结束时间")
	}
	if in.MaintenanceEnd != nil && (!in.MaintenanceEnd.After(*in.MaintenanceStart) || in.MaintenanceEnd.Sub(*in.MaintenanceStart) > 366*24*time.Hour) {
		return errors.New("维护时间范围不合法")
	}
	if in.GroupID != 0 {
		var g model.AvailabilityGroup
		if err := availabilityScope(s.db.WithContext(ctx), actor).First(&g, in.GroupID).Error; err != nil {
			return errors.New("分组不存在或无权使用")
		}
	}
	if in.HostID != 0 {
		var count int64
		if err := s.db.WithContext(ctx).Model(&assetbiz.Host{}).Where("id = ?", in.HostID).Count(&count).Error; err != nil {
			return err
		}
		if count != 1 {
			return errors.New("关联主机不存在")
		}
	}
	in.ChannelIDs = sanitizeDispatcherChannelIDs(in.ChannelIDs)
	if in.Notify && len(in.ChannelIDs) == 0 {
		return errors.New("启用通知后请选择告警通道")
	}
	if len(in.ChannelIDs) > 0 {
		var n int64
		if err := s.db.WithContext(ctx).Model(&model.AlertChannel{}).Where("id IN ? AND enabled = ?", in.ChannelIDs, true).Count(&n).Error; err != nil {
			return err
		}
		if n != int64(len(in.ChannelIDs)) {
			return errors.New("选择的告警通道不存在或已停用")
		}
	}
	if in.Enabled && in.ProbeNodeID == 0 {
		if err := s.validateAvailabilityServerTarget(ctx, c, in.HostID, actor.UserID); err != nil {
			return err
		}
	}
	if in.CredentialID != 0 || in.Options.ProxyCredentialID != 0 {
		allowed, err := rbacdata.NewMenuPermissionChecker(s.db)(ctx, actor.UserID, "credential:bind")
		if err != nil || !allowed {
			return ErrAvailabilityCredentialScope
		}
		if in.Enabled {
			if err := s.validateAvailabilityCredentialScope(ctx, c, in.HostID, in.CredentialID, in.ProbeNodeID); err != nil {
				return err
			}
		}
	}
	if in.CredentialID != 0 {
		c, err := assetdata.NewCredentialRepo(s.db).GetByID(ctx, in.CredentialID)
		if err != nil {
			return errors.New("监控凭据不存在")
		}
		if err := assetbiz.ValidateCredentialForBinding(c, assetbiz.CredentialOptionQuery{}); err != nil {
			return errors.New("监控凭据已停用或过期")
		}
		if c.AuthMethod == "x509" && ((in.Type == "grpc" && !in.Options.TLSEnabled) || (in.Type != "grpc" && !strings.HasPrefix(in.Target, "https://") && !strings.HasPrefix(in.Target, "wss://"))) {
			return errors.New("mTLS 需要 HTTPS/WSS 或启用 gRPC TLS")
		}
		if c.AuthMethod == "oauth2" && in.Options.OAuthURL == "" {
			return errors.New("请填写 OAuth2 令牌地址")
		}
		if in.Type == "snmp" && ((in.Options.SNMPVersion == "3") != (c.AuthMethod == "snmp_v3")) {
			return errors.New("SNMP 版本与凭据不匹配")
		}
		if !availabilityCredentialCompatible(in.Type, c) {
			return errors.New("凭据认证方式与检测类型不匹配")
		}

	}
	if in.Enabled && in.CredentialID == 0 && (in.Type == "sftp" || in.Type == "snmp") {
		return errors.New("此检测类型需要绑定认证凭据")
	}
	if in.Options.ProxyCredentialID != 0 {
		if in.Options.ProxyURL == "" {
			return errors.New("请先填写代理地址")
		}
		c, e := assetdata.NewCredentialRepo(s.db).GetByID(ctx, in.Options.ProxyCredentialID)
		if e != nil || assetbiz.ValidateCredentialForBinding(c, assetbiz.CredentialOptionQuery{}) != nil || c.TargetType != "proxy" || c.AuthMethod != "basic" {
			return errors.New("请选择有效的代理认证凭据")
		}
	}
	if in.Request != nil {
		if len(in.Request.Body) > 1024*1024 || len(in.Request.Headers) > 50 {
			return errors.New("请求体或请求头过大")
		}
		for k, v := range in.Request.Headers {
			if !availabilityHeaderName(k) || len(v) > 8192 || strings.ContainsAny(v, "\r\n") {
				return errors.New("请求头格式不合法")
			}
		}
	}
	return nil
}
func availabilityHostname(host string) bool {
	if net.ParseIP(host) != nil {
		return true
	}
	if host == "" || len(host) > 253 {
		return false
	}
	for _, c := range host {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
func availabilityHeaderName(k string) bool {
	if k == "" {
		return false
	}
	for _, c := range k {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", c)) {
			return false
		}
	}
	return true
}
func availabilityCodeRanges(raw string) ([][2]int, error) {
	var out [][2]int
	for _, part := range strings.Split(raw, ",") {
		p := strings.Split(strings.TrimSpace(part), "-")
		if len(p) < 1 || len(p) > 2 {
			return nil, errors.New("状态码示例：200-299,301")
		}
		a, e := strconv.Atoi(p[0])
		b := a
		if len(p) == 2 {
			b, _ = strconv.Atoi(p[1])
		}
		if e != nil || a < 100 || b > 599 || b < a {
			return nil, errors.New("允许状态码范围不合法")
		}
		out = append(out, [2]int{a, b})
	}
	return out, nil
}
func (s *AvailabilityService) Save(ctx context.Context, actor AvailabilityActor, id uint, in AvailabilityInput) (*model.AvailabilityMonitor, error) {
	if err := s.Validate(ctx, actor, &in); err != nil {
		return nil, err
	}
	now := availabilityNow()
	var out model.AvailabilityMonitor
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := availabilityLockConfiguration(tx); err != nil {
			return err
		}
		graph := append([]uint{}, in.Dependencies...)
		if in.Type == "group" {
			graph = append(graph, in.Options.MemberIDs...)
		}
		if err := validateAvailabilityDependencies(ctx, tx, actor, id, graph); err != nil {
			return err
		}
		m := model.AvailabilityMonitor{OwnerID: actor.UserID, Revision: 0, Status: "pending"}
		action := "created"
		if id != 0 {
			if err := availabilityOwned(tx, actor).Clauses(clause.Locking{Strength: "UPDATE"}).First(&m, id).Error; err != nil {
				return err
			}
			if in.Revision == 0 || in.Revision != m.Revision {
				return errors.New("配置已变化，请刷新后再保存")
			}
			action = "updated"
		}
		old := m
		oldOptions := old.Options
		if old.Type == "manual" && in.Type == "manual" {
			oldOptions.ManualStatus = in.Options.ManualStatus
			oldOptions.ManualReason = in.Options.ManualReason
		}
		m.Name, m.Type, m.Target, m.GroupID, m.HostID, m.Tags = in.Name, in.Type, in.Target, in.GroupID, in.HostID, in.Tags
		m.Enabled, m.Interval, m.Timeout = in.Enabled, in.Interval, in.Timeout
		m.FailureThreshold, m.RecoveryThreshold, m.RepeatInterval = in.FailureThreshold, in.RecoveryThreshold, in.RepeatInterval
		m.Notify, m.NotifyRecovery, m.ChannelIDs = in.Notify, in.NotifyRecovery, in.ChannelIDs
		m.Method, m.AcceptedCodes, m.VerifyTLS, m.SSLWarningDays, m.ResponseThreshold = in.Method, in.AcceptedCodes, in.VerifyTLS, in.SSLWarningDays, in.ResponseThreshold
		m.CredentialID = in.CredentialID
		m.Options, m.ProbeNodeID, m.Dependencies, m.MaintenanceSchedule = in.Options, in.ProbeNodeID, sanitizeDispatcherChannelIDs(in.Dependencies), in.MaintenanceSchedule
		if !availabilityprobe.HasRequest(m.Type) {
			m.RequestCiphertext = ""
		}
		m.MaintenanceStart, m.MaintenanceEnd = in.MaintenanceStart, in.MaintenanceEnd
		m.Revision++
		changed := id != 0 && (old.ProbeNodeID != m.ProbeNodeID || !reflect.DeepEqual(oldOptions, m.Options) || ((old.MaintenanceSchedule.Enabled || m.MaintenanceSchedule.Enabled) && !reflect.DeepEqual(old.MaintenanceSchedule, m.MaintenanceSchedule)) || old.HostID != m.HostID || old.Type != m.Type || old.Target != m.Target || old.Method != m.Method || old.AcceptedCodes != m.AcceptedCodes || old.VerifyTLS != m.VerifyTLS || old.CredentialID != m.CredentialID || in.Request != nil || old.FailureThreshold != m.FailureThreshold || old.RecoveryThreshold != m.RecoveryThreshold || old.ResponseThreshold != m.ResponseThreshold)
		if id == 0 || old.Enabled != m.Enabled || changed || availabilityInMaintenance(&old, now) != availabilityInMaintenance(&m, now) {
			if id != 0 {
				reason := "配置已调整"
				if !m.Enabled {
					reason = "监控已暂停"
					action = "paused"
				}
				if availabilityInMaintenance(&m, now) {
					reason = "进入维护窗口"
				}
				if err := availabilityCloseIncidents(tx, m.ID, now, reason); err != nil {
					return err
				}
				if err := availabilityClipCheck(tx, m.ID, now); err != nil {
					return err
				}
			}
			m.FailureCount, m.RecoveryCount = 0, 0
			m.FirstFailureAt = nil
			m.NotificationSuppressed = false
			m.Status = "pending"
			m.ResponseTime = nil
			m.LastCheck = nil
			m.PushLastAt = nil
			m.PushState = ""
			m.Value = nil
			m.Observed = ""
			if m.Enabled && (id == 0 || !old.Enabled) {
				m.EnabledAt = &now
				action = "enabled"
			}
			if !m.Enabled {
				m.Status = "paused"
				m.EnabledAt = nil
			}
			if availabilityInMaintenance(&m, now) {
				m.Status = "maintenance"
			}
		}
		m.LeaseToken = ""
		m.LeaseUntil = nil
		m.NextCheck = &now
		if id == 0 {
			if err := tx.Create(&m).Error; err != nil {
				return err
			}
		}
		if in.Request != nil {
			raw, _ := json.Marshal(in.Request)
			encrypted, err := assetdata.EncryptResourceSecret(ctx, tx, "availability_request", m.ID, string(raw))
			if err != nil {
				return errors.New("请求配置加密失败")
			}
			m.RequestCiphertext = encrypted
		}
		if err := tx.Save(&m).Error; err != nil {
			return err
		}
		if err := tx.Create(&model.AvailabilityEvent{MonitorID: m.ID, OperatorID: actor.UserID, HostID: m.HostID, Enabled: m.Enabled, Action: action, Revision: m.Revision, Summary: m.Name, OccurredAt: now}).Error; err != nil {
			return err
		}
		if m.LegacyDomainID != nil {
			if err := availabilitySyncToLegacy(tx, &m); err != nil {
				return err
			}
		}
		out = m
		return nil
	})
	return &out, err
}
func AvailabilityInputFromMonitor(m *model.AvailabilityMonitor) AvailabilityInput {
	return AvailabilityInput{Options: m.Options, ProbeNodeID: m.ProbeNodeID, Dependencies: m.Dependencies, MaintenanceSchedule: m.MaintenanceSchedule, Name: m.Name, Type: m.Type, Target: m.Target, GroupID: m.GroupID, HostID: m.HostID, Tags: m.Tags, Enabled: m.Enabled, Interval: m.Interval, Timeout: m.Timeout, FailureThreshold: m.FailureThreshold, RecoveryThreshold: m.RecoveryThreshold, RepeatInterval: m.RepeatInterval, Notify: m.Notify, NotifyRecovery: m.NotifyRecovery, ChannelIDs: m.ChannelIDs, Method: m.Method, AcceptedCodes: m.AcceptedCodes, VerifyTLS: m.VerifyTLS, SSLWarningDays: m.SSLWarningDays, ResponseThreshold: m.ResponseThreshold, CredentialID: m.CredentialID, MaintenanceStart: m.MaintenanceStart, MaintenanceEnd: m.MaintenanceEnd, Revision: m.Revision}
}
func availabilityCloseIncidents(tx *gorm.DB, id uint, at time.Time, reason string) error {
	if err := tx.Model(&model.AvailabilityIncident{}).Where("monitor_id = ? AND status = ?", id, "firing").Updates(map[string]any{"status": "closed", "closed_at": at, "ended_at": at, "close_reason": reason}).Error; err != nil {
		return err
	}
	// A recovery or trigger queued before pause/delete must not be sent later.
	return tx.Model(&model.AvailabilityNotification{}).Where("monitor_id = ? AND status IN ?", id, []string{"pending", "sending"}).Update("status", "cancelled").Error
}
func availabilityClipCheck(tx *gorm.DB, id uint, at time.Time) error {
	// The monitor row already serializes its writers. A range UPDATE on an
	// empty check table would acquire InnoDB gap locks shared by unrelated first
	// probes; SELECT without locking and then update existing primary keys only.
	var ids []uint
	if err := tx.Model(&model.AvailabilityCheck{}).Where("monitor_id = ? AND checked_at <= ? AND valid_until > ?", id, at, at).Pluck("id", &ids).Error; err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	return tx.Model(&model.AvailabilityCheck{}).Where("id IN ? AND valid_until > ?", ids, at).Update("valid_until", at).Error
}
func (s *AvailabilityService) Delete(ctx context.Context, actor AvailabilityActor, id uint) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var m model.AvailabilityMonitor
		if err := availabilityOwned(tx, actor).Clauses(clause.Locking{Strength: "UPDATE"}).First(&m, id).Error; err != nil {
			return err
		}
		now := availabilityNow()
		if err := availabilityCloseIncidents(tx, id, now, "监控已删除"); err != nil {
			return err
		}
		if err := availabilityClipCheck(tx, id, now); err != nil {
			return err
		}
		if err := tx.Create(&model.AvailabilityEvent{MonitorID: id, OperatorID: actor.UserID, HostID: m.HostID, Enabled: false, Action: "deleted", Revision: m.Revision, Summary: m.Name, OccurredAt: now}).Error; err != nil {
			return err
		}
		if m.LegacyDomainID != nil {
			if err := tx.Delete(&model.DomainMonitor{}, *m.LegacyDomainID).Error; err != nil {
				return err
			}
		}
		return tx.Delete(&m).Error
	})
}
func (s *AvailabilityService) Groups(ctx context.Context, actor AvailabilityActor) ([]model.AvailabilityGroup, error) {
	out := []model.AvailabilityGroup{}
	err := availabilityScope(s.db.WithContext(ctx), actor).Order("name,id").Find(&out).Error
	return out, err
}
func (s *AvailabilityService) CreateGroup(ctx context.Context, actor AvailabilityActor, name string) (*model.AvailabilityGroup, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return nil, errors.New("请输入 1～100 字节的分组名称")
	}
	var g model.AvailabilityGroup
	err := s.db.WithContext(ctx).Where("owner_id = ? AND name = ?", actor.UserID, name).First(&g).Error
	if err == nil {
		return &g, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	g = model.AvailabilityGroup{OwnerID: actor.UserID, Name: name}
	return &g, s.db.WithContext(ctx).Create(&g).Error
}
func (s *AvailabilityService) DeleteGroup(ctx context.Context, actor AvailabilityActor, id uint) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var g model.AvailabilityGroup
		if err := availabilityOwned(tx, actor).First(&g, id).Error; err != nil {
			return err
		}
		var n int64
		if err := tx.Model(&model.AvailabilityMonitor{}).Where("group_id = ?", id).Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return errors.New("请先移出分组内的监控项")
		}
		return tx.Delete(&g).Error
	})
}
func (s *AvailabilityService) Schedule(ctx context.Context, actor AvailabilityActor, id uint) error {
	var m model.AvailabilityMonitor
	if err := availabilityOwned(s.db.WithContext(ctx), actor).First(&m, id).Error; err != nil {
		return err
	}
	if !m.Enabled || availabilityInMaintenance(&m, availabilityNow()) {
		return errors.New("请先启用监控并结束维护")
	}
	if approvedAvailabilityPrivateTarget(&m).IsValid() {
		return errors.New("该监控按定时计划执行")
	}
	if m.LeaseUntil != nil && m.LeaseUntil.After(availabilityNow()) {
		return ErrAvailabilityBusy
	}
	return s.db.WithContext(ctx).Model(&m).Update("next_check", availabilityNow()).Error
}
func availabilitySyncToLegacy(tx *gorm.DB, m *model.AvailabilityMonitor) error {
	if m.LegacyDomainID == nil {
		return nil
	}
	u, _ := url.Parse(m.Target)
	domain := m.Target
	if u != nil {
		domain = u.Host + strings.TrimSuffix(u.EscapedPath(), "/")
	}
	status := m.Status
	if !m.Enabled {
		status = "paused"
	}
	if status != "normal" && status != "abnormal" && status != "paused" {
		status = "unknown"
	}
	response := 0
	if m.ResponseTime != nil {
		response = int(*m.ResponseTime)
	}
	return tx.Model(&model.DomainMonitor{}).Where("id = ?", *m.LegacyDomainID).Updates(map[string]any{"domain": domain, "status": status, "response_time": response, "last_check": m.LastCheck, "next_check": m.NextCheck, "check_interval": m.Interval, "enable_alert": m.Notify, "enable_ssl": m.VerifyTLS, "ssl_expiry": m.SSLExpiry, "ssl_valid": m.SSLExpiry != nil && m.SSLExpiry.After(time.Now()), "response_threshold": m.ResponseThreshold, "ssl_expiry_days": m.SSLWarningDays}).Error
}

// Stable ordering is also used by the import path to reduce deadlock risk.
func availabilitySortedIDs(ids []uint) []uint {
	ids = sanitizeDispatcherChannelIDs(ids)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}
func availabilitySafeTarget(target string) string {
	u, err := url.Parse(target)
	if err == nil && u.Host != "" {
		u.RawQuery = ""
		u.Fragment = ""
		u.User = nil
		return u.String()
	}
	return target
}
func availabilityHTTPCodeAllowed(code int, raw string) bool {
	ranges, _ := availabilityCodeRanges(raw)
	for _, r := range ranges {
		if code >= r[0] && code <= r[1] {
			return true
		}
	}
	return false
}
