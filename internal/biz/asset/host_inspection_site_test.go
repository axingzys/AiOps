package asset

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/internal/conf"
	"gorm.io/gorm"
)

type fakeInspectionSiteGatewayRepo struct {
	AgentSiteGatewayRepo
	gateways map[uint]*AgentSiteGateway
	members  map[uint][]Host
}

func newFakeInspectionSiteGatewayRepo() *fakeInspectionSiteGatewayRepo {
	return &fakeInspectionSiteGatewayRepo{
		gateways: make(map[uint]*AgentSiteGateway),
		members:  make(map[uint][]Host),
	}
}

func (r *fakeInspectionSiteGatewayRepo) ListGateways(context.Context) ([]AgentSiteGateway, error) {
	out := make([]AgentSiteGateway, 0, len(r.gateways))
	for _, gw := range r.gateways {
		if gw != nil {
			out = append(out, *gw)
		}
	}
	return out, nil
}

func (r *fakeInspectionSiteGatewayRepo) GetGateway(_ context.Context, id uint) (*AgentSiteGateway, error) {
	gw, ok := r.gateways[id]
	if !ok || gw == nil {
		return nil, gorm.ErrRecordNotFound
	}
	cp := *gw
	return &cp, nil
}

func (r *fakeInspectionSiteGatewayRepo) ListGatewayHosts(_ context.Context, gwID uint) ([]Host, error) {
	return append([]Host(nil), r.members[gwID]...), nil
}

func TestResolveSiteGatewayInspectionTargets(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.Local)
	recent := now.Add(-10 * time.Second)
	stale := now.Add(-10 * time.Minute)
	selfID := uint(102)

	gwRepo := newFakeInspectionSiteGatewayRepo()
	gwRepo.gateways[3] = &AgentSiteGateway{ID: 3, Name: "zhxf-93", Enabled: true, LastSeenAt: &recent, SelfHostID: &selfID}
	gwRepo.gateways[4] = &AgentSiteGateway{ID: 4, Name: "offline-gw", Enabled: true, LastSeenAt: &stale}
	gwRepo.gateways[5] = &AgentSiteGateway{ID: 5, Name: "disabled-gw", Enabled: false}
	gwRepo.members[3] = []Host{
		{Model: gorm.Model{ID: 103}, Name: "zh-1", IP: "10.42.188.95", AgentSiteGatewayID: 3},
		{Model: gorm.Model{ID: 104}, Name: "zh-2", IP: "10.42.188.94", AgentSiteGatewayID: 3},
	}
	gwRepo.members[4] = []Host{
		{Model: gorm.Model{ID: 201}, Name: "off-1", IP: "10.50.0.1", AgentSiteGatewayID: 4},
	}

	hostRepo := newFakeScheduleHostRepo()
	hostRepo.hosts[102] = &Host{Model: gorm.Model{ID: 102}, Name: "zhxf-gw", IP: "10.42.188.93"}
	hostRepo.hosts[103] = &Host{Model: gorm.Model{ID: 103}, Name: "zh-1", IP: "10.42.188.95", AgentSiteGatewayID: 3}
	hostRepo.hosts[104] = &Host{Model: gorm.Model{ID: 104}, Name: "zh-2", IP: "10.42.188.94", AgentSiteGatewayID: 3}
	hostRepo.hosts[201] = &Host{Model: gorm.Model{ID: 201}, Name: "off-1", IP: "10.50.0.1", AgentSiteGatewayID: 4}

	res, err := resolveSiteGatewayInspectionTargets(context.Background(), gwRepo, hostRepo, []uint{3}, true, now)
	if err != nil {
		t.Fatalf("resolveSiteGatewayInspectionTargets() error = %v", err)
	}
	if len(res.HostIDs) != 3 || res.HostIDs[0] != 102 || res.HostIDs[1] != 103 || res.HostIDs[2] != 104 {
		t.Fatalf("HostIDs = %v, want [102 103 104]", res.HostIDs)
	}
	if len(res.OfflineWarnings) != 0 {
		t.Fatalf("OfflineWarnings = %v, want empty for online gateway", res.OfflineWarnings)
	}
	if res.HostBindings[102].Role != HostInspectionSiteGatewayRoleSelf || res.HostBindings[103].Role != HostInspectionSiteGatewayRoleMember {
		t.Fatalf("HostBindings = %+v, want self for 102 and member for 103", res.HostBindings)
	}

	withoutSelf, err := resolveSiteGatewayInspectionTargets(context.Background(), gwRepo, hostRepo, []uint{3}, false, now)
	if err != nil {
		t.Fatalf("withoutSelf error = %v", err)
	}
	if len(withoutSelf.HostIDs) != 2 || withoutSelf.HostIDs[0] != 103 || withoutSelf.HostIDs[1] != 104 {
		t.Fatalf("withoutSelf HostIDs = %v, want [103 104]", withoutSelf.HostIDs)
	}

	offlineRes, err := resolveSiteGatewayInspectionTargets(context.Background(), gwRepo, hostRepo, []uint{4, 5, 999}, true, now)
	if err != nil {
		t.Fatalf("offline resolve error = %v", err)
	}
	if len(offlineRes.HostIDs) != 1 || offlineRes.HostIDs[0] != 201 {
		t.Fatalf("offline HostIDs = %v, want [201] (warn only, proceed normally)", offlineRes.HostIDs)
	}
	if len(offlineRes.OfflineWarnings) != 2 {
		t.Fatalf("OfflineWarnings = %v, want 2 warnings (offline + disabled)", offlineRes.OfflineWarnings)
	}
	if len(offlineRes.MissingGateways) != 1 || offlineRes.MissingGateways[0] != 999 {
		t.Fatalf("MissingGateways = %v, want [999]", offlineRes.MissingGateways)
	}
}

