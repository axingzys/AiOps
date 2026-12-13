package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestTrafficGatewayManagedNormalizeDefaults(t *testing.T) {
	traefik := normalizeTrafficGatewayManagedRequest(trafficGatewayManagedRequest{ControllerType: "traefik"})
	if traefik.InstallMode != "gateway-api-only" || traefik.Namespace != "traefik" || traefik.ReleaseName != "opshub-traefik" {
		t.Fatalf("unexpected traefik defaults: %#v", traefik)
	}
	if traefik.CreateGatewayClass == nil || !*traefik.CreateGatewayClass || traefik.GatewayAPICRDStrategy != "UseExisting" {
		t.Fatalf("gateway defaults not set: %#v", traefik)
	}
	if traefik.IngressClassDefault {
		t.Fatalf("managed installer must not default IngressClass: %#v", traefik)
	}

	haproxy := normalizeTrafficGatewayManagedRequest(trafficGatewayManagedRequest{ControllerType: "haproxy"})
	if haproxy.InstallMode != "ingress-compatible" || haproxy.GatewayAPICRDStrategy != "Skip" {
		t.Fatalf("unexpected haproxy defaults: %#v", haproxy)
	}
	if haproxy.CreateGatewayClass == nil || *haproxy.CreateGatewayClass {
		t.Fatalf("haproxy ingress-compatible should not create GatewayClass by default: %#v", haproxy)
	}

	kong := normalizeTrafficGatewayManagedRequest(trafficGatewayManagedRequest{ControllerType: "kong"})
	if kong.InstallMode != "api-gateway" || kong.Namespace != "kong" {
		t.Fatalf("unexpected kong defaults: %#v", kong)
	}
}

func TestTrafficGatewayManagedValuesGeneration(t *testing.T) {
	cases := []struct {
		controller string
		mode       string
		gateway    bool
		ingress    bool
	}{
		{"traefik", "gateway-api-only", true, false},
		{"traefik", "dual-stack", true, true},
		{"haproxy", "ingress-compatible", false, true},
		{"kong", "api-gateway", true, true},
	}
	for _, tc := range cases {
		t.Run(tc.controller+"-"+tc.mode, func(t *testing.T) {
			req := normalizeTrafficGatewayManagedRequest(trafficGatewayManagedRequest{ControllerType: tc.controller, InstallMode: tc.mode})
			installer := trafficGatewayManagedInstallers()[tc.controller]
			values := buildTrafficGatewayManagedValues(req, installer)
			features := values["features"].(map[string]any)
			if features["gatewayApiProvider"] != tc.gateway || features["ingressProvider"] != tc.ingress {
				t.Fatalf("unexpected features for %s/%s: %#v", tc.controller, tc.mode, features)
			}
			if values["image"] == "" || values["name"] == "" {
				t.Fatalf("values missing image/name: %#v", values)
			}
		})
	}
}

func TestTrafficGatewayManagedContainerArgsAreControllerSpecific(t *testing.T) {
	traefikReq := normalizeTrafficGatewayManagedRequest(trafficGatewayManagedRequest{ControllerType: "traefik", InstallMode: "dual-stack"})
	traefikArgs := trafficGatewayManagedContainerArgs(traefikReq, trafficGatewayManagedFeaturesFromRequest(traefikReq))
	joined := strings.Join(traefikArgs, "\n")
	for _, want := range []string{"--entrypoints.web.address=:8000", "--entrypoints.websecure.address=:8443", "--providers.kubernetesgateway=true", "--providers.kubernetesingress=true", "--metrics.prometheus=true", "--accesslog=true"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("traefik args missing %s: %#v", want, traefikArgs)
		}
	}
	if strings.Contains(joined, "opshub-managed") {
		t.Fatalf("traefik args leaked internal flag: %#v", traefikArgs)
	}
	for _, controllerType := range []string{"haproxy", "kong"} {
		req := normalizeTrafficGatewayManagedRequest(trafficGatewayManagedRequest{ControllerType: controllerType})
		args := strings.Join(trafficGatewayManagedContainerArgs(req, trafficGatewayManagedFeaturesFromRequest(req)), "\n")
		if strings.Contains(args, "providers.kubernetes") || strings.Contains(args, "opshub-managed") {
			t.Fatalf("%s args contain invalid generic flags: %s", controllerType, args)
		}
	}
}

