package asset

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/internal/conf"
	appLogger "github.com/ydcloud-dy/opshub/pkg/logger"
	"github.com/ydcloud-dy/opshub/pkg/response"
	"go.uber.org/zap"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestTerminalAuditRecordingErrorsUseHTTPStatus(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)

	handler := &TerminalAuditHandler{}
	handler.writeRecordingError(c, ErrTerminalRecordingMissing)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("unexpected status: got %d want %d", recorder.Code, http.StatusNotFound)
	}

	var body response.Response
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if body.Code != http.StatusNotFound {
		t.Fatalf("unexpected response code: got %d want %d", body.Code, http.StatusNotFound)
	}
	if body.Message == "" {
		t.Fatal("expected response message")
	}
}

func TestResolveTerminalSessionStatusDistinguishesServerRestartFromTimeout(t *testing.T) {
	status, text, reason := resolveTerminalSessionStatus("timeout", "server_restarted")
	if status != "interrupted" || text != "已中断" || !strings.Contains(reason, "服务更新或重启") {
		t.Fatalf("server_restarted got (%q, %q, %q)", status, text, reason)
	}

	status, text, reason = resolveTerminalSessionStatus("interrupted", "server_shutdown")
	if status != "interrupted" || text != "已中断" || !strings.Contains(reason, "自动保存") {
		t.Fatalf("server_shutdown got (%q, %q, %q)", status, text, reason)
	}

	status, text, reason = resolveTerminalSessionStatus("completed", "ssh_stream_closed")
	if status != "completed" || text != "已完成" || !strings.Contains(reason, "正常退出") {
		t.Fatalf("ssh_stream_closed got (%q, %q, %q)", status, text, reason)
	}

	status, text, reason = resolveTerminalSessionStatus("timeout", "")
	if status != "timeout" || text != "超时" || reason == "" {
		t.Fatalf("genuine timeout got (%q, %q, %q)", status, text, reason)
	}
}

type orphanReconcileSQL struct {
	rowValues   []driver.Value
	lastArgs    []driver.NamedValue
	updateCount int
}

type orphanReconcileConn struct{ state *orphanReconcileSQL }
type orphanReconcileRows struct {
	values []driver.Value
	sent   bool
}

func (s *orphanReconcileSQL) Open(string) (driver.Conn, error) { return &orphanReconcileConn{state: s}, nil }
func (*orphanReconcileConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unsupported")
}
func (*orphanReconcileConn) Close() error              { return nil }
func (*orphanReconcileConn) Begin() (driver.Tx, error) { return nil, errors.New("unsupported") }
func (c *orphanReconcileConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if !strings.Contains(query, "FROM `ssh_terminal_sessions`") {
		return nil, errors.New("unexpected query")
	}
	return &orphanReconcileRows{values: c.state.rowValues}, nil
}
func (c *orphanReconcileConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if !strings.HasPrefix(query, "UPDATE `ssh_terminal_sessions`") {
		return nil, errors.New("unexpected exec")
	}
	c.state.updateCount++
	c.state.lastArgs = append([]driver.NamedValue(nil), args...)
	return terminalMonitorIntegrationSQLResult(1), nil
}
func (*orphanReconcileRows) Columns() []string {
	return []string{"id", "created_at", "updated_at", "host_id", "host_name", "host_ip", "user_id", "username", "recording_path", "duration", "file_size", "status", "started_at", "ended_at", "close_reason"}
}
func (*orphanReconcileRows) Close() error { return nil }
func (r *orphanReconcileRows) Next(dest []driver.Value) error {
	if r.sent || len(r.values) == 0 {
		return io.EOF
	}
	r.sent = true
	copy(dest, r.values)
	return nil
}

