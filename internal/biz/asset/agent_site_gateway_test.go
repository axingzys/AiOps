package asset

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
	"gorm.io/gorm"
)

type deleteGatewayStubRepo struct {
	AgentSiteGatewayRepo
	deletedID uint
	err       error
}

func (r *deleteGatewayStubRepo) DeleteGateway(_ context.Context, id uint) error {
	r.deletedID = id
	return r.err
}

func TestAgentRuntimeRequiresItsBoundSite(t *testing.T) {
	direct := context.Background()
	site1 := ContextWithSiteGateway(direct, &AgentSiteGateway{ID: 1})
	site2 := ContextWithSiteGateway(direct, &AgentSiteGateway{ID: 2})
	for _, tc := range []struct {
		ctx     context.Context
		bound   uint
		allowed bool
	}{
		{direct, 0, true}, {direct, 1, false}, {site1, 0, false}, {site1, 1, true}, {site2, 1, false},
	} {
		if err := checkAgentSiteGateway(tc.ctx, &Host{AgentSiteGatewayID: tc.bound}); (err == nil) != tc.allowed {
			t.Fatalf("binding %d: got %v, allowed %v", tc.bound, err, tc.allowed)
		}
	}
}

func TestSiteUpgradeNeedsNewReportFromTargetVersion(t *testing.T) {
	now := time.Now()
	older := now.Add(-time.Minute)
	agent := &AssetAgent{Version: agentVersionCurrent, Status: AgentStatusRunning, LastHeartbeatAt: &now, LastReportAt: &older}
	if upgradeHasNewReport(agent, agentVersionCurrent, &now, true) {
		t.Fatal("registration heartbeat alone completed a site upgrade")
	}
	agent.LastReportAt = &now
	if !upgradeHasNewReport(agent, agentVersionCurrent, &now, true) || upgradeHasNewReport(agent, agentVersionMVP, &now, true) {
		t.Fatal("site upgrade did not require the target version's own report")
	}
}

func TestDeleteSiteGatewayClearsRuntimeStateOnlyOnSuccess(t *testing.T) {
	hash := "runtime-hash"
	gateway := &AgentSiteGateway{ID: 7, RuntimeHash: &hash}

	repo := &deleteGatewayStubRepo{err: ErrSiteGatewayEnabled}
	uc := &AgentUseCase{}
	uc.SetSiteGatewayRepo(repo)
	uc.SetSiteRDPCapability(gateway, true)
	uc.SetSiteFileCapability(gateway, true)

	if err := uc.DeleteSiteGateway(context.Background(), gateway.ID); !errors.Is(err, ErrSiteGatewayEnabled) {
		t.Fatalf("expected ErrSiteGatewayEnabled, got %v", err)
	}
	if _, ok := uc.siteRDPCapabilities.Load(gateway.ID); !ok {
		t.Fatal("failed deletion should not clear RDP capability")
	}
	if _, ok := uc.siteFileCapabilities.Load(gateway.ID); !ok {
		t.Fatal("failed deletion should not clear file capability")
	}

	repo.err = nil
	if err := uc.DeleteSiteGateway(context.Background(), gateway.ID); err != nil {
		t.Fatalf("DeleteSiteGateway() unexpected error: %v", err)
	}
	if repo.deletedID != gateway.ID {
		t.Fatalf("deleted id = %d, want %d", repo.deletedID, gateway.ID)
	}
	if _, ok := uc.siteRDPCapabilities.Load(gateway.ID); ok {
		t.Fatal("successful deletion must clear RDP capability")
	}
	if _, ok := uc.siteFileCapabilities.Load(gateway.ID); ok {
		t.Fatal("successful deletion must clear file capability")
	}
}

