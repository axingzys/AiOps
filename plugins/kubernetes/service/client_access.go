package service

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

const clientAccessKind = "client-access"
const clientAccessLabel = "opshub.ydcloud-dy.com/client-access"
const clientAccessOperationLabel = "opshub.ydcloud-dy.com/client-access-operation"

type ClientAccessService struct{ *NamespaceAccessService }

func NewClientAccessService(db *gorm.DB, clusters *ClusterService, operations *ResourceOperationService) *ClientAccessService {
	return &ClientAccessService{NewNamespaceAccessService(db, clusters, operations)}
}

func MigrateClientAccess(db *gorm.DB) error {
	return db.AutoMigrate(&model.ClientAccessIdentity{}, &model.ClientAccessCredential{}, &model.ClientAccessGrant{}, &model.ClientAccessAudit{})
}

func RegisterClientAccessExecutor(operations *ResourceOperationService, service *ClientAccessService) error {
	return operations.Register(clientAccessKind, ClusterGovernanceManage, service)
}

type ClientAccessSubject struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Namespace string `json:"namespace,omitempty"`
	UID       string `json:"uid,omitempty"`
}

func clientIdentityID(cluster uint, subject ClientAccessSubject) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("opshub-client:%d:%s:%s:%s", cluster, subject.Kind, subject.Namespace, subject.Name))).String()
}

func normalizedClientSubject(subject rbacv1.Subject, namespace string) ClientAccessSubject {
	if subject.Kind == "ServiceAccount" {
		if subject.Namespace == "" {
			subject.Namespace = namespace
		}
		return ClientAccessSubject{Kind: subject.Kind, Name: subject.Name, Namespace: subject.Namespace}
	}
	if subject.Kind == "User" && strings.HasPrefix(subject.Name, "system:serviceaccount:") {
		parts := strings.Split(subject.Name, ":")
		if len(parts) == 4 {
			return ClientAccessSubject{Kind: "ServiceAccount", Namespace: parts[2], Name: parts[3]}
		}
	}
	return ClientAccessSubject{Kind: subject.Kind, Name: subject.Name}
}

func sameClientSubject(a, b ClientAccessSubject) bool {
	return a.Kind == b.Kind && a.Name == b.Name && a.Namespace == b.Namespace
}
func clientSubjectMatches(subject rbacv1.Subject, namespace string, target ClientAccessSubject) bool {
	return sameClientSubject(normalizedClientSubject(subject, namespace), target)
}

func protectedClientSubject(subject ClientAccessSubject) bool {
	return strings.HasPrefix(subject.Name, "system:") || (subject.Kind == "User" && (subject.Name == "admin" || subject.Name == "root" || subject.Name == "kubernetes-admin")) ||
		(subject.Kind == "ServiceAccount" && (subject.Namespace == "kube-system" || subject.Namespace == "kube-public" || subject.Namespace == "kube-node-lease"))
}

func validateClientSubject(subject ClientAccessSubject) error {
	if subject.Name == "" || len(subject.Name) > 253 || strings.ContainsAny(subject.Name, "\x00\r\n\t") || strings.TrimSpace(subject.Name) != subject.Name {
		return ErrNamespaceAccessInvalid
	}
	switch subject.Kind {
	case "User", "Group":
		if subject.Namespace != "" || subject.UID != "" {
			return ErrNamespaceAccessInvalid
		}
	case "ServiceAccount":
		if len(validation.IsDNS1123Subdomain(subject.Name)) != 0 || len(validation.IsDNS1123Label(subject.Namespace)) != 0 {
			return ErrNamespaceAccessInvalid
		}
	default:
		return ErrNamespaceAccessInvalid
	}
	if protectedClientSubject(subject) {
		return accessFail("系统身份请在原管理入口维护")
	}
	return nil
}

type ClientAccessRole struct {
	Kind      string              `json:"kind"`
	Name      string              `json:"name"`
	Namespace string              `json:"namespace,omitempty"`
	Hash      string              `json:"hash"`
	Rules     []rbacv1.PolicyRule `json:"rules"`
}

type ClientAccessBinding struct {
	ID              string              `json:"id"`
	Kind            string              `json:"kind"`
	Name            string              `json:"name"`
	Namespace       string              `json:"namespace,omitempty"`
	UID             string              `json:"uid"`
	ResourceVersion string              `json:"resourceVersion"`
	Hash            string              `json:"hash"`
	RoleKind        string              `json:"roleKind"`
	RoleName        string              `json:"roleName"`
	RoleHash        string              `json:"roleHash"`
	Rules           []rbacv1.PolicyRule `json:"rules"`
	Source          string              `json:"source"`
	Subject         rbacv1.Subject      `json:"subject"`
	SubjectCount    int                 `json:"subjectCount"`
	CanManage       bool                `json:"canManage"`
	CreatedAt       metav1.Time         `json:"createdAt"`
}

