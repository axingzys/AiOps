package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	authorizationv1 "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

type searchResourceType struct {
	Kind       string
	GVR        schema.GroupVersionResource
	Namespaced bool
	Streamable bool
}

// Keep indices 0..7 in original order for backwards compatibility with existing unit tests.
var searchResourceTypes = []searchResourceType{
	{"Job", schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "jobs"}, true, true},
	{"CronJob", schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "cronjobs"}, true, true},
	{"Pod", schema.GroupVersionResource{Version: "v1", Resource: "pods"}, true, true},
	{"Deployment", schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}, true, true},
	{"StatefulSet", schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "statefulsets"}, true, true},
	{"DaemonSet", schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "daemonsets"}, true, true},
	{"Service", schema.GroupVersionResource{Version: "v1", Resource: "services"}, true, true},
	{"Ingress", schema.GroupVersionResource{Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"}, true, true},
	{"ConfigMap", schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}, true, true},
	{"Secret", schema.GroupVersionResource{Version: "v1", Resource: "secrets"}, true, false},
	{"PersistentVolumeClaim", schema.GroupVersionResource{Version: "v1", Resource: "persistentvolumeclaims"}, true, true},
	{"PersistentVolume", schema.GroupVersionResource{Version: "v1", Resource: "persistentvolumes"}, false, false},
	{"StorageClass", schema.GroupVersionResource{Group: "storage.k8s.io", Version: "v1", Resource: "storageclasses"}, false, false},
	{"HorizontalPodAutoscaler", schema.GroupVersionResource{Group: "autoscaling", Version: "v1", Resource: "horizontalpodautoscalers"}, true, true},
	{"PodDisruptionBudget", schema.GroupVersionResource{Group: "policy", Version: "v1", Resource: "poddisruptionbudgets"}, true, true},
	{"NetworkPolicy", schema.GroupVersionResource{Group: "networking.k8s.io", Version: "v1", Resource: "networkpolicies"}, true, true},
	{"ServiceAccount", schema.GroupVersionResource{Version: "v1", Resource: "serviceaccounts"}, true, true},
	{"Node", schema.GroupVersionResource{Version: "v1", Resource: "nodes"}, false, false},
	{"Namespace", schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}, false, false},
}

func findSearchResourceType(kind string) (searchResourceType, bool) {
	for _, entry := range searchResourceTypes {
		if entry.Kind == kind {
			return entry, true
		}
	}
	return searchResourceType{}, false
}

type resourceSearchItem struct {
	Ref        model.ResourceRef `json:"ref"`
	Status     string            `json:"status"`
	Health     string            `json:"health"`
	Summary    string            `json:"summary,omitempty"`
	CreatedAt  *time.Time        `json:"createdAt,omitempty"`
	ObservedAt time.Time         `json:"observedAt"`
}

type resourceSearchStatus struct {
	ClusterID  uint      `json:"clusterId"`
	Status     string    `json:"status"`
	Message    string    `json:"message"`
	ObservedAt time.Time `json:"observedAt"`
}

type resourceSearchCounts struct {
	Healthy  int `json:"healthy"`
	Warning  int `json:"warning"`
	Abnormal int `json:"abnormal"`
}

type resourceSearchScope struct {
	ClusterID  uint
	GVR        schema.GroupVersionResource
	Namespace  string
	Namespaced bool
}

type resourceSearchSnapshot struct {
	UserID    uint
	Filter    string
	Items     []resourceSearchItem
	Counts    resourceSearchCounts
	Statuses  []resourceSearchStatus
	Scopes    []resourceSearchScope
	CreatedAt time.Time
}

type resourceSearchHandler struct {
	configForUser func(context.Context, uint, uint) (*rest.Config, error)
	clusters      *service.ClusterService
	mu            sync.Mutex
	snapshots     map[string]*resourceSearchSnapshot
}

func (h *resourceSearchHandler) restConfig(ctx context.Context, clusterID, userID uint) (*rest.Config, error) {
	if h.configForUser != nil {
		return h.configForUser(ctx, clusterID, userID)
	}
	return h.clusters.GetRESTConfigForUser(ctx, clusterID, userID)
}

func registerResourceSearchRoutes(group *gin.RouterGroup, clusters *service.ClusterService) {
	h := &resourceSearchHandler{clusters: clusters, snapshots: map[string]*resourceSearchSnapshot{}}
	group.GET("/resources/search", h.Search)
	group.GET("/clusters/:id/resources/inspect", h.Inspect)
}

