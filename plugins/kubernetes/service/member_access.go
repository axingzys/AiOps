package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

var ErrMemberAccessInvalid = errors.New("成员授权参数无效")

type MemberAccessService struct {
	db       *gorm.DB
	clusters *ClusterService
	bindings *RoleBindingService
}

func NewMemberAccessService(db *gorm.DB, clusters *ClusterService) *MemberAccessService {
	return &MemberAccessService{db: db, clusters: clusters, bindings: NewRoleBindingService(db)}
}

type MemberGrant struct {
	ID                  uint64    `json:"id"`
	ClusterID           uint64    `json:"clusterId"`
	UserID              uint64    `json:"userId"`
	Username            string    `json:"username"`
	RealName            string    `json:"realName"`
	UserStatus          int       `json:"userStatus"`
	SourceRoleID        uint64    `json:"sourceRoleId"`
	Source              string    `json:"source"`
	PlatformRoleName    string    `json:"platformRoleName,omitempty"`
	RoleName            string    `json:"roleName"`
	RoleNamespace       string    `json:"roleNamespace"`
	RoleType            string    `json:"roleType"`
	BindingKind         string    `json:"bindingKind"`
	Scope               string    `json:"scope"`
	CreatedAt           time.Time `json:"createdAt"`
	Legacy              bool      `json:"legacy"`
	State               string    `json:"state"`
	Warning             string    `json:"warning"`
	RecommendedRoleName string    `json:"recommendedRoleName,omitempty"`
}

func legacyMemberRecommendation(name, scope string) string {
	switch name {
	case "cluster-owner", "cluster-admin":
		return "opshub-v2-cluster-admin"
	case "cluster-viewer":
		return "opshub-v2-cluster-viewer"
	case "namespace-viewer", "workspace-viewer":
		if scope == "namespace" {
			return "opshub-v2-namespace-viewer"
		}
	case "namespace-admin", "namespace-operator", "namespace-owner", "workspace-admin":
		if scope == "namespace" {
			return "opshub-v2-namespace-operator"
		}
	}
	return ""
}

