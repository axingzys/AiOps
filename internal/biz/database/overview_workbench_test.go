package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

type overviewInstanceRepo struct {
	items []*DatabaseInstance
}

func (r *overviewInstanceRepo) Create(context.Context, *DatabaseInstance) error { return nil }
func (r *overviewInstanceRepo) Update(context.Context, *DatabaseInstance) error { return nil }
func (r *overviewInstanceRepo) Delete(context.Context, uint) error              { return nil }
func (r *overviewInstanceRepo) GetByID(_ context.Context, id uint) (*DatabaseInstance, error) {
	for _, item := range r.items {
		if item != nil && item.ID == id {
			return item, nil
		}
	}
	return nil, errors.New("not found")
}
func (r *overviewInstanceRepo) List(_ context.Context, req *DatabaseInstanceListRequest) ([]*DatabaseInstance, int64, error) {
	items := make([]*DatabaseInstance, 0)
	for _, item := range r.items {
		if item == nil {
			continue
		}
		if req != nil && req.Environment != "" && item.Environment != req.Environment {
			continue
		}
		if req != nil && req.RestrictToAllowed && !containsOverviewTestID(req.AllowedIDs, item.ID) {
			continue
		}
		items = append(items, item)
	}
	return items, int64(len(items)), nil
}
func (r *overviewInstanceRepo) ListEnabled(context.Context) ([]*DatabaseInstance, error) {
	return r.items, nil
}

type overviewAuditRepo struct {
	items  []*DatabaseQueryAudit
	err    error
	called bool
	req    *DatabaseQueryAuditListRequest
}

func (r *overviewAuditRepo) Create(context.Context, *DatabaseQueryAudit) error { return nil }
func (r *overviewAuditRepo) Update(context.Context, *DatabaseQueryAudit) error { return nil }
func (r *overviewAuditRepo) List(_ context.Context, req *DatabaseQueryAuditListRequest) ([]*DatabaseQueryAudit, int64, error) {
	r.called = true
	r.req = req
	if r.err != nil {
		return nil, 0, r.err
	}
	items := make([]*DatabaseQueryAudit, 0)
	for _, item := range r.items {
		if item != nil && (!req.RestrictToAllowed || containsOverviewTestID(req.AllowedInstanceIDs, item.InstanceID)) {
			items = append(items, item)
		}
	}
	return items, int64(len(items)), nil
}
func (r *overviewAuditRepo) ListHistory(context.Context, uint, *DatabaseQueryHistoryRequest) ([]*DatabaseQueryAudit, error) {
	return nil, nil
}

type overviewBackupTaskRepo struct {
	items []*DatabaseBackupTask
	req   *DatabaseBackupTaskListRequest
}

func (r *overviewBackupTaskRepo) Create(context.Context, *DatabaseBackupTask) error { return nil }
func (r *overviewBackupTaskRepo) Update(context.Context, *DatabaseBackupTask) error { return nil }
func (r *overviewBackupTaskRepo) Delete(context.Context, uint) error                { return nil }
func (r *overviewBackupTaskRepo) GetByID(context.Context, uint) (*DatabaseBackupTask, error) {
	return nil, nil
}
func (r *overviewBackupTaskRepo) List(_ context.Context, req *DatabaseBackupTaskListRequest) ([]*DatabaseBackupTask, int64, error) {
	r.req = req
	items := make([]*DatabaseBackupTask, 0)
	for _, item := range r.items {
		if item != nil && (!req.RestrictToAllowed || containsOverviewTestID(req.AllowedInstanceIDs, item.InstanceID)) {
			items = append(items, item)
		}
	}
	return items, int64(len(items)), nil
}
func (r *overviewBackupTaskRepo) ListAll(context.Context) ([]*DatabaseBackupTask, error) {
	return r.items, nil
}
func (r *overviewBackupTaskRepo) ListEnabled(context.Context) ([]*DatabaseBackupTask, error) {
	return r.items, nil
}

type overviewBackupRecordRepo struct {
	items []*DatabaseBackupRecord
	req   *DatabaseBackupRecordListRequest
}

