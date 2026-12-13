package lifecycle

import "testing"

func TestHelmMutationResponseAcceptsKubernetesNullOnlyForApprovedEmptyList(t *testing.T) {
	approvedEmpty, err := canonicalHelmMutationObject([]byte(`{
		"apiVersion":"rbac.authorization.k8s.io/v1",
		"kind":"ClusterRole",
		"metadata":{"name":"empty-reader"},
		"rules":[]
	}`), false)
	if err != nil {
		t.Fatal(err)
	}
	target := &helmMutationTransportTarget{approvedObject: approvedEmpty}
	serverNormalizedEmpty := []byte(`{
		"apiVersion":"rbac.authorization.k8s.io/v1",
		"kind":"ClusterRole",
		"metadata":{"name":"empty-reader","uid":"fixture-uid","resourceVersion":"1"},
		"rules":null
	}`)
	if err := validateHelmMutationResponseObject(serverNormalizedEmpty, target); err != nil {
		t.Fatalf("Kubernetes null response rejected approved empty list: %v", err)
	}

	escalated := []byte(`{
		"apiVersion":"rbac.authorization.k8s.io/v1",
		"kind":"ClusterRole",
		"metadata":{"name":"empty-reader","uid":"fixture-uid","resourceVersion":"2"},
		"rules":[{"apiGroups":["*"],"resources":["*"],"verbs":["*"]}]
	}`)
	if err := validateHelmMutationResponseObject(escalated, target); err == nil {
		t.Fatal("non-empty live RBAC rules satisfied an approved empty list")
	}

	approvedNonEmpty, err := canonicalHelmMutationObject([]byte(`{
		"apiVersion":"rbac.authorization.k8s.io/v1",
		"kind":"ClusterRole",
		"metadata":{"name":"pod-reader"},
		"rules":[{"apiGroups":[""],"resources":["pods"],"verbs":["get"]}]
	}`), false)
	if err != nil {
		t.Fatal(err)
	}
	target.approvedObject = approvedNonEmpty
	if err := validateHelmMutationResponseObject(serverNormalizedEmpty, target); err == nil {
		t.Fatal("Kubernetes null response satisfied approved non-empty RBAC rules")
	}
}