func resourceSearchFilter(c *gin.Context) string {
	values := c.Request.URL.Query()
	values.Del("cursor")
	values.Del("limit")
	digest := sha256.Sum256([]byte(values.Encode()))
	return hex.EncodeToString(digest[:])
}

func compactImageName(image string) string {
	trimmed := strings.TrimSpace(image)
	if trimmed == "" {
		return ""
	}
	if at := strings.Index(trimmed, "@sha256:"); at > 0 {
		trimmed = trimmed[:at]
	}
	parts := strings.Split(trimmed, "/")
	if len(parts) > 2 {
		return strings.Join(parts[len(parts)-2:], "/")
	}
	return trimmed
}

func extractTemplatePrimaryImage(obj map[string]interface{}) string {
	containers, _, _ := unstructured.NestedSlice(obj, "spec", "template", "spec", "containers")
	if len(containers) == 0 {
		containers, _, _ = unstructured.NestedSlice(obj, "spec", "jobTemplate", "spec", "template", "spec", "containers")
	}
	if len(containers) == 0 {
		return ""
	}
	first, ok := containers[0].(map[string]interface{})
	if !ok {
		return ""
	}
	image, _ := first["image"].(string)
	short := compactImageName(image)
	if short == "" {
		return ""
	}
	if len(containers) > 1 {
		return fmt.Sprintf("%s +%d", short, len(containers)-1)
	}
	return short
}

func joinSummaryParts(parts ...string) string {
	filtered := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			filtered = append(filtered, trimmed)
		}
	}
	return strings.Join(filtered, " · ")
}

func summarizePodStatus(obj unstructured.Unstructured) (string, string, string) {
	phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
	podIP, _, _ := unstructured.NestedString(obj.Object, "status", "podIP")
	nodeName, _, _ := unstructured.NestedString(obj.Object, "spec", "nodeName")

	initStatuses, _, _ := unstructured.NestedSlice(obj.Object, "status", "initContainerStatuses")
	containerStatuses, _, _ := unstructured.NestedSlice(obj.Object, "status", "containerStatuses")

	var abnormalReason string
	var restarts int64
	var readyCount, totalCount int

	checkFailureReason := func(raw interface{}, isInit bool) {
		entry, ok := raw.(map[string]interface{})
		if !ok {
			return
		}
		if rc, ok, _ := unstructured.NestedInt64(entry, "restartCount"); ok {
			restarts += rc
		}
		if !isInit {
			totalCount++
			if rdy, _, _ := unstructured.NestedBool(entry, "ready"); rdy {
				readyCount++
			}
		}
		if reason, _, _ := unstructured.NestedString(entry, "state", "waiting", "reason"); reason != "" {
			switch reason {
			case "CrashLoopBackOff", "ImagePullBackOff", "ErrImagePull", "CreateContainerConfigError", "CreateContainerError", "InvalidImageName", "RunContainerError":
				if abnormalReason == "" {
					abnormalReason = reason
				}
			}
		}
		if reason, _, _ := unstructured.NestedString(entry, "state", "terminated", "reason"); reason != "" {
			exitCode, _, _ := unstructured.NestedInt64(entry, "state", "terminated", "exitCode")
			if exitCode != 0 && abnormalReason == "" {
				abnormalReason = reason
			}
		}
	}

	for _, item := range initStatuses {
		checkFailureReason(item, true)
	}
	for _, item := range containerStatuses {
		checkFailureReason(item, false)
	}

	var containerPart, restartPart string
	if totalCount > 0 {
		containerPart = fmt.Sprintf("容器 %d/%d", readyCount, totalCount)
	}
	if restarts > 0 {
		restartPart = fmt.Sprintf("重启 %d", restarts)
	}
	summary := joinSummaryParts(podIP, nodeName, containerPart, restartPart)

	if obj.GetDeletionTimestamp() != nil {
		return "Terminating", "warning", summary
	}
	if abnormalReason != "" {
		return abnormalReason, "abnormal", summary
	}

	switch phase {
	case "Failed", "Unknown":
		reason, _, _ := unstructured.NestedString(obj.Object, "status", "reason")
		if reason != "" {
			return reason, "abnormal", summary
		}
		return phase, "abnormal", summary
	case "Pending":
		conditions, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
		for _, raw := range conditions {
			cond, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			cType, _ := cond["type"].(string)
			cStatus, _ := cond["status"].(string)
			cReason, _ := cond["reason"].(string)
			if cType == "PodScheduled" && cStatus == "False" && cReason != "" {
				return "Pending (" + cReason + ")", "warning", summary
			}
		}
		return "Pending", "warning", summary
	case "Succeeded":
		return "Succeeded", "neutral", summary
	case "Running":
		if totalCount > 0 && readyCount < totalCount {
			return fmt.Sprintf("Running (%d/%d)", readyCount, totalCount), "warning", summary
		}
		return "Running", "healthy", summary
	default:
		if phase == "" {
			return "Observed", "neutral", summary
		}
		return phase, "neutral", summary
	}
}

