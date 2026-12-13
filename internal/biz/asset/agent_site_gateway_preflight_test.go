package asset

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
)

type fakeSitePreflightRepo struct {
	mu      sync.Mutex
	records map[string]AgentSitePreflight
}

func newFakeSitePreflightRepo() *fakeSitePreflightRepo {
	return &fakeSitePreflightRepo{records: make(map[string]AgentSitePreflight)}
}

func preflightKey(gatewayID, hostID uint, kind string) string {
	return string(rune(gatewayID)) + "/" + string(rune(hostID)) + "/" + kind
}

func (r *fakeSitePreflightRepo) UpsertSitePreflight(_ context.Context, record *AgentSitePreflight) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records[preflightKey(record.GatewayID, record.HostID, record.Kind)] = *record
	return nil
}

func (r *fakeSitePreflightRepo) ListSitePreflightsByGateway(_ context.Context, gatewayID uint) ([]AgentSitePreflight, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]AgentSitePreflight, 0)
	for _, rec := range r.records {
		if rec.GatewayID == gatewayID {
			out = append(out, rec)
		}
	}
	return out, nil
}

func (r *fakeSitePreflightRepo) ListDesktopPreflights(_ context.Context) ([]AgentSitePreflight, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]AgentSitePreflight, 0)
	for _, rec := range r.records {
		if rec.Kind == SitePreflightKindDesktop {
			out = append(out, rec)
		}
	}
	return out, nil
}

func (r *fakeSitePreflightRepo) DeleteSitePreflightsByGateway(_ context.Context, gatewayID uint) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, rec := range r.records {
		if rec.GatewayID == gatewayID {
			delete(r.records, k)
		}
	}
	return nil
}

func (r *fakeSitePreflightRepo) DeleteSitePreflightsByHost(_ context.Context, hostID uint) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, rec := range r.records {
		if rec.HostID == hostID {
			delete(r.records, k)
		}
	}
	return nil
}

type preflightTestGatewayRepo struct {
	AgentSiteGatewayRepo
	gateways map[uint]AgentSiteGateway
	task     *AgentSiteTask
}

func (r *preflightTestGatewayRepo) ListGateways(_ context.Context) ([]AgentSiteGateway, error) {
	out := make([]AgentSiteGateway, 0, len(r.gateways))
	for _, gw := range r.gateways {
		out = append(out, gw)
	}
	return out, nil
}

func (r *preflightTestGatewayRepo) GetGateway(_ context.Context, id uint) (*AgentSiteGateway, error) {
	gw, ok := r.gateways[id]
	if !ok {
		return nil, ErrSiteGatewayNotFound
	}
	copyGw := gw
	return &copyGw, nil
}

func (r *preflightTestGatewayRepo) CountGatewayHosts(_ context.Context, _ uint) (int64, error) {
	return 1, nil
}

func (r *preflightTestGatewayRepo) SetGatewayEnabled(_ context.Context, id uint, enabled bool) error {
	gw := r.gateways[id]
	gw.Enabled = enabled
	r.gateways[id] = gw
	return nil
}

func (r *preflightTestGatewayRepo) CreateSiteTask(_ context.Context, task *AgentSiteTask) error {
	task.ID = 1
	copyTask := *task
	if r.task != nil {
		copyTask.Status = r.task.Status
		copyTask.Error = r.task.Error
	}
	r.task = &copyTask
	return nil
}

func (r *preflightTestGatewayRepo) GetSiteTask(_ context.Context, _ uint) (*AgentSiteTask, error) {
	copyTask := *r.task
	return &copyTask, nil
}

func (r *preflightTestGatewayRepo) SetSelfHost(_ context.Context, gatewayID, hostID uint) (uint, error) {
	gw := r.gateways[gatewayID]
	var prev uint
	if gw.SelfHostID != nil {
		prev = *gw.SelfHostID
	}
	if hostID == 0 {
		gw.SelfHostID = nil
	} else {
		id := hostID
		gw.SelfHostID = &id
	}
	r.gateways[gatewayID] = gw
	return prev, nil
}

type preflightTestHostRepo struct {
	HostRepo
	hosts map[uint]*Host
}

func (r *preflightTestHostRepo) GetByID(_ context.Context, id uint) (*Host, error) {
	h, ok := r.hosts[id]
	if !ok {
		return nil, errors.New("not found")
	}
	copyH := *h
	return &copyH, nil
}

func TestTruncateSitePreflightMessage(t *testing.T) {
	long := strings.Repeat("错", 500)
	got := truncateSitePreflightMessage("  " + long + "  ")
	if utf8.RuneCountInString(got) != sitePreflightMessageMaxRunes+1 || !strings.HasSuffix(got, "…") {
		t.Fatalf("unexpected truncated rune count %d: %q", utf8.RuneCountInString(got), got)
	}
}

