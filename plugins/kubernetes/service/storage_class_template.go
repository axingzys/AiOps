package service

import (
	"fmt"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"regexp"
	"sigs.k8s.io/yaml"
	"slices"
	"sort"
	"strings"
)

const (
	storageClassTemplateNFS       = "nfs-subdir"
	storageClassTemplateLocalPath = "local-path"
	storageClassTemplateCSI       = "csi-generic"
)

type StorageClassTemplateRequest struct {
	Template             string                        `json:"template"`
	Name                 string                        `json:"name"`
	Provisioner          string                        `json:"provisioner"`
	ReclaimPolicy        string                        `json:"reclaimPolicy"`
	VolumeBindingMode    string                        `json:"volumeBindingMode"`
	AllowVolumeExpansion *bool                         `json:"allowVolumeExpansion"`
	SetDefault           bool                          `json:"setDefault"`
	Parameters           map[string]string             `json:"parameters"`
	MountOptions         []string                      `json:"mountOptions"`
	Labels               map[string]string             `json:"labels"`
	Annotations          map[string]string             `json:"annotations"`
	AllowedTopologies    []corev1.TopologySelectorTerm `json:"allowedTopologies,omitempty"`
}

func RenderStorageClassTemplate(req StorageClassTemplateRequest) (string, []string, error) {
	templateKey := normalizeStorageClassTemplateKey(req.Template)
	if templateKey == "" {
		templateKey = storageClassTemplateNFS
	}
	if !slices.Contains([]string{storageClassTemplateNFS, storageClassTemplateLocalPath, storageClassTemplateCSI}, templateKey) {
		return "", nil, fmt.Errorf("不支持的 StorageClass 模板: %s", req.Template)
	}

	name := strings.TrimSpace(req.Name)
	if err := validateStorageClassName(name); err != nil {
		return "", nil, err
	}
	provisioner := strings.TrimSpace(req.Provisioner)
	if provisioner == "" {
		provisioner = defaultStorageClassProvisioner(templateKey)
	}
	if templateKey == storageClassTemplateCSI && provisioner == "" {
		return "", nil, fmt.Errorf("通用 CSI 模板必须填写 provisioner")
	}

	reclaimPolicy := normalizeStorageClassReclaimPolicy(req.ReclaimPolicy)
	bindingMode := normalizeStorageClassBindingMode(req.VolumeBindingMode)
	allowExpansion := defaultAllowVolumeExpansion(templateKey)
	if req.AllowVolumeExpansion != nil {
		allowExpansion = *req.AllowVolumeExpansion
	}

	params, warnings, err := sanitizeStorageClassTemplateParameters(templateKey, req.Parameters)
	if err != nil {
		return "", nil, err
	}

	annotations := cleanStorageClassStringMap(req.Annotations)
	if req.SetDefault {
		annotations["storageclass.kubernetes.io/is-default-class"] = "true"
	}
	labels := cleanStorageClassStringMap(req.Labels)
	mountOptions := cleanStorageClassStringList(req.MountOptions)

	sc := storagev1.StorageClass{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "storage.k8s.io/v1",
			Kind:       "StorageClass",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:        name,
			Labels:      nilIfEmptyMap(labels),
			Annotations: nilIfEmptyMap(annotations),
		},
		Provisioner:          provisioner,
		Parameters:           nilIfEmptyMap(params),
		ReclaimPolicy:        &reclaimPolicy,
		VolumeBindingMode:    &bindingMode,
		AllowVolumeExpansion: &allowExpansion,
		MountOptions:         mountOptions,
		AllowedTopologies:    req.AllowedTopologies,
	}

	out, err := yaml.Marshal(sc)
	if err != nil {
		return "", nil, fmt.Errorf("生成 YAML 失败: %w", err)
	}
	return string(out), warnings, nil
}

