package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"strings"
	"testing"

	assetbiz "github.com/ydcloud-dy/opshub/internal/biz/asset"
	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
	gossh "golang.org/x/crypto/ssh"
	"gorm.io/gorm"
)

type fileBackupHostRepoStub struct {
	assetbiz.HostRepo
	host *assetbiz.Host
	err  error
}

func (r fileBackupHostRepoStub) GetByID(_ context.Context, id uint) (*assetbiz.Host, error) {
	if r.err != nil {
		return nil, r.err
	}
	if r.host == nil || r.host.ID != id {
		return nil, errors.New("host not found")
	}
	clone := *r.host
	return &clone, nil
}

type fileBackupCredentialRepoStub struct {
	assetbiz.CredentialRepo
	credential *assetbiz.Credential
	err        error
}

func (r fileBackupCredentialRepoStub) GetByID(_ context.Context, id uint) (*assetbiz.Credential, error) {
	return r.get(id)
}

func (r fileBackupCredentialRepoStub) GetByIDDecrypted(_ context.Context, id uint) (*assetbiz.Credential, error) {
	return r.get(id)
}

func (r fileBackupCredentialRepoStub) get(id uint) (*assetbiz.Credential, error) {
	if r.err != nil {
		return nil, r.err
	}
	if r.credential == nil || r.credential.ID != id {
		return nil, errors.New("credential not found")
	}
	clone := *r.credential
	return &clone, nil
}

func TestResolveSSHConnectionMetadataRejectsDirectRemoteTarget(t *testing.T) {
	svc := &FileBackupService{}
	policy := &model.FileBackupPolicy{
		SourceType: model.FileBackupSourceSSHHost,
		SourceConfig: model.FileBackupSourceConfig{
			Host:         "attacker.example",
			CredentialID: 99,
			Paths:        []string{"/data/backups"},
		},
	}

	_, err := svc.resolveSSHConnectionMetadata(context.Background(), policy)
	if err == nil || !strings.Contains(err.Error(), "已授权的资产主机") {
		t.Fatalf("expected direct remote target to be rejected, got %v", err)
	}
}

func TestResolveSSHConnectionMetadataUsesAssetBinding(t *testing.T) {
	_, fingerprint := newTestSSHHostKey(t)
	svc := &FileBackupService{
		hostRepo: fileBackupHostRepoStub{host: &assetbiz.Host{
			Model:                  gorm.Model{ID: 7},
			Name:                   "backup-node",
			OSType:                 assetbiz.OSTypeLinux,
			IP:                     "192.0.2.17",
			Port:                   22,
			ManagementMode:         assetbiz.ManagementModeSSH,
			ManagementPort:         2222,
			ManagementCredentialID: 12,
			SSHUser:                "asset-user",
		}},
		credentialRepo: fileBackupCredentialRepoStub{credential: &assetbiz.Credential{
			ID:         12,
			Protocol:   assetbiz.ManagementModeSSH,
			Type:       "password",
			Category:   assetbiz.CredentialCategoryHost,
			TargetType: "linux",
			AuthMethod: assetbiz.CredentialAuthPassword,
			Status:     assetbiz.CredentialStatusEnabled,
			Username:   "credential-user",
		}},
	}
	policy := &model.FileBackupPolicy{
		SourceType: model.FileBackupSourceSSHHost,
		SourceConfig: model.FileBackupSourceConfig{
			AssetHostID:        7,
			Host:               "attacker.example",
			Port:               2022,
			Username:           "attacker",
			CredentialID:       99,
			Paths:              []string{"/data/backups"},
			HostKeyFingerprint: fingerprint,
		},
	}

	conn, err := svc.resolveSSHConnectionMetadata(context.Background(), policy)
	if err != nil {
		t.Fatalf("resolveSSHConnectionMetadata returned error: %v", err)
	}
	if conn.RemoteHost != "192.0.2.17" || conn.Port != 2222 || conn.Username != "asset-user" || conn.CredentialID != 12 {
		t.Fatalf("request overrides escaped the asset binding: %+v", conn)
	}
	if !policy.SourceConfig.StrictHostKeyCheck || policy.SourceConfig.HostKeyFingerprint != fingerprint {
		t.Fatalf("host-key pin was not canonicalized: %+v", policy.SourceConfig)
	}
}

func TestResolveSSHConnectionMetadataRejectsUnavailableCredential(t *testing.T) {
	_, fingerprint := newTestSSHHostKey(t)
	svc := &FileBackupService{
		hostRepo: fileBackupHostRepoStub{host: &assetbiz.Host{
			Model:          gorm.Model{ID: 7},
			OSType:         assetbiz.OSTypeLinux,
			IP:             "192.0.2.17",
			ManagementMode: assetbiz.ManagementModeSSH,
			CredentialID:   12,
		}},
		credentialRepo: fileBackupCredentialRepoStub{credential: &assetbiz.Credential{
			ID:         12,
			Protocol:   assetbiz.ManagementModeSSH,
			Type:       "password",
			Category:   assetbiz.CredentialCategoryHost,
			TargetType: "linux",
			AuthMethod: assetbiz.CredentialAuthPassword,
			Status:     assetbiz.CredentialStatusDisabled,
		}},
	}
	policy := &model.FileBackupPolicy{
		SourceType: model.FileBackupSourceSSHHost,
		SourceConfig: model.FileBackupSourceConfig{
			AssetHostID:        7,
			Paths:              []string{"/data/backups"},
			HostKeyFingerprint: fingerprint,
		},
	}

	_, err := svc.resolveSSHConnectionMetadata(context.Background(), policy)
	if err == nil || !strings.Contains(err.Error(), "凭据已停用") {
		t.Fatalf("expected disabled credential to be rejected, got %v", err)
	}
}

func TestPinnedSSHHostKeyCallback(t *testing.T) {
	key, fingerprint := newTestSSHHostKey(t)
	callback, err := pinnedSSHHostKeyCallback(fingerprint)
	if err != nil {
		t.Fatalf("pinnedSSHHostKeyCallback returned error: %v", err)
	}
	if err := callback("backup.example", &net.TCPAddr{}, key); err != nil {
		t.Fatalf("matching host key was rejected: %v", err)
	}

	otherKey, _ := newTestSSHHostKey(t)
	if err := callback("backup.example", &net.TCPAddr{}, otherKey); err == nil {
		t.Fatal("mismatched host key was accepted")
	}
	if _, err := pinnedSSHHostKeyCallback(""); err == nil {
		t.Fatal("missing host-key fingerprint was accepted")
	}
}

func newTestSSHHostKey(t *testing.T) (gossh.PublicKey, string) {
	t.Helper()
	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := gossh.NewPublicKey(publicKey)
	if err != nil {
		t.Fatal(err)
	}
	return key, gossh.FingerprintSHA256(key)
}
