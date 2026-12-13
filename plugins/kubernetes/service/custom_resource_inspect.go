package service

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/yaml"
)

const customResourceYAMLRedacted = "<redacted>"

var sensitiveCustomFieldTokens = []string{
	"password",
	"passwd",
	"secret",
	"token",
	"apikey",
	"api_key",
	"api-key",
	"privatekey",
	"private_key",
	"private-key",
	"credential",
	"accesskey",
	"access_key",
	"secretkey",
	"secret_key",
	"kubeconfig",
	"tls.key",
	"ca.key",
}

type CustomResourceOwner struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	UID  string `json:"uid"`
}

type CustomResourceEvent struct {
	Type     string `json:"type"`
	Reason   string `json:"reason"`
	Message  string `json:"message"`
	Count    int32  `json:"count"`
	LastSeen string `json:"lastSeen,omitempty"`
}

type CustomResourceInspectView struct {
	CustomResourceView
	Labels        map[string]string     `json:"labels,omitempty"`
	Owners        []CustomResourceOwner `json:"owners,omitempty"`
	Events        []CustomResourceEvent `json:"events"`
	EventsWarning string                `json:"eventsWarning,omitempty"`
	YAML          string                `json:"yaml,omitempty"`
	YAMLRedacted  bool                  `json:"yamlRedacted,omitempty"`
}

func (s *CustomResourceService) descriptorAllowAllNamespaces(d discovery.DiscoveryInterface, target model.ResourceRef) (CustomResourceType, error) {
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
		if !containsCustomVerb(resource.Verbs, "get") || !containsCustomVerb(resource.Verbs, "list") {
			return CustomResourceType{}, ErrClusterAccessDenied
		}
		return CustomResourceType{
			APIGroup:   target.APIGroup,
			Version:    target.Version,
			Resource:   resource.Name,
			Kind:       resource.Kind,
			Namespaced: resource.Namespaced,
			Editable:   s.editAllowed(target.APIGroup, resource.Name) && containsCustomVerb(resource.Verbs, "patch"),
			Source:     "discovery",
		}, nil
	}
	return CustomResourceType{}, ErrCustomResourceNotServed
}

func filterCustomResourceItems(items []CustomResourceView, keyword string) []CustomResourceView {
	q := strings.ToLower(strings.TrimSpace(keyword))
	if q == "" {
		return items
	}
	out := make([]CustomResourceView, 0, len(items))
	for _, item := range items {
		if strings.Contains(strings.ToLower(item.Ref.Name), q) ||
			strings.Contains(strings.ToLower(item.Ref.Namespace), q) ||
			strings.Contains(strings.ToLower(item.ControllerStatus), q) {
			out = append(out, item)
		}
	}
	return out
}

