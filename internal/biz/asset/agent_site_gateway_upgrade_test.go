package asset

import (
	"errors"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

func TestGatewayUpgradeRequiresFreshTargetHeartbeat(t *testing.T) {
	now := time.Now()
	heartbeat := now.Add(-time.Second)
	gateway := AgentSiteGateway{Enabled: true, Version: "old", LastSeenAt: &heartbeat}
	job := AgentSiteGatewayUpgrade{Status: agentgateway.UpgradeDownloading, FromVersion: "old", ToVersion: "new", RequestedAt: now}
	switching := agentgateway.GatewayUpgradeReport{Status: agentgateway.UpgradeSwitching}
	if changed, err := updateSiteGatewayUpgrade(&gateway, &job, switching, now); !changed || err != nil {
		t.Fatalf("mark switching: changed=%t err=%v", changed, err)
	}
	if changed, err := updateSiteGatewayUpgrade(&gateway, &job, switching, now.Add(time.Second)); changed || err != nil || !job.SwitchAt.Equal(now) {
		t.Fatalf("switching retry moved the cutover timestamp: changed=%t err=%v", changed, err)
	}
	success := agentgateway.GatewayUpgradeReport{Status: agentgateway.UpgradeSucceeded}
	gateway.Version = "new"
	if changed, err := updateSiteGatewayUpgrade(&gateway, &job, success, now); changed || !errors.Is(err, ErrGatewayUpgradeTask) {
		t.Fatalf("accepted an old heartbeat: changed=%t err=%v", changed, err)
	}
	heartbeat = now.Add(time.Second)
	gateway.Version = "old"
	if gatewayUpgradeHeartbeatReady(&gateway, &job, heartbeat) {
		t.Fatal("accepted the previously installed version")
	}
	gateway.Version = "new"
	if changed, err := updateSiteGatewayUpgrade(&gateway, &job, success, heartbeat); !changed || err != nil {
		t.Fatalf("accept target heartbeat: changed=%t err=%v", changed, err)
	}
}

func TestGatewayUpgradeAllowsOutcomeAfterInterruptedSwitch(t *testing.T) {
	now := time.Now()
	gateway := AgentSiteGateway{Enabled: true, Version: "old"}
	for _, phase := range []string{agentgateway.UpgradeDownloading, agentgateway.UpgradeSwitching, agentgateway.UpgradeRollbackFailed} {
		job := AgentSiteGatewayUpgrade{Status: phase, FromVersion: "old", ToVersion: "new", RequestedAt: now}
		report := agentgateway.GatewayUpgradeReport{Status: agentgateway.UpgradeRolledBack, Message: "已恢复原版本"}
		if changed, err := updateSiteGatewayUpgrade(&gateway, &job, report, now); !changed || err != nil || job.Active() {
			t.Fatalf("report rollback from %s: changed=%t err=%v", phase, changed, err)
		}
		if changed, err := updateSiteGatewayUpgrade(&gateway, &job, report, now); changed || err != nil {
			t.Fatalf("retry rollback from %s: changed=%t err=%v", phase, changed, err)
		}
	}
}

func TestGatewayUpgradeSeparatesVersionAndUpdaterStatus(t *testing.T) {
	now := time.Now()
	gateway := AgentSiteGateway{Enabled: true, Version: "current", LastSeenAt: &now}
	job := AgentSiteGatewayUpgrade{}
	if got := gateway.upgradeBlockReason(job, "key", "current", now); got != "已是当前发布版本" {
		t.Fatalf("current release reason = %q", got)
	}
	if got := gateway.upgradeBlockReason(job, "key", "new", now); got != "更新器尚未联系平台" {
		t.Fatalf("missing updater reason = %q", got)
	}
	gateway.UpdaterSeenAt = &now
	gateway.UpdaterKey = "different-key"
	if got := gateway.upgradeBlockReason(job, "key", "new", now); got != "更新器的发布公钥与平台不一致" {
		t.Fatalf("mismatched updater reason = %q", got)
	}
	gateway.UpdaterKey = "key"
	if got := gateway.upgradeBlockReason(job, "key", "new", now); got != "" {
		t.Fatalf("ready gateway was blocked: %q", got)
	}
}
