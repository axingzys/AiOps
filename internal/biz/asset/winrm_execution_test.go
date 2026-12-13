package asset

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestWinRMHTTPNegotiatesSealingWithoutPlaintextFallback(t *testing.T) {
	for _, kind := range []string{"agent", "collector"} {
		t.Run(kind, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				body, _ := io.ReadAll(r.Body)
				if len(body) != 0 {
					t.Errorf("sent a SOAP body before negotiating encryption")
				}
				auth := r.Header.Get("Authorization")
				if !strings.HasPrefix(auth, "Negotiate ") {
					t.Errorf("expected NTLM negotiation, got a different authentication scheme")
				} else {
					message, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(auth, "Negotiate "))
					if err != nil || len(message) < 16 {
						t.Errorf("invalid NTLM negotiation message")
					} else if flags := binary.LittleEndian.Uint32(message[12:16]); flags&0x30 != 0x30 {
						t.Errorf("NTLM must negotiate signing and sealing, flags=%x", flags)
					}
				}
				w.Header().Set("WWW-Authenticate", "Negotiate")
				w.WriteHeader(http.StatusUnauthorized)
			}))
			defer server.Close()
			u, _ := url.Parse(server.URL)
			ip, portText, _ := net.SplitHostPort(u.Host)
			port, _ := strconv.Atoi(portText)
			host := &Host{IP: ip, OSType: OSTypeWindows, ManagementMode: ManagementModeWinRM, ManagementPort: port}
			credential := &Credential{Protocol: ManagementModeWinRM, Type: "password", Username: "administrator", Password: "test-secret-never-send-as-basic"}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			var err error
			if kind == "agent" {
				_, _, _, err = (&AgentUseCase{}).runWinRMPS(ctx, host, credential, "Write-Output 'ok'")
			} else {
				_, _, _, err = (&HostUseCase{}).runWinRMPS(ctx, host, credential, "Write-Output 'ok'")
			}
			if err == nil || strings.Contains(err.Error(), credential.Password) {
				t.Fatal("failed encryption negotiation must return an error without leaking the password")
			}
			if requests.Load() != 1 {
				t.Fatalf("expected one negotiation without Basic fallback; got %d requests", requests.Load())
			}
		})
	}
}

// This opt-in test only executes a read-only script on an explicitly supplied
// Windows endpoint. It covers encrypted stdin, long Unicode scripts, and a
// remote PATH that may not contain PowerShell's installation directory.
func TestWinRMEncryptedWindowsIntegration(t *testing.T) {
	ip := os.Getenv("OPSHUB_WINRM_TEST_HOST")
	if ip == "" {
		t.Skip("set OPSHUB_WINRM_TEST_HOST, USERNAME, PASSWORD and optional PORT")
	}
	username, password := os.Getenv("OPSHUB_WINRM_TEST_USERNAME"), os.Getenv("OPSHUB_WINRM_TEST_PASSWORD")
	if username == "" || password == "" {
		t.Fatal("explicit WinRM integration credentials are required")
	}
	port := 5985
	if raw := os.Getenv("OPSHUB_WINRM_TEST_PORT"); raw != "" {
		var err error
		port, err = strconv.Atoi(raw)
		if err != nil {
			t.Fatal(err)
		}
	}
	host := &Host{IP: ip, OSType: OSTypeWindows, ManagementMode: ManagementModeWinRM, ManagementPort: port}
	credential := &Credential{Protocol: ManagementModeWinRM, Type: "password", Username: username, Password: password}
	value := strings.Repeat("OpsHub 数据库升级", 1500)
	wantHash := fmt.Sprintf("%x", sha256.Sum256([]byte(value)))
	script := "$ErrorActionPreference='Stop'\n$value='" + value + "'\n" + `
$bytes=[Text.Encoding]::UTF8.GetBytes($value)
$hash=[Security.Cryptography.SHA256]::Create().ComputeHash($bytes)
Write-Output ([BitConverter]::ToString($hash).Replace('-','').ToLowerInvariant())
Write-Output ('PowerShell=' + (Get-Command powershell.exe -ErrorAction Stop).Source)
Write-Output ('AllowUnencrypted=' + (Get-Item WSMan:\localhost\Service\AllowUnencrypted).Value)
`
	installer := base64.StdEncoding.EncodeToString([]byte(renderAgentPowerShellScript("http://127.0.0.1", "syntax-test-token", 90, 60)))
	script += "$tokens=$null;$parseErrors=$null\n" +
		"[void][Management.Automation.Language.Parser]::ParseInput([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('" + installer + "')),[ref]$tokens,[ref]$parseErrors)\n" +
		"if($parseErrors.Count -gt 0){throw ($parseErrors|Out-String)}\nWrite-Output 'InstallerSyntax=valid'\n"
	for _, kind := range []string{"agent", "collector"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			var stdout, stderr string
			var exitCode int
			var err error
			if kind == "agent" {
				stdout, stderr, exitCode, err = (&AgentUseCase{}).runWinRMPS(ctx, host, credential, script)
			} else {
				stdout, stderr, exitCode, err = (&HostUseCase{}).runWinRMPS(ctx, host, credential, script)
			}
			if err != nil || exitCode != 0 {
				t.Fatalf("encrypted script failed: error=%v exit=%d stderr=%s", err, exitCode, stderr)
			}
			if !strings.Contains(stdout, wantHash) || !strings.Contains(stdout, "PowerShell=") || !strings.Contains(strings.ToLower(stdout), "allowunencrypted=false") || !strings.Contains(stdout, "InstallerSyntax=valid") {
				t.Fatalf("unexpected encrypted-script output: %s", stdout)
			}
		})
	}
}
