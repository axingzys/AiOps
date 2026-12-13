package server

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"k8s.io/client-go/kubernetes"
)

// Shared cluster reports need both a platform grant and its current live
// Kubernetes read capability. Stored role names alone never survive revocation.
func (h *AddonHandler) checkCurrentWorkbenchAccess(ctx context.Context, clusterID, userID uint) error {
	if err := checkCapabilityWorkbenchClusterWideReadAccess(ctx, h.db, clusterID, userID); err != nil {
		return err
	}
	admin, err := service.CurrentPlatformAdministrator(ctx, h.db, userID)
	if err != nil {
		return err
	}
	if admin {
		return nil
	}
	if h.clusterService == nil {
		return errCapabilityV2ClusterReadDenied
	}
	if err := h.clusterService.CheckUserResourceMembership(ctx, clusterID, userID); err != nil {
		return errCapabilityV2ClusterReadDenied
	}
	client, err := h.clusterService.GetClientsetForUser(ctx, clusterID, userID)
	if err != nil {
		return err
	}
	return confirmWorkbenchClusterRead(ctx, client)
}

func confirmWorkbenchClusterRead(ctx context.Context, client kubernetes.Interface) error {
	for _, resource := range []struct{ group, name string }{
		{"", "pods"}, {"", "nodes"}, {"", "namespaces"}, {"", "services"}, {"", "endpoints"},
		{"apps", "deployments"}, {"apps", "daemonsets"},
		{"networking.k8s.io", "ingresses"}, {"networking.k8s.io", "ingressclasses"},
		{"discovery.k8s.io", "endpointslices"},
	} {
		allowed, err := service.UserCanResource(ctx, client, "list", resource.group, resource.name, "", "")
		if err != nil {
			return err
		}
		if !allowed {
			return errCapabilityV2ClusterReadDenied
		}
	}
	return nil
}

// An immutable network snapshot may contain arbitrary Gateway/certificate/plugin
// CRDs and derived diagnostics. Until snapshots can be filtered per resource,
// require the actor's actual global list wildcard, not merely built-in reads.
func confirmTrafficGovernanceFullRead(ctx context.Context, client kubernetes.Interface) error {
	allowed, err := service.UserCanResource(ctx, client, "list", "*", "*", "", "")
	if err != nil {
		return err
	}
	if !allowed {
		return errCapabilityV2ClusterReadDenied
	}
	return nil
}

func (h *AddonHandler) requireTrafficGovernanceWorkbenchReadAccess(c *gin.Context) {
	clusterID, ok := parseClusterIDParam(c, "id")
	if !ok || !h.authorizeCapabilityWorkbenchRequest(c, clusterID) {
		c.Abort()
		return
	}
	actor, ok := GetCurrentUserID(c)
	if !ok {
		c.Abort()
		return
	}
	admin, err := service.CurrentPlatformAdministrator(c.Request.Context(), h.db, actor)
	if err == nil && !admin {
		if h.clusterService == nil {
			err = errCapabilityV2ClusterReadDenied
		} else {
			var client *kubernetes.Clientset
			client, err = h.clusterService.GetClientsetForUser(c.Request.Context(), clusterID, actor)
			if err == nil {
				err = confirmTrafficGovernanceFullRead(c.Request.Context(), client)
			}
		}
	}
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"code": 403, "errorCode": "NETWORK_SNAPSHOT_ACCESS_DENIED", "message": "整集群网络快照包含扩展资源，当前账号无完整读取权限"})
		c.Abort()
		return
	}
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), capabilityWorkbenchReadContextKey{}, true))
	c.Next()
}
