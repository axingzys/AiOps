package service

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	authorizationv1 "k8s.io/api/authorization/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/flowcontrol"
)

// ResourceAccessGrant deliberately contains no credential material. Legacy grants
// remain visible for migration; their names are never treated as proof of access.
type ResourceAccessGrant struct {
	ID            uint64 `json:"id"`
	RoleName      string `json:"roleName"`
	RoleNamespace string `json:"roleNamespace"`
	RoleType      string `json:"roleType"`
	BindingKind   string `json:"-"`
	Scope         string `json:"scope" gorm:"-"`
	Legacy        bool   `json:"legacy" gorm:"-"`
}

type ResourceAccessSnapshot struct {
	ClusterID        uint                           `json:"clusterId"`
	UserID           uint                           `json:"userId"`
	PlatformAdmin    bool                           `json:"platformAdmin"`
	CredentialReady  bool                           `json:"credentialReady"`
	AllNamespaces    bool                           `json:"allNamespaces"`
	Namespaces       []string                       `json:"namespaces"`
	ClusterActions   []string                       `json:"clusterActions"`
	NamespaceActions map[string][]string            `json:"namespaceActions"`
	NamespaceRules   map[string][]rbacv1.PolicyRule `json:"namespaceRules"`
	Grants           []ResourceAccessGrant          `json:"grants"`
	Warnings         []string                       `json:"warnings"`
}

func (s *ClusterService) userAccessGrants(ctx context.Context, clusterID, userID uint) ([]ResourceAccessGrant, error) {
	grants := []ResourceAccessGrant{}
	err := s.db.WithContext(ctx).Table("k8s_user_role_bindings").
		Select("id, role_name, role_namespace, role_type, binding_kind").
		Where("cluster_id = ? AND user_id = ?", clusterID, userID).Order("id ASC").Scan(&grants).Error
	for i := range grants {
		grants[i].Scope = "cluster"
		if grants[i].RoleNamespace != "" {
			grants[i].Scope = "namespace"
		}
		_, knownTemplate := FindMemberRoleTemplate(grants[i].RoleName)
		grants[i].Legacy = !knownTemplate || grants[i].BindingKind == "" || grants[i].RoleType != "ClusterRole"
		if grants[i].BindingKind == "" && grants[i].RoleType == "ClusterRole" && grants[i].RoleNamespace != "" {
			grants[i].Scope = "cluster"
		}
	}
	return grants, err
}

func namespaceGrantCandidates(grants []ResourceAccessGrant) []string {
	seen := map[string]bool{}
	for _, g := range grants {
		if g.RoleNamespace == "" || len(validation.IsDNS1123Label(g.RoleNamespace)) > 0 {
			continue
		}
		// Old ClusterRole + namespace records may have created a cluster-wide
		// binding. Only an explicit new RoleBinding or a legacy Role is scoped.
		if g.BindingKind == "RoleBinding" || (g.BindingKind == "" && g.RoleType == "Role") {
			seen[g.RoleNamespace] = true
		}
	}
	names := make([]string, 0, len(seen))
	for ns := range seen {
		names = append(names, ns)
	}
	sort.Strings(names)
	return names
}

// CheckUserResourceMembership is also used by transports holding an issued token.
// A disabled account, revoked credential or last-grant removal takes effect on
// the next request, including requests from a background operation.
func (s *ClusterService) CheckUserResourceMembership(ctx context.Context, clusterID, userID uint) error {
	var count int64
	err := s.db.WithContext(ctx).Table("sys_user AS u").Where("u.id = ? AND u.status = 1 AND u.deleted_at IS NULL", userID).
		Where("EXISTS (SELECT 1 FROM k8s_clusters c WHERE c.id = ? AND c.is_deleted = 0)", clusterID).
		Where("EXISTS (SELECT 1 FROM k8s_user_kube_configs k WHERE k.user_id = u.id AND k.cluster_id = ? AND k.is_active = 1 AND k.revoked_at IS NULL AND k.service_account <> '')", clusterID).
		Where("EXISTS (SELECT 1 FROM k8s_user_role_bindings b WHERE b.user_id = u.id AND b.cluster_id = ?)", clusterID).Count(&count).Error
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrClusterAccessDenied
	}
	return nil
}

