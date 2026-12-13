package server

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func expectTerminalAuditPermission(mock sqlmock.Sqlmock, granted bool) {
	mock.ExpectQuery("SELECT count.*FROM `sys_user`.*status = 1").WithArgs(uint(77)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery("SELECT .*FROM `sys_role`.*sys_role.status = 1").WithArgs(uint(77)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "code", "status"}).AddRow(5, "reader", 1))
	count := 0
	if granted {
		count = 1
	}
	mock.ExpectQuery("SELECT count.*FROM `sys_menu`.*sys_menu.code =").
		WithArgs(TerminalAuditPermission, uint(77), uint(77), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(count))
}

func TestKubernetesTerminalAuditListsPeerRecordsOnlyWithAuditPermission(t *testing.T) {
	for _, tc := range []struct {
		name    string
		granted bool
	}{
		{name: "ordinary user"},
		{name: "auditor", granted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := governanceHandlerDB(t)
			expectTerminalAuditPermission(mock, tc.granted)
			records := sqlmock.NewRows([]string{"id", "user_id", "target_type", "node_name", "pod_name", "recording_path"}).
				AddRow(12, 77, "", "", "legacy-pod", "hidden-local-path")
			if tc.granted {
				records.AddRow(11, 80, model.TerminalTargetNode, "worker-1", "", "hidden-local-path")
				mock.ExpectQuery("FROM `k8s_terminal_sessions` ORDER BY created_at DESC, id DESC").WillReturnRows(records)
			} else {
				mock.ExpectQuery("FROM `k8s_terminal_sessions` WHERE user_id = . ORDER BY created_at DESC, id DESC").
					WithArgs(uint(77)).WillReturnRows(records)
			}
			c, response := governanceHandlerContext(http.MethodGet, "")
			(&ResourceHandler{db: db}).ListTerminalSessions(c)
			var body struct{ Data []TerminalSessionInfo }
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if response.Code != http.StatusOK || len(body.Data) == 0 || body.Data[0].TargetType != model.TerminalTargetPod ||
				!tc.granted && len(body.Data) != 1 || strings.Contains(response.Body.String(), "hidden-local-path") {
				t.Fatalf("unexpected list result: %d %s", response.Code, response.Body.String())
			}
			if tc.granted && (len(body.Data) != 2 || body.Data[1].NodeName != "worker-1" || body.Data[1].UserID != 80) {
				t.Fatalf("peer node session omitted: %+v", body.Data)
			}
		})
	}
}

func TestKubernetesTerminalAuditReplayUsesSameScopeAsListing(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(terminalRecordingDir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(terminalRecordingDir, "finished.cast")
	const recording = `{"version":2}
[1,"o","test output"]
`
	if err := os.WriteFile(path, []byte(recording), 0600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name    string
		granted bool
		want    int
	}{
		{name: "ordinary user cannot replay peer", want: http.StatusNotFound},
		{name: "auditor can replay peer", granted: true, want: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := governanceHandlerDB(t)
			expectTerminalAuditPermission(mock, tc.granted)
			records := sqlmock.NewRows([]string{"id", "user_id", "status", "recording_path"})
			if tc.granted {
				mock.ExpectQuery("FROM `k8s_terminal_sessions` WHERE `k8s_terminal_sessions`.`id` = .").
					WithArgs(uint64(11), 1).WillReturnRows(records.AddRow(11, 80, model.SessionStatusCompleted, path))
			} else {
				mock.ExpectQuery("FROM `k8s_terminal_sessions` WHERE user_id = . AND `k8s_terminal_sessions`.`id` = .").
					WithArgs(uint(77), uint64(11), 1).WillReturnRows(records)
			}
			c, response := governanceHandlerContext(http.MethodGet, "")
			c.Params = gin.Params{{Key: "id", Value: "11"}}
			(&ResourceHandler{db: db}).PlayTerminalSession(c)
			if response.Code != tc.want {
				t.Fatalf("status %d, want %d: %s", response.Code, tc.want, response.Body.String())
			}
			if tc.granted && (response.Body.String() != recording || response.Header().Get("Cache-Control") != "no-store") {
				t.Fatalf("unexpected playback response: %s", response.Body.String())
			}
		})
	}
}

func TestKubernetesTerminalRecordingsStayInsideRootAndDoNotOverwrite(t *testing.T) {
	dir := t.TempDir()
	first, err := NewAsciinemaRecorder(dir, 120, 30)
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewAsciinemaRecorder(dir, 120, 30)
	if err != nil {
		_ = first.Close()
		t.Fatal(err)
	}
	firstPath := first.GetRecordingPath()
	if err := first.RecordOutput([]byte("output belongs to first")); err != nil {
		t.Fatal(err)
	}
	for _, recorder := range []*AsciinemaRecorder{first, second} {
		if err := recorder.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if firstPath == second.GetRecordingPath() {
		t.Fatal("concurrent terminal sessions shared a path")
	}

	f, info, err := openTerminalRecording(dir, firstPath)
	if err != nil {
		t.Fatal(err)
	}
	data, readErr := io.ReadAll(f)
	_ = f.Close()
	if readErr != nil || !strings.Contains(string(data), "output belongs to first") {
		t.Fatalf("incorrect recording: %v %s", readErr, data)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("got recording permissions %o", info.Mode().Perm())
	}
	outside := filepath.Join(t.TempDir(), "outside.cast")
	if err := os.WriteFile(outside, []byte("outside test data"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "escape.cast")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, outside} {
		if f, _, err := openTerminalRecording(dir, path); err == nil {
			_ = f.Close()
			t.Fatal("opened a recording outside the recordings root")
		}
	}

	canceled := 0
	writer := &terminalOutputWriter{recorder: first, onRecordingFailed: func() { canceled++ }}
	for range 2 {
		if n, err := writer.Write([]byte("not recorded")); n != 0 || err == nil {
			t.Fatal("privileged output continued after recorder failure")
		}
	}
	if canceled != 1 || writer.recordingError() == nil {
		t.Fatal("recording failure did not cancel the terminal")
	}
}
