package asset

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

type credentialCenterRepoStub struct {
	credential *Credential
	updated    *Credential
}

func (s *credentialCenterRepoStub) Create(_ context.Context, credential *Credential) error {
	s.credential = credential
	if s.credential.ID == 0 {
		s.credential.ID = 1
	}
	return nil
}
func (s *credentialCenterRepoStub) Update(_ context.Context, credential *Credential) error {
	s.updated = credential
	return nil
}
func (s *credentialCenterRepoStub) Delete(context.Context, uint) error { return nil }
func (s *credentialCenterRepoStub) GetByID(_ context.Context, _ uint) (*Credential, error) {
	return s.credential, nil
}
func (s *credentialCenterRepoStub) GetByIDDecrypted(_ context.Context, _ uint) (*Credential, error) {
	return s.credential, nil
}
func (s *credentialCenterRepoStub) List(context.Context, CredentialListQuery) ([]*Credential, int64, error) {
	return []*Credential{s.credential}, 1, nil
}
func (s *credentialCenterRepoStub) GetAll(context.Context) ([]*Credential, error) {
	return []*Credential{s.credential}, nil
}
func (s *credentialCenterRepoStub) ListBindings(context.Context, uint) ([]*CredentialBinding, error) {
	return nil, nil
}
func (s *credentialCenterRepoStub) GetUsageSummaries(_ context.Context, ids []uint) (map[uint]*CredentialUsageSummary, error) {
	result := make(map[uint]*CredentialUsageSummary, len(ids))
	for _, id := range ids {
		result[id] = &CredentialUsageSummary{}
	}
	return result, nil
}
func (s *credentialCenterRepoStub) UpdateVerification(context.Context, uint, time.Time, string) error {
	return nil
}
func (s *credentialCenterRepoStub) CreateAuditEvent(context.Context, *CredentialAuditEvent) error {
	return nil
}
func (s *credentialCenterRepoStub) ListSecretVersions(context.Context, uint) ([]*CredentialSecretVersion, error) {
	return nil, nil
}
func (s *credentialCenterRepoStub) ListAuditEvents(context.Context, uint, int) ([]*CredentialAuditEvent, error) {
	return nil, nil
}

func TestCredentialJSONNeverContainsSecretMaterial(t *testing.T) {
	credential := &Credential{
		ID:         7,
		Name:       "production",
		Password:   "password-must-not-leak",
		PrivateKey: "private-key-must-not-leak",
		Passphrase: "passphrase-must-not-leak",
	}
	raw, err := json.Marshal(credential)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	for _, secret := range []string{credential.Password, credential.PrivateKey, credential.Passphrase} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("credential JSON leaked secret: %s", raw)
		}
	}
}

func TestCredentialMetadataUpdateDoesNotMarkStoredCiphertextChanged(t *testing.T) {
	repo := &credentialCenterRepoStub{credential: &Credential{
		ID:           9,
		Name:         "before",
		Protocol:     "ssh",
		Type:         "password",
		Category:     CredentialCategoryHost,
		TargetType:   "linux",
		AuthMethod:   CredentialAuthPassword,
		Status:       CredentialStatusEnabled,
		Password:     "opshub:enc:v2:stored-ciphertext",
		VerifyStatus: CredentialVerifyHealthy,
	}}
	useCase := NewCredentialUseCase(repo, nil)
	err := useCase.Update(context.Background(), &CredentialRequest{
		ID:         9,
		Name:       "after",
		Protocol:   "ssh",
		Type:       "password",
		Category:   CredentialCategoryHost,
		TargetType: "linux",
		AuthMethod: CredentialAuthPassword,
		Status:     CredentialStatusEnabled,
	})
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if repo.updated == nil {
		t.Fatal("Update() did not persist metadata")
	}
	if repo.updated.PasswordChanged || repo.updated.PrivateKeyChanged || repo.updated.PassphraseChanged {
		t.Fatal("metadata update unexpectedly marked a secret as changed")
	}
	if repo.updated.Password != "opshub:enc:v2:stored-ciphertext" {
		t.Fatal("metadata update modified the stored ciphertext")
	}
}