// ResolveUserAccess returns possible namespace scopes and verifies broad access
// with the actor's live Kubernetes identity. Callers must still authorize the
// exact resource/verb, especially shared-observer queries such as Loki.
func (s *ClusterService) ResolveUserAccess(ctx context.Context, clusterID, userID uint) (*ResourceAccessSnapshot, error) {
	admin, err := s.isPlatformAdmin(ctx, userID)
	if err != nil {
		return nil, err
	}
	var count int64
	if err := s.db.WithContext(ctx).Table("k8s_clusters").Where("id = ? AND is_deleted = 0", clusterID).Count(&count).Error; err != nil {
		return nil, err
	}
	if count != 1 {
		return nil, ErrClusterAccessDenied
	}
	snapshot := &ResourceAccessSnapshot{ClusterID: clusterID, UserID: userID, PlatformAdmin: admin, CredentialReady: true,
		Namespaces: []string{}, ClusterActions: []string{}, NamespaceActions: map[string][]string{}, NamespaceRules: map[string][]rbacv1.PolicyRule{}, Grants: []ResourceAccessGrant{}, Warnings: []string{}}
	if admin {
		snapshot.AllNamespaces = true
		return snapshot, nil
	}
	if err := s.CheckUserResourceMembership(ctx, clusterID, userID); err != nil {
		return nil, err
	}
	grants, err := s.userAccessGrants(ctx, clusterID, userID)
	if err != nil {
		return nil, err
	}
	snapshot.Grants = grants
	snapshot.Namespaces = namespaceGrantCandidates(grants)
	for _, g := range grants {
		if g.Legacy {
			snapshot.Warnings = append(snapshot.Warnings, "旧版授权继续生效；请由管理员预览实际规则后迁移到新模板。")
			break
		}
	}
	snapshot.AllNamespaces, err = resolveGrantedAllNamespaces(ctx, grants, func(ctx context.Context) (kubernetes.Interface, error) {
		return s.GetClientsetForUser(ctx, clusterID, userID)
	})
	if err != nil {
		return nil, err
	}
	return snapshot, nil
}

func resolveGrantedAllNamespaces(ctx context.Context, grants []ResourceAccessGrant, getClient func(context.Context) (kubernetes.Interface, error)) (bool, error) {
	clusterCandidate := false
	for _, g := range grants {
		// Legacy ClusterRole records can contain a namespace even though the old
		// implementation created a ClusterRoleBinding. Scope is normalized when
		// loading grants; it is only a candidate, never proof of broad permission.
		if g.Scope == "cluster" && g.RoleType == "ClusterRole" {
			clusterCandidate = true
			break
		}
	}
	if !clusterCandidate {
		return false, nil
	}
	client, err := getClient(ctx)
	if err != nil {
		return false, err
	}
	for _, resource := range []struct{ group, name string }{{"", "pods"}, {"apps", "deployments"}, {"", "services"}, {"", "configmaps"}, {"", "secrets"}, {"", "persistentvolumeclaims"}, {"rbac.authorization.k8s.io", "roles"}} {
		allowed, err := UserCanResource(ctx, client, "list", resource.group, resource.name, "", "")
		if err != nil {
			return false, err
		}
		if allowed {
			return true, nil
		}
	}
	return false, nil
}

func UserCanResource(ctx context.Context, client kubernetes.Interface, verb, group, resource, namespace, name string) (bool, error) {
	parts := strings.SplitN(resource, "/", 2)
	attrs := &authorizationv1.ResourceAttributes{Verb: verb, Group: group, Resource: parts[0], Namespace: namespace, Name: name}
	if len(parts) == 2 {
		attrs.Subresource = parts[1]
	}
	result, err := client.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: attrs}}, metav1.CreateOptions{})
	if err != nil {
		return false, err
	}
	if result.Status.EvaluationError != "" {
		return false, fmt.Errorf("权限评估失败: %s", result.Status.EvaluationError)
	}
	return result.Status.Allowed && !result.Status.Denied, nil
}