type ClientAccessCredentialView struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	Source      string     `json:"source"`
	State       string     `json:"state"`
	CreatedAt   time.Time  `json:"createdAt"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	Fingerprint string     `json:"fingerprint,omitempty"`
	OperationID string     `json:"operationId,omitempty"`
	CanDownload bool       `json:"canDownload"`
	Error       string     `json:"error,omitempty"`
}

type ClientAccessIdentityView struct {
	ID                  string                       `json:"id"`
	Subject             ClientAccessSubject          `json:"subject"`
	System              bool                         `json:"system"`
	Exists              bool                         `json:"exists"`
	Sources             []string                     `json:"sources"`
	Namespaces          []string                     `json:"namespaces"`
	ClusterBindingCount int                          `json:"clusterBindingCount"`
	Bindings            []ClientAccessBinding        `json:"bindings"`
	InheritedBindings   []ClientAccessBinding        `json:"inheritedBindings"`
	Credentials         []ClientAccessCredentialView `json:"credentials"`
	CanManage           bool                         `json:"canManage"`
	CanIssue            bool                         `json:"canIssue"`
	Pending             bool                         `json:"pending"`
	Blocked             bool                         `json:"blocked"`
	OperationID         string                       `json:"operationId,omitempty"`
	OperationStatus     string                       `json:"operationStatus,omitempty"`
}

type clientAccessSnapshot struct {
	identities map[string]*ClientAccessIdentityView
	roles      map[string]ClientAccessRole
}

func clientRoleKey(kind, namespace, name string) string {
	if kind == "ClusterRole" {
		namespace = ""
	}
	return kind + "/" + namespace + "/" + name
}

func (snapshot *clientAccessSnapshot) identity(cluster uint, subject ClientAccessSubject) *ClientAccessIdentityView {
	id := clientIdentityID(cluster, subject)
	if existing := snapshot.identities[id]; existing != nil {
		return existing
	}
	system := protectedClientSubject(subject)
	row := &ClientAccessIdentityView{ID: id, Subject: subject, System: system, Exists: subject.Kind != "ServiceAccount", Sources: []string{}, Namespaces: []string{}, Bindings: []ClientAccessBinding{}, InheritedBindings: []ClientAccessBinding{}, Credentials: []ClientAccessCredentialView{}, CanManage: !system, CanIssue: !system && subject.Kind != "Group"}
	snapshot.identities[id] = row
	return row
}

func appendClientSource(row *ClientAccessIdentityView, source string) {
	for _, value := range row.Sources {
		if value == source {
			return
		}
	}
	row.Sources = append(row.Sources, source)
}

func clientBindingSource(labels map[string]string) string {
	if labels[memberVersionLabel] != "" {
		return "platform"
	}
	if labels[clientAccessLabel] != "" {
		return "opshub"
	}
	if labels[accessGrantLabel] != "" {
		return "legacy"
	}
	return "external"
}

func clientBindingHash(ref rbacv1.RoleRef, subjects []rbacv1.Subject) string {
	return operationDigest([]any{ref, subjects})
}

func readClientAccessSnapshot(ctx context.Context, client kubernetes.Interface, cluster uint) (*clientAccessSnapshot, error) {
	roles, err := client.RbacV1().Roles("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, accessAPIError("读取命名空间角色失败", err)
	}
	clusterRoles, err := client.RbacV1().ClusterRoles().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, accessAPIError("读取集群角色失败", err)
	}
	bindings, err := client.RbacV1().RoleBindings("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, accessAPIError("读取命名空间授权失败", err)
	}
	global, err := client.RbacV1().ClusterRoleBindings().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, accessAPIError("读取集群授权失败", err)
	}
	accounts, err := client.CoreV1().ServiceAccounts("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, accessAPIError("读取服务账号失败", err)
	}
	snapshot := &clientAccessSnapshot{identities: map[string]*ClientAccessIdentityView{}, roles: map[string]ClientAccessRole{}}
	for _, r := range roles.Items {
		role := ClientAccessRole{Kind: "Role", Namespace: r.Namespace, Name: r.Name, Rules: r.Rules, Hash: operationDigest(r.Rules)}
		snapshot.roles[clientRoleKey(role.Kind, role.Namespace, role.Name)] = role
	}
	for _, r := range clusterRoles.Items {
		role := ClientAccessRole{Kind: "ClusterRole", Name: r.Name, Rules: r.Rules, Hash: operationDigest(r.Rules)}
		snapshot.roles[clientRoleKey(role.Kind, "", role.Name)] = role
	}
	for _, account := range accounts.Items {
		row := snapshot.identity(cluster, ClientAccessSubject{Kind: "ServiceAccount", Namespace: account.Namespace, Name: account.Name})
		row.Subject.UID, row.Exists = string(account.UID), true
		appendClientSource(row, "external")
	}
	add := func(kind string, meta metav1.ObjectMeta, ref rbacv1.RoleRef, subjects []rbacv1.Subject) {
		seen := map[string]bool{}
		for _, subject := range subjects {
			normalized := normalizedClientSubject(subject, meta.Namespace)
			if normalized.Kind != "User" && normalized.Kind != "ServiceAccount" && normalized.Kind != "Group" {
				continue
			}
			row := snapshot.identity(cluster, normalized)
			if seen[row.ID] {
				continue
			}
			seen[row.ID] = true
			role, available := snapshot.roles[clientRoleKey(ref.Kind, meta.Namespace, ref.Name)]
			source := clientBindingSource(meta.Labels)
			row.Bindings = append(row.Bindings, ClientAccessBinding{ID: operationDigest([]string{kind, string(meta.UID), subject.Kind, subject.Namespace, subject.Name}), Kind: kind, Name: meta.Name, Namespace: meta.Namespace, UID: string(meta.UID), ResourceVersion: meta.ResourceVersion, Hash: clientBindingHash(ref, subjects), RoleKind: ref.Kind, RoleName: ref.Name, RoleHash: role.Hash, Rules: role.Rules, Subject: subject, SubjectCount: len(subjects), Source: source, CreatedAt: meta.CreationTimestamp, CanManage: !row.System && source != "platform" && len(meta.OwnerReferences) == 0 && meta.DeletionTimestamp == nil && available})
			appendClientSource(row, source)
		}
	}
	for _, binding := range bindings.Items {
		add("RoleBinding", binding.ObjectMeta, binding.RoleRef, binding.Subjects)
	}
	for _, binding := range global.Items {
		add("ClusterRoleBinding", binding.ObjectMeta, binding.RoleRef, binding.Subjects)
	}
	return snapshot, nil
}

func (snapshot *clientAccessSnapshot) addInheritedBindings(cluster uint) {
	for _, row := range snapshot.identities {
		groups := []string{"system:authenticated"}
		if row.Subject.Kind == "ServiceAccount" {
			groups = append(groups, "system:serviceaccounts", "system:serviceaccounts:"+row.Subject.Namespace)
		}
		if row.Subject.Kind != "Group" {
			for _, group := range groups {
				if inherited := snapshot.identities[clientIdentityID(cluster, ClientAccessSubject{Kind: "Group", Name: group})]; inherited != nil {
					for _, binding := range inherited.Bindings {
						binding.CanManage = false
						row.InheritedBindings = append(row.InheritedBindings, binding)
					}
				}
			}
		}
	}
}

func (s *ClientAccessService) inventory(ctx context.Context, actor, cluster uint) (*clientAccessSnapshot, error) {
	if err := s.authorize(ctx, actor, cluster); err != nil {
		return nil, err
	}
	client, _, err := s.adminClient(ctx, actor, cluster)
	if err != nil {
		return nil, err
	}
	snapshot, err := readClientAccessSnapshot(ctx, client, cluster)
	if err != nil {
		return nil, err
	}
	var identities []model.ClientAccessIdentity
	if err := s.db.WithContext(ctx).Where("cluster_id = ?", cluster).Find(&identities).Error; err != nil {
		return nil, err
	}
	for _, identity := range identities {
		snapshot.identity(cluster, ClientAccessSubject{Kind: identity.Kind, Name: identity.Name, Namespace: identity.Namespace})
	}
	if err := s.addClientCredentials(ctx, actor, cluster, snapshot); err != nil {
		return nil, err
	}
	snapshot.addInheritedBindings(cluster)
	var operations []model.ResourceOperation
	if err := s.db.WithContext(ctx).Where("kind = ? AND status IN ?", clientAccessKind, []string{model.ResourceOperationPending, model.ResourceOperationRunning, model.ResourceOperationNeedsAttention}).Find(&operations).Error; err != nil {
		return nil, err
	}
	for _, op := range operations {
		if op.Target.ClusterID != cluster || op.ResolvedAt != nil {
			continue
		}
		if row := snapshot.identities[op.Target.Name]; row != nil {
			row.Pending = op.Status == model.ResourceOperationPending || op.Status == model.ResourceOperationRunning
			row.Blocked = op.Status == model.ResourceOperationNeedsAttention
			row.OperationStatus = op.Status
			if op.ActorID == actor {
				row.OperationID = op.ID
			}
		}
	}
	for _, row := range snapshot.identities {
		if row.Subject.Kind == "ServiceAccount" && !row.Exists {
			row.CanManage, row.CanIssue = false, false
		}
		namespaces := map[string]bool{}
		for _, binding := range row.Bindings {
			if binding.Namespace == "" {
				row.ClusterBindingCount++
			} else {
				namespaces[binding.Namespace] = true
			}
		}
		for namespace := range namespaces {
			row.Namespaces = append(row.Namespaces, namespace)
		}
		sort.Strings(row.Namespaces)
		sort.Strings(row.Sources)
		sort.Slice(row.Bindings, func(i, j int) bool {
			a, b := row.Bindings[i], row.Bindings[j]
			return a.Namespace+"/"+a.Name < b.Namespace+"/"+b.Name
		})
		sort.Slice(row.Credentials, func(i, j int) bool { return row.Credentials[i].CreatedAt.After(row.Credentials[j].CreatedAt) })
	}
	return snapshot, nil
}

type ClientAccessListOptions struct {
	Search, Namespace, Kind, Source string
	ShowSystem                      bool
	Page, PageSize                  int
}

func (s *ClientAccessService) ListClients(ctx context.Context, actor, cluster uint, options ClientAccessListOptions) ([]ClientAccessIdentityView, int, error) {
	if options.Page < 1 || options.PageSize < 1 || options.PageSize > 100 || len(options.Search) > 253 {
		return nil, 0, ErrNamespaceAccessInvalid
	}
	snapshot, err := s.inventory(ctx, actor, cluster)
	if err != nil {
		return nil, 0, err
	}
	rows := []ClientAccessIdentityView{}
	for _, row := range snapshot.identities {
		if (!options.ShowSystem && row.System) || (options.Kind != "" && row.Subject.Kind != options.Kind) || (options.Search != "" && !strings.Contains(strings.ToLower(row.Subject.Name), strings.ToLower(options.Search))) {
			continue
		}
		if options.Namespace != "" {
			found := row.ClusterBindingCount > 0 || (row.Subject.Kind == "ServiceAccount" && row.Subject.Namespace == options.Namespace)
			for _, namespace := range row.Namespaces {
				found = found || namespace == options.Namespace
			}
			if !found {
				continue
			}
		}
		if options.Source != "" {
			found := false
			for _, source := range row.Sources {
				found = found || source == options.Source
			}
			if !found {
				continue
			}
		}
		rows = append(rows, *row)
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		return a.Subject.Name+"/"+a.Subject.Namespace+"/"+a.Subject.Kind < b.Subject.Name+"/"+b.Subject.Namespace+"/"+b.Subject.Kind
	})
	total := len(rows)
	if options.Page-1 > total/options.PageSize {
		return []ClientAccessIdentityView{}, total, nil
	}
	start := (options.Page - 1) * options.PageSize
	if start >= total {
		return []ClientAccessIdentityView{}, total, nil
	}
	end := start + options.PageSize
	if end > total {
		end = total
	}
	return rows[start:end], total, nil
}

func (s *ClientAccessService) GetClient(ctx context.Context, actor, cluster uint, id string) (*ClientAccessIdentityView, error) {
	snapshot, err := s.inventory(ctx, actor, cluster)
	if err != nil {
		return nil, err
	}
	if row := snapshot.identities[id]; row != nil {
		return row, nil
	}
	return nil, gorm.ErrRecordNotFound
}

func (s *ClientAccessService) ClientOptions(ctx context.Context, actor, cluster uint) ([]ClientAccessRole, error) {
	if err := s.authorize(ctx, actor, cluster); err != nil {
		return nil, err
	}
	client, _, err := s.adminClient(ctx, actor, cluster)
	if err != nil {
		return nil, err
	}
	snapshot, err := readClientAccessSnapshot(ctx, client, cluster)
	if err != nil {
		return nil, err
	}
	roles := []ClientAccessRole{}
	for _, role := range snapshot.roles {
		if !strings.HasPrefix(role.Name, "system:") {
			roles = append(roles, role)
		}
	}
	sort.Slice(roles, func(i, j int) bool {
		return clientRoleKey(roles[i].Kind, roles[i].Namespace, roles[i].Name) < clientRoleKey(roles[j].Kind, roles[j].Namespace, roles[j].Name)
	})
	return roles, nil
}
