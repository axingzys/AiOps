// Copyright (c) 2026 DYCloud J.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
// FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
// COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
// IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
// CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/biz"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/data/models"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
)

// RoleBindingService 角色绑定服务
type RoleBindingService struct {
	db         *gorm.DB
	clusterBiz *biz.ClusterBiz
}

// NewRoleBindingService 创建角色绑定服务
func NewRoleBindingService(db *gorm.DB) *RoleBindingService {
	return &RoleBindingService{
		db:         db,
		clusterBiz: biz.NewClusterBiz(db),
	}
}

// BindUserRole 绑定用户到K8s角色
func (s *RoleBindingService) BindUserRole(ctx context.Context, clusterID, userID uint64, roleName, roleNamespace, roleType string, boundBy uint64) error {
	_, err := s.bindUserRole(ctx, clusterID, userID, roleName, roleNamespace, roleType, boundBy)
	return err
}

func (s *RoleBindingService) bindUserRole(ctx context.Context, clusterID, userID uint64, roleName, roleNamespace, roleType string, boundBy uint64) (*model.K8sUserRoleBinding, error) {
	binding := &model.K8sUserRoleBinding{ClusterID: clusterID, UserID: userID, RoleName: roleName, RoleNamespace: roleNamespace, RoleType: roleType, BoundBy: boundBy}
	err := withMemberBindingTransaction(ctx, s.db, func(tx *gorm.DB, changes *memberBindingChanges) error {
		return NewRoleBindingService(tx).createRoleReference(ctx, binding, changes)
	})
	if err != nil {
		return nil, err
	}
	return binding, nil
}

