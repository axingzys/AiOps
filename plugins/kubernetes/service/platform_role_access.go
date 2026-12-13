package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func MigratePlatformRoleAccess(db *gorm.DB) error {
	migrator := db.Migrator()
	binding := &model.K8sUserRoleBinding{}
	for _, field := range []string{"BindingKind", "BindingName", "BindingUID", "SubjectName", "SubjectNamespace", "SourceRoleID"} {
		if !migrator.HasColumn(binding, field) {
			if err := migrator.AddColumn(binding, field); err != nil {
				return err
			}
		}
	}
	if !migrator.HasIndex(binding, "idx_k8s_user_role_bindings_source_role_id") {
		if err := migrator.CreateIndex(binding, "SourceRoleID"); err != nil {
			return err
		}
	}
	if !migrator.HasIndex(binding, "idx_cluster_user_role") {
		if err := migrator.CreateIndex(binding, "idx_cluster_user_role"); err != nil {
			return err
		}
	}
	// Older releases enforced a unique user/role/scope tuple. Distinct
	// sources can share that tuple, and writes now check duplicates under a lock.
	if migrator.HasIndex(binding, "uk_cluster_user_role") {
		if err := migrator.DropIndex(binding, "uk_cluster_user_role"); err != nil {
			return err
		}
	}
	return db.AutoMigrate(&model.K8sPlatformRoleTemplate{}, &model.K8sPendingRevocation{})
}

type memberBindingChanges struct {
	undo []func(context.Context, *gorm.DB) error
}

func (c *memberBindingChanges) add(undo func(context.Context, *gorm.DB) error) {
	c.undo = append(c.undo, undo)
}

// Keep compensation serialized in this process after SQL releases its lock.
var memberBindingMutex sync.Mutex

func lockMemberBindings(db *gorm.DB) error {
	return db.Table("plugin_states").Select("id").Where("name = ?", "kubernetes").
		Clauses(clause.Locking{Strength: "UPDATE"}).Take(&struct{ ID uint64 }{}).Error
}

func withMemberBindingTransaction(ctx context.Context, db *gorm.DB, mutate func(*gorm.DB, *memberBindingChanges) error) error {
	memberBindingMutex.Lock()
	defer memberBindingMutex.Unlock()
	changes := &memberBindingChanges{}
	var operationErr, restoreErr error
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockMemberBindings(tx); err != nil {
			return err
		}
		if err := tx.SavePoint("member_binding_mutation").Error; err != nil {
			return err
		}
		operationErr = mutate(tx, changes)
		if operationErr == nil || len(changes.undo) == 0 {
			return operationErr
		}
		if err := tx.RollbackTo("member_binding_mutation").Error; err != nil {
			return errors.Join(operationErr, err)
		}
		// Other writers remain locked while we restore the previous grants.
		rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		restoreErr = changes.rollback(rollbackCtx, tx.WithContext(rollbackCtx))
		changes.undo = nil
		return nil
	})
	err = errors.Join(err, operationErr)
	if len(changes.undo) == 0 {
		if restoreErr != nil {
			return memberBindingRollbackError(err, restoreErr)
		}
		return err
	}
	if err == nil {
		return nil
	}

	rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	commitErr := db.WithContext(rollbackCtx).Transaction(func(tx *gorm.DB) error {
		if err := lockMemberBindings(tx); err != nil {
			return err
		}
		restoreErr = changes.rollback(rollbackCtx, tx)
		return nil
	})
	if rollbackErr := errors.Join(restoreErr, commitErr); rollbackErr != nil {
		return memberBindingRollbackError(err, rollbackErr)
	}
	return err
}

func (c *memberBindingChanges) rollback(ctx context.Context, tx *gorm.DB) error {
	var restoreErr error
	for i := len(c.undo) - 1; i >= 0; i-- {
		restoreErr = errors.Join(restoreErr, c.undo[i](ctx, tx))
	}
	return restoreErr
}

func memberBindingRollbackError(operationErr, rollbackErr error) error {
	return fmt.Errorf("成员角色修改失败且 Kubernetes 回退未完成，请管理员核对绑定: %v: %w", operationErr, rollbackErr)
}

type PlatformRoleAccessService struct {
	db       *gorm.DB
	clusters *ClusterService
}

func NewPlatformRoleAccessService(db *gorm.DB, clusters *ClusterService) *PlatformRoleAccessService {
	return &PlatformRoleAccessService{db: db, clusters: clusters}
}

