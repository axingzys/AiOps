package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	pathvalidation "k8s.io/apimachinery/pkg/api/validation/path"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

type ClientAccessRoleRequest struct {
	Namespace string `json:"namespace"`
	RoleKind  string `json:"roleKind"`
	RoleName  string `json:"roleName"`
	RoleHash  string `json:"roleHash"`
}

type ClientAccessBindingRequest struct {
	Kind            string `json:"kind"`
	Name            string `json:"name"`
	Namespace       string `json:"namespace"`
	UID             string `json:"uid"`
	ResourceVersion string `json:"resourceVersion"`
	Hash            string `json:"hash"`
}

type ClientAccessRequest struct {
	Subject          ClientAccessSubject         `json:"subject"`
	Action           string                      `json:"action"`
	Grants           []ClientAccessRoleRequest   `json:"grants,omitempty"`
	Binding          *ClientAccessBindingRequest `json:"binding,omitempty"`
	Role             *ClientAccessRoleRequest    `json:"role,omitempty"`
	ValidityDays     int                         `json:"validityDays,omitempty"`
	TokenSeconds     int64                       `json:"tokenSeconds,omitempty"`
	DefaultNamespace string                      `json:"defaultNamespace,omitempty"`
	IdempotencyKey   string                      `json:"idempotencyKey"`
}

type clientAccessPlan struct {
	Request      ClientAccessRequest `json:"request"`
	RequestHash  string              `json:"requestHash"`
	CredentialID string              `json:"credentialId,omitempty"`
}

func validateClientAccessRequest(request ClientAccessRequest) error {
	if err := validateClientSubject(request.Subject); err != nil {
		return err
	}
	if strings.TrimSpace(request.IdempotencyKey) == "" || len(request.IdempotencyKey) > 128 {
		return ErrNamespaceAccessInvalid
	}
	switch request.Action {
	case "grant":
		if len(request.Grants) == 0 || len(request.Grants) > 16 || request.Binding != nil || request.Role != nil {
			return ErrNamespaceAccessInvalid
		}
		seen := map[string]bool{}
		for _, grant := range request.Grants {
			if len(validation.IsDNS1123Label(grant.Namespace)) != 0 || !validClientRoleRequest(grant, false) {
				return ErrNamespaceAccessInvalid
			}
			key := clientRoleKey(grant.RoleKind, grant.Namespace, grant.RoleName) + "/" + grant.Namespace
			if seen[key] {
				return ErrNamespaceAccessInvalid
			}
			seen[key] = true
		}
	case "binding-update", "binding-revoke":
		b := request.Binding
		if b == nil || len(request.Grants) != 0 || b.UID == "" || b.ResourceVersion == "" || len(b.Hash) != 64 || !validClientRBACName(b.Name) {
			return ErrNamespaceAccessInvalid
		}
		if (b.Kind != "RoleBinding" && b.Kind != "ClusterRoleBinding") || (b.Kind == "RoleBinding" && len(validation.IsDNS1123Label(b.Namespace)) != 0) || (b.Kind == "ClusterRoleBinding" && b.Namespace != "") {
			return ErrNamespaceAccessInvalid
		}
		if request.Action == "binding-update" && (request.Role == nil || request.Role.Namespace != b.Namespace || !validClientRoleRequest(*request.Role, b.Kind == "ClusterRoleBinding")) {
			return ErrNamespaceAccessInvalid
		}
		if request.Action == "binding-revoke" && request.Role != nil {
			return ErrNamespaceAccessInvalid
		}
	case "issue":
		if request.Subject.Kind == "Group" || len(request.Grants) != 0 || request.Role != nil || request.Binding != nil || len(validation.IsDNS1123Label(request.DefaultNamespace)) != 0 {
			return ErrNamespaceAccessInvalid
		}
		if request.Subject.Kind == "User" && request.ValidityDays != 30 && request.ValidityDays != 90 && request.ValidityDays != 365 {
			return ErrNamespaceAccessInvalid
		}
		if request.Subject.Kind == "ServiceAccount" && request.TokenSeconds != 3600 && request.TokenSeconds != 21600 && request.TokenSeconds != 86400 {
			return ErrNamespaceAccessInvalid
		}
	default:
		return ErrNamespaceAccessInvalid
	}
	return nil
}

func validClientRoleRequest(role ClientAccessRoleRequest, global bool) bool {
	return validClientRBACName(role.RoleName) && len(role.RoleHash) == 64 &&
		(role.RoleKind == "ClusterRole" || (!global && role.RoleKind == "Role"))
}

