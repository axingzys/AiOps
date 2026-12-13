package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

const resourceGraphNodeLimit = 500
const resourceGraphEdgeLimit = 5000

var errResourceGraphIdentityChanged = errors.New("目标资源已删除或重建，请刷新列表")

type ResourceGraphHandler struct {
	clientForUser func(context.Context, uint, uint) (kubernetes.Interface, error)
}

func NewResourceGraphHandler(clusterService *service.ClusterService) *ResourceGraphHandler {
	return &ResourceGraphHandler{clientForUser: func(ctx context.Context, clusterID, userID uint) (kubernetes.Interface, error) {
		return clusterService.GetClientsetForUser(ctx, clusterID, userID)
	}}
}

func registerResourceGraphRoutes(router *gin.RouterGroup, clusterService *service.ClusterService) {
	h := NewResourceGraphHandler(clusterService)
	router.GET("/clusters/:id/resource-graph", h.GetResourceGraph)
}

type resourceGraphNode struct {
	ID     string            `json:"id"`
	Ref    model.ResourceRef `json:"ref"`
	Status string            `json:"status,omitempty"`
}

type resourceGraphEdge struct {
	Source   string `json:"source"`
	Target   string `json:"target"`
	Relation string `json:"relation"`
}

type resourceGraphResponse struct {
	Nodes      []resourceGraphNode `json:"nodes"`
	Edges      []resourceGraphEdge `json:"edges"`
	Warnings   []string            `json:"warnings"`
	ObservedAt string              `json:"observedAt"`
	Partial    bool                `json:"partial"`
	Truncated  bool                `json:"truncated"`
}

type resourceGraphTarget struct{ namespace, kind, name, uid string }

func (h *ResourceGraphHandler) GetResourceGraph(c *gin.Context) {
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	target := resourceGraphTarget{namespace: c.Query("namespace"), kind: c.Query("kind"), name: c.Query("name"), uid: c.Query("uid")}
	if err != nil || clusterID == 0 || !validResourceGraphTarget(target) {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "请提供有效集群、命名空间、资源类型、名称和 UID"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	client, err := h.clientForUser(ctx, uint(clusterID), userID)
	if err != nil {
		if !writeGovernanceAccessError(c, err) {
			c.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "暂时无法建立当前用户的集群连接"})
		}
		return
	}
	result, err := buildResourceGraph(ctx, client, uint(clusterID), target)
	if err != nil {
		switch {
		case errors.Is(err, errResourceGraphIdentityChanged):
			c.JSON(http.StatusConflict, gin.H{"code": 409, "message": err.Error()})
		case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
			c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "没有目标资源的读取权限"})
		case apierrors.IsNotFound(err):
			c.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "目标资源不存在"})
		default:
			c.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "暂时无法读取目标资源"})
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": 0, "message": "success", "data": result})
}

func validResourceGraphTarget(t resourceGraphTarget) bool {
	if t.namespace == "" || len(validation.IsDNS1123Label(t.namespace)) != 0 || t.name == "" || len(validation.IsDNS1123Subdomain(t.name)) != 0 || strings.TrimSpace(t.uid) == "" || len(t.uid) > 128 {
		return false
	}
	switch t.kind {
	case "Deployment", "StatefulSet", "DaemonSet", "Pod", "Service", "Ingress":
		return true
	}
	return false
}

type resourceGraphBuilder struct {
	ctx       context.Context
	client    kubernetes.Interface
	clusterID uint
	result    resourceGraphResponse
	nodes     map[string]resourceGraphNode
	edges     map[resourceGraphEdge]struct{}
	warnings  map[string]struct{}
	resolved  map[string]string
}