func (s *MemberAccessService) checkCluster(ctx context.Context, id uint64) error {
	if id == 0 {
		return ErrMemberAccessInvalid
	}
	var count int64
	if err := s.db.WithContext(ctx).Table("k8s_clusters").Where("id = ? AND is_deleted = 0", id).Count(&count).Error; err != nil {
		return err
	}
	if count != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (s *MemberAccessService) List(ctx context.Context, clusterID uint64) ([]MemberGrant, error) {
	if err := s.checkCluster(ctx, clusterID); err != nil {
		return nil, err
	}
	rows := []MemberGrant{}
	err := s.db.WithContext(ctx).Table("k8s_user_role_bindings AS b").
		Select("b.id, b.cluster_id, b.user_id, b.role_name, b.role_namespace, b.role_type, b.binding_kind, b.created_at, b.source_role_id, r.name AS platform_role_name, u.username, u.real_name, u.status AS user_status").
		Joins("LEFT JOIN sys_user u ON u.id = b.user_id").
		Joins("LEFT JOIN sys_role r ON r.id = b.source_role_id").Where("b.cluster_id = ?", clusterID).Order("b.created_at DESC, b.id DESC").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for i := range rows {
		describeMemberGrant(&rows[i])
	}
	if s.db.Migrator().HasTable(&model.K8sPendingRevocation{}) {
		var pending []struct {
			ID            uint64
			ClusterID     uint64
			UserID        uint64
			RoleName      string
			RoleNamespace string
			RoleType      string
			BindingKind   string
			CreatedAt     time.Time
			LastError     string
			Username      string
			RealName      string
			UserStatus    int
		}
		if err := s.db.WithContext(ctx).Table("k8s_pending_revocations AS p").
			Select("p.id, p.cluster_id, p.user_id, p.role_name, p.role_namespace, p.role_type, p.binding_kind, p.created_at, p.last_error, u.username, u.real_name, u.status AS user_status").
			Joins("LEFT JOIN sys_user u ON u.id = p.user_id").
			Where("p.cluster_id = ? AND p.target_kind = 'binding'", clusterID).
			Order("p.created_at DESC, p.id DESC").Scan(&pending).Error; err == nil {
			for _, item := range pending {
				rows = append(rows, MemberGrant{
					ID:            item.ID,
					ClusterID:     item.ClusterID,
					UserID:        item.UserID,
					Username:      item.Username,
					RealName:      item.RealName,
					UserStatus:    item.UserStatus,
					RoleName:      item.RoleName,
					RoleNamespace: item.RoleNamespace,
					RoleType:      item.RoleType,
					BindingKind:   item.BindingKind,
					Scope:         memberScope(item.RoleNamespace),
					Source:        "pending_revoke",
					State:         "pending_revoke",
					Warning:       "平台访问已立即吊销；集群暂不可达，后台将自动重试回收集群侧绑定。",
					CreatedAt:     item.CreatedAt,
				})
			}
		}
	}
	return rows, nil
}

func describeMemberGrant(row *MemberGrant) {
	row.Source = "user_direct"
	if row.SourceRoleID != 0 {
		row.Source = "platform_role"
	}
	_, template := FindMemberRoleTemplate(row.RoleName)
	row.Legacy = !template || row.BindingKind == "" || row.RoleType != "ClusterRole"
	row.Scope = memberScope(row.RoleNamespace)
	row.State = "recorded"
	if row.Legacy {
		row.State = "legacy"
		row.Warning = "历史授权保留原规则，尚未迁移；旧只读角色可能包含 Secrets。迁移前请查看规则并确认。"
		if row.RoleType == "ClusterRole" && row.RoleNamespace != "" && row.BindingKind == "" {
			row.Scope = "cluster"
			row.Warning = "历史记录的角色类型与命名空间不一致；旧实现可能建立集群级绑定。请核对迁移预览，不能按命名空间授权理解。"
		}
		row.RecommendedRoleName = legacyMemberRecommendation(row.RoleName, row.Scope)
	}
	if row.UserStatus != 1 {
		row.Warning = strings.TrimSpace(row.Warning + " 用户已停用或不存在；授权记录尚未撤销。")
	}
}

type MemberGrantRequest struct {
	ClusterID  uint64   `json:"clusterId"`
	UserID     uint64   `json:"userId"`
	RoleName   string   `json:"roleName"`
	Scope      string   `json:"scope"`
	Namespaces []string `json:"namespaces"`
}

type MemberGrantResult struct {
	Namespace string `json:"namespace"`
	Success   bool   `json:"success"`
	Error     string `json:"error,omitempty"`
	BindingID uint64 `json:"bindingId,omitempty"`
}

type MemberGrantResponse struct {
	Results   []MemberGrantResult `json:"results"`
	Succeeded int                 `json:"succeeded"`
	Failed    int                 `json:"failed"`
}

func validateMemberGrantRequest(req MemberGrantRequest) (MemberRoleTemplate, []string, error) {
	template, found := FindMemberRoleTemplate(req.RoleName)
	if req.ClusterID == 0 || req.UserID == 0 || !found || !template.AllowsScope(req.Scope) {
		return template, nil, ErrMemberAccessInvalid
	}
	if req.Scope == "cluster" {
		if len(req.Namespaces) != 0 {
			return template, nil, fmt.Errorf("%w：集群级授权不能指定命名空间", ErrMemberAccessInvalid)
		}
		return template, []string{""}, nil
	}
	if len(req.Namespaces) == 0 || len(req.Namespaces) > 100 {
		return template, nil, fmt.Errorf("%w：请选择 1 至 100 个命名空间", ErrMemberAccessInvalid)
	}
	seen := map[string]bool{}
	namespaces := []string{}
	for _, namespace := range req.Namespaces {
		if len(validation.IsDNS1123Label(namespace)) > 0 {
			return template, nil, fmt.Errorf("%w：命名空间名称无效", ErrMemberAccessInvalid)
		}
		if !seen[namespace] {
			seen[namespace] = true
			namespaces = append(namespaces, namespace)
		}
	}
	return template, namespaces, nil
}

func (s *MemberAccessService) Grant(ctx context.Context, actor uint, req MemberGrantRequest) (*MemberGrantResponse, error) {
	template, namespaces, err := validateMemberGrantRequest(req)
	if err != nil {
		return nil, err
	}
	if err := s.checkCluster(ctx, req.ClusterID); err != nil {
		return nil, err
	}
	var count int64
	if err := s.db.WithContext(ctx).Table("sys_user").Where("id = ? AND status = 1 AND deleted_at IS NULL", req.UserID).Count(&count).Error; err != nil {
		return nil, err
	}
	if count != 1 {
		return nil, fmt.Errorf("%w：用户不存在或已停用", ErrMemberAccessInvalid)
	}
	client, err := s.clusters.GetClientsetForUser(ctx, uint(req.ClusterID), actor)
	if err != nil {
		return nil, err
	}
	if err := EnsureMemberRoleTemplate(ctx, client, template); err != nil {
		return nil, err
	}
	result := &MemberGrantResponse{Results: []MemberGrantResult{}}
	for _, namespace := range namespaces {
		item := MemberGrantResult{Namespace: namespace}
		binding, err := s.bindings.bindUserRole(ctx, req.ClusterID, req.UserID, req.RoleName, namespace, "ClusterRole", uint64(actor))
		if err != nil {
			item.Error = err.Error()
			result.Failed++
		} else {
			item.Success = true
			item.BindingID = binding.ID
			result.Succeeded++
		}
		result.Results = append(result.Results, item)
	}
	s.clusters.ClearClientsetCache(uint(req.ClusterID))
	return result, nil
}

func (s *MemberAccessService) Revoke(ctx context.Context, clusterID, bindingID uint64) error {
	if bindingID == 0 {
		return ErrMemberAccessInvalid
	}
	if err := s.checkCluster(ctx, clusterID); err != nil {
		return err
	}
	if err := s.bindings.UnbindUserRoleByID(ctx, clusterID, bindingID); err != nil {
		return err
	}
	s.clusters.ClearClientsetCache(uint(clusterID))
	return nil
}

type MemberMigrationPreview struct {
	Binding             MemberGrant         `json:"binding"`
	CurrentRules        []rbacv1.PolicyRule `json:"currentRules"`
	RecommendedRoleName string              `json:"recommendedRoleName"`
	RecommendedRole     *MemberRoleTemplate `json:"recommendedRole,omitempty"`
	Warning             string              `json:"warning"`
}

func (s *MemberAccessService) MigrationPreview(ctx context.Context, actor uint, clusterID, bindingID uint64) (*MemberMigrationPreview, error) {
	grants, err := s.List(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	var selected *MemberGrant
	for i := range grants {
		if grants[i].ID == bindingID {
			selected = &grants[i]
			break
		}
	}
	if selected == nil {
		return nil, gorm.ErrRecordNotFound
	}
	preview := &MemberMigrationPreview{Binding: *selected, CurrentRules: []rbacv1.PolicyRule{}, RecommendedRoleName: selected.RecommendedRoleName,
		Warning: "本页面只预览，不会修改旧授权。先确认新角色的作用域和权限，再新增授权并撤销旧授权；保留旧授权期间权限会取并集。"}
	if recommended, found := FindMemberRoleTemplate(selected.RecommendedRoleName); found {
		preview.RecommendedRole = &recommended
	}
	client, err := s.clusters.GetClientsetForUser(ctx, uint(clusterID), actor)
	if err != nil {
		return nil, err
	}
	if selected.RoleType == "ClusterRole" {
		role, getErr := client.RbacV1().ClusterRoles().Get(ctx, selected.RoleName, metav1.GetOptions{})
		err = getErr
		if err == nil {
			preview.CurrentRules = role.Rules
		}
	} else if selected.RoleType == "Role" && selected.RoleNamespace != "" {
		role, getErr := client.RbacV1().Roles(selected.RoleNamespace).Get(ctx, selected.RoleName, metav1.GetOptions{})
		err = getErr
		if err == nil {
			preview.CurrentRules = role.Rules
		}
	} else {
		return nil, ErrMemberAccessInvalid
	}
	if apierrors.IsNotFound(err) {
		preview.Warning += " 原角色已不存在，请核对绑定状态。"
	} else if err != nil {
		return nil, err
	}
	return preview, nil
}

// RequireMemberAccessAdmin checks current account and role status on every request.
func RequireMemberAccessAdmin(ctx context.Context, db *gorm.DB, actor uint) error {
	admin, err := resolveActivePlatformAdmin(ctx, db, actor)
	if err != nil {
		return err
	}
	if !admin {
		return ErrClusterAccessDenied
	}
	return nil
}