type resourceActionCheck struct{ verb, group, resource string }
type resourceAction struct {
	name   string
	checks []resourceActionCheck
}

func check(verb, group, resource string) resourceActionCheck {
	return resourceActionCheck{verb, group, resource}
}

var clusterResourceActions = []resourceAction{
	{"nodes.view", []resourceActionCheck{check("list", "", "nodes")}},
	{"nodes.update", []resourceActionCheck{check("get", "", "nodes"), check("patch", "", "nodes"), check("update", "", "nodes")}},
	{"nodes.drain", []resourceActionCheck{check("patch", "", "nodes"), check("list", "", "pods"), check("create", "", "pods/eviction")}},
	{"nodes.delete", []resourceActionCheck{check("delete", "", "nodes")}},
	{"nodes.shell", []resourceActionCheck{check("create", "", "pods"), check("create", "", "pods/exec"), check("get", "", "nodes")}},
	{"namespaces.view", []resourceActionCheck{check("list", "", "namespaces")}},
	{"namespaces.create", []resourceActionCheck{check("create", "", "namespaces")}},
	{"namespaces.update", []resourceActionCheck{check("update", "", "namespaces")}},
	{"namespaces.delete", []resourceActionCheck{check("delete", "", "namespaces")}},
	{"storage.cluster.view", []resourceActionCheck{check("list", "", "persistentvolumes"), check("list", "storage.k8s.io", "storageclasses")}},
	{"rbac.view", []resourceActionCheck{check("list", "rbac.authorization.k8s.io", "clusterroles")}},
	{"rbac.manage", []resourceActionCheck{check("create", "rbac.authorization.k8s.io", "clusterroles"), check("create", "rbac.authorization.k8s.io", "clusterrolebindings")}},
}

var namespaceResourceActions = []resourceAction{
	{"workloads.view", []resourceActionCheck{check("list", "apps", "deployments")}},
	{"workloads.create", []resourceActionCheck{check("create", "apps", "deployments")}},
	{"workloads.update", []resourceActionCheck{check("update", "apps", "deployments")}},
	{"workloads.delete", []resourceActionCheck{check("delete", "apps", "deployments")}},
	{"workloads.restart", []resourceActionCheck{check("patch", "apps", "deployments")}},
	{"workloads.scale", []resourceActionCheck{check("update", "apps", "deployments/scale")}},
	{"pods.view", []resourceActionCheck{check("list", "", "pods")}},
	{"pods.delete", []resourceActionCheck{check("delete", "", "pods")}},
	{"pods.evict", []resourceActionCheck{check("get", "", "pods"), check("create", "", "pods/eviction")}},
	{"pods.logs", []resourceActionCheck{check("get", "", "pods/log")}},
	{"pods.exec", []resourceActionCheck{check("create", "", "pods/exec")}},
	{"pods.files", []resourceActionCheck{check("create", "", "pods/exec")}},
	{"services.view", []resourceActionCheck{check("list", "", "services")}},
	{"services.manage", []resourceActionCheck{check("create", "", "services"), check("update", "", "services"), check("delete", "", "services")}},
	{"configmaps.view", []resourceActionCheck{check("list", "", "configmaps")}},
	{"configmaps.manage", []resourceActionCheck{check("create", "", "configmaps"), check("update", "", "configmaps"), check("delete", "", "configmaps")}},
	{"secrets.view", []resourceActionCheck{check("get", "", "secrets"), check("list", "", "secrets")}},
	{"secrets.manage", []resourceActionCheck{check("create", "", "secrets"), check("update", "", "secrets"), check("delete", "", "secrets")}},
	{"storage.view", []resourceActionCheck{check("list", "", "persistentvolumeclaims")}},
	{"storage.manage", []resourceActionCheck{check("create", "", "persistentvolumeclaims"), check("update", "", "persistentvolumeclaims"), check("delete", "", "persistentvolumeclaims")}},
	{"rbac.view", []resourceActionCheck{check("list", "rbac.authorization.k8s.io", "roles"), check("list", "rbac.authorization.k8s.io", "rolebindings")}},
	{"rbac.manage", []resourceActionCheck{check("create", "rbac.authorization.k8s.io", "roles"), check("create", "rbac.authorization.k8s.io", "rolebindings")}},
	{"logs.query", []resourceActionCheck{check("list", "", "pods"), check("get", "", "pods/log")}},
	{"metrics.view", []resourceActionCheck{check("list", "metrics.k8s.io", "pods")}},
}