// WithPlatformRoleMutation updates derived grants in the same transaction as
// the platform membership or status change. A zero ID leaves that axis unfiltered.
func (s *PlatformRoleAccessService) WithPlatformRoleMutation(ctx context.Context, userID, roleID uint, mutation func(*gorm.DB) error) error {
	var mapping model.K8sPlatformRoleTemplate
	probe := s.db.WithContext(ctx).Select("id").Limit(1).Find(&mapping).Error
	var dbErr *mysql.MySQLError
	switch {
	case errors.As(probe, &dbErr) && dbErr.Number == 1146:
		// Kubernetes has never been enabled on this installation.
		return s.db.WithContext(ctx).Transaction(mutation)
	case probe != nil:
		return probe
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return withMemberBindingTransaction(ctx, s.db, func(tx *gorm.DB, changes *memberBindingChanges) error {
		if err := mutation(tx); err != nil {
			return err
		}
		if err := reconcilePlatformRoles(ctx, tx, changes, userID, roleID, 0); err != nil {
			return err
		}
		if userID != 0 {
			if err := revokeInactiveUserDirectAccess(ctx, tx, userID); err != nil {
				return err
			}
		}
		if roleID != 0 {
			return tx.Where("source_role_id = ? AND NOT EXISTS (SELECT 1 FROM sys_role WHERE id = ? AND deleted_at IS NULL)", roleID, roleID).
				Delete(&model.K8sPlatformRoleTemplate{}).Error
		}
		return nil
	})
}

type PlatformRoleTemplateItem struct {
	model.K8sPlatformRoleTemplate
	PlatformRoleName   string `json:"platformRoleName"`
	PlatformRoleStatus int    `json:"platformRoleStatus"`
}

type PlatformRoleOption struct {
	ID   uint64 `json:"id"`
	Name string `json:"name"`
	Code string `json:"code"`
}

func (s *PlatformRoleAccessService) ListRoles(ctx context.Context) ([]PlatformRoleOption, error) {
	roles := []PlatformRoleOption{}
	err := s.db.WithContext(ctx).Table("sys_role").Select("id, name, code").
		Where("deleted_at IS NULL AND status = 1").Order("sort, id").Scan(&roles).Error
	return roles, err
}

func (s *PlatformRoleAccessService) List(ctx context.Context, clusterID uint64) ([]PlatformRoleTemplateItem, error) {
	if err := NewMemberAccessService(s.db, s.clusters).checkCluster(ctx, clusterID); err != nil {
		return nil, err
	}
	rows := []PlatformRoleTemplateItem{}
	err := s.db.WithContext(ctx).Table("k8s_platform_role_templates AS t").
		Select("t.*, r.name AS platform_role_name, r.status AS platform_role_status").
		Joins("INNER JOIN sys_role r ON r.id = t.source_role_id AND r.deleted_at IS NULL").
		Where("t.cluster_id = ?", clusterID).Order("t.id").Scan(&rows).Error
	return rows, err
}

type PlatformRoleTemplateRequest struct {
	SourceRoleID uint64   `json:"sourceRoleId"`
	RoleName     string   `json:"roleName"`
	Scope        string   `json:"scope"`
	Namespaces   []string `json:"namespaces"`
}

func (s *PlatformRoleAccessService) Create(ctx context.Context, clusterID uint64, actor uint, req PlatformRoleTemplateRequest) error {
	template, namespaces, err := validateMemberGrantRequest(MemberGrantRequest{
		ClusterID: clusterID, UserID: req.SourceRoleID, RoleName: req.RoleName, Scope: req.Scope, Namespaces: req.Namespaces,
	})
	if err != nil {
		return err
	}
	return withMemberBindingTransaction(ctx, s.db, func(tx *gorm.DB, changes *memberBindingChanges) error {
		var role PlatformRoleOption
		if err := tx.Table("sys_role").Select("id").Where("id = ? AND status = 1 AND deleted_at IS NULL", req.SourceRoleID).Take(&role).Error; err != nil {
			return err
		}
		bindings := NewRoleBindingService(tx)
		client, err := bindings.bindingClient(ctx, clusterID)
		if err != nil {
			return err
		}
		if err := EnsureMemberRoleTemplate(ctx, client, template); err != nil {
			return err
		}
		mappings := make([]model.K8sPlatformRoleTemplate, 0, len(namespaces))
		for _, namespace := range namespaces {
			if err := validateMemberRoleRef(ctx, client, req.RoleName, namespace, "ClusterRole"); err != nil {
				return err
			}
			mappings = append(mappings, model.K8sPlatformRoleTemplate{
				SourceRoleID: req.SourceRoleID, ClusterID: clusterID, RoleName: req.RoleName, RoleNamespace: namespace, BoundBy: uint64(actor),
			})
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&mappings).Error; err != nil {
			return err
		}
		return reconcilePlatformRoles(ctx, tx, changes, 0, uint(req.SourceRoleID), clusterID)
	})
}

func (s *PlatformRoleAccessService) Remove(ctx context.Context, clusterID, id uint64) error {
	return withMemberBindingTransaction(ctx, s.db, func(tx *gorm.DB, changes *memberBindingChanges) error {
		var mapping model.K8sPlatformRoleTemplate
		if err := tx.Where("id = ? AND cluster_id = ?", id, clusterID).Take(&mapping).Error; err != nil {
			return err
		}
		if err := tx.Delete(&mapping).Error; err != nil {
			return err
		}
		return reconcilePlatformRoles(ctx, tx, changes, 0, uint(mapping.SourceRoleID), clusterID)
	})
}

type platformGrantKey struct {
	clusterID, userID, sourceRoleID uint64
	roleName, namespace             string
}

func platformGrantIdentity(binding model.K8sUserRoleBinding) platformGrantKey {
	return platformGrantKey{binding.ClusterID, binding.UserID, binding.SourceRoleID, binding.RoleName, binding.RoleNamespace}
}

func reconcilePlatformRoles(ctx context.Context, tx *gorm.DB, changes *memberBindingChanges, userID, roleID uint, clusterID uint64) error {
	wantedQuery := tx.Table("k8s_platform_role_templates t").
		Select("t.cluster_id, t.source_role_id, t.role_name, t.role_namespace, t.bound_by, u.id AS user_id").
		Joins("INNER JOIN sys_role r ON r.id = t.source_role_id AND r.status = 1 AND r.deleted_at IS NULL").
		Joins("INNER JOIN sys_user_role ur ON ur.role_id = r.id").
		Joins("INNER JOIN sys_user u ON u.id = ur.user_id AND u.status = 1 AND u.deleted_at IS NULL").
		Joins("INNER JOIN k8s_clusters c ON c.id = t.cluster_id AND c.is_deleted = 0").
		Where("NOT EXISTS (SELECT 1 FROM k8s_user_kube_configs k WHERE k.cluster_id = t.cluster_id AND k.user_id = u.id AND (k.is_active = 0 OR k.revoked_at IS NOT NULL))")
	currentQuery := tx.Where("source_role_id > 0")
	if userID != 0 {
		wantedQuery = wantedQuery.Where("u.id = ?", userID)
		currentQuery = currentQuery.Where("user_id = ?", userID)
	}
	if roleID != 0 {
		wantedQuery = wantedQuery.Where("t.source_role_id = ?", roleID)
		currentQuery = currentQuery.Where("source_role_id = ?", roleID)
	}
	if clusterID != 0 {
		wantedQuery = wantedQuery.Where("t.cluster_id = ?", clusterID)
		currentQuery = currentQuery.Where("cluster_id = ?", clusterID)
	}
	var desired, existing []model.K8sUserRoleBinding
	if err := wantedQuery.Order("t.id, u.id").Scan(&desired).Error; err != nil {
		return err
	}
	if err := currentQuery.Order("id").Find(&existing).Error; err != nil {
		return err
	}
	current := make(map[platformGrantKey]bool, len(existing))
	for _, binding := range existing {
		current[platformGrantIdentity(binding)] = true
	}
	wanted := make(map[platformGrantKey]bool, len(desired))
	bindings := NewRoleBindingService(tx)
	// Add references before removing obsolete ones so equivalent roles can be
	// exchanged without destroying and recreating a shared native binding.
	for _, binding := range desired {
		key := platformGrantIdentity(binding)
		wanted[key] = true
		if current[key] {
			continue
		}
		binding.RoleType = "ClusterRole"
		if err := bindings.createRoleReference(ctx, &binding, changes); err != nil {
			return fmt.Errorf("同步 Kubernetes 角色授权失败（集群 %d，用户 %d，平台角色 %d）: %w", binding.ClusterID, binding.UserID, binding.SourceRoleID, err)
		}
	}
	for _, binding := range existing {
		if !wanted[platformGrantIdentity(binding)] {
			if err := deleteOrDeferRoleReference(ctx, tx, bindings, &binding, changes); err != nil {
				return fmt.Errorf("撤销 Kubernetes 角色授权失败（集群 %d，用户 %d，平台角色 %d）: %w", binding.ClusterID, binding.UserID, binding.SourceRoleID, err)
			}
		}
	}
	return nil
}

func truncateRevokeError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	if len(msg) > 500 {
		return msg[:500]
	}
	return msg
}

