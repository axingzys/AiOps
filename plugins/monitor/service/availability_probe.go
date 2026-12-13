package service

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	assetdata "github.com/ydcloud-dy/opshub/internal/data/asset"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	"github.com/ydcloud-dy/opshub/pkg/availabilityprobe"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

type availabilityProbeResult struct {
	observed string
	status   string
	latency  *float64
	code     int
	message  string
	expiry   *time.Time
	value    *float64
	location string
}
type AvailabilityAgentExecutor func(context.Context, uint, availabilityprobe.Config) (availabilityprobe.Result, error)

var availabilityExecutor struct {
	sync.RWMutex
	run AvailabilityAgentExecutor
}

func SetAvailabilityAgentExecutor(fn AvailabilityAgentExecutor) {
	availabilityExecutor.Lock()
	availabilityExecutor.run = fn
	availabilityExecutor.Unlock()
}
func (s *AvailabilityService) probe(ctx context.Context, m *model.AvailabilityMonitor) availabilityProbeResult {
	if m.Type == "push" {
		return s.pushProbe(m)
	}
	if m.Type == "manual" {
		return availabilityProbeResult{status: m.Options.ManualStatus, message: "人工设置：" + m.Options.ManualReason, observed: map[string]string{"normal": "正常", "abnormal": "异常"}[m.Options.ManualStatus], location: "人工设置"}
	}
	if m.Type == "group" {
		return s.groupProbe(ctx, m)
	}
	c := availabilityprobe.Config{Type: m.Type, Target: m.Target, Timeout: m.Timeout, Method: m.Method, AcceptedCodes: m.AcceptedCodes, VerifyTLS: m.VerifyTLS, ResponseThreshold: m.ResponseThreshold, Options: m.Options}
	if m.OwnerID != 0 && s.db != nil {
		active, err := rbacdata.IsActiveUser(ctx, s.db, m.OwnerID)
		if err != nil || !active {
			return availabilityProbeResult{status: "unknown", message: "监控项所属账号已停用或删除"}
		}
	}
	hasBoundCredential := m.CredentialID != 0 || m.Options.ProxyCredentialID != 0
	if hasBoundCredential {
		allowed, err := rbacdata.NewMenuPermissionChecker(s.db)(ctx, m.OwnerID, "credential:bind")
		if err != nil || !allowed {
			return availabilityProbeResult{status: "unknown", message: ErrAvailabilityCredentialScope.Error()}
		}
	}
	hasCredentials := hasBoundCredential || m.RequestCiphertext != ""
	if err := s.validateAvailabilityCredentialScope(ctx, c, m.HostID, m.CredentialID, m.ProbeNodeID); err != nil {
		return availabilityProbeResult{status: "unknown", message: err.Error()}
	}
	if m.ProbeNodeID == 0 {
		probeCtx, cancel := context.WithTimeout(ctx, time.Duration(m.Timeout)*time.Second)
		defer cancel()
		ctx = probeCtx
		if err := s.prepareAvailabilityServerProbe(ctx, &c, m, hasCredentials); err != nil {
			return availabilityProbeResult{status: "unknown", message: err.Error(), location: "OpsHub 服务端"}
		}
	} else if hasCredentials && availabilityprobe.IsHTTP(c.Type) {
		// Existing Agents accept this serializable redirect limit.
		zero := 0
		c.Options.MaxRedirects = &zero
	}
	if m.RequestCiphertext != "" {
		raw, e := assetdata.DecryptResourceSecret(ctx, s.db, "availability_request", m.ID, m.RequestCiphertext)
		if e != nil || json.Unmarshal([]byte(raw), &c.Request) != nil {
			return availabilityProbeResult{status: "unknown", message: "请求配置暂时无法解密"}
		}
	}
	if m.CredentialID != 0 {
		credential, e := assetdata.NewCredentialRepo(s.db).GetByIDDecrypted(ctx, m.CredentialID)
		if e != nil || assetbiz.ValidateCredentialForBinding(credential, assetbiz.CredentialOptionQuery{}) != nil || !availabilityCredentialCompatible(m.Type, credential) {
			return availabilityProbeResult{status: "unknown", message: "绑定凭据已失效"}
		}
		c.AuthMethod, c.Username, c.Password = credential.AuthMethod, credential.Username, credential.Password
		c.PrivateKey, c.Passphrase = credential.PrivateKey, credential.Passphrase
		if credential.AuthMethod == "bearer" {
			c.Password = credential.PrivateKey
		}
	}
	if m.Options.ProxyCredentialID != 0 {
		pc, e := assetdata.NewCredentialRepo(s.db).GetByIDDecrypted(ctx, m.Options.ProxyCredentialID)
		if e != nil || assetbiz.ValidateCredentialForBinding(pc, assetbiz.CredentialOptionQuery{}) != nil {
			return availabilityProbeResult{status: "unknown", message: "代理凭据已失效"}
		}
		c.ProxyUsername, c.ProxyPassword = pc.Username, pc.Password
	}
	location := "OpsHub 服务端"
	var r availabilityprobe.Result
	if m.ProbeNodeID != 0 {
		var node model.AvailabilityProbeNode
		if s.db.WithContext(ctx).Where("id = ? AND enabled = ?", m.ProbeNodeID, true).First(&node).Error != nil {
			return availabilityProbeResult{status: "unknown", message: "探测节点已停用或删除"}
		}
		if m.OwnerID != 0 && node.HostID != 0 && s.db != nil {
			allowed, permErr := rbacdata.NewAssetPermissionRepo(s.db).CheckHostOperationPermission(ctx, m.OwnerID, node.HostID, rbacbiz.PermissionView)
			if permErr != nil || !allowed {
				return availabilityProbeResult{status: "unknown", message: "监控项所属账号已无权使用该探测节点"}
			}
		}
		location = node.Name
		if node.Location != "" {
			location += " · " + node.Location
		}
		availabilityExecutor.RLock()
		fn := availabilityExecutor.run
		availabilityExecutor.RUnlock()
		var e error
		if fn == nil {
			e = errors.New("探测节点执行器未就绪")
		} else {
			timeout, cancel := context.WithTimeout(ctx, time.Duration(m.Timeout+5)*time.Second)
			r, e = fn(timeout, node.HostID, c)
			cancel()
		}
		if e != nil {
			return availabilityProbeResult{status: "unknown", message: e.Error(), location: location}
		}
	} else {
		r = availabilityprobe.Run(ctx, c)
	}
	return availabilityProbeResult{observed: availabilityprobe.ObservedText(r.Observed), status: r.Status, latency: r.Latency, code: r.Code, message: r.Message, expiry: r.Expiry, value: r.Value, location: location}
}

func (s *AvailabilityService) groupProbe(ctx context.Context, m *model.AvailabilityMonitor) availabilityProbeResult {
	var rows []model.AvailabilityMonitor
	if s.db.WithContext(ctx).Where("id IN ?", m.Options.MemberIDs).Find(&rows).Error != nil || len(rows) != len(m.Options.MemberIDs) {
		return availabilityProbeResult{status: "unknown", message: "聚合成员已删除或暂时不可读取"}
	}
	state := "normal"
	active := 0
	for _, r := range rows {
		v := AvailabilityDisplayStatus(&r, availabilityNow())
		if v == "paused" || v == "maintenance" {
			continue
		}
		active++
		if v == "abnormal" {
			state = "abnormal"
		} else if v != "normal" && state != "abnormal" {
			state = "unknown"
		}
	}
	if active == 0 {
		state = "unknown"
	}
	return availabilityProbeResult{status: state, message: map[string]string{"normal": "所有启用成员正常", "abnormal": "存在异常成员", "unknown": "部分成员等待有效检测"}[state], observed: map[string]string{"normal": "正常", "abnormal": "异常", "unknown": "待检测"}[state], location: "服务聚合"}
}
