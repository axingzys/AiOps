package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"

	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	nginxmodel "github.com/ydcloud-dy/opshub/plugins/nginx/model"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestTrafficGatewayControllerDetectionShouldControllers(t *testing.T) {
	one := int32(1)
	deployments := []appsv1.Deployment{
		controllerDeployment("edge", "haproxy-ingress", map[string]string{"app.kubernetes.io/name": "haproxy-ingress"}, "haproxytech/kubernetes-ingress:1.12", map[string]string{"app": "haproxy"}, &one),
		controllerDeployment("edge", "kong-gateway", map[string]string{"app.kubernetes.io/name": "kong"}, "kong/kubernetes-ingress-controller:3.2", map[string]string{"app": "kong"}, &one),
		controllerDeployment("edge", "contour", map[string]string{"app.kubernetes.io/name": "contour"}, "projectcontour/contour:v1.30", map[string]string{"app": "contour"}, &one),
	}
	services := []corev1.Service{
		controllerService("edge", "haproxy-ingress", map[string]string{"app": "haproxy"}, corev1.ServiceTypeLoadBalancer, "10.0.0.10"),
		controllerService("edge", "kong-proxy", map[string]string{"app": "kong"}, corev1.ServiceTypeLoadBalancer, "35.1.2.3"),
		controllerService("edge", "contour-envoy", map[string]string{"app": "contour"}, corev1.ServiceTypeClusterIP, ""),
	}
	classes := []networkingv1.IngressClass{
		ingressClass("haproxy", "haproxy.org/ingress-controller", false),
		ingressClass("kong", "ingress-controllers.konghq.com/kong", false),
		ingressClass("contour", "projectcontour.io/ingress-controller", false),
	}

	controllers := identifyTrafficControllers(classes, nil, deployments, nil, nil, services, nil, trafficGatewayObservability{}, nil)
	for _, typ := range []string{"haproxy", "kong", "contour"} {
		ctrl := findController(controllers, typ)
		if ctrl == nil {
			t.Fatalf("expected controller %s", typ)
		}
		if ctrl.ControllerType != typ || ctrl.ControllerName == "" || ctrl.Namespace != "edge" {
			t.Fatalf("unexpected controller identity for %s: %#v", typ, ctrl)
		}
		if ctrl.WorkloadRef == nil || len(ctrl.ServiceRefs) == 0 {
			t.Fatalf("expected workloadRef and serviceRefs for %s: %#v", typ, ctrl)
		}
		if ctrl.Confidence != "High" {
			t.Fatalf("expected high confidence for %s, got %s evidence=%v", typ, ctrl.Confidence, ctrl.Evidence)
		}
		if ctrl.Inference {
			t.Fatalf("workload based %s should not be inference", typ)
		}
		if len(ctrl.Evidence) == 0 {
			t.Fatalf("expected evidence for %s", typ)
		}
	}
}

func TestTrafficGatewayConfidenceScoring(t *testing.T) {
	cases := []struct {
		name      string
		evidence  []string
		inference bool
		want      string
	}{
		{"strong-plus-medium", []string{"container image traefik:v3", "IngressClass web spec.controller=traefik.io/ingress-controller", "Deployment edge/traefik label app=traefik"}, false, "High"},
		{"single-controller", []string{"IngressClass web spec.controller=haproxy.org/ingress-controller"}, true, "Medium"},
		{"single-name", []string{"Deployment name edge/kong matched kong"}, true, "Low"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := confidenceFromEvidence(tc.evidence, tc.inference); got != tc.want {
				t.Fatalf("confidenceFromEvidence()=%s want %s", got, tc.want)
			}
		})
	}
}

func TestTrafficGatewayIngressClassDiagnostics(t *testing.T) {
	controllers := []trafficGatewayController{{Type: "ingress-nginx", Name: "nginx", Confidence: "High", Evidence: []string{"container image registry.k8s.io/ingress-nginx/controller:v1"}}}
	defaultClassMap := map[string]networkingv1.IngressClass{"nginx": ingressClass("nginx", "k8s.io/ingress-nginx", true)}

	item, diagnostics := buildTrafficIngressItem("scan", ingressWithBackend("default", "implicit", "", "api.example.com", "api", 80), defaultClassMap, "nginx", serviceMapWithReady("default", "api", 80), map[string]int{"default/api": 1}, nil, true, controllers)
	if item.IngressClassStatus != "ImplicitDefault" {
		t.Fatalf("expected implicit default class, got %s", item.IngressClassStatus)
	}
	assertNoRule(t, diagnostics, "ingress-class-missing")

	_, diagnostics = buildTrafficIngressItem("scan", ingressWithBackend("default", "missing", "", "api.example.com", "api", 80), nil, "", serviceMapWithReady("default", "api", 80), map[string]int{"default/api": 1}, nil, true, nil)
	assertRule(t, diagnostics, "ingress-class-missing")

	_, diagnostics = buildTrafficIngressItem("scan", ingressWithBackend("default", "notfound", "ghost", "api.example.com", "api", 80), nil, "", serviceMapWithReady("default", "api", 80), map[string]int{"default/api": 1}, nil, true, nil)
	assertRule(t, diagnostics, "ingress-class-not-found")

	classMap := map[string]networkingv1.IngressClass{"nginx": ingressClass("nginx", "k8s.io/ingress-nginx", false)}
	_, diagnostics = buildTrafficIngressItem("scan", ingressWithBackend("default", "nocontroller", "nginx", "api.example.com", "api", 80), classMap, "", serviceMapWithReady("default", "api", 80), map[string]int{"default/api": 1}, nil, true, nil)
	assertRule(t, diagnostics, "ingress-class-no-controller")
}