func summarizeSearchObject(kind string, obj unstructured.Unstructured) (status string, health string, summary string) {
	switch kind {
	case "Pod":
		return summarizePodStatus(obj)
	case "Deployment", "StatefulSet":
		ready, _, _ := unstructured.NestedInt64(obj.Object, "status", "readyReplicas")
		desired, found, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas")
		image := extractTemplatePrimaryImage(obj.Object)
		if !found {
			return "Observed", "neutral", image
		}
		status = fmt.Sprintf("%d/%d Ready", ready, desired)
		switch {
		case desired == 0:
			health = "neutral"
		case ready == 0:
			health = "abnormal"
		case ready < desired:
			health = "warning"
		default:
			health = "healthy"
		}
		return status, health, image
	case "DaemonSet":
		ready, _, _ := unstructured.NestedInt64(obj.Object, "status", "numberReady")
		desired, found, _ := unstructured.NestedInt64(obj.Object, "status", "desiredNumberScheduled")
		image := extractTemplatePrimaryImage(obj.Object)
		if !found {
			return "Observed", "neutral", image
		}
		status = fmt.Sprintf("%d/%d Ready", ready, desired)
		switch {
		case desired == 0:
			health = "neutral"
		case ready == 0:
			health = "abnormal"
		case ready < desired:
			health = "warning"
		default:
			health = "healthy"
		}
		return status, health, image
	case "Job":
		succeeded, _, _ := unstructured.NestedInt64(obj.Object, "status", "succeeded")
		failed, _, _ := unstructured.NestedInt64(obj.Object, "status", "failed")
		active, _, _ := unstructured.NestedInt64(obj.Object, "status", "active")
		completions, found, _ := unstructured.NestedInt64(obj.Object, "spec", "completions")
		if !found || completions <= 0 {
			completions = 1
		}
		image := extractTemplatePrimaryImage(obj.Object)
		switch {
		case succeeded >= completions:
			return fmt.Sprintf("%d/%d Complete", succeeded, completions), "healthy", image
		case failed > 0 && active == 0:
			return fmt.Sprintf("Failed (%d)", failed), "abnormal", image
		case active > 0:
			return fmt.Sprintf("Running (%d)", active), "warning", image
		default:
			return fmt.Sprintf("%d/%d Complete", succeeded, completions), "neutral", image
		}
	case "CronJob":
		suspend, _, _ := unstructured.NestedBool(obj.Object, "spec", "suspend")
		schedule, _, _ := unstructured.NestedString(obj.Object, "spec", "schedule")
		activeList, _, _ := unstructured.NestedSlice(obj.Object, "status", "active")
		activePart := ""
		if len(activeList) > 0 {
			activePart = fmt.Sprintf("活跃任务 %d", len(activeList))
		}
		if suspend {
			return "Suspended", "neutral", joinSummaryParts(schedule, activePart)
		}
		return "Active", "healthy", joinSummaryParts(schedule, activePart)
	case "Service":
		svcType, _, _ := unstructured.NestedString(obj.Object, "spec", "type")
		if svcType == "" {
			svcType = "ClusterIP"
		}
		clusterIP, _, _ := unstructured.NestedString(obj.Object, "spec", "clusterIP")
		portsSlice, _, _ := unstructured.NestedSlice(obj.Object, "spec", "ports")
		portLabels := []string{}
		for i, raw := range portsSlice {
			if i >= 3 {
				portLabels = append(portLabels, fmt.Sprintf("+%d", len(portsSlice)-3))
				break
			}
			p, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			port, _, _ := unstructured.NestedInt64(p, "port")
			proto, _, _ := unstructured.NestedString(p, "protocol")
			if proto == "" {
				proto = "TCP"
			}
			nodePort, hasNodePort, _ := unstructured.NestedInt64(p, "nodePort")
			if hasNodePort && nodePort > 0 {
				portLabels = append(portLabels, fmt.Sprintf("%d:%d/%s", port, nodePort, proto))
			} else if port > 0 {
				portLabels = append(portLabels, fmt.Sprintf("%d/%s", port, proto))
			}
		}
		return svcType, "healthy", joinSummaryParts(clusterIP, strings.Join(portLabels, ", "))
	case "Ingress":
		className, _, _ := unstructured.NestedString(obj.Object, "spec", "ingressClassName")
		rules, _, _ := unstructured.NestedSlice(obj.Object, "spec", "rules")
		hosts := []string{}
		backends := []string{}
		seenBackend := map[string]bool{}
		for _, raw := range rules {
			r, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			if host, _ := r["host"].(string); host != "" && len(hosts) < 2 {
				hosts = append(hosts, host)
			}
			paths, _, _ := unstructured.NestedSlice(r, "http", "paths")
			for _, pRaw := range paths {
				p, ok := pRaw.(map[string]interface{})
				if !ok {
					continue
				}
				svcName, _, _ := unstructured.NestedString(p, "backend", "service", "name")
				if svcName != "" && !seenBackend[svcName] && len(backends) < 2 {
					seenBackend[svcName] = true
					backends = append(backends, svcName)
				}
			}
		}
		hostSummary := strings.Join(hosts, ", ")
		if len(rules) > 2 && len(hosts) == 2 {
			hostSummary += fmt.Sprintf(" +%d", len(rules)-2)
		}
		routePart := hostSummary
		if len(backends) > 0 {
			if routePart != "" {
				routePart += " -> " + strings.Join(backends, ", ")
			} else {
				routePart = "-> " + strings.Join(backends, ", ")
			}
		}
		lbList, _, _ := unstructured.NestedSlice(obj.Object, "status", "loadBalancer", "ingress")
		if len(lbList) > 0 || len(rules) > 0 {
			return "Ready", "healthy", joinSummaryParts(className, routePart)
		}
		return "Pending", "warning", joinSummaryParts(className, routePart)
	case "ConfigMap":
		dataMap, _, _ := unstructured.NestedMap(obj.Object, "data")
		binMap, _, _ := unstructured.NestedMap(obj.Object, "binaryData")
		return "Active", "neutral", fmt.Sprintf("%d 项配置", len(dataMap)+len(binMap))
	case "Secret":
		// Never include Secret key names, values, or annotations in search responses.
		secretType, _, _ := unstructured.NestedString(obj.Object, "type")
		if secretType == "" {
			secretType = "Opaque"
		}
		dataMap, _, _ := unstructured.NestedMap(obj.Object, "data")
		return "Active", "neutral", fmt.Sprintf("%s · %d 项密钥", secretType, len(dataMap))
	case "PersistentVolumeClaim":
		phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
		if phase == "" {
			phase = "Pending"
		}
		capacity, _, _ := unstructured.NestedString(obj.Object, "status", "capacity", "storage")
		if capacity == "" {
			capacity, _, _ = unstructured.NestedString(obj.Object, "spec", "resources", "requests", "storage")
		}
		sc, _, _ := unstructured.NestedString(obj.Object, "spec", "storageClassName")
		switch phase {
		case "Bound":
			health = "healthy"
		case "Pending":
			health = "warning"
		default:
			health = "abnormal"
		}
		return phase, health, joinSummaryParts(capacity, sc)
	case "PersistentVolume":
		phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
		if phase == "" {
			phase = "Available"
		}
		capacity, _, _ := unstructured.NestedString(obj.Object, "spec", "capacity", "storage")
		sc, _, _ := unstructured.NestedString(obj.Object, "spec", "storageClassName")
		switch phase {
		case "Bound", "Available":
			health = "healthy"
		case "Released":
			health = "neutral"
		case "Pending":
			health = "warning"
		default:
			health = "abnormal"
		}
		return phase, health, joinSummaryParts(capacity, sc)
	case "StorageClass":
		provisioner, _, _ := unstructured.NestedString(obj.Object, "provisioner")
		reclaim, _, _ := unstructured.NestedString(obj.Object, "reclaimPolicy")
		defaultLabel := ""
		if obj.GetAnnotations()["storageclass.kubernetes.io/is-default-class"] == "true" {
			defaultLabel = "默认"
		}
		return "Active", "healthy", joinSummaryParts(defaultLabel, provisioner, reclaim)
	case "HorizontalPodAutoscaler":
		current, _, _ := unstructured.NestedInt64(obj.Object, "status", "currentReplicas")
		maxReplicas, _, _ := unstructured.NestedInt64(obj.Object, "spec", "maxReplicas")
		minReplicas, hasMin, _ := unstructured.NestedInt64(obj.Object, "spec", "minReplicas")
		if !hasMin || minReplicas <= 0 {
			minReplicas = 1
		}
		targetKind, _, _ := unstructured.NestedString(obj.Object, "spec", "scaleTargetRef", "kind")
		targetName, _, _ := unstructured.NestedString(obj.Object, "spec", "scaleTargetRef", "name")
		target := strings.Trim(targetKind+"/"+targetName, "/")
		health = "healthy"
		if maxReplicas > 0 && current >= maxReplicas {
			health = "warning"
		}
		return fmt.Sprintf("%d/%d Replicas", current, maxReplicas), health, joinSummaryParts(target, fmt.Sprintf("范围 %d~%d", minReplicas, maxReplicas))
	case "PodDisruptionBudget":
		allowed, _, _ := unstructured.NestedInt64(obj.Object, "status", "disruptionsAllowed")
		curHealthy, _, _ := unstructured.NestedInt64(obj.Object, "status", "currentHealthy")
		desiredHealthy, _, _ := unstructured.NestedInt64(obj.Object, "status", "desiredHealthy")
		health = "healthy"
		if curHealthy < desiredHealthy {
			health = "warning"
		}
		return fmt.Sprintf("Allowed %d", allowed), health, fmt.Sprintf("健康副本 %d/%d", curHealthy, desiredHealthy)
	case "NetworkPolicy":
		pTypes, _, _ := unstructured.NestedStringSlice(obj.Object, "spec", "policyTypes")
		return "Enforced", "neutral", strings.Join(pTypes, ", ")
	case "ServiceAccount":
		return "Active", "neutral", ""
	case "Node":
		var internalIP string
		addresses, _, _ := unstructured.NestedSlice(obj.Object, "status", "addresses")
		for _, raw := range addresses {
			addr, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			if addr["type"] == "InternalIP" {
				internalIP, _ = addr["address"].(string)
				break
			}
		}
		kubelet, _, _ := unstructured.NestedString(obj.Object, "status", "nodeInfo", "kubeletVersion")
		roles := []string{}
		for key := range obj.GetLabels() {
			if strings.HasPrefix(key, "node-role.kubernetes.io/") {
				role := strings.TrimPrefix(key, "node-role.kubernetes.io/")
				if role != "" {
					roles = append(roles, role)
				}
			}
		}
		sort.Strings(roles)
		ready := false
		conditions, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
		for _, raw := range conditions {
			cond, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			if cond["type"] == "Ready" && cond["status"] == "True" {
				ready = true
				break
			}
		}
		unschedulable, _, _ := unstructured.NestedBool(obj.Object, "spec", "unschedulable")
		summary = joinSummaryParts(internalIP, strings.Join(roles, ","), kubelet)
		if !ready {
			return "NotReady", "abnormal", summary
		}
		if unschedulable {
			return "Ready,Cordoned", "warning", summary
		}
		return "Ready", "healthy", summary
	case "Namespace":
		phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
		if phase == "" {
			phase = "Active"
		}
		if phase == "Terminating" || obj.GetDeletionTimestamp() != nil {
			return "Terminating", "warning", ""
		}
		return phase, "healthy", ""
	default:
		phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
		if phase == "" {
			phase = "Observed"
		}
		return phase, "neutral", ""
	}
}

