package service

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	discoveryfake "k8s.io/client-go/discovery/fake"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/rest"
	ktesting "k8s.io/client-go/testing"
	"sigs.k8s.io/yaml"
)

func customResourceFixture() *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "example.test/v1", "kind": "Database", "metadata": map[string]interface{}{"name": "database", "namespace": "team", "uid": "database-uid", "resourceVersion": "10", "generation": int64(1), "annotations": map[string]interface{}{"password": "annotation-secret"}},
		"spec":   map[string]interface{}{"password": "original-secret", "replicas": int64(1)},
		"status": map[string]interface{}{"connection": "status-secret", "conditions": []interface{}{map[string]interface{}{"type": "Ready", "status": "True", "reason": "Configured", "message": "condition-secret", "observedGeneration": int64(1)}}},
	}}
}

func customResourceTestService(t *testing.T) (*CustomResourceService, *discoveryfake.FakeDiscovery, *dynamicfake.FakeDynamicClient, model.ResourceRef) {
	t.Helper()
	object := customResourceFixture()
	gvr := schema.GroupVersionResource{Group: "example.test", Version: "v1", Resource: "databases"}
	d := &discoveryfake.FakeDiscovery{Fake: &ktesting.Fake{Resources: []*metav1.APIResourceList{{GroupVersion: "example.test/v1", APIResources: []metav1.APIResource{{Name: "databases", Kind: "Database", Namespaced: true, Verbs: metav1.Verbs{"get", "list", "patch"}}}}}}}
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{gvr: "DatabaseList", {Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}: "CustomResourceDefinitionList"}, object)
	s := NewCustomResourceService(nil, nil)
	s.resolveConfig = func(context.Context, uint, uint) (*rest.Config, error) {
		return &rest.Config{Host: "https://example.invalid"}, nil
	}
	s.clients = func(*rest.Config) (discovery.DiscoveryInterface, dynamic.Interface, error) { return d, client, nil }
	s.editAllowlist = func() string { return "example.test/databases" }
	target := model.ResourceRef{ClusterID: 20, APIGroup: gvr.Group, Version: gvr.Version, Resource: gvr.Resource, Kind: "Database", Namespace: "team", Name: "database", UID: "database-uid", ResourceVersion: "10"}
	return s, d, client, target
}

func customResourceEditedYAML(t *testing.T) string {
	t.Helper()
	object := customResourceFixture()
	_ = unstructured.SetNestedField(object.Object, "edited-secret", "spec", "password")
	body, err := yaml.Marshal(customResourceEditDocument(object))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestCustomResourceDefaultProjectionNeverCopiesBody(t *testing.T) {
	s, _, _, target := customResourceTestService(t)
	view, err := s.Get(context.Background(), 77, target)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(view)
	for _, secret := range []string{"original-secret", "annotation-secret", "status-secret", "condition-secret", "spec", "annotations", "connection"} {
		if strings.Contains(string(body), secret) {
			t.Fatalf("default projection leaked %s", secret)
		}
	}
	if len(view.Conditions) != 1 || !view.Conditions[0].Current || view.ControllerStatus != "Reported" {
		t.Fatalf("condition metadata unavailable: %+v", view)
	}
}

func TestCustomResourceDiscoveryUsesCurrentServedVersionsAndScope(t *testing.T) {
	s, d, client, target := customResourceTestService(t)
	d.Resources = append(d.Resources, &metav1.APIResourceList{GroupVersion: "example.test/v2", APIResources: []metav1.APIResource{{Name: "databases", Kind: "Database", Namespaced: true, Verbs: metav1.Verbs{"get", "list", "patch"}}, {Name: "databases/status", Kind: "Database", Namespaced: true, Verbs: metav1.Verbs{"get", "patch"}}}})
	client.PrependReactor("list", "customresourcedefinitions", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "apiextensions.k8s.io", Resource: "customresourcedefinitions"}, "", errors.New("private-details"))
	})
	view, err := s.Types(context.Background(), 20, 77)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Items) != 2 || view.Items[0].Source != "discovery" || !view.Items[0].Namespaced {
		t.Fatalf("namespace user discovery lost served versions: %+v", view)
	}
	d.Resources = d.Resources[:1]
	view, err = s.Types(context.Background(), 20, 77)
	if err != nil || len(view.Items) != 1 {
		t.Fatal("removed served version remained cached", err)
	}
	target.Version = "v2"
	if _, err := s.Get(context.Background(), 77, target); err == nil {
		t.Fatal("unserved version remained accessible")
	}
	target.Version = "v1"
	target.Namespace = ""
	if _, err := s.List(context.Background(), 77, target, ""); !errors.Is(err, ErrCustomResourceInvalid) {
		t.Fatal("namespace-scoped resource allowed cluster-wide scan", err)
	}
}