func validClientRBACName(name string) bool {
	return name != "" && len(name) <= 253 && len(pathvalidation.IsValidPathSegmentName(name)) == 0 && !strings.ContainsAny(name, "\x00\r\n\t")
}

func (s *ClientAccessService) Validate(_ context.Context, request ResourceOperationRequest) error {
	var plan clientAccessPlan
	if json.Unmarshal(request.Payload, &plan) != nil || request.Kind != clientAccessKind || clientIdentityID(request.Target.ClusterID, plan.Request.Subject) != request.Target.Name || request.Target.Resource != "client-access" || request.Target.Namespace != "" || request.Target.UID != "" || request.Target.APIGroup != "opshub.io" || request.Target.Version != "v1" || request.Target.Kind != "ClientAccessIdentity" || plan.RequestHash != operationDigest(plan.Request) || plan.Request.IdempotencyKey != request.IdempotencyKey {
		return ErrResourceOperationInvalid
	}
	if err := validateClientAccessRequest(plan.Request); err != nil {
		return err
	}
	if plan.Request.Action == "issue" {
		if _, err := uuid.Parse(plan.CredentialID); err != nil {
			return ErrResourceOperationInvalid
		}
	}
	return nil
}

func (s *ClientAccessService) SubmitClient(ctx context.Context, actor, cluster uint, request ClientAccessRequest) (*model.ResourceOperation, error) {
	if err := s.authorize(ctx, actor, cluster); err != nil {
		return nil, err
	}
	if err := validateClientAccessRequest(request); err != nil {
		return nil, err
	}
	id := clientIdentityID(cluster, request.Subject)
	digest := operationDigest(request)
	var previous model.ResourceOperation
	err := s.db.WithContext(ctx).Where("actor_id = ? AND idempotency_key = ?", actor, request.IdempotencyKey).First(&previous).Error
	if err == nil {
		var old clientAccessPlan
		if previous.Kind != clientAccessKind || previous.Target.ClusterID != cluster || json.Unmarshal(previous.Payload, &old) != nil || old.RequestHash != digest {
			return nil, ErrResourceOperationConflict
		}
		return &previous, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	client, _, err := s.adminClient(ctx, actor, cluster)
	if err != nil {
		return nil, err
	}
	if err := preflightClientRequest(ctx, client, cluster, request); err != nil {
		return nil, err
	}
	plan := clientAccessPlan{Request: request, RequestHash: digest}
	var credential *model.ClientAccessCredential
	if request.Action == "issue" {
		plan.CredentialID = uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("opshub-client-credential:%d:%d:%s", actor, cluster, request.IdempotencyKey))).String()
		credential, err = prepareClientCredential(cluster, id, plan.CredentialID, actor, request)
		if err != nil {
			return nil, err
		}
	}
	payload, _ := json.Marshal(plan)
	opReq, hash, err := normalizeOperationRequest(ResourceOperationRequest{ActorID: actor, Kind: clientAccessKind, Target: model.ResourceRef{ClusterID: cluster, APIGroup: "opshub.io", Version: "v1", Resource: "client-access", Kind: "ClientAccessIdentity", Name: id}, Payload: payload, IdempotencyKey: request.IdempotencyKey})
	if err != nil {
		return nil, err
	}
	op := newResourceOperation(opReq, hash)
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		identity := model.ClientAccessIdentity{ID: id, ClusterID: cluster, Kind: request.Subject.Kind, Name: request.Subject.Name, Namespace: request.Subject.Namespace, ServiceAccountUID: request.Subject.UID, CreatedBy: actor}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&identity).Error; err != nil {
			return err
		}
		if credential != nil {
			credential.OperationID = op.ID
			if err := tx.Create(credential).Error; err != nil {
				return err
			}
		}
		if err := insertResourceOperation(tx, op); err != nil {
			return err
		}
		return tx.Create(&model.ClientAccessAudit{IdentityID: id, ClusterID: cluster, ActorID: actor, Action: request.Action, OperationID: op.ID}).Error
	})
	if err != nil {
		if s.db.WithContext(ctx).Where("actor_id = ? AND idempotency_key = ?", actor, request.IdempotencyKey).First(&previous).Error == nil {
			var old clientAccessPlan
			if previous.Kind == clientAccessKind && previous.Target.ClusterID == cluster && json.Unmarshal(previous.Payload, &old) == nil && old.RequestHash == digest {
				return &previous, nil
			}
		}
		return nil, err
	}
	return op, nil
}

