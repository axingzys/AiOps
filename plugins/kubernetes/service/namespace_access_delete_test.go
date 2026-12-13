package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	certificatesv1 "k8s.io/api/certificates/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestNamespaceAccessDeletionStates(t *testing.T) {
	for _, tc := range []struct {
		state, status string
		allowed       bool
	}{
		{"failed", model.ResourceOperationFailed, true},
		{"pending", model.ResourceOperationCancelled, true},
		{"revoked", model.ResourceOperationSucceeded, true},
		{"active", model.ResourceOperationSucceeded, false},
		{"failed", model.ResourceOperationRunning, false},
		{"failed", model.ResourceOperationPending, false},
		{"failed", model.ResourceOperationNeedsAttention, false},
		{"deleted", model.ResourceOperationFailed, false},
	} {
		t.Run(tc.state+"/"+tc.status, func(t *testing.T) {
			g := accessTestGrant()
			g.State, g.CanDelete = tc.state, true
			decorateAccessGrant(g, &model.ResourceOperation{Status: tc.status})
			if g.CanDelete != tc.allowed {
				t.Fatalf("canDelete=%v, want %v", g.CanDelete, tc.allowed)
			}
			if tc.state == "deleted" && (g.CanManage || g.CanDownload || g.CanRetry) {
				t.Fatal("deleted record exposed an action")
			}
		})
	}
}

func TestNamespaceAccessDeleteRequiresLiveCleanup(t *testing.T) {
	g := accessTestGrant()
	for _, tc := range []struct {
		name    string
		objects []runtime.Object
		failAPI bool
		blocked bool
	}{
		{name: "clean"},
		{name: "binding with changed owner", objects: []runtime.Object{&rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: accessBindingName(g, "admin"), Namespace: g.Namespace, Labels: map[string]string{accessGrantLabel: "someone-else"}}}}, blocked: true},
		{name: "remaining CSR", objects: []runtime.Object{&certificatesv1.CertificateSigningRequest{ObjectMeta: metav1.ObjectMeta{Name: accessCSRName(g)}}}, blocked: true},
		{name: "cluster query failed", failAPI: true, blocked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewClientset(tc.objects...)
			if tc.failAPI {
				client.PrependReactor("get", "rolebindings", func(ktesting.Action) (bool, runtime.Object, error) {
					return true, nil, errors.New("upstream PRIVATE KEY material")
				})
			}
			err := checkAccessDeletionCleanup(context.Background(), client, g)
			if (err != nil) != tc.blocked {
				t.Fatalf("cleanup check error=%v, blocked=%v", err, tc.blocked)
			}
			if err != nil && strings.Contains(err.Error(), "PRIVATE KEY") {
				t.Fatal("raw cluster error exposed")
			}
			if tc.blocked && !tc.failAPI && !errors.Is(err, ErrNamespaceAccessDeleteBlocked) {
				t.Fatalf("missing typed deletion conflict: %v", err)
			}
			for _, action := range client.Actions() {
				if action.GetVerb() != "get" {
					t.Fatal("deletion check mutated Kubernetes resources")
				}
			}
		})
	}
}

func TestNamespaceAccessDeleteIsAtomicAndCannotRaceTasks(t *testing.T) {
	auditFailure := errors.New("audit insert unavailable")
	for _, tc := range []struct {
		name, state, status string
		locks               int
		failAudit           bool
		wantErr             error
	}{
		{name: "failed record", state: "failed", status: model.ResourceOperationFailed},
		{name: "revoked record", state: "revoked", status: model.ResourceOperationSucceeded},
		{name: "already deleted", state: "deleted", status: model.ResourceOperationFailed},
		{name: "active record", state: "active", status: model.ResourceOperationSucceeded, wantErr: ErrNamespaceAccessDeleteBlocked},
		{name: "task still running", state: "failed", status: model.ResourceOperationRunning, wantErr: ErrNamespaceAccessDeleteBlocked},
		{name: "unresolved outcome", state: "failed", status: model.ResourceOperationNeedsAttention, wantErr: ErrNamespaceAccessDeleteBlocked},
		{name: "target still locked", state: "failed", status: model.ResourceOperationFailed, locks: 1, wantErr: ErrNamespaceAccessDeleteBlocked},
		{name: "audit rolls back deletion", state: "failed", status: model.ResourceOperationFailed, failAudit: true, wantErr: auditFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := governanceAccessDB(t)
			g := accessTestGrant()
			op := operationFixture()
			op.Kind, op.Status = namespaceAccessKind, tc.status
			g.OperationID, g.State = op.ID, tc.state
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT .* FROM `k8s_namespace_access_grants` WHERE .*FOR UPDATE").
				WithArgs(g.ID, g.ClusterID, 1).
				WillReturnRows(sqlmock.NewRows([]string{"id", "cluster_id", "username", "namespace", "role_name", "state", "operation_id", "credential_cipher"}).AddRow(g.ID, g.ClusterID, g.Username, g.Namespace, g.RoleName, g.State, g.OperationID, "encrypted-material"))
			checksCleanup := false
			if tc.state != "deleted" {
				mock.ExpectQuery("SELECT .* FROM `k8s_resource_operations` WHERE id = ").WithArgs(op.ID, 1).WillReturnRows(operationRows(op))
				if tc.status == model.ResourceOperationFailed || tc.state == "revoked" {
					mock.ExpectQuery("SELECT count.* FROM `k8s_resource_operation_locks` WHERE target_key = ").WithArgs(op.TargetKey).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(tc.locks))
					checksCleanup = tc.locks == 0
				}
			}
			if checksCleanup {
				mock.ExpectExec("UPDATE `k8s_namespace_access_grants` SET `credential_cipher`=.*,`state`=.*,`updated_at`=.* WHERE `id` = ").WithArgs("", "deleted", sqlmock.AnyArg(), g.ID).WillReturnResult(sqlmock.NewResult(0, 1))
				audit := mock.ExpectExec("INSERT INTO `k8s_namespace_access_audits`").WithArgs(g.ID, g.ClusterID, uint(77), "delete", g.RoleName, op.ID, sqlmock.AnyArg())
				if tc.failAudit {
					audit.WillReturnError(auditFailure)
				} else {
					audit.WillReturnResult(sqlmock.NewResult(1, 1))
				}
			}
			if tc.wantErr == nil {
				mock.ExpectCommit()
			} else {
				mock.ExpectRollback()
			}
			client := fake.NewClientset()
			err := deleteNamespaceAccess(context.Background(), db, client, 77, g.ClusterID, g.ID)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("delete error=%v, want %v", err, tc.wantErr)
			}
			if checksCleanup && len(client.Actions()) != 4 {
				t.Fatal("deletion did not verify all bindings and CSR")
			}
			if !checksCleanup && len(client.Actions()) != 0 {
				t.Fatal("invalid deletion reached cluster")
			}
		})
	}
}

func TestNamespaceAccessDeletedIdentityReuseRequiresNoIssuedCertificate(t *testing.T) {
	g := accessTestGrant()
	g.State = "failed"
	if canReuseDeletedAccess(g) {
		t.Fatal("undeleted grant reused")
	}
	g.State = "deleted"
	if !canReuseDeletedAccess(g) {
		t.Fatal("clean unsigned deleted identity could not be reused")
	}
	expired := time.Now().Add(-time.Hour)
	g.ExpiresAt = &expired
	if canReuseDeletedAccess(g) {
		t.Fatal("historically signed identity silently reactivated")
	}
}
