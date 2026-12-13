package server

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/yaml"
)

type resourceInspectField struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type resourceInspectContainer struct {
	Name         string `json:"name"`
	Role         string `json:"role"`
	Image        string `json:"image"`
	Ready        bool   `json:"ready"`
	RestartCount int64  `json:"restartCount"`
	State        string `json:"state"`
	Reason       string `json:"reason,omitempty"`
	Message      string `json:"message,omitempty"`
}

type resourceInspectCondition struct {
	Type               string `json:"type"`
	Status             string `json:"status"`
	Reason             string `json:"reason,omitempty"`
	Message            string `json:"message,omitempty"`
	LastTransitionTime string `json:"lastTransitionTime,omitempty"`
}

type resourceInspectOwner struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	UID  string `json:"uid"`
}

type resourceInspectEvent struct {
	Type     string `json:"type"`
	Reason   string `json:"reason"`
	Message  string `json:"message"`
	Count    int32  `json:"count"`
	LastSeen string `json:"lastSeen,omitempty"`
}

type resourceInspectResponse struct {
	Ref           model.ResourceRef          `json:"ref"`
	Status        string                     `json:"status"`
	Health        string                     `json:"health"`
	Summary       string                     `json:"summary,omitempty"`
	CreatedAt     *time.Time                 `json:"createdAt,omitempty"`
	ObservedAt    time.Time                  `json:"observedAt"`
	UIDMismatch   bool                       `json:"uidMismatch"`
	Labels        map[string]string          `json:"labels,omitempty"`
	Highlights    []resourceInspectField     `json:"highlights,omitempty"`
	Containers    []resourceInspectContainer `json:"containers,omitempty"`
	Conditions    []resourceInspectCondition `json:"conditions,omitempty"`
	Owners        []resourceInspectOwner     `json:"owners,omitempty"`
	Events        []resourceInspectEvent     `json:"events"`
	EventsWarning string                     `json:"eventsWarning,omitempty"`
	YAML          string                     `json:"yaml,omitempty"`
	YAMLRedacted  bool                       `json:"yamlRedacted,omitempty"`
}

func appendHighlight(list *[]resourceInspectField, label, value string) {
	if trimmed := strings.TrimSpace(value); trimmed != "" {
		*list = append(*list, resourceInspectField{Label: label, Value: trimmed})
	}
}