func (s *CustomResourceService) ListScope(ctx context.Context, actorID uint, target model.ResourceRef, continuation string, allNamespaces bool, keyword string) (*CustomResourceList, error) {
	if !allNamespaces || strings.TrimSpace(target.Namespace) != "" {
		list, err := s.List(ctx, actorID, target, continuation)
		if err != nil {
			return nil, err
		}
		list.Items = filterCustomResourceItems(list.Items, keyword)
		return list, nil
	}
	if len(continuation) > 4096 {
		return nil, ErrCustomResourceInvalid
	}
	d, client, err := s.connect(ctx, target.ClusterID, actorID)
	if err != nil {
		return nil, err
	}
	desc, err := s.descriptorAllowAllNamespaces(d, target)
	if err != nil {
		return nil, err
	}
	gvr := schema.GroupVersionResource{Group: desc.APIGroup, Version: desc.Version, Resource: desc.Resource}
	var resourceClient dynamic.ResourceInterface = client.Resource(gvr)
	if desc.Namespaced {
		resourceClient = client.Resource(gvr).Namespace("")
	}
	list, err := resourceClient.List(ctx, metav1.ListOptions{Limit: 100, Continue: continuation})
	if err != nil {
		if desc.Namespaced && continuation == "" && (apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err)) && s.candidateNamespaces != nil {
			namespaces, nsErr := s.candidateNamespaces(ctx, target.ClusterID, actorID)
			if nsErr == nil && len(namespaces) > 0 {
				view := &CustomResourceList{Items: []CustomResourceView{}}
				readableAny := false
				for _, ns := range namespaces {
					nsList, listErr := client.Resource(gvr).Namespace(ns).List(ctx, metav1.ListOptions{Limit: 100})
					if listErr != nil {
						view.Partial = true
						continue
					}
					readableAny = true
					if nsList.GetContinue() != "" {
						view.Partial = true
					}
					for i := range nsList.Items {
						if len(view.Items) >= 300 {
							view.Partial = true
							break
						}
						view.Items = append(view.Items, projectCustomResource(target.ClusterID, desc, &nsList.Items[i]))
					}
					if len(view.Items) >= 300 {
						break
					}
				}
				if readableAny {
					sort.Slice(view.Items, func(i, j int) bool {
						return view.Items[i].Ref.Namespace+"/"+view.Items[i].Ref.Name < view.Items[j].Ref.Namespace+"/"+view.Items[j].Ref.Name
					})
					view.Items = filterCustomResourceItems(view.Items, keyword)
					return view, nil
				}
			}
		}
		return nil, err
	}
	view := &CustomResourceList{Items: []CustomResourceView{}, Continue: list.GetContinue(), Partial: list.GetContinue() != ""}
	for i := range list.Items {
		view.Items = append(view.Items, projectCustomResource(target.ClusterID, desc, &list.Items[i]))
	}
	view.Items = filterCustomResourceItems(view.Items, keyword)
	return view, nil
}

