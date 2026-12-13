package service

import (
	"context"
	"errors"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

var (
	ErrCustomResourceInvalid   = errors.New("扩展资源参数无效")
	ErrCustomResourceNotServed = errors.New("资源版本当前不可用，请重新发现资源类型")
	ErrCustomResourceReadOnly  = errors.New("该扩展资源未纳入编辑允许列表")
	ErrCustomResourceConflict  = errors.New("资源身份或版本已变化，请重新读取并预检查")
	ErrCustomResourceAudit     = errors.New("无法持久化变更记录，未提交变更")
)

type CustomResourceType struct {
	APIGroup         string `json:"apiGroup"`
	Version          string `json:"version"`
	Resource         string `json:"resource"`
	Kind             string `json:"kind"`
	Namespaced       bool   `json:"namespaced"`
	PreferredVersion string `json:"preferredVersion"`
	Editable         bool   `json:"editable"`
	Source           string `json:"source"`
}

type CustomResourceTypes struct {
	Items    []CustomResourceType `json:"items"`
	Warnings []string             `json:"warnings"`
	Partial  bool                 `json:"partial"`
}

type CustomResourceCondition struct {
	Type               string `json:"type"`
	Status             string `json:"status"`
	Reason             string `json:"reason,omitempty"`
	ObservedGeneration int64  `json:"observedGeneration,omitempty"`
	LastTransitionTime string `json:"lastTransitionTime,omitempty"`
	Scope              string `json:"scope,omitempty"`
	Current            bool   `json:"current"`
}

type CustomResourceView struct {
	Ref                 model.ResourceRef         `json:"ref"`
	Generation          int64                     `json:"generation"`
	CreatedAt           string                    `json:"createdAt,omitempty"`
	Conditions          []CustomResourceCondition `json:"conditions"`
	ControllerStatus    string                    `json:"controllerStatus"`
	Editable            bool                      `json:"editable"`
	ConditionsTruncated bool                      `json:"conditionsTruncated"`
}

type CustomResourceList struct {
	Items    []CustomResourceView `json:"items"`
	Continue string               `json:"continue"`
	Partial  bool                 `json:"partial"`
}

type CustomResourceService struct {
	db                  *gorm.DB
	clusters            *ClusterService
	resolveConfig       func(context.Context, uint, uint) (*rest.Config, error)
	clients             func(*rest.Config) (discovery.DiscoveryInterface, dynamic.Interface, error)
	candidateNamespaces func(context.Context, uint, uint) ([]string, error)
	editAllowlist       func() string
	createAudit         func(context.Context, *model.CustomResourceAudit) error
	finishAudit         func(context.Context, *model.CustomResourceAudit) error
}

func MigrateCustomResourceAudit(db *gorm.DB) error {
	return db.AutoMigrate(&model.CustomResourceAudit{})
}

func NewCustomResourceService(db *gorm.DB, clusters *ClusterService) *CustomResourceService {
	s := &CustomResourceService{db: db, clusters: clusters, editAllowlist: func() string { return os.Getenv("OPSHUB_CRD_EDIT_ALLOWLIST") }}
	if clusters != nil {
		s.resolveConfig = clusters.GetRESTConfigForUser
		s.candidateNamespaces = clusters.ResourceCandidateNamespaces
	}
	s.clients = func(config *rest.Config) (discovery.DiscoveryInterface, dynamic.Interface, error) {
		d, err := discovery.NewDiscoveryClientForConfig(config)
		if err != nil {
			return nil, nil, err
		}
		client, err := dynamic.NewForConfig(config)
		return d, client, err
	}
	s.createAudit = func(ctx context.Context, audit *model.CustomResourceAudit) error {
		if db == nil {
			return ErrCustomResourceAudit
		}
		return db.WithContext(ctx).Create(audit).Error
	}
	s.finishAudit = func(ctx context.Context, audit *model.CustomResourceAudit) error {
		if db == nil {
			return ErrCustomResourceAudit
		}
		return db.WithContext(ctx).Model(&model.CustomResourceAudit{}).Where("id = ?", audit.ID).Updates(map[string]any{"status": audit.Status, "error_code": audit.ErrorCode, "resource_version_after": audit.ResourceVersionAfter}).Error
	}
	return s
}

type customResourceContextTransport struct {
	ctx  context.Context
	base http.RoundTripper
}

func (t customResourceContextTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return t.base.RoundTrip(request.Clone(t.ctx))
}

func (s *CustomResourceService) connect(ctx context.Context, clusterID, actorID uint) (discovery.DiscoveryInterface, dynamic.Interface, error) {
	if s.resolveConfig == nil || clusterID == 0 || actorID == 0 {
		return nil, nil, ErrClusterAccessDenied
	}
	config, err := s.resolveConfig(ctx, clusterID, actorID)
	if err != nil {
		return nil, nil, err
	}
	copy := rest.CopyConfig(config)
	copy.Timeout = 20 * time.Second
	// Arbitrary custom-object validation warnings can contain submitted values.
	copy.WarningHandler = rest.NoWarnings{}
	previous := copy.WrapTransport
	copy.WrapTransport = func(base http.RoundTripper) http.RoundTripper {
		if previous != nil {
			base = previous(base)
		}
		return customResourceContextTransport{ctx, base}
	}
	return s.clients(copy)
}

// Built-in resources continue to use the existing static resource/YAML policy.
// Discovery may also expose aggregated APIs; those are labelled discovery, never
// claimed to be CRDs unless the caller can read the CRD catalog.
var builtInCustomResourceGroups = map[string]bool{
	"": true, "apps": true, "batch": true, "autoscaling": true, "policy": true,
	"admissionregistration.k8s.io": true, "apiextensions.k8s.io": true, "apiregistration.k8s.io": true,
	"authentication.k8s.io": true, "authorization.k8s.io": true, "certificates.k8s.io": true,
	"coordination.k8s.io": true, "discovery.k8s.io": true, "events.k8s.io": true,
	"flowcontrol.apiserver.k8s.io": true, "internal.apiserver.k8s.io": true, "networking.k8s.io": true,
	"node.k8s.io": true, "rbac.authorization.k8s.io": true, "resource.k8s.io": true, "scheduling.k8s.io": true,
	"storage.k8s.io": true, "storagemigration.k8s.io": true, "metrics.k8s.io": true,
	"custom.metrics.k8s.io": true, "external.metrics.k8s.io": true,
}

func validCustomResourceType(group, version, resource string) bool {
	return !builtInCustomResourceGroups[group] && len(validation.IsDNS1123Subdomain(group)) == 0 && version != "" && len(version) <= 63 && len(validation.IsDNS1123Label(version)) == 0 && len(validation.IsDNS1035Label(resource)) == 0
}

func (s *CustomResourceService) editAllowed(group, resource string) bool {
	if builtInCustomResourceGroups[group] || group == "snapshot.storage.k8s.io" || group == "groupsnapshot.storage.k8s.io" {
		return false
	}
	if group == "gateway.networking.k8s.io" && (resource == "gateways" || resource == "httproutes") {
		return true
	}
	for _, entry := range strings.Split(s.editAllowlist(), ",") {
		parts := strings.Split(strings.TrimSpace(entry), "/")
		if len(parts) == 2 && parts[0] == group && parts[1] == resource {
			return true
		}
	}
	return false
}

func containsCustomVerb(verbs metav1.Verbs, verb string) bool {
	for _, candidate := range verbs {
		if candidate == verb {
			return true
		}
	}
	return false
}

func (s *CustomResourceService) Types(ctx context.Context, clusterID, actorID uint) (*CustomResourceTypes, error) {
	d, client, err := s.connect(ctx, clusterID, actorID)
	if err != nil {
		return nil, err
	}
	groups, resources, discoveryErr := d.ServerGroupsAndResources()
	if discoveryErr != nil && len(resources) == 0 {
		return nil, discoveryErr
	}
	view := &CustomResourceTypes{Items: []CustomResourceType{}, Warnings: []string{}, Partial: discoveryErr != nil}
	if discoveryErr != nil {
		view.Warnings = append(view.Warnings, "部分 API 发现失败，仅显示当前可发现的资源类型")
	}
	preferred := map[string]string{}
	for _, group := range groups {
		preferred[group.Name] = group.PreferredVersion.Version
	}
	definitions := map[string]bool{}
	crds, crdErr := client.Resource(schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}).List(ctx, metav1.ListOptions{Limit: 500})
	if crdErr == nil {
		for _, crd := range crds.Items {
			definitions[crd.GetName()] = true
		}
		if crds.GetContinue() != "" {
			view.Warnings = append(view.Warnings, "CRD 目录较大，部分类型仅按 API 发现显示来源")
		}
	} else {
		view.Warnings = append(view.Warnings, "CRD 目录不可读取，类型来源按 API 发现显示")
	}
	for _, list := range resources {
		if list == nil {
			continue
		}
		gv, err := schema.ParseGroupVersion(list.GroupVersion)
		if err != nil || builtInCustomResourceGroups[gv.Group] {
			continue
		}
		for _, resource := range list.APIResources {
			if !validCustomResourceType(gv.Group, gv.Version, resource.Name) || resource.Kind == "" || !containsCustomVerb(resource.Verbs, "get") || !containsCustomVerb(resource.Verbs, "list") {
				continue
			}
			source := "discovery"
			if definitions[resource.Name+"."+gv.Group] {
				source = "crd"
			}
			view.Items = append(view.Items, CustomResourceType{APIGroup: gv.Group, Version: gv.Version, Resource: resource.Name, Kind: resource.Kind, Namespaced: resource.Namespaced, PreferredVersion: preferred[gv.Group], Editable: s.editAllowed(gv.Group, resource.Name) && containsCustomVerb(resource.Verbs, "patch"), Source: source})
			if len(view.Items) >= 2000 {
				view.Partial = true
				view.Warnings = append(view.Warnings, "资源类型超过显示上限，请缩小使用范围")
				break
			}
		}
		if len(view.Items) >= 2000 {
			break
		}
	}
	sort.Slice(view.Items, func(i, j int) bool {
		a, b := view.Items[i], view.Items[j]
		return strings.Join([]string{a.APIGroup, a.Resource, a.Version}, "/") < strings.Join([]string{b.APIGroup, b.Resource, b.Version}, "/")
	})
	return view, nil
}

