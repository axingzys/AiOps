package lifecycle

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type Risk struct {
	Code             string `json:"code"`
	Severity         string `json:"severity"`
	ResourceIdentity string `json:"resourceIdentity"`
	Message          string `json:"message"`
	RequiresApproval bool   `json:"requiresApproval"`
}

func ScanRisks(bundle RenderedBundle) []Risk {
	risks := []Risk{}
	for _, object := range bundle.Objects() {
		identity := object.Identity()
		if object.CRD || object.Kind == "CustomResourceDefinition" {
			risks = append(risks, Risk{Code: "CRD_CHANGE", Severity: "High", ResourceIdentity: identity, Message: "包含独立 CRD 阶段", RequiresApproval: true})
		}
		if isClusterScopedKind(object.Kind) {
			risks = append(risks, Risk{Code: "CLUSTER_SCOPED_RESOURCE", Severity: "High", ResourceIdentity: identity, Message: "包含集群级资源", RequiresApproval: true})
		}
		if object.Kind == "PersistentVolumeClaim" {
			risks = append(risks, Risk{Code: "PERSISTENT_DATA", Severity: "Medium", ResourceIdentity: identity, Message: "PVC 默认在卸载时保留"})
		}
		if object.Kind == "ClusterRole" || object.Kind == "Role" {
			if hasWildcardRBAC(object.Object) {
				risks = append(risks, Risk{Code: "RBAC_WILDCARD", Severity: "Critical", ResourceIdentity: identity, Message: "RBAC 包含通配权限", RequiresApproval: true})
			}
		}
		podSpec, found := workloadPodSpec(object)
		if found {
			if boolValue(podSpec["hostNetwork"]) || boolValue(podSpec["hostPID"]) || boolValue(podSpec["hostIPC"]) {
				risks = append(risks, Risk{Code: "HOST_NAMESPACE", Severity: "High", ResourceIdentity: identity, Message: "工作负载使用主机命名空间", RequiresApproval: true})
			}
			if hasHostPath(podSpec) {
				risks = append(risks, Risk{Code: "HOST_PATH", Severity: "High", ResourceIdentity: identity, Message: "工作负载挂载 hostPath", RequiresApproval: true})
			}
			if hasPrivilegedContainer(podSpec) {
				risks = append(risks, Risk{Code: "PRIVILEGED_CONTAINER", Severity: "Critical", ResourceIdentity: identity, Message: "容器启用了 privileged", RequiresApproval: true})
			}
		}
	}
	sort.Slice(risks, func(i, j int) bool {
		if risks[i].Code != risks[j].Code {
			return risks[i].Code < risks[j].Code
		}
		return risks[i].ResourceIdentity < risks[j].ResourceIdentity
	})
	return risks
}

func RiskSetHash(risks []Risk) string {
	encoded, _ := json.Marshal(risks)
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

func isClusterScopedKind(kind string) bool {
	switch kind {
	case "Namespace", "Node", "PersistentVolume", "StorageClass", "CustomResourceDefinition",
		"ClusterRole", "ClusterRoleBinding", "MutatingWebhookConfiguration", "ValidatingWebhookConfiguration",
		"APIService", "PriorityClass":
		return true
	default:
		return false
	}
}

func hasWildcardRBAC(object map[string]interface{}) bool {
	rules, found, _ := unstructured.NestedSlice(object, "rules")
	if !found {
		return false
	}
	for _, raw := range rules {
		rule, _ := raw.(map[string]interface{})
		for _, field := range []string{"verbs", "resources", "apiGroups"} {
			values, _, _ := unstructured.NestedStringSlice(rule, field)
			for _, value := range values {
				if value == "*" {
					return true
				}
			}
		}
	}
	return false
}

func workloadPodSpec(object RenderedObject) (map[string]interface{}, bool) {
	var path []string
	switch object.Kind {
	case "Pod":
		path = []string{"spec"}
	case "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "ReplicationController":
		path = []string{"spec", "template", "spec"}
	case "Job":
		path = []string{"spec", "template", "spec"}
	case "CronJob":
		path = []string{"spec", "jobTemplate", "spec", "template", "spec"}
	default:
		return nil, false
	}
	value, found, _ := unstructured.NestedMap(object.Object, path...)
	return value, found
}

func hasHostPath(podSpec map[string]interface{}) bool {
	volumes, _, _ := unstructured.NestedSlice(podSpec, "volumes")
	for _, raw := range volumes {
		volume, _ := raw.(map[string]interface{})
		if _, exists := volume["hostPath"]; exists {
			return true
		}
	}
	return false
}

func hasPrivilegedContainer(podSpec map[string]interface{}) bool {
	for _, field := range []string{"initContainers", "containers", "ephemeralContainers"} {
		containers, _, _ := unstructured.NestedSlice(podSpec, field)
		for _, raw := range containers {
			container, _ := raw.(map[string]interface{})
			security, _, _ := unstructured.NestedMap(container, "securityContext")
			if boolValue(security["privileged"]) {
				return true
			}
		}
	}
	return false
}

func boolValue(value interface{}) bool {
	boolean, _ := value.(bool)
	return boolean
}
