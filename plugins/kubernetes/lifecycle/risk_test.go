package lifecycle

import "testing"

func TestScanRisksFindsPrivilegedHostAndWildcardRBAC(t *testing.T) {
	deployment := object("apps/v1", "Deployment", "logging", "alloy", false, false)
	deployment.Object["spec"] = map[string]interface{}{"template": map[string]interface{}{"spec": map[string]interface{}{
		"hostNetwork": true,
		"volumes":     []interface{}{map[string]interface{}{"name": "host", "hostPath": map[string]interface{}{"path": "/var/log"}}},
		"containers":  []interface{}{map[string]interface{}{"name": "alloy", "securityContext": map[string]interface{}{"privileged": true}}},
	}}}
	role := object("rbac.authorization.k8s.io/v1", "ClusterRole", "", "all", false, false)
	role.Object["rules"] = []interface{}{map[string]interface{}{"apiGroups": []interface{}{"*"}, "resources": []interface{}{"*"}, "verbs": []interface{}{"*"}}}
	risks := ScanRisks(RenderedBundle{Regular: []RenderedObject{deployment, role}})
	want := map[string]bool{"HOST_NAMESPACE": false, "HOST_PATH": false, "PRIVILEGED_CONTAINER": false, "CLUSTER_SCOPED_RESOURCE": false, "RBAC_WILDCARD": false}
	for _, risk := range risks {
		if _, ok := want[risk.Code]; ok {
			want[risk.Code] = true
		}
	}
	for code, found := range want {
		if !found {
			t.Fatalf("missing risk %s in %#v", code, risks)
		}
	}
}