func TestTrafficGatewayManagedRenderPlanResources(t *testing.T) {
	req := normalizeTrafficGatewayManagedRequest(trafficGatewayManagedRequest{ControllerType: "traefik", InstallMode: "dual-stack", CreateDefaultGateway: true})
	installer := trafficGatewayManagedInstallers()[req.ControllerType]
	manifest, err := renderTrafficGatewayManagedChart(installer, req, buildTrafficGatewayManagedValues(req, installer))
	if err != nil {
		t.Fatalf("render failed: %v", err)
	}
	resources := trafficGatewayManagedResourcePlans(manifest)
	kinds := map[string]bool{}
	for _, res := range resources {
		kinds[res.Kind+"/"+res.Name] = true
	}
	for _, want := range []string{"Namespace/traefik", "Deployment/opshub-traefik", "Service/traefik", "IngressClass/opshub-traefik", "GatewayClass/opshub-traefik", "Gateway/opshub-default"} {
		if !kinds[want] {
			t.Fatalf("expected resource %s in %#v", want, resources)
		}
	}
	if !kinds["Namespace/traffic-gateway-system"] {
		t.Fatalf("expected default Gateway namespace in %#v", resources)
	}
	if strings.Contains(strings.ToLower(manifest), "tls.key") {
		t.Fatalf("managed manifest must not contain tls.key")
	}
	if strings.Contains(manifest, "--opshub-managed") {
		t.Fatalf("managed manifest leaked internal controller flag")
	}
	if err := validateTrafficGatewayManagedManifest(req.ControllerType, manifest); err != nil {
		t.Fatalf("traefik manifest should validate: %v", err)
	}
}

func TestTrafficGatewayManagedInstallStandardIncludesCRDs(t *testing.T) {
	req := normalizeTrafficGatewayManagedRequest(trafficGatewayManagedRequest{ControllerType: "traefik", GatewayAPICRDStrategy: "InstallStandard"})
	installer := trafficGatewayManagedInstallers()[req.ControllerType]
	manifest, err := renderTrafficGatewayManagedChart(installer, req, buildTrafficGatewayManagedValues(req, installer))
	if err != nil {
		t.Fatalf("render failed: %v", err)
	}
	manifest = strings.TrimSpace(trafficGatewayManagedStandardCRDManifest()) + "\n---\n" + strings.TrimSpace(manifest) + "\n"
	resources := trafficGatewayManagedResourcePlans(manifest)
	var crds int
	for _, res := range resources {
		if res.Kind == "CustomResourceDefinition" {
			crds++
		}
	}
	if crds != 4 {
		t.Fatalf("expected four Gateway API CRDs, got %d resources=%#v", crds, resources)
	}
	if !strings.Contains(manifest, "gateway.networking.k8s.io/version: "+trafficGatewayGatewayAPIVersion) {
		t.Fatalf("expected fixed Gateway API CRD version in manifest")
	}
}

func TestTrafficGatewayManagedSanitizeSensitiveContent(t *testing.T) {
	input := "apiVersion: v1\nkind: Secret\ndata:\n  tls.key: abc\n  token: abc\n  password: abc\n"
	output := sanitizeTrafficGatewayManagedManifest(input)
	lower := strings.ToLower(output)
	if strings.Contains(lower, "tls.key") || strings.Contains(lower, "token: abc") || strings.Contains(lower, "password: abc") {
		t.Fatalf("sanitize leaked sensitive content: %s", output)
	}
}

func TestTrafficGatewayManagedManifestValidationRejectsInternalFlag(t *testing.T) {
	if err := validateTrafficGatewayManagedManifest("traefik", "args:\n- --opshub-managed=true\n"); err == nil {
		t.Fatalf("expected internal flag validation error")
	}
	if err := validateTrafficGatewayManagedManifest("haproxy", "args:\n- --providers.kubernetesgateway=true\n"); err == nil {
		t.Fatalf("expected non-traefik provider validation error")
	}
}

