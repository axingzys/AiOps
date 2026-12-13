package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	authorizationv1 "k8s.io/api/authorization/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	ktesting "k8s.io/client-go/testing"
	"k8s.io/client-go/util/flowcontrol"
)

func TestUserResourceAccessReviewBudgetUsesBoundedLocalClient(t *testing.T) {
	var active, peak, calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews" || r.Header.Get("X-Actor-Transport") != "retained" {
			t.Errorf("snapshot bypassed actor transport or used another endpoint: %s", r.URL.Path)
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		current := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); current > old && !peak.CompareAndSwap(old, current); old = peak.Load() {
		}
		calls.Add(1)
		var review authorizationv1.SelfSubjectAccessReview
		if err := json.NewDecoder(r.Body).Decode(&review); err != nil {
			t.Error(err)
			http.Error(w, "bad review", http.StatusBadRequest)
			return
		}
		select {
		case <-time.After(50 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		attrs := review.Spec.ResourceAttributes
		review.TypeMeta = metav1.TypeMeta{APIVersion: "authorization.k8s.io/v1", Kind: "SelfSubjectAccessReview"}
		review.Status.Allowed = attrs.Resource != "secrets" && attrs.Namespace == "" && attrs.Name == ""
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(review)
	}))
	defer server.Close()
	originalLimiter := flowcontrol.NewTokenBucketRateLimiter(5, 10)
	config := &rest.Config{Host: server.URL, QPS: 5, Burst: 10, RateLimiter: originalLimiter,
		ContentConfig: rest.ContentConfig{ContentType: "application/json"},
		WrapTransport: func(base http.RoundTripper) http.RoundTripper {
			return userAccessTestRoundTripper(func(r *http.Request) (*http.Response, error) {
				clone := r.Clone(r.Context())
				clone.Header.Set("X-Actor-Transport", "retained")
				return base.RoundTrip(clone)
			})
		}}
	client, err := newUserAccessReviewClient(config)
	if err != nil {
		t.Fatal(err)
	}
	if config.QPS != 5 || config.Burst != 10 || config.RateLimiter != originalLimiter {
		t.Fatal("permission snapshot modified the resource client's limits")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	started := time.Now()
	snapshot := &ResourceAccessSnapshot{AllNamespaces: true}
	if err := populateUserActionsWithClient(ctx, client, snapshot, ""); err != nil {
		t.Fatalf("exact rules exceeded snapshot budget: %v", err)
	}
	elapsed := time.Since(started)
	if peak.Load() <= 1 || peak.Load() > userAccessReviewWorkers {
		t.Fatalf("review concurrency = %d, expected 2..%d", peak.Load(), userAccessReviewWorkers)
	}
	if float64(calls.Load()) > 20*elapsed.Seconds()+float64(userAccessReviewWorkers)+1 {
		t.Fatalf("review request rate exceeded local budget: %d in %v", calls.Load(), elapsed)
	}
	if !policyRulesAllow(snapshot.NamespaceRules["*"], "update", "batch", "jobs", "") || policyRulesAllow(snapshot.NamespaceRules["*"], "get", "", "secrets", "") {
		t.Fatal("bounded concurrent reviews lost actual allowed/denied results")
	}
	t.Logf("%d exact reviews completed in %v (peak concurrency %d)", calls.Load(), elapsed, peak.Load())
}

type userAccessTestRoundTripper func(*http.Request) (*http.Response, error)