func (r *overviewBackupRecordRepo) Create(context.Context, *DatabaseBackupRecord) error { return nil }
func (r *overviewBackupRecordRepo) Update(context.Context, *DatabaseBackupRecord) error { return nil }
func (r *overviewBackupRecordRepo) GetByID(context.Context, uint) (*DatabaseBackupRecord, error) {
	return nil, nil
}
func (r *overviewBackupRecordRepo) GetByExternalBackup(context.Context, uint, string, string, string) (*DatabaseBackupRecord, error) {
	return nil, nil
}
func (r *overviewBackupRecordRepo) List(_ context.Context, req *DatabaseBackupRecordListRequest) ([]*DatabaseBackupRecord, int64, error) {
	r.req = req
	items := make([]*DatabaseBackupRecord, 0)
	for _, item := range r.items {
		if item != nil && (!req.RestrictToAllowed || containsOverviewTestID(req.AllowedInstanceIDs, item.InstanceID)) {
			items = append(items, item)
		}
	}
	return items, int64(len(items)), nil
}
func (r *overviewBackupRecordRepo) ListExpiredSuccessByTask(context.Context, uint, time.Time) ([]*DatabaseBackupRecord, error) {
	return nil, nil
}
func (r *overviewBackupRecordRepo) ListSuccessfulForRestore(context.Context, uint, *time.Time) ([]*DatabaseBackupRecord, error) {
	return nil, nil
}
func (r *overviewBackupRecordRepo) ListSuccessfulPhysicalByPolicy(context.Context, uint) ([]*DatabaseBackupRecord, error) {
	return nil, nil
}

type overviewInspectionRepo struct {
	items  []*DatabaseInspectionReport
	req    *DatabaseInspectionReportListRequest
	called bool
}

func (r *overviewInspectionRepo) Create(context.Context, *DatabaseInspectionReport) error { return nil }
func (r *overviewInspectionRepo) Update(context.Context, *DatabaseInspectionReport) error { return nil }
func (r *overviewInspectionRepo) GetByID(context.Context, uint) (*DatabaseInspectionReport, error) {
	return nil, nil
}
func (r *overviewInspectionRepo) List(_ context.Context, req *DatabaseInspectionReportListRequest) ([]*DatabaseInspectionReport, int64, error) {
	r.called = true
	r.req = req
	items := make([]*DatabaseInspectionReport, 0)
	for _, item := range r.items {
		if item != nil && (!req.RestrictToAllowed || containsOverviewTestID(req.AllowedInstanceIDs, item.InstanceID)) {
			items = append(items, item)
		}
	}
	return items, int64(len(items)), nil
}

type paginatedOverviewAuditRepo struct {
	total int
	pages []int
}

func (r *paginatedOverviewAuditRepo) Create(context.Context, *DatabaseQueryAudit) error { return nil }
func (r *paginatedOverviewAuditRepo) Update(context.Context, *DatabaseQueryAudit) error { return nil }
func (r *paginatedOverviewAuditRepo) List(_ context.Context, req *DatabaseQueryAuditListRequest) ([]*DatabaseQueryAudit, int64, error) {
	r.pages = append(r.pages, req.Page)
	start := (req.Page - 1) * req.PageSize
	if start >= r.total {
		return nil, int64(r.total), nil
	}
	end := start + req.PageSize
	if end > r.total {
		end = r.total
	}
	items := make([]*DatabaseQueryAudit, 0, end-start)
	for index := start; index < end; index++ {
		items = append(items, &DatabaseQueryAudit{InstanceID: 1, Status: DatabaseQueryStatusSuccess})
	}
	return items, int64(r.total), nil
}
func (r *paginatedOverviewAuditRepo) ListHistory(context.Context, uint, *DatabaseQueryHistoryRequest) ([]*DatabaseQueryAudit, error) {
	return nil, nil
}

type paginatedOverviewInstanceRepo struct {
	total    int
	requests []*DatabaseInstanceListRequest
}