func searchObjectSummary(clusterID uint, kind searchResourceType, obj unstructured.Unstructured, observed time.Time) resourceSearchItem {
	status, health, summary := summarizeSearchObject(kind.Kind, obj)
	var createdAt *time.Time
	if ts := obj.GetCreationTimestamp(); !ts.IsZero() {
		utc := ts.Time.UTC()
		createdAt = &utc
	}
	return resourceSearchItem{
		Ref: model.ResourceRef{
			ClusterID:       clusterID,
			APIGroup:        kind.GVR.Group,
			Version:         kind.GVR.Version,
			Resource:        kind.GVR.Resource,
			Kind:            kind.Kind,
			Namespace:       obj.GetNamespace(),
			Name:            obj.GetName(),
			UID:             string(obj.GetUID()),
			ResourceVersion: obj.GetResourceVersion(),
		},
		Status:     status,
		Health:     health,
		Summary:    summary,
		CreatedAt:  createdAt,
		ObservedAt: observed,
	}
}

func matchesHealthFilter(itemHealth, filter string) bool {
	switch filter {
	case "abnormal":
		return itemHealth == "abnormal" || itemHealth == "warning"
	case "healthy":
		return itemHealth == "healthy" || itemHealth == "neutral"
	default:
		return true
	}
}

