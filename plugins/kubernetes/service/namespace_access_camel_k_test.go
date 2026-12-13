package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	rbacv1 "k8s.io/api/rbac/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

// Keep the observed binding/rules independent of the implementation constants.
func camelKKameletAccessFixture() (*rbacv1.RoleBinding, *rbacv1.Role) {
	return &rbacv1.RoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "camel-k-kamelet-viewer", Namespace: "camel-k"},
			Subjects:   []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: "Group", Name: "system:authenticated"}},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: "camel-k-kamelet-viewer"},
		}, &rbacv1.Role{
			ObjectMeta: metav1.ObjectMeta{Name: "camel-k-kamelet-viewer", Namespace: "camel-k"},
			Rules:      []rbacv1.PolicyRule{{APIGroups: []string{"camel.apache.org"}, Resources: []string{"kamelets"}, Verbs: []string{"get", "list", "watch"}}},
		}
}

func TestNamespaceAccessCamelKKameletCompatibility(t *testing.T) {
	for _, username := range []string{"tongliqiang", "another-user"} {
		t.Run(username, func(t *testing.T) {
			ctx := context.Background()
			g := accessTestGrant()
			g.Username = username
			binding, role := camelKKameletAccessFixture()
			client := fake.NewClientset(binding, role, expectedAccessBinding(g, "view"))
			if err := checkAccessIdentity(ctx, client, g, []model.NamespaceAccessGrant{*g}); err != nil {
				t.Fatal("public Kamelet catalog prevented a namespace grant", err)
			}
			notices, err := namespaceAccessNotices(ctx, client)
			if err != nil || len(notices) != 1 || !strings.Contains(notices[0], "camel-k") || !strings.Contains(notices[0], "get/list/watch") || !strings.Contains(notices[0], "撤销本条授权不会移除") {
				t.Fatal("inherited public catalog access was not disclosed", notices, err)
			}
			// Equivalent YAML ordering must not make this compatibility brittle.
			role.Rules[0].Verbs = []string{"watch", "get", "list"}
			if _, err := client.RbacV1().Roles("camel-k").Update(ctx, role, metav1.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
			if err := checkAccessIdentity(ctx, client, g, []model.NamespaceAccessGrant{*g}); err != nil {
				t.Fatal("verb ordering changed effective compatibility", err)
			}
			// Later provisioning/download preflights must reread the actual Role.
			role.Rules[0].Verbs = append(role.Rules[0].Verbs, "create")
			if _, err := client.RbacV1().Roles("camel-k").Update(ctx, role, metav1.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
			err = checkAccessIdentity(ctx, client, g, []model.NamespaceAccessGrant{*g})
			if !errors.Is(err, ErrNamespaceAccessIdentity) {
				t.Fatal("a later Role change silently allowed write access", err)
			}
			for _, detail := range []string{"RoleBinding", "camel-k/camel-k-kamelet-viewer", "system:authenticated", "Role camel-k-kamelet-viewer"} {
				if !strings.Contains(accessFailureMessage(err), detail) {
					t.Fatalf("conflict detail %q omitted: %v", detail, err)
				}
			}
			if notices, err := namespaceAccessNotices(ctx, client); err != nil || len(notices) != 0 {
				t.Fatal("unsafe Role still advertised as compatible", notices, err)
			}
		})
	}
}

func TestNamespaceAccessCamelKExceptionCannotHideOtherPermissions(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*rbacv1.RoleBinding, *rbacv1.Role)
	}{
		{"write", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) { r.Rules[0].Verbs = append(r.Rules[0].Verbs, "patch") }},
		{"wildcard-verb", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) { r.Rules[0].Verbs = []string{"*"} }},
		{"duplicate-verb", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) { r.Rules[0].Verbs = []string{"get", "get", "watch"} }},
		{"missing-verb", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) { r.Rules[0].Verbs = []string{"get"} }},
		{"empty-verbs", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) { r.Rules[0].Verbs = nil }},
		{"wildcard-resource", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) { r.Rules[0].Resources = []string{"*"} }},
		{"extra-resource", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) {
			r.Rules[0].Resources = append(r.Rules[0].Resources, "integrations")
		}},
		{"subresource", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) { r.Rules[0].Resources = []string{"kamelets/status"} }},
		{"empty-resources", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) { r.Rules[0].Resources = nil }},
		{"wildcard-api-group", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) { r.Rules[0].APIGroups = []string{"*"} }},
		{"extra-api-group", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) { r.Rules[0].APIGroups = append(r.Rules[0].APIGroups, "") }},
		{"secrets", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) {
			r.Rules = append(r.Rules, rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"get"}})
		}},
		{"empty-rules", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) { r.Rules = nil }},
		{"resource-names", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) { r.Rules[0].ResourceNames = []string{"other-catalog"} }},
		{"nonresource-url", func(_ *rbacv1.RoleBinding, r *rbacv1.Role) { r.Rules[0].NonResourceURLs = []string{"/metrics"} }},
		{"other-namespace", func(b *rbacv1.RoleBinding, r *rbacv1.Role) { b.Namespace = "production"; r.Namespace = "production" }},
		{"other-binding", func(b *rbacv1.RoleBinding, _ *rbacv1.Role) { b.Name = "another-public-catalog" }},
		{"cluster-role", func(b *rbacv1.RoleBinding, _ *rbacv1.Role) { b.RoleRef.Kind = "ClusterRole" }},
		{"other-role", func(b *rbacv1.RoleBinding, _ *rbacv1.Role) { b.RoleRef.Name = "admin" }},
		{"binding-api-group", func(b *rbacv1.RoleBinding, _ *rbacv1.Role) { b.RoleRef.APIGroup = "other.io" }},
		{"subject-api-group", func(b *rbacv1.RoleBinding, _ *rbacv1.Role) { b.Subjects[0].APIGroup = "other.io" }},
		{"user-binding", func(b *rbacv1.RoleBinding, _ *rbacv1.Role) {
			b.Subjects = []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: "User", Name: accessTestGrant().Username}}
		}},
		{"extra-subject", func(b *rbacv1.RoleBinding, _ *rbacv1.Role) {
			b.Subjects = append(b.Subjects, rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: "User", Name: "someone-else"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binding, role := camelKKameletAccessFixture()
			tc.change(binding, role)
			client := fake.NewClientset(binding, role)
			err := checkAccessIdentity(context.Background(), client, accessTestGrant(), nil)
			if !errors.Is(err, ErrNamespaceAccessIdentity) || !strings.Contains(accessFailureMessage(err), binding.Name) {
				t.Fatal("unreviewed authorization accepted or conflict location omitted", err)
			}
			if notices, err := namespaceAccessNotices(context.Background(), client); err != nil || len(notices) != 0 {
				t.Fatal("unreviewed authorization advertised as compatible", notices, err)
			}
		})
	}
	// The public catalog must not short-circuit other identity conflicts.
	binding, role := camelKKameletAccessFixture()
	outside := expectedAccessBinding(accessTestGrant(), "view")
	outside.Name = "unmanaged-user-access"
	err := checkAccessIdentity(context.Background(), fake.NewClientset(binding, role, outside), accessTestGrant(), nil)
	if !errors.Is(err, ErrNamespaceAccessIdentity) || !strings.Contains(accessFailureMessage(err), outside.Name) {
		t.Fatal("compatible catalog masked an unmanaged grant", err)
	}
	global := &rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: binding.Name}, Subjects: binding.Subjects, RoleRef: rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: binding.RoleRef.Name}}
	if err := checkAccessIdentity(context.Background(), fake.NewClientset(global), accessTestGrant(), nil); !errors.Is(err, ErrNamespaceAccessIdentity) {
		t.Fatal("a namespaced catalog exception allowed a cluster-wide grant", err)
	}
}