func (r *paginatedOverviewInstanceRepo) Create(context.Context, *DatabaseInstance) error {
	return nil
}
func (r *paginatedOverviewInstanceRepo) Update(context.Context, *DatabaseInstance) error {
	return nil
}
func (r *paginatedOverviewInstanceRepo) Delete(context.Context, uint) error { return nil }
func (r *paginatedOverviewInstanceRepo) GetByID(context.Context, uint) (*DatabaseInstance, error) {
	return nil, gorm.ErrRecordNotFound
}
func (r *paginatedOverviewInstanceRepo) List(_ context.Context, req *DatabaseInstanceListRequest) ([]*DatabaseInstance, int64, error) {
	requestCopy := *req
	requestCopy.AllowedIDs = append([]uint(nil), req.AllowedIDs...)
	r.requests = append(r.requests, &requestCopy)
	start := (req.Page - 1) * req.PageSize
	if start >= r.total {
		return nil, int64(r.total), nil
	}
	end := start + req.PageSize
	if end > r.total {
		end = r.total
	}
	items := make([]*DatabaseInstance, 0, end-start)
	for index := start; index < end; index++ {
		items = append(items, &DatabaseInstance{
			Model:       modelWithID(uint(index+1), time.Now()),
			Name:        fmt.Sprintf("instance-%d", index+1),
			DBType:      DBTypeMySQL,
			Status:      DatabaseInstanceStatusEnabled,
			Environment: req.Environment,
		})
	}
	return items, int64(r.total), nil
}
func (r *paginatedOverviewInstanceRepo) ListEnabled(context.Context) ([]*DatabaseInstance, error) {
	return nil, nil
}

type overviewCapacityRepo struct {
	items     map[uint]*DatabaseCapacitySnapshot
	requested []uint
}

func (r *overviewCapacityRepo) CreateBatch(context.Context, []*DatabaseCapacitySnapshot) error {
	return nil
}
func (r *overviewCapacityRepo) ListInstanceTrend(context.Context, uint, time.Time) ([]*DatabaseCapacitySnapshot, error) {
	return nil, nil
}
func (r *overviewCapacityRepo) LatestInstance(_ context.Context, instanceID uint) (*DatabaseCapacitySnapshot, error) {
	r.requested = append(r.requested, instanceID)
	return r.items[instanceID], nil
}
func (r *overviewCapacityRepo) LatestTopObjects(context.Context, uint, string, int) ([]*DatabaseCapacitySnapshot, error) {
	return nil, nil
}

func TestOverviewEnvironmentScopesEveryDownstreamSection(t *testing.T) {
	now := time.Now()
	instances := &overviewInstanceRepo{items: []*DatabaseInstance{
		{Model: modelWithID(1, now), Name: "prod", DBType: DBTypeMySQL, Status: DatabaseInstanceStatusEnabled, Environment: "prod"},
		{Model: modelWithID(2, now), Name: "dev", DBType: DBTypeMySQL, Status: DatabaseInstanceStatusEnabled, Environment: "dev"},
	}}
	audits := &overviewAuditRepo{items: []*DatabaseQueryAudit{{Model: modelWithID(1, now), InstanceID: 1}, {Model: modelWithID(2, now), InstanceID: 2}}}
	tasks := &overviewBackupTaskRepo{items: []*DatabaseBackupTask{{Model: modelWithID(1, now), InstanceID: 1, Enabled: true}, {Model: modelWithID(2, now), InstanceID: 2, Enabled: true}}}
	records := &overviewBackupRecordRepo{items: []*DatabaseBackupRecord{{Model: modelWithID(1, now), InstanceID: 1}, {Model: modelWithID(2, now), InstanceID: 2}}}
	inspections := &overviewInspectionRepo{items: []*DatabaseInspectionReport{{Model: modelWithID(1, now), InstanceID: 1}, {Model: modelWithID(2, now), InstanceID: 2}}}
	capacity := &overviewCapacityRepo{items: map[uint]*DatabaseCapacitySnapshot{1: {InstanceID: 1, TotalSizeBytes: 1024, CollectedAt: now}}}
	uc := &UseCase{
		instanceRepo:         instances,
		auditRepo:            audits,
		backupTaskRepo:       tasks,
		backupRecordRepo:     records,
		inspectionReportRepo: inspections,
		capacitySnapshotRepo: capacity,
	}

	got, err := uc.GetOverview(context.Background(), &DatabaseOverviewRequest{Environment: "prod"})
	if err != nil {
		t.Fatalf("GetOverview() error = %v", err)
	}
	for name, ids := range map[string][]uint{
		"audits":        audits.req.AllowedInstanceIDs,
		"backupTasks":   tasks.req.AllowedInstanceIDs,
		"backupRecords": records.req.AllowedInstanceIDs,
		"inspections":   inspections.req.AllowedInstanceIDs,
	} {
		if len(ids) != 1 || ids[0] != 1 {
			t.Fatalf("%s allowed IDs = %#v, want [1]", name, ids)
		}
	}
	if len(capacity.requested) != 1 || capacity.requested[0] != 1 {
		t.Fatalf("capacity requested IDs = %#v, want [1]", capacity.requested)
	}
	if got.Environment != "prod" || metricValue(got.InstanceSummary, "instance_total") != 1 || metricValue(got.SQLRiskSummary, "sql_total_24h") != 1 {
		t.Fatalf("unexpected scoped overview: %#v", got)
	}
	if metricStatus(got.InstanceSummary, "instance_prod") != overviewStatusInfo {
		t.Fatalf("production instance classification must not be a warning: %#v", got.InstanceSummary)
	}
}