func extractInspectHighlights(kind string, obj unstructured.Unstructured) []resourceInspectField {
	fields := []resourceInspectField{}
	switch kind {
	case "Pod":
		podIP, _, _ := unstructured.NestedString(obj.Object, "status", "podIP")
		hostIP, _, _ := unstructured.NestedString(obj.Object, "status", "hostIP")
		nodeName, _, _ := unstructured.NestedString(obj.Object, "spec", "nodeName")
		saName, _, _ := unstructured.NestedString(obj.Object, "spec", "serviceAccountName")
		qos, _, _ := unstructured.NestedString(obj.Object, "status", "qosClass")
		appendHighlight(&fields, "Pod IP", podIP)
		appendHighlight(&fields, "所在节点", nodeName)
		appendHighlight(&fields, "宿主机 IP", hostIP)
		appendHighlight(&fields, "QoS 等级", qos)
		appendHighlight(&fields, "服务账号", saName)
	case "Deployment", "StatefulSet":
		desired, hasDesired, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas")
		ready, _, _ := unstructured.NestedInt64(obj.Object, "status", "readyReplicas")
		updated, _, _ := unstructured.NestedInt64(obj.Object, "status", "updatedReplicas")
		available, _, _ := unstructured.NestedInt64(obj.Object, "status", "availableReplicas")
		if hasDesired {
			appendHighlight(&fields, "副本就绪", fmt.Sprintf("%d / %d", ready, desired))
			appendHighlight(&fields, "已更新 / 可用", fmt.Sprintf("%d / %d", updated, available))
		}
		strategy, _, _ := unstructured.NestedString(obj.Object, "spec", "strategy", "type")
		if strategy == "" {
			strategy, _, _ = unstructured.NestedString(obj.Object, "spec", "updateStrategy", "type")
		}
		appendHighlight(&fields, "更新策略", strategy)
		appendHighlight(&fields, "服务名", func() string {
			s, _, _ := unstructured.NestedString(obj.Object, "spec", "serviceName")
			return s
		}())
		matchLabels, _, _ := unstructured.NestedStringMap(obj.Object, "spec", "selector", "matchLabels")
		appendHighlight(&fields, "选择器", formatKVMap(matchLabels))
	case "DaemonSet":
		desired, _, _ := unstructured.NestedInt64(obj.Object, "status", "desiredNumberScheduled")
		ready, _, _ := unstructured.NestedInt64(obj.Object, "status", "numberReady")
		updated, _, _ := unstructured.NestedInt64(obj.Object, "status", "updatedNumberScheduled")
		appendHighlight(&fields, "节点就绪", fmt.Sprintf("%d / %d", ready, desired))
		appendHighlight(&fields, "已更新节点", strconv.FormatInt(updated, 10))
		matchLabels, _, _ := unstructured.NestedStringMap(obj.Object, "spec", "selector", "matchLabels")
		appendHighlight(&fields, "选择器", formatKVMap(matchLabels))
	case "Job":
		completions, hasComp, _ := unstructured.NestedInt64(obj.Object, "spec", "completions")
		if !hasComp || completions <= 0 {
			completions = 1
		}
		parallelism, hasPar, _ := unstructured.NestedInt64(obj.Object, "spec", "parallelism")
		succeeded, _, _ := unstructured.NestedInt64(obj.Object, "status", "succeeded")
		failed, _, _ := unstructured.NestedInt64(obj.Object, "status", "failed")
		active, _, _ := unstructured.NestedInt64(obj.Object, "status", "active")
		appendHighlight(&fields, "完成进度", fmt.Sprintf("%d / %d", succeeded, completions))
		if hasPar {
			appendHighlight(&fields, "并发度", strconv.FormatInt(parallelism, 10))
		}
		appendHighlight(&fields, "运行中 / 失败", fmt.Sprintf("%d / %d", active, failed))
	case "CronJob":
		schedule, _, _ := unstructured.NestedString(obj.Object, "spec", "schedule")
		suspend, _, _ := unstructured.NestedBool(obj.Object, "spec", "suspend")
		policy, _, _ := unstructured.NestedString(obj.Object, "spec", "concurrencyPolicy")
		lastSchedule, _, _ := unstructured.NestedString(obj.Object, "status", "lastScheduleTime")
		appendHighlight(&fields, "调度表达式", schedule)
		if suspend {
			appendHighlight(&fields, "调度状态", "已暂停 (Suspended)")
		} else {
			appendHighlight(&fields, "调度状态", "启用中")
		}
		appendHighlight(&fields, "并发策略", policy)
		appendHighlight(&fields, "最近调度", lastSchedule)
	case "Service":
		svcType, _, _ := unstructured.NestedString(obj.Object, "spec", "type")
		clusterIP, _, _ := unstructured.NestedString(obj.Object, "spec", "clusterIP")
		selector, _, _ := unstructured.NestedStringMap(obj.Object, "spec", "selector")
		appendHighlight(&fields, "服务类型", svcType)
		appendHighlight(&fields, "Cluster IP", clusterIP)
		portsSlice, _, _ := unstructured.NestedSlice(obj.Object, "spec", "ports")
		portItems := []string{}
		for _, raw := range portsSlice {
			p, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			port, _, _ := unstructured.NestedInt64(p, "port")
			proto, _, _ := unstructured.NestedString(p, "protocol")
			if proto == "" {
				proto = "TCP"
			}
			targetPort := fmt.Sprint(p["targetPort"])
			nodePort, hasNP, _ := unstructured.NestedInt64(p, "nodePort")
			if hasNP && nodePort > 0 {
				portItems = append(portItems, fmt.Sprintf("%d -> %s (NodePort %d/%s)", port, targetPort, nodePort, proto))
			} else if port > 0 {
				portItems = append(portItems, fmt.Sprintf("%d -> %s (%s)", port, targetPort, proto))
			}
		}
		appendHighlight(&fields, "端口映射", strings.Join(portItems, "；"))
		appendHighlight(&fields, "Pod 选择器", formatKVMap(selector))
	case "Ingress":
		className, _, _ := unstructured.NestedString(obj.Object, "spec", "ingressClassName")
		appendHighlight(&fields, "Ingress 类", className)
		rules, _, _ := unstructured.NestedSlice(obj.Object, "spec", "rules")
		routes := []string{}
		for _, raw := range rules {
			r, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			host, _ := r["host"].(string)
			if host == "" {
				host = "*"
			}
			paths, _, _ := unstructured.NestedSlice(r, "http", "paths")
			for _, pRaw := range paths {
				p, ok := pRaw.(map[string]interface{})
				if !ok {
					continue
				}
				pathVal, _ := p["path"].(string)
				svcName, _, _ := unstructured.NestedString(p, "backend", "service", "name")
				portNum, hasPortNum, _ := unstructured.NestedInt64(p, "backend", "service", "port", "number")
				portName, _, _ := unstructured.NestedString(p, "backend", "service", "port", "name")
				portStr := portName
				if hasPortNum && portNum > 0 {
					portStr = strconv.FormatInt(portNum, 10)
				}
				if svcName != "" {
					routes = append(routes, fmt.Sprintf("%s%s -> %s:%s", host, pathVal, svcName, portStr))
				}
			}
		}
		appendHighlight(&fields, "转发规则", strings.Join(routes, "；"))
	case "ConfigMap":
		dataMap, _, _ := unstructured.NestedMap(obj.Object, "data")
		binMap, _, _ := unstructured.NestedMap(obj.Object, "binaryData")
		keys := make([]string, 0, len(dataMap)+len(binMap))
		for k := range dataMap {
			keys = append(keys, k)
		}
		for k := range binMap {
			keys = append(keys, k+" (binary)")
		}
		sort.Strings(keys)
		appendHighlight(&fields, "配置项数量", strconv.Itoa(len(keys)))
		if len(keys) > 0 {
			appendHighlight(&fields, "配置键名", strings.Join(keys, ", "))
		}
	case "Secret":
		secretType, _, _ := unstructured.NestedString(obj.Object, "type")
		if secretType == "" {
			secretType = "Opaque"
		}
		dataMap, _, _ := unstructured.NestedMap(obj.Object, "data")
		appendHighlight(&fields, "密钥类型", secretType)
		appendHighlight(&fields, "密钥条目数", fmt.Sprintf("%d 项（密文已保护隐藏）", len(dataMap)))
	case "PersistentVolumeClaim":
		phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
		volumeName, _, _ := unstructured.NestedString(obj.Object, "spec", "volumeName")
		sc, _, _ := unstructured.NestedString(obj.Object, "spec", "storageClassName")
		capacity, _, _ := unstructured.NestedString(obj.Object, "status", "capacity", "storage")
		if capacity == "" {
			capacity, _, _ = unstructured.NestedString(obj.Object, "spec", "resources", "requests", "storage")
		}
		modes, _, _ := unstructured.NestedStringSlice(obj.Object, "spec", "accessModes")
		appendHighlight(&fields, "绑定状态", phase)
		appendHighlight(&fields, "容量", capacity)
		appendHighlight(&fields, "存储类", sc)
		appendHighlight(&fields, "访问模式", strings.Join(modes, ", "))
		appendHighlight(&fields, "绑定 PV", volumeName)
	case "PersistentVolume":
		phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
		capacity, _, _ := unstructured.NestedString(obj.Object, "spec", "capacity", "storage")
		sc, _, _ := unstructured.NestedString(obj.Object, "spec", "storageClassName")
		reclaim, _, _ := unstructured.NestedString(obj.Object, "spec", "persistentVolumeReclaimPolicy")
		claimNS, _, _ := unstructured.NestedString(obj.Object, "spec", "claimRef", "namespace")
		claimName, _, _ := unstructured.NestedString(obj.Object, "spec", "claimRef", "name")
		appendHighlight(&fields, "状态", phase)
		appendHighlight(&fields, "容量", capacity)
		appendHighlight(&fields, "存储类", sc)
		appendHighlight(&fields, "回收策略", reclaim)
		appendHighlight(&fields, "绑定声明", strings.Trim(claimNS+"/"+claimName, "/"))
	case "StorageClass":
		provisioner, _, _ := unstructured.NestedString(obj.Object, "provisioner")
		reclaim, _, _ := unstructured.NestedString(obj.Object, "reclaimPolicy")
		bindingMode, _, _ := unstructured.NestedString(obj.Object, "volumeBindingMode")
		appendHighlight(&fields, "制备器 (Provisioner)", provisioner)
		appendHighlight(&fields, "回收策略", reclaim)
		appendHighlight(&fields, "绑定模式", bindingMode)
	case "HorizontalPodAutoscaler":
		targetKind, _, _ := unstructured.NestedString(obj.Object, "spec", "scaleTargetRef", "kind")
		targetName, _, _ := unstructured.NestedString(obj.Object, "spec", "scaleTargetRef", "name")
		minRep, hasMin, _ := unstructured.NestedInt64(obj.Object, "spec", "minReplicas")
		if !hasMin || minRep <= 0 {
			minRep = 1
		}
		maxRep, _, _ := unstructured.NestedInt64(obj.Object, "spec", "maxReplicas")
		curRep, _, _ := unstructured.NestedInt64(obj.Object, "status", "currentReplicas")
		desRep, _, _ := unstructured.NestedInt64(obj.Object, "status", "desiredReplicas")
		appendHighlight(&fields, "伸缩目标", strings.Trim(targetKind+"/"+targetName, "/"))
		appendHighlight(&fields, "当前 / 期望副本", fmt.Sprintf("%d / %d", curRep, desRep))
		appendHighlight(&fields, "副本范围", fmt.Sprintf("%d ~ %d", minRep, maxRep))
	case "Node":
		addresses, _, _ := unstructured.NestedSlice(obj.Object, "status", "addresses")
		for _, raw := range addresses {
			addr, ok := raw.(map[string]interface{})
			if !ok {
				continue
			}
			addrType, _ := addr["type"].(string)
			addrVal, _ := addr["address"].(string)
			if addrType == "InternalIP" {
				appendHighlight(&fields, "内网 IP", addrVal)
			} else if addrType == "Hostname" {
				appendHighlight(&fields, "主机名", addrVal)
			}
		}
		osImg, _, _ := unstructured.NestedString(obj.Object, "status", "nodeInfo", "osImage")
		kernel, _, _ := unstructured.NestedString(obj.Object, "status", "nodeInfo", "kernelVersion")
		runtimeVer, _, _ := unstructured.NestedString(obj.Object, "status", "nodeInfo", "containerRuntimeVersion")
		kubelet, _, _ := unstructured.NestedString(obj.Object, "status", "nodeInfo", "kubeletVersion")
		appendHighlight(&fields, "操作系统", osImg)
		appendHighlight(&fields, "内核版本", kernel)
		appendHighlight(&fields, "容器运行时", runtimeVer)
		appendHighlight(&fields, "Kubelet 版本", kubelet)
	}
	return fields
}