func TestCustomResourceEditAllowlistCannotEnableBuiltinsOrSubresources(t *testing.T) {
	s, _, _, target := customResourceTestService(t)
	s.editAllowlist = func() string { return "*,apps/deployments,example.test/databases/status" }
	if s.editAllowed("apps", "deployments") || s.editAllowed("example.test", "databases") {
		t.Fatal("wildcard/builtin broadened editing")
	}
	if _, err := s.Edit(context.Background(), 77, target); !errors.Is(err, ErrCustomResourceReadOnly) {
		t.Fatal("non-allowlisted CR exposed editing body", err)
	}
	for _, resource := range []string{"gateways", "httproutes"} {
		if !s.editAllowed("gateway.networking.k8s.io", resource) {
			t.Fatal("Gateway API safe editor missing")
		}
	}
	if s.editAllowed("gateway.networking.k8s.io", "referencegrants") {
		t.Fatal("unreviewed Gateway type enabled")
	}
	if validCustomResourceType("example.test", "v1", "databases/status") {
		t.Fatal("subresource entered generic editor")
	}
}

func TestCustomResourcePatchBindsUIDAndVersionAndHidesDiff(t *testing.T) {
	_, _, _, target := customResourceTestService(t)
	req := CustomResourceEditRequest{Target: target, YAML: customResourceEditedYAML(t)}
	_, patch, summary, err := parseCustomResourceEdit(req, customResourceFixture())
	if err != nil {
		t.Fatal(err)
	}
	var ops []map[string]interface{}
	if json.Unmarshal(patch, &ops) != nil {
		t.Fatal("invalid JSON patch")
	}
	if len(ops) < 3 || ops[0]["path"] != "/metadata/uid" || ops[0]["value"] != target.UID || ops[1]["path"] != "/metadata/resourceVersion" || ops[1]["value"] != target.ResourceVersion {
		t.Fatal("atomic identity tests missing")
	}
	public, _ := json.Marshal(summary)
	if strings.Contains(string(public), "password") || strings.Contains(string(public), "secret") {
		t.Fatal("diff summary leaked custom fields")
	}
	changed := req
	changed.Target.UID = "recreated"
	if _, _, _, err := parseCustomResourceEdit(changed, customResourceFixture()); !errors.Is(err, ErrCustomResourceConflict) {
		t.Fatal("recreated object accepted")
	}
	changed = req
	changed.YAML += "\nstatus:\n  ready: true\n"
	if _, _, _, err := parseCustomResourceEdit(changed, customResourceFixture()); !errors.Is(err, ErrCustomResourceInvalid) {
		t.Fatal("status subresource edited through generic endpoint")
	}
}

func TestCustomResourceSubmitRechecksPrincipalAfterDryRun(t *testing.T) {
	s, _, client, target := customResourceTestService(t)
	resolutions := 0
	writes := 0
	dryRuns := 0
	s.resolveConfig = func(context.Context, uint, uint) (*rest.Config, error) {
		resolutions++
		if resolutions == 3 {
			return nil, ErrClusterAccessDenied
		}
		return &rest.Config{}, nil
	}
	client.PrependReactor("patch", "databases", func(action ktesting.Action) (bool, runtime.Object, error) {
		patch := action.(ktesting.PatchActionImpl)
		if len(patch.GetPatchOptions().DryRun) > 0 {
			dryRuns++
		} else {
			writes++
		}
		return true, customResourceFixture(), nil
	})
	var audits []model.CustomResourceAudit
	s.createAudit = func(_ context.Context, audit *model.CustomResourceAudit) error {
		audits = append(audits, *audit)
		return nil
	}
	s.finishAudit = func(_ context.Context, audit *model.CustomResourceAudit) error {
		audits = append(audits, *audit)
		return nil
	}
	req := CustomResourceEditRequest{Target: target, YAML: customResourceEditedYAML(t)}
	preview, err := s.DryRun(context.Background(), 77, req)
	if err != nil {
		t.Fatal(err)
	}
	req.Digest = preview.Digest
	if _, err := s.Update(context.Background(), 77, req); !errors.Is(err, ErrClusterAccessDenied) {
		t.Fatal("revoked principal submitted mutation", err)
	}
	if writes != 0 || dryRuns != 2 || len(audits) != 2 || audits[1].Status != "Rejected" {
		t.Fatalf("authorization failure not recorded safely writes=%d dryRuns=%d audits=%+v", writes, dryRuns, audits)
	}
	body, _ := json.Marshal(audits)
	for _, secret := range []string{"original-secret", "edited-secret", "annotation-secret", "password"} {
		if strings.Contains(string(body), secret) {
			t.Fatalf("audit leaked %s", secret)
		}
	}
}

