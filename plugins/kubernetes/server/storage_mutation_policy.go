package server

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// Storage identities are mandatory on every legacy and YAML write. Never
// substitute a newly fetched version for the version reviewed by the caller.
func validateStorageMutationIdentity(desired, live metav1.Object, namespace, name string) error {
	if desired.GetName() != name || desired.GetNamespace() != namespace {
		return fmt.Errorf("请求路径与资源名称/命名空间不一致")
	}
	if desired.GetUID() == "" || desired.GetResourceVersion() == "" {
		return fmt.Errorf("缺少 UID 或 resourceVersion，请重新读取资源后提交")
	}
	if desired.GetUID() != live.GetUID() || desired.GetResourceVersion() != live.GetResourceVersion() {
		return fmt.Errorf("资源身份或版本已变化，请刷新后重新审核")
	}
	return nil
}

func writeStorageIdentityError(c *gin.Context, err error) {
	c.JSON(http.StatusConflict, gin.H{"code": 409, "reasonCode": "RESOURCE_VERSION_CONFLICT", "message": err.Error()})
}

func storageDeleteOptions(c *gin.Context) (metav1.DeleteOptions, bool) {
	uid, rv := c.Query("uid"), c.Query("resourceVersion")
	if uid == "" || rv == "" {
		c.JSON(http.StatusBadRequest, gin.H{"code": 400, "reasonCode": "IDENTITY_REQUIRED", "message": "删除必须携带 UID 与 resourceVersion，请重新读取资源"})
		return metav1.DeleteOptions{}, false
	}
	identity := types.UID(uid)
	return metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &identity, ResourceVersion: &rv}}, true
}

func storageYAMLResource(resource string) bool {
	return resource == "persistentvolumeclaims" || resource == "persistentvolumes" || resource == "storageclasses"
}

func (h *ResourceHandler) requireStorageClassCreatePolicy(c *gin.Context, actor uint) bool {
	if !storageClassApplyEnabled() {
		c.JSON(http.StatusForbidden, gin.H{"code": 403, "reasonCode": "ACTION_DISABLED", "message": "StorageClass 提交功能未启用，仅支持生成 YAML 和 dry-run"})
		return false
	}
	return h.requireStorageClassTemplateAdmin(c, actor)
}
