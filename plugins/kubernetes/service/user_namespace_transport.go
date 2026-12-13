package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// An all-namespace list is not the same permission as listing individually
// authorized namespaces. This adapter retries only denied GET collections with
// the SAME user identity, never the registered cluster administrator.
type userNamespaceTransport struct {
	base       http.RoundTripper
	check      func(context.Context) error
	namespaces func(context.Context) ([]string, error)
}

// Discovery and cluster-scoped resources must never be rewritten into namespace
// paths. Custom resources continue to use explicit namespaces until their scope
// has been resolved by the existing discovery service.
var namespacedCollectionGroups = map[string]map[string]bool{
	"":                          {"pods": true, "services": true, "endpoints": true, "configmaps": true, "secrets": true, "persistentvolumeclaims": true, "events": true, "serviceaccounts": true, "replicationcontrollers": true, "resourcequotas": true, "limitranges": true},
	"apps":                      {"deployments": true, "statefulsets": true, "daemonsets": true, "replicasets": true, "controllerrevisions": true},
	"batch":                     {"jobs": true, "cronjobs": true},
	"networking.k8s.io":         {"ingresses": true, "networkpolicies": true},
	"autoscaling":               {"horizontalpodautoscalers": true},
	"policy":                    {"poddisruptionbudgets": true},
	"rbac.authorization.k8s.io": {"roles": true, "rolebindings": true},
	"metrics.k8s.io":            {"pods": true},
	"events.k8s.io":             {"events": true},
	"discovery.k8s.io":          {"endpointslices": true},
	"snapshot.storage.k8s.io":   {"volumesnapshots": true},
	"gateway.networking.k8s.io": {"gateways": true, "httproutes": true, "grpcroutes": true, "tcproutes": true, "udproutes": true, "tlsroutes": true, "referencegrants": true},
}

func namespaceCollectionPath(path string) (prefix, resource string, namespaceList bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 3 && parts[0] == "api" {
		if parts[2] == "namespaces" {
			return "/api/" + parts[1], parts[2], true
		}
		if namespacedCollectionGroups[""][parts[2]] {
			return "/api/" + parts[1], parts[2], false
		}
	}
	if len(parts) == 4 && parts[0] == "apis" && namespacedCollectionGroups[parts[1]][parts[3]] {
		return "/apis/" + parts[1] + "/" + parts[2], parts[3], false
	}
	return "", "", false
}

func accessTransportStatus(r *http.Request, code int, message string) *http.Response {
	reason := metav1.StatusReasonForbidden
	if code == http.StatusBadRequest {
		reason = metav1.StatusReasonBadRequest
	}
	if code >= 500 {
		reason = metav1.StatusReasonServiceUnavailable
	}
	data, _ := json.Marshal(metav1.Status{TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}, Status: "Failure", Message: message, Reason: reason, Code: int32(code)})
	return jsonTransportResponse(r, code, data)
}

func jsonTransportResponse(r *http.Request, code int, data []byte) *http.Response {
	return &http.Response{StatusCode: code, Status: strconv.Itoa(code) + " " + http.StatusText(code), Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data)), Request: r}
}