func (s *CustomResourceService) descriptor(d discovery.DiscoveryInterface, target model.ResourceRef, edit bool) (CustomResourceType, error) {
	if !validCustomResourceType(target.APIGroup, target.Version, target.Resource) {
		return CustomResourceType{}, ErrCustomResourceInvalid
	}
	list, err := d.ServerResourcesForGroupVersion(target.APIGroup + "/" + target.Version)
	if err != nil {
		return CustomResourceType{}, err
	}
	if list == nil {
		return CustomResourceType{}, ErrCustomResourceNotServed
	}
	for _, resource := range list.APIResources {
		if resource.Name != target.Resource {
			continue
		}
		if target.Kind != "" && target.Kind != resource.Kind {
			return CustomResourceType{}, ErrCustomResourceInvalid
		}
		if resource.Namespaced && (target.Namespace == "" || len(validation.IsDNS1123Label(target.Namespace)) > 0) || !resource.Namespaced && target.Namespace != "" {
			return CustomResourceType{}, ErrCustomResourceInvalid
		}
		if edit && (!s.editAllowed(target.APIGroup, target.Resource) || !containsCustomVerb(resource.Verbs, "patch")) {
			return CustomResourceType{}, ErrCustomResourceReadOnly
		}
		return CustomResourceType{APIGroup: target.APIGroup, Version: target.Version, Resource: resource.Name, Kind: resource.Kind, Namespaced: resource.Namespaced, Editable: s.editAllowed(target.APIGroup, resource.Name) && containsCustomVerb(resource.Verbs, "patch"), Source: "discovery"}, nil
	}
	return CustomResourceType{}, ErrCustomResourceNotServed
}