func (f userAccessTestRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func resourceCheckFromReview(action ktesting.Action) (resourceActionCheck, *authorizationv1.ResourceAttributes) {
	r := action.(ktesting.CreateAction).GetObject().(*authorizationv1.SelfSubjectAccessReview)
	a := r.Spec.ResourceAttributes
	resource := a.Resource
	if a.Subresource != "" {
		resource += "/" + a.Subresource
	}
	return check(a.Verb, a.Group, resource), a
}

func TestUserResourceAccessAllNamespacesReportsExactWorkloadRules(t *testing.T) {
	client := fake.NewSimpleClientset()
	grants := map[resourceActionCheck]bool{
		check("list", "apps", "deployments"):          true,
		check("update", "apps", "deployments"):        true,
		check("patch", "apps", "deployments"):         true,
		check("update", "apps", "deployments/scale"):  true,
		check("list", "batch", "jobs"):                true,
		check("delete", "", "replicationcontrollers"): true,
		check("get", "", "pods/log"):                  true,
		check("update", "", "services"):               true,
	}
	calls := map[resourceActionCheck]int{}
	client.PrependReactor("create", "selfsubjectaccessreviews", func(action ktesting.Action) (bool, runtime.Object, error) {
		c, attributes := resourceCheckFromReview(action)
		if attributes.Namespace != "" || attributes.Name != "" {
			t.Fatalf("global rule inferred from scoped/named review: %#v", attributes)
		}
		calls[c]++
		return true, &authorizationv1.SelfSubjectAccessReview{Status: authorizationv1.SubjectAccessReviewStatus{Allowed: grants[c]}}, nil
	})
	snapshot := &ResourceAccessSnapshot{AllNamespaces: true}
	if err := populateUserActionsWithClient(context.Background(), client, snapshot, ""); err != nil {
		t.Fatal(err)
	}
	rules := snapshot.NamespaceRules["*"]
	if len(rules) == 0 {
		t.Fatal("all-namespace row actions have no confirmed rules")
	}
	for _, c := range namespaceRuleChecks() {
		if got := policyRulesAllow(rules, c.verb, c.group, c.resource, ""); got != grants[c] {
			t.Errorf("permission %v = %v, want %v", c, got, grants[c])
		}
		if calls[c] != 1 {
			t.Errorf("permission %v evaluated %d times; expected one cached observation", c, calls[c])
		}
	}
	for _, resource := range []struct{ group, name string }{{"apps", "deployments"}, {"apps", "statefulsets"}, {"apps", "daemonsets"}, {"batch", "jobs"}, {"batch", "cronjobs"}, {"apps", "replicasets"}, {"", "replicationcontrollers"}, {"", "pods"}} {
		for _, verb := range []string{"get", "list", "watch", "create", "update", "patch", "delete"} {
			if calls[check(verb, resource.group, resource.name)] != 1 {
				t.Errorf("missing concrete workload permission: %s %s/%s", verb, resource.group, resource.name)
			}
		}
	}
	for _, rule := range rules {
		for _, entry := range append(append(append([]string{}, rule.APIGroups...), rule.Resources...), rule.Verbs...) {
			if strings.Contains(entry, "*") {
				t.Fatalf("wildcard permission invented from individual reviews: %#v", rule)
			}
		}
	}
	if !stringInSlice(snapshot.NamespaceActions["*"], "workloads.update") || stringInSlice(snapshot.NamespaceActions["*"], "services.manage") {
		t.Fatalf("summary actions do not reflect exact rules: %#v", snapshot.NamespaceActions)
	}
}

func TestUserResourceAccessNamedRulesStayScopedWhenGlobalSnapshotIsRequested(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("create", "selfsubjectaccessreviews", func(action ktesting.Action) (bool, runtime.Object, error) {
		_, a := resourceCheckFromReview(action)
		allowed := a.Resource == "jobs" && a.Name == "allowed-job"
		return true, &authorizationv1.SelfSubjectAccessReview{Status: authorizationv1.SubjectAccessReviewStatus{Allowed: allowed}}, nil
	})
	client.PrependReactor("create", "selfsubjectrulesreviews", func(action ktesting.Action) (bool, runtime.Object, error) {
		r := action.(ktesting.CreateAction).GetObject().(*authorizationv1.SelfSubjectRulesReview)
		if r.Spec.Namespace != "dev" {
			t.Fatalf("named rule evaluated for wrong namespace: %s", r.Spec.Namespace)
		}
		return true, &authorizationv1.SelfSubjectRulesReview{Status: authorizationv1.SubjectRulesReviewStatus{ResourceRules: []authorizationv1.ResourceRule{{APIGroups: []string{"batch"}, Resources: []string{"jobs"}, Verbs: []string{"get", "update"}, ResourceNames: []string{"allowed-job"}}}}}, nil
	})
	snapshot := &ResourceAccessSnapshot{AllNamespaces: true}
	if err := populateUserActionsWithClient(context.Background(), client, snapshot, ""); err != nil {
		t.Fatal(err)
	}
	if policyRulesAllow(snapshot.NamespaceRules["*"], "update", "batch", "jobs", "other-job") || len(snapshot.NamespaceRules["*"]) != 0 {
		t.Fatal("named grant widened by unnamed global review")
	}
	if err := populateUserActionsWithClient(context.Background(), client, snapshot, "dev"); err != nil {
		t.Fatal(err)
	}
	rules := snapshot.NamespaceRules["dev"]
	if !policyRulesAllow(rules, "update", "batch", "jobs", "allowed-job") || policyRulesAllow(rules, "update", "batch", "jobs", "other-job") || policyRulesAllow(rules, "update", "batch", "jobs", "") {
		t.Fatalf("named permissions were lost or broadened: %#v", rules)
	}
}

func TestUserResourceAccessConfirmedRulesReuseCacheAndFailClosedOnReviewError(t *testing.T) {
	client := fake.NewSimpleClientset()
	allowed := check("update", "apps", "deployments")
	denied := check("get", "", "pods/log")
	cache := map[resourceActionCheck]bool{allowed: true, denied: false}
	client.PrependReactor("create", "selfsubjectaccessreviews", func(action ktesting.Action) (bool, runtime.Object, error) {
		c, _ := resourceCheckFromReview(action)
		if c == allowed || c == denied {
			t.Fatalf("cached result re-evaluated: %v", c)
		}
		return true, &authorizationv1.SelfSubjectAccessReview{}, nil
	})
	rules, err := confirmedNamespaceRules(context.Background(), client, cache)
	if err != nil || !policyRulesAllow(rules, "update", "apps", "deployments", "") || policyRulesAllow(rules, "get", "", "pods/log", "") {
		t.Fatalf("cache result lost or inverted: %#v %v", rules, err)
	}
	client.PrependReactor("create", "selfsubjectaccessreviews", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("authorization API unavailable")
	})
	if rules, err := confirmedNamespaceRules(context.Background(), client, map[resourceActionCheck]bool{allowed: true}); err == nil || rules != nil {
		t.Fatalf("partial rules returned after authorization failure: %#v %v", rules, err)
	}
}

