package deployer

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/ssl-cert/model"
)

func TestNginxDeploymentUsesFixedReload(t *testing.T) {
	valid := model.NginxSSHConfig{
		HostID: 7, CertPath: "/etc/ssl/example cert.pem", KeyPath: "/etc/ssl/example.key",
	}
	cases := []struct {
		name   string
		config model.NginxSSHConfig
		ok     bool
	}{
		{"default", valid, true},
		{"fixed custom binary", model.NginxSSHConfig{HostID: 7, CertPath: valid.CertPath, KeyPath: valid.KeyPath, NginxBin: "/opt/nginx/sbin/nginx", ReloadCommand: "/opt/nginx/sbin/nginx -s reload"}, true},
		{"unsupported reload", model.NginxSSHConfig{HostID: 7, CertPath: valid.CertPath, KeyPath: valid.KeyPath, ReloadCommand: "custom-reload"}, false},
		{"relative deployment path", model.NginxSSHConfig{HostID: 7, CertPath: "cert.pem", KeyPath: valid.KeyPath}, false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := json.Marshal(tt.config)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ParseNginxTarget(string(raw)); (err == nil) != tt.ok {
				t.Fatalf("unexpected deploy target result: %v", err)
			}
		})
	}
	if got := shellArgument("/etc/ssl/example cert.pem"); got != "'/etc/ssl/example cert.pem'" {
		t.Fatalf("deployment path not quoted: %s", got)
	}
}

type fakeK8sClient struct {
	rolloutErr error
}

func (f *fakeK8sClient) CreateOrUpdateSecret(_ context.Context, _, _ string, _ map[string][]byte, _ map[string]string) error {
	return nil
}

func (f *fakeK8sClient) GetSecret(_ context.Context, _, _ string) (map[string][]byte, error) {
	return nil, nil
}

func (f *fakeK8sClient) DeleteSecret(_ context.Context, _, _ string) error {
	return nil
}

func (f *fakeK8sClient) RolloutDeployment(_ context.Context, _, _ string) error {
	return f.rolloutErr
}

type fakeClusterGetter struct {
	client K8sClient
}

func (g *fakeClusterGetter) GetClusterClient(_ context.Context, _ uint) (K8sClient, error) {
	return g.client, nil
}

func TestK8sSecretDeployerReportsRolloutFailure(t *testing.T) {
	d := NewK8sSecretDeployer(&Dependencies{
		ClusterGetter: &fakeClusterGetter{client: &fakeK8sClient{rolloutErr: errors.New("deployments.apps \"gateway\" not found")}},
	})
	cfgRaw, _ := json.Marshal(model.K8sSecretConfig{
		ClusterID:      1,
		Namespace:      "prod",
		SecretName:     "gateway-tls",
		TriggerRollout: true,
		Deployments:    []string{"gateway"},
	})
	err := d.Deploy(context.Background(), &model.CertBundle{
		Certificate: "cert-pem",
		PrivateKey:  "key-pem",
	}, &model.DeployConfig{TargetConfig: string(cfgRaw)})
	if err == nil || !strings.Contains(err.Error(), "gateway") {
		t.Fatalf("expected rollout failure to be returned, got %v", err)
	}
}

type localShellNginxClient struct {
	failUploadOn string
	failNginxT   bool
}

func (c *localShellNginxClient) Execute(cmd string) (string, error) {
	if strings.HasSuffix(cmd, " -t") {
		if c.failNginxT {
			return "", errors.New("nginx -t failed")
		}
		return "ok", nil
	}
	if strings.HasSuffix(cmd, " -s reload") {
		return "reloaded", nil
	}
	out, err := exec.Command("sh", "-c", cmd).CombinedOutput()
	return string(out), err
}

func (c *localShellNginxClient) UploadFromReader(reader io.Reader, remotePath string) error {
	if c.failUploadOn != "" && strings.Contains(remotePath, c.failUploadOn) {
		return errors.New("simulated upload disconnect")
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		return err
	}
	return writeLocalBytes(remotePath, data)
}

func writeLocalBytes(target string, data []byte) error {
	cmd := exec.Command("sh", "-c", "cat > "+shellArgument(target))
	cmd.Stdin = strings.NewReader(string(data))
	return cmd.Run()
}

func generateTestCertPair(t *testing.T) (string, string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test.local"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	keyBytes, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyBytes})
	return string(certPEM), string(keyPEM)
}

func TestNginxDeployValidatesKeyPairAndRollsBackOnFailure(t *testing.T) {
	cert1, key1 := generateTestCertPair(t)
	cert2, key2 := generateTestCertPair(t)

	if err := validateCertBundleKeyPair(&model.CertBundle{Certificate: cert1, PrivateKey: key2}); err == nil {
		t.Fatal("expected mismatched cert and key to be rejected")
	}

	dir := t.TempDir()
	certPath := filepath.Join(dir, "server.crt")
	keyPath := filepath.Join(dir, "server.key")
	if err := writeLocalBytes(certPath, []byte(cert1)); err != nil {
		t.Fatal(err)
	}
	if err := writeLocalBytes(keyPath, []byte(key1)); err != nil {
		t.Fatal(err)
	}

	cfg := model.NginxSSHConfig{
		HostID:        1,
		CertPath:      certPath,
		KeyPath:       keyPath,
		NginxBin:      "nginx",
		BackupEnabled: true,
	}

	// 1. Mid-upload failure on key must leave original cert1/key1 intact
	err := deployNginxCertWithClient(&localShellNginxClient{failUploadOn: "server.key"}, &model.CertBundle{
		Certificate: cert2,
		PrivateKey:  key2,
	}, cfg, time.Now())
	if err == nil {
		t.Fatal("expected mid-upload failure")
	}
	gotCert, _ := exec.Command("cat", certPath).Output()
	gotKey, _ := exec.Command("cat", keyPath).Output()
	if string(gotCert) != cert1 || string(gotKey) != key1 {
		t.Fatalf("live cert/key became mismatched after upload failure")
	}

	// 2. nginx -t failure must automatically roll back both cert and key to cert1/key1
	err = deployNginxCertWithClient(&localShellNginxClient{failNginxT: true}, &model.CertBundle{
		Certificate: cert2,
		PrivateKey:  key2,
	}, cfg, time.Now())
	if err == nil {
		t.Fatal("expected nginx -t failure")
	}
	gotCert, _ = exec.Command("cat", certPath).Output()
	gotKey, _ = exec.Command("cat", keyPath).Output()
	if string(gotCert) != cert1 || string(gotKey) != key1 {
		t.Fatalf("live cert/key were not rolled back after nginx -t failure")
	}
}
