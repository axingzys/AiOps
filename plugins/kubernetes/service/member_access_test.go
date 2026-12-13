package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func memberTestGrant() *model.K8sUserRoleBinding {
	return &model.K8sUserRoleBinding{RoleName: "opshub-v2-namespace-viewer", RoleType: "ClusterRole", RoleNamespace: "dev", SubjectName: "opshub-alice", SubjectNamespace: OpsHubAuthNamespace}
}

func TestMemberNamespaceBindingReferencesClusterRoleWithoutClusterGrant(t *testing.T) {
	client := fake.NewSimpleClientset()
	binding := memberTestGrant()
	if err := createMemberBinding(context.Background(), client, binding); err != nil {
		t.Fatal(err)
	}
	got, err := client.RbacV1().RoleBindings("dev").Get(context.Background(), binding.BindingName, metav1.GetOptions{})
	if err != nil || got.RoleRef.Kind != "ClusterRole" || got.RoleRef.APIGroup != rbacv1.GroupName || got.Namespace != "dev" {
		t.Fatalf("wrong namespaced role reference: %#v, %v", got, err)
	}
	cluster, _ := client.RbacV1().ClusterRoleBindings().List(context.Background(), metav1.ListOptions{})
	if len(cluster.Items) != 0 || binding.BindingKind != "RoleBinding" {
		t.Fatal("namespace grant escaped into cluster scope")
	}
}

func TestMemberCreationNeverAdoptsExistingBinding(t *testing.T) {
	binding := memberTestGrant()
	name := "opshub-" + binding.RoleName + "-" + binding.SubjectName
	current := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "dev"}, RoleRef: rbacv1.RoleRef{Kind: "ClusterRole", Name: "cluster-admin"}}
	client := fake.NewSimpleClientset(current)
	if err := createMemberBinding(context.Background(), client, binding); err == nil {
		t.Fatal("existing unrelated binding adopted")
	}
	for _, action := range client.Actions() {
		if action.GetVerb() == "delete" || action.GetVerb() == "update" {
			t.Fatal("collision mutated the existing binding")
		}
	}
}

func TestMemberRevocationUsesNamespacedBindingAndUIDPreconditions(t *testing.T) {
	client := fake.NewSimpleClientset()
	binding := memberTestGrant()
	if err := createMemberBinding(context.Background(), client, binding); err != nil {
		t.Fatal(err)
	}
	current, _ := client.RbacV1().RoleBindings("dev").Get(context.Background(), binding.BindingName, metav1.GetOptions{})
	current.UID, current.ResourceVersion = types.UID("original"), "42"
	binding.BindingUID = "original"
	_, _ = client.RbacV1().RoleBindings("dev").Update(context.Background(), current, metav1.UpdateOptions{})
	if err := deleteMemberBinding(context.Background(), client, binding); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, action := range client.Actions() {
		if action.GetVerb() != "delete" {
			continue
		}
		found = true
		if action.GetResource().Resource != "rolebindings" || action.GetNamespace() != "dev" {
			t.Fatal("revoked wrong object scope")
		}
		opts := action.(ktesting.DeleteAction).GetDeleteOptions()
		if opts.Preconditions == nil || string(*opts.Preconditions.UID) != "original" || *opts.Preconditions.ResourceVersion != "42" {
			t.Fatal("delete did not guard original object identity")
		}
	}
	if !found {
		t.Fatal("nothing revoked")
	}
}

func TestMemberRevocationRefusesUnrelatedOrReplacedBindings(t *testing.T) {
	for _, tc := range []struct {
		name   string
		modify func(*rbacv1.RoleBinding)
	}{
		{"recreated UID", func(b *rbacv1.RoleBinding) { b.UID = "replacement" }},
		{"wrong role", func(b *rbacv1.RoleBinding) { b.RoleRef.Name = "cluster-admin" }},
		{"wrong subject", func(b *rbacv1.RoleBinding) { b.Subjects[0].Name = "another-user" }},
		{"shared binding", func(b *rbacv1.RoleBinding) {
			b.Subjects = append(b.Subjects, rbacv1.Subject{Kind: "User", Name: "other"})
		}},
		{"external binding", func(b *rbacv1.RoleBinding) { b.Labels = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binding := memberTestGrant()
			binding.BindingName = "member-test"
			binding.BindingKind = "RoleBinding"
			binding.BindingUID = "original"
			current := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: binding.BindingName, Namespace: "dev", UID: "original", Labels: map[string]string{memberManagedLabel: "opshub"}}, RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: binding.RoleType, Name: binding.RoleName}, Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: binding.SubjectName, Namespace: binding.SubjectNamespace}}}
			tc.modify(current)
			client := fake.NewSimpleClientset(current)
			if err := deleteMemberBinding(context.Background(), client, binding); err == nil {
				t.Fatal("unrelated binding deleted")
			}
			for _, action := range client.Actions() {
				if action.GetVerb() == "delete" {
					t.Fatal("unsafe deletion attempted")
				}
			}
		})
	}
}