func customResourceAPI(client dynamic.Interface, target model.ResourceRef, desc CustomResourceType) dynamic.ResourceInterface {
	api := client.Resource(schema.GroupVersionResource{Group: target.APIGroup, Version: target.Version, Resource: target.Resource})
	if desc.Namespaced {
		return api.Namespace(target.Namespace)
	}
	return api
}

func (s *CustomResourceService) List(ctx context.Context, actorID uint, target model.ResourceRef, continuation string) (*CustomResourceList, error) {
	if len(continuation) > 4096 {
		return nil, ErrCustomResourceInvalid
	}
	d, client, err := s.connect(ctx, target.ClusterID, actorID)
	if err != nil {
		return nil, err
	}
	desc, err := s.descriptor(d, target, false)
	if err != nil {
		return nil, err
	}
	list, err := customResourceAPI(client, target, desc).List(ctx, metav1.ListOptions{Limit: 100, Continue: continuation})
	if err != nil {
		return nil, err
	}
	view := &CustomResourceList{Items: []CustomResourceView{}, Continue: list.GetContinue(), Partial: list.GetContinue() != ""}
	for _, object := range list.Items {
		view.Items = append(view.Items, projectCustomResource(target.ClusterID, desc, &object))
	}
	return view, nil
}

func (s *CustomResourceService) Get(ctx context.Context, actorID uint, target model.ResourceRef) (*CustomResourceView, error) {
	_, _, desc, live, err := s.read(ctx, actorID, target, false)
	if err != nil {
		return nil, err
	}
	view := projectCustomResource(target.ClusterID, desc, live)
	return &view, nil
}

