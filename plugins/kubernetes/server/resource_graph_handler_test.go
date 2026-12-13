package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func graphMeta(namespace, name, uid string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Namespace: namespace, Name: name, UID: types.UID(uid), ResourceVersion: "7", Labels: map[string]string{"app": "api"}}
}

func graphOwner(kind, name, uid string) []metav1.OwnerReference {
	controller := true
	return []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: kind, Name: name, UID: types.UID(uid), Controller: &controller}}
}

func graphFixtures() (*appsv1.Deployment, *appsv1.ReplicaSet, *corev1.Pod) {
	deployment := &appsv1.Deployment{ObjectMeta: graphMeta("team-a", "api", "deployment-1"), Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "api"}}}}
	rs := &appsv1.ReplicaSet{ObjectMeta: graphMeta("team-a", "api-v1", "rs-1")}
	rs.OwnerReferences = graphOwner("Deployment", deployment.Name, string(deployment.UID))
	pod := &corev1.Pod{ObjectMeta: graphMeta("team-a", "api-v1-0", "pod-1")}
	pod.OwnerReferences = graphOwner("ReplicaSet", rs.Name, string(rs.UID))
	return deployment, rs, pod
}

func graphHasNode(graph *resourceGraphResponse, kind, name string) bool {
	for _, node := range graph.Nodes {
		if node.Ref.Kind == kind && node.Ref.Name == name {
			return true
		}
	}
	return false
}

func assertGraphEdgesResolve(t *testing.T, graph *resourceGraphResponse) {
	t.Helper()
	nodes := map[string]bool{}
	for _, node := range graph.Nodes {
		nodes[node.ID] = true
		if node.Ref.UID == "" || node.Ref.ResourceVersion == "" || node.Ref.ClusterID != 20 {
			t.Fatalf("graph lost resource identity: %+v", node)
		}
	}
	for _, edge := range graph.Edges {
		if !nodes[edge.Source] || !nodes[edge.Target] {
			t.Fatalf("dangling relation: %+v", edge)
		}
	}
}

func TestResourceGraphDeploymentRequiresExactOwnerUIDAndNamespace(t *testing.T) {
	deployment, rs, pod := graphFixtures()
	oldRS := rs.DeepCopy()
	oldRS.Name, oldRS.UID = "old-replicaset", "old-rs"
	oldRS.OwnerReferences = graphOwner("Deployment", deployment.Name, "old-deployment")
	oldPod := pod.DeepCopy()
	oldPod.Name, oldPod.UID = "old-pod", "old-pod-uid"
	oldPod.OwnerReferences = graphOwner("ReplicaSet", rs.Name, "old-rs")
	otherNamespace := pod.DeepCopy()
	otherNamespace.Namespace, otherNamespace.Name, otherNamespace.UID = "team-b", "foreign-pod", "foreign-pod-uid"
	svc := &corev1.Service{ObjectMeta: graphMeta("team-a", "public-api", "svc-1"), Spec: corev1.ServiceSpec{Selector: map[string]string{"app": "api"}}}
	emptySelector := &corev1.Service{ObjectMeta: graphMeta("team-a", "empty-selector", "svc-2")}
	foreignService := svc.DeepCopy()
	foreignService.Namespace, foreignService.Name, foreignService.UID = "team-b", "foreign-service", "svc-3"
	client := fake.NewSimpleClientset(deployment, rs, pod, oldRS, oldPod, otherNamespace, svc, emptySelector, foreignService)
	graph, err := buildResourceGraph(context.Background(), client, 20, resourceGraphTarget{"team-a", "Deployment", "api", "deployment-1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(graph.Nodes) != 4 || len(graph.Edges) != 3 || graph.Partial {
		t.Fatalf("unexpected graph: %+v", graph)
	}
	for _, absent := range []string{"old-replicaset", "old-pod", "foreign-pod", "empty-selector", "foreign-service"} {
		for _, node := range graph.Nodes {
			if node.Ref.Name == absent {
				t.Fatalf("unrelated object linked: %s", absent)
			}
		}
	}
	assertGraphEdgesResolve(t, graph)
}

func TestResourceGraphDoesNotExposeDeniedReferenceNamesOrValues(t *testing.T) {
	_, _, pod := graphFixtures()
	pod.OwnerReferences = nil
	pod.Spec.NodeName = "node-private-name"
	pod.Spec.Containers = []corev1.Container{{Name: "app", EnvFrom: []corev1.EnvFromSource{
		{SecretRef: &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "secret-private-name"}}},
		{ConfigMapRef: &corev1.ConfigMapEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "config"}}},
	}}}
	pod.Spec.Volumes = []corev1.Volume{{Name: "data", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "data"}}}}
	config := &corev1.ConfigMap{ObjectMeta: graphMeta("team-a", "config", "cfg-1"), Data: map[string]string{"password": "never-in-graph"}}
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: graphMeta("team-a", "data", "pvc-1")}
	client := fake.NewSimpleClientset(pod, config, pvc)
	for _, resource := range []string{"secrets", "nodes"} {
		resource := resource
		client.PrependReactor("get", resource, func(action ktesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: resource}, action.(ktesting.GetAction).GetName(), errors.New("permission denied"))
		})
	}
	graph, err := buildResourceGraph(context.Background(), client, 20, resourceGraphTarget{"team-a", "Pod", pod.Name, string(pod.UID)})
	if err != nil {
		t.Fatal(err)
	}
	if !graph.Partial || len(graph.Nodes) != 3 || len(graph.Edges) != 2 {
		t.Fatalf("unexpected denied graph: %+v", graph)
	}
	encoded, _ := json.Marshal(graph)
	for _, forbidden := range []string{"node-private-name", "secret-private-name", "never-in-graph", "password"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("denied reference or data leaked: %s", forbidden)
		}
	}
	assertGraphEdgesResolve(t, graph)
}