func checkClientAccount(ctx context.Context, client kubernetes.Interface, subject ClientAccessSubject) error {
	if subject.Kind != "ServiceAccount" {
		return nil
	}
	account, err := client.CoreV1().ServiceAccounts(subject.Namespace).Get(ctx, subject.Name, metav1.GetOptions{})
	if err != nil {
		return accessAPIError("核查服务账号失败", err)
	}
	if subject.UID == "" || string(account.UID) != subject.UID || account.DeletionTimestamp != nil {
		return accessFail("服务账号已变化，请刷新后重新选择")
	}
	return nil
}

func checkClientRole(ctx context.Context, client kubernetes.Interface, role ClientAccessRoleRequest) error {
	if role.Namespace != "" {
		ns, err := client.CoreV1().Namespaces().Get(ctx, role.Namespace, metav1.GetOptions{})
		if err != nil {
			return accessAPIError("读取目标命名空间失败", err)
		}
		if ns.DeletionTimestamp != nil || ns.Status.Phase == corev1.NamespaceTerminating {
			return accessFail("目标命名空间正在删除")
		}
	}
	var rules []rbacv1.PolicyRule
	if role.RoleKind == "Role" {
		r, err := client.RbacV1().Roles(role.Namespace).Get(ctx, role.RoleName, metav1.GetOptions{})
		if err != nil {
			return accessAPIError("读取所选角色失败", err)
		}
		rules = r.Rules
	} else {
		r, err := client.RbacV1().ClusterRoles().Get(ctx, role.RoleName, metav1.GetOptions{})
		if err != nil {
			return accessAPIError("读取所选角色失败", err)
		}
		rules = r.Rules
	}
	if operationDigest(rules) != role.RoleHash {
		return accessFail("所选角色规则已变化，请刷新权限预览后重新提交")
	}
	return nil
}

func readClientBinding(ctx context.Context, client kubernetes.Interface, request ClientAccessBindingRequest, subject ClientAccessSubject) (*rbacv1.RoleBinding, *rbacv1.ClusterRoleBinding, error) {
	var meta metav1.ObjectMeta
	var ref rbacv1.RoleRef
	var subjects []rbacv1.Subject
	var rb *rbacv1.RoleBinding
	var crb *rbacv1.ClusterRoleBinding
	var err error
	if request.Kind == "RoleBinding" {
		rb, err = client.RbacV1().RoleBindings(request.Namespace).Get(ctx, request.Name, metav1.GetOptions{})
		if err == nil {
			meta, ref, subjects = rb.ObjectMeta, rb.RoleRef, rb.Subjects
		}
	} else {
		crb, err = client.RbacV1().ClusterRoleBindings().Get(ctx, request.Name, metav1.GetOptions{})
		if err == nil {
			meta, ref, subjects = crb.ObjectMeta, crb.RoleRef, crb.Subjects
		}
	}
	if err != nil {
		return nil, nil, accessAPIError("读取已有授权绑定失败", err)
	}
	if string(meta.UID) != request.UID || meta.ResourceVersion != request.ResourceVersion || clientBindingHash(ref, subjects) != request.Hash {
		return nil, nil, accessFail("授权绑定已发生变化，请刷新后重新提交")
	}
	if clientBindingSource(meta.Labels) == "platform" || len(meta.OwnerReferences) != 0 || meta.DeletionTimestamp != nil {
		return nil, nil, accessFail("此绑定由平台成员或控制器维护，请使用原管理入口")
	}
	for _, item := range subjects {
		if clientSubjectMatches(item, request.Namespace, subject) {
			return rb, crb, nil
		}
	}
	return nil, nil, accessFail("当前绑定已不包含所选身份，请刷新")
}