func TestOverviewReturnsConfiguredRepositoryErrors(t *testing.T) {
	now := time.Now()
	uc := &UseCase{
		instanceRepo: &overviewInstanceRepo{items: []*DatabaseInstance{{Model: modelWithID(1, now), Name: "prod", Status: DatabaseInstanceStatusEnabled}}},
		auditRepo:    &overviewAuditRepo{err: errors.New("audit database unavailable")},
	}
	_, err := uc.GetOverview(context.Background(), &DatabaseOverviewRequest{})
	if err == nil || !strings.Contains(err.Error(), "SQL 风险") || !strings.Contains(err.Error(), "audit database unavailable") {
		t.Fatalf("expected contextual repository error, got %v", err)
	}
}

func TestOverviewSectionScopesSkipUnauthorizedAndIntersectInstanceIDs(t *testing.T) {
	now := time.Now()
	instances := &overviewInstanceRepo{items: []*DatabaseInstance{
		{Model: modelWithID(1, now), Name: "prod-a", DBType: DBTypeMySQL, Status: DatabaseInstanceStatusEnabled, Environment: "prod"},
		{Model: modelWithID(2, now), Name: "prod-b", DBType: DBTypeMySQL, Status: DatabaseInstanceStatusEnabled, Environment: "prod"},
		{Model: modelWithID(3, now), Name: "dev", DBType: DBTypeMySQL, Status: DatabaseInstanceStatusEnabled, Environment: "dev"},
	}}
	audits := &overviewAuditRepo{err: errors.New("unauthorized audit repository must not be queried")}
	tasks := &overviewBackupTaskRepo{items: []*DatabaseBackupTask{
		{Model: modelWithID(1, now), InstanceID: 1, Enabled: true},
		{Model: modelWithID(2, now), InstanceID: 2, Enabled: true},
		{Model: modelWithID(3, now), InstanceID: 3, Enabled: true},
	}}
	records := &overviewBackupRecordRepo{items: []*DatabaseBackupRecord{
		{Model: modelWithID(1, now), InstanceID: 1},
		{Model: modelWithID(2, now), InstanceID: 2},
		{Model: modelWithID(3, now), InstanceID: 3},
	}}
	inspections := &overviewInspectionRepo{}
	capacity := &overviewCapacityRepo{items: map[uint]*DatabaseCapacitySnapshot{}}
	uc := &UseCase{
		instanceRepo:         instances,
		auditRepo:            audits,
		backupTaskRepo:       tasks,
		backupRecordRepo:     records,
		inspectionReportRepo: inspections,
		capacitySnapshotRepo: capacity,
	}

	got, err := uc.GetOverview(context.Background(), &DatabaseOverviewRequest{
		Environment: "prod",
		SectionScopes: map[string]DatabaseOverviewSectionScope{
			DatabaseOverviewSectionSQLRisk:    {Allowed: false},
			DatabaseOverviewSectionBackup:     {Allowed: true, RestrictToAllowed: true, AllowedInstanceIDs: []uint{2, 3}},
			DatabaseOverviewSectionInspection: {Allowed: false},
			DatabaseOverviewSectionCapacity:   {Allowed: false},
		},
	})
	if err != nil {
		t.Fatalf("GetOverview() error = %v", err)
	}
	if audits.called || inspections.called || len(capacity.requested) != 0 {
		t.Fatalf("unauthorized repositories were queried: audit=%v inspection=%v capacity=%#v", audits.called, inspections.called, capacity.requested)
	}
	for name, ids := range map[string][]uint{
		"backupTasks":   tasks.req.AllowedInstanceIDs,
		"backupRecords": records.req.AllowedInstanceIDs,
	} {
		if len(ids) != 1 || ids[0] != 2 {
			t.Fatalf("%s scoped IDs = %#v, want [2]", name, ids)
		}
	}
	if got.SectionAccess[DatabaseOverviewSectionSQLRisk] || !got.SectionAccess[DatabaseOverviewSectionBackup] {
		t.Fatalf("unexpected section access: %#v", got.SectionAccess)
	}
	if got.SectionAccess[DatabaseOverviewSectionPermissions] || len(got.PermissionSummary) != 0 {
		t.Fatalf("permission management summary must be omitted when section is denied: access=%#v summary=%#v", got.SectionAccess, got.PermissionSummary)
	}
	if got.Available[DatabaseOverviewSectionSQLRisk] || !got.Available[DatabaseOverviewSectionBackup] {
		t.Fatalf("unexpected availability: %#v", got.Available)
	}
	if _, leaked := got.UnavailableReasons[DatabaseOverviewSectionSQLRisk]; leaked {
		t.Fatalf("authorization denial leaked as repository failure: %#v", got.UnavailableReasons)
	}
	if metricValue(got.BackupSummary, "backup_task_total") != 1 || metricValue(got.BackupSummary, "backup_supported_instances") != 1 {
		t.Fatalf("backup summary was not restricted to instance 2: %#v", got.BackupSummary)
	}
	foundScopedBackupTodo := false
	for _, item := range got.TodoItems {
		if item != nil && strings.HasPrefix(item.Key, "backup_no_recent_success:") {
			if item.InstanceID != 2 || item.InstanceName != "prod-b" {
				t.Fatalf("backup todo escaped environment/permission scope: %#v", item)
			}
			foundScopedBackupTodo = true
		}
	}
	if !foundScopedBackupTodo {
		t.Fatalf("expected instance-scoped backup todo, got %#v", got.TodoItems)
	}
	for _, item := range got.TodoItems {
		if item != nil && item.Key == "permission_not_enforced" {
			t.Fatalf("permission management todo leaked into denied section: %#v", item)
		}
	}
}