func TestTrafficGatewayManagedInstallEnabled(t *testing.T) {
	for _, controllerType := range []string{"traefik", "haproxy", "kong"} {
		if !trafficGatewayManagedInstallEnabled(controllerType) {
			t.Fatalf("%s install should be enabled", controllerType)
		}
	}
}

func TestTrafficGatewayManagedControllerVisibleFiltersNotInstalled(t *testing.T) {
	record := k8smodel.TrafficGatewayManagedController{Status: "NotInstalled"}
	if trafficGatewayManagedControllerVisible(record, false) {
		t.Fatalf("NotInstalled should be hidden by default")
	}
	if !trafficGatewayManagedControllerVisible(record, true) {
		t.Fatalf("NotInstalled should be visible when included")
	}
	if !trafficGatewayManagedControllerVisible(k8smodel.TrafficGatewayManagedController{Status: ""}, false) {
		t.Fatalf("empty status legacy record should remain visible")
	}
}

func TestTrafficGatewayManagedCapabilitiesAreEnabled(t *testing.T) {
	for _, controllerType := range []string{"traefik", "haproxy", "kong"} {
		brief := trafficGatewayManagedInstallers()[controllerType].brief()
		if !brief.PlanEnabled || !brief.DryRunEnabled || !brief.InstallEnabled || !brief.UninstallEnabled {
			t.Fatalf("%s capability not fully enabled: %#v", controllerType, brief)
		}
		if brief.Adapter != controllerType {
			t.Fatalf("%s adapter mismatch: %#v", controllerType, brief)
		}
	}
}

func TestTrafficGatewayManagedControllerSpecificValues(t *testing.T) {
	cases := []struct {
		controller string
		want       string
		forbid     []string
	}{
		{"traefik", "--providers.kubernetesgateway=true", []string{"CONTROLLER_KONG_ADMIN_URL", "haproxytech/kubernetes-ingress"}},
		{"haproxy", "--configmap=$(POD_NAMESPACE)/opshub-haproxy", []string{"--providers.kubernetesgateway=true", "CONTROLLER_KONG_ADMIN_URL"}},
		{"kong", "CONTROLLER_KONG_ADMIN_URL", []string{"--providers.kubernetesgateway=true", "--configmap=$(POD_NAMESPACE)"}},
	}
	for _, tc := range cases {
		t.Run(tc.controller, func(t *testing.T) {
			req := normalizeTrafficGatewayManagedRequest(trafficGatewayManagedRequest{ControllerType: tc.controller, ServiceType: "NodePort"})
			installer := trafficGatewayManagedInstallers()[tc.controller]
			values := buildTrafficGatewayManagedValues(req, installer)
			raw, _ := json.Marshal(values)
			text := string(raw)
			if !strings.Contains(text, tc.want) {
				t.Fatalf("%s values missing %q: %s", tc.controller, tc.want, text)
			}
			for _, forbidden := range tc.forbid {
				if strings.Contains(text, forbidden) {
					t.Fatalf("%s values contain forbidden %q: %s", tc.controller, forbidden, text)
				}
			}
		})
	}
}

func TestTrafficGatewayManagedKongAdminIsInternalOnly(t *testing.T) {
	req := normalizeTrafficGatewayManagedRequest(trafficGatewayManagedRequest{ControllerType: "kong", ServiceType: "NodePort"})
	installer := trafficGatewayManagedInstallers()["kong"]
	manifest, err := renderTrafficGatewayManagedChart(installer, req, buildTrafficGatewayManagedValues(req, installer))
	if err != nil {
		t.Fatalf("render failed: %v", err)
	}
	if !strings.Contains(manifest, "KONG_ADMIN_LISTEN") || !strings.Contains(manifest, "127.0.0.1:8001") {
		t.Fatalf("kong admin listener must be internal-only: %s", manifest)
	}
	if strings.Contains(manifest, "name: admin\n      port:") {
		t.Fatalf("kong admin port must not be exposed via Service: %s", manifest)
	}
}