func policyRulesAllow(rules []rbacv1.PolicyRule, verb, group, resource, name string) bool {
	contains := func(values []string, wanted string) bool {
		for _, v := range values {
			if v == "*" || v == wanted {
				return true
			}
		}
		return false
	}
	for _, rule := range rules {
		if !contains(rule.Verbs, verb) || !contains(rule.APIGroups, group) {
			continue
		}
		matchesResource := contains(rule.Resources, resource)
		if parts := strings.SplitN(resource, "/", 2); len(parts) == 2 {
			matchesResource = matchesResource || contains(rule.Resources, "*/"+parts[1])
		}
		if !matchesResource {
			continue
		}
		if len(rule.ResourceNames) > 0 {
			// resourceNames has no wildcard semantics and never authorizes an
			// unfiltered list, create or a request without an exact object name.
			matched := false
			for _, allowed := range rule.ResourceNames {
				if name != "" && name == allowed {
					matched = true
				}
			}
			if !matched {
				continue
			}
		}
		return true
	}
	return false
}

func actionsForRules(rules []rbacv1.PolicyRule) []string {
	result := []string{}
	for _, action := range namespaceResourceActions {
		allowed := true
		for _, c := range action.checks {
			if !policyRulesAllow(rules, c.verb, c.group, c.resource, "") {
				allowed = false
				break
			}
		}
		if allowed {
			result = append(result, action.name)
		}
	}
	return result
}

// The UI checks the concrete resource behind every workload row. A Deployment
// grant is not evidence about Jobs, Pods or the other workload kinds.
func namespaceRuleChecks() []resourceActionCheck {
	checks := []resourceActionCheck{}
	seen := map[resourceActionCheck]bool{}
	add := func(c resourceActionCheck) {
		if !seen[c] {
			seen[c] = true
			checks = append(checks, c)
		}
	}
	for _, action := range namespaceResourceActions {
		for _, c := range action.checks {
			add(c)
		}
	}
	for _, resource := range []struct{ group, name string }{
		{"apps", "deployments"}, {"apps", "statefulsets"}, {"apps", "daemonsets"},
		{"batch", "jobs"}, {"batch", "cronjobs"}, {"apps", "replicasets"},
		{"", "replicationcontrollers"}, {"", "pods"},
	} {
		for _, verb := range []string{"get", "list", "watch", "create", "update", "patch", "delete"} {
			add(check(verb, resource.group, resource.name))
		}
	}
	for _, resource := range []struct{ group, name string }{
		{"apps", "deployments/scale"}, {"apps", "statefulsets/scale"},
		{"apps", "replicasets/scale"}, {"", "replicationcontrollers/scale"},
	} {
		for _, verb := range []string{"get", "update", "patch"} {
			add(check(verb, resource.group, resource.name))
		}
	}
	for _, verb := range []string{"patch", "update"} {
		add(check(verb, "", "pods/ephemeralcontainers"))
	}
	return checks
}

const userAccessReviewWorkers = 6

// Snapshot reviews have a bounded, request-local budget. Do not change the
// resource client's rate limiter or bypass the actor's credential transport.
func newUserAccessReviewClient(config *rest.Config) (kubernetes.Interface, error) {
	local := rest.CopyConfig(config)
	local.QPS, local.Burst = 20, userAccessReviewWorkers
	local.RateLimiter = flowcontrol.NewTokenBucketRateLimiter(local.QPS, local.Burst)
	return kubernetes.NewForConfig(local)
}