func preflightClientRequest(ctx context.Context, client kubernetes.Interface, cluster uint, request ClientAccessRequest) error {
	if err := checkClientAccount(ctx, client, request.Subject); err != nil {
		return err
	}
	if request.Action == "issue" {
		ns, err := client.CoreV1().Namespaces().Get(ctx, request.DefaultNamespace, metav1.GetOptions{})
		if err != nil {
			return accessAPIError("读取默认命名空间失败", err)
		}
		if ns.DeletionTimestamp != nil {
			return accessFail("默认命名空间正在删除")
		}
		return nil
	}
	if request.Binding != nil {
		rb, crb, err := readClientBinding(ctx, client, *request.Binding, request.Subject)
		if err != nil {
			return err
		}
		if request.Role != nil {
			ref := rbacv1.RoleRef{}
			if rb != nil {
				ref = rb.RoleRef
			} else {
				ref = crb.RoleRef
			}
			if ref.Kind == request.Role.RoleKind && ref.Name == request.Role.RoleName {
				return accessFail("当前绑定已使用所选角色，无需修改")
			}
		}
	}
	for _, role := range request.Grants {
		if err := checkClientRole(ctx, client, role); err != nil {
			return err
		}
	}
	if request.Role != nil {
		return checkClientRole(ctx, client, *request.Role)
	}
	return nil
}

type clientAccessApplied struct {
	Namespace string `json:"namespace"`
	Binding   string `json:"binding"`
	Action    string `json:"action"`
}

func (s *ClientAccessService) Execute(ctx context.Context, execution *ResourceOperationExecution) (json.RawMessage, error) {
	if err := s.Validate(ctx, operationRequest(&execution.Operation)); err != nil {
		return nil, ResourceOperationSafeFailure("InvalidClientAccess", "客户端访问任务参数无效")
	}
	var plan clientAccessPlan
	_ = json.Unmarshal(execution.Payload, &plan)
	request := plan.Request
	client, cfg, err := s.adminClient(ctx, execution.Operation.ActorID, execution.Target.ClusterID)
	if err != nil {
		return nil, ResourceOperationSafeFailure("ClientAccessUnavailable", "无法连接目标集群，尚未执行变更")
	}
	if err := preflightClientRequest(ctx, client, execution.Target.ClusterID, request); err != nil {
		return nil, ResourceOperationSafeFailure("ClientAccessPreflight", accessFailureMessage(err))
	}
	if err := execution.Emit(ctx, "preflight", "已核对身份与所选权限；其他来源的授权继续保留"); err != nil {
		return nil, err
	}
	applied := []clientAccessApplied{}
	if request.Action == "issue" {
		if err := s.issueClientCredential(ctx, execution, client, cfg, plan); err != nil {
			_ = execution.Emit(ctx, "needs-verification", accessFailureMessage(err))
			return nil, err
		}
		return json.Marshal(map[string]any{"identityId": execution.Target.Name, "credentialId": plan.CredentialID})
	}
	// Once any write is attempted, uncertain outcomes retain the existing durable
	// reservation. A partial batch is never advertised as rolled back or complete.
	applyErr := func() error {
		roles := request.Grants
		if request.Role != nil {
			roles = []ClientAccessRoleRequest{*request.Role}
		}
		for index, role := range roles {
			if err := execution.Emit(ctx, "authorizing", "正在处理命名空间授权："+role.Namespace); err != nil {
				return err
			}
			binding, action, err := ensureClientGrant(ctx, client, execution, request.Subject, role, index, request.Binding != nil && request.Binding.Kind == "ClusterRoleBinding")
			if err != nil {
				return err
			}
			if err := s.recordClientGrant(ctx, execution, binding, "active", action); err != nil {
				return err
			}
			applied = append(applied, clientAccessApplied{Namespace: binding.Namespace, Binding: binding.Name, Action: action})
		}
		if request.Binding != nil {
			binding, err := removeClientBindingSubject(ctx, client, execution, *request.Binding, request.Subject)
			if err != nil {
				return err
			}
			if err := s.recordClientGrant(ctx, execution, binding, "revoked", "binding-revoked"); err != nil {
				return err
			}
			applied = append(applied, clientAccessApplied{Namespace: binding.Namespace, Binding: binding.Name, Action: "revoked"})
		}
		return nil
	}()
	result, _ := json.Marshal(map[string]any{"identityId": execution.Target.Name, "applied": applied})
	if applyErr != nil {
		_ = execution.Emit(ctx, "failure-detail", accessFailureMessage(applyErr))
		_ = execution.Emit(ctx, "needs-verification", "变更未全部完成，请核对逐项结果及实际绑定；未自动删除其他授权")
		return result, applyErr
	}
	return result, nil
}