func matchesSearchQuery(item resourceSearchItem, query string) bool {
	if query == "" {
		return true
	}
	if strings.Contains(strings.ToLower(item.Ref.Name), query) || strings.Contains(strings.ToLower(item.Ref.Namespace), query) {
		return true
	}
	if strings.Contains(strings.ToLower(item.Status), query) || strings.Contains(strings.ToLower(item.Summary), query) {
		return true
	}
	return false
}

func listSearchScope(ctx context.Context, client dynamic.Interface, clusterID uint, kind searchResourceType, namespace, query, selector string, remaining int) ([]resourceSearchItem, bool, error) {
	return listSearchScopeWithHealth(ctx, client, clusterID, kind, namespace, query, selector, "", remaining)
}

func listSearchScopeWithHealth(ctx context.Context, client dynamic.Interface, clusterID uint, kind searchResourceType, namespace, query, selector, healthFilter string, remaining int) ([]resourceSearchItem, bool, error) {
	items := []resourceSearchItem{}
	options := metav1.ListOptions{Limit: 500, LabelSelector: selector}
	observed := time.Now().UTC()
	seen := 0
	var resourceClient dynamic.ResourceInterface = client.Resource(kind.GVR)
	if kind.Namespaced {
		resourceClient = client.Resource(kind.GVR).Namespace(namespace)
	}
	for {
		list, err := resourceClient.List(ctx, options)
		if err != nil {
			return items, false, err
		}
		for _, obj := range list.Items {
			seen++
			if seen > remaining {
				return items, true, nil
			}
			if !kind.Namespaced && namespace != "" {
				if kind.Kind == "Namespace" && obj.GetName() != namespace {
					continue
				}
				if kind.Kind == "PersistentVolume" {
					claimNS, _, _ := unstructured.NestedString(obj.Object, "spec", "claimRef", "namespace")
					if claimNS != namespace {
						continue
					}
				}
			}
			item := searchObjectSummary(clusterID, kind, obj, observed)
			if matchesHealthFilter(item.Health, healthFilter) && matchesSearchQuery(item, query) {
				items = append(items, item)
			}
		}
		if list.GetContinue() == "" {
			return items, false, nil
		}
		if seen >= remaining {
			return items, true, nil
		}
		options.Continue = list.GetContinue()
	}
}

