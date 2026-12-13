package system

import (
	"context"
	"testing"
)

func TestDatabaseReplicationCheckCleanupDefaultsAreSafe(t *testing.T) {
	repo := &databaseConfigTestRepo{}
	uc := NewConfigUseCase(repo, nil)
	config, err := uc.GetDatabaseConfig(context.Background())
	if err != nil {
		t.Fatalf("GetDatabaseConfig() error = %v", err)
	}
	if config.ReplicationCheckCleanupEnabled {
		t.Fatalf("replication check cleanup must be opt-in by default")
	}
	if config.ReplicationCheckRoutineRetentionDays != 3 || config.ReplicationCheckCleanupBatchSize != 500 || config.ReplicationCheckCleanupMaxBatches != 20 {
		t.Fatalf("unexpected replication cleanup defaults: %+v", config)
	}
	if got := DefaultConfigs[ConfigKeyDatabaseReplicationCheckCleanupEnabled].Value; got != "false" {
		t.Fatalf("persisted default cleanup flag = %q, want false", got)
	}
}

func TestSaveDatabaseConfigPersistsBoundedReplicationCleanupPolicy(t *testing.T) {
	repo := &databaseConfigTestRepo{}
	uc := NewConfigUseCase(repo, nil)
	err := uc.SaveDatabaseConfig(context.Background(), &DatabaseConfig{
		ReplicationCheckCleanupEnabled:       true,
		ReplicationCheckRoutineRetentionDays: 7,
		ReplicationCheckCleanupBatchSize:     750,
		ReplicationCheckCleanupMaxBatches:    12,
	})
	if err != nil {
		t.Fatalf("SaveDatabaseConfig() error = %v", err)
	}
	wants := map[string]string{
		ConfigKeyDatabaseReplicationCheckCleanupEnabled:       "true",
		ConfigKeyDatabaseReplicationCheckRoutineRetentionDays: "7",
		ConfigKeyDatabaseReplicationCheckCleanupBatchSize:     "750",
		ConfigKeyDatabaseReplicationCheckCleanupMaxBatches:    "12",
	}
	for key, want := range wants {
		if got := repo.saved[key]; got != want {
			t.Fatalf("saved[%q] = %q, want %q", key, got, want)
		}
	}
}

func TestReplicationCheckCleanupConfigNormalization(t *testing.T) {
	if got := normalizeReplicationCheckRoutineRetentionDays(0); got != 3 {
		t.Fatalf("routine retention default = %d, want 3", got)
	}
	if got := normalizeReplicationCheckRoutineRetentionDays(999); got != 365 {
		t.Fatalf("routine retention max = %d, want 365", got)
	}
	if got := normalizeReplicationCheckCleanupBatchSize(0); got != 500 {
		t.Fatalf("batch default = %d, want 500", got)
	}
	if got := normalizeReplicationCheckCleanupBatchSize(9999); got != 5000 {
		t.Fatalf("batch max = %d, want 5000", got)
	}
	if got := normalizeReplicationCheckCleanupMaxBatches(0); got != 20 {
		t.Fatalf("max batches default = %d, want 20", got)
	}
	if got := normalizeReplicationCheckCleanupMaxBatches(999); got != 100 {
		t.Fatalf("max batches cap = %d, want 100", got)
	}
}

type databaseConfigTestRepo struct {
	configs []*SysConfig
	saved   map[string]string
}

func (r *databaseConfigTestRepo) GetByKey(context.Context, string) (*SysConfig, error) {
	return nil, nil
}

func (r *databaseConfigTestRepo) GetByGroup(context.Context, string) ([]*SysConfig, error) {
	return r.configs, nil
}

func (r *databaseConfigTestRepo) GetAll(context.Context) ([]*SysConfig, error) {
	return r.configs, nil
}

func (r *databaseConfigTestRepo) Save(context.Context, *SysConfig) error {
	return nil
}

func (r *databaseConfigTestRepo) SaveOrUpdate(context.Context, string, string) error {
	return nil
}

func (r *databaseConfigTestRepo) BatchSaveOrUpdate(_ context.Context, values map[string]string) error {
	r.saved = make(map[string]string, len(values))
	for key, value := range values {
		r.saved[key] = value
	}
	return nil
}

func (r *databaseConfigTestRepo) InitDefaultConfigs(context.Context) error {
	return nil
}