func formatKVMap(values map[string]string) string {
	if len(values) == 0 {
		return ""
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+values[k])
	}
	return strings.Join(parts, ", ")
}

func extractInspectContainers(kind string, obj unstructured.Unstructured) []resourceInspectContainer {
	result := []resourceInspectContainer{}
	if kind == "Pod" {
		statusByName := map[string]map[string]interface{}{}
		for _, path := range [][]string{{"status", "initContainerStatuses"}, {"status", "containerStatuses"}} {
			statuses, _, _ := unstructured.NestedSlice(obj.Object, path...)
			for _, raw := range statuses {
				if st, ok := raw.(map[string]interface{}); ok {
					if name, _ := st["name"].(string); name != "" {
						statusByName[name] = st
					}
				}
			}
		}
		appendSpecs := func(specs []interface{}, role string) {
			for _, raw := range specs {
				spec, ok := raw.(map[string]interface{})
				if !ok {
					continue
				}
				name, _ := spec["name"].(string)
				image, _ := spec["image"].(string)
				entry := resourceInspectContainer{Name: name, Role: role, Image: image, State: "Pending"}
				if st := statusByName[name]; st != nil {
					entry.Ready, _, _ = unstructured.NestedBool(st, "ready")
					entry.RestartCount, _, _ = unstructured.NestedInt64(st, "restartCount")
					if _, ok, _ := unstructured.NestedMap(st, "state", "running"); ok {
						entry.State = "Running"
					} else if waiting, ok, _ := unstructured.NestedMap(st, "state", "waiting"); ok {
						entry.State = "Waiting"
						entry.Reason, _ = waiting["reason"].(string)
						entry.Message, _ = waiting["message"].(string)
					} else if term, ok, _ := unstructured.NestedMap(st, "state", "terminated"); ok {
						entry.State = "Terminated"
						entry.Reason, _ = term["reason"].(string)
						entry.Message, _ = term["message"].(string)
					}
				}
				result = append(result, entry)
			}
		}
		initSpecs, _, _ := unstructured.NestedSlice(obj.Object, "spec", "initContainers")
		appSpecs, _, _ := unstructured.NestedSlice(obj.Object, "spec", "containers")
		appendSpecs(initSpecs, "init")
		appendSpecs(appSpecs, "app")
		return result
	}

	var templateContainers []interface{}
	switch kind {
	case "Deployment", "StatefulSet", "DaemonSet", "Job":
		templateContainers, _, _ = unstructured.NestedSlice(obj.Object, "spec", "template", "spec", "containers")
	case "CronJob":
		templateContainers, _, _ = unstructured.NestedSlice(obj.Object, "spec", "jobTemplate", "spec", "template", "spec", "containers")
	}
	for _, raw := range templateContainers {
		spec, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		name, _ := spec["name"].(string)
		image, _ := spec["image"].(string)
		result = append(result, resourceInspectContainer{Name: name, Role: "template", Image: image, Ready: true, State: "模板声明"})
	}
	return result
}