func TestTrafficGatewayManagedUninstallAllowsOwnGatewayResources(t *testing.T) {
	applied, _ := json.Marshal([]trafficGatewayManagedResourcePlan{
		{Kind: "GatewayClass", Name: "opshub-traefik", Managed: true},
		{Kind: "Gateway", Namespace: "traffic-gateway-system", Name: "opshub-default", Managed: true},
	})
	record := k8smodel.TrafficGatewayManagedController{
		ControllerType:       "traefik",
		GatewayClass:         "opshub-traefik",
		AppliedResourcesJSON: string(applied),
		ManagedByOpsHub:      true,
	}
	items := []trafficGatewayAPIResource{
		{Kind: "GatewayClass", Name: "opshub-traefik"},
		{Kind: "Gateway", Namespace: "traffic-gateway-system", Name: "opshub-default", GatewayClass: "opshub-traefik"},
	}
	if blocker := trafficGatewayManagedGatewayAPIUninstallBlocker(record, items); blocker != "" {
		t.Fatalf("managed Gateway resources should not block uninstall: %s", blocker)
	}
}

func TestTrafficGatewayManagedUninstallBlocksExternalGateway(t *testing.T) {
	applied, _ := json.Marshal([]trafficGatewayManagedResourcePlan{
		{Kind: "GatewayClass", Name: "opshub-traefik", Managed: true},
	})
	record := k8smodel.TrafficGatewayManagedController{GatewayClass: "opshub-traefik", AppliedResourcesJSON: string(applied)}
	items := []trafficGatewayAPIResource{
		{Kind: "Gateway", Namespace: "prod", Name: "edge", GatewayClass: "opshub-traefik"},
	}
	blocker := trafficGatewayManagedGatewayAPIUninstallBlocker(record, items)
	if !strings.Contains(blocker, "外部 Gateway prod/edge") {
		t.Fatalf("expected external Gateway blocker, got %q", blocker)
	}
}

func TestTrafficGatewayManagedUninstallBlocksExternalHTTPRouteOnManagedGateway(t *testing.T) {
	applied, _ := json.Marshal([]trafficGatewayManagedResourcePlan{
		{Kind: "GatewayClass", Name: "opshub-traefik", Managed: true},
		{Kind: "Gateway", Namespace: "traffic-gateway-system", Name: "opshub-default", Managed: true},
	})
	record := k8smodel.TrafficGatewayManagedController{GatewayClass: "opshub-traefik", AppliedResourcesJSON: string(applied)}
	items := []trafficGatewayAPIResource{
		{Kind: "Gateway", Namespace: "traffic-gateway-system", Name: "opshub-default", GatewayClass: "opshub-traefik"},
		{Kind: "HTTPRoute", Namespace: "prod", Name: "api", ParentRefs: []map[string]interface{}{{"kind": "Gateway", "namespace": "traffic-gateway-system", "name": "opshub-default"}}},
	}
	blocker := trafficGatewayManagedGatewayAPIUninstallBlocker(record, items)
	if !strings.Contains(blocker, "外部 HTTPRoute prod/api") {
		t.Fatalf("expected external HTTPRoute blocker, got %q", blocker)
	}
}

func TestTrafficGatewayManagedUninstallDoesNotTreatParentNameAsGatewayClass(t *testing.T) {
	record := k8smodel.TrafficGatewayManagedController{GatewayClass: "opshub-traefik", AppliedResourcesJSON: "[]"}
	items := []trafficGatewayAPIResource{
		{Kind: "HTTPRoute", Namespace: "prod", Name: "api", ParentRefs: []map[string]interface{}{{"kind": "Gateway", "namespace": "prod", "name": "opshub-traefik"}}},
	}
	if blocker := trafficGatewayManagedGatewayAPIUninstallBlocker(record, items); blocker != "" {
		t.Fatalf("Gateway parent name alone should not be treated as GatewayClass usage: %s", blocker)
	}
}