func TestTrafficGatewayBackendDiagnostics(t *testing.T) {
	classMap := map[string]networkingv1.IngressClass{"nginx": ingressClass("nginx", "k8s.io/ingress-nginx", false)}
	controllers := []trafficGatewayController{{Type: "ingress-nginx", Name: "nginx", Evidence: []string{"container image registry.k8s.io/ingress-nginx/controller:v1"}}}

	_, diagnostics := buildTrafficIngressItem("scan", ingressWithBackend("default", "svc-missing", "nginx", "api.example.com", "api", 80), classMap, "", nil, nil, nil, true, controllers)
	assertRule(t, diagnostics, "ingress-backend-service-missing")

	services := map[string]corev1.Service{"default/api": serviceWithPorts("default", "api", 8080)}
	_, diagnostics = buildTrafficIngressItem("scan", ingressWithBackend("default", "port-missing", "nginx", "api.example.com", "api", 80), classMap, "", services, map[string]int{"default/api": 1}, nil, true, controllers)
	assertRule(t, diagnostics, "ingress-backend-service-port-missing")

	_, diagnostics = buildTrafficIngressItem("scan", ingressWithBackend("default", "endpoint-empty", "nginx", "api.example.com", "api", 80), classMap, "", serviceMapWithReady("default", "api", 80), map[string]int{"default/api": 0}, nil, true, controllers)
	assertRule(t, diagnostics, "ingress-backend-endpoints-empty")

	_, diagnostics = buildTrafficIngressItem("scan", networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{Name: "empty", Namespace: "default"}}, classMap, "", nil, nil, nil, true, controllers)
	assertRule(t, diagnostics, "ingress-no-backend")
}

func TestTrafficGatewayTLSDiagnostics(t *testing.T) {
	ing := ingressWithTLS("default", "api", "api.example.com", "api-tls")
	_, diagnostics := inspectIngressTLS("scan", ing, ing.Spec.TLS[0], nil, false, "traefik", "Public")
	assertRule(t, diagnostics, "ingress-tls-check-permission-denied")

	_, diagnostics = inspectIngressTLS("scan", ing, ing.Spec.TLS[0], nil, true, "traefik", "Public")
	assertRule(t, diagnostics, "ingress-tls-secret-missing")

	expired := tlsSecret("default", "api-tls", certPEM(t, []string{"api.example.com"}, nil, time.Now().Add(-48*time.Hour), time.Now().Add(-24*time.Hour)))
	_, diagnostics = inspectIngressTLS("scan", ing, ing.Spec.TLS[0], map[string]corev1.Secret{"default/api-tls": expired}, true, "traefik", "Public")
	assertRuleSeverity(t, diagnostics, "ingress-tls-cert-expired", "Critical")

	expiring := tlsSecret("default", "api-tls", certPEM(t, []string{"api.example.com"}, nil, time.Now().Add(-time.Hour), time.Now().Add(5*24*time.Hour)))
	_, diagnostics = inspectIngressTLS("scan", ing, ing.Spec.TLS[0], map[string]corev1.Secret{"default/api-tls": expiring}, true, "traefik", "Public")
	assertRuleSeverity(t, diagnostics, "ingress-tls-cert-expiring-soon", "High")

	mismatch := tlsSecret("default", "api-tls", certPEM(t, []string{"www.example.com"}, nil, time.Now().Add(-time.Hour), time.Now().Add(60*24*time.Hour)))
	_, diagnostics = inspectIngressTLS("scan", ing, ing.Spec.TLS[0], map[string]corev1.Secret{"default/api-tls": mismatch}, true, "traefik", "Public")
	assertRuleSeverity(t, diagnostics, "ingress-tls-cert-san-mismatch", "High")

	wildcard := tlsSecret("default", "api-tls", certPEM(t, []string{"*.example.com"}, nil, time.Now().Add(-time.Hour), time.Now().Add(60*24*time.Hour)))
	info, diagnostics := inspectIngressTLS("scan", ing, ing.Spec.TLS[0], map[string]corev1.Secret{"default/api-tls": wildcard}, true, "traefik", "Public")
	assertNoRule(t, diagnostics, "ingress-tls-cert-san-mismatch")
	if info.SANMatched != "Matched" || len(info.MatchedHosts) != 1 {
		t.Fatalf("expected wildcard SAN match, got %#v", info)
	}
}

func TestTrafficGatewayExposureClassification(t *testing.T) {
	cases := []struct {
		name  string
		input trafficGatewayExposureInput
		want  string
	}{
		{"public-ip", trafficGatewayExposureInput{Addresses: []string{"8.8.8.8"}, AddressSource: "test"}, "Public"},
		{"private-ip", trafficGatewayExposureInput{Addresses: []string{"10.0.0.1"}, AddressSource: "test"}, "Private"},
		{"cluster-only", trafficGatewayExposureInput{ServiceType: corev1.ServiceTypeClusterIP, HasClusterIP: true}, "ClusterOnly"},
		{"mixed", trafficGatewayExposureInput{Addresses: []string{"8.8.8.8", "10.0.0.1"}, AddressSource: "test"}, "Mixed"},
		{"unknown-hostname", trafficGatewayExposureInput{Addresses: []string{"lb.example.com"}, AddressSource: "test"}, "Unknown"},
		{"nodeport-unknown", trafficGatewayExposureInput{ServiceType: corev1.ServiceTypeNodePort, NodePorts: []int32{30080}}, "Unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyTrafficExposureFromSignals(tc.input); got.Level != tc.want {
				t.Fatalf("exposure=%s want %s evidence=%v", got.Level, tc.want, got.Evidence)
			}
		})
	}
}

func TestTrafficGatewayRouteConflicts(t *testing.T) {
	ingresses := []trafficGatewayIngress{
		routeIngress("default", "api-a", "api.example.com", "/api", "Exact", "traefik", "traefik", "traefik"),
		routeIngress("default", "api-b", "api.example.com", "/api", "Exact", "traefik", "traefik", "traefik"),
		routeIngress("default", "api-c", "*.example.com", "/api", "Exact", "traefik", "traefik", "traefik"),
		routeIngress("default", "api-d", "api.example.com", "/api/v1", "Prefix", "traefik", "traefik", "traefik"),
		routeIngress("default", "api-e", "api.example.com", "/api", "Exact", "kong", "kong", "kong"),
	}
	diagnostics := detectIngressRouteConflicts("scan", ingresses)
	assertRule(t, diagnostics, "route-exact-conflict")
	assertRule(t, diagnostics, "route-wildcard-host-overlap")
	assertRule(t, diagnostics, "route-prefix-overlap")
	assertRule(t, diagnostics, "route-cross-controller-overlap")
	if ingresses[0].DuplicateRouteStatus != "Conflict" {
		t.Fatalf("expected conflict status, got %s", ingresses[0].DuplicateRouteStatus)
	}
}