func enqueuePendingBindingRevocation(tx *gorm.DB, binding *model.K8sUserRoleBinding, cause error) error {
	if !tx.Migrator().HasTable(&model.K8sPendingRevocation{}) {
		return cause
	}
	kind := effectiveMemberBindingKind(binding)
	name := effectiveMemberBindingName(binding)
	item := model.K8sPendingRevocation{
		ClusterID:        binding.ClusterID,
		UserID:           binding.UserID,
		TargetKind:       "binding",
		RoleName:         binding.RoleName,
		RoleType:         binding.RoleType,
		RoleNamespace:    binding.RoleNamespace,
		BindingKind:      kind,
		BindingName:      name,
		BindingUID:       binding.BindingUID,
		SubjectName:      binding.SubjectName,
		SubjectNamespace: binding.SubjectNamespace,
		LastError:        truncateRevokeError(cause),
	}
	if err := tx.Create(&item).Error; err != nil {
		return err
	}
	return tx.Delete(binding).Error
}

func deleteOrDeferRoleReference(ctx context.Context, tx *gorm.DB, bindings *RoleBindingService, binding *model.K8sUserRoleBinding, changes *memberBindingChanges) error {
	if err := bindings.resolveLegacyBindingSubject(ctx, binding); err != nil {
		return err
	}
	references, err := bindings.physicalRoleReferences(ctx, binding)
	if err != nil {
		return err
	}
	if len(references) > 0 {
		return tx.WithContext(ctx).Delete(binding).Error
	}
	attemptCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	client, err := bindings.bindingClient(attemptCtx, binding.ClusterID)
	if err != nil {
		return enqueuePendingBindingRevocation(tx, binding, err)
	}
	object, err := removeMemberBinding(attemptCtx, client, binding)
	if err != nil {
		return enqueuePendingBindingRevocation(tx, binding, err)
	}
	if object != nil && changes != nil {
		changes.add(func(undoCtx context.Context, db *gorm.DB) error {
			uid, restoreErr := restoreMemberBinding(undoCtx, client, binding, object)
			if restoreErr != nil {
				return restoreErr
			}
			restored := *binding
			restored.BindingUID = string(object.metadata.UID)
			refs, refErr := NewRoleBindingService(db).physicalRoleReferences(undoCtx, &restored)
			if refErr != nil {
				return refErr
			}
			ids := []uint64{binding.ID}
			for _, reference := range refs {
				ids = append(ids, reference.ID)
			}
			return db.Model(&model.K8sUserRoleBinding{}).Where("id IN ?", ids).UpdateColumn("binding_uid", uid).Error
		})
	}
	return tx.WithContext(ctx).Delete(binding).Error
}