func buildResourceGraph(ctx context.Context, client kubernetes.Interface, clusterID uint, target resourceGraphTarget) (*resourceGraphResponse, error) {
	b := &resourceGraphBuilder{ctx: ctx, client: client, clusterID: clusterID,
		nodes: map[string]resourceGraphNode{}, edges: map[resourceGraphEdge]struct{}{}, warnings: map[string]struct{}{}, resolved: map[string]string{}}
	var root metav1.Object
	var selector *metav1.LabelSelector
	var rootPod *corev1.Pod
	var rootService *corev1.Service
	var rootIngress *networkingv1.Ingress
	var status string
	var err error
	switch target.kind {
	case "Deployment":
		var object *appsv1.Deployment
		object, err = client.AppsV1().Deployments(target.namespace).Get(ctx, target.name, metav1.GetOptions{})
		if err == nil {
			root, selector, status = object, object.Spec.Selector, fmt.Sprintf("Available %d/%d", object.Status.AvailableReplicas, object.Status.Replicas)
		}
	case "StatefulSet":
		var object *appsv1.StatefulSet
		object, err = client.AppsV1().StatefulSets(target.namespace).Get(ctx, target.name, metav1.GetOptions{})
		if err == nil {
			root, selector, status = object, object.Spec.Selector, fmt.Sprintf("Ready %d/%d", object.Status.ReadyReplicas, object.Status.Replicas)
		}
	case "DaemonSet":
		var object *appsv1.DaemonSet
		object, err = client.AppsV1().DaemonSets(target.namespace).Get(ctx, target.name, metav1.GetOptions{})
		if err == nil {
			root, selector, status = object, object.Spec.Selector, fmt.Sprintf("Ready %d/%d", object.Status.NumberReady, object.Status.DesiredNumberScheduled)
		}
	case "Pod":
		rootPod, err = client.CoreV1().Pods(target.namespace).Get(ctx, target.name, metav1.GetOptions{})
		if err == nil {
			root, status = rootPod, string(rootPod.Status.Phase)
		}
	case "Service":
		rootService, err = client.CoreV1().Services(target.namespace).Get(ctx, target.name, metav1.GetOptions{})
		if err == nil {
			svcType := string(rootService.Spec.Type)
			if svcType == "" {
				svcType = "ClusterIP"
			}
			root, status = rootService, svcType
		}
	case "Ingress":
		rootIngress, err = client.NetworkingV1().Ingresses(target.namespace).Get(ctx, target.name, metav1.GetOptions{})
		if err == nil {
			root, status = rootIngress, "Ingress"
		}
	default:
		return nil, errors.New("unsupported graph root")
	}
	if err != nil {
		return nil, err
	}
	if string(root.GetUID()) != target.uid || root.GetNamespace() != target.namespace || root.GetName() != target.name {
		return nil, errResourceGraphIdentityChanged
	}
	rootID := b.addNode(target.kind, root, status)
	pods := []*corev1.Pod{}
	switch {
	case rootPod != nil:
		pods = append(pods, rootPod)
		b.addPodOwners(rootPod, rootID)
		b.addServices(target.namespace, pods)
	case rootService != nil:
		pods = b.servicePods(rootService, rootID)
		b.addServiceIngresses(rootService, rootID)
	case rootIngress != nil:
		pods = b.ingressDependencies(rootIngress, rootID)
	default:
		pods = b.workloadPods(target.kind, root, rootID, selector)
		b.addServices(target.namespace, pods)
	}
	for _, pod := range pods {
		if len(b.nodes) >= resourceGraphNodeLimit {
			b.truncate()
			break
		}
		b.addPodReferences(pod)
	}
	b.result.Nodes = make([]resourceGraphNode, 0, len(b.nodes))
	b.result.Edges = make([]resourceGraphEdge, 0, len(b.edges))
	b.result.Warnings = make([]string, 0, len(b.warnings))
	for _, node := range b.nodes {
		b.result.Nodes = append(b.result.Nodes, node)
	}
	for edge := range b.edges {
		b.result.Edges = append(b.result.Edges, edge)
	}
	for warning := range b.warnings {
		b.result.Warnings = append(b.result.Warnings, warning)
	}
	sort.Slice(b.result.Nodes, func(i, j int) bool { return b.result.Nodes[i].ID < b.result.Nodes[j].ID })
	sort.Slice(b.result.Edges, func(i, j int) bool {
		a, z := b.result.Edges[i], b.result.Edges[j]
		return a.Source+"|"+a.Target+"|"+a.Relation < z.Source+"|"+z.Target+"|"+z.Relation
	})
	sort.Strings(b.result.Warnings)
	b.result.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return &b.result, nil
}