func openOrphanReconcileGorm(t *testing.T, fixture *orphanReconcileSQL) *gorm.DB {
	t.Helper()
	driverName := "orphan-reconcile-test-" + uuid.NewString()
	sql.Register(driverName, fixture)
	sqlDB, err := sql.Open(driverName, "memory")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{
		SkipDefaultTransaction: true,
		Logger:                 gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestReconcileAndShutdownTerminalSessions(t *testing.T) {
	oldLog, oldSugar := appLogger.Log, appLogger.Sugar
	appLogger.Log = zap.NewNop()
	appLogger.Sugar = appLogger.Log.Sugar()
	t.Cleanup(func() { appLogger.Log, appLogger.Sugar = oldLog, oldSugar })

	dir := t.TempDir()
	castPath := filepath.Join(dir, "391.cast")
	castContent := "{\"version\":2,\"width\":113,\"height\":39,\"timestamp\":1796959840}\n" +
		"[0.0375,\"o\",\"prompt\"]\n" +
		"[50.2202,\"o\",\"prompt2\"]\n"
	if err := os.WriteFile(castPath, []byte(castContent), 0644); err != nil {
		t.Fatal(err)
	}

	started := time.Date(2026, 12, 11, 11, 30, 40, 663000000, time.UTC)
	created := started.Add(9 * time.Millisecond)
	_ = os.Chtimes(castPath, started.Add(50*time.Second), started.Add(50*time.Second+220*time.Millisecond))

	fixture := &orphanReconcileSQL{
		rowValues: []driver.Value{
			int64(391), created, created.Add(5 * time.Minute), int64(18), "efp-mid-test-59", "192.168.169.59",
			int64(10), "chenxiangqi", castPath, int64(0), int64(352), "timeout", started, created, "server_restarted",
		},
	}
	db := openOrphanReconcileGorm(t, fixture)
	store := newTerminalRecordingStore(conf.TerminalConfig{RecordingPath: dir})
	tm := NewTerminalManager(nil, db, store)

	count, err := tm.ReconcileOrphanTerminalSessions(context.Background(), started.Add(10*time.Minute))
	if err != nil {
		t.Fatalf("ReconcileOrphanTerminalSessions() error = %v", err)
	}
	if count != 1 || fixture.updateCount != 1 {
		t.Fatalf("count=%d updates=%d, want 1", count, fixture.updateCount)
	}
	var sawInterrupted, sawDuration50 bool
	for _, arg := range fixture.lastArgs {
		if arg.Value == "interrupted" {
			sawInterrupted = true
		}
		if arg.Value == int64(50) {
			sawDuration50 = true
		}
	}
	if !sawInterrupted || !sawDuration50 {
		t.Fatalf("expected status=interrupted and duration=50 in update args, got %+v", fixture.lastArgs)
	}

	// Verify graceful Shutdown flushes active session with server_shutdown and status=interrupted.
	shutdownFixture := &orphanReconcileSQL{}
	shutdownDB := openOrphanReconcileGorm(t, shutdownFixture)
	shutdownTM := NewTerminalManager(nil, shutdownDB, store)
	rec, err := store.CreateRecorder(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	_ = rec.RecordOutput([]byte("hello\r\n"))
	activeSession := &TerminalSession{
		ID:            "active-1",
		HostID:        18,
		HostName:      "efp-mid-test-59",
		UserID:        10,
		Username:      "chenxiangqi",
		AuditRecordID: 393,
		Recorder:      rec,
		CreatedAt:     time.Now().Add(-12 * time.Second),
		closedCh:      make(chan struct{}),
	}
	shutdownTM.sessions[activeSession.ID] = activeSession
	shutdownTM.Shutdown(context.Background())

	if shutdownFixture.updateCount != 1 {
		t.Fatalf("Shutdown updateCount = %d, want 1", shutdownFixture.updateCount)
	}
	var sawServerShutdown, sawInterruptedShutdown bool
	for _, arg := range shutdownFixture.lastArgs {
		if arg.Value == "server_shutdown" {
			sawServerShutdown = true
		}
		if arg.Value == "interrupted" {
			sawInterruptedShutdown = true
		}
	}
	if !sawServerShutdown || !sawInterruptedShutdown {
		t.Fatalf("expected close_reason=server_shutdown and status=interrupted, got %+v", shutdownFixture.lastArgs)
	}
}