func TestCustomResourceAdmissionRejectionNeverWritesOrPersistsBody(t *testing.T) {
	s, _, client, target := customResourceTestService(t)
	calls := 0
	audits := 0
	client.PrependReactor("patch", "databases", func(action ktesting.Action) (bool, runtime.Object, error) {
		calls++
		if len(action.(ktesting.PatchActionImpl).GetPatchOptions().DryRun) == 0 {
			t.Fatal("write sent after rejected dry-run")
		}
		return true, nil, apierrors.NewBadRequest("password=edited-secret")
	})
	s.createAudit = func(context.Context, *model.CustomResourceAudit) error { audits++; return nil }
	req := CustomResourceEditRequest{Target: target, YAML: customResourceEditedYAML(t)}
	_, patch, _, err := parseCustomResourceEdit(req, customResourceFixture())
	if err != nil {
		t.Fatal(err)
	}
	req.Digest = customResourceRequestDigest(77, target, patch)
	_, err = s.Update(context.Background(), 77, req)
	if err == nil {
		t.Fatal("invalid custom spec accepted")
	}
	status, _, message := SafeCustomResourceError(err)
	if status != 400 || strings.Contains(message, "edited-secret") || audits != 0 || calls != 1 {
		t.Fatal("validation leaked or persisted raw input")
	}
}

func TestCustomResourceSuccessIsSubmissionNotControllerReadiness(t *testing.T) {
	s, _, client, target := customResourceTestService(t)
	client.PrependReactor("patch", "databases", func(action ktesting.Action) (bool, runtime.Object, error) {
		out := customResourceFixture()
		if len(action.(ktesting.PatchActionImpl).GetPatchOptions().DryRun) == 0 {
			out.SetResourceVersion("11")
			out.SetGeneration(2)
		}
		return true, out, nil
	})
	s.createAudit = func(context.Context, *model.CustomResourceAudit) error { return nil }
	s.finishAudit = func(context.Context, *model.CustomResourceAudit) error { return nil }
	req := CustomResourceEditRequest{Target: target, YAML: customResourceEditedYAML(t)}
	preview, err := s.DryRun(context.Background(), 77, req)
	if err != nil {
		t.Fatal(err)
	}
	req.Digest = preview.Digest
	updated, err := s.Update(context.Background(), 77, req)
	if err != nil {
		t.Fatal(err)
	}
	if !updated.Submitted || updated.Ref.ResourceVersion != "11" || updated.Conditions[0].Current {
		t.Fatalf("submission incorrectly reported observed controller generation: %+v", updated)
	}
}

func TestCustomResourceAuditSchemaHasNoBodyOrFreeTextFields(t *testing.T) {
	typeOf := reflect.TypeOf(model.CustomResourceAudit{})
	for _, field := range []string{"YAML", "BeforeYAML", "AfterYAML", "Payload", "ErrorMessage", "DiffSummary", "Annotations", "Spec"} {
		if _, exists := typeOf.FieldByName(field); exists {
			t.Fatalf("custom history can retain %s", field)
		}
	}
}