func TestNamespaceAccessCamelKPreflightFailsClosedWhenRoleUnreadable(t *testing.T) {
	ctx := context.Background()
	for _, failure := range []string{"missing-role", "role-api-failure", "binding-api-failure"} {
		t.Run(failure, func(t *testing.T) {
			binding, role := camelKKameletAccessFixture()
			client := fake.NewClientset(binding, role)
			switch failure {
			case "missing-role":
				if err := client.RbacV1().Roles("camel-k").Delete(ctx, role.Name, metav1.DeleteOptions{}); err != nil {
					t.Fatal(err)
				}
			case "role-api-failure":
				client.PrependReactor("get", "roles", func(ktesting.Action) (bool, runtime.Object, error) {
					return true, nil, errors.New("PRIVATE KEY upstream body")
				})
			case "binding-api-failure":
				client.PrependReactor("get", "rolebindings", func(action ktesting.Action) (bool, runtime.Object, error) {
					if action.GetNamespace() != "camel-k" {
						return false, nil, nil
					}
					return true, nil, errors.New("PRIVATE KEY upstream body")
				})
			}
			if notices, err := namespaceAccessNotices(ctx, client); err == nil || len(notices) != 0 || strings.Contains(accessFailureMessage(err), "PRIVATE KEY") {
				t.Fatal("unreadable public permissions accepted or raw error leaked", notices, err)
			}
			if failure != "binding-api-failure" {
				if err := checkAccessIdentity(ctx, client, accessTestGrant(), nil); err == nil || strings.Contains(accessFailureMessage(err), "PRIVATE KEY") {
					t.Fatal("unreadable Role accepted by identity preflight or raw error leaked", err)
				}
			}
		})
	}
}

func TestNamespaceAccessPublicNoticesAndCleanupPreserveCamelK(t *testing.T) {
	ctx := context.Background()
	g := accessTestGrant()
	binding, role := camelKKameletAccessFixture()
	kuboardBinding, kuboardRole := kuboardMetricsAccessFixture()
	client := fake.NewClientset(binding, role, kuboardBinding, kuboardRole, expectedAccessBinding(g, "view"))
	if err := checkAccessIdentity(ctx, client, g, []model.NamespaceAccessGrant{*g}); err != nil {
		t.Fatal("compatible public bindings could not coexist", err)
	}
	notices, err := namespaceAccessNotices(ctx, client)
	if err != nil || len(notices) != 2 || !strings.Contains(notices[0], "Kuboard") || !strings.Contains(notices[1], "Camel K") {
		t.Fatal("public permissions were not individually disclosed", notices, err)
	}
	if err := cleanupAccessBindings(ctx, client, g, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := client.RbacV1().RoleBindings("camel-k").Get(ctx, binding.Name, metav1.GetOptions{}); err != nil {
		t.Fatal("grant cleanup deleted the public catalog", err)
	}
	if _, err := client.RbacV1().RoleBindings(g.Namespace).Get(ctx, accessBindingName(g, "view"), metav1.GetOptions{}); !k8serrors.IsNotFound(err) {
		t.Fatal("grant cleanup left owned permissions", err)
	}
	if err := checkAccessIdentity(ctx, client, g, nil); err != nil {
		t.Fatal("compatible catalog prevented a later retry", err)
	}
}
