package sslcert

import (
	"context"
	"encoding/json"
	"fmt"

	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"github.com/ydcloud-dy/opshub/plugins/ssl-cert/deployer"
	"github.com/ydcloud-dy/opshub/plugins/ssl-cert/model"
	"github.com/ydcloud-dy/opshub/plugins/ssl-cert/service"
	"gorm.io/gorm"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

func newDeploymentAuthorizer(db *gorm.DB) func(context.Context, *model.DeployConfig, bool) error {
	hosts := rbacdata.NewAssetPermissionRepo(db)
	clusters := k8sservice.NewClusterService(db)
	return func(ctx context.Context, config *model.DeployConfig, write bool) error {
		actor := deployer.DeploymentActor(ctx)
		if actor == 0 {
			return service.ErrDeploymentAccessDenied
		}
		if !write {
			if admin, err := k8sservice.CurrentPlatformAdministrator(ctx, db, actor); err == nil && admin {
				return nil
			}
		}
		// Auto-deploy creates a standing scheduled credential use.
		if config.AutoDeploy && write {
			admin, err := k8sservice.CurrentPlatformAdministrator(ctx, db, actor)
			if err != nil || !admin {
				return service.ErrDeploymentAccessDenied
			}
		}
		switch config.DeployType {
		case model.DeployTypeNginxSSH:
			target, err := deployer.ParseNginxTarget(config.TargetConfig)
			if err != nil {
				return err
			}
			allowed, err := hosts.CheckHostOperationPermission(ctx, actor, target.HostID, rbacbiz.PermissionFile|rbacbiz.PermissionTerminal)
			if err != nil || !allowed {
				return service.ErrDeploymentAccessDenied
			}
			return nil
		case model.DeployTypeK8sSecret:
			var target model.K8sSecretConfig
			if err := json.Unmarshal([]byte(config.TargetConfig), &target); err != nil || target.ClusterID == 0 ||
				len(validation.IsDNS1123Label(target.Namespace)) != 0 || len(validation.IsDNS1123Subdomain(target.SecretName)) != 0 {
				return fmt.Errorf("无效的 Kubernetes 证书部署目标")
			}
			client, err := clusters.GetClientsetForUser(ctx, target.ClusterID, actor)
			if err != nil {
				return service.ErrDeploymentAccessDenied
			}
			can := func(verb, group, resource, name string) bool {
				allowed, err := k8sservice.UserCanResource(ctx, client, verb, group, resource, target.Namespace, name)
				return err == nil && allowed
			}
			if !can("get", "", "secrets", target.SecretName) {
				return service.ErrDeploymentAccessDenied
			}
			if !write {
				return nil
			}
			_, err = client.CoreV1().Secrets(target.Namespace).Get(ctx, target.SecretName, metav1.GetOptions{})
			switch {
			case err == nil && can("update", "", "secrets", target.SecretName):
			case apierrors.IsNotFound(err) && can("create", "", "secrets", ""):
			default:
				return service.ErrDeploymentAccessDenied
			}
			if target.TriggerRollout {
				for _, name := range target.Deployments {
					if len(validation.IsDNS1123Subdomain(name)) != 0 || !can("get", "apps", "deployments", name) || !can("update", "apps", "deployments", name) {
						return service.ErrDeploymentAccessDenied
					}
				}
			}
			return nil
		default:
			return deployer.ErrUnsupportedDeployType
		}
	}
}