func TestOverviewReadsAllRepositoryPages(t *testing.T) {
	now := time.Now()
	audits := &paginatedOverviewAuditRepo{total: overviewPageSize*2 + 17}
	uc := &UseCase{
		instanceRepo: &overviewInstanceRepo{items: []*DatabaseInstance{{Model: modelWithID(1, now), DBType: DBTypeMySQL, Status: DatabaseInstanceStatusEnabled}}},
		auditRepo:    audits,
	}

	got, err := uc.GetOverview(context.Background(), &DatabaseOverviewRequest{})
	if err != nil {
		t.Fatalf("GetOverview() error = %v", err)
	}
	if metricValue(got.SQLRiskSummary, "sql_total_24h") != int64(audits.total) {
		t.Fatalf("SQL total = %d, want %d", metricValue(got.SQLRiskSummary, "sql_total_24h"), audits.total)
	}
	if len(audits.pages) != 3 || audits.pages[0] != 1 || audits.pages[1] != 2 || audits.pages[2] != 3 {
		t.Fatalf("unexpected pages read: %#v", audits.pages)
	}
}

func TestOverviewReadsAllInstancePagesAndPreservesScope(t *testing.T) {
	instances := &paginatedOverviewInstanceRepo{total: overviewPageSize*2 + 17}
	uc := &UseCase{instanceRepo: instances}

	got, err := uc.GetOverview(context.Background(), &DatabaseOverviewRequest{
		Environment:        "prod",
		RestrictToAllowed:  true,
		AllowedInstanceIDs: []uint{1, 2, 3},
	})
	if err != nil {
		t.Fatalf("GetOverview() error = %v", err)
	}
	if metricValue(got.InstanceSummary, "instance_total") != int64(instances.total) {
		t.Fatalf("instance total = %d, want %d", metricValue(got.InstanceSummary, "instance_total"), instances.total)
	}
	if len(instances.requests) != 3 {
		t.Fatalf("instance pages read = %d, want 3", len(instances.requests))
	}
	for index, req := range instances.requests {
		if req.Page != index+1 || req.PageSize != overviewPageSize {
			t.Fatalf("request %d pagination = page %d size %d", index, req.Page, req.PageSize)
		}
		if req.Environment != "prod" || !req.RestrictToAllowed || len(req.AllowedIDs) != 3 {
			t.Fatalf("request %d lost environment/VIEW scope: %#v", index, req)
		}
	}
}