func (s *CustomResourceService) read(ctx context.Context, actorID uint, target model.ResourceRef, edit bool) (discovery.DiscoveryInterface, dynamic.Interface, CustomResourceType, *unstructured.Unstructured, error) {
	if target.Name == "" || len(validation.IsDNS1123Subdomain(target.Name)) > 0 || target.UID == "" {
		return nil, nil, CustomResourceType{}, nil, ErrCustomResourceInvalid
	}
	d, client, err := s.connect(ctx, target.ClusterID, actorID)
	if err != nil {
		return nil, nil, CustomResourceType{}, nil, err
	}
	desc, err := s.descriptor(d, target, edit)
	if err != nil {
		return nil, nil, desc, nil, err
	}
	live, err := customResourceAPI(client, target, desc).Get(ctx, target.Name, metav1.GetOptions{})
	if err != nil {
		return nil, nil, desc, nil, err
	}
	if string(live.GetUID()) != target.UID {
		return nil, nil, desc, nil, ErrCustomResourceConflict
	}
	return d, client, desc, live, nil
}

func projectCustomResource(clusterID uint, desc CustomResourceType, live *unstructured.Unstructured) CustomResourceView {
	view := CustomResourceView{Ref: model.ResourceRef{ClusterID: clusterID, APIGroup: desc.APIGroup, Version: desc.Version, Resource: desc.Resource, Kind: desc.Kind, Namespace: live.GetNamespace(), Name: live.GetName(), UID: string(live.GetUID()), ResourceVersion: live.GetResourceVersion()}, Generation: live.GetGeneration(), Conditions: []CustomResourceCondition{}, ControllerStatus: "Unknown", Editable: desc.Editable}
	if created := live.GetCreationTimestamp(); !created.IsZero() {
		view.CreatedAt = created.UTC().Format(time.RFC3339)
	}
	appendConditions := func(path []string, scope string) {
		conditions, _, _ := unstructured.NestedSlice(live.Object, path...)
		for _, raw := range conditions {
			if condition, ok := raw.(map[string]interface{}); ok {
				if projected, ok := projectCustomCondition(condition, scope, view.Generation); ok {
					view.Conditions = append(view.Conditions, projected)
				}
			}
		}
	}
	appendConditions([]string{"status", "conditions"}, "resource")
	incompleteControllerStatus := false
	if desc.APIGroup == "gateway.networking.k8s.io" {
		collection, scope := "parents", "parent"
		if desc.Resource == "gateways" {
			collection, scope = "listeners", "listener"
		}
		entries, _, _ := unstructured.NestedSlice(live.Object, "status", collection)
		incompleteControllerStatus = gatewayMissingObservedEntries(desc, live, entries)
		for i, raw := range entries {
			entry, ok := raw.(map[string]interface{})
			if !ok {
				incompleteControllerStatus = true
				continue
			}
			conditions, _, _ := unstructured.NestedSlice(entry, "conditions")
			if len(conditions) == 0 {
				incompleteControllerStatus = true
			}
			for _, rawCondition := range conditions {
				condition, ok := rawCondition.(map[string]interface{})
				if !ok {
					continue
				}
				if projected, ok := projectCustomCondition(condition, scope+"["+strconv.Itoa(i)+"]", view.Generation); ok {
					view.Conditions = append(view.Conditions, projected)
				}
			}
		}
	}
	view.ControllerStatus = customControllerStatus(desc, view.Conditions)
	if incompleteControllerStatus && view.ControllerStatus != "NotReady" {
		view.ControllerStatus = "Pending"
	}
	if len(view.Conditions) > 100 {
		view.Conditions = view.Conditions[:100]
		view.ConditionsTruncated = true
	}
	return view
}

