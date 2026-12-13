package asset

import (
	"bytes"
	"context"
	"crypto/subtle"
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	systembiz "github.com/ydcloud-dy/opshub/internal/biz/system"
	"github.com/ydcloud-dy/opshub/internal/conf"
	rbacservice "github.com/ydcloud-dy/opshub/internal/service/rbac"
	appLogger "github.com/ydcloud-dy/opshub/pkg/logger"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/ssh"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// All repositories below belong to this isolated fixture. Login, bcrypt,
// authentication middleware, host permission middleware, ticket consumption,
// host-key checks, websocket handling and SSH channels use production code.
type terminalMonitorIntegrationUsers struct {
	rbacbiz.UserRepo
	users map[string]rbacbiz.SysUser
}

func (r *terminalMonitorIntegrationUsers) UpdateLastLogin(context.Context, uint) error { return nil }

func (r *terminalMonitorIntegrationUsers) GetByUsername(_ context.Context, username string) (*rbacbiz.SysUser, error) {
	user, ok := r.users[username]
	if !ok {
		return nil, errors.New("unknown test user")
	}
	return &user, nil
}
func (*terminalMonitorIntegrationUsers) Update(context.Context, uint, rbacbiz.UserUpdate) error {
	return nil
}

type terminalMonitorIntegrationConfig struct{ systembiz.ConfigRepoInterface }

func (*terminalMonitorIntegrationConfig) GetByKey(_ context.Context, key string) (*systembiz.SysConfig, error) {
	return &systembiz.SysConfig{Key: key, Value: "false"}, nil
}
func (*terminalMonitorIntegrationConfig) GetByGroup(context.Context, string) ([]*systembiz.SysConfig, error) {
	return nil, nil
}

type terminalMonitorIntegrationAttempts struct {
	systembiz.LoginAttemptRepoInterface
}

func (*terminalMonitorIntegrationAttempts) IsLocked(context.Context, string) (bool, time.Time, error) {
	return false, time.Time{}, nil
}
func (*terminalMonitorIntegrationAttempts) ResetFailCount(context.Context, string) error { return nil }
func (*terminalMonitorIntegrationAttempts) IncrementFailCount(context.Context, string, int, int) error {
	return nil
}

type terminalMonitorIntegrationPermissions struct{ rbacbiz.AssetPermissionRepo }

func (*terminalMonitorIntegrationPermissions) CheckHostOperationPermission(_ context.Context, userID, hostID, operation uint) (bool, error) {
	return userID == 7 && hostID == 11 && operation == rbacbiz.PermissionTerminal, nil
}

type terminalMonitorIntegrationHost struct {
	assetbiz.HostRepo
	host assetbiz.Host
}

func (r *terminalMonitorIntegrationHost) GetByID(_ context.Context, id uint) (*assetbiz.Host, error) {
	if id != r.host.ID {
		return nil, errors.New("unknown test host")
	}
	copy := r.host
	return &copy, nil
}

type terminalMonitorIntegrationCredential struct {
	assetbiz.CredentialRepo
	credential assetbiz.Credential
}

func (r *terminalMonitorIntegrationCredential) GetByID(_ context.Context, id uint) (*assetbiz.Credential, error) {
	if id != r.credential.ID {
		return nil, errors.New("unknown test credential")
	}
	copy := r.credential
	return &copy, nil
}
func (r *terminalMonitorIntegrationCredential) GetByIDDecrypted(ctx context.Context, id uint) (*assetbiz.Credential, error) {
	return r.GetByID(ctx, id)
}

type terminalMonitorIntegrationSSH struct {
	address         string
	signer          ssh.Signer
	authentications atomic.Int32
	ptyRequests     atomic.Int32
	execRequests    atomic.Int32
	shellInput      atomic.Int64
}

// A tiny database/sql fixture keeps the production GORM host-key and audit
// code in the test without adding a database dependency or touching any server.
type terminalMonitorIntegrationSQL struct {
	address, publicKey, fingerprint string
	queries, inserts, updates       atomic.Int32
}
type terminalMonitorIntegrationSQLConn struct {
	state *terminalMonitorIntegrationSQL
}
type terminalMonitorIntegrationSQLRows struct {
	values []driver.Value
	sent   bool
}

func (s *terminalMonitorIntegrationSQL) Open(string) (driver.Conn, error) {
	return &terminalMonitorIntegrationSQLConn{state: s}, nil
}
func (*terminalMonitorIntegrationSQLConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepared statement not supported in test fixture")
}
func (*terminalMonitorIntegrationSQLConn) Close() error { return nil }
func (*terminalMonitorIntegrationSQLConn) Begin() (driver.Tx, error) {
	return nil, errors.New("transaction not supported in test fixture")
}
func (c *terminalMonitorIntegrationSQLConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if !strings.Contains(query, "FROM `ssh_terminal_host_keys`") || len(args) == 0 || fmt.Sprint(args[0].Value) != "11" {
		return nil, errors.New("unexpected query in isolated fixture")
	}
	c.state.queries.Add(1)
	return &terminalMonitorIntegrationSQLRows{values: []driver.Value{int64(11), c.state.address, c.state.publicKey, c.state.fingerprint, int64(7)}}, nil
}
func (c *terminalMonitorIntegrationSQLConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	if strings.HasPrefix(query, "INSERT INTO `ssh_terminal_sessions`") {
		c.state.inserts.Add(1)
		return terminalMonitorIntegrationSQLResult(19), nil
	}
	if strings.HasPrefix(query, "UPDATE `ssh_terminal_sessions`") {
		c.state.updates.Add(1)
		return terminalMonitorIntegrationSQLResult(19), nil
	}
	return nil, errors.New("unexpected write in isolated fixture")
}

type terminalMonitorIntegrationSQLResult int64

func (r terminalMonitorIntegrationSQLResult) LastInsertId() (int64, error) { return int64(r), nil }
func (terminalMonitorIntegrationSQLResult) RowsAffected() (int64, error)   { return 1, nil }
func (*terminalMonitorIntegrationSQLRows) Columns() []string {
	return []string{"host_id", "address", "public_key", "fingerprint", "trusted_by"}
}
func (*terminalMonitorIntegrationSQLRows) Close() error { return nil }
func (r *terminalMonitorIntegrationSQLRows) Next(dest []driver.Value) error {
	if r.sent {
		return io.EOF
	}
	r.sent = true
	copy(dest, r.values)
	return nil
}

func startTerminalMonitorIntegrationSSH(t *testing.T, password string) *terminalMonitorIntegrationSSH {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fixture := &terminalMonitorIntegrationSSH{address: listener.Addr().String(), signer: terminalTestSigner(t)}
	config := &ssh.ServerConfig{PasswordCallback: func(meta ssh.ConnMetadata, provided []byte) (*ssh.Permissions, error) {
		if meta.User() != "monitor-test" || subtle.ConstantTimeCompare(provided, []byte(password)) != 1 {
			return nil, errors.New("authentication failed")
		}
		fixture.authentications.Add(1)
		return nil, nil
	}}
	config.AddHostKey(fixture.signer)
	allowed := make(map[string]bool)
	for _, system := range []string{"", terminalMonitorSystemCommand} {
		for _, disks := range []string{"", terminalMonitorDiskCommand} {
			script := terminalMonitorCommand + system + disks + "\nexit 0\n"
			allowed["sh -c '"+strings.ReplaceAll(script, "'", "'\"'\"'")+"'"] = true
		}
	}
	done := make(chan struct{})
	var activeMu sync.Mutex
	var active net.Conn
	go func() {
		defer close(done)
		raw, err := listener.Accept()
		if err != nil {
			return
		}
		activeMu.Lock()
		active = raw
		activeMu.Unlock()
		server, channels, requests, err := ssh.NewServerConn(raw, config)
		if err != nil {
			raw.Close()
			return
		}
		defer server.Close()
		go ssh.DiscardRequests(requests)
		var workers sync.WaitGroup
		for incoming := range channels {
			channel, requests, err := incoming.Accept()
			if err != nil {
				continue
			}
			workers.Add(1)
			go func() {
				defer workers.Done()
				defer channel.Close()
				for request := range requests {
					switch request.Type {
					case "pty-req":
						fixture.ptyRequests.Add(1)
						request.Reply(true, nil)
					case "shell":
						request.Reply(true, nil)
						io.WriteString(channel, "isolated test terminal ready\r\n")
						buffer := make([]byte, 1024)
						for {
							n, readErr := channel.Read(buffer)
							fixture.shellInput.Add(int64(n))
							if n > 0 {
								channel.Write(buffer[:n])
							}
							if readErr != nil {
								return
							}
						}
					case "exec":
						var command struct{ Command string }
						if ssh.Unmarshal(request.Payload, &command) != nil || !allowed[command.Command] {
							request.Reply(false, nil)
							return
						}
						fixture.execRequests.Add(1)
						request.Reply(true, nil)
						ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
						// Only the exact, fixed, read-only production monitoring
						// commands can run on this temporary local SSH server.
						output, runErr := exec.CommandContext(ctx, "sh", "-c", command.Command).Output()
						cancel()
						channel.Write(output)
						status := uint32(0)
						if runErr != nil {
							status = 1
						}
						channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
						return
					default:
						request.Reply(false, nil)
					}
				}
			}()
		}
		workers.Wait()
	}()
	t.Cleanup(func() {
		listener.Close()
		activeMu.Lock()
		if active != nil {
			active.Close()
		}
		activeMu.Unlock()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("temporary SSH server did not stop")
		}
	})
	return fixture
}