func TestCredentialMetadataUpdateRejectsSecretMutation(t *testing.T) {
	repo := &credentialCenterRepoStub{credential: &Credential{ID: 1}}
	useCase := NewCredentialUseCase(repo, nil)
	err := useCase.Update(context.Background(), &CredentialRequest{ID: 1, Name: "valid name", Password: "new-secret"})
	if err == nil || !strings.Contains(err.Error(), "轮换接口") {
		t.Fatalf("Update() error = %v, want rotate-endpoint guidance", err)
	}
	if repo.updated != nil {
		t.Fatal("secret mutation reached metadata repository update")
	}
}

func TestCredentialCompatibilityUsesTargetAndPurpose(t *testing.T) {
	mysqlCredential := &Credential{
		Protocol:   "ssh",
		Type:       "password",
		Category:   CredentialCategoryDatabase,
		TargetType: "mysql",
		AuthMethod: CredentialAuthDBPassword,
		Status:     CredentialStatusEnabled,
	}
	if !IsCredentialCompatible(mysqlCredential, CredentialOptionQuery{TargetType: "mariadb", Purpose: "database.connection"}) {
		t.Fatal("mysql-compatible credential should be offered to MariaDB")
	}
	if IsCredentialCompatible(mysqlCredential, CredentialOptionQuery{TargetType: "linux", Purpose: "host.management", Protocol: "ssh"}) {
		t.Fatal("database credential must not be offered to a host")
	}

	legacySSH := &Credential{Protocol: "ssh", Type: "password", Category: CredentialCategoryLegacy, TargetType: CredentialCategoryLegacy}
	if !IsCredentialCompatible(legacySSH, CredentialOptionQuery{TargetType: "windows", Purpose: "host.management", Protocol: "ssh"}) {
		t.Fatal("legacy SSH credential should remain available for Windows-over-SSH compatibility")
	}
}

func TestValidateCredentialForBindingRejectsUnavailableOrIncompatible(t *testing.T) {
	expiredAt := time.Now().Add(-time.Minute)
	cases := []struct {
		name       string
		credential *Credential
		query      CredentialOptionQuery
		want       string
	}{
		{
			name:       "disabled",
			credential: &Credential{Category: CredentialCategoryHost, TargetType: "linux", Protocol: "ssh", Status: CredentialStatusDisabled},
			query:      CredentialOptionQuery{TargetType: "linux", Purpose: "host.management", Protocol: "ssh"},
			want:       "停用",
		},
		{
			name:       "expired",
			credential: &Credential{Category: CredentialCategoryHost, TargetType: "linux", Protocol: "ssh", Status: CredentialStatusEnabled, ExpiresAt: &expiredAt},
			query:      CredentialOptionQuery{TargetType: "linux", Purpose: "host.management", Protocol: "ssh"},
			want:       "过期",
		},
		{
			name:       "wrong purpose",
			credential: &Credential{Category: CredentialCategoryDatabase, TargetType: "mysql", Protocol: "ssh", Status: CredentialStatusEnabled},
			query:      CredentialOptionQuery{TargetType: "linux", Purpose: "host.management", Protocol: "ssh"},
			want:       "不兼容",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateCredentialForBinding(tc.credential, tc.query)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ValidateCredentialForBinding() error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestLegacyCredentialRequiresClassificationOutsideExplicitHostProtocol(t *testing.T) {
	legacy := &Credential{
		Protocol:   "ssh",
		Type:       "password",
		Category:   CredentialCategoryLegacy,
		TargetType: CredentialCategoryLegacy,
		Status:     CredentialStatusEnabled,
	}
	if err := ValidateCredentialForBinding(legacy, CredentialOptionQuery{TargetType: "mysql", Purpose: "database.connection"}); err == nil {
		t.Fatal("unclassified legacy credential must not be offered for a new database binding")
	}
	if err := ValidateCredentialForBinding(legacy, CredentialOptionQuery{TargetType: "windows", Purpose: "host.management", Protocol: "winrm"}); err == nil {
		t.Fatal("legacy SSH credential must not pass a WinRM binding")
	}
	if err := ValidateCredentialForBinding(legacy, CredentialOptionQuery{TargetType: "linux", Purpose: "backup.source", Protocol: "ssh"}); err == nil {
		t.Fatal("unclassified legacy credential must not be offered for a new file-backup binding")
	}
	if err := ValidateCredentialForBinding(legacy, CredentialOptionQuery{TargetType: "linux", Purpose: "host.management", Protocol: "ssh"}); err != nil {
		t.Fatalf("legacy SSH credential should remain compatible with an explicit SSH host binding: %v", err)
	}
}