func TestSiteBatchInspectionAndExportGrouping(t *testing.T) {
	now := time.Now()
	selfID := uint(102)
	gwRepo := newFakeInspectionSiteGatewayRepo()
	gwRepo.gateways[3] = &AgentSiteGateway{ID: 3, Name: "zhxf-93", Enabled: true, LastSeenAt: &now, SelfHostID: &selfID}

	hostRepo := newFakeScheduleHostRepo()
	selfHost := &Host{Model: gorm.Model{ID: 102}, Name: "zhxf-gw", IP: "10.42.188.93", OSType: OSTypeWindows}
	memberHost := &Host{Model: gorm.Model{ID: 103}, Name: "zh-1", IP: "10.42.188.95", OSType: OSTypeLinux, AgentSiteGatewayID: 3}
	hostRepo.hosts[102] = selfHost
	hostRepo.hosts[103] = memberHost

	repo := newFakeScheduleInspectionRepo()
	inspectionUC := NewHostInspectionUseCase(repo, hostRepo, nil, nil, nil, conf.HostInspectionConfig{}, conf.AgentConfig{})
	inspectionUC.monitorProvider = &inspectionMonitorTestProvider{}
	inspectionUC.SetSiteGatewayRepo(gwRepo)

	batchVO, err := inspectionUC.CreateBatchInspection(context.Background(), []*Host{selfHost, memberHost}, 0, BatchRunHostInspectionRequest{
		SiteGatewayIDs: []uint{3},
		Mode:           HostInspectionModeQuick,
		MetricWindow:   "1h",
		Concurrency:    2,
		Remark:         "站点巡检：zhxf-93",
	}, HostInspectionOperator{ID: 1, Username: "admin"})
	if err != nil {
		t.Fatalf("CreateBatchInspection() error = %v", err)
	}
	if batchVO.BatchName != "站点巡检：zhxf-93" {
		t.Fatalf("BatchName = %q, want 站点巡检：zhxf-93", batchVO.BatchName)
	}
	if len(batchVO.SiteGatewayNames) != 1 || batchVO.SiteGatewayNames[0] != "zhxf-93" {
		t.Fatalf("SiteGatewayNames = %v, want [zhxf-93]", batchVO.SiteGatewayNames)
	}
	if len(batchVO.Items) != 2 {
		t.Fatalf("Items len = %d, want 2", len(batchVO.Items))
	}
	if batchVO.Items[0].SiteGatewayName != "zhxf-93" || batchVO.Items[0].SiteGatewayRole != HostInspectionSiteGatewayRoleSelf {
		t.Fatalf("item[0] gateway = %+v, want zhxf-93/self", batchVO.Items[0])
	}
	if batchVO.Items[1].SiteGatewayName != "zhxf-93" || batchVO.Items[1].SiteGatewayRole != HostInspectionSiteGatewayRoleMember {
		t.Fatalf("item[1] gateway = %+v, want zhxf-93/member", batchVO.Items[1])
	}

	hostTable := inspectionBatchHostTable(batchVO)
	if len(hostTable.Headers) < 2 || hostTable.Headers[1] != "站点网关" {
		t.Fatalf("HostTable headers = %v, want 站点网关 at index 1", hostTable.Headers)
	}
	if hostTable.Rows[0][1] != "zhxf-93（本机）" || hostTable.Rows[1][1] != "zhxf-93" {
		t.Fatalf("HostTable site column = [%q, %q], want [zhxf-93（本机）, zhxf-93]", hostTable.Rows[0][1], hostTable.Rows[1][1])
	}

	groupTable := buildBatchGroupTable(batchVO.Items, map[uint]*HostInspectionReport{})
	if groupTable.Title != "按站点网关健康统计" || groupTable.Headers[0] != "站点网关" {
		t.Fatalf("GroupTable = title=%q headers=%v, want 按站点网关健康统计 / 站点网关", groupTable.Title, groupTable.Headers)
	}
	if len(groupTable.Rows) != 1 || groupTable.Rows[0][0] != "zhxf-93" || groupTable.Rows[0][1] != "2" {
		t.Fatalf("GroupTable rows = %v, want [[zhxf-93 2 ...]]", groupTable.Rows)
	}

	directBatch := &HostInspectionBatchVO{
		Items: []*HostInspectionBatchItemVO{
			{HostID: 1, HostName: "direct-1", HostIP: "10.0.0.1", Status: HostInspectionStatusSuccess},
		},
	}
	directHostTable := inspectionBatchHostTable(directBatch)
	if len(directHostTable.Headers) >= 2 && directHostTable.Headers[1] == "站点网关" {
		t.Fatalf("direct batch should not include 站点网关 column: %v", directHostTable.Headers)
	}
	directGroupTable := buildBatchGroupTable(directBatch.Items, map[uint]*HostInspectionReport{})
	if directGroupTable.Title != "按业务分组健康统计" || directGroupTable.Headers[0] != "业务分组" {
		t.Fatalf("direct GroupTable = title=%q headers=%v, want 按业务分组健康统计", directGroupTable.Title, directGroupTable.Headers)
	}

	summary, err := inspectionUC.BuildBatchSummary(context.Background(), batchVO.ID)
	if err != nil {
		t.Fatalf("BuildBatchSummary() error = %v", err)
	}
	if len(summary.SiteGatewayNames) != 1 || summary.SiteGatewayNames[0] != "zhxf-93" {
		t.Fatalf("summary.SiteGatewayNames = %v, want [zhxf-93]", summary.SiteGatewayNames)
	}

	schedSubject := buildHostInspectionScheduleEmailSubject(
		&HostInspectionSchedule{Name: "每日巡检"},
		&HostInspectionBatch{BatchNo: "HIB-1", BatchName: "站点巡检：zhxf-93"},
	)
	if !strings.Contains(schedSubject, "zhxf-93") {
		t.Fatalf("schedule email subject = %q, want site name zhxf-93", schedSubject)
	}

	// Mark batch terminal and verify EmailBatch includes site name in default subject and body.
	rawBatch := repo.batches[batchVO.ID]
	rawBatch.Status = HostInspectionStatusSuccess
	dispatcher := &fakeScheduleAlertDispatcher{}
	emailUC := NewHostInspectionEmailUseCase(inspectionUC, dispatcher)
	if _, err := emailUC.EmailBatch(context.Background(), batchVO.ID, HostInspectionEmailRequest{
		ChannelIDs: []uint{1},
		Format:     "docx",
	}); err != nil {
		t.Fatalf("EmailBatch() error = %v", err)
	}
	if !strings.Contains(dispatcher.message.SubjectText, "（zhxf-93）") {
		t.Fatalf("EmailBatch subject = %q, want （zhxf-93）", dispatcher.message.SubjectText)
	}
	if !strings.Contains(dispatcher.message.Message, "站点网关：zhxf-93") {
		t.Fatalf("EmailBatch body = %q, want 站点网关：zhxf-93", dispatcher.message.Message)
	}
}