func TestResourceGraphConfigReferencesAreDeduplicatedAndMetadataOnly(t *testing.T) {
	_, _, pod := graphFixtures()
	pod.OwnerReferences = nil
	pod.Spec.ImagePullSecrets = []corev1.LocalObjectReference{{Name: "auth"}, {Name: "auth"}}
	pod.Spec.Volumes = []corev1.Volume{{Name: "projected", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{
		{Secret: &corev1.SecretProjection{LocalObjectReference: corev1.LocalObjectReference{Name: "auth"}}},
		{ConfigMap: &corev1.ConfigMapProjection{LocalObjectReference: corev1.LocalObjectReference{Name: "settings"}}},
	}}}}}
	pod.Spec.InitContainers = []corev1.Container{{Name: "init", Env: []corev1.EnvVar{{Name: "CFG", ValueFrom: &corev1.EnvVarSource{ConfigMapKeyRef: &corev1.ConfigMapKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "settings"}, Key: "config"}}}}}}
	pod.Spec.EphemeralContainers = []corev1.EphemeralContainer{{EphemeralContainerCommon: corev1.EphemeralContainerCommon{Name: "debug", EnvFrom: []corev1.EnvFromSource{{SecretRef: &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "auth"}}}}}}}
	secret := &corev1.Secret{ObjectMeta: graphMeta("team-a", "auth", "secret-1"), Data: map[string][]byte{"config": []byte("raw-secret-credential")}}
	config := &corev1.ConfigMap{ObjectMeta: graphMeta("team-a", "settings", "config-1"), Data: map[string]string{"config": "raw-sensitive-setting"}}
	client := fake.NewSimpleClientset(pod, secret, config)
	graph, err := buildResourceGraph(context.Background(), client, 20, resourceGraphTarget{"team-a", "Pod", pod.Name, string(pod.UID)})
	if err != nil || len(graph.Nodes) != 3 || len(graph.Edges) != 2 || graph.Partial {
		t.Fatalf("unexpected reference graph=%+v err=%v", graph, err)
	}
	gets := map[string]int{}
	for _, action := range client.Actions() {
		if action.GetVerb() == "get" {
			gets[action.GetResource().Resource]++
		}
	}
	if gets["secrets"] != 1 || gets["configmaps"] != 1 {
		t.Fatalf("reference reads not deduplicated: %+v", gets)
	}
	encoded, _ := json.Marshal(graph)
	if strings.Contains(string(encoded), "raw-") || strings.Contains(string(encoded), "cmF3LXNlY3Jld") {
		t.Fatal("configuration content appeared in resource graph")
	}
	assertGraphEdgesResolve(t, graph)
}