func TestUserResourceAccessResourceNamesNeverActAsWildcards(t *testing.T) {
	rules := []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"pods"}, Verbs: []string{"get", "list", "create"}, ResourceNames: []string{"*", "allowed-pod"}}}
	for _, tc := range []struct {
		verb, name string
		allowed    bool
	}{{"list", "", false}, {"get", "other", false}, {"get", "allowed-pod", true}, {"create", "", false}} {
		if policyRulesAllow(rules, tc.verb, "", "pods", tc.name) != tc.allowed {
			t.Fatalf("named-resource boundary wrong for %#v", tc)
		}
	}
	subresourceRules := []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"*/log"}, Verbs: []string{"get"}}}
	if !policyRulesAllow(subresourceRules, "get", "", "pods/log", "") || policyRulesAllow(subresourceRules, "get", "", "pods/exec", "") {
		t.Fatal("subresource wildcard expanded to unrelated resources")
	}
}

func TestUserResourceAccessActionsSeparateReadWriteAndSensitiveCapabilities(t *testing.T) {
	viewer, _ := FindMemberRoleTemplate("opshub-v2-namespace-viewer")
	operator, _ := FindMemberRoleTemplate("opshub-v2-namespace-operator")
	readActions, writeActions := actionsForRules(viewer.Rules), actionsForRules(operator.Rules)
	for _, action := range []string{"workloads.view", "pods.view", "metrics.view"} {
		if !stringInSlice(readActions, action) {
			t.Errorf("viewer missing %s", action)
		}
	}
	for _, action := range []string{"workloads.create", "workloads.update", "workloads.delete", "workloads.restart", "workloads.scale"} {
		if stringInSlice(readActions, action) || !stringInSlice(writeActions, action) {
			t.Errorf("read/write scope confused for %s", action)
		}
	}
	for _, action := range []string{"pods.logs", "logs.query", "pods.exec", "pods.files", "secrets.view", "rbac.manage"} {
		if stringInSlice(readActions, action) || stringInSlice(writeActions, action) {
			t.Errorf("sensitive capability %s implicitly enabled", action)
		}
	}
}