func isSensitiveCustomFieldKey(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	if lower == "" {
		return false
	}
	// Do not mask reference pointers like secretName / secretRef / serviceAccountName.
	if strings.HasSuffix(lower, "name") || strings.HasSuffix(lower, "ref") || strings.HasSuffix(lower, "refs") {
		return false
	}
	for _, token := range sensitiveCustomFieldTokens {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func redactSensitiveCustomValue(value interface{}) (interface{}, bool) {
	switch typed := value.(type) {
	case map[string]interface{}:
		redactedAny := false
		out := make(map[string]interface{}, len(typed))
		for k, v := range typed {
			if isSensitiveCustomFieldKey(k) {
				if subMap, isMap := v.(map[string]interface{}); isMap {
					maskedMap := make(map[string]interface{}, len(subMap))
					for subKey := range subMap {
						maskedMap[subKey] = customResourceYAMLRedacted
					}
					out[k] = maskedMap
				} else {
					out[k] = customResourceYAMLRedacted
				}
				redactedAny = true
				continue
			}
			cleaned, subRedacted := redactSensitiveCustomValue(v)
			out[k] = cleaned
			if subRedacted {
				redactedAny = true
			}
		}
		return out, redactedAny
	case []interface{}:
		redactedAny := false
		out := make([]interface{}, len(typed))
		for i, elem := range typed {
			cleaned, subRedacted := redactSensitiveCustomValue(elem)
			out[i] = cleaned
			if subRedacted {
				redactedAny = true
			}
		}
		return out, redactedAny
	default:
		return value, false
	}
}

func buildSanitizedCustomResourceYAML(live *unstructured.Unstructured) (string, bool, error) {
	copyObj := live.DeepCopy()
	if meta, ok := copyObj.Object["metadata"].(map[string]interface{}); ok {
		delete(meta, "managedFields")
		if ann, ok := meta["annotations"].(map[string]interface{}); ok {
			delete(ann, "kubectl.kubernetes.io/last-applied-configuration")
			if len(ann) == 0 {
				delete(meta, "annotations")
			}
		}
	}
	sanitized, redacted := redactSensitiveCustomValue(copyObj.Object)
	raw, err := yaml.Marshal(sanitized)
	if err != nil {
		return "", false, ErrCustomResourceInvalid
	}
	return string(raw), redacted, nil
}

func customEventTimestamp(ev corev1.Event) time.Time {
	if !ev.EventTime.IsZero() {
		return ev.EventTime.Time
	}
	if !ev.LastTimestamp.IsZero() {
		return ev.LastTimestamp.Time
	}
	if !ev.FirstTimestamp.IsZero() {
		return ev.FirstTimestamp.Time
	}
	return ev.CreationTimestamp.Time
}

func (s *CustomResourceService) collectEvents(ctx context.Context, clusterID, actorID uint, desc CustomResourceType, live *unstructured.Unstructured) ([]CustomResourceEvent, string) {
	events := []CustomResourceEvent{}
	if s.resolveConfig == nil {
		return events, ""
	}
	cfg, err := s.resolveConfig(ctx, clusterID, actorID)
	if err != nil || cfg == nil || cfg.Host == "" || strings.Contains(cfg.Host, "example.invalid") {
		return events, ""
	}
	cfgCopy := rest.CopyConfig(cfg)
	cfgCopy.Timeout = 5 * time.Second
	clientset, err := kubernetes.NewForConfig(cfgCopy)
	if err != nil {
		return events, ""
	}
	eventNS := live.GetNamespace()
	if !desc.Namespaced {
		eventNS = "default"
	}
	evCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	list, err := clientset.CoreV1().Events(eventNS).List(evCtx, metav1.ListOptions{
		FieldSelector: "involvedObject.name=" + live.GetName(),
		Limit:         80,
	})
	if err != nil {
		if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
			return events, "当前账号无权读取该范围的 Kubernetes 事件 (events)"
		}
		return events, "事件暂不可读取"
	}
	uid := string(live.GetUID())
	matched := make([]corev1.Event, 0, len(list.Items))
	for _, ev := range list.Items {
		if ev.InvolvedObject.Kind != "" && ev.InvolvedObject.Kind != desc.Kind {
			continue
		}
		if uid != "" && ev.InvolvedObject.UID != "" && string(ev.InvolvedObject.UID) != uid {
			continue
		}
		matched = append(matched, ev)
	}
	sort.Slice(matched, func(i, j int) bool {
		ti, tj := customEventTimestamp(matched[i]), customEventTimestamp(matched[j])
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return matched[i].Type == "Warning" && matched[j].Type != "Warning"
	})
	if len(matched) > 25 {
		matched = matched[:25]
	}
	for _, ev := range matched {
		count := ev.Count
		if count <= 0 && ev.Series != nil {
			count = ev.Series.Count
		}
		if count <= 0 {
			count = 1
		}
		var lastSeen string
		if ts := customEventTimestamp(ev); !ts.IsZero() {
			lastSeen = ts.UTC().Format(time.RFC3339)
		}
		events = append(events, CustomResourceEvent{
			Type:     ev.Type,
			Reason:   ev.Reason,
			Message:  ev.Message,
			Count:    count,
			LastSeen: lastSeen,
		})
	}
	return events, ""
}

func (s *CustomResourceService) Inspect(ctx context.Context, actorID uint, target model.ResourceRef, includeYAML bool) (*CustomResourceInspectView, error) {
	_, _, desc, live, err := s.read(ctx, actorID, target, false)
	if err != nil {
		return nil, err
	}
	baseView := projectCustomResource(target.ClusterID, desc, live)
	owners := make([]CustomResourceOwner, 0, len(live.GetOwnerReferences()))
	for _, owner := range live.GetOwnerReferences() {
		owners = append(owners, CustomResourceOwner{
			Kind: owner.Kind,
			Name: owner.Name,
			UID:  string(owner.UID),
		})
	}
	events, eventsWarning := s.collectEvents(ctx, target.ClusterID, actorID, desc, live)
	out := &CustomResourceInspectView{
		CustomResourceView: baseView,
		Labels:             live.GetLabels(),
		Owners:             owners,
		Events:             events,
		EventsWarning:      eventsWarning,
	}
	if includeYAML {
		yamlText, redacted, yamlErr := buildSanitizedCustomResourceYAML(live)
		if yamlErr != nil {
			return nil, yamlErr
		}
		out.YAML = yamlText
		out.YAMLRedacted = redacted
	}
	return out, nil
}