func ensureClientGrant(ctx context.Context, client kubernetes.Interface, execution *ResourceOperationExecution, subject ClientAccessSubject, role ClientAccessRoleRequest, index int, global bool) (ClientAccessBinding, string, error) {
	if err := checkClientRole(ctx, client, role); err != nil {
		return ClientAccessBinding{}, "", err
	}
	ref := rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: role.RoleKind, Name: role.RoleName}
	principal := rbacv1.Subject{APIGroup: rbacv1.GroupName, Kind: subject.Kind, Name: subject.Name}
	if subject.Kind == "ServiceAccount" {
		principal.APIGroup, principal.Namespace = "", subject.Namespace
	}
	name := "opshub-client-" + uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("%s:%d", execution.Operation.ID, index))).String()
	meta := metav1.ObjectMeta{Name: name, Namespace: role.Namespace, Labels: map[string]string{clientAccessLabel: execution.Target.Name, clientAccessOperationLabel: execution.Operation.ID}}
	// Match actual references and Subject, rather than assuming that a role named
	// admin has a fixed superset of another custom or aggregated role.
	var existingMeta *metav1.ObjectMeta
	source := "opshub"
	if global {
		list, err := client.RbacV1().ClusterRoleBindings().List(ctx, metav1.ListOptions{})
		if err != nil {
			return ClientAccessBinding{}, "", accessAPIError("检查已有集群绑定失败", err)
		}
		for _, b := range list.Items {
			if reflect.DeepEqual(b.RoleRef, ref) && b.DeletionTimestamp == nil {
				for _, p := range b.Subjects {
					if clientSubjectMatches(p, "", subject) {
						m := b.ObjectMeta
						existingMeta = &m
						source = clientBindingSource(m.Labels)
						break
					}
				}
				if existingMeta != nil {
					break
				}
			}
		}
		if existingMeta == nil {
			if err := execution.Check(ctx); err != nil {
				return ClientAccessBinding{}, "", err
			}
			b, err := client.RbacV1().ClusterRoleBindings().Create(ctx, &rbacv1.ClusterRoleBinding{ObjectMeta: meta, RoleRef: ref, Subjects: []rbacv1.Subject{principal}}, metav1.CreateOptions{})
			if err != nil {
				return ClientAccessBinding{}, "", accessAPIError("创建新的集群绑定失败", err)
			}
			if !reflect.DeepEqual(b.RoleRef, ref) || !reflect.DeepEqual(b.Subjects, []rbacv1.Subject{principal}) {
				return ClientAccessBinding{}, "", accessFail("集群返回的绑定与申请不一致")
			}
			existingMeta = &b.ObjectMeta
		}
	} else {
		list, err := client.RbacV1().RoleBindings(role.Namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return ClientAccessBinding{}, "", accessAPIError("检查已有命名空间绑定失败", err)
		}
		for _, b := range list.Items {
			if reflect.DeepEqual(b.RoleRef, ref) && b.DeletionTimestamp == nil {
				for _, p := range b.Subjects {
					if clientSubjectMatches(p, role.Namespace, subject) {
						m := b.ObjectMeta
						existingMeta = &m
						source = clientBindingSource(m.Labels)
						break
					}
				}
				if existingMeta != nil {
					break
				}
			}
		}
		if existingMeta == nil {
			if err := execution.Check(ctx); err != nil {
				return ClientAccessBinding{}, "", err
			}
			b, err := client.RbacV1().RoleBindings(role.Namespace).Create(ctx, &rbacv1.RoleBinding{ObjectMeta: meta, RoleRef: ref, Subjects: []rbacv1.Subject{principal}}, metav1.CreateOptions{})
			if err != nil {
				return ClientAccessBinding{}, "", accessAPIError("创建新的命名空间绑定失败", err)
			}
			if !reflect.DeepEqual(b.RoleRef, ref) || !reflect.DeepEqual(b.Subjects, []rbacv1.Subject{principal}) {
				return ClientAccessBinding{}, "", accessFail("集群返回的绑定与申请不一致")
			}
			existingMeta = &b.ObjectMeta
		}
	}
	kind, action := "RoleBinding", "binding-added"
	if global {
		kind = "ClusterRoleBinding"
	}
	if existingMeta.Name != name {
		action = "already-present"
	}
	return ClientAccessBinding{Kind: kind, Name: existingMeta.Name, Namespace: existingMeta.Namespace, UID: string(existingMeta.UID), RoleKind: role.RoleKind, RoleName: role.RoleName, Source: source}, action, nil
}