func extractInspectConditions(obj unstructured.Unstructured) []resourceInspectCondition {
	rawList, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
	out := make([]resourceInspectCondition, 0, len(rawList))
	for _, raw := range rawList {
		c, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		cType, _ := c["type"].(string)
		cStatus, _ := c["status"].(string)
		if cType == "" && cStatus == "" {
			continue
		}
		reason, _ := c["reason"].(string)
		message, _ := c["message"].(string)
		transition, _ := c["lastTransitionTime"].(string)
		if transition == "" {
			transition, _ = c["lastUpdateTime"].(string)
		}
		out = append(out, resourceInspectCondition{
			Type:               cType,
			Status:             cStatus,
			Reason:             reason,
			Message:            message,
			LastTransitionTime: transition,
		})
	}
	return out
}

func buildSanitizedInspectYAML(kind string, obj unstructured.Unstructured) (string, bool, error) {
	if kind == "Secret" {
		var secret corev1.Secret
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &secret); err == nil {
			redactedObj := cleanSecretForYAML(&secret)
			raw, err := yaml.Marshal(redactedObj)
			return string(raw), true, err
		}
		copyObj := obj.DeepCopy()
		delete(copyObj.Object, "data")
		delete(copyObj.Object, "stringData")
		if meta, ok := copyObj.Object["metadata"].(map[string]interface{}); ok {
			delete(meta, "annotations")
			delete(meta, "managedFields")
		}
		raw, err := yaml.Marshal(copyObj.Object)
		return string(raw), true, err
	}

	copyObj := obj.DeepCopy()
	if meta, ok := copyObj.Object["metadata"].(map[string]interface{}); ok {
		delete(meta, "managedFields")
		if ann, ok := meta["annotations"].(map[string]interface{}); ok {
			delete(ann, "kubectl.kubernetes.io/last-applied-configuration")
			if len(ann) == 0 {
				delete(meta, "annotations")
			}
		}
	}
	raw, err := yaml.Marshal(copyObj.Object)
	return string(raw), false, err
}

