package service

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

const memberManagedLabel = "opshub.ydcloud-dy.com/managed-by"
const memberVersionLabel = "opshub.ydcloud-dy.com/member-access"

func validateMemberRoleRef(ctx context.Context, client kubernetes.Interface, roleName, namespace, kind string) error {
	if errs := validation.IsDNS1123Subdomain(roleName); len(errs) > 0 {
		return errors.New("角色名称无效")
	}
	if namespace != "" {
		if errs := validation.IsDNS1123Label(namespace); len(errs) > 0 {
			return errors.New("命名空间名称无效")
		}
		ns, err := client.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("目标命名空间不可用: %w", err)
		}
		if ns.DeletionTimestamp != nil || ns.Status.Phase == corev1.NamespaceTerminating {
			return errors.New("目标命名空间正在删除")
		}
	}
	if kind == "ClusterRole" {
		role, err := client.RbacV1().ClusterRoles().Get(ctx, roleName, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("目标 ClusterRole 不存在或无法读取: %w", err)
		}
		if template, ok := FindMemberRoleTemplate(roleName); ok {
			if role.Labels[memberManagedLabel] != "opshub" || role.Labels[memberVersionLabel] != "v2" || role.AggregationRule != nil || !reflect.DeepEqual(role.Rules, template.Rules) {
				return errors.New("角色模板规则已变更，拒绝绑定")
			}
		}
		return nil
	}
	if kind != "Role" || namespace == "" {
		return errors.New("Role 必须绑定在命名空间内")
	}
	_, err := client.RbacV1().Roles(namespace).Get(ctx, roleName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("目标 Role 不存在或无法读取: %w", err)
	}
	return nil
}

func ensureMemberServiceAccount(ctx context.Context, client kubernetes.Interface, name, namespace string, tracked bool) error {
	_, err := ensureMemberServiceAccountWithResult(ctx, client, name, namespace, tracked)
	return err
}

func ensureMemberServiceAccountWithResult(ctx context.Context, client kubernetes.Interface, name, namespace string, tracked bool) (*corev1.ServiceAccount, error) {
	if len(validation.IsDNS1123Subdomain(name)) > 0 || len(validation.IsDNS1123Label(namespace)) > 0 {
		return nil, errors.New("用户对应的 Kubernetes 身份名称无效")
	}
	_, err := client.CoreV1().ServiceAccounts(namespace).Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		if !tracked {
			return nil, errors.New("同名 ServiceAccount 没有登记为当前用户凭据，拒绝自动接管")
		}
		return nil, nil
	}
	if !apierrors.IsNotFound(err) {
		return nil, err
	}
	created, err := client.CoreV1().ServiceAccounts(namespace).Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{memberManagedLabel: "opshub"}}}, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return ensureMemberServiceAccountWithResult(ctx, client, name, namespace, tracked)
	}
	return created, err
}

func createMemberBinding(ctx context.Context, client kubernetes.Interface, binding *model.K8sUserRoleBinding) error {
	binding.BindingName = fmt.Sprintf("opshub-%s-%s", binding.RoleName, binding.SubjectName)
	if len(validation.IsDNS1123Subdomain(binding.BindingName)) > 0 {
		return errors.New("角色绑定名称过长或无效")
	}
	object := metav1.ObjectMeta{Name: binding.BindingName, Labels: map[string]string{memberManagedLabel: "opshub", memberVersionLabel: "v2"}}
	subjects := []rbacv1.Subject{{Kind: "ServiceAccount", Name: binding.SubjectName, Namespace: binding.SubjectNamespace}}
	ref := rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: binding.RoleType, Name: binding.RoleName}
	// Binding scope and reference kind are different concepts. A RoleBinding can
	// reference a reusable ClusterRole without granting cluster-wide permission.
	if binding.RoleNamespace == "" {
		if binding.RoleType != "ClusterRole" {
			return errors.New("集群授权必须引用 ClusterRole")
		}
		binding.BindingKind = "ClusterRoleBinding"
		created, err := client.RbacV1().ClusterRoleBindings().Create(ctx, &rbacv1.ClusterRoleBinding{ObjectMeta: object, RoleRef: ref, Subjects: subjects}, metav1.CreateOptions{})
		if err != nil {
			return fmt.Errorf("创建集群角色绑定失败（不会接管现有同名绑定）: %w", err)
		}
		binding.BindingUID = string(created.UID)
	} else {
		binding.BindingKind = "RoleBinding"
		object.Namespace = binding.RoleNamespace
		created, err := client.RbacV1().RoleBindings(binding.RoleNamespace).Create(ctx, &rbacv1.RoleBinding{ObjectMeta: object, RoleRef: ref, Subjects: subjects}, metav1.CreateOptions{})
		if err != nil {
			return fmt.Errorf("创建命名空间角色绑定失败（不会接管现有同名绑定）: %w", err)
		}
		binding.BindingUID = string(created.UID)
	}
	return nil
}