func (s *RoleBindingService) createRoleReference(ctx context.Context, binding *model.K8sUserRoleBinding, changes *memberBindingChanges) error {
	if binding.ClusterID == 0 || binding.UserID == 0 || strings.TrimSpace(binding.RoleName) == "" ||
		(binding.RoleType != "ClusterRole" && binding.RoleType != "Role") ||
		(binding.RoleType == "Role" && strings.TrimSpace(binding.RoleNamespace) == "") {
		return ErrMemberAccessInvalid
	}
	if template, ok := FindMemberRoleTemplate(binding.RoleName); ok && (binding.RoleType != "ClusterRole" || !template.AllowsScope(memberScope(binding.RoleNamespace))) {
		return ErrMemberAccessInvalid
	}
	var existing model.K8sUserRoleBinding
	err := s.db.WithContext(ctx).Where("cluster_id = ? AND user_id = ? AND role_name = ? AND role_namespace = ? AND source_role_id = ?", binding.ClusterID, binding.UserID, binding.RoleName, binding.RoleNamespace, binding.SourceRoleID).First(&existing).Error
	if err == nil {
		return fmt.Errorf("%w：该来源已绑定角色", ErrMemberAccessInvalid)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	var user struct{ Username string }
	if err := s.db.WithContext(ctx).Table("sys_user").Select("username").Where("id = ? AND status = 1 AND deleted_at IS NULL", binding.UserID).Take(&user).Error; err != nil {
		return fmt.Errorf("读取授权用户失败: %w", err)
	}
	clientset, err := s.bindingClient(ctx, binding.ClusterID)
	if err != nil {
		return err
	}
	if binding.SourceRoleID != 0 {
		template, ok := FindMemberRoleTemplate(binding.RoleName)
		if !ok {
			return ErrMemberAccessInvalid
		}
		if err := EnsureMemberRoleTemplate(ctx, clientset, template); err != nil {
			return err
		}
	}
	if err := validateMemberRoleRef(ctx, clientset, binding.RoleName, binding.RoleNamespace, binding.RoleType); err != nil {
		return err
	}
	binding.SubjectName, binding.SubjectNamespace = "opshub-"+user.Username, OpsHubAuthNamespace
	var credential model.UserKubeConfig
	err = s.db.WithContext(ctx).Where("cluster_id = ? AND user_id = ?", binding.ClusterID, binding.UserID).First(&credential).Error
	tracked := err == nil
	if tracked {
		if !credential.IsActive || credential.RevokedAt != nil || credential.ServiceAccount == "" {
			return errors.New("用户的集群访问凭据已停用，请先处理凭据状态后再授权")
		}
		binding.SubjectName, binding.SubjectNamespace = credential.ServiceAccount, credential.Namespace
		if binding.SubjectNamespace == "" {
			binding.SubjectNamespace = "default"
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if !tracked {
		if err := s.ensureOpsHubAuthNamespace(ctx, clientset); err != nil {
			return err
		}
	}
	createdSA, err := ensureMemberServiceAccountWithResult(ctx, clientset, binding.SubjectName, binding.SubjectNamespace, tracked)
	if err != nil {
		return err
	}
	if createdSA != nil && !tracked {
		changes.add(func(undoCtx context.Context, _ *gorm.DB) error {
			err := clientset.CoreV1().ServiceAccounts(binding.SubjectNamespace).Delete(undoCtx, createdSA.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &createdSA.UID}})
			if k8serrors.IsNotFound(err) {
				return nil
			}
			return err
		})
	}
	if err := s.ensureUserKubeConfigRecord(binding.ClusterID, binding.UserID, binding.SubjectName, binding.SubjectNamespace); err != nil {
		return err
	}

	binding.BindingKind = "RoleBinding"
	if binding.RoleNamespace == "" {
		binding.BindingKind = "ClusterRoleBinding"
	}
	binding.BindingName = effectiveMemberBindingName(binding)
	references, err := s.physicalRoleReferences(ctx, binding)
	if err != nil {
		return err
	}
	if len(references) == 0 {
		if err := createMemberBinding(ctx, clientset, binding); err != nil {
			return err
		}
		changes.add(func(undoCtx context.Context, _ *gorm.DB) error {
			return deleteMemberBinding(undoCtx, clientset, binding)
		})
	} else {
		object, err := readMemberBinding(ctx, clientset, &references[0])
		if err != nil {
			return fmt.Errorf("读取现有角色绑定失败: %w", err)
		}
		if err := validateMemberBindingOwner(binding, object.metadata, object.roleRef, object.subjects); err != nil {
			return err
		}
		binding.BindingUID = string(object.metadata.UID)
	}
	return s.db.WithContext(ctx).Create(binding).Error
}

func (s *RoleBindingService) bindingClient(ctx context.Context, clusterID uint64) (kubernetes.Interface, error) {
	var cluster models.Cluster
	if err := s.db.WithContext(ctx).Where("id = ? AND is_deleted = 0", clusterID).Take(&cluster).Error; err != nil {
		return nil, fmt.Errorf("获取集群信息失败: %w", err)
	}
	clientset, _, err := s.clusterBiz.GetRepo().GetClientset(&cluster)
	if err != nil {
		return nil, fmt.Errorf("获取K8s客户端失败: %w", err)
	}
	return clientset, nil
}

func (s *RoleBindingService) physicalRoleReferences(ctx context.Context, binding *model.K8sUserRoleBinding) ([]model.K8sUserRoleBinding, error) {
	var records []model.K8sUserRoleBinding
	if err := s.db.WithContext(ctx).Where("cluster_id = ? AND role_name = ? AND id <> ?", binding.ClusterID, binding.RoleName, binding.ID).
		Where("(user_id = ? OR (subject_name = ? AND subject_namespace = ?))", binding.UserID, binding.SubjectName, binding.SubjectNamespace).
		Order("id").Find(&records).Error; err != nil {
		return nil, err
	}
	for i := range records {
		if err := s.resolveLegacyBindingSubject(ctx, &records[i]); err != nil {
			return nil, err
		}
	}
	return sharedMemberBindingReferences(binding, records), nil
}

func sharedMemberBindingReferences(binding *model.K8sUserRoleBinding, records []model.K8sUserRoleBinding) []model.K8sUserRoleBinding {
	matching := make([]model.K8sUserRoleBinding, 0, len(records))
	kind := effectiveMemberBindingKind(binding)
	for i := range records {
		record := &records[i]
		if record.RoleType == binding.RoleType &&
			record.SubjectName == binding.SubjectName && record.SubjectNamespace == binding.SubjectNamespace &&
			effectiveMemberBindingKind(record) == kind && effectiveMemberBindingName(record) == effectiveMemberBindingName(binding) &&
			(kind != "RoleBinding" || record.RoleNamespace == binding.RoleNamespace) &&
			(binding.BindingUID == "" || record.BindingUID == "" || record.BindingUID == binding.BindingUID) {
			matching = append(matching, *record)
		}
	}
	return matching
}

func (s *RoleBindingService) resolveLegacyBindingSubject(ctx context.Context, binding *model.K8sUserRoleBinding) error {
	if binding.SubjectName != "" {
		return nil
	}
	var user struct{ Username string }
	if err := s.db.WithContext(ctx).Table("sys_user").Select("username").Where("id = ?", binding.UserID).Take(&user).Error; err != nil {
		return err
	}
	binding.SubjectName, binding.SubjectNamespace = "opshub-"+user.Username, OpsHubAuthNamespace
	return nil
}

func (s *RoleBindingService) UnbindUserRole(ctx context.Context, clusterID, userID uint64, roleName, roleNamespace string) error {
	return s.unbindDirectRole(ctx, "cluster_id = ? AND user_id = ? AND role_name = ? AND role_namespace = ?", clusterID, userID, roleName, roleNamespace)
}

func (s *RoleBindingService) UnbindUserRoleByID(ctx context.Context, clusterID, bindingID uint64) error {
	return s.unbindDirectRole(ctx, "id = ? AND cluster_id = ?", bindingID, clusterID)
}

func (s *RoleBindingService) unbindDirectRole(ctx context.Context, query string, args ...interface{}) error {
	return withMemberBindingTransaction(ctx, s.db, func(tx *gorm.DB, changes *memberBindingChanges) error {
		var binding model.K8sUserRoleBinding
		if err := tx.Where(query, args...).Where("source_role_id = 0").First(&binding).Error; err != nil {
			return fmt.Errorf("查询个人角色绑定失败: %w", err)
		}
		return NewRoleBindingService(tx).deleteRoleReference(ctx, &binding, changes)
	})
}

func (s *RoleBindingService) deleteRoleReference(ctx context.Context, binding *model.K8sUserRoleBinding, changes *memberBindingChanges) error {
	if err := s.resolveLegacyBindingSubject(ctx, binding); err != nil {
		return err
	}
	references, err := s.physicalRoleReferences(ctx, binding)
	if err != nil {
		return err
	}
	if len(references) == 0 {
		client, err := s.bindingClient(ctx, binding.ClusterID)
		if err != nil {
			return err
		}
		object, err := removeMemberBinding(ctx, client, binding)
		if err != nil {
			return fmt.Errorf("撤销 Kubernetes 角色绑定失败: %w", err)
		}
		if object != nil {
			changes.add(func(undoCtx context.Context, db *gorm.DB) error {
				uid, err := restoreMemberBinding(undoCtx, client, binding, object)
				if err != nil {
					return err
				}
				restored := *binding
				restored.BindingUID = string(object.metadata.UID)
				references, err := NewRoleBindingService(db).physicalRoleReferences(undoCtx, &restored)
				if err != nil {
					return err
				}
				ids := []uint64{binding.ID}
				for _, reference := range references {
					ids = append(ids, reference.ID)
				}
				return db.Model(&model.K8sUserRoleBinding{}).Where("id IN ?", ids).UpdateColumn("binding_uid", uid).Error
			})
		}
	}
	return s.db.WithContext(ctx).Delete(binding).Error
}

// GetRoleBoundUsers 获取角色已绑定的用户列表
func (s *RoleBindingService) GetRoleBoundUsers(ctx context.Context, clusterID uint64, roleName, roleNamespace string) ([]map[string]interface{}, error) {
	type Result struct {
		UserID   uint64 `json:"userId"`
		Username string `json:"username"`
		RealName string `json:"realName"`
		BoundAt  string `json:"boundAt"`
	}

	var results []Result

	// 查询绑定关系及用户信息
	err := s.db.Table("k8s_user_role_bindings as b").
		Select("b.user_id as user_id, u.username, u.real_name, MIN(b.created_at) as bound_at").
		Joins("LEFT JOIN sys_user u ON u.id = b.user_id").
		Where("b.cluster_id = ? AND b.role_name = ? AND b.role_namespace = ? AND b.source_role_id = 0", clusterID, roleName, roleNamespace).
		Group("b.user_id, u.username, u.real_name").Scan(&results).Error

	if err != nil {
		return nil, err
	}

	// 转换为返回格式
	users := make([]map[string]interface{}, 0, len(results))
	for _, r := range results {
		users = append(users, map[string]interface{}{
			"userId":   r.UserID,
			"username": r.Username,
			"realName": r.RealName,
			"boundAt":  r.BoundAt,
		})
	}

	return users, nil
}

// GetUserClusterRoles 获取用户在指定集群的角色列表
func (s *RoleBindingService) GetUserClusterRoles(ctx context.Context, clusterID, userID uint64) ([]model.K8sUserRoleBinding, error) {
	var bindings []model.K8sUserRoleBinding
	err := s.db.Where("cluster_id = ? AND user_id = ?", clusterID, userID).
		Order("created_at DESC").
		Find(&bindings).Error

	return bindings, err
}

// GetUserRoleForCluster 获取用户在指定集群的所有角色
func (s *RoleBindingService) GetUserRoleForCluster(clusterID, userID uint64) ([]model.K8sUserRoleBinding, error) {
	var bindings []model.K8sUserRoleBinding
	err := s.db.Where("cluster_id = ? AND user_id = ?", clusterID, userID).
		Find(&bindings).Error

	return bindings, err
}

// GetAvailableUsers 获取可绑定的用户列表
func (s *RoleBindingService) GetAvailableUsers(ctx context.Context, keyword string, page, pageSize int) ([]map[string]interface{}, int64, error) {
	type UserResult struct {
		ID       uint64 `json:"id"`
		Username string `json:"username"`
		RealName string `json:"realName"`
		Email    string `json:"email"`
	}

	var results []UserResult
	var total int64

	query := s.db.WithContext(ctx).Table("sys_user").Select("id, username, real_name, email").Where("deleted_at IS NULL AND status = 1")

	if keyword != "" {
		keywordLike := "%" + keyword + "%"
		query = query.Where("(username LIKE ? OR real_name LIKE ? OR email LIKE ?)", keywordLike, keywordLike, keywordLike)
	}

	// 获取总数
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// 分页查询
	offset := (page - 1) * pageSize
	if err := query.Order("id ASC").Offset(offset).Limit(pageSize).Scan(&results).Error; err != nil {
		return nil, 0, err
	}

	// 转换为返回格式
	users := make([]map[string]interface{}, 0, len(results))
	for _, r := range results {
		users = append(users, map[string]interface{}{
			"id":       r.ID,
			"username": r.Username,
			"realName": r.RealName,
			"email":    r.Email,
		})
	}

	return users, total, nil
}

// GetClusterCredentialUsers 获取集群的凭据用户列表（返回所有opshub开头的ServiceAccount）
func (s *RoleBindingService) GetClusterCredentialUsers(ctx context.Context, clusterID uint64, currentUserID uint64) ([]map[string]interface{}, error) {
	// 获取集群信息
	cluster, err := s.clusterBiz.GetCluster(ctx, uint(clusterID))
	if err != nil {
		return nil, fmt.Errorf("获取集群信息失败: %w", err)
	}

	// 获取 kubernetes clientset
	clientset, _, err := s.clusterBiz.GetRepo().GetClientset(cluster)
	if err != nil {
		return nil, fmt.Errorf("获取K8s客户端失败: %w", err)
	}

	// 收集所有 ServiceAccount（从两个命名空间）
	saMap := make(map[string]corev1.ServiceAccount)

	// 从新命名空间获取
	newSas, err := clientset.CoreV1().ServiceAccounts(OpsHubAuthNamespace).List(ctx, metav1.ListOptions{})
	if err == nil {
		for _, sa := range newSas.Items {
			saMap[sa.Name] = sa
		}
	}

	// 从旧命名空间获取（兼容旧数据）
	oldSas, err := clientset.CoreV1().ServiceAccounts("default").List(ctx, metav1.ListOptions{})
	if err == nil {
		for _, sa := range oldSas.Items {
			// 如果新命名空间没有这个 SA，才添加
			if _, exists := saMap[sa.Name]; !exists {
				saMap[sa.Name] = sa
			}
		}
	}

	// 过滤出 opshub- 开头的 ServiceAccount，并从数据库查询用户信息
	credentialUsers := make([]map[string]interface{}, 0)

	for _, sa := range saMap {
		saName := sa.Name
		// 检查是否是 opshub- 开头的 ServiceAccount
		if !strings.HasPrefix(saName, "opshub-") {
			continue
		}

		// 解析格式: opshub-{username}-{suffix} 或 opshub-{username}
		parts := strings.SplitN(saName, "-", 2)
		if len(parts) != 2 {
			continue
		}

		// 提取 username (opshub 之后的部分)
		username := parts[1]

		// 从数据库查询用户信息
		var user struct {
			ID       uint64
			Username string
			RealName string
		}
		err = s.db.Table("sys_user").
			Select("id, username, real_name").
			Where("username = ?", username).
			First(&user).Error

		// 如果查询不到用户信息，跳过
		if err != nil {
			continue
		}

		// 获取用户在该集群的凭据记录 - 必须是激活状态且未被吊销
		var kubeConfig model.UserKubeConfig
		err = s.db.Where("cluster_id = ? AND user_id = ? AND service_account = ? AND is_active = 1 AND revoked_at IS NULL",
			clusterID, user.ID, saName).
			First(&kubeConfig).Error

		// 如果没有找到激活的凭据记录，则不显示此ServiceAccount
		// 这确保了已吊销的凭据即使在Kubernetes中仍然存在也不会显示
		if err != nil {
			// 如果数据库中没有激活的凭据记录，说明：
			// 1. 凭据已被吊销 (is_active=0 或 revoked_at != null)
			// 2. 或者是直接在K8s中创建的无跟踪凭据
			// 为了安全起见，只显示数据库中有记录的凭据
			continue
		}

		// 使用数据库中的创建时间
		createdAt := kubeConfig.CreatedAt.Format("2006-01-02 15:04:05")

		credentialUsers = append(credentialUsers, map[string]interface{}{
			"username":       username,      // 平台用户名
			"realName":       user.RealName, // 真实姓名
			"serviceAccount": saName,        // K8s ServiceAccount 完整名称
			"namespace":      sa.Namespace,  // 命名空间
			"userId":         user.ID,       // 平台用户ID
			"createdAt":      createdAt,     // 创建时间
		})
	}

	return credentialUsers, nil
}

// GetUserRoleBindings 获取用户的所有K8s角色绑定
func (s *RoleBindingService) GetUserRoleBindings(ctx context.Context, clusterID uint64, userID *uint64) ([]map[string]interface{}, error) {
	type Result struct {
		ID            uint64 `json:"id"`
		ClusterID     uint64 `json:"clusterId"`
		ClusterName   string `json:"clusterName"`
		UserID        uint64 `json:"userId"`
		Username      string `json:"username"`
		RealName      string `json:"realName"`
		RoleName      string `json:"roleName"`
		RoleNamespace string `json:"roleNamespace"`
		RoleType      string `json:"roleType"`
		CreatedAt     string `json:"createdAt"`
	}

	var results []Result

	query := s.db.Table("k8s_user_role_bindings as b").
		Select(`b.id, b.cluster_id, b.user_id, b.role_name, b.role_namespace, b.role_type, b.created_at,
				c.name as cluster_name, u.username, u.real_name`).
		Joins("LEFT JOIN k8s_clusters c ON c.id = b.cluster_id").
		Joins("LEFT JOIN sys_user u ON u.id = b.user_id").
		Where("b.cluster_id = ?", clusterID)

	if userID != nil {
		query = query.Where("b.user_id = ?", *userID)
	}

	err := query.Order("b.created_at DESC").Scan(&results).Error
	if err != nil {
		return nil, err
	}

	// 转换为返回格式
	bindings := make([]map[string]interface{}, 0, len(results))
	for _, r := range results {
		bindings = append(bindings, map[string]interface{}{
			"id":            r.ID,
			"clusterId":     r.ClusterID,
			"clusterName":   r.ClusterName,
			"userId":        r.UserID,
			"username":      r.Username,
			"realName":      r.RealName,
			"roleName":      r.RoleName,
			"roleNamespace": r.RoleNamespace,
			"roleType":      r.RoleType,
			"createdAt":     r.CreatedAt,
		})
	}

	return bindings, nil
}

// ensureOpsHubAuthNamespace 确保 OpsHub 认证命名空间存在
func (s *RoleBindingService) ensureOpsHubAuthNamespace(ctx context.Context, clientset kubernetes.Interface) error {
	nsClient := clientset.CoreV1().Namespaces()

	// 检查命名空间是否已存在
	_, err := nsClient.Get(ctx, OpsHubAuthNamespace, metav1.GetOptions{})
	if err == nil {
		// 已存在，直接返回
		return nil
	}

	if !k8serrors.IsNotFound(err) {
		return fmt.Errorf("检查命名空间失败: %w", err)
	}

	// 创建新的命名空间
	ns := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: OpsHubAuthNamespace,
			Labels: map[string]string{
				"name":                                 "opshub-auth",
				"opshub.ydcloud-dy.com/purpose":        "authentication",
				"opshub.ydcloud-dy.com/managed-by":     "opshub",
				"opshub.ydcloud-dy.com/namespace-type": "system",
			},
			Annotations: map[string]string{
				"description": "OpsHub user authentication namespace - managed by OpsHub, do not modify manually",
			},
		},
	}

	_, err = nsClient.Create(ctx, ns, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("创建命名空间失败: %w", err)
	}

	return nil
}

