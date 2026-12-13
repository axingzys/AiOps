package server

import (
	"encoding/base64"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// Admission errors can contain submitted values, including values under arbitrary
// Secret keys. Never include their text in responses or persisted history.
func secretSafeError(err error) string {
	if err == nil {
		return ""
	}
	return "Secret 操作失败，请检查格式、权限及准入策略；错误详情已隐藏以保护敏感值"
}

func handleSecretError(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	message := secretSafeError(err)
	switch {
	case apierrors.IsNotFound(err):
		status, message = 404, "Secret 不存在"
	case apierrors.IsForbidden(err):
		status, message = 403, "没有操作 Secret 的权限"
	case apierrors.IsUnauthorized(err):
		status, message = 401, "集群凭据无效或已过期"
	case apierrors.IsConflict(err):
		status, message = 409, "Secret 已变更，请刷新后重新编辑"
	case apierrors.IsInvalid(err), apierrors.IsBadRequest(err):
		status = 400
	}
	c.JSON(status, gin.H{"code": status, "message": message})
}

func resourceYAMLSafeError(desc ResourceYAMLDescriptor, err error) string {
	if desc.Sensitive {
		return secretSafeError(err)
	}
	return err.Error()
}

func secretValueMaps(obj map[string]interface{}) []map[string]interface{} {
	data, _ := obj["data"].(map[string]interface{})
	plain, _ := obj["stringData"].(map[string]interface{})
	metadata, _ := obj["metadata"].(map[string]interface{})
	annotations, _ := metadata["annotations"].(map[string]interface{})
	return []map[string]interface{}{data, plain, annotations}
}

func prepareSecretMergePatch(live *v1.Secret, desired map[string]interface{}) error {
	metadata, ok := desired["metadata"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("缺少 metadata")
	}
	if metadata["uid"] != string(live.UID) || metadata["resourceVersion"] != live.ResourceVersion {
		return apierrors.NewConflict(v1.Resource("secrets"), live.Name, fmt.Errorf("请刷新 Secret 后重新编辑"))
	}
	data := map[string]interface{}{}
	for key, value := range live.Data {
		data[key] = base64.StdEncoding.EncodeToString(value)
	}
	annotations := map[string]interface{}{}
	for key, value := range live.Annotations {
		annotations[key] = value
	}
	liveMap := map[string]interface{}{"data": data, "metadata": map[string]interface{}{"annotations": annotations}}
	if err := mergeResourceYAMLRedactedSecretValues(liveMap, desired); err != nil {
		return err
	}
	delete(metadata, "uid")
	for _, key := range []string{"selfLink", "creationTimestamp", "deletionTimestamp", "deletionGracePeriodSeconds", "generation", "managedFields"} {
		delete(metadata, key)
	}
	return nil
}

func redactSecretHistory(history *model.ResourceYAMLHistory) {
	history.BeforeYAML, history.AfterYAML = "", ""
	history.DiffSummary = `["Secret 内容已隐藏"]`
	if history.ErrorMessage != "" {
		history.ErrorMessage = "Secret 操作失败，错误详情已隐藏"
	}
	history.Redacted = true
}
