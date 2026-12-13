package service

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
)

func (s *NamespaceAccessService) Execute(ctx context.Context, execution *ResourceOperationExecution) (json.RawMessage, error) {
	var payload accessOperationPayload
	if err := s.Validate(ctx, operationRequest(&execution.Operation)); err != nil {
		return nil, ResourceOperationSafeFailure("InvalidGrant", "用户授权任务参数无效")
	}
	_ = json.Unmarshal(execution.Payload, &payload)
	var grant model.NamespaceAccessGrant
	if err := s.db.WithContext(ctx).Where("id = ? AND cluster_id = ? AND operation_id = ?", payload.GrantID, execution.Target.ClusterID, execution.Operation.ID).First(&grant).Error; err != nil {
		return nil, err
	}
	client, cfg, err := s.adminClient(ctx, execution.Operation.ActorID, grant.ClusterID)
	if err != nil {
		return nil, err
	}
	if payload.Action == "revoke" {
		if err := execution.Emit(ctx, "revoking", "正在撤销本记录创建的命名空间授权"); err != nil {
			return nil, err
		}
		if err := cleanupAccessBindings(ctx, client, &grant, execution.Check); err != nil {
			return nil, err
		}
		// Deleting the CSR is housekeeping, not certificate revocation. Loss of
		// the encryption key must never prevent removal of authorization.
		csrRetained := removeAccessCSR(ctx, client, &grant, execution.Check) != nil
		now := time.Now().UTC()
		if err := s.saveAccessResult(ctx, execution, &grant, map[string]any{"state": "revoked", "revoked_at": now, "credential_cipher": ""}, "revoked", grant.RoleName); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"grantId": grant.ID, "state": "revoked", "csrRetained": csrRetained, "message": "本记录的命名空间授权已撤销；证书本身及其他来源的授权不受影响"})
	}
	err = func() error {
		if err := execution.Emit(ctx, "preflight", "正在检查命名空间、角色与已有授权"); err != nil {
			return err
		}
		namespace, err := client.CoreV1().Namespaces().Get(ctx, grant.Namespace, metav1.GetOptions{})
		if err != nil {
			return accessAPIError("检查命名空间失败", err)
		}
		if namespace.DeletionTimestamp != nil || namespace.Status.Phase == corev1.NamespaceTerminating {
			return accessFail("命名空间正在删除，不能创建或修改授权")
		}
		if _, err := client.RbacV1().ClusterRoles().Get(ctx, payload.RoleName, metav1.GetOptions{}); err != nil {
			return accessAPIError("检查预设角色失败", err)
		}
		if err := s.checkIdentity(ctx, client, &grant); err != nil {
			return err
		}
		material, err := openAccessMaterial(&grant)
		if err != nil {
			return err
		}
		defer clear(material.PrivateKey)
		if len(material.Certificate) == 0 {
			if err := s.setAccessState(ctx, execution, &grant, "issuing"); err != nil {
				return err
			}
			if err := execution.Emit(ctx, "issuing", "正在申请并等待集群签发客户端证书"); err != nil {
				return err
			}
			if payload.Action == "retry" {
				if err := removeAccessCSR(ctx, client, &grant, execution.Check); err != nil {
					return err
				}
			}
			material.Certificate, err = issueAccessCertificate(ctx, client, &grant, material, execution.Check)
			if err != nil {
				return err
			}
			cert, err := validateAccessCertificate(&grant, material)
			if err != nil {
				return err
			}
			sealed, err := sealAccessMaterial(&grant, material)
			if err != nil {
				return err
			}
			if err := execution.Check(ctx); err != nil {
				return err
			}
			if err := s.db.WithContext(ctx).Model(&grant).Where("operation_id = ?", execution.Operation.ID).Updates(map[string]any{"credential_cipher": sealed, "expires_at": cert.NotAfter}).Error; err != nil {
				return err
			}
			grant.CredentialCipher = sealed
			grant.ExpiresAt = &cert.NotAfter
		}
		content, err := accessKubeconfig(&grant, cfg, material)
		if err != nil {
			return err
		}
		defer clear(content)
		if err := s.setAccessState(ctx, execution, &grant, "authorizing"); err != nil {
			return err
		}
		if err := execution.Emit(ctx, "authorizing", "正在创建命名空间绑定并移除旧权限"); err != nil {
			return err
		}
		if err := ensureAccessBinding(ctx, client, &grant, payload.RoleName, execution.Check); err != nil {
			return err
		}
		// roleRef is immutable. Use role-specific owned bindings, then remove
		// obsolete bindings before validating the final effective permissions.
		for _, role := range accessRoles {
			if role != payload.RoleName {
				if err := removeAccessBinding(ctx, client, &grant, role, execution.Check); err != nil {
					return err
				}
			}
		}
		if err := execution.Emit(ctx, "verifying", "正在使用新凭据验证用户身份与实际权限范围"); err != nil {
			return err
		}
		var verification error
		err = wait.PollUntilContextTimeout(ctx, time.Second, 15*time.Second, true, func(ctx context.Context) (bool, error) {
			verification = verifyAccessKubeconfig(ctx, content, &grant, payload.RoleName)
			return verification == nil, nil
		})
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if verification != nil {
				return verification
			}
			return err
		}
		if err := s.checkIdentity(ctx, client, &grant); err != nil {
			return err
		}
		if err := checkAccessBinding(ctx, client, &grant, payload.RoleName); err != nil {
			return err
		}
		return s.saveAccessResult(ctx, execution, &grant, map[string]any{"state": "active", "role_name": payload.RoleName}, "activated", payload.RoleName)
	}()
	if err != nil {
		// The task worker owns the lease and keeps uncertain outcomes reserved.
		// Do not claim rollback if cancellation, revoked admin access, a lost
		// lease, or an API failure prevents checking every owned binding.
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if cleanupErr := cleanupAccessBindings(cleanupCtx, client, &grant, execution.Check); cleanupErr != nil {
			return nil, cleanupErr
		}
		_ = removeAccessCSR(cleanupCtx, client, &grant, execution.Check)
		if saveErr := s.saveAccessResult(cleanupCtx, execution, &grant, map[string]any{"state": "failed"}, "failed", payload.RoleName); saveErr != nil {
			return nil, saveErr
		}
		return nil, ResourceOperationSafeFailure("NamespaceAccessFailed", accessFailureMessage(err)+"；本记录的授权绑定已清理")
	}
	return json.Marshal(map[string]any{"grantId": grant.ID, "state": "active", "roleName": payload.RoleName})
}