func TestTrafficGatewayTopologyIngressChain(t *testing.T) {
	state := &trafficGatewayState{
		ScanID:       "scan",
		SnapshotTime: "2026-05-16T10:00:00Z",
		Ingresses: []trafficGatewayIngress{{
			Namespace: "default",
			Name:      "api",
			Hosts:     []string{"api.example.com"},
			Paths: []trafficGatewayIngressPath{{
				Host:          "api.example.com",
				Path:          "/",
				PathType:      "Prefix",
				Service:       "api",
				Port:          trafficGatewayPort{Type: "Number", Value: int32(80)},
				BackendType:   "Service",
				BackendHealth: "Ready",
				EndpointReady: 2,
			}},
			IngressClass:         "traefik",
			IngressClassStatus:   "Explicit",
			EffectiveController:  trafficGatewayControllerBrief{Type: "traefik", Name: "traefik", Confidence: "High"},
			Exposure:             trafficGatewayExposure{Level: "Public", Confidence: "High", Evidence: []string{"public"}},
			Health:               "Ready",
			RiskLevel:            "Low",
			TLSStatus:            "Ready",
			DuplicateRouteStatus: "None",
		}},
		Controllers: []trafficGatewayController{{
			Type:       "traefik",
			Name:       "traefik",
			Namespace:  "edge",
			Health:     "Ready",
			RiskLevel:  "Low",
			Confidence: "High",
			ServiceRefs: []trafficGatewayServiceRef{{
				Namespace: "edge",
				Name:      "traefik",
				Type:      "LoadBalancer",
				Addresses: []string{"8.8.8.8"},
				Exposure:  trafficGatewayExposure{Level: "Public", Confidence: "High", Evidence: []string{"public"}},
			}},
		}},
		LogLinksSummary: trafficGatewayLogLinksSummary{Status: "NotConfigured"},
	}
	topology := buildTrafficGatewayTopology(state, trafficGatewayResourceRef{Kind: "Ingress", Namespace: "default", Name: "api"}, "")
	assertTopologyNode(t, topology, "Ingress", "default", "api")
	assertTopologyNode(t, topology, "Service", "default", "api")
	assertTopologyNode(t, topology, "EndpointSlice", "default", "api")
	assertTopologyEdge(t, topology, "forwardsTo")
}

func TestTrafficGatewayGatewayRouteConflicts(t *testing.T) {
	gateways := []trafficGatewayAPIResource{
		{Kind: "Gateway", Namespace: "edge", Name: "gw-a", Listeners: []map[string]interface{}{{"name": "https", "hostname": "api.example.com", "port": 443, "protocol": "HTTPS"}}},
		{Kind: "Gateway", Namespace: "edge", Name: "gw-b", Listeners: []map[string]interface{}{{"name": "https", "hostname": "*.example.com", "port": 443, "protocol": "HTTPS"}}},
		{Kind: "HTTPRoute", Namespace: "default", Name: "route-a", Hosts: []string{"api.example.com"}, ParentRefs: []map[string]interface{}{{"kind": "Gateway", "namespace": "edge", "name": "gw-a"}}},
		{Kind: "HTTPRoute", Namespace: "prod", Name: "route-b", Hosts: []string{"api.example.com"}, ParentRefs: []map[string]interface{}{{"kind": "Gateway", "namespace": "edge", "name": "gw-a"}}},
	}
	ingresses := []trafficGatewayIngress{routeIngress("default", "api", "api.example.com", "/", "Prefix", "traefik", "traefik", "traefik")}
	diagnostics := detectGatewayRouteConflicts("scan", ingresses, gateways)
	assertRule(t, diagnostics, "gateway-listener-hostname-overlap")
	assertRule(t, diagnostics, "httproute-parent-overlap")
	assertRule(t, diagnostics, "ingress-gateway-host-overlap")
	for _, diag := range diagnostics {
		if diag.ConflictGroup == nil {
			t.Fatalf("expected conflictGroup for %s", diag.RuleID)
		}
	}
}

func TestTrafficGatewayLogLinkMatching(t *testing.T) {
	sources := []nginxmodel.NginxSource{
		{ID: 1, Name: "nginx-default-api", Type: nginxmodel.SourceTypeK8sIngress, Namespace: "default", IngressName: "api", LogFormat: "json"},
	}
	resp := matchTrafficGatewayLogSources(sources, trafficGatewayAffectedResource{Kind: "Ingress", Namespace: "default", Name: "api"}, "api.example.com", "ingress-nginx", "ingress-nginx", "default")
	if resp.Status != "Matched" || resp.Confidence != "High" || len(resp.MatchedSources) != 1 {
		t.Fatalf("expected high confidence match, got %#v", resp)
	}
	if !strings.Contains(resp.MatchedSources[0].JumpURL, "sourceId=1") {
		t.Fatalf("expected source jump url, got %#v", resp.MatchedSources[0])
	}
	multi := matchTrafficGatewayLogSources(append(sources, nginxmodel.NginxSource{ID: 2, Name: "nginx-default-api-2", Type: nginxmodel.SourceTypeK8sIngress, Namespace: "default", IngressName: "api"}), trafficGatewayAffectedResource{Kind: "Ingress", Namespace: "default", Name: "api"}, "", "ingress-nginx", "ingress-nginx", "default")
	if multi.Status != "MultipleCandidates" {
		t.Fatalf("expected multiple candidates, got %#v", multi)
	}
	none := matchTrafficGatewayLogSources(nil, trafficGatewayAffectedResource{Kind: "Ingress", Namespace: "default", Name: "api"}, "", "ingress-nginx", "ingress-nginx", "default")
	if none.Status != "NotConfigured" {
		t.Fatalf("expected not configured, got %#v", none)
	}
}

