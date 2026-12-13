package service

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// Templates are versioned and immutable: existing roles are never upgraded in place.
type MemberRoleTemplate struct {
	Name        string              `json:"name"`
	DisplayName string              `json:"displayName"`
	Description string              `json:"description"`
	Scope       string              `json:"scope"`
	Scopes      []string            `json:"scopes"`
	Sensitive   bool                `json:"sensitive"`
	Rules       []rbacv1.PolicyRule `json:"rules"`
}

func (t MemberRoleTemplate) AllowsScope(scope string) bool {
	for _, allowed := range t.Scopes {
		if scope == allowed {
			return true
		}
	}
	return false
}

func memberScope(namespace string) string {
	if namespace == "" {
		return "cluster"
	}
	return "namespace"
}

func memberRule(group string, resources, verbs []string) rbacv1.PolicyRule {
	return rbacv1.PolicyRule{APIGroups: []string{group}, Resources: resources, Verbs: verbs}
}

func MemberRoleTemplates() []MemberRoleTemplate {
	read := []string{"get", "list", "watch"}
	write := []string{"get", "list", "watch", "create", "update", "patch", "delete", "deletecollection"}
	namespaceRead := []rbacv1.PolicyRule{
		memberRule("", []string{"pods", "services", "endpoints", "configmaps", "persistentvolumeclaims", "events", "replicationcontrollers", "resourcequotas", "limitranges", "serviceaccounts"}, read),
		memberRule("apps", []string{"deployments", "replicasets", "statefulsets", "daemonsets", "controllerrevisions"}, read),
		memberRule("batch", []string{"jobs", "cronjobs"}, read),
		memberRule("autoscaling", []string{"horizontalpodautoscalers"}, read),
		memberRule("networking.k8s.io", []string{"ingresses", "networkpolicies"}, read),
		memberRule("discovery.k8s.io", []string{"endpointslices"}, read),
		memberRule("policy", []string{"poddisruptionbudgets"}, read),
		memberRule("metrics.k8s.io", []string{"pods"}, read),
		memberRule("events.k8s.io", []string{"events"}, read),
	}
	clusterRead := append([]rbacv1.PolicyRule{}, namespaceRead...)
	clusterRead = append(clusterRead,
		memberRule("", []string{"nodes", "namespaces", "persistentvolumes"}, read),
		memberRule("metrics.k8s.io", []string{"nodes"}, read),
		memberRule("storage.k8s.io", []string{"storageclasses", "csidrivers", "csinodes", "volumeattachments"}, read),
		memberRule("networking.k8s.io", []string{"ingressclasses"}, read),
		memberRule("apiextensions.k8s.io", []string{"customresourcedefinitions"}, read),
	)
	operator := append([]rbacv1.PolicyRule{}, namespaceRead...)
	operator = append(operator,
		memberRule("", []string{"pods", "services", "configmaps", "persistentvolumeclaims", "replicationcontrollers"}, write),
		memberRule("apps", []string{"deployments", "replicasets", "statefulsets", "daemonsets"}, write),
		memberRule("apps", []string{"deployments/scale", "replicasets/scale", "statefulsets/scale"}, []string{"get", "update", "patch"}),
		memberRule("batch", []string{"jobs", "cronjobs"}, write),
		memberRule("autoscaling", []string{"horizontalpodautoscalers"}, write),
		memberRule("networking.k8s.io", []string{"ingresses", "networkpolicies"}, write),
		memberRule("policy", []string{"poddisruptionbudgets"}, write),
	)
	nodeRead := []rbacv1.PolicyRule{
		memberRule("", []string{"nodes", "pods", "events"}, read),
		memberRule("metrics.k8s.io", []string{"nodes"}, read),
	}
	nodeOperator := append([]rbacv1.PolicyRule{}, nodeRead...)
	nodeOperator = append(nodeOperator, memberRule("", []string{"nodes"}, []string{"patch", "update"}), memberRule("", []string{"pods/eviction"}, []string{"create"}))
	makeTemplate := func(name, display, description, scope string, sensitive bool, rules []rbacv1.PolicyRule) MemberRoleTemplate {
		return MemberRoleTemplate{Name: "opshub-v2-" + name, DisplayName: display, Description: description, Scope: scope, Scopes: []string{scope}, Sensitive: sensitive, Rules: rules}
	}
	result := []MemberRoleTemplate{
		makeTemplate("cluster-viewer", "集群查看", "查看集群及全部命名空间的常用资源和指标；不含 Secrets 内容、日志、终端、代理或权限管理。", "cluster", false, clusterRead),
		makeTemplate("cluster-admin", "集群管理员", "授予整个集群的全部 Kubernetes 权限，包含 Secrets、终端和 RBAC 管理；不能使用其他只读授权限制此权限。", "cluster", true, []rbacv1.PolicyRule{{APIGroups: []string{"*"}, Resources: []string{"*"}, Verbs: []string{"*"}}, {NonResourceURLs: []string{"*"}, Verbs: []string{"*"}}}),
		makeTemplate("namespace-viewer", "命名空间查看", "仅查看指定命名空间的常用资源和指标；不含 Secrets 内容、日志、终端或 RBAC。", "namespace", false, namespaceRead),
		makeTemplate("namespace-operator", "命名空间运维", "部署、修改、删除工作负载和常用资源，可重启、扩缩容。部署权限允许使用命名空间中的 ServiceAccount 和挂载 Secret，请仅授予受信任成员。", "namespace", true, operator),
		makeTemplate("node-viewer", "节点查看", "查看所有节点、节点指标、Pod 元信息和事件。", "cluster", false, nodeRead),
		makeTemplate("node-operator", "节点运维", "修改节点标签/污点、暂停调度和通过 Eviction 排空节点；包含所有命名空间 Pod 元信息，不授予节点终端或节点代理。", "cluster", true, nodeOperator),
	}
	for _, item := range []MemberRoleTemplate{
		makeTemplate("log-reader", "日志读取", "读取授权范围内的 Pod 日志；日志可能包含应用敏感信息。", "namespace", true, []rbacv1.PolicyRule{memberRule("", []string{"pods", "pods/log"}, read)}),
		makeTemplate("terminal-operator", "容器终端与文件操作", "进入容器执行命令及进行基于 exec 的文件操作，可访问容器内挂载数据。", "namespace", true, []rbacv1.PolicyRule{memberRule("", []string{"pods"}, read), memberRule("", []string{"pods/exec", "pods/attach"}, []string{"get", "create"})}),
		makeTemplate("secret-reader", "Secrets 内容读取", "读取授权范围内的 Secret 对象及其内容。", "namespace", true, []rbacv1.PolicyRule{memberRule("", []string{"secrets"}, read)}),
	} {
		item.Scopes = []string{"namespace", "cluster"}
		// A namespaced RoleBinding does not grant this cluster-scoped rule.
		// A cluster binding needs namespace names to populate resource selectors.
		item.Rules = append(item.Rules, memberRule("", []string{"namespaces"}, read))
		item.Description += " 集群级授权同时允许读取命名空间元信息；命名空间级授权仅在选定范围生效。"
		result = append(result, item)
	}
	return result
}

func FindMemberRoleTemplate(name string) (MemberRoleTemplate, bool) {
	for _, item := range MemberRoleTemplates() {
		if item.Name == name {
			return item, true
		}
	}
	return MemberRoleTemplate{}, false
}

func EnsureMemberRoleTemplate(ctx context.Context, client kubernetes.Interface, template MemberRoleTemplate) error {
	current, err := client.RbacV1().ClusterRoles().Get(ctx, template.Name, metav1.GetOptions{})
	if err == nil {
		if current.Labels[memberManagedLabel] != "opshub" || current.Labels[memberVersionLabel] != "v2" || current.AggregationRule != nil || !reflect.DeepEqual(current.Rules, template.Rules) {
			return errors.New("集群中的同名角色与模板不一致，拒绝自动覆盖或绑定，请先检查角色规则")
		}
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return err
	}
	_, err = client.RbacV1().ClusterRoles().Create(ctx, &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: template.Name, Labels: map[string]string{memberManagedLabel: "opshub", memberVersionLabel: "v2"}}, Rules: template.Rules}, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return EnsureMemberRoleTemplate(ctx, client, template)
	}
	if err != nil {
		return fmt.Errorf("创建授权角色模板失败: %w", err)
	}
	return nil
}