func eventTimestamp(ev corev1.Event) time.Time {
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

func collectInspectEvents(ctx context.Context, config *rest.Config, kind searchResourceType, namespace, name, uid string, uidMismatch bool) ([]resourceInspectEvent, string) {
	events := []resourceInspectEvent{}
	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return events, "无法建立事件读取连接"
	}
	eventNS := namespace
	if !kind.Namespaced {
		eventNS = "default"
	}
	listCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	list, err := clientset.CoreV1().Events(eventNS).List(listCtx, metav1.ListOptions{
		FieldSelector: "involvedObject.name=" + name,
		Limit:         100,
	})
	if err != nil {
		if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
			return events, "当前账号无权读取该范围的 Kubernetes 事件 (events)"
		}
		return events, "事件暂不可读取"
	}
	matched := make([]corev1.Event, 0, len(list.Items))
	for _, ev := range list.Items {
		if ev.InvolvedObject.Kind != "" && ev.InvolvedObject.Kind != kind.Kind {
			continue
		}
		if !uidMismatch && uid != "" && ev.InvolvedObject.UID != "" && string(ev.InvolvedObject.UID) != uid {
			continue
		}
		matched = append(matched, ev)
	}
	sort.Slice(matched, func(i, j int) bool {
		ti, tj := eventTimestamp(matched[i]), eventTimestamp(matched[j])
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
		if ts := eventTimestamp(ev); !ts.IsZero() {
			lastSeen = ts.UTC().Format(time.RFC3339)
		}
		events = append(events, resourceInspectEvent{
			Type:     ev.Type,
			Reason:   ev.Reason,
			Message:  ev.Message,
			Count:    count,
			LastSeen: lastSeen,
		})
	}
	return events, ""
}