func TestCustomResourceGatewayConditionsHideUnpermittedParentReferences(t *testing.T) {
	live := &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "gateway.networking.k8s.io/v1", "kind": "HTTPRoute", "metadata": map[string]interface{}{"name": "route", "namespace": "team", "uid": "route-uid", "resourceVersion": "1", "generation": int64(3)}, "status": map[string]interface{}{"parents": []interface{}{map[string]interface{}{"parentRef": map[string]interface{}{"name": "private-gateway", "namespace": "other-team"}, "conditions": []interface{}{map[string]interface{}{"type": "Accepted", "status": "True", "observedGeneration": int64(2), "message": "sensitive-controller-error"}, map[string]interface{}{"type": "ResolvedRefs", "status": "True", "observedGeneration": int64(2)}}}}}}}
	view := projectCustomResource(20, CustomResourceType{APIGroup: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes", Kind: "HTTPRoute", Namespaced: true}, live)
	body, _ := json.Marshal(view)
	if strings.Contains(string(body), "private-gateway") || strings.Contains(string(body), "other-team") || strings.Contains(string(body), "sensitive-controller-error") || view.ControllerStatus != "Pending" {
		t.Fatalf("Gateway projection leaked refs or stale readiness: %s", body)
	}
}

func TestCustomResourceGatewaySummaryIncludesTruncatedAndMissingListenerConditions(t *testing.T) {
	live := &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "gateway.networking.k8s.io/v1", "kind": "Gateway", "metadata": map[string]interface{}{"name": "gateway", "namespace": "team", "uid": "uid", "resourceVersion": "1", "generation": int64(1)}}}
	condition := func(kind, status string) map[string]interface{} {
		return map[string]interface{}{"type": kind, "status": status, "observedGeneration": int64(1)}
	}
	_ = unstructured.SetNestedSlice(live.Object, []interface{}{condition("Accepted", "True"), condition("Programmed", "True")}, "status", "conditions")
	desired, observed := []interface{}{}, []interface{}{}
	for i := 0; i < 40; i++ {
		name := "listener-" + strconv.Itoa(i)
		desired = append(desired, map[string]interface{}{"name": name})
		accepted := "True"
		if i == 39 {
			accepted = "False"
		}
		observed = append(observed, map[string]interface{}{"name": name, "conditions": []interface{}{condition("Accepted", accepted), condition("Programmed", "True"), condition("ResolvedRefs", "True")}})
	}
	_ = unstructured.SetNestedSlice(live.Object, desired, "spec", "listeners")
	_ = unstructured.SetNestedSlice(live.Object, observed, "status", "listeners")
	desc := CustomResourceType{APIGroup: "gateway.networking.k8s.io", Version: "v1", Resource: "gateways", Kind: "Gateway", Namespaced: true}
	view := projectCustomResource(20, desc, live)
	if len(view.Conditions) != 100 || !view.ConditionsTruncated || view.ControllerStatus != "NotReady" {
		t.Fatal("hidden late listener failure became ready")
	}
	observed[39].(map[string]interface{})["conditions"] = []interface{}{}
	_ = unstructured.SetNestedSlice(live.Object, observed, "status", "listeners")
	view = projectCustomResource(20, desc, live)
	if view.ControllerStatus != "Pending" {
		t.Fatal("listener without observations was ignored")
	}
	observed = observed[:39]
	_ = unstructured.SetNestedSlice(live.Object, observed, "status", "listeners")
	view = projectCustomResource(20, desc, live)
	if view.ControllerStatus != "Pending" {
		t.Fatal("listener missing from status was ignored")
	}
}

func TestCustomResourceListScopeAllNamespacesAndCandidateFallback(t *testing.T) {
	s, _, client, target := customResourceTestService(t)
	other := customResourceFixture()
	other.SetNamespace("ops")
	other.SetName("cache-db")
	other.SetUID("cache-uid")
	_, _ = client.Resource(schema.GroupVersionResource{Group: target.APIGroup, Version: target.Version, Resource: target.Resource}).Namespace("ops").Create(context.Background(), other, metav1.CreateOptions{})

	query := target
	query.Namespace = ""
	all, err := s.ListScope(context.Background(), 77, query, "", true, "")
	if err != nil || len(all.Items) != 2 {
		t.Fatalf("expected 2 items across namespaces, got %+v err=%v", all, err)
	}

	filtered, err := s.ListScope(context.Background(), 77, query, "", true, "cache")
	if err != nil || len(filtered.Items) != 1 || filtered.Items[0].Ref.Name != "cache-db" {
		t.Fatalf("keyword filter failed: %+v err=%v", filtered, err)
	}

	client.PrependReactor("list", "databases", func(action ktesting.Action) (bool, runtime.Object, error) {
		listAction := action.(ktesting.ListAction)
		if listAction.GetNamespace() == "" {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "example.test", Resource: "databases"}, "", errors.New("cluster-wide forbidden"))
		}
		return false, nil, nil
	})
	s.candidateNamespaces = func(context.Context, uint, uint) ([]string, error) {
		return []string{"team"}, nil
	}
	fallback, err := s.ListScope(context.Background(), 77, query, "", true, "")
	if err != nil || len(fallback.Items) != 1 || fallback.Items[0].Ref.Namespace != "team" {
		t.Fatalf("candidate namespace fallback failed: %+v err=%v", fallback, err)
	}
}

func TestCustomResourceInspectRedactsSensitiveYAMLOnNonEditableCRD(t *testing.T) {
	s, _, _, target := customResourceTestService(t)
	s.editAllowlist = func() string { return "" }

	overviewOnly, err := s.Inspect(context.Background(), 77, target, false)
	if err != nil || overviewOnly.YAML != "" || overviewOnly.Editable {
		t.Fatalf("unexpected overview inspect: %+v err=%v", overviewOnly, err)
	}

	withYAML, err := s.Inspect(context.Background(), 77, target, true)
	if err != nil || !withYAML.YAMLRedacted || !strings.Contains(withYAML.YAML, "replicas: 1") {
		t.Fatalf("expected sanitized YAML with replicas visible: %+v err=%v", withYAML, err)
	}
	for _, secret := range []string{"original-secret", "annotation-secret"} {
		if strings.Contains(withYAML.YAML, secret) {
			t.Fatalf("inspect YAML leaked sensitive field %s: %s", secret, withYAML.YAML)
		}
	}
}
