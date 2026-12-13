package service

import (
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

func TestExternalUserKubeConfigTokenTTLIs24Hours(t *testing.T) {
	if externalUserKubeConfigTokenSeconds != 86400 {
		t.Fatalf("externalUserKubeConfigTokenSeconds = %d, want 86400 (24h)", externalUserKubeConfigTokenSeconds)
	}
}

func TestPendingRevocationTableAndTruncateError(t *testing.T) {
	if got := (model.K8sPendingRevocation{}).TableName(); got != "k8s_pending_revocations" {
		t.Fatalf("TableName = %q, want k8s_pending_revocations", got)
	}
	msg := truncateRevokeError(ErrClusterAccessDenied)
	if msg == "" {
		t.Fatal("expected non-empty truncated error message")
	}
}