func revokeInactiveUserDirectAccess(ctx context.Context, tx *gorm.DB, userID uint) error {
	var activeCount int64
	if err := tx.Table("sys_user").Where("id = ? AND status = 1 AND deleted_at IS NULL", userID).Count(&activeCount).Error; err != nil {
		return err
	}
	if activeCount > 0 {
		return nil
	}
	bindings := NewRoleBindingService(tx)
	var directBindings []model.K8sUserRoleBinding
	if err := tx.Where("user_id = ? AND source_role_id = 0", userID).Order("id").Find(&directBindings).Error; err != nil {
		return err
	}
	for i := range directBindings {
		if err := deleteOrDeferRoleReference(ctx, tx, bindings, &directBindings[i], nil); err != nil {
			return err
		}
	}
	if !tx.Migrator().HasTable(&model.UserKubeConfig{}) {
		return nil
	}
	var credentials []model.UserKubeConfig
	if err := tx.Where("user_id = ? AND is_active = 1 AND revoked_at IS NULL", userID).Order("id").Find(&credentials).Error; err != nil {
		return err
	}
	now := time.Now()
	for _, cred := range credentials {
		if err := tx.Model(&model.UserKubeConfig{}).Where("id = ?", cred.ID).
			Updates(map[string]any{"is_active": false, "revoked_at": now}).Error; err != nil {
			return err
		}
		if strings.TrimSpace(cred.ServiceAccount) == "" {
			continue
		}
		ns := cred.Namespace
		if ns == "" {
			ns = "default"
		}
		attemptCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		client, err := bindings.bindingClient(attemptCtx, cred.ClusterID)
		if err == nil {
			err = deleteCredentialServiceAccount(attemptCtx, client, ns, cred.ServiceAccount)
		}
		cancel()
		if err != nil && tx.Migrator().HasTable(&model.K8sPendingRevocation{}) {
			if createErr := tx.Create(&model.K8sPendingRevocation{
				ClusterID:        cred.ClusterID,
				UserID:           cred.UserID,
				TargetKind:       "service_account",
				SubjectName:      cred.ServiceAccount,
				SubjectNamespace: ns,
				LastError:        truncateRevokeError(err),
			}).Error; createErr != nil {
				return createErr
			}
		}
	}
	return nil
}