func TestTrafficGatewayManagedPlannedNamespaceDryRunWarning(t *testing.T) {
	objects := []*unstructured.Unstructured{
		{Object: map[string]interface{}{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]interface{}{"name": "haproxy-controller"}}},
	}
	planned := trafficGatewayManagedPlannedNamespaces(objects)
	if !planned["haproxy-controller"] {
		t.Fatalf("planned namespace not detected: %#v", planned)
	}
	obj := &unstructured.Unstructured{}
	obj.SetKind("ServiceAccount")
	obj.SetNamespace("haproxy-controller")
	obj.SetName("opshub-haproxy")
	err := apierrors.NewNotFound(schema.GroupResource{Resource: "namespaces"}, "haproxy-controller")
	if ns, ok := trafficGatewayManagedNamespaceMissingInPlan(obj, err, planned); !ok || ns != "haproxy-controller" {
		t.Fatalf("expected planned namespace warning, got ns=%q ok=%v", ns, ok)
	}
	obj.SetNamespace("other")
	if ns, ok := trafficGatewayManagedNamespaceMissingInPlan(obj, err, planned); ok {
		t.Fatalf("unexpected planned namespace warning for %s", ns)
	}
}

func TestTrafficGatewayManagedDryRunAuditMessageSummarizesIssues(t *testing.T) {
	msg := trafficGatewayManagedDryRunAuditMessage(trafficGatewayManagedDryRunResponse{
		Warnings:         []string{"planned namespace warning"},
		PermissionErrors: []string{"forbidden"},
		Conflicts:        []string{"conflict"},
	})
	for _, want := range []string{"warnings=1", "permissionErrors=1", "conflicts=1", "firstWarning=", "firstPermissionError=", "firstConflict="} {
		if !strings.Contains(msg, want) {
			t.Fatalf("audit message missing %s: %s", want, msg)
		}
	}
}

func TestTrafficGatewayManagedPreflightFinalize(t *testing.T) {
	resp := trafficGatewayManagedPreflightResponse{}
	resp.addCheck("info", "Info", false, "ok", nil)
	resp.finalize()
	if resp.Result != "Passed" {
		t.Fatalf("expected Passed, got %s", resp.Result)
	}
	resp.addCheck("warning", "Warning", false, "warn", nil)
	resp.finalize()
	if resp.Result != "PassedWithWarnings" {
		t.Fatalf("expected PassedWithWarnings, got %s", resp.Result)
	}
	resp.addCheck("blocked", "Critical", true, "blocked", nil)
	resp.finalize()
	if resp.Result != "Blocked" {
		t.Fatalf("expected Blocked, got %s", resp.Result)
	}
}

func TestTrafficGatewayManagedControllerModelConversion(t *testing.T) {
	features := trafficGatewayManagedFeatures{GatewayAPIProvider: true, IngressProvider: true, Metrics: true, AccessLog: true}
	featuresJSON, _ := json.Marshal(features)
	now := time.Now()
	item := trafficGatewayManagedControllerFromModel(k8smodel.TrafficGatewayManagedController{
		ID:              7,
		ClusterID:       1,
		ControllerType:  "kong",
		InstallMode:     "api-gateway",
		Namespace:       "kong",
		ReleaseName:     "opshub-kong",
		ChartRepo:       "https://charts.konghq.com",
		ChartName:       "ingress",
		ChartVersion:    "0.21.0",
		FeaturesJSON:    string(featuresJSON),
		Status:          "Installed",
		Health:          "Ready",
		ManagedByOpsHub: true,
		GatewayClass:    "opshub-kong",
		IngressClass:    "opshub-kong",
		ServiceRef:      "kong/kong-proxy",
		CreatedAt:       now,
		UpdatedAt:       now,
	})
	if item.ControllerType != "kong" || !item.ManagedByOpsHub || !item.Features.GatewayAPIProvider || !item.Features.IngressProvider {
		t.Fatalf("unexpected converted item: %#v", item)
	}
}

func TestTrafficGatewayStandardCRDNames(t *testing.T) {
	names := trafficGatewayStandardCRDNames()
	for _, want := range []string{"gatewayclasses.gateway.networking.k8s.io", "gateways.gateway.networking.k8s.io", "httproutes.gateway.networking.k8s.io", "referencegrants.gateway.networking.k8s.io"} {
		if !containsString(names, want) {
			t.Fatalf("missing CRD %s in %#v", want, names)
		}
	}
}
