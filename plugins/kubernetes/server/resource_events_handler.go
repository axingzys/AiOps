package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

type resourceStreamEvent struct {
	name string
	data interface{}
}
type resourceEventsHandler struct {
	configForUser func(context.Context, uint, uint) (*rest.Config, error)
	mu            sync.Mutex
	active        map[uint]int
}

func registerResourceEventsRoutes(router *gin.RouterGroup, clusters *service.ClusterService) {
	h := &resourceEventsHandler{configForUser: clusters.GetRESTConfigForUser, active: map[uint]int{}}
	router.GET("/clusters/:id/resource-events", h.Stream)
}

func resourceStreamKinds(raw string) ([]searchResourceType, error) {
	if raw == "" {
		kinds := make([]searchResourceType, 0, len(searchResourceTypes))
		for _, kind := range searchResourceTypes {
			if kind.Namespaced && kind.Streamable {
				kinds = append(kinds, kind)
			}
		}
		return kinds, nil
	}
	kinds := []searchResourceType{}
	seen := map[string]bool{}
	for _, name := range strings.Split(raw, ",") {
		if seen[name] {
			continue
		}
		seen[name] = true
		found := false
		for _, kind := range searchResourceTypes {
			if name == kind.Kind && kind.Namespaced && kind.Streamable {
				kinds = append(kinds, kind)
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("不支持的资源类型")
		}
	}
	return kinds, nil
}

func canStreamResources(ctx context.Context, config *rest.Config, kinds []searchResourceType, namespace string) bool {
	copy := rest.CopyConfig(config)
	copy.Timeout = 5 * time.Second
	client, err := kubernetes.NewForConfig(copy)
	if err != nil {
		return false
	}
	for _, kind := range kinds {
		for _, verb := range []string{"list", "watch"} {
			result, err := client.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authorizationv1.ResourceAttributes{Namespace: namespace, Verb: verb, Group: kind.GVR.Group, Version: kind.GVR.Version, Resource: kind.GVR.Resource}}}, metav1.CreateOptions{})
			if err != nil || result == nil || !result.Status.Allowed || result.Status.Denied || result.Status.EvaluationError != "" {
				return false
			}
		}
	}
	return true
}

func encodeResourceStreamEvent(event resourceStreamEvent) []byte {
	data, err := json.Marshal(event.data)
	if err != nil {
		return nil
	}
	return []byte("event: " + event.name + "\ndata: " + string(data) + "\n\n")
}

