package service

import (
	"context"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	"strings"
	"time"
)

type StorageActionCapability struct {
	Available          bool   `json:"available"`
	EnvironmentEnabled bool   `json:"environmentEnabled"`
	PolicyEnabled      bool   `json:"policyEnabled"`
	PolicyRevision     string `json:"policyRevision"`
	ReasonCode         string `json:"reasonCode,omitempty"`
	Message            string `json:"message,omitempty"`
}
type StorageCapabilities struct {
	PlatformAdmin bool                               `json:"platformAdmin"`
	Actions       map[string]StorageActionCapability `json:"actions"`
	ObservedAt    string                             `json:"observedAt"`
}

func (s *StoragePlanService) Capabilities(ctx context.Context, actor, cluster uint, ns, name string) (*StorageCapabilities, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if ns != "" && len(validation.IsDNS1123Label(ns)) != 0 || name != "" && len(validation.IsDNS1123Subdomain(name)) != 0 {
		return nil, ErrResourceOperationInvalid
	}
	cfg, err := s.config(ctx, actor, cluster)
	if err != nil {
		return nil, err
	}
	k, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	admin, err := CurrentPlatformAdministrator(ctx, s.db, actor)
	if err != nil {
		return nil, err
	}
	r := &StorageCapabilities{PlatformAdmin: admin, Actions: map[string]StorageActionCapability{}, ObservedAt: time.Now().UTC().Format(time.RFC3339)}
	for _, a := range storageActions {
		p, e := StorageCurrentActionPolicy(ctx, s.db, cluster, a)
		cap := StorageActionCapability{EnvironmentEnabled: storageEnvEnabled(a), PolicyEnabled: p.Enabled, PolicyRevision: storagePolicyRevisionString(p)}
		switch {
		case e != nil:
			cap.ReasonCode = "POLICY_UNAVAILABLE"
			cap.Message = "共享动作策略无法核实"
		case !cap.EnvironmentEnabled:
			cap.ReasonCode = "ENVIRONMENT_DISABLED"
			cap.Message = "部署开关未启用"
		case !p.Enabled:
			cap.ReasonCode = "POLICY_DISABLED"
			cap.Message = "当前集群动作策略未启用"
		case a == "storageclass.create" && !admin:
			cap.ReasonCode = "PLATFORM_ADMIN_REQUIRED"
			cap.Message = "存储类创建仅限有效平台管理员"
		case a != "storageclass.create" && ns == "":
			cap.ReasonCode = "NAMESPACE_REQUIRED"
			cap.Message = "请先选择 Namespace"
		default:
			if _, _, e = storagePlanCurrentKey(); e != nil && a != storageMetadataAction {
				cap.ReasonCode = "PLAN_KEY_UNAVAILABLE"
				cap.Message = "计划加密密钥未配置"
			} else {
				kind := storageActionKind(a)
				if a == storageMetadataAction {
					kind = "PersistentVolumeClaim"
				}
				target := storageAddress(cluster, kind, ns, name)
				if kind == "StorageClass" {
					target.Namespace = ""
				}
				verb := "create"
				if a == "pvc.expand" || a == storageMetadataAction {
					verb = "patch"
				}
				if a == "snapshot.delete" {
					verb = "delete"
				}
				if e = storageSSAR(ctx, k, target, verb); e == nil {
					e = storageSSAR(ctx, k, target, "get")
				}
				if e != nil {
					cap.ReasonCode = "RESOURCE_FORBIDDEN"
					cap.Message = "当前账号没有此资源动作的权限"
				} else if target.Resource == "" {
					cap.ReasonCode = "ACTION_UNAVAILABLE"
					cap.Message = "当前集群尚未提供此功能"
				} else if strings.HasPrefix(a, "snapshot.") {
					if e = storageDiscoveryScope(k, "VolumeSnapshot"); e != nil {
						cap.ReasonCode = "SNAPSHOT_API_UNAVAILABLE"
						cap.Message = "Snapshot API 未提供或不可访问"
					} else {
						cap.Available = true
						cap.Message = "允许进行预检查；实际支持情况由驱动执行状态核验"
					}
				} else {
					cap.Available = true
				}
			}
		}
		r.Actions[a] = cap
	}
	return r, nil
}
