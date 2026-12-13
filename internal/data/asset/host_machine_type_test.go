package asset

import (
	"context"
	"strings"
	"testing"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func newDryRunHostRepo(t *testing.T, statements *[]string) *hostRepo {
	t.Helper()
	db, err := gorm.Open(mysql.New(mysql.Config{
		DSN:                       "gorm:gorm@tcp(localhost:9910)/gorm?charset=utf8&parseTime=True&loc=Local",
		SkipInitializeWithVersion: true,
	}), &gorm.Config{
		DryRun:                 true,
		DisableAutomaticPing:   true,
		SkipDefaultTransaction: true,
	})
	if err != nil {
		t.Fatalf("gorm.Open() error = %v", err)
	}
	if err := db.Callback().Query().After("gorm:query").Register("test:capture_host_machine_type_query", func(tx *gorm.DB) {
		*statements = append(*statements, tx.Statement.SQL.String())
	}); err != nil {
		t.Fatalf("register callback error = %v", err)
	}
	if err := db.Callback().Row().After("gorm:row").Register("test:capture_host_machine_type_row", func(tx *gorm.DB) {
		*statements = append(*statements, tx.Statement.SQL.String())
	}); err != nil {
		t.Fatalf("register row callback error = %v", err)
	}
	return &hostRepo{db: db}
}

func TestHostListAppliesMachineAndSourceFilters(t *testing.T) {
	statements := make([]string, 0, 2)
	repo := newDryRunHostRepo(t, &statements)
	status := 1

	_, _, err := repo.List(context.Background(), assetbiz.HostListQuery{
		Page:              2,
		PageSize:          20,
		Keyword:           "prod",
		AccessibleHostIDs: []uint{7, 8},
		Status:            &status,
		MachineType:       assetbiz.HostMachineTypeVirtual,
		OSType:            assetbiz.OSTypeWindows,
		SourceType:        assetbiz.HostSourceTypeSelf,
	})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}

	sql := strings.Join(statements, "\n")
	for _, fragment := range []string{
		"machine_type = ?", "os_type = ?", "type = ?", "id IN", "name LIKE ?",
		"self_host_id = hosts.id", "self_report_at < ?", "hosts.status) = ?",
	} {
		if !strings.Contains(sql, fragment) {
			t.Fatalf("SQL = %q, want fragment %q", sql, fragment)
		}
	}
}

func TestHostMachineTypeFacetsIgnoreActiveMachineTab(t *testing.T) {
	statements := make([]string, 0, 1)
	repo := newDryRunHostRepo(t, &statements)

	query, noRows := repo.machineTypeFacetQuery(context.Background(), assetbiz.HostListQuery{
		MachineType:       assetbiz.HostMachineTypePhysical,
		OSType:            assetbiz.OSTypeWindows,
		SourceType:        assetbiz.HostSourceTypeCloud,
		GroupIDs:          []uint{3, 4},
		AccessibleHostIDs: []uint{7, 8},
	})
	if noRows {
		t.Fatal("machineTypeFacetQuery() unexpectedly returned noRows")
	}
	result := query.Find(&[]assetbiz.Host{})
	if result.Error != nil {
		t.Fatalf("facet query build error = %v", result.Error)
	}

	sql := result.Statement.SQL.String()
	if !strings.Contains(sql, "CASE WHEN machine_type IN") || !strings.Contains(sql, "GROUP BY") {
		t.Fatalf("SQL = %q, want grouped machine-type facets", sql)
	}
	if !strings.Contains(sql, "type = ?") {
		t.Fatalf("SQL = %q, want source filter", sql)
	}
	if strings.Contains(sql, "WHERE machine_type = ?") {
		t.Fatalf("SQL = %q, machine tab must not constrain facet counts", sql)
	}
	for _, fragment := range []string{"COALESCE(NULLIF(os_type, ''), 'linux')", "group_id IN", "id IN"} {
		if !strings.Contains(sql, fragment) {
			t.Fatalf("SQL = %q, want fragment %q", sql, fragment)
		}
	}
	if strings.Contains(sql, "os_type = ?") {
		t.Fatalf("SQL = %q, OS tab must not constrain facet counts", sql)
	}
}

func TestHostListLinuxIncludesLegacyEmptyOSType(t *testing.T) {
	statements := make([]string, 0, 2)
	repo := newDryRunHostRepo(t, &statements)
	_, _, err := repo.List(context.Background(), assetbiz.HostListQuery{
		Page: 1, PageSize: 20, OSType: assetbiz.OSTypeLinux,
	})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	for _, sql := range statements {
		if !strings.Contains(sql, "(os_type = ? OR os_type = '' OR os_type IS NULL)") {
			t.Fatalf("SQL = %q, Linux must include legacy hosts with no OS type", sql)
		}
	}
}

func TestHostOSFilterAndFacetsRespectEmptyPermissions(t *testing.T) {
	statements := make([]string, 0)
	repo := newDryRunHostRepo(t, &statements)
	filter := assetbiz.HostListQuery{OSType: assetbiz.OSTypeWindows, AccessibleHostIDs: []uint{}}
	hosts, total, err := repo.List(context.Background(), filter)
	if err != nil || len(hosts) != 0 || total != 0 {
		t.Fatalf("List() = %v, %d, %v; want no accessible hosts", hosts, total, err)
	}
	facets, err := repo.MachineTypeFacets(context.Background(), filter)
	if err != nil || facets == nil || *facets != (assetbiz.HostMachineTypeFacets{}) {
		t.Fatalf("MachineTypeFacets() = %+v, %v; want empty facets", facets, err)
	}
	if len(statements) != 0 {
		t.Fatalf("no-permission requests must not query hosts: %v", statements)
	}
}

func TestHostListSiteGatewayFilterMatchesMembersAndSelfHost(t *testing.T) {
	statements := make([]string, 0, 2)
	repo := newDryRunHostRepo(t, &statements)
	_, _, err := repo.List(context.Background(), assetbiz.HostListQuery{
		Page:          1,
		PageSize:      20,
		SiteGatewayID: 3,
	})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	sql := strings.Join(statements, "\n")
	want := "(hosts.agent_site_gateway_id = ? OR EXISTS (SELECT 1 FROM asset_agent_site_gateways sg WHERE sg.id = ? AND sg.self_host_id = hosts.id))"
	if !strings.Contains(sql, want) {
		t.Fatalf("SQL = %q, want site gateway filter %q", sql, want)
	}
}