// Compare desired attachment/listener identities internally; do not expose the
// referenced gateway names or namespaces in the public projection.
func gatewayMissingObservedEntries(desc CustomResourceType, live *unstructured.Unstructured, entries []interface{}) bool {
	field := "parentRefs"
	if desc.Resource == "gateways" {
		field = "listeners"
	}
	desired, _, _ := unstructured.NestedSlice(live.Object, "spec", field)
	if len(desired) == 0 || len(entries) == 0 {
		return true
	}
	key := func(raw map[string]interface{}) string {
		if desc.Resource == "gateways" {
			name, _ := raw["name"].(string)
			return name
		}
		copy := map[string]interface{}{}
		for _, field := range []string{"group", "kind", "namespace", "name", "sectionName", "port"} {
			if value, exists := raw[field]; exists {
				copy[field] = value
			}
		}
		if _, exists := copy["group"]; !exists {
			copy["group"] = "gateway.networking.k8s.io"
		}
		if _, exists := copy["kind"]; !exists {
			copy["kind"] = "Gateway"
		}
		if _, exists := copy["namespace"]; !exists {
			copy["namespace"] = live.GetNamespace()
		}
		return operationDigest(copy)
	}
	observed := map[string]bool{}
	for _, raw := range entries {
		entry, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		if desc.Resource == "httproutes" {
			entry, ok = entry["parentRef"].(map[string]interface{})
			if !ok {
				continue
			}
		}
		observed[key(entry)] = true
	}
	for _, raw := range desired {
		entry, ok := raw.(map[string]interface{})
		if !ok || !observed[key(entry)] {
			return true
		}
	}
	return false
}

func projectCustomCondition(raw map[string]interface{}, scope string, generation int64) (CustomResourceCondition, bool) {
	condition := CustomResourceCondition{Scope: scope}
	condition.Type, _ = raw["type"].(string)
	condition.Status, _ = raw["status"].(string)
	condition.Reason, _ = raw["reason"].(string)
	if condition.Type == "" || len(condition.Type) > 128 || (condition.Status != "True" && condition.Status != "False" && condition.Status != "Unknown") {
		return condition, false
	}
	if len(condition.Reason) > 128 || strings.ContainsAny(condition.Reason, "\r\n\t ") {
		condition.Reason = ""
	}
	condition.ObservedGeneration, _, _ = unstructured.NestedInt64(raw, "observedGeneration")
	condition.LastTransitionTime, _ = raw["lastTransitionTime"].(string)
	if _, err := time.Parse(time.RFC3339, condition.LastTransitionTime); err != nil {
		condition.LastTransitionTime = ""
	}
	condition.Current = condition.ObservedGeneration >= generation && condition.ObservedGeneration > 0
	return condition, true
}

func customControllerStatus(desc CustomResourceType, conditions []CustomResourceCondition) string {
	if len(conditions) == 0 {
		return "Unknown"
	}
	if desc.APIGroup != "gateway.networking.k8s.io" {
		return "Reported"
	}
	scopes := map[string]map[string]CustomResourceCondition{}
	for _, condition := range conditions {
		if scopes[condition.Scope] == nil {
			scopes[condition.Scope] = map[string]CustomResourceCondition{}
		}
		scopes[condition.Scope][condition.Type] = condition
	}
	check := func(scope string, types []string) string {
		for _, name := range types {
			condition, ok := scopes[scope][name]
			if !ok || !condition.Current {
				return "Pending"
			}
			if condition.Status == "False" {
				return "NotReady"
			}
			if condition.Status != "True" {
				return "Pending"
			}
		}
		return "ConditionsTrue"
	}
	if desc.Resource == "gateways" {
		if result := check("resource", []string{"Accepted", "Programmed"}); result != "ConditionsTrue" {
			return result
		}
	}
	prefix := "parent["
	required := []string{"Accepted", "ResolvedRefs"}
	if desc.Resource == "gateways" {
		prefix = "listener["
		required = []string{"Accepted", "ResolvedRefs", "Programmed"}
	}
	found := false
	for scope := range scopes {
		if strings.HasPrefix(scope, prefix) {
			found = true
			if result := check(scope, required); result != "ConditionsTrue" {
				return result
			}
		}
	}
	if !found {
		return "Pending"
	}
	return "ConditionsTrue"
}