func validateMemberBindingOwner(binding *model.K8sUserRoleBinding, metadata metav1.ObjectMeta, ref rbacv1.RoleRef, subjects []rbacv1.Subject) error {
	expected := rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: binding.RoleType, Name: binding.RoleName}
	// Empty APIGroup is accepted only for records made by older OpsHub releases.
	if binding.BindingKind == "" && ref.APIGroup == "" {
		ref.APIGroup = rbacv1.GroupName
	}
	if metadata.Labels[memberManagedLabel] != "opshub" || ref != expected || len(subjects) != 1 || subjects[0].Kind != "ServiceAccount" || subjects[0].Name != binding.SubjectName || subjects[0].Namespace != binding.SubjectNamespace {
		return errors.New("Kubernetes 绑定身份或所有权不匹配，拒绝删除；请管理员核对原绑定")
	}
	if binding.BindingUID != "" && binding.BindingUID != string(metadata.UID) {
		return errors.New("Kubernetes 绑定已被替换，拒绝删除新对象")
	}
	return nil
}

func effectiveMemberBindingKind(binding *model.K8sUserRoleBinding) string {
	if binding.BindingKind != "" {
		return binding.BindingKind
	}
	// Legacy implementations chose the binding object using the reference kind.
	switch binding.RoleType {
	case "ClusterRole":
		return "ClusterRoleBinding"
	case "Role":
		return "RoleBinding"
	default:
		return ""
	}
}

func effectiveMemberBindingName(binding *model.K8sUserRoleBinding) string {
	if binding.BindingName != "" {
		return binding.BindingName
	}
	return fmt.Sprintf("opshub-%s-%s", binding.RoleName, binding.SubjectName)
}

type memberBindingObject struct {
	metadata metav1.ObjectMeta
	roleRef  rbacv1.RoleRef
	subjects []rbacv1.Subject
}

func readMemberBinding(ctx context.Context, client kubernetes.Interface, binding *model.K8sUserRoleBinding) (*memberBindingObject, error) {
	name := effectiveMemberBindingName(binding)
	kind := effectiveMemberBindingKind(binding)
	var object memberBindingObject
	switch {
	case kind == "ClusterRoleBinding":
		current, err := client.RbacV1().ClusterRoleBindings().Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		object = memberBindingObject{current.ObjectMeta, current.RoleRef, current.Subjects}
	case kind == "RoleBinding" && binding.RoleNamespace != "":
		current, err := client.RbacV1().RoleBindings(binding.RoleNamespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		object = memberBindingObject{current.ObjectMeta, current.RoleRef, current.Subjects}
	default:
		return nil, errors.New("绑定作用域无效")
	}
	if err := validateMemberBindingOwner(binding, object.metadata, object.roleRef, object.subjects); err != nil {
		return nil, err
	}
	return &object, nil
}

func removeMemberBinding(ctx context.Context, client kubernetes.Interface, binding *model.K8sUserRoleBinding) (*memberBindingObject, error) {
	object, err := readMemberBinding(ctx, client, binding)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	name := effectiveMemberBindingName(binding)
	options := metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &object.metadata.UID, ResourceVersion: &object.metadata.ResourceVersion}}
	if effectiveMemberBindingKind(binding) == "ClusterRoleBinding" {
		err = client.RbacV1().ClusterRoleBindings().Delete(ctx, name, options)
	} else {
		err = client.RbacV1().RoleBindings(binding.RoleNamespace).Delete(ctx, name, options)
	}
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	return object, err
}

func restoreMemberBinding(ctx context.Context, client kubernetes.Interface, binding *model.K8sUserRoleBinding, object *memberBindingObject) (string, error) {
	metadata := metav1.ObjectMeta{Name: object.metadata.Name, Namespace: object.metadata.Namespace, Labels: object.metadata.Labels, Annotations: object.metadata.Annotations}
	if effectiveMemberBindingKind(binding) == "ClusterRoleBinding" {
		restored, err := client.RbacV1().ClusterRoleBindings().Create(ctx, &rbacv1.ClusterRoleBinding{ObjectMeta: metadata, RoleRef: object.roleRef, Subjects: object.subjects}, metav1.CreateOptions{})
		if err != nil {
			return "", err
		}
		return string(restored.UID), nil
	}
	restored, err := client.RbacV1().RoleBindings(binding.RoleNamespace).Create(ctx, &rbacv1.RoleBinding{ObjectMeta: metadata, RoleRef: object.roleRef, Subjects: object.subjects}, metav1.CreateOptions{})
	if err != nil {
		return "", err
	}
	return string(restored.UID), nil
}

func deleteMemberBinding(ctx context.Context, client kubernetes.Interface, binding *model.K8sUserRoleBinding) error {
	_, err := removeMemberBinding(ctx, client, binding)
	return err
}