// ensureUserKubeConfigRecord 确保用户在数据库中有凭据记录
func (s *RoleBindingService) ensureUserKubeConfigRecord(clusterID, userID uint64, serviceAccount, namespace string) error {
	// 检查是否已存在记录
	var existing model.UserKubeConfig
	err := s.db.Where("cluster_id = ? AND user_id = ?", clusterID, userID).First(&existing).Error

	if err == nil {
		if !existing.IsActive || existing.RevokedAt != nil {
			return errors.New("用户的集群凭据已停用")
		}
		if existing.ServiceAccount != serviceAccount || (existing.Namespace != namespace && !(existing.Namespace == "" && namespace == "default")) {
			return errors.New("现有凭据身份不匹配，拒绝自动覆盖")
		}
		return nil
	}

	if err != gorm.ErrRecordNotFound {
		return fmt.Errorf("查询凭据记录失败: %w", err)
	}

	// 记录不存在，创建新记录
	kubeConfigRecord := &model.UserKubeConfig{
		ClusterID:      clusterID,
		UserID:         userID,
		ServiceAccount: serviceAccount,
		Namespace:      namespace,
		IsActive:       true,
		CreatedBy:      userID,
	}

	if err := s.db.Create(kubeConfigRecord).Error; err != nil {
		return fmt.Errorf("创建凭据记录失败: %w", err)
	}

	return nil
}
