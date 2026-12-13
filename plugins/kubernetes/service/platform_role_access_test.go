package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
	ktesting "k8s.io/client-go/testing"
)

func roleReferenceRows(bindings ...model.K8sUserRoleBinding) *sqlmock.Rows {
	rows := sqlmock.NewRows([]string{"id", "cluster_id", "user_id", "source_role_id", "role_name", "role_type", "role_namespace", "binding_kind", "binding_name", "binding_uid", "subject_name", "subject_namespace"})
	for _, b := range bindings {
		rows.AddRow(b.ID, b.ClusterID, b.UserID, b.SourceRoleID, b.RoleName, b.RoleType, b.RoleNamespace, b.BindingKind, b.BindingName, b.BindingUID, b.SubjectName, b.SubjectNamespace)
	}
	return rows
}

func expectBindingWriteLock(mock sqlmock.Sqlmock) {
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT .* FROM .*plugin_states.* WHERE name = .* FOR UPDATE").
		WithArgs("kubernetes", 1).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
	mock.ExpectExec("SAVEPOINT member_binding_mutation").WillReturnResult(sqlmock.NewResult(0, 0))
}

func expectDirectRoleReference(mock sqlmock.Sqlmock, binding model.K8sUserRoleBinding) {
	mock.ExpectQuery("SELECT .* FROM .*k8s_user_role_bindings.* WHERE .*source_role_id =").
		WithArgs(binding.ID, binding.ClusterID, 1).WillReturnRows(roleReferenceRows(binding))
}

func expectSharedRoleReferences(mock sqlmock.Sqlmock, binding model.K8sUserRoleBinding, rows ...model.K8sUserRoleBinding) {
	mock.ExpectQuery("SELECT .* FROM .*k8s_user_role_bindings.* WHERE .*cluster_id = .* AND role_name = .* AND id <>").
		WithArgs(binding.ClusterID, binding.RoleName, binding.ID, binding.UserID, binding.SubjectName, binding.SubjectNamespace).
		WillReturnRows(roleReferenceRows(rows...))
}

func TestPlatformRoleReferencePreventsDeletingPersonalGrantBinding(t *testing.T) {
	db, mock := governanceAccessDB(t)
	binding := *memberTestGrant()
	binding.ID, binding.ClusterID, binding.UserID = 1, 4, 7
	binding.BindingKind, binding.BindingName, binding.BindingUID = "RoleBinding", "projected-test", "same-binding"
	projected := binding
	projected.ID, projected.SourceRoleID = 2, 62
	expectBindingWriteLock(mock)
	expectDirectRoleReference(mock, binding)
	expectSharedRoleReferences(mock, binding, projected)
	mock.ExpectExec("DELETE FROM .*k8s_user_role_bindings.*").WithArgs(binding.ID).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := NewRoleBindingService(db).UnbindUserRoleByID(context.Background(), binding.ClusterID, binding.ID); err != nil {
		t.Fatal(err)
	}
}