func TestTerminalMonitorAuthenticatedHTTPWebSocketSSHIntegration(t *testing.T) {
	t.Run("direct", func(t *testing.T) { testTerminalMonitorIntegration(t, false) })
	t.Run("site gateway", func(t *testing.T) { testTerminalMonitorIntegration(t, true) })
}

func testTerminalMonitorIntegration(t *testing.T, site bool) {
	if runtime.GOOS != "linux" {
		t.Skip("integration samples Linux /proc over a temporary local SSH server")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("POSIX shell unavailable")
	}
	gin.SetMode(gin.TestMode)
	oldLog, oldSugar := appLogger.Log, appLogger.Sugar
	appLogger.Log = zap.NewNop()
	appLogger.Sugar = appLogger.Log.Sugar()
	t.Cleanup(func() { appLogger.Log, appLogger.Sugar = oldLog, oldSugar })

	loginPassword, sshPassword := uuid.NewString(), uuid.NewString()
	hash, err := bcrypt.GenerateFromPassword([]byte(loginPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	users := &terminalMonitorIntegrationUsers{users: map[string]rbacbiz.SysUser{
		"operator": {Model: gorm.Model{ID: 7}, Username: "operator", Password: string(hash), Status: 1},
		"viewer":   {Model: gorm.Model{ID: 8}, Username: "viewer", Password: string(hash), Status: 1},
	}}
	auth := rbacservice.NewAuthService(uuid.NewString(), nil)
	login := rbacservice.NewUserService(rbacbiz.NewUserUseCase(users), auth)
	// This isolated test configuration uses the supported no-captcha profile;
	// it never changes deployment configuration or generates a login token itself.
	login.SetConfigUseCase(systembiz.NewConfigUseCase(&terminalMonitorIntegrationConfig{}, &terminalMonitorIntegrationAttempts{}))
	middleware := rbacservice.NewAuthMiddleware(auth)
	var operatorDisabled atomic.Bool
	middleware.SetActiveUserCheck(func(_ context.Context, userID uint) (bool, error) {
		for _, user := range users.users {
			if user.ID == userID {
				return user.Status == 1 && (userID != 7 || !operatorDisabled.Load()), nil
			}
		}
		return false, nil
	})
	middleware.SetAssetPermissionRepo(&terminalMonitorIntegrationPermissions{})

	remote := startTerminalMonitorIntegrationSSH(t, sshPassword)
	address, portText, err := net.SplitHostPort(remote.address)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portText)
	hosts := &terminalMonitorIntegrationHost{host: assetbiz.Host{Model: gorm.Model{ID: 11}, Name: "isolated-test", IP: address, Port: port, SSHUser: "monitor-test", CredentialID: 5, OSType: assetbiz.OSTypeLinux, ManagementMode: assetbiz.ManagementModeSSH}}
	credentials := &terminalMonitorIntegrationCredential{credential: assetbiz.Credential{ID: 5, Type: "password", Protocol: "ssh", Password: sshPassword}}
	if site {
		hosts.host.AgentSiteGatewayID = 9
		hosts.host.IP = "192.0.2.95"
	}
	hostUC := assetbiz.NewHostUseCase(hosts, credentials, nil, nil, nil, nil, conf.PrometheusConfig{}, nil)

	sqlFixture := &terminalMonitorIntegrationSQL{address: net.JoinHostPort(hosts.host.IP, portText), publicKey: base64.StdEncoding.EncodeToString(remote.signer.PublicKey().Marshal()), fingerprint: ssh.FingerprintSHA256(remote.signer.PublicKey())}
	driverName := "terminal-monitor-test-" + uuid.NewString()
	sql.Register(driverName, sqlFixture)
	sqlDB, err := sql.Open(driverName, "isolated-memory-fixture")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true}), &gorm.Config{SkipDefaultTransaction: true, Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	manager := NewTerminalManager(hostUC, db, newTerminalRecordingStore(conf.TerminalConfig{RecordingPath: t.TempDir()}))
	server := &HTTPServer{terminalManager: manager, terminalTickets: newTerminalTicketStore(terminalTicketTTL), authMiddleware: middleware}
	router := gin.New()
	var gatewayToken string
	if site {
		gatewayToken = registerTerminalIntegrationGateway(router, manager, hosts)
	}
	router.POST("/api/v1/public/login", login.Login)
	router.POST("/api/v1/asset/terminal/:id/ticket", middleware.AuthRequired(), middleware.RequireHostPermission(rbacbiz.PermissionTerminal), server.IssueTerminalTicket)
	closed := make(chan struct{})
	router.GET("/api/v1/public/asset/terminal/:id", func(c *gin.Context) { defer close(closed); server.HandleSSHConnection(c) })
	httpServer := httptest.NewServer(router)
	t.Cleanup(httpServer.Close)
	client := &http.Client{Timeout: 5 * time.Second}
	bearer := ""
	request := func(path, body string) (int, map[string]any) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, httpServer.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var result map[string]any
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, result
	}
	if _, body := request("/api/v1/asset/terminal/11/ticket", "{}"); body["code"] != float64(http.StatusUnauthorized) {
		t.Fatal("anonymous ticket request was not rejected")
	}
	loginAs := func(username, password string) map[string]any {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"username": username, "password": password})
		bearer = ""
		_, response := request("/api/v1/public/login", string(body))
		if data, ok := response["data"].(map[string]any); ok {
			bearer, _ = data["token"].(string)
		}
		return response
	}
	loginAs("operator", "incorrect-test-password")
	if _, body := request("/api/v1/asset/terminal/11/ticket", "{}"); body["code"] != float64(http.StatusUnauthorized) {
		t.Fatal("incorrect password produced a usable session")
	}
	loginAs("viewer", loginPassword)
	if _, body := request("/api/v1/asset/terminal/11/ticket", "{}"); body["code"] != float64(http.StatusForbidden) {
		t.Fatal("viewer ticket request was not rejected")
	}
	loginResponse := loginAs("operator", loginPassword)
	if data, ok := loginResponse["data"].(map[string]any); !ok || data["token"] == "" {
		t.Fatal("normal password login failed")
	}
	if _, body := request("/api/v1/asset/terminal/12/ticket", "{}"); body["code"] != float64(http.StatusForbidden) {
		t.Fatal("host-bound permission was bypassed")
	}
	status, ticketResponse := request("/api/v1/asset/terminal/11/ticket", "{}")
	if status != http.StatusOK {
		t.Fatalf("authorized ticket request = %d", status)
	}
	ticketData, ok := ticketResponse["data"].(map[string]any)
	if !ok {
		t.Fatal("ticket endpoint did not return data")
	}
	ticket, ok := ticketData["ticket"].(string)
	if !ok || ticket == "" {
		t.Fatal("ticket endpoint did not issue a ticket")
	}
	dialer := websocket.Dialer{Subprotocols: []string{terminalWSSubprotocol, terminalTicketPrefix + ticket}, HandshakeTimeout: 5 * time.Second}
	ws, _, err := dialer.Dial("ws"+strings.TrimPrefix(httpServer.URL, "http")+"/api/v1/public/asset/terminal/11?events=1", http.Header{"Origin": []string{httpServer.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	if site {
		attachTerminalIntegrationGateway(t, httpServer.URL, gatewayToken, remote.address, hosts.host)
	}
	ws.SetReadDeadline(time.Now().Add(12 * time.Second))
	type frame struct {
		kind int
		data []byte
		err  error
	}
	frames := make(chan frame, 8)
	go func() {
		defer close(frames)
		for {
			kind, data, err := ws.ReadMessage()
			frames <- frame{kind, data, err}
			if err != nil {
				return
			}
		}
	}()
	nextEvent := func(kind string) map[string]json.RawMessage {
		t.Helper()
		for {
			select {
			case frame := <-frames:
				if frame.err != nil {
					t.Fatal(frame.err)
				}
				if frame.kind != websocket.TextMessage {
					continue
				}
				var event map[string]json.RawMessage
				if err := json.Unmarshal(frame.data, &event); err != nil {
					t.Fatal(err)
				}
				var eventType string
				json.Unmarshal(event["type"], &eventType)
				if eventType == kind {
					return event
				}
			case <-time.After(8 * time.Second):
				t.Fatalf("waiting for %s event", kind)
			}
		}
	}
	ready := nextEvent("status")
	if string(ready["status"]) != `"ready"` {
		t.Fatalf("terminal failed before subscription: %s", ready["message"])
	}
	if site && string(ready["siteGateway"]) != `"fixture-gateway"` {
		t.Fatal("terminal did not report the selected gateway")
	}
	if err := ws.WriteJSON(map[string]any{"type": "monitor_subscribe", "enabled": true, "subscriptionId": "integration"}); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 2; index++ {
		data, _ := json.Marshal(nextEvent("monitor"))
		var event terminalMonitorEvent
		if err := json.Unmarshal(data, &event); err != nil {
			t.Fatal(err)
		}
		if event.Status != "ready" || event.SubscriptionID != "integration" || event.Snapshot == nil || event.Snapshot.CPU == nil || event.Snapshot.Memory == nil || len(event.Snapshot.Network) == 0 {
			t.Fatalf("unexpected monitor state: %s %s", event.Status, event.Message)
		}
		if index == 0 && event.Snapshot.CPU.UsagePercent != nil {
			t.Fatal("first frame CPU should be sampling")
		}
		if index == 1 && (event.Snapshot.CPU.UsagePercent == nil || event.Snapshot.Network[0].ReceiveBytesPerSecond == nil) {
			t.Fatal("second real sample did not produce delta metrics")
		}
	}
	if err := ws.WriteJSON(map[string]any{"type": "monitor_subscribe", "enabled": false, "subscriptionId": "integration"}); err != nil {
		t.Fatal(err)
	}
	if remote.shellInput.Load() != 0 {
		t.Fatal("monitor control frames leaked into the shell")
	}
	// The fixture echoes bytes without running them as commands. Echo proves the
	// websocket reader processed unsubscribe and the interactive channel survives.
	probe := []byte("terminal-probe")
	if err := ws.WriteMessage(websocket.BinaryMessage, probe); err != nil {
		t.Fatal(err)
	}
	for {
		frame := <-frames
		if frame.err != nil {
			t.Fatal(frame.err)
		}
		if frame.kind == websocket.BinaryMessage && bytes.Contains(frame.data, probe) {
			break
		}
	}
	select {
	case frame := <-frames:
		if frame.err != nil {
			t.Fatal(frame.err)
		}
		t.Fatalf("unexpected frame after unsubscribe (kind=%d)", frame.kind)
	case <-time.After(terminalMonitorInterval + 200*time.Millisecond):
	}
	if remote.execRequests.Load() != 2 || remote.ptyRequests.Load() != 1 || remote.authentications.Load() != 1 {
		t.Fatalf("expected one authenticated SSH connection, one PTY, two isolated samples; got auth=%d pty=%d exec=%d", remote.authentications.Load(), remote.ptyRequests.Load(), remote.execRequests.Load())
	}
	if site {
		ws.Close()
	} else {
		operatorDisabled.Store(true)
	}
	select {
	case <-closed:
	case <-time.After(8 * time.Second):
		t.Fatal("terminal remained open after disconnect or account disable")
	}
	if sqlFixture.queries.Load() != 1 || sqlFixture.inserts.Load() != 1 || sqlFixture.updates.Load() != 1 {
		t.Fatalf("host-key check and audit lifecycle incomplete: queries=%d inserts=%d updates=%d", sqlFixture.queries.Load(), sqlFixture.inserts.Load(), sqlFixture.updates.Load())
	}
	manager.mu.RLock()
	activeSessions := len(manager.sessions)
	manager.mu.RUnlock()
	if activeSessions != 0 {
		t.Fatal("terminal session was not cleaned up")
	}
	t.Log("real password login → host permission → ticket → WebSocket ready → isolated SSH /proc samples → unsubscribe → interactive echo → clean disconnect passed")
}