func TestMemberRevocationDoesNotHideKubernetesFailure(t *testing.T) {
	binding := memberTestGrant()
	client := fake.NewSimpleClientset()
	if err := createMemberBinding(context.Background(), client, binding); err != nil {
		t.Fatal(err)
	}
	client.PrependReactor("delete", "rolebindings", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "rolebindings"}, binding.BindingName, errors.New("revoked management access"))
	})
	if err := deleteMemberBinding(context.Background(), client, binding); err == nil {
		t.Fatal("failed revocation reported as success")
	}
}

func TestMemberLegacyRevocationPreservesOriginalObjectKind(t *testing.T) {
	binding := memberTestGrant() // Legacy ClusterRole+namespace was created as a CRB.
	name := "opshub-" + binding.RoleName + "-" + binding.SubjectName
	client := fake.NewSimpleClientset(&rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{memberManagedLabel: "opshub"}}, RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: binding.RoleType, Name: binding.RoleName}, Subjects: []rbacv1.Subject{{Kind: "ServiceAccount", Name: binding.SubjectName, Namespace: binding.SubjectNamespace}}})
	if err := deleteMemberBinding(context.Background(), client, binding); err != nil {
		t.Fatal(err)
	}
	for _, action := range client.Actions() {
		if action.GetVerb() == "delete" && action.GetResource().Resource != "clusterrolebindings" {
			t.Fatal("legacy broad binding left behind")
		}
	}
}

func TestMemberRoleTemplatesKeepSensitiveCapabilitiesSeparate(t *testing.T) {
	for _, template := range MemberRoleTemplates() {
		if !strings.HasPrefix(template.Name, "opshub-v2-") {
			t.Fatal("unversioned template")
		}
		if template.Name == "opshub-v2-cluster-admin" {
			continue
		}
		for _, rule := range template.Rules {
			for _, group := range rule.APIGroups {
				if group == "*" {
					t.Fatalf("wildcard API group in %s", template.Name)
				}
			}
			for _, resource := range rule.Resources {
				if resource == "*" || resource == "nodes/proxy" || resource == "serviceaccounts/token" {
					t.Fatalf("unsafe resource in %s: %s", template.Name, resource)
				}
				if resource == "secrets" && template.Name != "opshub-v2-secret-reader" {
					t.Fatalf("secret permission in %s", template.Name)
				}
				if (resource == "pods/exec" || resource == "pods/attach") && template.Name != "opshub-v2-terminal-operator" {
					t.Fatalf("terminal permission in %s", template.Name)
				}
				if resource == "pods/log" && template.Name != "opshub-v2-log-reader" {
					t.Fatalf("logs permission in %s", template.Name)
				}
			}
		}
	}
}

func TestMemberRoleTemplateDriftDoesNotSilentlyExpandAccess(t *testing.T) {
	template, _ := FindMemberRoleTemplate("opshub-v2-namespace-viewer")
	for _, tc := range []string{"unmanaged", "extra secret rule", "aggregated"} {
		t.Run(tc, func(t *testing.T) {
			role := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: template.Name, Labels: map[string]string{memberManagedLabel: "opshub", memberVersionLabel: "v2"}}, Rules: append([]rbacv1.PolicyRule{}, template.Rules...)}
			switch tc {
			case "unmanaged":
				role.Labels = nil
			case "extra secret rule":
				role.Rules = append(role.Rules, memberRule("", []string{"secrets"}, []string{"get"}))
			case "aggregated":
				role.AggregationRule = &rbacv1.AggregationRule{}
			}
			client := fake.NewSimpleClientset(role)
			if err := EnsureMemberRoleTemplate(context.Background(), client, template); err == nil {
				t.Fatal("changed template trusted")
			}
			for _, action := range client.Actions() {
				if action.GetVerb() != "get" {
					t.Fatal("existing role changed during validation")
				}
			}
		})
	}
}

func TestMemberGrantValidationScopeBoundaries(t *testing.T) {
	for _, req := range []MemberGrantRequest{
		{ClusterID: 4, UserID: 7, RoleName: "opshub-v2-namespace-viewer", Scope: "cluster"},
		{ClusterID: 4, UserID: 7, RoleName: "opshub-v2-node-operator", Scope: "namespace", Namespaces: []string{"dev"}},
		{ClusterID: 4, UserID: 7, RoleName: "opshub-v2-cluster-admin", Scope: "cluster", Namespaces: []string{"dev"}},
		{ClusterID: 4, UserID: 7, RoleName: "opshub-v2-namespace-viewer", Scope: "namespace"},
		{ClusterID: 4, UserID: 7, RoleName: "opshub-v2-namespace-viewer", Scope: "namespace", Namespaces: []string{"*"}},
		{ClusterID: 4, UserID: 7, RoleName: "cluster-admin", Scope: "cluster"},
	} {
		if _, _, err := validateMemberGrantRequest(req); err == nil {
			t.Fatalf("invalid scope accepted: %#v", req)
		}
	}
	_, namespaces, err := validateMemberGrantRequest(MemberGrantRequest{ClusterID: 4, UserID: 7, RoleName: "opshub-v2-namespace-viewer", Scope: "namespace", Namespaces: []string{"dev", "prod", "dev"}})
	if err != nil || len(namespaces) != 2 {
		t.Fatalf("valid multi-namespace grant rejected: %#v %v", namespaces, err)
	}
}