func (h *resourceSearchHandler) collectCluster(ctx context.Context, id, userID uint, kinds []searchResourceType, explicitKinds bool, namespace, query, selector, healthFilter string) ([]resourceSearchItem, []resourceSearchScope, resourceSearchStatus) {
	status := resourceSearchStatus{ClusterID: id, Status: "ready", ObservedAt: time.Now().UTC(), Message: "用户凭据实时读取"}
	items, scopes := []resourceSearchItem{}, []resourceSearchScope{}
	config, err := h.restConfig(ctx, id, userID)
	if err != nil {
		status.Status, status.Message = "forbidden", "连接不可用或访问授权已失效"
		return items, scopes, status
	}
	config = rest.CopyConfig(config)
	config.Timeout = 8 * time.Second
	client, err := dynamic.NewForConfig(config)
	if err != nil {
		status.Status, status.Message = "unreachable", "无法建立集群连接"
		return items, scopes, status
	}
	allClusterScoped := true
	for _, k := range kinds {
		if k.Namespaced {
			allClusterScoped = false
			break
		}
	}
	for _, kind := range kinds {
		if !kind.Namespaced && namespace != "" && !allClusterScoped {
			// When filtering by a specific namespace across general resource types,
			// skip cluster-scoped resources to avoid noisy cluster-level RBAC 403s.
			continue
		}
		rows, truncated, err := listSearchScopeWithHealth(ctx, client, id, kind, namespace, query, selector, healthFilter, 5000-len(items))
		if apierrors.IsForbidden(err) && namespace == "" && kind.Namespaced {
			// Role-bound users commonly cannot List across all namespaces.
			namespaces, nsErr := h.clusters.ResourceCandidateNamespaces(ctx, id, userID)
			if nsErr == nil && len(namespaces) > 0 {
				for _, ns := range namespaces {
					nsRows, nsTruncated, nsErr := listSearchScopeWithHealth(ctx, client, id, kind, ns, query, selector, healthFilter, 5000-len(items))
					if nsErr != nil {
						status.Status, status.Message = "forbidden", "部分资源类型或命名空间不可读"
						continue
					}
					items = append(items, nsRows...)
					scopes = append(scopes, resourceSearchScope{id, kind.GVR, ns, true})
					if nsTruncated {
						status.Status, status.Message = "truncated", "达到对象上限，请缩小查询范围"
					}
				}
				continue
			}
		}
		if err != nil {
			if !kind.Namespaced && !explicitKinds && (apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err)) {
				// Namespace-scoped users querying default kinds naturally lack cluster-scoped List RBAC.
				continue
			}
			if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
				status.Status, status.Message = "forbidden", "部分资源类型或命名空间不可读"
			} else {
				status.Status, status.Message = "unreachable", "部分资源读取失败，请刷新重试"
			}
			continue
		}
		scopeNS := namespace
		if !kind.Namespaced {
			scopeNS = ""
		}
		items = append(items, rows...)
		scopes = append(scopes, resourceSearchScope{id, kind.GVR, scopeNS, kind.Namespaced})
		if truncated {
			status.Status, status.Message = "truncated", "达到对象上限，请缩小查询范围"
		}
	}
	return items, scopes, status
}

