package asset

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/internal/conf"
	"github.com/ydcloud-dy/opshub/pkg/agentgateway"
)

func TestSiteGatewayHealthRequiresHTTPAuthorization(t *testing.T) {
	server := gin.New()
	svc := &AgentService{useCase: &assetbiz.AgentUseCase{}}
	server.GET("/health", svc.SiteGatewayHealth)
	res := httptest.NewRecorder()
	server.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/health", nil))
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("Agent callback probes must observe failed authorization: got HTTP %d", res.Code)
	}
}

func TestSiteGatewaySelfReportRequiresGatewayIdentity(t *testing.T) {
	router := gin.New()
	svc := &AgentService{useCase: &assetbiz.AgentUseCase{}}
	router.POST("/self-report", svc.SiteGatewaySelfReport)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/self-report", strings.NewReader(`{"hostId":2}`)))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated self report returned HTTP %d", recorder.Code)
	}
}

func TestSiteGatewayDefaultUpgradeModeBlocksOnlineTasks(t *testing.T) {
	server := gin.New()
	service := &AgentService{cfg: &conf.Config{}, useCase: &assetbiz.AgentUseCase{}}
	server.POST("/:id/upgrade", service.SiteGatewayStartUpgrade)
	server.POST("/upgrade/claim", service.SiteGatewayClaimUpgrade)
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/123/upgrade", http.StatusConflict},
		{"/upgrade/claim", http.StatusUnauthorized},
	} {
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(`{"version":"dev-current"}`)))
		if recorder.Code != tc.want {
			t.Errorf("%s: HTTP %d, want %d", tc.path, recorder.Code, tc.want)
		}
	}
}

func TestSiteGatewayBinaryKeepsLinuxAndServesWindowsArchive(t *testing.T) {
	root := t.TempDir()
	server := gin.New()
	svc := &AgentService{cfg: &conf.Config{Agent: conf.AgentConfig{BundleDir: root}}}
	server.GET("/binary/:arch", svc.SiteGatewayBinary)
	for _, item := range []struct {
		arch, name, contentType string
	}{
		{"amd64", "opshub-site-gateway-linux-amd64", "application/octet-stream"},
		{"arm64", "opshub-site-gateway-linux-arm64", "application/octet-stream"},
		{"windows-amd64", "opshub-site-gateway-windows-amd64.zip", "application/zip"},
	} {
		if err := os.WriteFile(filepath.Join(root, item.name), []byte(item.name), 0600); err != nil {
			t.Fatal(err)
		}
		out := httptest.NewRecorder()
		server.ServeHTTP(out, httptest.NewRequest(http.MethodGet, "/binary/"+item.arch, nil))
		if out.Code != http.StatusOK || out.Body.String() != item.name ||
			out.Header().Get("Content-Type") != item.contentType ||
			!strings.Contains(out.Header().Get("Content-Disposition"), item.name) {
			t.Fatalf("incorrect delivery for %s: HTTP %d, headers %v", item.arch, out.Code, out.Header())
		}
	}
}

