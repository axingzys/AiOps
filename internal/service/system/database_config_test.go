package system

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	systembiz "github.com/ydcloud-dy/opshub/internal/biz/system"
)

func TestSaveDatabaseConfigPreservesSafeCleanupDefaultsForLegacyClients(t *testing.T) {
	repo := &serviceDatabaseConfigRepo{}
	service := NewConfigService(systembiz.NewConfigUseCase(repo, nil), "")
	recorder := runSaveDatabaseConfigRequest(t, service, `{
		"maxAffectedRows":1000,
		"defaultBackupRetentionDays":7,
		"backupStoragePath":"./data/database-backups",
		"instancePermissionMode":"compat"
	}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if got := repo.saved[systembiz.ConfigKeyDatabaseReplicationCheckCleanupEnabled]; got != "false" {
		t.Fatalf("cleanup enabled = %q, want false for a legacy client payload", got)
	}
	if got := repo.saved[systembiz.ConfigKeyDatabaseReplicationCheckRoutineRetentionDays]; got != "3" {
		t.Fatalf("routine retention = %q, want 3", got)
	}
}

func TestSaveDatabaseConfigRejectsUnsafeCleanupBounds(t *testing.T) {
	tests := []string{
		`"replicationCheckRoutineRetentionDays":0`,
		`"replicationCheckRoutineRetentionDays":366`,
		`"replicationCheckCleanupBatchSize":99`,
		`"replicationCheckCleanupBatchSize":5001`,
		`"replicationCheckCleanupMaxBatches":0`,
		`"replicationCheckCleanupMaxBatches":101`,
	}
	for _, field := range tests {
		t.Run(field, func(t *testing.T) {
			repo := &serviceDatabaseConfigRepo{}
			service := NewConfigService(systembiz.NewConfigUseCase(repo, nil), "")
			body := `{
				"maxAffectedRows":1000,
				"defaultBackupRetentionDays":7,
				"backupStoragePath":"./data/database-backups",
				"instancePermissionMode":"compat",
				` + field + `
			}`
			recorder := runSaveDatabaseConfigRequest(t, service, body)
			var responseBody struct {
				Code int `json:"code"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &responseBody); err != nil {
				t.Fatalf("decode response: %v; body = %s", err, recorder.Body.String())
			}
			if responseBody.Code != http.StatusBadRequest {
				t.Fatalf("response code = %d, want 400; body = %s", responseBody.Code, recorder.Body.String())
			}
			if repo.saved != nil {
				t.Fatalf("invalid cleanup policy must not be persisted")
			}
		})
	}
}

func runSaveDatabaseConfigRequest(t *testing.T, service *ConfigService, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPut, "/api/v1/system/config/database", bytes.NewBufferString(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	service.SaveDatabaseConfig(ctx)
	return recorder
}

type serviceDatabaseConfigRepo struct {
	saved   map[string]string
	updated map[string]string
}

func (r *serviceDatabaseConfigRepo) GetByKey(context.Context, string) (*systembiz.SysConfig, error) {
	return nil, nil
}

func (r *serviceDatabaseConfigRepo) GetByGroup(context.Context, string) ([]*systembiz.SysConfig, error) {
	return nil, nil
}

func (r *serviceDatabaseConfigRepo) GetAll(context.Context) ([]*systembiz.SysConfig, error) {
	return nil, nil
}

func (r *serviceDatabaseConfigRepo) Save(context.Context, *systembiz.SysConfig) error {
	return nil
}

func (r *serviceDatabaseConfigRepo) SaveOrUpdate(_ context.Context, key, value string) error {
	r.updated = map[string]string{key: value}
	return nil
}

func (r *serviceDatabaseConfigRepo) BatchSaveOrUpdate(_ context.Context, values map[string]string) error {
	r.saved = make(map[string]string, len(values))
	for key, value := range values {
		r.saved[key] = value
	}
	return nil
}

func (r *serviceDatabaseConfigRepo) InitDefaultConfigs(context.Context) error {
	return nil
}

func TestDatabasePermissionModeHasIndependentSave(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &serviceDatabaseConfigRepo{}
	service := NewConfigService(systembiz.NewConfigUseCase(repo, nil), "")
	recorder := runSaveDatabaseConfigRequest(t, service, `{
		"maxAffectedRows":1000,
		"defaultBackupRetentionDays":7,
		"instancePermissionMode":"whitelist"
	}`)
	if !bytes.Contains(recorder.Body.Bytes(), []byte(`"code":400`)) || repo.saved != nil || repo.updated != nil {
		t.Fatalf("general settings changed the permission mode: %s", recorder.Body.String())
	}

	recorder = httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPut, "/api/v1/system/config/database/permission-mode", bytes.NewBufferString(`{"mode":"open_compat"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	service.SaveDatabasePermissionMode(ctx)
	if recorder.Code != http.StatusOK || len(repo.updated) != 1 || repo.updated[systembiz.ConfigKeyDatabaseInstancePermissionMode] != "open_compat" || repo.saved != nil {
		t.Fatalf("mode endpoint did not restrict the update to a single setting: %s, %+v", recorder.Body.String(), repo)
	}
}