func TestResourceGraphPodDoesNotLinkRecreatedOwner(t *testing.T) {
	deployment, rs, pod := graphFixtures()
	rs.UID = "recreated-rs"
	graph, err := buildResourceGraph(context.Background(), fake.NewSimpleClientset(deployment, rs, pod), 20, resourceGraphTarget{"team-a", "Pod", pod.Name, string(pod.UID)})
	if err != nil || !graph.Partial || len(graph.Nodes) != 1 || len(graph.Edges) != 0 {
		t.Fatalf("stale owner linked: graph=%+v err=%v", graph, err)
	}
}

func TestResourceGraphSupportsStatefulSetAndDaemonSet(t *testing.T) {
	for _, kind := range []string{"StatefulSet", "DaemonSet"} {
		t.Run(kind, func(t *testing.T) {
			meta := graphMeta("team-a", "api", "workload-1")
			selector := &metav1.LabelSelector{MatchLabels: map[string]string{"app": "api"}}
			var root runtime.Object
			if kind == "StatefulSet" {
				root = &appsv1.StatefulSet{ObjectMeta: meta, Spec: appsv1.StatefulSetSpec{Selector: selector}}
			} else {
				root = &appsv1.DaemonSet{ObjectMeta: meta, Spec: appsv1.DaemonSetSpec{Selector: selector}}
			}
			pod := &corev1.Pod{ObjectMeta: graphMeta("team-a", "api-0", "pod-1")}
			pod.OwnerReferences = graphOwner(kind, "api", "workload-1")
			graph, err := buildResourceGraph(context.Background(), fake.NewSimpleClientset(root, pod), 20, resourceGraphTarget{"team-a", kind, "api", "workload-1"})
			if err != nil || len(graph.Nodes) != 2 || len(graph.Edges) != 1 || !graphHasNode(graph, "Pod", pod.Name) {
				t.Fatalf("unsupported workload graph=%+v err=%v", graph, err)
			}
		})
	}
}

func TestResourceGraphReadDeniedOrPaginationIsPartial(t *testing.T) {
	for _, denied := range []bool{false, true} {
		t.Run(fmt.Sprintf("denied=%v", denied), func(t *testing.T) {
			deployment, rs, pod := graphFixtures()
			client := fake.NewSimpleClientset(deployment, rs, pod)
			client.PrependReactor("list", "replicasets", func(action ktesting.Action) (bool, runtime.Object, error) {
				if denied {
					return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "replicasets"}, "", errors.New("denied"))
				}
				return true, &appsv1.ReplicaSetList{ListMeta: metav1.ListMeta{Continue: "remaining"}, Items: []appsv1.ReplicaSet{*rs}}, nil
			})
			graph, err := buildResourceGraph(context.Background(), client, 20, resourceGraphTarget{"team-a", "Deployment", "api", "deployment-1"})
			if err != nil || !graph.Partial || (!denied && !graph.Truncated) {
				t.Fatalf("incomplete read looked complete: graph=%+v err=%v", graph, err)
			}
			if denied && len(graph.Nodes) != 1 {
				t.Fatal("ownership was inferred through denied parent objects")
			}
		})
	}
}

func TestResourceGraphEnforcesNodeLimit(t *testing.T) {
	deployment, rs, pod := graphFixtures()
	objects := []runtime.Object{deployment, rs}
	for i := 0; i < 520; i++ {
		child := pod.DeepCopy()
		child.Name, child.UID = fmt.Sprintf("pod-%d", i), types.UID(fmt.Sprintf("uid-%d", i))
		objects = append(objects, child)
	}
	graph, err := buildResourceGraph(context.Background(), fake.NewSimpleClientset(objects...), 20, resourceGraphTarget{"team-a", "Deployment", "api", "deployment-1"})
	if err != nil || len(graph.Nodes) > resourceGraphNodeLimit || !graph.Truncated || !graph.Partial {
		t.Fatalf("graph limit not enforced: nodes=%d truncated=%v err=%v", len(graph.Nodes), graph.Truncated, err)
	}
	assertGraphEdgesResolve(t, graph)
}

