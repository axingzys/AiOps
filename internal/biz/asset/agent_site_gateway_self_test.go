package asset

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/pkg/collector"
	"gorm.io/gorm"
)

type gatewaySelfHostRepo struct {
	HostRepo
	host *Host
}

func (r gatewaySelfHostRepo) GetByID(_ context.Context, id uint) (*Host, error) {
	if id != r.host.ID {
		return nil, gorm.ErrRecordNotFound
	}
	host := *r.host
	return &host, nil
}

type gatewaySelfReportRepo struct {
	AgentSiteGatewayRepo
	host      *Host
	inventory *AssetHostInventory
}

func (r *gatewaySelfReportRepo) SaveSelfReport(_ context.Context, _ *AgentSiteGateway, host *Host, inventory *AssetHostInventory, _ time.Time) error {
	r.host, r.inventory = host, inventory
	return nil
}

func TestSiteGatewaySelfReportUsesBoundHostAndOrdinaryDiskSummary(t *testing.T) {
	hostID := uint(2)
	reports := &gatewaySelfReportRepo{}
	useCase := AgentUseCase{hostRepo: gatewaySelfHostRepo{host: &Host{Model: gorm.Model{ID: hostID}, IP: "192.168.1.9"}}, siteGatewayRepo: reports}
	gateway := &AgentSiteGateway{ID: 1, SelfHostID: &hostID}
	report := SiteGatewaySelfReport{HostID: hostID + 1, Snapshot: AgentReportRequest{
		OS: "Windows", Hostname: "gateway", CPU: collector.CPUInfo{Threads: 4},
		Memory: collector.MemoryInfo{Total: 1024},
		Disk: []collector.DiskInfo{
			{Device: "C:", MountPoint: "C:", Fstype: "ntfs", Total: 200, Used: 60},
			{Device: "files:/export", MountPoint: "/share", Fstype: "nfs", Total: 1000, Used: 900},
		},
	}}
	if err := useCase.ReportSiteGatewaySelf(context.Background(), gateway, report); !errors.Is(err, ErrGatewaySelfHost) || reports.host != nil {
		t.Fatalf("different asset accepted: %v", err)
	}
	report.HostID = hostID
	if err := useCase.ReportSiteGatewaySelf(context.Background(), gateway, report); err != nil {
		t.Fatal(err)
	}
	saved := reports.host
	if saved == nil || saved.ID != hostID || saved.Status != 1 || saved.DiskTotal != 200 || saved.AgentID != "" || saved.AgentSiteGatewayID != 0 {
		t.Fatalf("unexpected self report state: %+v", saved)
	}
	if reports.inventory == nil || reports.inventory.HostID != hostID || reports.inventory.CollectedAt == nil {
		t.Fatalf("missing self inventory: %+v", reports.inventory)
	}
	inventory := reports.inventory
	for name, content := range map[string]string{
		"private IPs": inventory.PrivateIPsJSON, "public IPs": inventory.PublicIPsJSON,
		"interfaces": inventory.InterfacesJSON, "disks": inventory.DisksJSON, "config": inventory.ConfigSummaryJSON,
		"processes": inventory.TopProcessesJSON, "ports": inventory.ListeningPortsJSON,
		"watches": inventory.WatchResultsJSON, "identity": inventory.MachineIdentityJSON,
	} {
		if !json.Valid([]byte(content)) {
			t.Errorf("inventory column %s contains invalid JSON", name)
		}
	}
}

func TestSiteGatewayHeartbeatDoesNotImplyFreshLocalSnapshot(t *testing.T) {
	now := time.Now()
	stale := now.Add(-SiteGatewaySelfReportTimeout - time.Second)
	for _, c := range []struct {
		name       string
		lastReport *time.Time
		wantStatus int
		wantText   string
	}{
		{"waiting", nil, -1, "待上报"},
		{"expired", &stale, 0, "采集超时"},
		{"fresh", &now, 1, "在线"},
	} {
		t.Run(c.name, func(t *testing.T) {
			view := &HostInfoVO{}
			applySelfGatewayState(view, AgentSiteGateway{Enabled: true, LastSeenAt: &now, SelfReportAt: c.lastReport}, now)
			if !view.SelfGateway.Online || view.Status != c.wantStatus || view.StatusText != c.wantText {
				t.Fatalf("unexpected self status: %+v", view)
			}
		})
	}
}
