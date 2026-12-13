package server

import (
	"encoding/json"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

var loggingResourceName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)

// Resource suggestions use the caller's Kubernetes identity and the same
// namespace/log grant as queries; the Loki observer cannot expand that scope.
func (h *AddonHandler) GetLoggingResources(c *gin.Context) {
	_, ok := parseClusterIDParam(c, "clusterId")
	if !ok {
		return
	}
	resource, namespace := c.Query("resource"), c.Query("namespace")
	scope, authorized := loggingScope(c.Request.Context())
	if !authorized {
		writeLoggingError(c, http.StatusForbidden, errorCodeLoggingPermissionDenied, "没有日志读取权限")
		return
	}
	if resource == "namespace" && !scope.AllNamespaces {
		c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"items": scope.Namespaces, "truncated": false}})
		return
	}
	path := "/api/v1/namespaces"
	if resource != "namespace" {
		if !validLoggingResourceName(namespace) {
			writeLoggingError(c, 400, errorCodeLoggingInvalid, "请选择有效命名空间")
			return
		}
		if err := requireLoggingNamespace(c.Request.Context(), namespace); err != nil {
			writeLoggingQueryPlanError(c, err)
			return
		}
		path += "/" + namespace
		switch resource {
		case "pod":
			path += "/pods"
		case "container":
			pod := c.Query("pod")
			if !validLoggingResourceName(pod) {
				writeLoggingError(c, 400, errorCodeLoggingInvalid, "请选择有效 Pod")
				return
			}
			path += "/pods/" + pod
		case "workload":
			kinds := map[string]string{"Deployment": "apps/v1/deployments", "StatefulSet": "apps/v1/statefulsets", "DaemonSet": "apps/v1/daemonsets", "Job": "batch/v1/jobs", "CronJob": "batch/v1/cronjobs"}
			kind, exists := kinds[c.Query("kind")]
			if !exists {
				writeLoggingError(c, 400, errorCodeLoggingInvalid, "不支持的工作负载类型")
				return
			}
			// kind values are constants, with the resource after the last slash.
			parts := strings.Split(kind, "/")
			group, name := strings.Join(parts[:2], "/"), parts[2]
			path = "/apis/" + group + "/namespaces/" + namespace + "/" + name
		default:
			writeLoggingError(c, 400, errorCodeLoggingInvalid, "不支持的资源类型")
			return
		}
	}
	client, err := loggingActorClient(c.Request.Context())
	if err != nil {
		writeLoggingError(c, http.StatusForbidden, errorCodeLoggingPermissionDenied, "无法验证资源读取权限")
		return
	}
	req := client.CoreV1().RESTClient().Get().AbsPath(path).Timeout(10 * time.Second)
	if resource != "container" {
		req = req.Param("limit", "500")
	}
	raw, err := req.DoRaw(c.Request.Context())
	if err != nil {
		HandleK8sError(c, err, "日志资源候选")
		return
	}
	var response struct {
		Metadata struct {
			Continue string `json:"continue"`
		} `json:"metadata"`
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
		} `json:"items"`
		Spec struct {
			Containers []struct {
				Name string `json:"name"`
			} `json:"containers"`
			InitContainers []struct {
				Name string `json:"name"`
			} `json:"initContainers"`
			EphemeralContainers []struct {
				Name string `json:"name"`
			} `json:"ephemeralContainers"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		writeLoggingClientError(c, err)
		return
	}
	names := []string{}
	for _, item := range response.Items {
		names = append(names, item.Metadata.Name)
	}
	for _, item := range append(append(response.Spec.Containers, response.Spec.InitContainers...), response.Spec.EphemeralContainers...) {
		names = append(names, item.Name)
	}
	sort.Strings(names)
	c.JSON(http.StatusOK, gin.H{"code": 0, "data": gin.H{"items": names, "truncated": response.Metadata.Continue != ""}})
}

func validLoggingResourceName(name string) bool {
	return len(name) > 0 && len(name) <= 253 && loggingResourceName.MatchString(name)
}