func TestSiteGatewayBinaryServesTheSignedWindowsInstaller(t *testing.T) {
	root := t.TempDir()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rawKey, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	executable, installer := []byte("online executable"), []byte("signed Windows archive")
	digest := func(data []byte) string {
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	release := agentgateway.GatewayRelease{
		Product: "opshub-site-gateway", Protocol: 1, OS: "windows", Arch: "amd64",
		Version: "dev-signed", Size: int64(len(executable)), Digest: digest(executable), InstallerDigest: digest(installer),
	}
	manifest, err := json.Marshal(release)
	if err != nil {
		t.Fatal(err)
	}
	record, err := json.Marshal(agentgateway.SignedGatewayRelease{Manifest: manifest, Signature: ed25519.Sign(private, manifest)})
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		agentgateway.GatewayUpgradeKeyFile:       pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: rawKey}),
		agentgateway.WindowsGatewayReleaseFile:   record,
		agentgateway.WindowsGatewayBinaryFile:    executable,
		agentgateway.WindowsGatewayInstallerFile: installer,
		"opshub-site-gateway-windows-amd64.zip":  []byte("unsigned archive from another build"),
	} {
		if err := os.WriteFile(filepath.Join(root, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	server := gin.New()
	service := &AgentService{cfg: &conf.Config{Agent: conf.AgentConfig{BundleDir: root}}}
	server.GET("/binary/:arch", service.SiteGatewayBinary)
	server.GET("/installers", service.SiteGatewayInstallers)
	request := func(path string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		return response
	}
	info := request("/installers")
	if info.Code != http.StatusOK || !strings.Contains(info.Body.String(), digest(installer)) {
		t.Fatalf("unexpected package metadata: HTTP %d %s", info.Code, info.Body)
	}
	download := request("/binary/windows-amd64?version=dev-signed")
	if download.Code != http.StatusOK || !bytes.Equal(download.Body.Bytes(), installer) {
		t.Fatalf("served a different Windows package: HTTP %d %s", download.Code, download.Body)
	}
	if response := request("/binary/windows-amd64?version=dev-stale"); response.Code != http.StatusConflict {
		t.Fatalf("served a release after its version changed: HTTP %d", response.Code)
	}
	if err := os.WriteFile(filepath.Join(root, agentgateway.WindowsGatewayInstallerFile), []byte("bad archive"), 0600); err != nil {
		t.Fatal(err)
	}
	if response := request("/binary/windows-amd64"); response.Code != http.StatusServiceUnavailable {
		t.Fatalf("served a mismatched archive or fell back to the unsigned one: HTTP %d", response.Code)
	}
}

type deleteServiceGatewayStubRepo struct {
	assetbiz.AgentSiteGatewayRepo
	err       error
	deletedID uint
}

func (r *deleteServiceGatewayStubRepo) DeleteGateway(_ context.Context, id uint) error {
	r.deletedID = id
	return r.err
}

func TestSiteGatewayDeleteResponses(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name     string
		path     string
		repoErr  error
		wantCode int
		wantMsg  string
	}{
		{"invalid id", "/site-gateways/0", nil, http.StatusBadRequest, "无效的标识"},
		{"not found", "/site-gateways/2", assetbiz.ErrSiteGatewayNotFound, http.StatusNotFound, assetbiz.ErrSiteGatewayNotFound.Error()},
		{"enabled conflict", "/site-gateways/2", assetbiz.ErrSiteGatewayEnabled, http.StatusConflict, assetbiz.ErrSiteGatewayEnabled.Error()},
		{"hosts conflict", "/site-gateways/2", assetbiz.ErrSiteGatewayHasHosts, http.StatusConflict, assetbiz.ErrSiteGatewayHasHosts.Error()},
		{"self host conflict", "/site-gateways/2", assetbiz.ErrSiteGatewayHasSelfHost, http.StatusConflict, assetbiz.ErrSiteGatewayHasSelfHost.Error()},
		{"upgrade conflict", "/site-gateways/2", assetbiz.ErrSiteGatewayUpgradeActive, http.StatusConflict, assetbiz.ErrSiteGatewayUpgradeActive.Error()},
		{"unexpected error", "/site-gateways/2", errors.New("boom"), http.StatusInternalServerError, "删除站点网关失败"},
		{"success", "/site-gateways/2", nil, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &deleteServiceGatewayStubRepo{err: tc.repoErr}
			uc := &assetbiz.AgentUseCase{}
			uc.SetSiteGatewayRepo(repo)
			server := gin.New()
			svc := &AgentService{useCase: uc}
			server.DELETE("/site-gateways/:id", svc.SiteGatewayDelete)

			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, tc.path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("HTTP status = %d, want 200", rec.Code)
			}
			var body struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("unmarshal response: %v (%s)", err, rec.Body.String())
			}
			if body.Code != tc.wantCode {
				t.Fatalf("body.code = %d, want %d (message=%q)", body.Code, tc.wantCode, body.Message)
			}
			if tc.wantMsg != "" && body.Message != tc.wantMsg {
				t.Fatalf("body.message = %q, want %q", body.Message, tc.wantMsg)
			}
			if tc.wantCode == 0 && repo.deletedID != 2 {
				t.Fatalf("deletedID = %d, want 2", repo.deletedID)
			}
		})
	}
}