func (h *resourceSearchHandler) authorizeSnapshot(ctx context.Context, snapshot *resourceSearchSnapshot) bool {
	clients := map[uint]kubernetes.Interface{}
	for _, scope := range snapshot.Scopes {
		client := clients[scope.ClusterID]
		if client == nil {
			config, err := h.restConfig(ctx, scope.ClusterID, snapshot.UserID)
			if err != nil {
				return false
			}
			config = rest.CopyConfig(config)
			config.Timeout = 5 * time.Second
			client, err = kubernetes.NewForConfig(config)
			if err != nil {
				return false
			}
			clients[scope.ClusterID] = client
		}
		ns := scope.Namespace
		if !scope.Namespaced && scope.Namespace == "" {
			ns = ""
		}
		review, err := client.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authorizationv1.ResourceAttributes{Namespace: ns, Verb: "list", Group: scope.GVR.Group, Version: scope.GVR.Version, Resource: scope.GVR.Resource}}}, metav1.CreateOptions{})
		if err != nil || review == nil || !review.Status.Allowed || review.Status.Denied || review.Status.EvaluationError != "" {
			return false
		}
	}
	return true
}

func computeSearchCounts(items []resourceSearchItem) resourceSearchCounts {
	var counts resourceSearchCounts
	for _, item := range items {
		switch item.Health {
		case "abnormal":
			counts.Abnormal++
		case "warning":
			counts.Warning++
		default:
			counts.Healthy++
		}
	}
	return counts
}