func confirmResourceChecks(ctx context.Context, client kubernetes.Interface, checks []resourceActionCheck, cache map[resourceActionCheck]bool) error {
	unique := map[resourceActionCheck]bool{}
	pending := []resourceActionCheck{}
	for _, c := range checks {
		_, known := cache[c]
		if !known && !unique[c] {
			unique[c] = true
			pending = append(pending, c)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type answer struct {
		check   resourceActionCheck
		allowed bool
		err     error
	}
	jobs := make(chan resourceActionCheck, len(pending))
	results := make(chan answer, len(pending))
	for _, c := range pending {
		jobs <- c
	}
	close(jobs)
	var workers sync.WaitGroup
	for i := 0; i < userAccessReviewWorkers && i < len(pending); i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for c := range jobs {
				if ctx.Err() != nil {
					return
				}
				allowed, err := UserCanResource(ctx, client, c.verb, c.group, c.resource, "", "")
				results <- answer{c, allowed, err}
				if err != nil {
					cancel()
					return
				}
			}
		}()
	}
	workers.Wait()
	close(results)
	confirmed := map[resourceActionCheck]bool{}
	for answer := range results {
		if answer.err != nil {
			return answer.err
		}
		confirmed[answer.check] = answer.allowed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for c, allowed := range confirmed {
		cache[c] = allowed
	}
	return nil
}

// An unnamed, cluster-wide SSAR proves one exact verb/group/resource grant.
// Named-resource permissions fail that review and are never widened to all
// objects; selecting a namespace still obtains its full SSRR with resourceNames.
func confirmedNamespaceRules(ctx context.Context, client kubernetes.Interface, cache map[resourceActionCheck]bool) ([]rbacv1.PolicyRule, error) {
	if cache == nil {
		cache = map[resourceActionCheck]bool{}
	}
	checks := namespaceRuleChecks()
	if err := confirmResourceChecks(ctx, client, checks, cache); err != nil {
		return nil, err
	}
	type resourceKey struct{ group, resource string }
	rules := []rbacv1.PolicyRule{}
	indices := map[resourceKey]int{}
	for _, c := range checks {
		if !cache[c] {
			continue
		}
		key := resourceKey{c.group, c.resource}
		index, exists := indices[key]
		if !exists {
			index = len(rules)
			indices[key] = index
			rules = append(rules, rbacv1.PolicyRule{APIGroups: []string{c.group}, Resources: []string{c.resource}})
		}
		rules[index].Verbs = append(rules[index].Verbs, c.verb)
	}
	return rules, nil
}

// PopulateUserActions reports only confirmed permissions. Failed/incomplete
// reviews fail closed for that scope rather than inventing a role-based answer.
func (s *ClusterService) PopulateUserActions(ctx context.Context, snapshot *ResourceAccessSnapshot, selectedNamespace string) error {
	if snapshot.PlatformAdmin {
		for _, action := range clusterResourceActions {
			snapshot.ClusterActions = append(snapshot.ClusterActions, action.name)
		}
		snapshot.NamespaceRules["*"] = []rbacv1.PolicyRule{{APIGroups: []string{"*"}, Resources: []string{"*"}, Verbs: []string{"*"}}}
		snapshot.NamespaceActions["*"] = actionsForRules(snapshot.NamespaceRules["*"])
		return nil
	}
	config, err := s.GetRESTConfigForUser(ctx, snapshot.ClusterID, snapshot.UserID)
	if err != nil {
		return err
	}
	client, err := newUserAccessReviewClient(config)
	if err != nil {
		return err
	}
	return populateUserActionsWithClient(ctx, client, snapshot, selectedNamespace)
}

func populateUserActionsWithClient(ctx context.Context, client kubernetes.Interface, snapshot *ResourceAccessSnapshot, selectedNamespace string) error {
	snapshot.ClusterActions = []string{}
	snapshot.NamespaceActions = map[string][]string{}
	snapshot.NamespaceRules = map[string][]rbacv1.PolicyRule{}
	cache := map[resourceActionCheck]bool{}
	checks := []resourceActionCheck{}
	for _, action := range clusterResourceActions {
		checks = append(checks, action.checks...)
	}
	if selectedNamespace == "" && snapshot.AllNamespaces {
		checks = append(checks, namespaceRuleChecks()...)
	}
	if err := confirmResourceChecks(ctx, client, checks, cache); err != nil {
		return err
	}
	for _, action := range clusterResourceActions {
		allowed := true
		for _, c := range action.checks {
			if !cache[c] {
				allowed = false
				break
			}
		}
		if allowed {
			snapshot.ClusterActions = append(snapshot.ClusterActions, action.name)
		}
	}
	namespaces := append([]string{}, snapshot.Namespaces...)
	if selectedNamespace != "" {
		if !snapshot.AllNamespaces && !stringInSlice(namespaces, selectedNamespace) {
			return ErrClusterAccessDenied
		}
		namespaces = []string{selectedNamespace}
	} else if snapshot.AllNamespaces {
		namespaces = append([]string{""}, namespaces...)
	}
	if len(namespaces) > 128 {
		return fmt.Errorf("授权命名空间较多，请选择具体命名空间查看权限")
	}
	for _, ns := range namespaces {
		key := ns
		if key == "" {
			key = "*"
		}
		// SSRR cannot represent every namespace. Build only exact, confirmed
		// rules for '*' instead of inventing wildcard privileges or inferring
		// other workload kinds from a Deployment summary action.
		if ns == "" {
			rules, err := confirmedNamespaceRules(ctx, client, cache)
			if err != nil {
				return err
			}
			snapshot.NamespaceRules[key] = rules
			snapshot.NamespaceActions[key] = actionsForRules(rules)
			continue
		}
		review, err := client.AuthorizationV1().SelfSubjectRulesReviews().Create(ctx, &authorizationv1.SelfSubjectRulesReview{Spec: authorizationv1.SelfSubjectRulesReviewSpec{Namespace: ns}}, metav1.CreateOptions{})
		if err != nil {
			return err
		}
		if review.Status.Incomplete || review.Status.EvaluationError != "" {
			return fmt.Errorf("命名空间 %s 的权限评估不完整，请重试", ns)
		}
		rules := []rbacv1.PolicyRule{}
		for _, rule := range review.Status.ResourceRules {
			rules = append(rules, rbacv1.PolicyRule{APIGroups: rule.APIGroups, Resources: rule.Resources, Verbs: rule.Verbs, ResourceNames: rule.ResourceNames})
		}
		snapshot.NamespaceRules[key] = rules
		snapshot.NamespaceActions[key] = actionsForRules(rules)
	}
	return nil
}

func stringInSlice(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

// AllowedResourceClusterIDs filters the platform catalog; individual resource
// requests still require the current actor's Kubernetes authorization.
func (s *ClusterService) AllowedResourceClusterIDs(ctx context.Context, userID uint) ([]uint, bool, error) {
	admin, err := s.isPlatformAdmin(ctx, userID)
	if err != nil {
		return nil, false, err
	}
	if admin {
		return nil, true, nil
	}
	ids := []uint{}
	err = s.db.WithContext(ctx).Table("k8s_clusters c").Where("c.is_deleted = 0").
		Where("EXISTS (SELECT 1 FROM k8s_user_kube_configs k WHERE k.cluster_id=c.id AND k.user_id=? AND k.is_active=1 AND k.revoked_at IS NULL AND k.service_account <> '')", userID).
		Where("EXISTS (SELECT 1 FROM k8s_user_role_bindings b WHERE b.cluster_id=c.id AND b.user_id=?)", userID).Order("c.id ASC").Pluck("c.id", &ids).Error
	return ids, false, err
}