func graphResource(kind string) (string, string) {
	switch kind {
	case "Deployment":
		return "apps", "deployments"
	case "StatefulSet":
		return "apps", "statefulsets"
	case "DaemonSet":
		return "apps", "daemonsets"
	case "ReplicaSet":
		return "apps", "replicasets"
	case "Pod":
		return "", "pods"
	case "Service":
		return "", "services"
	case "Ingress":
		return "networking.k8s.io", "ingresses"
	case "ConfigMap":
		return "", "configmaps"
	case "Secret":
		return "", "secrets"
	case "PersistentVolumeClaim":
		return "", "persistentvolumeclaims"
	case "Node":
		return "", "nodes"
	}
	return "", ""
}

func (b *resourceGraphBuilder) addNode(kind string, object metav1.Object, status string) string {
	if object.GetUID() == "" {
		b.warn(kind, errors.New("missing identity"))
		return ""
	}
	group, resource := graphResource(kind)
	ref := model.ResourceRef{ClusterID: b.clusterID, APIGroup: group, Version: "v1", Resource: resource, Kind: kind,
		Namespace: object.GetNamespace(), Name: object.GetName(), UID: string(object.GetUID()), ResourceVersion: object.GetResourceVersion()}
	id := ref.Key()
	if _, exists := b.nodes[id]; exists {
		return id
	}
	if len(b.nodes) >= resourceGraphNodeLimit {
		b.truncate()
		return ""
	}
	b.nodes[id] = resourceGraphNode{ID: id, Ref: ref, Status: status}
	return id
}

func (b *resourceGraphBuilder) edge(source, target, relation string) {
	if source == "" || target == "" {
		return
	}
	if len(b.edges) >= resourceGraphEdgeLimit {
		b.truncate()
		return
	}
	b.edges[resourceGraphEdge{Source: source, Target: target, Relation: relation}] = struct{}{}
}

func (b *resourceGraphBuilder) truncate() {
	b.result.Truncated, b.result.Partial = true, true
	b.warnings["资源关系超过单次读取范围，部分关系未展示"] = struct{}{}
}

func (b *resourceGraphBuilder) warn(kind string, err error) {
	b.result.Partial = true
	reason := "读取失败或身份已变化"
	if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
		reason = "权限不足"
	} else if apierrors.IsNotFound(err) {
		reason = "关联资源不可用"
	}
	// Never echo API errors: they can contain the names of denied objects.
	b.warnings[kind+" "+reason+"，部分关系未展示"] = struct{}{}
}

func graphOwnedBy(child, parent metav1.Object, parentKind string) bool {
	if child.GetNamespace() != parent.GetNamespace() || parent.GetUID() == "" {
		return false
	}
	group, _ := graphResource(parentKind)
	for _, owner := range child.GetOwnerReferences() {
		gv, err := schema.ParseGroupVersion(owner.APIVersion)
		if err == nil && gv.Group == group && owner.Kind == parentKind && owner.Name == parent.GetName() && owner.UID == parent.GetUID() {
			return true
		}
	}
	return false
}