func (s *PlatformRoleAccessService) RunPendingRevocationSync(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = s.ReconcilePendingRevocations(ctx)
		}
	}
}

func (s *PlatformRoleAccessService) ReconcilePendingRevocations(ctx context.Context) (int, error) {
	if s == nil || s.db == nil || !s.db.Migrator().HasTable(&model.K8sPendingRevocation{}) {
		return 0, nil
	}
	var pending []model.K8sPendingRevocation
	if err := s.db.WithContext(ctx).Order("id ASC").Limit(50).Find(&pending).Error; err != nil || len(pending) == 0 {
		return 0, err
	}
	resolved := 0
	for _, item := range pending {
		if ctx.Err() != nil {
			break
		}
		err := withMemberBindingTransaction(ctx, s.db, func(tx *gorm.DB, _ *memberBindingChanges) error {
			var current model.K8sPendingRevocation
			if err := tx.First(&current, item.ID).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil
				}
				return err
			}
			var clusterCount int64
			if err := tx.Table("k8s_clusters").Where("id = ? AND is_deleted = 0", current.ClusterID).Count(&clusterCount).Error; err != nil {
				return err
			}
			if clusterCount == 0 {
				return tx.Delete(&current).Error
			}
			bindings := NewRoleBindingService(tx)
			switch current.TargetKind {
			case "binding":
				probe := model.K8sUserRoleBinding{
					ClusterID: current.ClusterID, UserID: current.UserID,
					RoleName: current.RoleName, RoleType: current.RoleType, RoleNamespace: current.RoleNamespace,
					BindingKind: current.BindingKind, BindingName: current.BindingName, BindingUID: current.BindingUID,
					SubjectName: current.SubjectName, SubjectNamespace: current.SubjectNamespace,
				}
				refs, err := bindings.physicalRoleReferences(ctx, &probe)
				if err != nil {
					return err
				}
				if len(refs) > 0 {
					return tx.Delete(&current).Error
				}
				attemptCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				defer cancel()
				client, err := bindings.bindingClient(attemptCtx, current.ClusterID)
				if err == nil {
					_, err = removeMemberBinding(attemptCtx, client, &probe)
				}
				if err != nil {
					return tx.Model(&current).Updates(map[string]any{
						"retry_count": gorm.Expr("retry_count + 1"),
						"last_error":  truncateRevokeError(err),
					}).Error
				}
				return tx.Delete(&current).Error
			case "service_account":
				var activeRefs int64
				if err := tx.Table("k8s_user_kube_configs").
					Where("cluster_id = ? AND service_account = ? AND namespace = ? AND is_active = 1 AND revoked_at IS NULL",
						current.ClusterID, current.SubjectName, current.SubjectNamespace).Count(&activeRefs).Error; err != nil {
					return err
				}
				if activeRefs == 0 {
					if err := tx.Table("k8s_user_role_bindings").
						Where("cluster_id = ? AND subject_name = ? AND subject_namespace = ?",
							current.ClusterID, current.SubjectName, current.SubjectNamespace).Count(&activeRefs).Error; err != nil {
						return err
					}
				}
				if activeRefs > 0 {
					return tx.Delete(&current).Error
				}
				attemptCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				defer cancel()
				client, err := bindings.bindingClient(attemptCtx, current.ClusterID)
				if err == nil {
					err = deleteCredentialServiceAccount(attemptCtx, client, current.SubjectNamespace, current.SubjectName)
				}
				if err != nil {
					return tx.Model(&current).Updates(map[string]any{
						"retry_count": gorm.Expr("retry_count + 1"),
						"last_error":  truncateRevokeError(err),
					}).Error
				}
				if s.clusters != nil {
					s.clusters.clearClientsetCache(uint(current.ClusterID))
				}
				return tx.Delete(&current).Error
			default:
				return tx.Delete(&current).Error
			}
		})
		if err == nil {
			resolved++
		}
	}
	return resolved, nil
}