func cleanupAccessBindings(ctx context.Context, client kubernetes.Interface, grant *model.NamespaceAccessGrant, check func(context.Context) error) error {
	for _, role := range accessRoles {
		if err := removeAccessBinding(ctx, client, grant, role, check); err != nil {
			return err
		}
	}
	return nil
}

func (s *NamespaceAccessService) checkIdentity(ctx context.Context, client kubernetes.Interface, grant *model.NamespaceAccessGrant) error {
	var managed []model.NamespaceAccessGrant
	if err := s.db.WithContext(ctx).Where("cluster_id = ? AND username = ? AND revoked_at IS NULL AND state <> ?", grant.ClusterID, grant.Username, "deleted").Find(&managed).Error; err != nil {
		return err
	}
	return checkAccessIdentity(ctx, client, grant, managed)
}

func (s *NamespaceAccessService) setAccessState(ctx context.Context, execution *ResourceOperationExecution, grant *model.NamespaceAccessGrant, state string) error {
	if err := execution.Check(ctx); err != nil {
		return err
	}
	r := s.db.WithContext(ctx).Model(&model.NamespaceAccessGrant{}).Where("id = ? AND operation_id = ?", grant.ID, execution.Operation.ID).Update("state", state)
	if r.Error != nil {
		return r.Error
	}
	if r.RowsAffected != 1 {
		return ErrResourceOperationLeaseLost
	}
	return nil
}

func (s *NamespaceAccessService) saveAccessResult(ctx context.Context, execution *ResourceOperationExecution, grant *model.NamespaceAccessGrant, updates map[string]any, action, role string) error {
	if err := execution.Check(ctx); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockRunningOperation(tx, execution.Operation.ID, execution.Operation.WorkerToken); err != nil {
			return err
		}
		r := tx.Model(&model.NamespaceAccessGrant{}).Where("id = ? AND operation_id = ?", grant.ID, execution.Operation.ID).Updates(updates)
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return errors.New("access operation changed before persistence")
		}
		return accessAudit(tx, grant, execution.Operation.ActorID, action, role, execution.Operation.ID)
	})
}