func TestUserResourceAccessNamespaceCandidatesRejectAmbiguousLegacyAndUnsafeNames(t *testing.T) {
	grants := []ResourceAccessGrant{
		{RoleType: "ClusterRole", RoleNamespace: "dev", BindingKind: "RoleBinding"},
		{RoleType: "Role", RoleNamespace: "prod"},
		{RoleType: "ClusterRole", RoleNamespace: "legacy-broad"},
		{RoleType: "ClusterRole", RoleNamespace: "cluster-binding", BindingKind: "ClusterRoleBinding"},
		{RoleType: "Role", RoleNamespace: "../prod"},
		{RoleType: "ClusterRole", RoleNamespace: "dev", BindingKind: "RoleBinding"},
		{RoleType: "ClusterRole"},
	}
	if got := namespaceGrantCandidates(grants); !reflect.DeepEqual(got, []string{"dev", "prod"}) {
		t.Fatalf("invalid namespace candidates: %#v", got)
	}
}

func TestUserResourceAccessGrantDisplayMarksAmbiguousLegacyAsClusterScope(t *testing.T) {
	db, mock := governanceAccessDB(t)
	mock.ExpectQuery("SELECT .*FROM `k8s_user_role_bindings`.*cluster_id = .*user_id =").WithArgs(uint(4), uint(7)).WillReturnRows(
		sqlmock.NewRows([]string{"id", "role_name", "role_namespace", "role_type", "binding_kind"}).
			AddRow(1, "cluster-viewer", "dev", "ClusterRole", "").
			AddRow(2, "opshub-v2-namespace-viewer", "prod", "ClusterRole", "RoleBinding").
			AddRow(3, "opshub-v2-unknown", "test", "ClusterRole", "RoleBinding"))
	grants, err := NewClusterService(db).userAccessGrants(context.Background(), 4, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(grants) != 3 || grants[0].Scope != "cluster" || !grants[0].Legacy || grants[1].Scope != "namespace" || grants[1].Legacy || !grants[2].Legacy {
		t.Fatalf("misleading grant display: %#v", grants)
	}
}

func TestUserResourceAccessLegacyNamespaceRecordRequiresActualGlobalPermission(t *testing.T) {
	for _, tc := range []struct {
		name, bindingKind      string
		allowed, reviewError   bool
		wantGlobal, wantReview bool
	}{
		{name: "legacy cluster binding with global grant", allowed: true, wantGlobal: true, wantReview: true},
		{name: "legacy record with revoked global grant", wantReview: true},
		{name: "legacy record with unavailable authorization", reviewError: true, wantReview: true},
		{name: "explicit namespace binding is never a global candidate", bindingKind: "RoleBinding", allowed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := governanceAccessDB(t)
			mock.ExpectQuery("SELECT .*FROM `k8s_user_role_bindings`.*cluster_id = .*user_id =").WithArgs(uint(4), uint(7)).WillReturnRows(
				sqlmock.NewRows([]string{"id", "role_name", "role_namespace", "role_type", "binding_kind"}).
					AddRow(1, "cluster-viewer", "legacy-dev", "ClusterRole", tc.bindingKind))
			grants, err := NewClusterService(db).userAccessGrants(context.Background(), 4, 7)
			if err != nil {
				t.Fatal(err)
			}
			client := fake.NewSimpleClientset()
			reviews, identities := 0, 0
			client.PrependReactor("create", "selfsubjectaccessreviews", func(action ktesting.Action) (bool, runtime.Object, error) {
				reviews++
				_, attrs := resourceCheckFromReview(action)
				if attrs.Verb != "list" || attrs.Namespace != "" || attrs.Name != "" {
					t.Fatalf("legacy candidate authorized with a scoped review: %#v", attrs)
				}
				if tc.reviewError {
					return true, nil, errors.New("authorization unavailable")
				}
				return true, &authorizationv1.SelfSubjectAccessReview{Status: authorizationv1.SubjectAccessReviewStatus{Allowed: tc.allowed}}, nil
			})
			global, err := resolveGrantedAllNamespaces(context.Background(), grants, func(context.Context) (kubernetes.Interface, error) {
				identities++
				return client, nil
			})
			if global != tc.wantGlobal || (err != nil) != tc.reviewError || (reviews > 0) != tc.wantReview || (identities > 0) != tc.wantReview {
				t.Fatalf("global=%v err=%v reviews=%d identities=%d", global, err, reviews, identities)
			}
			if tc.bindingKind == "" && len(namespaceGrantCandidates(grants)) != 0 {
				t.Fatal("ambiguous legacy record misrepresented as a namespace grant")
			}
		})
	}
}

