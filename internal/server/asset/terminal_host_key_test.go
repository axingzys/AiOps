package asset

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/gorilla/websocket"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"golang.org/x/crypto/ssh"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type memoryTerminalKeys struct {
	key     *assetbiz.TerminalHostKey
	loadErr error
	saveErr error
}

func (s *memoryTerminalKeys) Load(context.Context, uint) (*assetbiz.TerminalHostKey, error) {
	return s.key, s.loadErr
}
func (s *memoryTerminalKeys) Trust(_ context.Context, next, _ *assetbiz.TerminalHostKey) error {
	if s.saveErr != nil {
		return s.saveErr
	}
	s.key = next
	return nil
}

func terminalTestSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func TestTerminalHostKeyVerification(t *testing.T) {
	ctx := context.Background()
	store := &memoryTerminalKeys{}
	first, changed := terminalTestSigner(t).PublicKey(), terminalTestSigner(t).PublicKey()
	verify := func(key ssh.PublicKey, approve terminalHostKeyApproval) error {
		return terminalHostKeyCallback(ctx, store, 12, 7, "192.0.2.1:22", approve)("", nil, key)
	}
	if err := verify(first, nil); err == nil || store.key != nil {
		t.Fatal("an unknown key must not be trusted without approval")
	}
	if err := verify(first, func(status terminalStatus) error {
		if status.Fingerprint != ssh.FingerprintSHA256(first) || status.PreviousFingerprint != "" || status.Address != "192.0.2.1:22" {
			t.Fatalf("unexpected first-use challenge: %+v", status)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if store.key.HostID != 12 || store.key.TrustedBy != 7 {
		t.Fatal("trust must be bound to the asset and operator")
	}
	if err := verify(first, func(terminalStatus) error { t.Fatal("matching key requested approval"); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := verify(changed, func(status terminalStatus) error {
		if status.PreviousFingerprint != ssh.FingerprintSHA256(first) || status.Fingerprint != ssh.FingerprintSHA256(changed) {
			t.Fatalf("changed key must show old and new fingerprints: %+v", status)
		}
		return errors.New("declined")
	}); err == nil || store.key.Fingerprint != ssh.FingerprintSHA256(first) {
		t.Fatal("declining a changed key must preserve the original pin")
	}
	store.saveErr = errors.New("database unavailable")
	if err := verify(changed, func(terminalStatus) error { return nil }); err == nil {
		t.Fatal("persistence failure must fail closed")
	}
	store.saveErr = nil
	if err := verify(changed, func(terminalStatus) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if store.key.Fingerprint != ssh.FingerprintSHA256(changed) {
		t.Fatal("confirmed key change was not saved")
	}
	if err := terminalHostKeyCallback(ctx, store, 12, 7, "192.0.2.2:22", nil)("", nil, changed); err == nil {
		t.Fatal("changing the asset address must require confirmation again")
	}
	store.loadErr = errors.New("database unavailable")
	if err := verify(changed, nil); err == nil {
		t.Fatal("storage errors must never bypass verification")
	}
}

func TestTerminalHostKeyApprovalProtocol(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		wantSuccess   bool
	}{
		{"accept matching key", `{"type":"host_key_response","accept":true,"fingerprint":"SHA256:current"}`, true},
		{"reject changed response", `{"type":"host_key_response","accept":true,"fingerprint":"SHA256:old"}`, false},
		{"decline", `{"type":"host_key_response","accept":false,"fingerprint":"SHA256:current"}`, false},
		{"ordinary terminal input", `echo hello`, false},
		{"wrong message type", `{"type":"input","accept":true,"fingerprint":"SHA256:current"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := make(chan error, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					result <- err
					return
				}
				defer conn.Close()
				result <- approveTerminalHostKey(conn, terminalStatus{Status: "host_key", Fingerprint: "SHA256:current", PreviousFingerprint: "SHA256:old"})
			}))
			defer server.Close()
			client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			var challenge terminalStatus
			if err := client.ReadJSON(&challenge); err != nil {
				t.Fatal(err)
			}
			if challenge.Type != "status" || challenge.Status != "host_key" || challenge.PreviousFingerprint != "SHA256:old" {
				t.Fatalf("unexpected challenge: %+v", challenge)
			}
			if err := client.WriteMessage(websocket.TextMessage, []byte(tc.message)); err != nil {
				t.Fatal(err)
			}
			if err := <-result; (err == nil) != tc.wantSuccess {
				t.Fatalf("approval success = %v, wanted %v: %v", err == nil, tc.wantSuccess, err)
			}
		})
	}
}

func TestTerminalHostKeyCheckedBeforeSSHAuthentication(t *testing.T) {
	for _, accept := range []bool{false, true} {
		t.Run(map[bool]string{false: "reject", true: "accept"}[accept], func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			var mu sync.Mutex
			authenticated := false
			serverConfig := &ssh.ServerConfig{PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
				mu.Lock()
				authenticated = true
				mu.Unlock()
				return nil, nil
			}}
			serverConfig.AddHostKey(terminalTestSigner(t))
			done := make(chan struct{})
			go func() {
				defer close(done)
				raw, err := listener.Accept()
				if err != nil {
					return
				}
				defer raw.Close()
				conn, _, _, err := ssh.NewServerConn(raw, serverConfig)
				if err == nil {
					_ = conn.Close()
				}
			}()
			store := &memoryTerminalKeys{}
			config := &ssh.ClientConfig{User: "test", Auth: []ssh.AuthMethod{ssh.Password("test")},
				HostKeyCallback: terminalHostKeyCallback(context.Background(), store, 1, 7, listener.Addr().String(), func(terminalStatus) error {
					if !accept {
						return errors.New("declined")
					}
					return nil
				})}
			client, err := dialTerminalSSH(context.Background(), listener.Addr().String(), config)
			if client != nil {
				_ = client.Close()
			}
			<-done
			mu.Lock()
			gotAuth := authenticated
			mu.Unlock()
			if gotAuth != accept || (err == nil) != accept {
				t.Fatalf("accept=%v, authentication=%v, handshake error=%v", accept, gotAuth, err)
			}
		})
	}
}

// This runs only against an explicitly named disposable database. It verifies
// the actual MySQL migration and concurrent first-use/change confirmations.
func TestTerminalHostKeyDatabase(t *testing.T) {
	dsn := os.Getenv("OPSHUB_TERMINAL_TEST_DSN")
	if dsn == "" {
		t.Skip("OPSHUB_TERMINAL_TEST_DSN is not set")
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil || cfg.DBName != "terminal_workspace_test" {
		t.Fatal("requires the disposable terminal_workspace_test database")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	defer sqlDB.Close()
	if err := db.AutoMigrate(&assetbiz.TerminalHostKey{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("DELETE FROM ssh_terminal_host_keys").Error; err != nil {
		t.Fatal(err)
	}
	store := terminalDBHostKeyStore{db: db}
	ctx := context.Background()
	makeKey := func(value string) *assetbiz.TerminalHostKey {
		return &assetbiz.TerminalHostKey{HostID: 1, Address: "192.0.2.1:22", PublicKey: value, Fingerprint: "SHA256:" + value, TrustedBy: 7}
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, key := range []string{"first", "other"} {
		wg.Add(1)
		go func(key string) { defer wg.Done(); results <- store.Trust(ctx, makeKey(key), nil) }(key)
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent different first-use keys: %d successes, want 1", successes)
	}
	previous, err := store.Load(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Trust(ctx, makeKey(previous.PublicKey), nil); err != nil {
		t.Fatalf("concurrent approval of identical keys must be idempotent: %v", err)
	}
	// Change to a key that differs only in case. MySQL's default collation must
	// not allow a stale confirmation to replace the changed public key.
	next := makeKey(strings.ToUpper(previous.PublicKey))
	if err := store.Trust(ctx, next, previous); err != nil {
		t.Fatal(err)
	}
	if err := store.Trust(ctx, makeKey("stale"), previous); err == nil {
		t.Fatal("stale key confirmation replaced the newer pin")
	}
	stored, err := store.Load(ctx, 1)
	if err != nil || stored.PublicKey != next.PublicKey || stored.TrustedBy != 7 || stored.CreatedAt.IsZero() {
		t.Fatalf("pin persistence failed: %+v %v", stored, err)
	}
}