func TestResourceGraphHTTPRequiresUIDAndRejectsRecreatedRoot(t *testing.T) {
	for _, tc := range []struct {
		uid    string
		status int
		calls  int
	}{{"", 400, 0}, {"old-uid", 409, 1}, {"pod-1", 200, 1}} {
		t.Run(fmt.Sprintf("uid=%s", tc.uid), func(t *testing.T) {
			_, _, pod := graphFixtures()
			pod.OwnerReferences = nil
			calls := 0
			h := &ResourceGraphHandler{clientForUser: func(ctx context.Context, clusterID, userID uint) (kubernetes.Interface, error) {
				calls++
				if clusterID != 20 || userID != 77 {
					t.Fatalf("wrong actor/cluster: %d %d", clusterID, userID)
				}
				return fake.NewSimpleClientset(pod), nil
			}}
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Set("user_id", uint(77))
			c.Params = gin.Params{{Key: "id", Value: "20"}}
			c.Request = httptest.NewRequest(http.MethodGet, "/?namespace=team-a&kind=Pod&name="+pod.Name+"&uid="+tc.uid, nil)
			h.GetResourceGraph(c)
			if w.Code != tc.status || calls != tc.calls {
				t.Fatalf("status=%d calls=%d body=%s", w.Code, calls, w.Body.String())
			}
		})
	}
}

func TestResourceGraphServiceAndIngressRootsTraceFullChain(t *testing.T) {
	deployment, rs, pod := graphFixtures()
	svc := &corev1.Service{
		ObjectMeta: graphMeta("team-a", "public-api", "svc-1"),
		Spec:       corev1.ServiceSpec{Selector: map[string]string{"app": "api"}},
	}
	tlsSecret := &corev1.Secret{
		ObjectMeta: graphMeta("team-a", "api-tls", "sec-tls"),
		Data:       map[string][]byte{"tls.key": []byte("PRIVATE_KEY_NEVER_LEAK")},
	}
	pathType := networkingv1.PathTypePrefix
	ing := &networkingv1.Ingress{
		ObjectMeta: graphMeta("team-a", "api-gateway", "ing-1"),
		Spec: networkingv1.IngressSpec{
			TLS: []networkingv1.IngressTLS{{SecretName: "api-tls"}},
			Rules: []networkingv1.IngressRule{{
				Host: "api.example.com",
				IngressRuleValue: networkingv1.IngressRuleValue{
					HTTP: &networkingv1.HTTPIngressRuleValue{
						Paths: []networkingv1.HTTPIngressPath{{
							Path:     "/",
							PathType: &pathType,
							Backend: networkingv1.IngressBackend{
								Service: &networkingv1.IngressServiceBackend{
									Name: "public-api",
									Port: networkingv1.ServiceBackendPort{Number: 80},
								},
							},
						}},
					},
				},
			}},
		},
	}
	client := fake.NewSimpleClientset(deployment, rs, pod, svc, tlsSecret, ing)

	svcGraph, err := buildResourceGraph(context.Background(), client, 20, resourceGraphTarget{"team-a", "Service", "public-api", "svc-1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range [][2]string{{"Ingress", "api-gateway"}, {"Service", "public-api"}, {"Pod", "api-v1-0"}, {"ReplicaSet", "api-v1"}, {"Deployment", "api"}} {
		if !graphHasNode(svcGraph, expected[0], expected[1]) {
			t.Fatalf("service graph missing %v: %+v", expected, svcGraph.Nodes)
		}
	}
	assertGraphEdgesResolve(t, svcGraph)

	ingGraph, err := buildResourceGraph(context.Background(), client, 20, resourceGraphTarget{"team-a", "Ingress", "api-gateway", "ing-1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range [][2]string{{"Ingress", "api-gateway"}, {"Secret", "api-tls"}, {"Service", "public-api"}, {"Pod", "api-v1-0"}, {"Deployment", "api"}} {
		if !graphHasNode(ingGraph, expected[0], expected[1]) {
			t.Fatalf("ingress graph missing %v: %+v", expected, ingGraph.Nodes)
		}
	}
	encoded, _ := json.Marshal(ingGraph)
	if strings.Contains(string(encoded), "PRIVATE_KEY_NEVER_LEAK") {
		t.Fatalf("TLS secret leaked in graph: %s", encoded)
	}
	assertGraphEdgesResolve(t, ingGraph)
}