func TestTrafficGatewayBestEffortControllerDetection(t *testing.T) {
	one := int32(1)
	deployments := []appsv1.Deployment{
		controllerDeployment("kube-system", "cilium-ingress", map[string]string{"app.kubernetes.io/name": "cilium"}, "quay.io/cilium/cilium:v1.16", map[string]string{"app": "cilium"}, &one),
		controllerDeployment("istio-system", "istio-ingressgateway", map[string]string{"istio": "ingressgateway"}, "docker.io/istio/proxyv2:1.22", map[string]string{"istio": "ingressgateway"}, &one),
		controllerDeployment("envoy-gateway-system", "envoy-gateway", map[string]string{"app.kubernetes.io/name": "envoy-gateway"}, "docker.io/envoyproxy/gateway:v1.2", map[string]string{"app": "envoy-gateway"}, &one),
		controllerDeployment("nginx-gateway", "nginx-gateway-fabric", map[string]string{"app.kubernetes.io/name": "nginx-gateway-fabric"}, "ghcr.io/nginx/nginx-gateway-fabric:1.2", map[string]string{"app": "nginx-gateway"}, &one),
		controllerDeployment("apisix", "apisix-ingress-controller", map[string]string{"app.kubernetes.io/name": "apisix"}, "apache/apisix-ingress-controller:1.8", map[string]string{"app": "apisix"}, &one),
	}
	customResources := map[string]trafficGatewayDiscoveredResource{
		"elbv2.k8s.aws/ingressclassparams": {Group: "elbv2.k8s.aws", Version: "v1beta1", Resource: "ingressclassparams", Kind: "IngressClassParams", Namespaced: false},
	}

	controllers := identifyTrafficControllers(nil, nil, deployments, nil, nil, nil, nil, trafficGatewayObservability{}, customResources)
	for _, typ := range []string{"cilium", "istio", "envoy-gateway", "nginx-gateway-fabric", "apisix", "cloud-lb"} {
		ctrl := findController(controllers, typ)
		if ctrl == nil {
			t.Fatalf("expected best-effort controller %s, got %#v", typ, controllers)
		}
		if ctrl.RecognitionMode != "BestEffort" {
			t.Fatalf("expected %s recognitionMode BestEffort, got %s", typ, ctrl.RecognitionMode)
		}
		if ctrl.Confidence == "" || len(ctrl.Evidence) == 0 {
			t.Fatalf("expected confidence and evidence for %s: %#v", typ, ctrl)
		}
	}
}

func TestTrafficGatewayCloudLBAnnotationExposure(t *testing.T) {
	gkeClass := "networking.gke.io/internal-load-balancer"
	cases := []struct {
		name  string
		input trafficGatewayExposureInput
		want  string
	}{
		{"aws-internal", trafficGatewayExposureInput{Annotations: map[string]string{"service.beta.kubernetes.io/aws-load-balancer-scheme": "internal"}}, "Private"},
		{"aws-internet-facing", trafficGatewayExposureInput{Annotations: map[string]string{"service.beta.kubernetes.io/aws-load-balancer-scheme": "internet-facing"}}, "Public"},
		{"azure-internal", trafficGatewayExposureInput{Annotations: map[string]string{"service.beta.kubernetes.io/azure-load-balancer-internal": "true"}}, "Private"},
		{"gke-internal-loadbalancerclass", trafficGatewayExposureInput{LoadBalancerClass: &gkeClass}, "Private"},
		{"unknown-cloud-hostname", trafficGatewayExposureInput{Addresses: []string{"abc.elb.amazonaws.com"}, AddressSource: "Service.status.loadBalancer"}, "Unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyTrafficExposureFromSignals(tc.input)
			if got.Level != tc.want {
				t.Fatalf("level=%s want %s evidence=%v", got.Level, tc.want, got.Evidence)
			}
			if len(got.Evidence) == 0 {
				t.Fatalf("expected exposure evidence")
			}
		})
	}
}

func TestTrafficGatewayAnnotationRiskClassification(t *testing.T) {
	annotations := map[string]string{
		"nginx.ingress.kubernetes.io/server-snippet":       "return 200;",
		"nginx.ingress.kubernetes.io/rewrite-target":       "/$1",
		"traefik.ingress.kubernetes.io/router.middlewares": "default-auth@kubernetescrd",
		"konghq.com/plugins":                               "jwt,rate-limit",
	}
	risks := classifyIngressAnnotationRisks(annotations)
	for _, typ := range []string{"NginxSnippet", "NginxRewrite", "TraefikMiddleware", "KongPlugin"} {
		if !hasAnnotationRisk(risks, typ) {
			t.Fatalf("expected annotation risk %s, got %#v", typ, risks)
		}
	}
}

func TestTrafficGatewayAPIGatewayPluginSummaryAbsentPresent(t *testing.T) {
	handler := &AddonHandler{}
	warnings := []trafficGatewayPermissionWarn{}
	summary, diagnostics := handler.collectAPIGatewayPlugins(context.Background(), nil, nil, "scan", &warnings, nil, nil, nil)
	if summary.Kong.Available || summary.APISIX.Available || len(diagnostics) != 0 || len(warnings) != 0 {
		t.Fatalf("absent CRDs should degrade quietly, summary=%#v diagnostics=%#v warnings=%#v", summary, diagnostics, warnings)
	}

	kongPlugin := unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "configuration.konghq.com/v1",
		"kind":       "KongPlugin",
		"metadata": map[string]interface{}{
			"name":      "jwt-auth",
			"namespace": "default",
		},
		"spec": map[string]interface{}{
			"plugin":    "jwt",
			"secretRef": map[string]interface{}{"name": "jwt-secret"},
		},
	}}
	apisixPluginConfig := unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "apisix.apache.org/v2",
		"kind":       "PluginConfig",
		"metadata": map[string]interface{}{
			"name":      "limit",
			"namespace": "default",
		},
		"spec": map[string]interface{}{
			"plugins": []interface{}{map[string]interface{}{"name": "limit-count"}},
		},
	}}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		{Group: "configuration.konghq.com", Version: "v1", Resource: "kongplugins"}: "KongPluginList",
		{Group: "apisix.apache.org", Version: "v2", Resource: "pluginconfigs"}:      "PluginConfigList",
	}, &kongPlugin, &apisixPluginConfig)
	resources := map[string]trafficGatewayDiscoveredResource{
		"kong.kongplugins":     {Group: "configuration.konghq.com", Version: "v1", Resource: "kongplugins", Kind: "KongPlugin", Namespaced: true},
		"apisix.pluginconfigs": {Group: "apisix.apache.org", Version: "v2", Resource: "pluginconfigs", Kind: "PluginConfig", Namespaced: true},
	}
	warnings = []trafficGatewayPermissionWarn{}
	summary, diagnostics = handler.collectAPIGatewayPlugins(context.Background(), dyn, resources, "scan", &warnings, nil, nil, nil)
	if !summary.Kong.Available || !summary.APISIX.Available {
		t.Fatalf("expected Kong and APISIX summaries available: %#v", summary)
	}
	if summary.Kong.TotalResources == 0 || summary.APISIX.TotalResources == 0 {
		t.Fatalf("expected plugin resources counted: %#v", summary)
	}
	assertRule(t, diagnostics, "kong-plugin-detected")
	assertRule(t, diagnostics, "kong-plugin-secret-ref")
	assertRule(t, diagnostics, "apisix-plugin-detected")
}