func (b *resourceGraphBuilder) workloadPods(kind string, root metav1.Object, rootID string, selector *metav1.LabelSelector) []*corev1.Pod {
	pods := []*corev1.Pod{}
	if selector == nil {
		b.warn(kind, errors.New("missing selector"))
		return pods
	}
	labelSelector, err := metav1.LabelSelectorAsSelector(selector)
	if err != nil {
		b.warn(kind, err)
		return pods
	}
	options := metav1.ListOptions{LabelSelector: labelSelector.String(), Limit: resourceGraphNodeLimit}
	parents := map[string]metav1.Object{rootID: root}
	parentKind := kind
	if kind == "Deployment" {
		parentKind = "ReplicaSet"
		parents = map[string]metav1.Object{}
		sets, err := b.client.AppsV1().ReplicaSets(root.GetNamespace()).List(b.ctx, options)
		if err != nil {
			b.warn("ReplicaSet", err)
			return pods
		}
		if sets.Continue != "" {
			b.truncate()
		}
		for i := range sets.Items {
			rs := &sets.Items[i]
			if !graphOwnedBy(rs, root, kind) {
				continue
			}
			id := b.addNode("ReplicaSet", rs, "")
			if id == "" {
				break
			}
			parents[id] = rs
			b.edge(rootID, id, "owner")
		}
	}
	if len(parents) == 0 {
		return pods
	}
	list, err := b.client.CoreV1().Pods(root.GetNamespace()).List(b.ctx, options)
	if err != nil {
		b.warn("Pod", err)
		return pods
	}
	if list.Continue != "" {
		b.truncate()
	}
	for i := range list.Items {
		pod := &list.Items[i]
		for parentID, parent := range parents {
			if !graphOwnedBy(pod, parent, parentKind) {
				continue
			}
			id := b.addNode("Pod", pod, string(pod.Status.Phase))
			if id == "" {
				return pods
			}
			b.edge(parentID, id, "owner")
			pods = append(pods, pod)
			break
		}
	}
	return pods
}

func (b *resourceGraphBuilder) addPodOwners(pod *corev1.Pod, podID string) {
	for _, owner := range pod.OwnerReferences {
		gv, err := schema.ParseGroupVersion(owner.APIVersion)
		if err != nil || gv.Group != "apps" {
			continue
		}
		var parent metav1.Object
		switch owner.Kind {
		case "ReplicaSet":
			parent, err = b.client.AppsV1().ReplicaSets(pod.Namespace).Get(b.ctx, owner.Name, metav1.GetOptions{})
		case "StatefulSet":
			parent, err = b.client.AppsV1().StatefulSets(pod.Namespace).Get(b.ctx, owner.Name, metav1.GetOptions{})
		case "DaemonSet":
			parent, err = b.client.AppsV1().DaemonSets(pod.Namespace).Get(b.ctx, owner.Name, metav1.GetOptions{})
		default:
			continue
		}
		if err != nil {
			b.warn(owner.Kind, err)
			continue
		}
		if !graphOwnedBy(pod, parent, owner.Kind) {
			b.warn(owner.Kind, errResourceGraphIdentityChanged)
			continue
		}
		parentID := b.addNode(owner.Kind, parent, "")
		b.edge(parentID, podID, "owner")
		if owner.Kind == "ReplicaSet" {
			for _, ancestor := range parent.GetOwnerReferences() {
				gv, err := schema.ParseGroupVersion(ancestor.APIVersion)
				if err != nil || gv.Group != "apps" || ancestor.Kind != "Deployment" {
					continue
				}
				deployment, err := b.client.AppsV1().Deployments(pod.Namespace).Get(b.ctx, ancestor.Name, metav1.GetOptions{})
				if err != nil {
					b.warn("Deployment", err)
					continue
				}
				if !graphOwnedBy(parent, deployment, "Deployment") {
					b.warn("Deployment", errResourceGraphIdentityChanged)
					continue
				}
				b.edge(b.addNode("Deployment", deployment, ""), parentID, "owner")
			}
		}
	}
}

func (b *resourceGraphBuilder) addServices(namespace string, pods []*corev1.Pod) {
	if len(pods) == 0 {
		return
	}
	services, err := b.client.CoreV1().Services(namespace).List(b.ctx, metav1.ListOptions{Limit: resourceGraphNodeLimit})
	if err != nil {
		b.warn("Service", err)
		return
	}
	if services.Continue != "" {
		b.truncate()
	}
	for i := range services.Items {
		svc := &services.Items[i]
		if svc.Namespace != namespace || len(svc.Spec.Selector) == 0 || svc.Spec.Type == corev1.ServiceTypeExternalName {
			continue
		}
		for _, pod := range pods {
			if pod.Namespace == svc.Namespace && labels.SelectorFromSet(svc.Spec.Selector).Matches(labels.Set(pod.Labels)) {
				b.edge(b.addNode("Service", svc, ""), b.addNode("Pod", pod, string(pod.Status.Phase)), "selector")
			}
		}
	}
}