func (h *resourceSearchHandler) Search(c *gin.Context) {
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if err != nil || limit < 1 || limit > 200 {
		c.JSON(400, gin.H{"code": 400, "message": "limit 必须为 1–200"})
		return
	}
	healthFilter := c.Query("health")
	if healthFilter != "" && healthFilter != "abnormal" && healthFilter != "healthy" {
		c.JSON(400, gin.H{"code": 400, "message": "不支持的状态筛选条件"})
		return
	}
	filter := resourceSearchFilter(c)
	var snapshot *resourceSearchSnapshot
	var token string
	offset := 0
	if cursor := c.Query("cursor"); cursor != "" {
		parts := strings.Split(cursor, ":")
		if len(parts) != 2 {
			c.JSON(400, gin.H{"code": 400, "message": "无效的分页游标"})
			return
		}
		token = parts[0]
		offset, err = strconv.Atoi(parts[1])
		h.mu.Lock()
		snapshot = h.snapshots[token]
		h.mu.Unlock()
		if err != nil || snapshot == nil || snapshot.UserID != userID || snapshot.Filter != filter || time.Since(snapshot.CreatedAt) > 2*time.Minute || offset < 0 || offset > len(snapshot.Items) {
			c.JSON(410, gin.H{"code": 410, "message": "查询快照已失效，请重新搜索"})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
		defer cancel()
		if !h.authorizeSnapshot(ctx, snapshot) {
			h.mu.Lock()
			delete(h.snapshots, token)
			h.mu.Unlock()
			c.JSON(403, gin.H{"code": 403, "message": "无法确认当前查询权限，请重新搜索"})
			return
		}
	} else {
		ids, err := h.clusters.ResourceCandidateClusters(c.Request.Context(), userID)
		if err != nil {
			c.JSON(403, gin.H{"code": 403, "message": "无法确认集群访问权限"})
			return
		}
		allowed := map[uint]bool{}
		for _, id := range ids {
			allowed[id] = true
		}
		if requested := c.Query("clusterIds"); requested != "" {
			ids = []uint{}
			seen := map[uint]bool{}
			for _, raw := range strings.Split(requested, ",") {
				id, err := strconv.ParseUint(raw, 10, 32)
				if err != nil || id == 0 || !allowed[uint(id)] {
					c.JSON(403, gin.H{"code": 403, "message": "集群不存在或未授权"})
					return
				}
				if !seen[uint(id)] {
					ids = append(ids, uint(id))
					seen[uint(id)] = true
				}
			}
		}
		if len(ids) > 20 {
			c.JSON(400, gin.H{"code": 400, "message": "单次查询最多选择 20 个集群"})
			return
		}
		kinds := searchResourceTypes
		explicitKinds := false
		if raw := c.Query("kinds"); raw != "" {
			explicitKinds = true
			kinds = []searchResourceType{}
			seenKinds := map[string]bool{}
			for _, name := range strings.Split(raw, ",") {
				if seenKinds[name] {
					continue
				}
				seenKinds[name] = true
				kind, found := findSearchResourceType(name)
				if !found {
					c.JSON(400, gin.H{"code": 400, "message": "不支持的资源类型"})
					return
				}
				kinds = append(kinds, kind)
			}
		}
		snapshot = &resourceSearchSnapshot{UserID: userID, Filter: filter, Items: []resourceSearchItem{}, Statuses: []resourceSearchStatus{}, CreatedAt: time.Now().UTC()}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
		defer cancel()
		namespace, query, selector := c.Query("namespace"), strings.ToLower(strings.TrimSpace(c.Query("q"))), strings.TrimSpace(c.Query("labelSelector"))
		var mu sync.Mutex
		var wg sync.WaitGroup
		slots := make(chan struct{}, 4)
		for _, id := range ids {
			wg.Add(1)
			go func(id uint) {
				defer wg.Done()
				select {
				case slots <- struct{}{}:
					defer func() { <-slots }()
				case <-ctx.Done():
					mu.Lock()
					snapshot.Statuses = append(snapshot.Statuses, resourceSearchStatus{ClusterID: id, Status: "unreachable", Message: "查询超时", ObservedAt: time.Now().UTC()})
					mu.Unlock()
					return
				}
				rows, scopes, status := h.collectCluster(ctx, id, userID, kinds, explicitKinds, namespace, query, selector, healthFilter)
				mu.Lock()
				snapshot.Items = append(snapshot.Items, rows...)
				snapshot.Scopes = append(snapshot.Scopes, scopes...)
				snapshot.Statuses = append(snapshot.Statuses, status)
				mu.Unlock()
			}(id)
		}
		wg.Wait()
		sort.Slice(snapshot.Items, func(i, j int) bool { return snapshot.Items[i].Ref.Key() < snapshot.Items[j].Ref.Key() })
		sort.Slice(snapshot.Statuses, func(i, j int) bool { return snapshot.Statuses[i].ClusterID < snapshot.Statuses[j].ClusterID })
		if len(snapshot.Items) > 10000 {
			snapshot.Items = snapshot.Items[:10000]
			for i := range snapshot.Statuses {
				if snapshot.Statuses[i].Status == "ready" {
					snapshot.Statuses[i].Status = "truncated"
					snapshot.Statuses[i].Message = "达到查询上限，请缩小范围"
				}
			}
		}
		snapshot.Counts = computeSearchCounts(snapshot.Items)
		bytes := make([]byte, 24)
		if _, err := rand.Read(bytes); err != nil {
			c.JSON(500, gin.H{"code": 500, "message": "创建查询游标失败"})
			return
		}
		token = hex.EncodeToString(bytes)
		h.mu.Lock()
		for key, existing := range h.snapshots {
			if time.Since(existing.CreatedAt) > 2*time.Minute {
				delete(h.snapshots, key)
			}
		}
		if len(h.snapshots) >= 32 {
			var oldest string
			for key, existing := range h.snapshots {
				if oldest == "" || existing.CreatedAt.Before(h.snapshots[oldest].CreatedAt) {
					oldest = key
				}
			}
			delete(h.snapshots, oldest)
		}
		h.snapshots[token] = snapshot
		h.mu.Unlock()
	}
	end := offset + limit
	if end > len(snapshot.Items) {
		end = len(snapshot.Items)
	}
	next := ""
	if end < len(snapshot.Items) {
		next = token + ":" + strconv.Itoa(end)
	}
	partial := false
	for _, status := range snapshot.Statuses {
		if status.Status != "ready" {
			partial = true
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"code":    0,
		"message": "success",
		"data": gin.H{
			"items":      snapshot.Items[offset:end],
			"nextCursor": next,
			"total":      len(snapshot.Items),
			"counts":     snapshot.Counts,
			"partial":    partial,
			"statuses":   snapshot.Statuses,
			"snapshotAt": snapshot.CreatedAt,
			"expiresAt":  snapshot.CreatedAt.Add(2 * time.Minute),
		},
	})
}
