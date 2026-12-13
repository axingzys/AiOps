package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

func debugTerminalOriginAllowed(request *http.Request) bool {
	origin, err := url.Parse(request.Header.Get("Origin"))
	if err != nil || origin.Host == "" || origin.User != nil || origin.RawQuery != "" || origin.Fragment != "" || origin.Path != "" || origin.Scheme != "https" && origin.Scheme != "http" {
		return false
	}
	if configured := strings.TrimSpace(os.Getenv("OPSHUB_PUBLIC_ORIGIN")); configured != "" {
		public, err := url.Parse(configured)
		return err == nil && origin.Scheme == public.Scheme && origin.Host == public.Host
	}
	// Same-host development is allowed. A public reverse proxy with a different
	// Host must explicitly configure OPSHUB_PUBLIC_ORIGIN.
	return strings.EqualFold(origin.Host, request.Host)
}

func (h *ResourceHandler) checkPodTerminalAccess(ctx context.Context, actor, cluster uint, namespace, podName, container, podUID, debugID string) error {
	if debugID != "" {
		_, err := service.NewDebugSessionService(h.db, h.clusterService).AuthorizeTerminal(ctx, actor, cluster, debugID, namespace, podName, podUID, container)
		return err
	}
	config, err := h.clusterService.GetRESTConfigForUser(ctx, cluster, actor)
	if err != nil {
		return err
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return err
	}
	pod, err := client.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if string(pod.UID) != podUID || !podContainerIsRunning(pod, container) {
		return errors.New("目标 Pod 或容器已变化")
	}
	review, err := client.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authorizationv1.ResourceAttributes{Namespace: namespace, Resource: "pods", Subresource: "exec", Name: podName, Verb: "create"}}}, metav1.CreateOptions{})
	if err != nil || !review.Status.Allowed || review.Status.Denied || review.Status.EvaluationError != "" {
		return service.ErrClusterAccessDenied
	}
	return nil
}