func ingressReferencesService(ing *networkingv1.Ingress, serviceName string) bool {
	if ing.Spec.DefaultBackend != nil && ing.Spec.DefaultBackend.Service != nil && ing.Spec.DefaultBackend.Service.Name == serviceName {
		return true
	}
	for _, rule := range ing.Spec.Rules {
		if rule.HTTP == nil {
			continue
		}
		for _, path := range rule.HTTP.Paths {
			if path.Backend.Service != nil && path.Backend.Service.Name == serviceName {
				return true
			}
		}
	}
	return false
}

func (b *resourceGraphBuilder) servicePods(svc *corev1.Service, svcID string) []*corev1.Pod {
	pods := []*corev1.Pod{}
	if svcID == "" || len(svc.Spec.Selector) == 0 || svc.Spec.Type == corev1.ServiceTypeExternalName {
		return pods
	}
	selector := labels.SelectorFromSet(svc.Spec.Selector)
	list, err := b.client.CoreV1().Pods(svc.Namespace).List(b.ctx, metav1.ListOptions{
		LabelSelector: selector.String(),
		Limit:         resourceGraphNodeLimit,
	})
	if err != nil {
		b.warn("Pod", err)
		return pods
	}
	if list.Continue != "" {
		b.truncate()
	}
	for i := range list.Items {
		pod := &list.Items[i]
		if pod.Namespace != svc.Namespace || !selector.Matches(labels.Set(pod.Labels)) {
			continue
		}
		podID := b.addNode("Pod", pod, string(pod.Status.Phase))
		if podID == "" {
			return pods
		}
		b.edge(svcID, podID, "selector")
		b.addPodOwners(pod, podID)
		pods = append(pods, pod)
	}
	return pods
}

func (b *resourceGraphBuilder) addServiceIngresses(svc *corev1.Service, svcID string) {
	if svcID == "" {
		return
	}
	ingresses, err := b.client.NetworkingV1().Ingresses(svc.Namespace).List(b.ctx, metav1.ListOptions{Limit: resourceGraphNodeLimit})
	if err != nil {
		b.warn("Ingress", err)
		return
	}
	if ingresses.Continue != "" {
		b.truncate()
	}
	for i := range ingresses.Items {
		ing := &ingresses.Items[i]
		if ing.Namespace == svc.Namespace && ingressReferencesService(ing, svc.Name) {
			b.edge(b.addNode("Ingress", ing, "Ingress"), svcID, "backend")
		}
	}
}

func (b *resourceGraphBuilder) ingressDependencies(ing *networkingv1.Ingress, ingID string) []*corev1.Pod {
	pods := []*corev1.Pod{}
	seenPods := map[string]bool{}
	seenServices := map[string]bool{}
	for _, tls := range ing.Spec.TLS {
		if tls.SecretName != "" {
			b.edge(ingID, b.resolveReference("Secret", ing.Namespace, tls.SecretName), "tls")
		}
	}
	addService := func(serviceName string) {
		if serviceName == "" || seenServices[serviceName] {
			return
		}
		seenServices[serviceName] = true
		svc, err := b.client.CoreV1().Services(ing.Namespace).Get(b.ctx, serviceName, metav1.GetOptions{})
		if err != nil {
			b.warn("Service", err)
			return
		}
		if svc.Namespace != ing.Namespace || svc.Name != serviceName {
			b.warn("Service", errResourceGraphIdentityChanged)
			return
		}
		svcType := string(svc.Spec.Type)
		if svcType == "" {
			svcType = "ClusterIP"
		}
		svcID := b.addNode("Service", svc, svcType)
		b.edge(ingID, svcID, "backend")
		for _, pod := range b.servicePods(svc, svcID) {
			key := string(pod.UID)
			if !seenPods[key] {
				seenPods[key] = true
				pods = append(pods, pod)
			}
		}
	}
	if ing.Spec.DefaultBackend != nil && ing.Spec.DefaultBackend.Service != nil {
		addService(ing.Spec.DefaultBackend.Service.Name)
	}
	for _, rule := range ing.Spec.Rules {
		if rule.HTTP == nil {
			continue
		}
		for _, path := range rule.HTTP.Paths {
			if path.Backend.Service != nil {
				addService(path.Backend.Service.Name)
			}
		}
	}
	return pods
}