func TestGatewayUpgradeBlocksDelete(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name string
		job  AgentSiteGatewayUpgrade
		want bool
	}{
		{"fresh pending", AgentSiteGatewayUpgrade{Status: agentgateway.UpgradePending, RequestedAt: now.Add(-time.Minute)}, true},
		{"expired pending", AgentSiteGatewayUpgrade{Status: agentgateway.UpgradePending, RequestedAt: now.Add(-gatewayUpgradeQueueTTL - time.Minute)}, false},
		{"fresh downloading", AgentSiteGatewayUpgrade{Status: agentgateway.UpgradeDownloading, RequestedAt: now.Add(-time.Minute)}, true},
		{"expired downloading", AgentSiteGatewayUpgrade{Status: agentgateway.UpgradeDownloading, RequestedAt: now.Add(-gatewayUpgradeQueueTTL - time.Minute)}, false},
		{"switching", AgentSiteGatewayUpgrade{Status: agentgateway.UpgradeSwitching, RequestedAt: now.Add(-time.Hour)}, true},
		{"rollback failed", AgentSiteGatewayUpgrade{Status: agentgateway.UpgradeRollbackFailed, RequestedAt: now.Add(-time.Hour)}, true},
		{"succeeded", AgentSiteGatewayUpgrade{Status: agentgateway.UpgradeSucceeded, RequestedAt: now}, false},
		{"failed", AgentSiteGatewayUpgrade{Status: agentgateway.UpgradeFailed, RequestedAt: now}, false},
		{"rolled back", AgentSiteGatewayUpgrade{Status: agentgateway.UpgradeRolledBack, RequestedAt: now}, false},
	} {
		if got := tc.job.BlocksDelete(now); got != tc.want {
			t.Errorf("%s: BlocksDelete() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

type fakeOptionsSiteGatewayRepo struct {
	AgentSiteGatewayRepo
	gateways []AgentSiteGateway
	members  map[uint][]Host
}

func (r *fakeOptionsSiteGatewayRepo) ListGateways(context.Context) ([]AgentSiteGateway, error) {
	return r.gateways, nil
}

func (r *fakeOptionsSiteGatewayRepo) ListGatewayHosts(_ context.Context, gwID uint) ([]Host, error) {
	return r.members[gwID], nil
}

func (r *fakeOptionsSiteGatewayRepo) CountGatewayHosts(_ context.Context, gwID uint) (int64, error) {
	return int64(len(r.members[gwID])), nil
}

type fakeOptionsHostRepo struct {
	HostRepo
	hosts map[uint]*Host
}

func (r *fakeOptionsHostRepo) GetByID(_ context.Context, id uint) (*Host, error) {
	h, ok := r.hosts[id]
	if !ok {
		return nil, errors.New("not found")
	}
	return h, nil
}

func TestListSiteGatewayOptionsAdminAndScopedUser(t *testing.T) {
	now := time.Now()
	self102 := uint(102)
	self202 := uint(202)
	gwRepo := &fakeOptionsSiteGatewayRepo{
		gateways: []AgentSiteGateway{
			{ID: 3, Name: "zhxf-93", Enabled: true, LastSeenAt: &now, SelfHostID: &self102},
			{ID: 4, Name: "other-site", Enabled: true, LastSeenAt: &now, SelfHostID: &self202},
			{ID: 5, Name: "empty-site", Enabled: false},
		},
		members: map[uint][]Host{
			3: {
				{Model: gorm.Model{ID: 103}, Name: "zh-1", IP: "10.42.188.95"},
				{Model: gorm.Model{ID: 104}, Name: "zh-2", IP: "10.42.188.94"},
			},
			4: {
				{Model: gorm.Model{ID: 203}, Name: "other-1", IP: "10.50.0.1"},
			},
		},
	}
	hostRepo := &fakeOptionsHostRepo{
		hosts: map[uint]*Host{
			102: {Model: gorm.Model{ID: 102}, Name: "zh-gw", IP: "10.42.188.93"},
			202: {Model: gorm.Model{ID: 202}, Name: "other-gw", IP: "10.50.0.2"},
		},
	}
	uc := &AgentUseCase{hostRepo: hostRepo}
	uc.SetSiteGatewayRepo(gwRepo)

	adminOpts, err := uc.ListSiteGatewayOptions(context.Background(), nil)
	if err != nil {
		t.Fatalf("admin ListSiteGatewayOptions() error = %v", err)
	}
	if len(adminOpts) != 3 {
		t.Fatalf("admin options len = %d, want 3", len(adminOpts))
	}
	if adminOpts[0].HostCount != 2 || adminOpts[0].SelfHostID == nil || *adminOpts[0].SelfHostID != 102 || adminOpts[0].SelfHostIP != "10.42.188.93" {
		t.Fatalf("adminOpts[0] = %+v, want count=2 and selfHost 102", adminOpts[0])
	}

	scopedOpts, err := uc.ListSiteGatewayOptions(context.Background(), []uint{103})
	if err != nil {
		t.Fatalf("scoped ListSiteGatewayOptions() error = %v", err)
	}
	if len(scopedOpts) != 1 || scopedOpts[0].ID != 3 {
		t.Fatalf("scoped options = %+v, want only gateway 3", scopedOpts)
	}
	if scopedOpts[0].HostCount != 1 {
		t.Fatalf("scoped HostCount = %d, want 1 visible member", scopedOpts[0].HostCount)
	}
	if scopedOpts[0].SelfHostID != nil {
		t.Fatalf("scoped SelfHostID = %v, want nil when self host is not accessible", scopedOpts[0].SelfHostID)
	}

	emptyOpts, err := uc.ListSiteGatewayOptions(context.Background(), []uint{})
	if err != nil {
		t.Fatalf("empty ListSiteGatewayOptions() error = %v", err)
	}
	if len(emptyOpts) != 0 {
		t.Fatalf("empty options len = %d, want 0", len(emptyOpts))
	}
}