func removeClientBindingSubject(ctx context.Context, client kubernetes.Interface, execution *ResourceOperationExecution, request ClientAccessBindingRequest, subject ClientAccessSubject) (ClientAccessBinding, error) {
	rb, crb, err := readClientBinding(ctx, client, request, subject)
	if err != nil {
		return ClientAccessBinding{}, err
	}
	var meta metav1.ObjectMeta
	var ref rbacv1.RoleRef
	var principals []rbacv1.Subject
	if rb != nil {
		meta, ref, principals = rb.ObjectMeta, rb.RoleRef, rb.Subjects
	} else {
		meta, ref, principals = crb.ObjectMeta, crb.RoleRef, crb.Subjects
	}
	remaining := []rbacv1.Subject{}
	for _, principal := range principals {
		if !clientSubjectMatches(principal, request.Namespace, subject) {
			remaining = append(remaining, principal)
		}
	}
	if err := execution.Check(ctx); err != nil {
		return ClientAccessBinding{}, err
	}
	if len(remaining) == 0 {
		uid := types.UID(request.UID)
		version := request.ResourceVersion
		options := metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &version}}
		if rb != nil {
			err = client.RbacV1().RoleBindings(request.Namespace).Delete(ctx, request.Name, options)
		} else {
			err = client.RbacV1().ClusterRoleBindings().Delete(ctx, request.Name, options)
		}
		if err != nil {
			return ClientAccessBinding{}, accessAPIError("撤销所选绑定失败", err)
		}
		if rb != nil {
			_, err = client.RbacV1().RoleBindings(request.Namespace).Get(ctx, request.Name, metav1.GetOptions{})
		} else {
			_, err = client.RbacV1().ClusterRoleBindings().Get(ctx, request.Name, metav1.GetOptions{})
		}
		if !k8serrors.IsNotFound(err) {
			return ClientAccessBinding{}, accessFail("绑定尚未完成删除，需要核查")
		}
	} else {
		if rb != nil {
			rb.Subjects = remaining
			rb, err = client.RbacV1().RoleBindings(request.Namespace).Update(ctx, rb, metav1.UpdateOptions{})
			if err == nil && (!reflect.DeepEqual(rb.Subjects, remaining) || !reflect.DeepEqual(rb.RoleRef, ref) || rb.UID != meta.UID) {
				return ClientAccessBinding{}, accessFail("共享绑定的实际结果需要核查")
			}
		} else {
			crb.Subjects = remaining
			crb, err = client.RbacV1().ClusterRoleBindings().Update(ctx, crb, metav1.UpdateOptions{})
			if err == nil && (!reflect.DeepEqual(crb.Subjects, remaining) || !reflect.DeepEqual(crb.RoleRef, ref) || crb.UID != meta.UID) {
				return ClientAccessBinding{}, accessFail("共享绑定的实际结果需要核查")
			}
		}
		if err != nil {
			return ClientAccessBinding{}, accessAPIError("移除共享绑定中的所选身份失败", err)
		}
	}
	return ClientAccessBinding{Kind: request.Kind, Name: request.Name, Namespace: request.Namespace, UID: request.UID, RoleKind: ref.Kind, RoleName: ref.Name, Source: clientBindingSource(meta.Labels)}, nil
}

func (s *ClientAccessService) recordClientGrant(ctx context.Context, execution *ResourceOperationExecution, binding ClientAccessBinding, state, action string) error {
	if err := execution.Check(ctx); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockRunningOperation(tx, execution.Operation.ID, execution.Operation.WorkerToken); err != nil {
			return err
		}
		row := model.ClientAccessGrant{ID: uuid.NewSHA1(uuid.NameSpaceOID, []byte(execution.Target.Name+":"+binding.UID)).String(), IdentityID: execution.Target.Name, ClusterID: execution.Target.ClusterID, BindingKind: binding.Kind, BindingName: binding.Name, Namespace: binding.Namespace, BindingUID: binding.UID, RoleKind: binding.RoleKind, RoleName: binding.RoleName, State: state, Source: binding.Source, OperationID: execution.Operation.ID, UpdatedAt: time.Now().UTC()}
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.AssignmentColumns([]string{"state", "operation_id", "role_kind", "role_name", "updated_at"})}).Create(&row).Error; err != nil {
			return err
		}
		return tx.Create(&model.ClientAccessAudit{IdentityID: execution.Target.Name, ClusterID: execution.Target.ClusterID, ActorID: execution.Operation.ActorID, Action: action, Namespace: binding.Namespace, BindingName: binding.Name, OperationID: execution.Operation.ID}).Error
	})
}