func TestTrafficGatewayPluginPermissionDeniedDegrades(t *testing.T) {
	handler := &AddonHandler{}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		{Group: "configuration.konghq.com", Version: "v1", Resource: "kongplugins"}: "KongPluginList",
	})
	dyn.PrependReactor("list", "kongplugins", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "configuration.konghq.com", Resource: "kongplugins"}, "", fmt.Errorf("forbidden"))
	})
	warnings := []trafficGatewayPermissionWarn{}
	summary, diagnostics := handler.collectAPIGatewayPlugins(context.Background(), dyn, map[string]trafficGatewayDiscoveredResource{
		"kong.kongplugins": {Group: "configuration.konghq.com", Version: "v1", Resource: "kongplugins", Kind: "KongPlugin", Namespaced: true},
	}, "scan", &warnings, nil, nil, nil)
	if !summary.Kong.Available {
		t.Fatalf("expected CRD availability even when list is forbidden")
	}
	if len(warnings) == 0 || len(summary.Warnings) == 0 {
		t.Fatalf("expected permission warnings, summary=%#v warnings=%#v", summary, warnings)
	}
	if len(diagnostics) != 0 {
		t.Fatalf("permission denied should not create misleading plugin diagnostics: %#v", diagnostics)
	}
}

func TestTrafficGatewayCertManagerIntegration(t *testing.T) {
	handler := &AddonHandler{}
	summary, diagnostics := handler.collectCertManagerIntegration(context.Background(), nil, nil, "scan", &[]trafficGatewayPermissionWarn{}, nil, nil)
	if summary.Available || !hasRule(diagnostics, "cert-manager-not-installed") {
		t.Fatalf("expected cert-manager absent diagnostic, summary=%#v diagnostics=%#v", summary, diagnostics)
	}

	cert := unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "cert-manager.io/v1",
		"kind":       "Certificate",
		"metadata": map[string]interface{}{
			"name":      "api-cert",
			"namespace": "default",
		},
		"spec": map[string]interface{}{
			"secretName": "api-tls",
			"issuerRef":  map[string]interface{}{"name": "letsencrypt", "kind": "Issuer"},
		},
		"status": map[string]interface{}{
			"notAfter":    time.Now().Add(10 * 24 * time.Hour).Format(time.RFC3339),
			"renewalTime": time.Now().Add(5 * 24 * time.Hour).Format(time.RFC3339),
			"conditions":  []interface{}{map[string]interface{}{"type": "Ready", "status": "False", "reason": "Pending"}},
		},
	}}
	issuer := unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "cert-manager.io/v1",
		"kind":       "Issuer",
		"metadata": map[string]interface{}{
			"name":      "letsencrypt",
			"namespace": "default",
		},
	}}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		{Group: "cert-manager.io", Version: "v1", Resource: "certificates"}: "CertificateList",
		{Group: "cert-manager.io", Version: "v1", Resource: "issuers"}:      "IssuerList",
	}, &cert, &issuer)
	resources := map[string]trafficGatewayDiscoveredResource{
		"cert-manager.certificates": {Group: "cert-manager.io", Version: "v1", Resource: "certificates", Kind: "Certificate", Namespaced: true},
		"cert-manager.issuers":      {Group: "cert-manager.io", Version: "v1", Resource: "issuers", Kind: "Issuer", Namespaced: true},
	}
	ingresses := []trafficGatewayIngress{{Namespace: "default", Name: "api", TLS: []trafficGatewayTLS{{SecretName: "api-tls"}}}}
	warnings := []trafficGatewayPermissionWarn{}
	summary, diagnostics = handler.collectCertManagerIntegration(context.Background(), dyn, resources, "scan", &warnings, ingresses, nil)
	if !summary.Available || summary.LinkedTLSSecrets != 1 || len(summary.Links) != 1 {
		t.Fatalf("expected linked cert-manager TLS secret, summary=%#v warnings=%#v", summary, warnings)
	}
	assertRule(t, diagnostics, "certificate-not-ready")
	assertRule(t, diagnostics, "certificate-expiring-soon")
}

func TestTrafficGatewayExternalDNSIntegration(t *testing.T) {
	one := int32(1)
	dep := controllerDeployment("dns", "external-dns", map[string]string{"app.kubernetes.io/name": "external-dns"}, "registry.k8s.io/external-dns/external-dns:v0.15", map[string]string{"app": "external-dns"}, &one)
	dep.Spec.Template.Spec.Containers[0].Args = []string{"--provider=aws", "--source=ingress"}
	summary, diagnostics := collectExternalDNSIntegration("scan", []appsv1.Deployment{dep}, nil, []trafficGatewayIngress{{Hosts: []string{"api.example.com"}}}, []trafficGatewayAPIResource{{Kind: "HTTPRoute", Hosts: []string{"gw.example.com"}}})
	if !summary.Available || !summary.SupportsIngress || summary.SupportsGatewayAPI {
		t.Fatalf("unexpected external-dns summary: %#v", summary)
	}
	assertRule(t, diagnostics, "external-dns-source-gateway-missing")
	absent, diagnostics := collectExternalDNSIntegration("scan", nil, nil, nil, nil)
	if absent.Available || !hasRule(diagnostics, "external-dns-not-installed") {
		t.Fatalf("expected external-dns absent diagnostic")
	}
}