func (t *userNamespaceTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := t.check(r.Context()); err != nil {
		return accessTransportStatus(r, http.StatusForbidden, "当前用户的集群授权已失效"), nil
	}
	prefix, resource, namespaceList := namespaceCollectionPath(r.URL.Path)
	if r.Method != http.MethodGet || prefix == "" {
		return t.base.RoundTrip(r)
	}
	request := r.Clone(r.Context())
	request.Header = r.Header.Clone()
	request.Header.Set("Accept", "application/json")
	response, err := t.base.RoundTrip(request)
	if err != nil || response.StatusCode != http.StatusForbidden {
		return response, err
	}
	namespaces, err := t.namespaces(r.Context())
	if err != nil {
		response.Body.Close()
		return nil, err
	}
	if len(namespaces) == 0 {
		return response, nil
	}
	response.Body.Close()
	if len(namespaces) > 128 {
		return accessTransportStatus(r, http.StatusBadRequest, "授权范围较多，请选择具体命名空间"), nil
	}
	watching := false
	if value := r.URL.Query().Get("watch"); value != "" {
		watching, err = strconv.ParseBool(value)
		if err != nil {
			return accessTransportStatus(r, http.StatusBadRequest, "监听参数无效"), nil
		}
	}
	if watching || r.URL.Query().Get("continue") != "" {
		return accessTransportStatus(r, http.StatusBadRequest, "跨已授权命名空间的监听或分页请求需先选择具体命名空间"), nil
	}
	if namespaceList {
		return t.visibleNamespaces(request, namespaces)
	}
	var merged map[string]json.RawMessage
	items := []json.RawMessage{}
	totalBytes := 0
	succeeded := false
	for _, ns := range namespaces {
		if err := t.check(r.Context()); err != nil {
			return accessTransportStatus(r, http.StatusForbidden, "当前用户的集群授权已失效"), nil
		}
		child := request.Clone(r.Context())
		urlCopy := *request.URL
		child.URL = &urlCopy
		child.URL.Path = prefix + "/namespaces/" + ns + "/" + resource
		child.URL.RawPath = ""
		part, err := t.base.RoundTrip(child)
		if err != nil {
			return nil, err
		}
		if part.StatusCode == http.StatusForbidden || part.StatusCode == http.StatusNotFound {
			part.Body.Close()
			continue
		}
		if part.StatusCode != http.StatusOK {
			return part, nil
		}
		body, err := io.ReadAll(io.LimitReader(part.Body, 32<<20))
		part.Body.Close()
		if err != nil {
			return nil, err
		}
		totalBytes += len(body)
		if totalBytes > 64<<20 {
			return accessTransportStatus(r, http.StatusBadRequest, "查询结果过多，请选择具体命名空间"), nil
		}
		var list map[string]json.RawMessage
		if err = json.Unmarshal(body, &list); err != nil {
			return nil, fmt.Errorf("读取已授权命名空间列表失败: %w", err)
		}
		var metadata metav1.ListMeta
		if err = json.Unmarshal(list["metadata"], &metadata); err != nil {
			return nil, err
		}
		if metadata.Continue != "" {
			return accessTransportStatus(r, http.StatusBadRequest, "结果需要分页，请选择具体命名空间继续查询"), nil
		}
		var entries []json.RawMessage
		if err = json.Unmarshal(list["items"], &entries); err != nil {
			return nil, err
		}
		if merged == nil {
			merged = list
		}
		succeeded = true
		items = append(items, entries...)
		if len(items) > 100000 {
			return accessTransportStatus(r, http.StatusBadRequest, "查询结果过多，请选择具体命名空间"), nil
		}
	}
	if !succeeded {
		return accessTransportStatus(r, http.StatusForbidden, "当前用户无此资源的读取权限"), nil
	}
	merged["items"], _ = json.Marshal(items)
	merged["metadata"] = json.RawMessage(`{}`) // There is no combined resourceVersion across namespace snapshots.
	body, err := json.Marshal(merged)
	if err != nil {
		return nil, err
	}
	return jsonTransportResponse(r, http.StatusOK, body), nil
}

func (t *userNamespaceTransport) visibleNamespaces(r *http.Request, names []string) (*http.Response, error) {
	items := []corev1.Namespace{}
	for _, ns := range names {
		if err := t.check(r.Context()); err != nil {
			return accessTransportStatus(r, http.StatusForbidden, "当前用户的集群授权已失效"), nil
		}
		// The SA may lack get/list Namespace while having access to namespaced
		// resources. Return only the name, after a live self-permission review.
		review := authorizationv1.SelfSubjectRulesReview{TypeMeta: metav1.TypeMeta{APIVersion: "authorization.k8s.io/v1", Kind: "SelfSubjectRulesReview"}, Spec: authorizationv1.SelfSubjectRulesReviewSpec{Namespace: ns}}
		payload, _ := json.Marshal(review)
		child := r.Clone(r.Context())
		urlCopy := *r.URL
		child.URL = &urlCopy
		child.Method = http.MethodPost
		child.URL.Path = "/apis/authorization.k8s.io/v1/selfsubjectrulesreviews"
		child.URL.RawPath = ""
		child.URL.RawQuery = ""
		child.Header = r.Header.Clone()
		child.Header.Set("Content-Type", "application/json")
		child.Body = io.NopCloser(bytes.NewReader(payload))
		child.ContentLength = int64(len(payload))
		child.GetBody = nil
		response, err := t.base.RoundTrip(child)
		if err != nil {
			return nil, err
		}
		if response.StatusCode != http.StatusCreated && response.StatusCode != http.StatusOK {
			return response, nil
		}
		err = json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&review)
		response.Body.Close()
		if err != nil {
			return nil, err
		}
		if review.Status.Incomplete || review.Status.EvaluationError != "" {
			return accessTransportStatus(r, http.StatusServiceUnavailable, "无法确认当前命名空间访问权限，请重试"), nil
		}
		visible := false
		for _, rule := range review.Status.ResourceRules {
			for group, resources := range namespacedCollectionGroups {
				for resource := range resources {
					rules := []rbacv1.PolicyRule{{APIGroups: rule.APIGroups, Verbs: rule.Verbs, Resources: rule.Resources, ResourceNames: rule.ResourceNames}}
					if policyRulesAllow(rules, "list", group, resource, "") {
						visible = true
						break
					}
				}
				if visible {
					break
				}
			}
			if visible {
				break
			}
		}
		if visible {
			items = append(items, corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns}})
		}
	}
	body, _ := json.Marshal(corev1.NamespaceList{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "NamespaceList"}, Items: items})
	return jsonTransportResponse(r, http.StatusOK, body), nil
}