func TestMemberMissingRoleAndTerminatingNamespaceFailBeforeIdentityCreation(t *testing.T) {
	client := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "dev"}})
	if err := validateMemberRoleRef(context.Background(), client, "missing", "dev", "ClusterRole"); err == nil {
		t.Fatal("missing referenced role accepted")
	}
	client = fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "dev"}, Status: corev1.NamespaceStatus{Phase: corev1.NamespaceTerminating}})
	if err := validateMemberRoleRef(context.Background(), client, "valid", "dev", "ClusterRole"); err == nil {
		t.Fatal("terminating namespace accepted")
	}
	for _, action := range client.Actions() {
		if action.GetVerb() != "get" {
			t.Fatal("identity changed before target validation")
		}
	}
}

func TestMemberServiceAccountCollisionCannotAdoptExternalIdentity(t *testing.T) {
	client := fake.NewSimpleClientset(&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "opshub-alice", Namespace: OpsHubAuthNamespace}})
	if err := ensureMemberServiceAccount(context.Background(), client, "opshub-alice", OpsHubAuthNamespace, false); err == nil {
		t.Fatal("untracked identity adopted")
	}
	if err := ensureMemberServiceAccount(context.Background(), client, "opshub-alice", OpsHubAuthNamespace, true); err != nil {
		t.Fatal("registered legacy identity rejected", err)
	}
}

func TestMemberLegacyScopeWarningNeverClaimsNamespaceIsolation(t *testing.T) {
	row := MemberGrant{RoleName: "cluster-viewer", RoleType: "ClusterRole", RoleNamespace: "dev", UserStatus: 1}
	describeMemberGrant(&row)
	if !row.Legacy || row.Scope != "cluster" || !strings.Contains(row.Warning, "集群级") {
		t.Fatalf("misleading legacy scope: %#v", row)
	}
	row = MemberGrant{RoleName: "opshub-v2-namespace-viewer", RoleType: "ClusterRole", RoleNamespace: "dev", BindingKind: "RoleBinding", UserStatus: 1}
	describeMemberGrant(&row)
	if row.Legacy || row.Scope != "namespace" {
		t.Fatalf("new namespaced binding misclassified: %#v", row)
	}
}

func TestMemberOptionalClusterRolesCanListNamespaceMetadata(t *testing.T) {
	for _, name := range []string{"log-reader", "terminal-operator", "secret-reader"} {
		role, _ := FindMemberRoleTemplate("opshub-v2-" + name)
		if !role.AllowsScope("cluster") || !role.AllowsScope("namespace") {
			t.Fatal("optional capability lost a binding scope")
		}
		found := false
		for _, rule := range role.Rules {
			if len(rule.Resources) == 1 && rule.Resources[0] == "namespaces" {
				found = true
				for _, verb := range rule.Verbs {
					if verb != "get" && verb != "list" && verb != "watch" {
						t.Fatal("namespace mutation accidentally granted")
					}
				}
			}
		}
		if !found {
			t.Fatalf("cluster optional role %s cannot populate namespace selector", name)
		}
	}
}

func TestMemberCredentialSetupNeverReactivatesOrSwapsAnExistingIdentity(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name, sa, namespace string
		active              bool
		revoked             *time.Time
		wantError           bool
	}{
		{"active identity", "opshub-alice", OpsHubAuthNamespace, true, nil, false},
		{"disabled", "opshub-alice", OpsHubAuthNamespace, false, nil, true},
		{"revoked", "opshub-alice", OpsHubAuthNamespace, true, &now, true},
		{"different account", "other", OpsHubAuthNamespace, true, nil, true},
		{"different namespace", "opshub-alice", "default", true, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := governanceAccessDB(t)
			mock.ExpectQuery("SELECT .*FROM `k8s_user_kube_configs`.*cluster_id = .*user_id =").WithArgs(uint64(4), uint64(7), 1).
				WillReturnRows(sqlmock.NewRows([]string{"id", "service_account", "namespace", "is_active", "revoked_at"}).AddRow(1, tc.sa, tc.namespace, tc.active, tc.revoked))
			err := NewRoleBindingService(db).ensureUserKubeConfigRecord(4, 7, "opshub-alice", OpsHubAuthNamespace)
			if (err != nil) != tc.wantError {
				t.Fatalf("credential setup error = %v", err)
			}
			// No database write is expected, especially to IsActive or RevokedAt.
		})
	}
}