func TestTrafficGatewayMetricsIntegration(t *testing.T) {
	handler := &AddonHandler{}
	sm := unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "monitoring.coreos.com/v1",
		"kind":       "ServiceMonitor",
		"metadata": map[string]interface{}{
			"name":      "traefik",
			"namespace": "monitoring",
		},
		"spec": map[string]interface{}{"selector": map[string]interface{}{"matchLabels": map[string]interface{}{"app": "traefik"}}},
	}}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		{Group: "monitoring.coreos.com", Version: "v1", Resource: "servicemonitors"}: "ServiceMonitorList",
	}, &sm)
	resources := map[string]trafficGatewayDiscoveredResource{
		"prometheus.servicemonitors": {Group: "monitoring.coreos.com", Version: "v1", Resource: "servicemonitors", Kind: "ServiceMonitor", Namespaced: true},
	}
	warnings := []trafficGatewayPermissionWarn{}
	summary, diagnostics := handler.collectTrafficMetricsIntegration(context.Background(), dyn, resources, "scan", &warnings, nil, []trafficGatewayController{{Type: "traefik", Namespace: "edge", Name: "traefik"}, {Type: "kong", Namespace: "edge", Name: "kong"}})
	if !summary.Available || summary.MatchedControllers != 1 || summary.UnmatchedControllers != 1 {
		t.Fatalf("unexpected metrics summary: %#v warnings=%#v", summary, warnings)
	}
	assertRule(t, diagnostics, "metrics-not-configured")
}

func TestTrafficGatewayEnvoyIntegration(t *testing.T) {
	one := int32(1)
	contour := controllerDeployment("projectcontour", "contour", map[string]string{"app": "contour"}, "projectcontour/contour:v1.30", map[string]string{"app": "contour"}, &one)
	envoy := controllerDeployment("projectcontour", "envoy", map[string]string{"app": "envoy"}, "envoyproxy/envoy:v1.30", map[string]string{"app": "envoy"}, &one)
	summary, diagnostics := collectEnvoyDataPlaneIntegration("scan", []appsv1.Deployment{contour, envoy}, nil, nil, nil, nil, []trafficGatewayController{{Type: "contour", Namespace: "projectcontour", Name: "contour", Health: "Ready"}}, map[string]trafficGatewayDiscoveredResource{"contour.httpproxies": {Group: "projectcontour.io", Resource: "httpproxies"}})
	if len(summary.Controllers) != 1 || summary.Controllers[0].DataPlane["health"] != "Ready" {
		t.Fatalf("unexpected envoy summary: %#v", summary)
	}
	assertRule(t, diagnostics, "httpproxy-crd-detected")
	missing, diagnostics := collectEnvoyDataPlaneIntegration("scan", []appsv1.Deployment{contour}, nil, nil, nil, nil, []trafficGatewayController{{Type: "envoy-gateway", Namespace: "envoy-gateway-system", Name: "envoy-gateway", Health: "Ready"}}, nil)
	if len(missing.Controllers) != 1 {
		t.Fatalf("expected envoy-gateway controller summary")
	}
	assertRule(t, diagnostics, "envoy-gateway-dataplane-not-ready")
}

func TestTrafficGatewayDiagnosticActionsApplyByFingerprint(t *testing.T) {
	now := time.Date(2026, 5, 16, 10, 0, 0, 0, time.UTC)
	diagnostics := []trafficGatewayDiagnostic{
		newTrafficDiagnostic("scan", "ingress-tls-secret-missing", "Critical", "TLS", "TLS Secret 缺失", "missing", "impact", "fix", []trafficGatewayAffectedResource{{Kind: "Ingress", Namespace: "default", Name: "api"}}, []string{"Secret default/api-tls not found"}, "traefik", "Public", "default", "Warning"),
		newTrafficDiagnostic("scan", "ingress-backend-endpoints-empty", "High", "Backend", "Endpoint 为空", "empty", "impact", "fix", []trafficGatewayAffectedResource{{Kind: "Ingress", Namespace: "default", Name: "web"}}, []string{"ready=0"}, "traefik", "Private", "default", "Warning"),
	}
	records := []k8smodel.TrafficGatewayDiagnosticAction{{
		ID:              12,
		ClusterID:       1,
		Fingerprint:     diagnostics[0].Fingerprint,
		RuleID:          diagnostics[0].RuleID,
		ResourceRefJSON: `[{"kind":"Ingress","namespace":"default","name":"api"}]`,
		Action:          "acknowledged",
		Reason:          "planned maintenance",
		Owner:           "ops",
		ExpiresAt:       now.Add(24 * time.Hour),
	}}
	summary := applyTrafficDiagnosticActionRecords(diagnostics, records, now)
	if summary.AcknowledgedCount != 1 || summary.ActiveCount != 1 {
		t.Fatalf("unexpected summary: %#v", summary)
	}
	if diagnostics[0].ActionState != "acknowledged" || !diagnostics[0].AcceptedRisk || diagnostics[0].ActionID != 12 {
		t.Fatalf("expected acknowledged diagnostic, got %#v", diagnostics[0])
	}
	if diagnostics[1].ActionState != "active" {
		t.Fatalf("expected unmatched diagnostic active, got %#v", diagnostics[1])
	}
}

func TestTrafficGatewayDiagnosticActionExpiredAndDeletedRestore(t *testing.T) {
	now := time.Date(2026, 5, 16, 10, 0, 0, 0, time.UTC)
	diagnostics := []trafficGatewayDiagnostic{
		newTrafficDiagnostic("scan", "ingress-tls-cert-expired", "Critical", "TLS", "TLS 过期", "expired", "impact", "fix", []trafficGatewayAffectedResource{{Kind: "Secret", Namespace: "default", Name: "api-tls"}}, []string{"notAfter=2026-05-15"}, "traefik", "Public", "default", "Warning"),
	}
	records := []k8smodel.TrafficGatewayDiagnosticAction{{
		ID:          9,
		ClusterID:   1,
		Fingerprint: diagnostics[0].Fingerprint,
		RuleID:      diagnostics[0].RuleID,
		Action:      "ignored",
		Reason:      "temporary",
		Owner:       "ops",
		ExpiresAt:   now.Add(-time.Minute),
	}}
	summary := applyTrafficDiagnosticActionRecords(diagnostics, records, now)
	if summary.ExpiredCount != 1 || diagnostics[0].ActionState != "expired" || diagnostics[0].Ignored {
		t.Fatalf("expected expired action state, summary=%#v diag=%#v", summary, diagnostics[0])
	}
	summary = applyTrafficDiagnosticActionRecords(diagnostics, nil, now)
	if summary.ActiveCount != 1 || diagnostics[0].ActionState != "active" || diagnostics[0].ActionID != 0 {
		t.Fatalf("expected deleted action to restore active, summary=%#v diag=%#v", summary, diagnostics[0])
	}
}