func TestOverviewScopedInstancesDoesNotDuplicateAllowedInstance(t *testing.T) {
	instance := &DatabaseInstance{Model: modelWithID(2, time.Now()), Name: "prod-b"}
	got := overviewScopedInstances([]*DatabaseInstance{instance, instance}, DatabaseOverviewSectionScope{
		Allowed:            true,
		RestrictToAllowed:  true,
		AllowedInstanceIDs: []uint{2, 2},
	})
	if len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("scoped instances = %#v, want one instance ID 2", got)
	}
}

func TestWorkbenchInstanceJSONOmitsCredentialAndConnectionSecrets(t *testing.T) {
	now := time.Now()
	uc := &UseCase{instanceRepo: &overviewInstanceRepo{items: []*DatabaseInstance{{
		Model:            modelWithID(7, now),
		Name:             "prod-db",
		DBType:           DBTypeMySQL,
		Host:             "10.0.0.7",
		Port:             3306,
		CredentialID:     99,
		ConnectionParams: `{"password":"topsecret","timeout":5}`,
		VersionDetail:    "sensitive build detail",
		Status:           DatabaseInstanceStatusEnabled,
	}}}}
	got, err := uc.GetInstanceWorkbench(context.Background(), 7, &DatabaseWorkbenchRequest{EffectivePermissions: DatabasePermissionView})
	if err != nil {
		t.Fatalf("GetInstanceWorkbench() error = %v", err)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"credentialId", "connectionParams", "topsecret", "versionDetail", "sensitive build detail"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("workbench JSON contains forbidden field/value %q: %s", forbidden, raw)
		}
	}
}

func TestWorkbenchDoesNotQueryUnauthorizedSection(t *testing.T) {
	now := time.Now()
	audit := &overviewAuditRepo{err: errors.New("must not be called")}
	uc := &UseCase{
		instanceRepo: &overviewInstanceRepo{items: []*DatabaseInstance{{Model: modelWithID(1, now), DBType: DBTypeMySQL}}},
		auditRepo:    audit,
	}
	if _, err := uc.GetInstanceWorkbench(context.Background(), 1, &DatabaseWorkbenchRequest{SectionAccess: map[string]bool{DatabaseWorkbenchSectionAudit: false}}); err != nil {
		t.Fatalf("unauthorized section should be skipped, got %v", err)
	}
	if audit.called {
		t.Fatal("audit repository was queried for an unauthorized section")
	}
	if _, err := uc.GetInstanceWorkbench(context.Background(), 1, &DatabaseWorkbenchRequest{SectionAccess: map[string]bool{DatabaseWorkbenchSectionAudit: true}}); err == nil {
		t.Fatal("authorized configured repository error should be returned")
	}
}

func TestSupportedTypesLegacyFlagsComeFromStructuredCapabilities(t *testing.T) {
	for _, item := range (&UseCase{}).SupportedTypes() {
		if item.MetadataEnabled != item.Capabilities.Metadata.Supported ||
			item.QueryEnabled != item.Capabilities.Query.Supported ||
			item.TestEnabled != item.Capabilities.ConnectionTest.Supported ||
			item.TopologyEnabled != item.Capabilities.Topology.Supported {
			t.Fatalf("legacy capability fields diverged for %s: %#v", item.Type, item)
		}
	}
	byType := make(map[string]*SupportedTypeVO)
	for _, item := range (&UseCase{}).SupportedTypes() {
		byType[item.Type] = item
	}
	if !byType[DBTypeMySQL].Capabilities.Diagnosis.Supported {
		t.Fatal("MySQL diagnosis capability should reflect the implemented metrics/session/slow-query collectors")
	}
	if byType[DBTypeSQLServer].Capabilities.Diagnosis.Supported || byType[DBTypeSQLServer].Capabilities.Diagnosis.Reason == "" {
		t.Fatalf("SQL Server diagnosis must remain explicitly unsupported: %#v", byType[DBTypeSQLServer].Capabilities.Diagnosis)
	}
}

func containsOverviewTestID(ids []uint, id uint) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}
	return false
}

func metricValue(items []*DatabaseOverviewMetric, key string) int64 {
	for _, item := range items {
		if item != nil && item.Key == key {
			return item.Value
		}
	}
	return -1
}

func metricStatus(items []*DatabaseOverviewMetric, key string) string {
	for _, item := range items {
		if item != nil && item.Key == key {
			return item.Status
		}
	}
	return ""
}

func modelWithID(id uint, createdAt time.Time) gorm.Model {
	return gorm.Model{ID: id, CreatedAt: createdAt, UpdatedAt: createdAt}
}
