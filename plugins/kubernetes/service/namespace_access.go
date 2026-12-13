package service

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

var (
	ErrNamespaceAccessInvalid       = errors.New("请填写有效的用户名、已有命名空间、预设权限及 30/90/365 天有效期")
	ErrNamespaceAccessConflict      = errors.New("该用户名在此命名空间已有授权记录，请管理原记录；撤销后的身份不自动重新启用")
	ErrNamespaceAccessIdentity      = errors.New("该身份已有非本功能管理的授权，或认证用户组拥有额外权限，请先核查现有 RBAC")
	ErrNamespaceAccessNotReady      = errors.New("授权尚未生效、已过期或集群权限发生变化，不能下载配置")
	ErrNamespaceAccessDeleteBlocked = errors.New("仅可删除任务已结束且权限已清理的失败或已撤销记录")
)

const namespaceAccessKind = "namespace-access"

var accessUsernamePattern = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,62}$`)
var accessRoles = []string{"view", "edit", "admin"}

type NamespaceAccessRequest struct {
	Username       string `json:"username"`
	Namespace      string `json:"namespace"`
	RoleName       string `json:"roleName"`
	ValidityDays   int    `json:"validityDays"`
	Remark         string `json:"remark"`
	IdempotencyKey string `json:"idempotencyKey"`
}

type NamespaceAccessAction struct {
	RoleName       string `json:"roleName"`
	IdempotencyKey string `json:"idempotencyKey"`
}

type accessOperationPayload struct {
	GrantID  string `json:"grantId"`
	Action   string `json:"action"`
	RoleName string `json:"roleName"`
}

type NamespaceAccessService struct {
	db         *gorm.DB
	clusters   *ClusterService
	operations *ResourceOperationService
}

func NewNamespaceAccessService(db *gorm.DB, clusters *ClusterService, operations *ResourceOperationService) *NamespaceAccessService {
	return &NamespaceAccessService{db: db, clusters: clusters, operations: operations}
}

func MigrateNamespaceAccess(db *gorm.DB) error {
	return db.AutoMigrate(&model.NamespaceAccessGrant{}, &model.NamespaceAccessAudit{})
}

func RegisterNamespaceAccessExecutor(operations *ResourceOperationService, access *NamespaceAccessService) error {
	return operations.Register(namespaceAccessKind, ClusterGovernanceManage, access)
}

func validAccessRole(role string) bool { return role == "view" || role == "edit" || role == "admin" }

func validateNamespaceAccess(req NamespaceAccessRequest) error {
	if !accessUsernamePattern.MatchString(req.Username) || req.Username == "admin" || req.Username == "root" || req.Username == "kubernetes-admin" ||
		len(validation.IsDNS1123Label(req.Namespace)) != 0 || !validAccessRole(req.RoleName) ||
		(req.ValidityDays != 30 && req.ValidityDays != 90 && req.ValidityDays != 365) ||
		len([]rune(req.Remark)) > 500 || strings.TrimSpace(req.IdempotencyKey) == "" || len(req.IdempotencyKey) > 128 {
		return ErrNamespaceAccessInvalid
	}
	return nil
}

func (s *NamespaceAccessService) authorize(ctx context.Context, actor, cluster uint) error {
	admin, err := resolveActivePlatformAdmin(ctx, s.db, actor)
	if err != nil {
		return err
	}
	if !admin {
		return ErrClusterAccessDenied
	}
	return NewClusterAccessService(s.db).Check(ctx, uint64(cluster), actor, ClusterGovernanceManage)
}

func (s *NamespaceAccessService) Authorize(ctx context.Context, req ResourceOperationRequest) error {
	return s.authorize(ctx, req.ActorID, req.Target.ClusterID)
}

func (s *NamespaceAccessService) Validate(_ context.Context, req ResourceOperationRequest) error {
	var p accessOperationPayload
	if json.Unmarshal(req.Payload, &p) != nil || p.GrantID != req.Target.Name ||
		(p.Action != "create" && p.Action != "update" && p.Action != "revoke" && p.Action != "retry") || !validAccessRole(p.RoleName) {
		return ErrNamespaceAccessInvalid
	}
	return nil
}

func (s *NamespaceAccessService) adminClient(ctx context.Context, actor, cluster uint) (kubernetes.Interface, *rest.Config, error) {
	cfg, err := s.clusters.GetRESTConfigForUser(ctx, cluster, actor)
	if err != nil {
		return nil, nil, err
	}
	cfg = rest.CopyConfig(cfg)
	cfg.Timeout = 10 * time.Second
	client, err := kubernetes.NewForConfig(cfg)
	return client, cfg, err
}

type NamespaceAccessRole struct {
	Name      string              `json:"name"`
	Available bool                `json:"available"`
	Rules     []rbacv1.PolicyRule `json:"rules"`
}

type NamespaceAccessOptions struct {
	Roles   []NamespaceAccessRole `json:"roles"`
	Notices []string              `json:"notices,omitempty"`
}

func (s *NamespaceAccessService) Options(ctx context.Context, actor, cluster uint) (*NamespaceAccessOptions, error) {
	if err := s.authorize(ctx, actor, cluster); err != nil {
		return nil, err
	}
	_, key, err := namespaceAccessKey("")
	clear(key)
	if err != nil {
		return nil, err
	}
	client, _, err := s.adminClient(ctx, actor, cluster)
	if err != nil {
		return nil, err
	}
	roles := make([]NamespaceAccessRole, 0, 3)
	for _, name := range accessRoles {
		role, err := client.RbacV1().ClusterRoles().Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, accessAPIError("读取预设权限失败", err)
		}
		roles = append(roles, NamespaceAccessRole{Name: name, Available: true, Rules: role.Rules})
	}
	notices, err := namespaceAccessNotices(ctx, client)
	if err != nil {
		return nil, err
	}
	return &NamespaceAccessOptions{Roles: roles, Notices: notices}, nil
}

func (s *NamespaceAccessService) Create(ctx context.Context, actor, cluster uint, req NamespaceAccessRequest) (*model.NamespaceAccessGrant, error) {
	if err := s.authorize(ctx, actor, cluster); err != nil {
		return nil, err
	}
	if err := validateNamespaceAccess(req); err != nil {
		return nil, err
	}
	digest := operationDigest(struct {
		Cluster uint
		Request NamespaceAccessRequest
	}{cluster, req})
	var existing model.NamespaceAccessGrant
	find := func() error {
		return s.db.WithContext(ctx).Where("created_by = ? AND request_key = ?", actor, req.IdempotencyKey).First(&existing).Error
	}
	if err := find(); err == nil {
		if existing.RequestHash != digest {
			return nil, ErrResourceOperationConflict
		}
		return s.Get(ctx, actor, cluster, existing.ID)
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	g := &model.NamespaceAccessGrant{ID: uuid.NewString(), ClusterID: cluster, Username: req.Username, Namespace: req.Namespace, RoleName: req.RoleName,
		ValidityDays: req.ValidityDays, Remark: req.Remark, State: "pending", CreatedBy: actor, RequestKey: req.IdempotencyKey, RequestHash: digest}
	var creator struct{ Username string }
	if err := s.db.WithContext(ctx).Table("sys_user").Select("username").Where("id = ?", actor).Take(&creator).Error; err != nil {
		return nil, err
	}
	g.CreatorName = creator.Username
	material, err := newAccessMaterial(g.Username)
	if err != nil {
		return nil, err
	}
	defer clear(material.PrivateKey)
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var previous model.NamespaceAccessGrant
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("cluster_id = ? AND username = ? AND namespace = ?", cluster, req.Username, req.Namespace).First(&previous).Error
		reuse := err == nil && canReuseDeletedAccess(&previous)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err == nil && !reuse {
			return ErrNamespaceAccessConflict
		}
		// Reuse only a deleted identity that never received a signed certificate.
		// Keep its ID/audit history, but generate a fresh key and durable task.
		// Identities with historical certificates remain reserved after deletion.
		if reuse {
			g.ID, g.CreatedAt = previous.ID, time.Now().UTC()
		}
		g.CredentialCipher, err = sealAccessMaterial(g, material)
		if err != nil {
			return err
		}
		op, err := accessOperation(actor, g, "create", req.RoleName, req.IdempotencyKey)
		if err != nil {
			return err
		}
		g.OperationID = op.ID
		if reuse {
			err = tx.Model(&previous).Select("*").Updates(g).Error
		} else {
			err = tx.Create(g).Error
		}
		if err != nil {
			return err
		}
		if err := insertResourceOperation(tx, op); err != nil {
			return err
		}
		return accessAudit(tx, g, actor, "create", req.RoleName, op.ID)
	})
	if err != nil {
		if find() == nil {
			if existing.RequestHash != digest {
				return nil, ErrResourceOperationConflict
			}
			return s.Get(ctx, actor, cluster, existing.ID)
		}
		return nil, err
	}
	return g, nil
}

func accessOperation(actor uint, g *model.NamespaceAccessGrant, action, role, key string) (*model.ResourceOperation, error) {
	payload, _ := json.Marshal(accessOperationPayload{GrantID: g.ID, Action: action, RoleName: role})
	req, digest, err := normalizeOperationRequest(ResourceOperationRequest{ActorID: actor, Kind: namespaceAccessKind,
		Target:  model.ResourceRef{ClusterID: g.ClusterID, APIGroup: "opshub.io", Version: "v1", Resource: "namespace-access", Kind: "NamespaceAccess", Namespace: g.Namespace, Name: g.ID},
		Payload: payload, IdempotencyKey: key})
	if err != nil {
		return nil, err
	}
	return newResourceOperation(req, digest), nil
}

func accessAudit(db *gorm.DB, g *model.NamespaceAccessGrant, actor uint, action, role, op string) error {
	return db.Create(&model.NamespaceAccessAudit{GrantID: g.ID, ClusterID: g.ClusterID, ActorID: actor, Action: action, RoleName: role, OperationID: op}).Error
}

func (s *NamespaceAccessService) Get(ctx context.Context, actor, cluster uint, id string) (*model.NamespaceAccessGrant, error) {
	if err := s.authorize(ctx, actor, cluster); err != nil {
		return nil, err
	}
	var g model.NamespaceAccessGrant
	if err := s.db.WithContext(ctx).Where("id = ? AND cluster_id = ?", id, cluster).First(&g).Error; err != nil {
		return nil, err
	}
	if g.State == "deleted" {
		return nil, gorm.ErrRecordNotFound
	}
	var op model.ResourceOperation
	if err := s.db.WithContext(ctx).Where("id = ?", g.OperationID).First(&op).Error; err != nil {
		return nil, err
	}
	decorateAccessGrant(&g, &op)
	return &g, nil
}

func decorateAccessGrant(g *model.NamespaceAccessGrant, op *model.ResourceOperation) {
	g.CanDownload, g.CanRetry, g.CanManage, g.CanDelete = false, false, false, false
	if g.State == "deleted" {
		return
	}
	switch op.Status {
	case model.ResourceOperationPending, model.ResourceOperationRunning:
		// Publishing the result and finishing the durable task are separate
		// transactions. Keep polling until both have committed successfully.
		if g.State == "active" || g.State == "failed" {
			g.State = "authorizing"
		} else if g.State == "revoked" {
			g.State = "revoking"
		}
	case model.ResourceOperationNeedsAttention:
		g.State, g.ErrorMessage = "needs_attention", op.ErrorMessage
		g.CanManage = op.ResolvedAt != nil
	case model.ResourceOperationFailed, model.ResourceOperationCancelled:
		g.CanDelete = true
		g.State, g.ErrorMessage = "failed", op.ErrorMessage
		var payload accessOperationPayload
		canProvision := json.Unmarshal(op.Payload, &payload) == nil &&
			(payload.Action == "create" || payload.Action == "update" || payload.Action == "retry")
		// Retrying a cancelled/failed revocation must never recreate a binding.
		// Those records retain the explicit revoke action instead.
		g.CanRetry, g.CanManage = g.RevokedAt == nil && canProvision, true
	case model.ResourceOperationSucceeded:
		g.CanDelete = g.State == "revoked"
		g.CanManage = g.State != "revoked"
		if g.State == "active" && g.RevokedAt == nil {
			if g.ExpiresAt == nil || !g.ExpiresAt.After(time.Now()) {
				g.State = "expired"
			} else {
				g.CanDownload = true
			}
		}
	}
}

func (s *NamespaceAccessService) List(ctx context.Context, actor, cluster uint, namespace, search string, page, size int) ([]model.NamespaceAccessGrant, int64, error) {
	if err := s.authorize(ctx, actor, cluster); err != nil {
		return nil, 0, err
	}
	if page < 1 || size < 1 || size > 100 || len(search) > 100 {
		return nil, 0, ErrNamespaceAccessInvalid
	}
	query := s.db.WithContext(ctx).Model(&model.NamespaceAccessGrant{}).Where("cluster_id = ? AND state <> ?", cluster, "deleted")
	if namespace != "" {
		query = query.Where("namespace = ?", namespace)
	}
	if search != "" {
		query = query.Where("username LIKE ?", "%"+search+"%")
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := []model.NamespaceAccessGrant{}
	if err := query.Order("created_at DESC, id DESC").Offset((page - 1) * size).Limit(size).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	ids := make([]string, 0, len(rows))
	for _, g := range rows {
		ids = append(ids, g.OperationID)
	}
	if len(ids) > 0 {
		var ops []model.ResourceOperation
		if err := s.db.WithContext(ctx).Where("id IN ?", ids).Find(&ops).Error; err != nil {
			return nil, 0, err
		}
		byID := make(map[string]*model.ResourceOperation, len(ops))
		for i := range ops {
			byID[ops[i].ID] = &ops[i]
		}
		for i := range rows {
			if op := byID[rows[i].OperationID]; op != nil {
				decorateAccessGrant(&rows[i], op)
			} else {
				rows[i].State = "needs_attention"
			}
		}
	}
	return rows, total, nil
}

func (s *NamespaceAccessService) Action(ctx context.Context, actor, cluster uint, id, action string, req NamespaceAccessAction) (*model.NamespaceAccessGrant, error) {
	if err := s.authorize(ctx, actor, cluster); err != nil {
		return nil, err
	}
	if action != "update" && action != "revoke" && action != "retry" {
		return nil, ErrNamespaceAccessInvalid
	}
	var grant model.NamespaceAccessGrant
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND cluster_id = ?", id, cluster).First(&grant).Error; err != nil {
			return err
		}
		role := req.RoleName
		if action != "update" {
			role = grant.RoleName
		}
		if !validAccessRole(role) {
			return ErrNamespaceAccessInvalid
		}
		op, err := accessOperation(actor, &grant, action, role, req.IdempotencyKey)
		if err != nil {
			return err
		}
		var existing model.ResourceOperation
		err = tx.Where("actor_id = ? AND idempotency_key = ?", actor, req.IdempotencyKey).First(&existing).Error
		if err == nil {
			if existing.RequestHash != op.RequestHash {
				return ErrResourceOperationConflict
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var previous model.ResourceOperation
		if err := tx.Where("id = ?", grant.OperationID).First(&previous).Error; err != nil {
			return err
		}
		view := grant
		decorateAccessGrant(&view, &previous)
		if !view.CanManage || (grant.RevokedAt != nil && action != "revoke") || (action == "update" && !view.CanDownload) || (action == "retry" && !view.CanRetry) {
			return ErrResourceOperationTargetBusy
		}
		if err := insertResourceOperation(tx, op); err != nil {
			return err
		}
		state := map[string]string{"update": "updating", "revoke": "revoking", "retry": "pending"}[action]
		if err := tx.Model(&grant).Updates(map[string]any{"state": state, "operation_id": op.ID, "role_name": role}).Error; err != nil {
			return err
		}
		return accessAudit(tx, &grant, actor, action, role, op.ID)
	})
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, actor, cluster, id)
}

func (s *NamespaceAccessService) Download(ctx context.Context, actor, cluster uint, id string) ([]byte, string, error) {
	g, err := s.Get(ctx, actor, cluster, id)
	if err != nil {
		return nil, "", err
	}
	if !g.CanDownload {
		return nil, "", ErrNamespaceAccessNotReady
	}
	client, cfg, err := s.adminClient(ctx, actor, cluster)
	if err != nil {
		return nil, "", err
	}
	if err := s.checkIdentity(ctx, client, g); err != nil {
		return nil, "", err
	}
	if err := checkAccessBinding(ctx, client, g, g.RoleName); err != nil {
		return nil, "", err
	}
	material, err := openAccessMaterial(g)
	if err != nil {
		return nil, "", err
	}
	defer clear(material.PrivateKey)
	content, err := accessKubeconfig(g, cfg, material)
	if err != nil {
		return nil, "", err
	}
	if err := verifyAccessKubeconfig(ctx, content, g, g.RoleName); err != nil {
		return nil, "", err
	}
	// Recheck the row after the network calls. A concurrent revoke/update closes
	// the download gate even while its worker is still waiting on Kubernetes.
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current model.NamespaceAccessGrant
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", g.ID).First(&current).Error; err != nil {
			return err
		}
		if current.OperationID != g.OperationID || current.State != "active" || current.RevokedAt != nil {
			return ErrNamespaceAccessNotReady
		}
		return accessAudit(tx, g, actor, "download", g.RoleName, g.OperationID)
	})
	if err != nil {
		return nil, "", err
	}
	return content, g.Username + "-kubeconfig.yaml", nil
}

func (s *NamespaceAccessService) Audits(ctx context.Context, actor, cluster uint, id string) ([]model.NamespaceAccessAudit, error) {
	if err := s.authorize(ctx, actor, cluster); err != nil {
		return nil, err
	}
	// Deleted rows retain their audit history without exposing credentials or
	// reopening any management/download action.
	var grant model.NamespaceAccessGrant
	if err := s.db.WithContext(ctx).Select("id").Where("id = ? AND cluster_id = ?", id, cluster).First(&grant).Error; err != nil {
		return nil, err
	}
	rows := []model.NamespaceAccessAudit{}
	err := s.db.WithContext(ctx).Where("grant_id = ? AND cluster_id = ?", id, cluster).Order("id DESC").Limit(100).Find(&rows).Error
	return rows, err
}