func TestTrafficGatewayReportExportSanitizesSensitiveData(t *testing.T) {
	diag := newTrafficDiagnostic("scan", "ingress-tls-check-permission-denied", "Medium", "TLS", "TLS 降级", "Secret data hidden", "impact", "fix", []trafficGatewayAffectedResource{{Kind: "Ingress", Namespace: "default", Name: "api"}}, []string{"tls.key not read", "Secret data must not be exported"}, "traefik", "Public", "default", "Warning")
	diag.ActionState = "ignored"
	diag.ActionReason = "private key will rotate"
	diag.ActionOwner = "ops"
	diag.ActionExpiresAt = time.Now().Add(24 * time.Hour).Format(time.RFC3339)
	state := &trafficGatewayState{
		ClusterID:             1,
		ScanID:                "scan",
		SnapshotTime:          "2026-05-16T10:00:00Z",
		Status:                "Warning",
		Mode:                  trafficGatewayModeReadonly,
		Metrics:               trafficGatewayMetrics{DiagnosticCount: 1},
		RiskSummary:           map[string]int{"medium": 1},
		ActionSummary:         trafficGatewayActionSummary{IgnoredCount: 1},
		GatewayRecommendation: trafficGatewayGatewayRecommendation{Status: "GatewayAPIReady", Message: "ok"},
		Diagnostics:           []trafficGatewayDiagnostic{diag},
	}
	report := buildTrafficGatewayReport("prod", state)
	jsonBytes, err := trafficGatewayReportJSON(report)
	if err != nil {
		t.Fatalf("json report: %v", err)
	}
	markdown := trafficGatewayReportMarkdown(report)
	for _, output := range []string{string(jsonBytes), markdown} {
		lower := strings.ToLower(output)
		if strings.Contains(lower, "tls.key") || strings.Contains(lower, "secret data") || strings.Contains(lower, "private key") {
			t.Fatalf("report leaked sensitive token: %s", output)
		}
	}
	if !strings.Contains(string(jsonBytes), "actionedDiagnostics") || !strings.Contains(markdown, "已确认 / 已忽略风险") {
		t.Fatalf("expected actioned diagnostics in reports")
	}
}

func TestTrafficGatewayControllerMatrixFields(t *testing.T) {
	rows := buildTrafficControllerMatrix([]trafficGatewayController{
		{Type: "ingress-nginx", ControllerName: "nginx", Confidence: "High", RecognitionMode: "Must", RiskLevel: "High", Capabilities: controllerCapabilities("ingress-nginx"), Evidence: []string{"image"}},
		{Type: "kong", ControllerName: "kong", Confidence: "High", RecognitionMode: "Should", RiskLevel: "Medium", Capabilities: controllerCapabilities("kong"), Evidence: []string{"image"}},
		{Type: "envoy-gateway", ControllerName: "envoy", Confidence: "Low", RecognitionMode: "BestEffort", RiskLevel: "Low", Capabilities: controllerCapabilities("envoy-gateway"), Evidence: []string{"name"}},
	})
	if len(rows) != 3 {
		t.Fatalf("expected 3 matrix rows, got %#v", rows)
	}
	for _, row := range rows {
		if row.Controller == "" || row.Type == "" || row.RecognitionMode == "" || row.Confidence == "" || row.SuitableForExistingIngressGovernance == "" || row.SuitableForNewGatewayAPIEntry == "" || row.Risk == "" {
			t.Fatalf("matrix row missing required fields: %#v", row)
		}
		if row.Type == "ingress-nginx" && row.ManagedInstallAvailable {
			t.Fatalf("ingress-nginx must not expose managed install: %#v", row)
		}
		if row.Type == "kong" && !row.ManagedInstallAvailable {
			t.Fatalf("P2 matrix should expose Kong managed install: %#v", row)
		}
	}
	if !rows[1].SupportsAPIGatewayPlugins {
		t.Fatalf("Kong should expose API Gateway plugin support: %#v", rows[1])
	}
	if rows[2].Risk != "Medium" {
		t.Fatalf("low confidence should lift matrix risk to Medium: %#v", rows[2])
	}
}

func TestTrafficGatewayGatewayRecommendationStates(t *testing.T) {
	noGateway := buildTrafficGatewayRecommendation(trafficGatewayAPIDiscovery{Installed: false}, nil, nil)
	if noGateway.Status != "GatewayAPINotInstalled" || noGateway.PreferGatewayAPI {
		t.Fatalf("unexpected no gateway recommendation: %#v", noGateway)
	}
	installedNoClass := buildTrafficGatewayRecommendation(trafficGatewayAPIDiscovery{Installed: true}, nil, nil)
	if installedNoClass.Status != "GatewayAPIInstalledNoClass" || installedNoClass.PreferGatewayAPI {
		t.Fatalf("unexpected installed/no class recommendation: %#v", installedNoClass)
	}
	ready := buildTrafficGatewayRecommendation(trafficGatewayAPIDiscovery{Installed: true}, []trafficGatewayAPIResource{{Kind: "GatewayClass", Name: "traefik"}}, []trafficGatewayController{{Type: "ingress-nginx"}})
	if ready.Status != "GatewayAPIReady" || !ready.PreferGatewayAPI || !containsString(ready.Reasons, "检测到 ingress-nginx；社区版已停止维护，不建议作为新增入口 Controller。") {
		t.Fatalf("unexpected ready recommendation: %#v", ready)
	}
}

func controllerDeployment(namespace, name string, labels map[string]string, image string, selector map[string]string, replicas *int32) appsv1.Deployment {
	return appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, Labels: labels},
		Spec: appsv1.DeploymentSpec{
			Replicas: replicas,
			Selector: &metav1.LabelSelector{MatchLabels: selector},
			Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: name, Image: image}}}},
		},
		Status: appsv1.DeploymentStatus{AvailableReplicas: 1},
	}
}