func normalizeStorageClassTemplateKey(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.ReplaceAll(value, "_", "-")
	switch value {
	case "nfs", "nfs-subdir-external-provisioner":
		return storageClassTemplateNFS
	case "local", "localpath":
		return storageClassTemplateLocalPath
	case "csi", "generic-csi":
		return storageClassTemplateCSI
	default:
		return value
	}
}

func defaultStorageClassProvisioner(templateKey string) string {
	switch templateKey {
	case storageClassTemplateNFS:
		return "cluster.local/nfs-subdir-external-provisioner"
	case storageClassTemplateLocalPath:
		return "rancher.io/local-path"
	default:
		return ""
	}
}

func normalizeStorageClassReclaimPolicy(value string) corev1.PersistentVolumeReclaimPolicy {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "retain":
		return corev1.PersistentVolumeReclaimRetain
	default:
		return corev1.PersistentVolumeReclaimDelete
	}
}

func normalizeStorageClassBindingMode(value string) storagev1.VolumeBindingMode {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "waitforfirstconsumer", "wait_for_first_consumer":
		return storagev1.VolumeBindingWaitForFirstConsumer
	default:
		return storagev1.VolumeBindingImmediate
	}
}

func defaultAllowVolumeExpansion(templateKey string) bool {
	return templateKey != storageClassTemplateLocalPath
}

func sanitizeStorageClassTemplateParameters(templateKey string, params map[string]string) (map[string]string, []string, error) {
	out := map[string]string{}
	warnings := []string{}
	allowed := storageClassTemplateAllowedParameters(templateKey)
	for key, value := range params {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" || value == "" {
			continue
		}
		if storageClassSensitiveKey(key) {
			return nil, nil, fmt.Errorf("参数 %s 命中敏感字段策略，不能写入模板", key)
		}
		if _, ok := allowed[key]; !ok {
			warnings = append(warnings, fmt.Sprintf("参数 %s 不在 %s 模板白名单内，已忽略", key, templateKey))
			continue
		}
		out[key] = value
	}
	sort.Strings(warnings)
	return out, warnings, nil
}

func storageClassTemplateAllowedParameters(templateKey string) map[string]struct{} {
	values := []string{}
	switch templateKey {
	case storageClassTemplateNFS:
		values = []string{"archiveOnDelete", "onDelete", "pathPattern"}
	case storageClassTemplateLocalPath:
		values = []string{"nodePath"}
	case storageClassTemplateCSI:
		values = []string{"type", "fsType", "encrypted", "iops", "throughput", "zones", "csi.storage.k8s.io/fstype"}
	}
	out := make(map[string]struct{}, len(values))
	for _, value := range values {
		out[value] = struct{}{}
	}
	return out
}

var storageClassSensitivePattern = regexp.MustCompile(`(?i)(secret|password|passwd|token|credential|accesskey|secretkey|privatekey|csi\.storage\.k8s\.io/.*secret|storage\.kubernetes\.io/csiprovisioneridentity)`)

func storageClassSensitiveKey(key string) bool {
	return storageClassSensitivePattern.MatchString(strings.TrimSpace(key))
}

func cleanStorageClassStringMap(input map[string]string) map[string]string {
	out := map[string]string{}
	for key, value := range input {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" || value == "" || storageClassSensitiveKey(key) {
			continue
		}
		out[key] = value
	}
	return out
}

func cleanStorageClassStringList(input []string) []string {
	seen := map[string]struct{}{}
	out := []string{}
	for _, value := range input {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func nilIfEmptyMap(input map[string]string) map[string]string {
	if len(input) == 0 {
		return nil
	}
	return input
}

func validateStorageClassName(name string) error {
	if name == "" {
		return fmt.Errorf("StorageClass 名称不能为空")
	}
	if problems := validation.IsDNS1123Subdomain(name); len(problems) > 0 {
		return fmt.Errorf("StorageClass 名称不合法: %s", strings.Join(problems, "; "))
	}
	return nil
}
