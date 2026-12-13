package asset

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ydcloud-dy/opshub/internal/conf"
	"gorm.io/gorm"
)

type memoryAssetGroupRepo struct {
	AssetGroupRepo
	nextID       uint
	groups       []*AssetGroup
	lastDeleted  uint
	lastRelocate AssetGroupDeleteOptions
}

func (r *memoryAssetGroupRepo) GetAll(context.Context) ([]*AssetGroup, error) {
	out := make([]*AssetGroup, 0, len(r.groups))
	for _, g := range r.groups {
		cp := *g
		out = append(out, &cp)
	}
	return out, nil
}

func (r *memoryAssetGroupRepo) GetByID(_ context.Context, id uint) (*AssetGroup, error) {
	for _, g := range r.groups {
		if g.ID == id {
			cp := *g
			return &cp, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (r *memoryAssetGroupRepo) Create(_ context.Context, group *AssetGroup) error {
	r.nextID++
	group.ID = r.nextID
	cp := *group
	r.groups = append(r.groups, &cp)
	return nil
}

func (r *memoryAssetGroupRepo) Update(_ context.Context, group *AssetGroup) error {
	for idx, g := range r.groups {
		if g.ID == group.ID {
			cp := *group
			r.groups[idx] = &cp
			return nil
		}
	}
	return gorm.ErrRecordNotFound
}

func (r *memoryAssetGroupRepo) ReorderSiblings(_ context.Context, movedID, newParentID uint, orderedIDs []uint) error {
	sortByID := make(map[uint]int, len(orderedIDs))
	for idx, id := range orderedIDs {
		sortByID[id] = (idx + 1) * 10
	}
	for _, g := range r.groups {
		if g.ID == movedID {
			g.ParentID = newParentID
		}
		if s, ok := sortByID[g.ID]; ok {
			g.Sort = s
		}
	}
	return nil
}

func (r *memoryAssetGroupRepo) DeleteWithOptions(_ context.Context, id uint, opts AssetGroupDeleteOptions) error {
	r.lastDeleted = id
	r.lastRelocate = opts
	return nil
}

func TestAssetGroupCreateAutoGeneratesUniqueCodeAndBlocksDuplicateSiblings(t *testing.T) {
	ctx := context.Background()
	repo := &memoryAssetGroupRepo{}
	uc := NewAssetGroupUseCase(repo)

	zh := &AssetGroup{Name: "珠海消防"}
	if err := uc.Create(ctx, zh); err != nil {
		t.Fatalf("Create(珠海消防) error = %v", err)
	}
	if !strings.HasPrefix(zh.Code, "grp-") || zh.Status != 1 {
		t.Fatalf("expected auto-generated grp-* code and status=1, got code=%q status=%d", zh.Code, zh.Status)
	}

	// Duplicate name at root is rejected.
	if err := uc.Create(ctx, &AssetGroup{Name: "珠海消防"}); !errors.Is(err, ErrAssetGroupDuplicateName) {
		t.Fatalf("duplicate sibling error = %v, want ErrAssetGroupDuplicateName", err)
	}

	// Same name under a child parent is allowed and receives a distinct auto code.
	child := &AssetGroup{Name: "珠海消防", ParentID: zh.ID}
	if err := uc.Create(ctx, child); err != nil {
		t.Fatalf("Create(child) error = %v", err)
	}
	if child.Code == "" || child.Code == zh.Code {
		t.Fatalf("expected unique child code, got parent=%q child=%q", zh.Code, child.Code)
	}

	// ASCII names derive readable slug codes and deduplicate on collision.
	cloudA := &AssetGroup{Name: "Public Cloud"}
	if err := uc.Create(ctx, cloudA); err != nil || cloudA.Code != "public-cloud" {
		t.Fatalf("Create(Public Cloud) code=%q err=%v", cloudA.Code, err)
	}
	cloudB := &AssetGroup{Name: "Public Cloud", ParentID: zh.ID}
	if err := uc.Create(ctx, cloudB); err != nil || cloudB.Code != "public-cloud-2" {
		t.Fatalf("Create(second Public Cloud) code=%q err=%v", cloudB.Code, err)
	}
}

func TestAssetGroupUpdateAllowsRootDemotionPreservesCodeAndPreventsCycles(t *testing.T) {
	ctx := context.Background()
	repo := &memoryAssetGroupRepo{}
	uc := NewAssetGroupUseCase(repo)

	a := &AssetGroup{Name: "A机柜", Code: "rack-a"}
	b := &AssetGroup{Name: "B机柜"}
	_ = uc.Create(ctx, a)
	_ = uc.Create(ctx, b)
	c := &AssetGroup{Name: "ESXi-81", ParentID: b.ID}
	_ = uc.Create(ctx, c)

	// Demoting a root group (A机柜) under another root group (B机柜) succeeds and preserves Code when omitted.
	if err := uc.Update(ctx, &AssetGroup{Model: gorm.Model{ID: a.ID}, Name: "A机柜", ParentID: b.ID, Status: 1}); err != nil {
		t.Fatalf("demoting root group failed: %v", err)
	}
	updatedA, _ := repo.GetByID(ctx, a.ID)
	if updatedA.ParentID != b.ID || updatedA.Code != "rack-a" {
		t.Fatalf("updatedA = %+v, want parent=%d code=rack-a", updatedA, b.ID)
	}

	// Moving B机柜 under its own child ESXi-81 is rejected as a cycle.
	if err := uc.Update(ctx, &AssetGroup{Model: gorm.Model{ID: b.ID}, Name: "B机柜", ParentID: c.ID, Status: 1}); !errors.Is(err, ErrAssetGroupCycle) {
		t.Fatalf("cycle update error = %v, want ErrAssetGroupCycle", err)
	}
}

func TestAssetGroupReorderAndSafeDeleteOptions(t *testing.T) {
	ctx := context.Background()
	repo := &memoryAssetGroupRepo{}
	uc := NewAssetGroupUseCase(repo)

	g1 := &AssetGroup{Name: "A机柜"}
	g2 := &AssetGroup{Name: "B机柜"}
	g3 := &AssetGroup{Name: "珠海消防"}
	_ = uc.Create(ctx, g1)
	_ = uc.Create(ctx, g2)
	_ = uc.Create(ctx, g3)

	if err := uc.Reorder(ctx, AssetGroupReorderRequest{
		ID:                g3.ID,
		ParentID:          0,
		OrderedSiblingIDs: []uint{g3.ID, g1.ID, g2.ID},
	}); err != nil {
		t.Fatalf("Reorder() error = %v", err)
	}
	reordered3, _ := repo.GetByID(ctx, g3.ID)
	reordered1, _ := repo.GetByID(ctx, g1.ID)
	if reordered3.Sort >= reordered1.Sort {
		t.Fatalf("expected g3 sort (%d) < g1 sort (%d)", reordered3.Sort, reordered1.Sort)
	}

	if err := uc.DeleteWithOptions(ctx, g1.ID, AssetGroupDeleteOptions{RelocateHosts: true, TargetGroupID: g1.ID}); !errors.Is(err, ErrInvalidTargetAssetGroup) {
		t.Fatalf("self-relocate delete error = %v, want ErrInvalidTargetAssetGroup", err)
	}
	if err := uc.DeleteWithOptions(ctx, g1.ID, AssetGroupDeleteOptions{RelocateHosts: true, TargetGroupID: 0}); err != nil {
		t.Fatalf("DeleteWithOptions(ungrouped) error = %v", err)
	}
	if repo.lastDeleted != g1.ID || !repo.lastRelocate.RelocateHosts || repo.lastRelocate.TargetGroupID != 0 {
		t.Fatalf("unexpected delete call: id=%d opts=%+v", repo.lastDeleted, repo.lastRelocate)
	}
}

func TestExcelGroupResolverMatchesCodePathAndUniqueName(t *testing.T) {
	groups := []*AssetGroup{
		{Model: gorm.Model{ID: 1}, Name: "A机柜", Code: "rack-a"},
		{Model: gorm.Model{ID: 2}, Name: "B机柜", Code: "rack-b"},
		{Model: gorm.Model{ID: 3}, Name: "192.168.169.81", Code: "esxi-81", ParentID: 2},
		{Model: gorm.Model{ID: 4}, Name: "数据库", Code: "db-a", ParentID: 1},
		{Model: gorm.Model{ID: 5}, Name: "数据库", Code: "db-b", ParentID: 2},
		{Model: gorm.Model{ID: 6}, Name: "珠海消防", Code: "grp-zhxf"},
	}
	resolver := newExcelGroupResolver(groups)

	if id, err := resolver.Resolve("esxi-81"); err != nil || id != 3 {
		t.Fatalf("Resolve(code) = (%d, %v), want 3", id, err)
	}
	if id, err := resolver.Resolve("珠海消防"); err != nil || id != 6 {
		t.Fatalf("Resolve(unique name) = (%d, %v), want 6", id, err)
	}
	if id, err := resolver.Resolve("B机柜 / 192.168.169.81"); err != nil || id != 3 {
		t.Fatalf("Resolve(path) = (%d, %v), want 3", id, err)
	}
	if id, err := resolver.Resolve("A机柜/数据库"); err != nil || id != 4 {
		t.Fatalf("Resolve(disambiguated path) = (%d, %v), want 4", id, err)
	}
	if _, err := resolver.Resolve("数据库"); err == nil || !strings.Contains(err.Error(), "重复") {
		t.Fatalf("Resolve(ambiguous name) error = %v, want ambiguity message", err)
	}
}

type batchMoveHostStubRepo struct {
	HostRepo
	hosts map[uint]*Host
}

func (r *batchMoveHostStubRepo) GetByID(_ context.Context, id uint) (*Host, error) {
	if h, ok := r.hosts[id]; ok {
		cp := *h
		return &cp, nil
	}
	return nil, gorm.ErrRecordNotFound
}

func (r *batchMoveHostStubRepo) UpdateFields(_ context.Context, host *Host, _ ...string) error {
	h, ok := r.hosts[host.ID]
	if !ok {
		return gorm.ErrRecordNotFound
	}
	*h = *host
	return nil
}

func (r *batchMoveHostStubRepo) CreateOrUpdate(_ context.Context, host *Host) error {
	var maxID uint
	for id := range r.hosts {
		if id > maxID {
			maxID = id
		}
	}
	host.ID = maxID + 1
	cp := *host
	r.hosts[host.ID] = &cp
	return nil
}

func (r *batchMoveHostStubRepo) GetByIP(_ context.Context, ip string) (*Host, error) {
	for _, h := range r.hosts {
		if h.IP == ip {
			cp := *h
			return &cp, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (r *batchMoveHostStubRepo) GetByGroupID(_ context.Context, groupID uint) ([]*Host, error) {
	var out []*Host
	for _, h := range r.hosts {
		if h.GroupID == groupID {
			cp := *h
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *batchMoveHostStubRepo) List(_ context.Context, _ HostListQuery) ([]*Host, int64, error) {
	out := make([]*Host, 0, len(r.hosts))
	for _, h := range r.hosts {
		cp := *h
		out = append(out, &cp)
	}
	return out, int64(len(out)), nil
}

func TestHostUseCaseBatchMoveGroupAndInspectionSubtreeFilter(t *testing.T) {
	ctx := context.Background()
	groupRepo := &memoryAssetGroupRepo{
		groups: []*AssetGroup{
			{Model: gorm.Model{ID: 10}, Name: "B机柜"},
			{Model: gorm.Model{ID: 11}, Name: "192.168.169.81", ParentID: 10},
		},
	}
	h1 := &Host{Model: gorm.Model{ID: 101}, Name: "h1"}
	h2 := &Host{Model: gorm.Model{ID: 102}, Name: "h2"}
	hostRepo := &batchMoveHostStubRepo{hosts: map[uint]*Host{101: h1, 102: h2}}
	hostUC := NewHostUseCase(hostRepo, nil, groupRepo, nil, nil, nil, conf.PrometheusConfig{}, nil)

	if err := hostUC.BatchMoveGroup(ctx, []uint{101, 102}, 11); err != nil {
		t.Fatalf("BatchMoveGroup(11) error = %v", err)
	}
	if h1.GroupID != 11 || h2.GroupID != 11 {
		t.Fatalf("hosts groupIDs = (%d, %d), want (11, 11)", h1.GroupID, h2.GroupID)
	}
	// Moving back to ungrouped (groupId = 0) works cleanly.
	if err := hostUC.BatchMoveGroup(ctx, []uint{101}, 0); err != nil || h1.GroupID != 0 {
		t.Fatalf("BatchMoveGroup(0) err=%v groupID=%d", err, h1.GroupID)
	}

	// HostInspectionUseCase.ListReports expands parent group 10 to [10, 11].
	var capturedQuery HostInspectionReportQuery
	inspRepo := &capturingReportQueryRepo{onList: func(q HostInspectionReportQuery) { capturedQuery = q }}
	inspUC := NewHostInspectionUseCase(inspRepo, hostRepo, groupRepo, nil, hostUC, conf.HostInspectionConfig{}, conf.AgentConfig{})
	_, _, err := inspUC.ListReports(ctx, HostInspectionReportQuery{GroupID: 10})
	if err != nil {
		t.Fatalf("ListReports() error = %v", err)
	}
	if !reflect.DeepEqual(capturedQuery.GroupIDs, []uint{10, 11}) {
		t.Fatalf("expanded GroupIDs = %v, want [10 11]", capturedQuery.GroupIDs)
	}
}

type capturingReportQueryRepo struct {
	HostInspectionRepo
	onList func(HostInspectionReportQuery)
}

func (r *capturingReportQueryRepo) ListReports(_ context.Context, query HostInspectionReportQuery) ([]*HostInspectionReport, int64, error) {
	if r.onList != nil {
		r.onList(query)
	}
	return nil, 0, nil
}

func TestHypervisorTopologyConvertBatchTagsAndPerspectives(t *testing.T) {
	ctx := context.Background()
	groupRepo := &memoryAssetGroupRepo{
		nextID: 11,
		groups: []*AssetGroup{
			{Model: gorm.Model{ID: 10}, Name: "B机柜", Category: AssetGroupCategoryRack},
			{Model: gorm.Model{ID: 11}, Name: "192.168.169.81", Code: "esxi-81", ParentID: 10},
		},
	}
	vm1 := &Host{Model: gorm.Model{ID: 201}, Name: "vm-redis", IP: "192.168.169.82", GroupID: 11, MachineType: HostMachineTypeVirtual}
	vm2 := &Host{Model: gorm.Model{ID: 202}, Name: "vm-exam", IP: "192.168.169.83", GroupID: 11, MachineType: HostMachineTypeUnknown}
	hostRepo := &batchMoveHostStubRepo{hosts: map[uint]*Host{201: vm1, 202: vm2}}
	hostUC := NewHostUseCase(hostRepo, nil, groupRepo, nil, nil, nil, conf.PrometheusConfig{}, nil)

	// Convert legacy "192.168.169.81" sub-folder into an ESXi hypervisor inside B机柜 and bind its VMs.
	convRes, err := hostUC.ConvertGroupToHypervisor(ctx, 11, &ConvertGroupToHypervisorRequest{
		HypervisorType:         HypervisorTypeESXi,
		MoveHostsToParentGroup: true,
		DeleteSourceGroup:      true,
	})
	if err != nil {
		t.Fatalf("ConvertGroupToHypervisor() error = %v", err)
	}
	if convRes.BoundVMCount != 2 || !convRes.DeletedGroup {
		t.Fatalf("unexpected ConvertGroupToHypervisor result: %+v", convRes)
	}
	if hostRepo.hosts[201].ParentHostID != convRes.HypervisorID || hostRepo.hosts[201].GroupID != 10 {
		t.Fatalf("vm1 not bound/moved: %+v", hostRepo.hosts[201])
	}
	if hostRepo.hosts[202].MachineType != HostMachineTypeVirtual {
		t.Fatalf("vm2 machineType = %q, want virtual", hostRepo.hosts[202].MachineType)
	}

	// Batch tags: add #中间件 and #考试环境
	if err := hostUC.BatchUpdateTags(ctx, []uint{201, 202}, "add", []string{"中间件", "考试环境"}); err != nil {
		t.Fatalf("BatchUpdateTags(add) error = %v", err)
	}

	perspectives, err := hostUC.GetPerspectives(ctx, nil)
	if err != nil {
		t.Fatalf("GetPerspectives() error = %v", err)
	}
	if perspectives.Topology.HypervisorCount != 1 || perspectives.Topology.BoundVMCount != 2 {
		t.Fatalf("unexpected topology summary: %+v", perspectives.Topology)
	}
	if len(perspectives.Topology.Hypervisors) != 1 || perspectives.Topology.Hypervisors[0].VMCount != 2 {
		t.Fatalf("unexpected hypervisor item: %+v", perspectives.Topology.Hypervisors)
	}
	if len(perspectives.Tags.Items) != 2 {
		t.Fatalf("expected 2 aggregated tags, got %+v", perspectives.Tags.Items)
	}
}

type stubSiteGatewayGroupRepo struct {
	AgentSiteGatewayRepo
	gateways map[uint]*AgentSiteGateway
	nextID   uint
	members  map[uint][]uint
}

func (r *stubSiteGatewayGroupRepo) CreateGateway(_ context.Context, gw *AgentSiteGateway) error {
	r.nextID++
	gw.ID = r.nextID
	cp := *gw
	r.gateways[gw.ID] = &cp
	return nil
}

func (r *stubSiteGatewayGroupRepo) GetGateway(_ context.Context, id uint) (*AgentSiteGateway, error) {
	if gw, ok := r.gateways[id]; ok {
		cp := *gw
		return &cp, nil
	}
	return nil, gorm.ErrRecordNotFound
}

func (r *stubSiteGatewayGroupRepo) ListGateways(_ context.Context) ([]AgentSiteGateway, error) {
	out := make([]AgentSiteGateway, 0, len(r.gateways))
	for _, gw := range r.gateways {
		out = append(out, *gw)
	}
	return out, nil
}

func (r *stubSiteGatewayGroupRepo) ListGatewayHosts(_ context.Context, id uint) ([]Host, error) {
	var out []Host
	for _, hid := range r.members[id] {
		out = append(out, Host{Model: gorm.Model{ID: hid}})
	}
	return out, nil
}

func (r *stubSiteGatewayGroupRepo) UpdateGatewayMetadata(_ context.Context, id uint, name string, defaultGroupID uint) error {
	gw, ok := r.gateways[id]
	if !ok {
		return ErrSiteGatewayNotFound
	}
	gw.Name = name
	gw.DefaultGroupID = defaultGroupID
	return nil
}

func TestSiteGatewayAutoCreateDefaultGroupAndSyncHosts(t *testing.T) {
	ctx := context.Background()
	groupRepo := &memoryAssetGroupRepo{}
	groupUC := NewAssetGroupUseCase(groupRepo)

	selfHost := &Host{Model: gorm.Model{ID: 301}, Name: "zhxf-93-win", IP: "10.42.188.93", GroupID: 0}
	memberHost := &Host{Model: gorm.Model{ID: 302}, Name: "zhxf-95", IP: "10.42.188.95", GroupID: 0}
	hostRepo := &batchMoveHostStubRepo{hosts: map[uint]*Host{301: selfHost, 302: memberHost}}
	gwRepo := &stubSiteGatewayGroupRepo{
		gateways: map[uint]*AgentSiteGateway{},
		members:  map[uint][]uint{},
	}

	agentUC := &AgentUseCase{
		hostRepo:          hostRepo,
		siteGatewayRepo:   gwRepo,
		assetGroupUseCase: groupUC,
	}

	gw, _, err := agentUC.CreateSiteGatewayWithGroup(ctx, SiteGatewaySaveRequest{
		Name:            "珠海消防",
		URL:             "https://10.42.188.93:18443",
		AutoCreateGroup: true,
	})
	if err != nil {
		t.Fatalf("CreateSiteGatewayWithGroup() error = %v", err)
	}
	if gw.DefaultGroupID == 0 {
		t.Fatalf("expected auto-created DefaultGroupID, got 0")
	}
	createdGroup, _ := groupRepo.GetByID(ctx, gw.DefaultGroupID)
	if createdGroup == nil || createdGroup.Category != AssetGroupCategorySite {
		t.Fatalf("expected site category group, got %+v", createdGroup)
	}

	// Simulate selfHost + memberHost bound to gateway and sync all hosts into default group.
	selfID := uint(301)
	gwRepo.gateways[gw.ID].SelfHostID = &selfID
	gwRepo.members[gw.ID] = []uint{302}

	moved, total, err := agentUC.SyncSiteGatewayHostsToDefaultGroup(ctx, gw.ID, false, nil)
	if err != nil || moved != 2 || total != 2 {
		t.Fatalf("SyncSiteGatewayHostsToDefaultGroup() = (moved=%d, total=%d, err=%v), want (2, 2, nil)", moved, total, err)
	}
	if hostRepo.hosts[301].GroupID != gw.DefaultGroupID || hostRepo.hosts[302].GroupID != gw.DefaultGroupID {
		t.Fatalf("hosts not synced to site group: self=%d member=%d", hostRepo.hosts[301].GroupID, hostRepo.hosts[302].GroupID)
	}
}