func controllerService(namespace, name string, selector map[string]string, typ corev1.ServiceType, lbIP string) corev1.Service {
	svc := corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, Labels: selector},
		Spec: corev1.ServiceSpec{
			Type:     typ,
			Selector: selector,
			Ports:    []corev1.ServicePort{{Name: "http", Port: 80}, {Name: "https", Port: 443}},
		},
	}
	if lbIP != "" {
		svc.Status.LoadBalancer.Ingress = []corev1.LoadBalancerIngress{{IP: lbIP}}
	}
	return svc
}

func ingressClass(name, controller string, isDefault bool) networkingv1.IngressClass {
	annotations := map[string]string{}
	if isDefault {
		annotations["ingressclass.kubernetes.io/is-default-class"] = "true"
	}
	return networkingv1.IngressClass{ObjectMeta: metav1.ObjectMeta{Name: name, Annotations: annotations}, Spec: networkingv1.IngressClassSpec{Controller: controller}}
}

func ingressWithBackend(namespace, name, className, host, service string, port int32) networkingv1.Ingress {
	pathType := networkingv1.PathTypePrefix
	ing := networkingv1.Ingress{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec: networkingv1.IngressSpec{Rules: []networkingv1.IngressRule{{
			Host: host,
			IngressRuleValue: networkingv1.IngressRuleValue{HTTP: &networkingv1.HTTPIngressRuleValue{Paths: []networkingv1.HTTPIngressPath{{
				Path:     "/",
				PathType: &pathType,
				Backend:  networkingv1.IngressBackend{Service: &networkingv1.IngressServiceBackend{Name: service, Port: networkingv1.ServiceBackendPort{Number: port}}},
			}}}},
		}}},
	}
	if className != "" {
		ing.Spec.IngressClassName = &className
	}
	return ing
}

func ingressWithTLS(namespace, name, host, secret string) networkingv1.Ingress {
	return networkingv1.Ingress{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name}, Spec: networkingv1.IngressSpec{TLS: []networkingv1.IngressTLS{{Hosts: []string{host}, SecretName: secret}}}}
}

func serviceMapWithReady(namespace, name string, port int32) map[string]corev1.Service {
	return map[string]corev1.Service{namespacedKey(namespace, name): serviceWithPorts(namespace, name, port)}
}

func serviceWithPorts(namespace, name string, ports ...int32) corev1.Service {
	servicePorts := make([]corev1.ServicePort, 0, len(ports))
	for _, port := range ports {
		servicePorts = append(servicePorts, corev1.ServicePort{Name: "http", Port: port, TargetPort: intstr.FromInt(int(port))})
	}
	return corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name}, Spec: corev1.ServiceSpec{Ports: servicePorts}}
}

func tlsSecret(namespace, name string, cert []byte) corev1.Secret {
	return corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name}, Type: corev1.SecretTypeTLS, Data: map[string][]byte{corev1.TLSCertKey: cert, corev1.TLSPrivateKeyKey: []byte("not-read-by-tests")}}
}

func certPEM(t *testing.T, dnsNames []string, ips []net.IP, notBefore, notAfter time.Time) []byte {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: "test-cert"},
		Issuer:       pkix.Name{CommonName: "test-issuer"},
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		DNSNames:     dnsNames,
		IPAddresses:  ips,
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func routeIngress(namespace, name, host, path, pathType, controllerType, controllerName, class string) trafficGatewayIngress {
	return trafficGatewayIngress{
		Namespace:            namespace,
		Name:                 name,
		IngressClass:         class,
		IngressClassStatus:   "Explicit",
		Paths:                []trafficGatewayIngressPath{{Host: host, Path: path, PathType: pathType, BackendType: "Service", BackendHealth: "Ready", Service: "svc"}},
		EffectiveController:  trafficGatewayControllerBrief{Type: controllerType, Name: controllerName},
		DuplicateRouteStatus: "None",
		Health:               "Ready",
		RiskLevel:            "Low",
	}
}

func findController(items []trafficGatewayController, typ string) *trafficGatewayController {
	for i := range items {
		if items[i].Type == typ {
			return &items[i]
		}
	}
	return nil
}

func hasAnnotationRisk(items []trafficGatewayAnnotationRisk, typ string) bool {
	for _, item := range items {
		if item.Type == typ {
			return true
		}
	}
	return false
}

func assertRule(t *testing.T, diagnostics []trafficGatewayDiagnostic, ruleID string) {
	t.Helper()
	if hasRule(diagnostics, ruleID) {
		return
	}
	t.Fatalf("expected diagnostic rule %s, got %#v", ruleID, diagnostics)
}

func hasRule(diagnostics []trafficGatewayDiagnostic, ruleID string) bool {
	for _, item := range diagnostics {
		if item.RuleID == ruleID {
			return true
		}
	}
	return false
}

func assertNoRule(t *testing.T, diagnostics []trafficGatewayDiagnostic, ruleID string) {
	t.Helper()
	for _, item := range diagnostics {
		if item.RuleID == ruleID {
			t.Fatalf("unexpected diagnostic rule %s in %#v", ruleID, diagnostics)
		}
	}
}

func assertRuleSeverity(t *testing.T, diagnostics []trafficGatewayDiagnostic, ruleID, severity string) {
	t.Helper()
	for _, item := range diagnostics {
		if item.RuleID == ruleID {
			if item.Severity != severity {
				t.Fatalf("rule %s severity=%s want %s", ruleID, item.Severity, severity)
			}
			return
		}
	}
	t.Fatalf("expected diagnostic rule %s, got %#v", ruleID, diagnostics)
}

func assertTopologyNode(t *testing.T, topology trafficGatewayTopologyResponse, kind, namespace, name string) {
	t.Helper()
	for _, node := range topology.Nodes {
		if node.Kind == kind && node.Namespace == namespace && node.Name == name {
			return
		}
	}
	t.Fatalf("expected topology node %s/%s/%s, got %#v", kind, namespace, name, topology.Nodes)
}

func assertTopologyEdge(t *testing.T, topology trafficGatewayTopologyResponse, edgeType string) {
	t.Helper()
	for _, edge := range topology.Edges {
		if edge.Type == edgeType {
			return
		}
	}
	t.Fatalf("expected topology edge %s, got %#v", edgeType, topology.Edges)
}