func TestRunSiteGatewayPreflightPersistsAndClearsOnLifecycleChanges(t *testing.T) {
	now := time.Now()
	selfHostID := uint(9)
	gwRepo := &preflightTestGatewayRepo{
		gateways: map[uint]AgentSiteGateway{
			3: {ID: 3, Name: "zhxf-93", URL: "https://10.42.188.93:18443", Enabled: true, LastSeenAt: &now, SelfHostID: &selfHostID},
		},
		task: &AgentSiteTask{Status: siteTaskDone},
	}
	hostRepo := &preflightTestHostRepo{
		hosts: map[uint]*Host{
			9:   {Model: gorm.Model{ID: 9}, Name: "gw-self", IP: "10.42.188.93", OSType: OSTypeWindows, DesktopEnabled: true},
			101: {Model: gorm.Model{ID: 101}, Name: "zhxf-152", IP: "10.42.188.152", OSType: OSTypeLinux, AgentSiteGatewayID: 3},
		},
	}
	preflightRepo := newFakeSitePreflightRepo()
	uc := &AgentUseCase{hostRepo: hostRepo}
	uc.SetSiteGatewayRepo(gwRepo)
	uc.SetSiteGatewayPreflightRepo(preflightRepo)

	// 1. Maintenance preflight pass -> persisted
	if err := uc.RunSiteGatewayPreflight(context.Background(), 101); err != nil {
		t.Fatalf("RunSiteGatewayPreflight() error = %v", err)
	}
	mapped, err := uc.SiteGatewayHostPreflights(context.Background(), 3)
	if err != nil {
		t.Fatalf("SiteGatewayHostPreflights() error = %v", err)
	}
	got := mapped[101][SitePreflightKindMaintenance]
	if got == nil || got.Status != SitePreflightStatusPassed || got.CheckedAt.IsZero() {
		t.Fatalf("expected persisted passed maintenance preflight, got %+v", got)
	}

	// 2. Maintenance preflight fail -> overwrites record with failure message
	gwRepo.task = &AgentSiteTask{Status: siteTaskFailed, Error: "请在网关配置目标主机的 SSH known_hosts"}
	if err := uc.RunSiteGatewayPreflight(context.Background(), 101); err == nil {
		t.Fatal("expected maintenance preflight failure")
	}
	mapped, _ = uc.SiteGatewayHostPreflights(context.Background(), 3)
	got = mapped[101][SitePreflightKindMaintenance]
	if got == nil || got.Status != SitePreflightStatusFailed || !strings.Contains(got.Message, "known_hosts") {
		t.Fatalf("expected persisted failed maintenance preflight, got %+v", got)
	}

	// 3. Self desktop preflight hydrated into ListSiteGateways
	saveSitePreflightRecord(context.Background(), preflightRepo, 3, 9, SitePreflightKindDesktop, SitePreflightStatusPassed, "经 zhxf-93 访问 RDP 端口成功")
	views, err := uc.ListSiteGateways(context.Background())
	if err != nil || len(views) != 1 {
		t.Fatalf("ListSiteGateways() = %+v, err = %v", views, err)
	}
	if views[0].SelfDesktopPreflight == nil || views[0].SelfDesktopPreflight.Status != SitePreflightStatusPassed {
		t.Fatalf("expected SelfDesktopPreflight hydrated, got %+v", views[0].SelfDesktopPreflight)
	}

	// 4. Unlinking self host clears previous self host's preflight
	if err := uc.SetSiteGatewaySelfHost(context.Background(), 3, 0); err != nil {
		t.Fatalf("SetSiteGatewaySelfHost(0) error = %v", err)
	}
	mapped, _ = uc.SiteGatewayHostPreflights(context.Background(), 3)
	if mapped[9] != nil {
		t.Fatalf("expected unlinked self host preflight cleared, got %+v", mapped[9])
	}

	// 5. Disabling gateway clears remaining gateway preflights
	if err := uc.EnableSiteGateway(context.Background(), 3, false); err != nil {
		t.Fatalf("EnableSiteGateway(false) error = %v", err)
	}
	mapped, _ = uc.SiteGatewayHostPreflights(context.Background(), 3)
	if len(mapped) != 0 {
		t.Fatalf("expected disabled gateway preflights cleared, got %+v", mapped)
	}
}

func TestRunSiteRDPPreflightPersistsPassAndFail(t *testing.T) {
	preflight, peer := net.Pipe()
	defer peer.Close()
	connector := &siteRDPTestConnector{stream: preflight}
	preflightRepo := newFakeSitePreflightRepo()

	uc, _ := siteDesktopUseCase(t, connector)
	uc.SetSitePreflightRepo(preflightRepo)
	hostID := uc.hostRepo.(*capabilityHostRepo).host.ID
	gatewayID := uc.hostRepo.(*capabilityHostRepo).host.AgentSiteGatewayID

	if _, err := uc.RunSiteRDPPreflight(context.Background(), hostID); err != nil {
		t.Fatalf("RunSiteRDPPreflight() pass error = %v", err)
	}
	rows, _ := preflightRepo.ListSitePreflightsByGateway(context.Background(), gatewayID)
	if len(rows) != 1 || rows[0].Kind != SitePreflightKindDesktop || rows[0].Status != SitePreflightStatusPassed {
		t.Fatalf("expected persisted passed desktop preflight, got %+v", rows)
	}

	// Failure path (desktop gateway disabled) still persists failed status
	uc.cfg.Enabled = false
	if _, err := uc.RunSiteRDPPreflight(context.Background(), hostID); err == nil {
		t.Fatal("expected failure when desktop gateway disabled")
	}
	rows, _ = preflightRepo.ListSitePreflightsByGateway(context.Background(), gatewayID)
	if len(rows) != 1 || rows[0].Status != SitePreflightStatusFailed || !strings.Contains(rows[0].Message, "平台桌面网关未就绪") {
		t.Fatalf("expected persisted failed desktop preflight, got %+v", rows)
	}
}
