package asset

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

const gatewayUpgradeQueueTTL = 20 * time.Minute
const gatewayUpdaterTTL = 3 * time.Minute

var ErrGatewayUpgradeUnavailable = errors.New("网关未就绪、已是目标版本，或有正在执行的升级")
var ErrGatewayUpgradeTask = errors.New("升级任务已过期或不属于当前网关")

type AgentSiteGatewayUpgrade struct {
	GatewayID   uint       `gorm:"primaryKey;autoIncrement:false" json:"-"`
	ID          string     `gorm:"size:43;not null" json:"id"`
	FromVersion string     `gorm:"size:64;not null" json:"fromVersion"`
	ToVersion   string     `gorm:"size:64;not null" json:"targetVersion"`
	Digest      string     `gorm:"size:64;not null" json:"-"`
	Status      string     `gorm:"size:20;not null" json:"status"`
	Message     string     `gorm:"size:500" json:"message,omitempty"`
	RequestedAt time.Time  `gorm:"not null" json:"requestedAt"`
	SwitchAt    *time.Time `json:"switchAt,omitempty"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

func (AgentSiteGatewayUpgrade) TableName() string { return "asset_agent_site_gateway_upgrades" }

type AgentSiteGatewayUpgradeHistory struct {
	ID          string    `gorm:"primaryKey;size:43"`
	GatewayID   uint      `gorm:"not null;index:idx_gateway_upgrade_history,priority:1"`
	RequestedAt time.Time `gorm:"not null;index:idx_gateway_upgrade_history,priority:2"`
	Snapshot    []byte    `gorm:"type:blob;not null"`
}

func (AgentSiteGatewayUpgradeHistory) TableName() string {
	return "asset_agent_site_gateway_upgrade_history"
}

func (job AgentSiteGatewayUpgrade) Active() bool {
	switch job.Status {
	case agentgateway.UpgradePending, agentgateway.UpgradeDownloading, agentgateway.UpgradeSwitching, agentgateway.UpgradeRollbackFailed:
		return true
	default:
		return false
	}
}

func (job AgentSiteGatewayUpgrade) BlocksDelete(now time.Time) bool {
	return job.Active() && !job.expire(now)
}

func (job AgentSiteGatewayUpgrade) awaitingSwitch() bool {
	return job.Status == agentgateway.UpgradePending || job.Status == agentgateway.UpgradeDownloading
}

func (job AgentSiteGatewayUpgrade) expire(now time.Time) bool {
	if !job.awaitingSwitch() || now.Sub(job.RequestedAt) < gatewayUpgradeQueueTTL {
		return false
	}
	job.Status = agentgateway.UpgradeFailed
	job.Message = "升级任务已超时，请检查网关连接后重试"
	return true
}

type SiteGatewayUpgradeRepo interface {
	ListGatewayUpgrades(context.Context) (map[uint]AgentSiteGatewayUpgrade, error)
	ListGatewayUpgradeHistory(context.Context, uint, int) ([]AgentSiteGatewayUpgrade, error)
	UpdateGatewayUpgrade(context.Context, uint, *string, func(*AgentSiteGateway, *AgentSiteGatewayUpgrade) (bool, error)) error
	GatewayUpgradePackageAllowed(context.Context, uint, string, string, string, time.Time) (bool, error)
}

func (uc *AgentUseCase) SetSiteGatewayUpgradeRepo(repo SiteGatewayUpgradeRepo) {
	uc.siteGatewayUpgradeRepo = repo
}

func (g AgentSiteGateway) updaterStatus(key string, now time.Time) string {
	switch {
	case g.UpdaterSeenAt == nil:
		return "unseen"
	case now.Sub(*g.UpdaterSeenAt) >= gatewayUpdaterTTL:
		return "stale"
	case key != "" && g.UpdaterKey != key:
		return "key_mismatch"
	default:
		return "ready"
	}
}

func (g AgentSiteGateway) upgradeBlockReason(job AgentSiteGatewayUpgrade, key, version string, now time.Time) string {
	switch {
	case !g.Enabled:
		return "网关已停用"
	case !g.Online(now):
		return "网关离线，等待恢复联系"
	case job.Active():
		return "有升级任务正在处理"
	case key == "" || version == "":
		return "暂无已签名的发布版本"
	case g.Version == "":
		return "网关尚未上报版本"
	case g.Version == version:
		return "已是当前发布版本"
	}
	switch g.updaterStatus(key, now) {
	case "unseen":
		return "更新器尚未联系平台"
	case "stale":
		return "更新器联系超时"
	case "key_mismatch":
		return "更新器的发布公钥与平台不一致"
	}
	return ""
}

func (uc *AgentUseCase) SiteGatewayUpgradeViews(ctx context.Context, views []AgentSiteGatewayView, key, version string, onlineEnabled bool) error {
	if len(views) == 0 {
		return nil
	}
	var jobs map[uint]AgentSiteGatewayUpgrade
	if uc.siteGatewayUpgradeRepo != nil {
		var err error
		jobs, err = uc.siteGatewayUpgradeRepo.ListGatewayUpgrades(ctx)
		if err != nil {
			return err
		}
	}
	now := time.Now()
	for index := range views {
		view := &views[index]
		job, ok := jobs[view.ID]
		if ok {
			job.expire(now)
			view.Upgrade = &job
		}
		view.UpgradeVersion = version
		view.UpgradeMode = "manual"
		if !onlineEnabled || uc.siteGatewayUpgradeRepo == nil {
			continue
		}
		view.UpgradeMode = "online"
		view.UpdaterStatus = view.updaterStatus(key, now)
		view.UpdaterContactAt = view.UpdaterSeenAt
		view.UpgradeBlockReason = view.upgradeBlockReason(job, key, version, now)
		view.UpgradeReady = view.UpgradeBlockReason == ""
	}
	return nil
}

func (uc *AgentUseCase) ListSiteGatewayUpgradeHistory(ctx context.Context, gatewayID uint) ([]AgentSiteGatewayUpgrade, error) {
	jobs, err := uc.siteGatewayUpgradeRepo.ListGatewayUpgradeHistory(ctx, gatewayID, 30)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	for index := range jobs {
		jobs[index].expire(now)
	}
	return jobs, nil
}

func (uc *AgentUseCase) StartSiteGatewayUpgrade(ctx context.Context, gatewayID uint, key string, release agentgateway.GatewayRelease) error {
	now := time.Now()
	return uc.siteGatewayUpgradeRepo.UpdateGatewayUpgrade(ctx, gatewayID, nil, func(g *AgentSiteGateway, job *AgentSiteGatewayUpgrade) (bool, error) {
		job.expire(now)
		if reason := g.upgradeBlockReason(*job, key, release.Version, now); reason != "" {
			return false, fmt.Errorf("%w，%s", ErrGatewayUpgradeUnavailable, reason)
		}
		*job = AgentSiteGatewayUpgrade{
			GatewayID: g.ID, ID: newSiteToken(), FromVersion: g.Version, ToVersion: release.Version,
			Digest: release.Digest, Status: agentgateway.UpgradePending, RequestedAt: now,
		}
		return true, nil
	})
}

func (uc *AgentUseCase) ClaimSiteGatewayUpgrade(ctx context.Context, g *AgentSiteGateway, key string,
	release agentgateway.GatewayRelease, signed agentgateway.SignedGatewayRelease) (*agentgateway.GatewayUpgradeAssignment, error) {
	now := time.Now()
	var assignment *agentgateway.GatewayUpgradeAssignment
	err := uc.siteGatewayUpgradeRepo.UpdateGatewayUpgrade(ctx, g.ID, g.RuntimeHash, func(current *AgentSiteGateway, job *AgentSiteGatewayUpgrade) (bool, error) {
		current.UpdaterKey = key
		current.UpdaterSeenAt = &now
		if job.expire(now) {
			return true, nil
		}
		if !job.awaitingSwitch() {
			return false, nil
		}
		if job.Digest != release.Digest || job.ToVersion != release.Version || current.Version != job.FromVersion {
			job.Status = agentgateway.UpgradeFailed
			job.Message = "发布制品或网关当前版本已变化，请刷新后重试"
			return true, nil
		}
		assignment = &agentgateway.GatewayUpgradeAssignment{ID: job.ID, FromVersion: job.FromVersion, SignedRelease: signed}
		changed := job.Status != agentgateway.UpgradeDownloading
		job.Status = agentgateway.UpgradeDownloading
		return changed, nil
	})
	return assignment, err
}

func (uc *AgentUseCase) AllowSiteGatewayUpgradePackage(ctx context.Context, g *AgentSiteGateway, id, digest string) (bool, error) {
	return uc.siteGatewayUpgradeRepo.GatewayUpgradePackageAllowed(ctx, g.ID, *g.RuntimeHash, id, digest, time.Now().Add(-gatewayUpgradeQueueTTL))
}

func (uc *AgentUseCase) ReportSiteGatewayUpgrade(ctx context.Context, g *AgentSiteGateway, id string,
	report agentgateway.GatewayUpgradeReport) (agentgateway.GatewayUpgradeCheck, error) {
	var check agentgateway.GatewayUpgradeCheck
	now := time.Now()
	err := uc.siteGatewayUpgradeRepo.UpdateGatewayUpgrade(ctx, g.ID, g.RuntimeHash, func(current *AgentSiteGateway, job *AgentSiteGatewayUpgrade) (bool, error) {
		if job.ID != id {
			// A locally saved outcome can outlive its platform task.
			if report.Status == agentgateway.UpgradeFailed || report.Status == agentgateway.UpgradeRolledBack || report.Status == agentgateway.UpgradeSucceeded {
				return false, nil
			}
			return false, ErrGatewayUpgradeTask
		}
		changed, err := updateSiteGatewayUpgrade(current, job, report, now)
		check.Ready = gatewayUpgradeHeartbeatReady(current, job, now)
		return changed, err
	})
	return check, err
}

func gatewayUpgradeHeartbeatReady(g *AgentSiteGateway, job *AgentSiteGatewayUpgrade, now time.Time) bool {
	return job.SwitchAt != nil && g.Version == job.ToVersion && g.Online(now) && !g.LastSeenAt.Before(*job.SwitchAt)
}

func updateSiteGatewayUpgrade(g *AgentSiteGateway, job *AgentSiteGatewayUpgrade, report agentgateway.GatewayUpgradeReport, now time.Time) (bool, error) {
	if job.Status == report.Status || report.Status == "verify" {
		return false, nil
	}
	switch report.Status {
	case agentgateway.UpgradeSwitching:
		if job.Status != agentgateway.UpgradeDownloading || now.Sub(job.RequestedAt) >= gatewayUpgradeQueueTTL || g.Version != job.FromVersion {
			return false, ErrGatewayUpgradeTask
		}
		job.SwitchAt = &now
	case agentgateway.UpgradeSucceeded:
		if job.Status != agentgateway.UpgradeSwitching || !gatewayUpgradeHeartbeatReady(g, job, now) {
			return false, ErrGatewayUpgradeTask
		}
	case agentgateway.UpgradeRolledBack, agentgateway.UpgradeRollbackFailed:
		// A response can be lost before the updater begins the local switch.
		if job.Status != agentgateway.UpgradeSwitching && job.Status != agentgateway.UpgradeRollbackFailed &&
			job.Status != agentgateway.UpgradeDownloading {
			return false, ErrGatewayUpgradeTask
		}
	case agentgateway.UpgradeFailed:
		if !job.awaitingSwitch() {
			return false, ErrGatewayUpgradeTask
		}
	default:
		return false, ErrGatewayUpgradeTask
	}
	job.Status = report.Status
	message := []rune(report.Message)
	if len(message) > 500 {
		message = message[:500]
	}
	job.Message = string(message)
	return true, nil
}
