package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func TestCICredentialBoundsAndTokenRedaction(t *testing.T) {
	req := CICredentialRequest{Name: "build", Target: model.ResourceRef{ClusterID: 1, APIGroup: "apps", Version: "v1", Kind: "Deployment", Resource: "deployments", Namespace: "team", Name: "web", UID: "uid", ResourceVersion: "10"}, Container: "web"}
	if err := validateCICredential(&req); err != nil || req.TTLSeconds != 3600 {
		t.Fatal("default credential invalid")
	}
	req.TTLSeconds = 86401
	if validateCICredential(&req) == nil {
		t.Fatal("unbounded delegation accepted")
	}
	cred := model.CIReleaseCredential{TokenHash: "PRIVATE"}
	encoded, _ := json.Marshal(cred)
	if strings.Contains(string(encoded), "PRIVATE") {
		t.Fatal("credential hash exposed")
	}
	if ciTokenHash("a") == ciTokenHash("b") || len(ciTokenHash("a")) != 64 {
		t.Fatal("invalid credential digest")
	}
}

func TestCICredentialMySQLExpiryRevocationAndTargetBinding(t *testing.T) {
	db := resourceOperationMySQLDB(t)
	if err := MigrateCIReleaseCredentials(db); err != nil {
		t.Fatal(err)
	}
	s := NewCIReleaseService(db, nil)
	ctx := context.Background()
	token := "oci_" + strings.Repeat("a", 64)
	cred := model.CIReleaseCredential{ID: uuid.NewString(), ActorID: 98765123, Name: "fixture", TokenHash: ciTokenHash(token + uuid.NewString()), Target: model.ResourceRef{ClusterID: 77, APIGroup: "apps", Resource: "deployments", Namespace: "team", Name: "web", UID: "uid"}, Container: "web", ExpiresAt: time.Now().UTC().Add(time.Hour)}
	if err := db.Create(&cred).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Delete(&model.CIReleaseCredential{}, "id = ?", cred.ID) })
	if err := s.Check(ctx, cred.ID, cred.ActorID, cred.Target, "web"); err != nil {
		t.Fatal(err)
	}
	changed := cred.Target
	changed.UID = "recreated"
	if !errors.Is(s.Check(ctx, cred.ID, cred.ActorID, changed, "web"), ErrCICredentialDenied) {
		t.Fatal("recreated target accepted")
	}
	if s.Check(ctx, cred.ID, cred.ActorID, cred.Target, "sidecar") == nil {
		t.Fatal("different container accepted")
	}
	if s.Check(ctx, cred.ID, cred.ActorID+1, cred.Target, "web") == nil {
		t.Fatal("different actor accepted")
	}
	if err := db.Model(&cred).Update("revoked_at", time.Now().UTC()).Error; err != nil {
		t.Fatal(err)
	}
	if s.Check(ctx, cred.ID, cred.ActorID, cred.Target, "web") == nil {
		t.Fatal("revoked credential accepted")
	}
	if err := db.Model(&cred).Updates(map[string]any{"revoked_at": nil, "expires_at": time.Now().UTC().Add(-time.Minute), "token_hash": ciTokenHash(token)}).Error; err != nil {
		t.Fatal(err)
	}
	if s.Check(ctx, cred.ID, cred.ActorID, cred.Target, "web") == nil {
		t.Fatal("expired credential accepted")
	}
	if _, err := s.Authenticate(ctx, token); !errors.Is(err, ErrCICredentialDenied) {
		t.Fatal("expired bearer accepted")
	}
}
