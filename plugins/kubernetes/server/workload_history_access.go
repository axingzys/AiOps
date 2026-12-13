package server

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
)

func (h *ResourceHandler) authorizeLegacyWorkloadHistory(c *gin.Context, clusterID int, namespace, name, kind string) bool {
	group, resource := legacyWorkloadResource(kind)
	if clusterID <= 0 || resource == "" || len(validation.IsDNS1123Label(namespace)) != 0 || len(validation.IsDNS1123Subdomain(name)) != 0 {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "无效的工作负载历史目标"})
		return false
	}
	actor, ok := GetCurrentUserID(c)
	if !ok {
		return false
	}
	ctx := c.Request.Context()
	client, err := h.clusterService.GetClientsetForUser(ctx, uint(clusterID), actor)
	if err != nil {
		if !h.handleGetClientsetError(c, err) {
			c.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "暂时无法检查目标工作负载权限"})
		}
		return false
	}
	allowed, err := service.UserCanResource(ctx, client, "get", group, resource, namespace, name)
	if err != nil || !allowed {
		c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "没有目标工作负载的读取权限"})
		return false
	}
	return true
}

func legacyWorkloadResource(kind string) (string, string) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "deployment", "deployments":
		return "apps", "deployments"
	case "statefulset", "statefulsets":
		return "apps", "statefulsets"
	case "daemonset", "daemonsets":
		return "apps", "daemonsets"
	case "replicaset", "replicasets":
		return "apps", "replicasets"
	case "job", "jobs":
		return "batch", "jobs"
	case "cronjob", "cronjobs":
		return "batch", "cronjobs"
	case "pod", "pods":
		return "", "pods"
	case "replicationcontroller", "replicationcontrollers":
		return "", "replicationcontrollers"
	default:
		return "", ""
	}
}