func (h *resourceSearchHandler) Inspect(c *gin.Context) {
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	kindName := strings.TrimSpace(c.Query("kind"))
	name := strings.TrimSpace(c.Query("name"))
	namespace := strings.TrimSpace(c.Query("namespace"))
	expectedUID := strings.TrimSpace(c.Query("uid"))
	includeYAML := c.Query("includeYaml") == "1" || c.Query("includeYaml") == "true"

	kind, found := findSearchResourceType(kindName)
	if err != nil || clusterID == 0 || !found || name == "" || strings.Contains(name, "/") {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请提供有效的集群、资源类型与资源名称"})
		return
	}
	if kind.Namespaced && namespace == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "命名空间资源必须提供明确命名空间"})
		return
	}
	if !kind.Namespaced {
		namespace = ""
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
	defer cancel()

	config, err := h.restConfig(ctx, uint(clusterID), userID)
	if err != nil {
		if !writeGovernanceAccessError(c, err) {
			c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "连接不可用或当前账号无此集群访问权限"})
		}
		return
	}
	config = rest.CopyConfig(config)
	config.Timeout = 8 * time.Second

	dynClient, err := dynamic.NewForConfig(config)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "暂时无法建立集群连接"})
		return
	}

	var resourceClient dynamic.ResourceInterface = dynClient.Resource(kind.GVR)
	if kind.Namespaced {
		resourceClient = dynClient.Resource(kind.GVR).Namespace(namespace)
	}
	live, err := resourceClient.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		switch {
		case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
			c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "当前账号没有该资源的读取权限"})
		case apierrors.IsNotFound(err):
			c.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "目标资源不存在或已被删除"})
		default:
			c.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "暂时无法读取该资源"})
		}
		return
	}

	observed := time.Now().UTC()
	summaryItem := searchObjectSummary(uint(clusterID), kind, *live, observed)
	uidMismatch := expectedUID != "" && string(live.GetUID()) != "" && string(live.GetUID()) != expectedUID

	owners := make([]resourceInspectOwner, 0, len(live.GetOwnerReferences()))
	for _, owner := range live.GetOwnerReferences() {
		owners = append(owners, resourceInspectOwner{
			Kind: owner.Kind,
			Name: owner.Name,
			UID:  string(owner.UID),
		})
	}

	events, eventsWarning := collectInspectEvents(ctx, config, kind, namespace, name, string(live.GetUID()), uidMismatch)

	resp := resourceInspectResponse{
		Ref:           summaryItem.Ref,
		Status:        summaryItem.Status,
		Health:        summaryItem.Health,
		Summary:       summaryItem.Summary,
		CreatedAt:     summaryItem.CreatedAt,
		ObservedAt:    observed,
		UIDMismatch:   uidMismatch,
		Labels:        live.GetLabels(),
		Highlights:    extractInspectHighlights(kind.Kind, *live),
		Containers:    extractInspectContainers(kind.Kind, *live),
		Conditions:    extractInspectConditions(*live),
		Owners:        owners,
		Events:        events,
		EventsWarning: eventsWarning,
	}

	if includeYAML {
		yamlContent, redacted, yamlErr := buildSanitizedInspectYAML(kind.Kind, *live)
		if yamlErr == nil {
			resp.YAML = yamlContent
			resp.YAMLRedacted = redacted
		}
	}

	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": resp})
}