func TestUserResourceAccessMembershipRequiresActiveAccountCredentialAndGrant(t *testing.T) {
	for _, count := range []int{0, 1} {
		db, mock := governanceAccessDB(t)
		mock.ExpectQuery("SELECT count.*FROM sys_user AS u.*u.status = 1 AND u.deleted_at IS NULL.*c.is_deleted = 0.*k.is_active = 1 AND k.revoked_at IS NULL.*EXISTS .*k8s_user_role_bindings").
			WithArgs(uint(7), uint(4), uint(4), uint(4)).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(count))
		err := NewClusterService(db).CheckUserResourceMembership(context.Background(), 4, 7)
		if count == 0 && !errors.Is(err, ErrClusterAccessDenied) {
			t.Fatal("missing current membership accepted")
		}
		if count == 1 && err != nil {
			t.Fatal(err)
		}
	}
}

func TestUserResourceAccessSSARUsesExactVerbSubresourceAndNamespace(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("create", "selfsubjectaccessreviews", func(action ktesting.Action) (bool, runtime.Object, error) {
		request := action.(ktesting.CreateAction).GetObject().(*authorizationv1.SelfSubjectAccessReview)
		attrs := request.Spec.ResourceAttributes
		if attrs.Namespace != "dev" || attrs.Resource != "pods" || attrs.Subresource != "log" || attrs.Verb != "get" || attrs.Name != "api" {
			t.Fatalf("incorrect self permission review: %#v", attrs)
		}
		return true, &authorizationv1.SelfSubjectAccessReview{Status: authorizationv1.SubjectAccessReviewStatus{Allowed: true}}, nil
	})
	allowed, err := UserCanResource(context.Background(), client, "get", "", "pods/log", "dev", "api")
	if err != nil || !allowed {
		t.Fatalf("confirmed permission not returned: %v %v", allowed, err)
	}
}

func TestUserResourceAccessSSARDeniedAndEvaluationErrorsFailClosed(t *testing.T) {
	for _, status := range []authorizationv1.SubjectAccessReviewStatus{{Allowed: false}, {Allowed: true, Denied: true}, {Allowed: true, EvaluationError: "authorizer unavailable"}} {
		client := fake.NewSimpleClientset()
		client.PrependReactor("create", "selfsubjectaccessreviews", func(ktesting.Action) (bool, runtime.Object, error) {
			return true, &authorizationv1.SelfSubjectAccessReview{Status: status}, nil
		})
		allowed, _ := UserCanResource(context.Background(), client, "get", "", "pods/log", "prod", "")
		if allowed {
			t.Fatalf("unconfirmed permission allowed: %#v", status)
		}
	}
}
