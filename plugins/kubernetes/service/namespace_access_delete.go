package service

import (
	"context"
	"fmt"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

func canReuseDeletedAccess(grant *model.NamespaceAccessGrant) bool {
	return grant.State == "deleted" && grant.ExpiresAt == nil
}

func (s *NamespaceAccessService) Delete(ctx context.Context, actor, cluster uint, id string) error {
	if err := s.authorize(ctx, actor, cluster); err != nil {
		return err
	}
	client, _, err := s.adminClient(ctx, actor, cluster)
	if err != nil {
		return err
	}
	return deleteNamespaceAccess(ctx, s.db, client, actor, cluster, id)
}

func deleteNamespaceAccess(ctx context.Context, db *gorm.DB, client kubernetes.Interface, actor, cluster uint, id string) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var grant model.NamespaceAccessGrant
		// Serialize with retry, revoke and recreation. Keep the lock until live
		// cleanup checks and the audit/state update have committed together.
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND cluster_id = ?", id, cluster).First(&grant).Error; err != nil {
			return err
		}
		if grant.State == "deleted" {
			return nil
		}
		var op model.ResourceOperation
		if err := tx.Where("id = ?", grant.OperationID).First(&op).Error; err != nil {
			return err
		}
		view := grant
		decorateAccessGrant(&view, &op)
		if !view.CanDelete || op.Kind != namespaceAccessKind || op.TargetKey == "" {
			return ErrNamespaceAccessDeleteBlocked
		}
		var locks int64
		if err := tx.Model(&model.ResourceOperationLock{}).Where("target_key = ?", op.TargetKey).Count(&locks).Error; err != nil {
			return err
		}
		if locks != 0 {
			return ErrNamespaceAccessDeleteBlocked
		}
		if err := checkAccessDeletionCleanup(ctx, client, &grant); err != nil {
			return err
		}
		if err := tx.Model(&grant).Updates(map[string]any{"state": "deleted", "credential_cipher": ""}).Error; err != nil {
			return err
		}
		return accessAudit(tx, &grant, actor, "delete", grant.RoleName, grant.OperationID)
	})
}

// Deleting a record is not revocation. Require absence of all of its potential
// bindings and CSR, including objects whose labels/contents were changed. Do
// not remove external resources or use a missing cluster as proof of cleanup.
func checkAccessDeletionCleanup(ctx context.Context, client kubernetes.Interface, grant *model.NamespaceAccessGrant) error {
	for _, role := range accessRoles {
		name := accessBindingName(grant, role)
		_, err := client.RbacV1().RoleBindings(grant.Namespace).Get(ctx, name, metav1.GetOptions{})
		if err == nil {
			return &accessFailure{message: fmt.Sprintf("仍存在授权绑定 %s/%s，请先撤销授权再删除记录", grant.Namespace, name), cause: ErrNamespaceAccessDeleteBlocked}
		}
		if !k8serrors.IsNotFound(err) {
			return accessAPIError("核查待删除记录的授权绑定失败", err)
		}
	}
	_, err := client.CertificatesV1().CertificateSigningRequests().Get(ctx, accessCSRName(grant), metav1.GetOptions{})
	if err == nil {
		return &accessFailure{message: "仍有本记录的证书申请未清理，请先撤销授权并确认 CSR 已清理后删除", cause: ErrNamespaceAccessDeleteBlocked}
	}
	if !k8serrors.IsNotFound(err) {
		return accessAPIError("核查待删除记录的证书申请失败", err)
	}
	return nil
}