func (b *resourceGraphBuilder) addPodReferences(pod *corev1.Pod) {
	podID := b.addNode("Pod", pod, string(pod.Status.Phase))
	link := func(kind, name, relation string) {
		if name == "" {
			return
		}
		namespace := pod.Namespace
		if kind == "Node" {
			namespace = ""
		}
		b.edge(podID, b.resolveReference(kind, namespace, name), relation)
	}
	link("Node", pod.Spec.NodeName, "scheduled-on")
	for _, volume := range pod.Spec.Volumes {
		if volume.PersistentVolumeClaim != nil {
			link("PersistentVolumeClaim", volume.PersistentVolumeClaim.ClaimName, "pvc")
		}
		if volume.ConfigMap != nil {
			link("ConfigMap", volume.ConfigMap.Name, "config")
		}
		if volume.Secret != nil {
			link("Secret", volume.Secret.SecretName, "config")
		}
		if volume.Projected != nil {
			for _, source := range volume.Projected.Sources {
				if source.ConfigMap != nil {
					link("ConfigMap", source.ConfigMap.Name, "config")
				}
				if source.Secret != nil {
					link("Secret", source.Secret.Name, "config")
				}
			}
		}
	}
	containers := append(append([]corev1.Container{}, pod.Spec.Containers...), pod.Spec.InitContainers...)
	for _, container := range pod.Spec.EphemeralContainers {
		containers = append(containers, corev1.Container{Env: container.Env, EnvFrom: container.EnvFrom})
	}
	for _, container := range containers {
		for _, env := range container.Env {
			if env.ValueFrom == nil {
				continue
			}
			if env.ValueFrom.ConfigMapKeyRef != nil {
				link("ConfigMap", env.ValueFrom.ConfigMapKeyRef.Name, "config")
			}
			if env.ValueFrom.SecretKeyRef != nil {
				link("Secret", env.ValueFrom.SecretKeyRef.Name, "config")
			}
		}
		for _, env := range container.EnvFrom {
			if env.ConfigMapRef != nil {
				link("ConfigMap", env.ConfigMapRef.Name, "config")
			}
			if env.SecretRef != nil {
				link("Secret", env.SecretRef.Name, "config")
			}
		}
	}
	for _, secret := range pod.Spec.ImagePullSecrets {
		link("Secret", secret.Name, "config")
	}
}

func (b *resourceGraphBuilder) resolveReference(kind, namespace, name string) string {
	key := kind + "/" + namespace + "/" + name
	if id, exists := b.resolved[key]; exists {
		return id
	}
	b.resolved[key] = ""
	if len(b.nodes) >= resourceGraphNodeLimit {
		b.truncate()
		return ""
	}
	var object metav1.Object
	var err error
	switch kind {
	case "Node":
		object, err = b.client.CoreV1().Nodes().Get(b.ctx, name, metav1.GetOptions{})
	case "PersistentVolumeClaim":
		object, err = b.client.CoreV1().PersistentVolumeClaims(namespace).Get(b.ctx, name, metav1.GetOptions{})
	case "ConfigMap":
		object, err = b.client.CoreV1().ConfigMaps(namespace).Get(b.ctx, name, metav1.GetOptions{})
	case "Secret":
		// Values are deliberately discarded; graph responses contain only refs.
		object, err = b.client.CoreV1().Secrets(namespace).Get(b.ctx, name, metav1.GetOptions{})
	}
	if err != nil {
		b.warn(kind, err)
		return ""
	}
	if object == nil || object.GetNamespace() != namespace || object.GetName() != name {
		b.warn(kind, errResourceGraphIdentityChanged)
		return ""
	}
	id := b.addNode(kind, object, "")
	b.resolved[key] = id
	return id
}