func TestMemberBindingRollbackRestoresPhysicalBindingAfterSQLFailure(t *testing.T) {
	db, mock := governanceAccessDB(t)
	binding := *memberTestGrant()
	binding.ID, binding.ClusterID, binding.UserID = 1, 4, 7
	binding.BindingKind, binding.BindingName, binding.BindingUID = "RoleBinding", "projected-test", "original"
	snapshot := rbacv1.RoleBinding{
		TypeMeta:   metav1.TypeMeta{APIVersion: "rbac.authorization.k8s.io/v1", Kind: "RoleBinding"},
		ObjectMeta: metav1.ObjectMeta{Name: binding.BindingName, Namespace: "dev", UID: "original", ResourceVersion: "8", Labels: map[string]string{memberManagedLabel: "opshub"}},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: binding.RoleType, Name: binding.RoleName},
		Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: binding.SubjectName, Namespace: binding.SubjectNamespace}},
	}
	requests := make(chan string, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		requests <- req.Method
		w.Header().Set("Content-Type", "application/json")
		decodeRequest := func(target runtime.Object) error {
			body, err := io.ReadAll(req.Body)
			if err != nil {
				return err
			}
			_, _, err = scheme.Codecs.UniversalDeserializer().Decode(body, nil, target)
			return err
		}
		switch req.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(snapshot)
		case http.MethodDelete:
			var options metav1.DeleteOptions
			if err := decodeRequest(&options); err != nil || options.Preconditions == nil || options.Preconditions.UID == nil ||
				string(*options.Preconditions.UID) != "original" {
				t.Errorf("missing UID precondition: %+v, %v", options, err)
			}
			_ = json.NewEncoder(w).Encode(metav1.Status{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"}, Status: metav1.StatusSuccess})
		case http.MethodPost:
			var object rbacv1.RoleBinding
			if err := decodeRequest(&object); err != nil || object.UID != "" || object.RoleRef != snapshot.RoleRef {
				t.Errorf("rollback sent a stale binding: %+v, %v", object, err)
			}
			object.UID = "restored"
			_ = json.NewEncoder(w).Encode(object)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	expectBindingWriteLock(mock)
	expectDirectRoleReference(mock, binding)
	expectSharedRoleReferences(mock, binding)
	mock.ExpectQuery("SELECT .* FROM .*k8s_clusters.* is_deleted = 0").WithArgs(binding.ClusterID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "kube_config"}).AddRow(binding.ClusterID, credentialIdentityCluster(server.URL).KubeConfig))
	sqlFailure := errors.New("cannot delete projected row")
	mock.ExpectExec("DELETE FROM .*k8s_user_role_bindings.*").WithArgs(binding.ID).WillReturnError(sqlFailure)
	mock.ExpectExec("ROLLBACK TO SAVEPOINT member_binding_mutation").WillReturnResult(sqlmock.NewResult(0, 0))
	expectSharedRoleReferences(mock, binding)
	mock.ExpectExec("UPDATE .*k8s_user_role_bindings.* SET .*binding_uid.* WHERE id IN").
		WithArgs("restored", binding.ID).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	if err := NewRoleBindingService(db).UnbindUserRoleByID(context.Background(), binding.ClusterID, binding.ID); !errors.Is(err, sqlFailure) {
		t.Fatalf("operation failure was lost: %v", err)
	}
	close(requests)
	var methods []string
	for method := range requests {
		methods = append(methods, method)
	}
	if len(methods) != 3 || methods[0] != http.MethodGet || methods[1] != http.MethodDelete || methods[2] != http.MethodPost {
		t.Fatalf("expected delete and rollback in sequence, got %v", methods)
	}
}

func TestPlatformRoleReferencesDoNotShareLegacyBroadGrantOrOtherNamespace(t *testing.T) {
	want := *memberTestGrant()
	want.BindingKind, want.BindingUID = "RoleBinding", "current"
	legacy := want
	legacy.BindingKind, legacy.BindingUID = "", ""
	otherNS := want
	otherNS.RoleNamespace = "prod"
	replaced := want
	replaced.BindingUID = "original"
	projected := want
	projected.SourceRoleID = 62
	if refs := sharedMemberBindingReferences(&want, []model.K8sUserRoleBinding{legacy, otherNS, replaced, projected}); len(refs) != 1 || refs[0].SourceRoleID != 62 {
		t.Fatalf("wrong reference set: %+v", refs)
	}
}

func TestInternalServiceAccountRequestExpiresAndDoesNotFallBack(t *testing.T) {
	client := fake.NewSimpleClientset(&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "opshub-alice", Namespace: OpsHubAuthNamespace, UID: "member"}})
	requested := false
	client.PrependReactor("create", "serviceaccounts", func(action ktesting.Action) (bool, runtime.Object, error) {
		req, ok := action.(ktesting.CreateAction).GetObject().(*authenticationv1.TokenRequest)
		if !ok || action.GetSubresource() != "token" || req.Spec.ExpirationSeconds == nil || *req.Spec.ExpirationSeconds != 3600 {
			t.Fatalf("unexpected internal TokenRequest: %+v", req)
		}
		requested = true
		return true, nil, apierrors.NewNotFound(schema.GroupResource{Resource: "serviceaccounts/token"}, "opshub-alice")
	})
	_, err := NewClusterService(nil).issueServiceAccountKubeConfig(context.Background(), client, credentialIdentityCluster("https://cluster.example"),
		OpsHubAuthNamespace, "opshub-alice", internalServiceAccountTokenSeconds, false)
	if err == nil || !requested {
		t.Fatalf("unsupported TokenRequest must fail: %v", err)
	}
	for _, action := range client.Actions() {
		if action.GetResource().Resource == "secrets" {
			t.Fatal("internal credential fell back to a long-lived Secret")
		}
	}
}