func TestSiteGatewayScheduleDynamicResolutionAndAuthorization(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.Local)
	selfID := uint(102)
	gwRepo := newFakeInspectionSiteGatewayRepo()
	gwRepo.gateways[3] = &AgentSiteGateway{ID: 3, Name: "zhxf-93", Enabled: true, LastSeenAt: &now, SelfHostID: &selfID}
	gwRepo.members[3] = []Host{
		{Model: gorm.Model{ID: 103}, Name: "zh-1", IP: "10.42.188.95", AgentSiteGatewayID: 3},
	}

	hostRepo := newFakeScheduleHostRepo()
	hostRepo.hosts[102] = &Host{Model: gorm.Model{ID: 102}, Name: "zhxf-gw", IP: "10.42.188.93", OSType: OSTypeWindows}
	hostRepo.hosts[103] = &Host{Model: gorm.Model{ID: 103}, Name: "zh-1", IP: "10.42.188.95", OSType: OSTypeLinux, AgentSiteGatewayID: 3}

	repo := newFakeScheduleInspectionRepo()
	inspectionUC := NewHostInspectionUseCase(repo, hostRepo, nil, nil, nil, conf.HostInspectionConfig{}, conf.AgentConfig{})
	inspectionUC.monitorProvider = &inspectionMonitorTestProvider{}
	inspectionUC.SetSiteGatewayRepo(gwRepo)
	scheduleUC := NewHostInspectionScheduleUseCase(repo, hostRepo, inspectionUC, conf.HostInspectionConfig{}, nil)
	scheduleUC.SetSiteGatewayRepo(gwRepo)
	scheduleUC.now = func() time.Time { return now }

	vo, err := scheduleUC.CreateSchedule(context.Background(), HostInspectionScheduleRequest{
		Name:           "珠海消防每日巡检",
		Enabled:        true,
		TargetType:     HostInspectionScheduleTargetSiteGateways,
		SiteGatewayIDs: []uint{3},
		MetricWindow:   "7d",
		Concurrency:    3,
		ScheduleType:   HostInspectionScheduleTypeDaily,
		ScheduleTime:   "02:00",
	}, HostInspectionOperator{ID: 10, Username: "ops"})
	if err != nil {
		t.Fatalf("CreateSchedule() error = %v", err)
	}
	if vo.TargetType != HostInspectionScheduleTargetSiteGateways || vo.HostCount != 2 {
		t.Fatalf("created vo = %+v, want site_gateways with 2 hosts", vo)
	}
	if len(vo.SiteGatewayNames) != 1 || vo.SiteGatewayNames[0] != "zhxf-93" {
		t.Fatalf("SiteGatewayNames = %v, want [zhxf-93]", vo.SiteGatewayNames)
	}

	// Dynamically add a new member host (104) and an unauthorized member host (105).
	hostRepo.hosts[104] = &Host{Model: gorm.Model{ID: 104}, Name: "zh-2", IP: "10.42.188.94", OSType: OSTypeLinux, AgentSiteGatewayID: 3}
	hostRepo.hosts[105] = &Host{Model: gorm.Model{ID: 105}, Name: "zh-3", IP: "10.42.188.90", OSType: OSTypeLinux, AgentSiteGatewayID: 3}
	gwRepo.members[3] = append(gwRepo.members[3],
		Host{Model: gorm.Model{ID: 104}, Name: "zh-2", IP: "10.42.188.94", AgentSiteGatewayID: 3},
		Host{Model: gorm.Model{ID: 105}, Name: "zh-3", IP: "10.42.188.90", AgentSiteGatewayID: 3},
	)
	scheduleUC.authorizeHost = func(_ context.Context, _ uint, hostID uint) bool {
		return hostID != 105
	}

	refreshed, err := scheduleUC.GetSchedule(context.Background(), vo.ID, 10)
	if err != nil {
		t.Fatalf("GetSchedule() error = %v", err)
	}
	if refreshed.HostCount != 4 {
		t.Fatalf("refreshed live HostCount = %d, want 4", refreshed.HostCount)
	}

	batchVO, err := scheduleUC.RunScheduleNow(context.Background(), vo.ID, HostInspectionOperator{ID: 10, Username: "ops"})
	if err != nil {
		t.Fatalf("RunScheduleNow() error = %v", err)
	}
	if batchVO.TotalHosts != 3 || batchVO.SkippedCount != 1 {
		t.Fatalf("RunScheduleNow() total=%d skipped=%d, want total=3 skipped=1", batchVO.TotalHosts, batchVO.SkippedCount)
	}

	// Grow the site past 10 hosts and verify 7d window automatically downgrades to 24h on execution.
	scheduleUC.authorizeHost = nil
	for id := uint(110); id < 120; id++ {
		h := Host{Model: gorm.Model{ID: id}, Name: "zh-extra", IP: "10.42.188.200", OSType: OSTypeLinux, AgentSiteGatewayID: 3}
		hostRepo.hosts[id] = &h
		gwRepo.members[3] = append(gwRepo.members[3], h)
	}
	// Mark previous batch terminal so overlap guard allows new run.
	repo.batches[batchVO.ID].Status = HostInspectionStatusSuccess
	largeBatch, err := scheduleUC.RunScheduleNow(context.Background(), vo.ID, HostInspectionOperator{ID: 10, Username: "ops"})
	if err != nil {
		t.Fatalf("RunScheduleNow(large site) error = %v", err)
	}
	if largeBatch.MetricWindow != "24h" {
		t.Fatalf("large site MetricWindow = %q, want auto-downgraded 24h", largeBatch.MetricWindow)
	}
}