func (h *resourceEventsHandler) Stream(c *gin.Context) {
	userID, ok := GetCurrentUserID(c)
	if !ok {
		return
	}
	clusterID, err := strconv.ParseUint(c.Param("id"), 10, 32)
	namespace := c.Query("namespace")
	kinds, kindErr := resourceStreamKinds(c.Query("kinds"))
	if err != nil || clusterID == 0 || namespace == "" || len(validation.IsDNS1123Label(namespace)) > 0 || kindErr != nil {
		c.JSON(400, gin.H{"code": 400, "message": "实时订阅需要一个有效集群、明确命名空间和受支持类型"})
		return
	}
	h.mu.Lock()
	total := 0
	for _, count := range h.active {
		total += count
	}
	if h.active[userID] >= 2 || total >= 64 {
		h.mu.Unlock()
		c.JSON(429, gin.H{"code": 429, "message": "实时连接已达到上限"})
		return
	}
	h.active[userID]++
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.active[userID]--
		if h.active[userID] == 0 {
			delete(h.active, userID)
		}
		h.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Minute)
	defer cancel()
	config, err := h.configForUser(ctx, uint(clusterID), userID)
	if err != nil || !canStreamResources(ctx, config, kinds, namespace) {
		c.JSON(403, gin.H{"code": 403, "message": "无法确认当前资源订阅权限"})
		return
	}
	client, err := dynamic.NewForConfig(config)
	if err != nil {
		c.JSON(503, gin.H{"code": 503, "message": "无法建立集群订阅"})
		return
	}
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-store")
	c.Header("X-Accel-Buffering", "no")
	send := func(event resourceStreamEvent) bool {
		// Bound socket writes as well as the event queue. A blocked browser must
		// not retain goroutines or delay authorization checks indefinitely.
		_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Now().Add(5 * time.Second))
		_, err := c.Writer.Write(encodeResourceStreamEvent(event))
		if err != nil {
			return false
		}
		c.Writer.Flush()
		return true
	}
	if c.GetHeader("Last-Event-ID") != "" {
		send(resourceStreamEvent{"resync-required", gin.H{"reason": "cursor-not-retained"}})
		return
	}
	if !send(resourceStreamEvent{"sync-status", gin.H{"status": "initializing"}}) {
		return
	}
	queue := make(chan resourceStreamEvent, 256)
	overflow := make(chan struct{}, 1)
	watches := []watch.Interface{}
	defer func() {
		for _, stream := range watches {
			stream.Stop()
		}
	}()
	for _, kind := range kinds {
		listCtx, listCancel := context.WithTimeout(ctx, 10*time.Second)
		// Only the List resourceVersion is retained; the initial object bodies
		// never enter the application stream or a shared index.
		list, listErr := client.Resource(kind.GVR).Namespace(namespace).List(listCtx, metav1.ListOptions{Limit: 500})
		listCancel()
		if listErr != nil {
			send(resourceStreamEvent{"resync-required", gin.H{"reason": "list-failed"}})
			return
		}
		timeout := int64(300)
		stream, watchErr := client.Resource(kind.GVR).Namespace(namespace).Watch(ctx, metav1.ListOptions{ResourceVersion: list.GetResourceVersion(), AllowWatchBookmarks: true, TimeoutSeconds: &timeout})
		if watchErr != nil {
			send(resourceStreamEvent{"resync-required", gin.H{"reason": "watch-unavailable"}})
			return
		}
		watches = append(watches, stream)
		go func(kind searchResourceType, stream watch.Interface) {
			for {
				select {
				case <-ctx.Done():
					return
				case event, open := <-stream.ResultChan():
					if !open || event.Type == watch.Error {
						select {
						case overflow <- struct{}{}:
						default:
						}
						return
					}
					if event.Type == watch.Bookmark {
						continue
					}
					obj, ok := event.Object.(*unstructured.Unstructured)
					if !ok {
						continue
					}
					name := ""
					switch event.Type {
					case watch.Added:
						name = "resource-added"
					case watch.Modified:
						name = "resource-updated"
					case watch.Deleted:
						name = "resource-deleted"
					default:
						continue
					}
					item := resourceStreamEvent{name, searchObjectSummary(uint(clusterID), kind, *obj, time.Now().UTC())}
					select {
					case queue <- item:
					case <-ctx.Done():
						return
					default:
						select {
						case overflow <- struct{}{}:
						default:
						}
						return
					}
				}
			}
		}(kind, stream)
	}
	if !send(resourceStreamEvent{"sync-status", gin.H{"status": "watching", "refreshRequired": true}}) {
		return
	}
	flush := time.NewTicker(time.Second)
	defer flush.Stop()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	authorized := func() bool {
		checkCtx, done := context.WithTimeout(ctx, 10*time.Second)
		defer done()
		current, err := h.configForUser(checkCtx, uint(clusterID), userID)
		return err == nil && canStreamResources(checkCtx, current, kinds, namespace)
	}
	for {
		select {
		case <-ctx.Done():
			if c.Request.Context().Err() == nil {
				send(resourceStreamEvent{"resync-required", gin.H{"reason": "connection-expired"}})
			}
			return
		case <-overflow:
			send(resourceStreamEvent{"resync-required", gin.H{"reason": "watch-window-or-queue-expired"}})
			return
		case <-heartbeat.C:
			if !authorized() {
				send(resourceStreamEvent{"authorization-changed", gin.H{"reason": "reauthorization-failed"}})
				return
			}
			if !send(resourceStreamEvent{"heartbeat", gin.H{"observedAt": time.Now().UTC()}}) {
				return
			}
		case <-flush.C:
			count := len(queue)
			if count == 0 {
				continue
			}
			if !authorized() {
				send(resourceStreamEvent{"authorization-changed", gin.H{"reason": "reauthorization-failed"}})
				return
			}
			for i := 0; i < count; i++ {
				select {
				case event := <-queue:
					if !send(event) {
						return
					}
				default:
				}
			}
		}
	}
}
