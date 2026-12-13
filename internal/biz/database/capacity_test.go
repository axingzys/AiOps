package database

import (
	"fmt"
	"testing"
	"time"

	"gorm.io/gorm"
)

func TestBuildCapacitySnapshotsAggregatesTablesOnce(t *testing.T) {
	collectedAt := time.Date(2026, 4, 24, 10, 0, 0, 0, time.UTC)
	instance := &DatabaseInstance{Model: gorm.Model{ID: 42}, Name: "main", DBType: DBTypeMySQL}
	schemas := []*DatabaseSchema{
		{InstanceID: 42, SchemaName: "app", TableCount: 99, SizeBytes: 999999},
	}
	tables := []*DatabaseTable{
		{InstanceID: 42, SchemaName: "app", Name: "orders", RowCount: 100, DataSizeBytes: 120, IndexSizeBytes: 30},
		{InstanceID: 42, SchemaName: "app", Name: "users", RowCount: 20, DataSizeBytes: 40, IndexSizeBytes: 10},
	}

	snapshots := buildCapacitySnapshots(instance, schemas, tables, collectedAt)

	if got, want := len(snapshots), 4; got != want {
		t.Fatalf("snapshot count = %d, want %d", got, want)
	}
	instanceSnapshot := findSnapshotByObject(snapshots, DatabaseCapacityObjectInstance, "", "")
	if instanceSnapshot == nil {
		t.Fatal("instance snapshot missing")
	}
	if got, want := instanceSnapshot.TotalSizeBytes, int64(200); got != want {
		t.Fatalf("instance total size = %d, want %d", got, want)
	}
	if got, want := instanceSnapshot.TableCount, 2; got != want {
		t.Fatalf("instance table count = %d, want %d", got, want)
	}
	if got, want := instanceSnapshot.RowCount, int64(120); got != want {
		t.Fatalf("instance row count = %d, want %d", got, want)
	}

	schemaSnapshot := findSnapshotByObject(snapshots, DatabaseCapacityObjectSchema, "app", "")
	if schemaSnapshot == nil {
		t.Fatal("schema snapshot missing")
	}
	if got, want := schemaSnapshot.TotalSizeBytes, int64(200); got != want {
		t.Fatalf("schema total size = %d, want %d", got, want)
	}
	if got, want := schemaSnapshot.TableCount, 2; got != want {
		t.Fatalf("schema table count = %d, want %d", got, want)
	}
}

func TestNormalizeCapacityRange(t *testing.T) {
	cases := []struct {
		name string
		req  *DatabaseCapacityTrendRequest
		want string
	}{
		{name: "default", req: nil, want: "7d"},
		{name: "one day alias", req: &DatabaseCapacityTrendRequest{Range: "1d"}, want: "24h"},
		{name: "thirty days", req: &DatabaseCapacityTrendRequest{Range: "30d"}, want: "30d"},
		{name: "unknown", req: &DatabaseCapacityTrendRequest{Range: "bad"}, want: "7d"},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got, since := normalizeCapacityRange(tt.req)
			if got != tt.want {
				t.Fatalf("range = %q, want %q", got, tt.want)
			}
			if since.IsZero() {
				t.Fatal("since should not be zero")
			}
		})
	}
}

func findSnapshotByObject(items []*DatabaseCapacitySnapshot, objectType, schemaName, tableName string) *DatabaseCapacitySnapshot {
	for _, item := range items {
		if item == nil {
			continue
		}
		if item.ObjectType == objectType && item.SchemaName == schemaName && item.Table == tableName {
			return item
		}
	}
	return nil
}

func TestCapacityTopDetailsKeepWholeDatabaseTotals(t *testing.T) {
	tables := make([]*DatabaseTable, 150)
	var expected int64
	for i := range tables {
		tables[i] = &DatabaseTable{SchemaName: "app", Name: fmt.Sprintf("t%03d", i), DataSizeBytes: int64(i + 1), IndexSizeBytes: 10}
		expected += int64(i + 11)
	}
	snapshots := buildCapacitySnapshots(&DatabaseInstance{Model: gorm.Model{ID: 1}, ConnectionDatabase: "target_b"}, []*DatabaseSchema{{SchemaName: "app"}}, tables, time.Now())
	total := findInstanceCapacitySnapshot(snapshots)
	schema := findSnapshotByObject(snapshots, DatabaseCapacityObjectSchema, "app", "")
	if total.TotalSizeBytes != expected || total.TableCount != 150 || schema.TotalSizeBytes != expected || schema.TableCount != 150 {
		t.Fatalf("Top limit changed full totals: %+v %+v", total, schema)
	}
	count := 0
	for _, s := range snapshots {
		if s.ObjectType == DatabaseCapacityObjectTable {
			count++
			if s.DatabaseName != "target_b" {
				t.Fatal("target database scope missing")
			}
			if s.TotalSizeBytes < 61 {
				t.Fatalf("small table retained instead of Top: %+v", s)
			}
		}
	}
	if count != 100 {
		t.Fatalf("stored details=%d", count)
	}
}

func TestCapacityTrendUsesSampleTimeInsteadOfRequestTime(t *testing.T) {
	sampledAt := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	instance := &DatabaseInstance{Model: gorm.Model{ID: 1}, DBType: DBTypeMySQL}
	view := buildCapacityTrendVO(instance, "7d", []*DatabaseCapacitySnapshot{{CollectedAt: sampledAt, TotalSizeBytes: 100}}, nil, nil)
	if view.CollectedAt != view.Points[0].CollectedAt || view.CollectedAt != sampledAt.Format("2006-01-02 15:04:05") {
		t.Fatalf("request time reported as sample time: %+v", view)
	}
	empty := buildCapacityTrendVO(instance, "7d", nil, nil, nil)
	if empty.CollectedAt != "" {
		t.Fatal("empty history must not report a new sample time")
	}
}
