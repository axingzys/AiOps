package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var ErrCICredentialDenied = errors.New("发布凭证无效、已过期或已吊销")

type CIReleaseService struct {
	db       *gorm.DB
	clusters *ClusterService
}

func NewCIReleaseService(db *gorm.DB, clusters *ClusterService) *CIReleaseService {
	return &CIReleaseService{db, clusters}
}
func MigrateCIReleaseCredentials(db *gorm.DB) error {
	return db.AutoMigrate(&model.CIReleaseCredential{})
}

type CICredentialRequest struct {
	Name       string            `json:"name"`
	Target     model.ResourceRef `json:"target"`
	Container  string            `json:"container"`
	TTLSeconds int               `json:"ttlSeconds"`
}

func (s *CIReleaseService) Authorize(ctx context.Context, actor uint, target model.ResourceRef) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client, err := s.clusters.GetClientsetForUser(ctx, target.ClusterID, actor)
	if err != nil {
		return ErrClusterAccessDenied
	}
	for _, verb := range []string{"get", "update"} {
		r, err := client.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authorizationv1.ResourceAttributes{Namespace: target.Namespace, Group: "apps", Version: "v1", Resource: "deployments", Name: target.Name, Verb: verb}}}, metav1.CreateOptions{})
		if err != nil || !r.Status.Allowed || r.Status.Denied || r.Status.EvaluationError != "" {
			return ErrClusterAccessDenied
		}
	}
	return nil
}

func ciTargetValid(t model.ResourceRef) bool {
	return t.ClusterID != 0 && t.APIGroup == "apps" && t.Version == "v1" && t.Resource == "deployments" && t.Kind == "Deployment" && t.Namespace != "" && t.Name != "" && t.UID != "" && t.ResourceVersion != ""
}

func validateCICredential(req *CICredentialRequest) error {
	if req.TTLSeconds == 0 {
		req.TTLSeconds = 3600
	}
	if !ciTargetValid(req.Target) || strings.TrimSpace(req.Name) == "" || len(req.Name) > 100 || req.Container == "" || len(req.Container) > 63 || req.TTLSeconds < 60 || req.TTLSeconds > 86400 {
		return ErrResourceOperationInvalid
	}
	return nil
}

func ciTokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *CIReleaseService) Create(ctx context.Context, actor uint, req CICredentialRequest) (*model.CIReleaseCredential, string, error) {
	if err := validateCICredential(&req); err != nil {
		return nil, "", err
	}
	if err := s.Authorize(ctx, actor, req.Target); err != nil {
		return nil, "", err
	}
	client, err := s.clusters.GetClientsetForUser(ctx, req.Target.ClusterID, actor)
	if err != nil {
		return nil, "", ErrClusterAccessDenied
	}
	dep, err := client.AppsV1().Deployments(req.Target.Namespace).Get(ctx, req.Target.Name, metav1.GetOptions{})
	if err != nil || string(dep.UID) != req.Target.UID || dep.ResourceVersion != req.Target.ResourceVersion || dep.DeletionTimestamp != nil {
		return nil, "", ErrResourceOperationConflict
	}
	found := false
	for _, c := range dep.Spec.Template.Spec.Containers {
		if c.Name == req.Container {
			found = true
		}
	}
	if !found {
		return nil, "", ErrResourceOperationInvalid
	}
	var entropy [32]byte
	if _, err = rand.Read(entropy[:]); err != nil {
		return nil, "", err
	}
	token := "oci_" + hex.EncodeToString(entropy[:])
	credential := &model.CIReleaseCredential{ID: uuid.NewString(), ActorID: actor, Name: req.Name, TokenHash: ciTokenHash(token), Target: req.Target, Container: req.Container, ExpiresAt: time.Now().UTC().Add(time.Duration(req.TTLSeconds) * time.Second)}
	if err = s.db.WithContext(ctx).Create(credential).Error; err != nil {
		return nil, "", err
	}
	return credential, token, nil
}

func (s *CIReleaseService) Authenticate(ctx context.Context, token string) (*model.CIReleaseCredential, error) {
	if len(token) != 68 || !strings.HasPrefix(token, "oci_") {
		return nil, ErrCICredentialDenied
	}
	if _, err := hex.DecodeString(token[4:]); err != nil {
		return nil, ErrCICredentialDenied
	}
	var credential model.CIReleaseCredential
	if err := s.db.WithContext(ctx).Where("token_hash = ? AND revoked_at IS NULL AND expires_at > UTC_TIMESTAMP(3)", ciTokenHash(token)).First(&credential).Error; err != nil {
		return nil, ErrCICredentialDenied
	}
	if err := s.Authorize(ctx, credential.ActorID, credential.Target); err != nil {
		return nil, ErrCICredentialDenied
	}
	return &credential, nil
}

// Check is repeated by the worker immediately before every Kubernetes request.
func (s *CIReleaseService) Check(ctx context.Context, id string, actor uint, target model.ResourceRef, container string) error {
	var c model.CIReleaseCredential
	if err := s.db.WithContext(ctx).Where("id = ? AND actor_id = ? AND revoked_at IS NULL AND expires_at > UTC_TIMESTAMP(3)", id, actor).First(&c).Error; err != nil {
		return ErrCICredentialDenied
	}
	if c.Target.Key() != target.Key() || c.Container != container {
		return ErrCICredentialDenied
	}
	return nil
}

func (s *CIReleaseService) List(ctx context.Context, actor uint) ([]model.CIReleaseCredential, error) {
	if _, err := resolveActivePlatformAdmin(ctx, s.db, actor); err != nil {
		return nil, err
	}
	var rows []model.CIReleaseCredential
	if err := s.db.WithContext(ctx).Where("actor_id = ?", actor).Order("created_at DESC").Limit(100).Find(&rows).Error; err != nil {
		return nil, err
	}
	visible := make([]model.CIReleaseCredential, 0, len(rows))
	for _, c := range rows {
		if s.Authorize(ctx, actor, c.Target) == nil {
			visible = append(visible, c)
		}
	}
	return visible, nil
}

func (s *CIReleaseService) Revoke(ctx context.Context, actor uint, id string) error {
	// Owners can always revoke their own credential even after losing target RBAC.
	if _, err := resolveActivePlatformAdmin(ctx, s.db, actor); err != nil {
		return err
	}
	r := s.db.WithContext(ctx).Model(&model.CIReleaseCredential{}).Where("id = ? AND actor_id = ?", id, actor).Update("revoked_at", gorm.Expr("UTC_TIMESTAMP(3)"))
	if r.Error != nil {
		return r.Error
	}
	if r.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (s *CIReleaseService) CurrentTarget(ctx context.Context, c *model.CIReleaseCredential) (model.ResourceRef, string, error) {
	if err := s.Check(ctx, c.ID, c.ActorID, c.Target, c.Container); err != nil {
		return model.ResourceRef{}, "", err
	}
	client, err := s.clusters.GetClientsetForUser(ctx, c.Target.ClusterID, c.ActorID)
	if err != nil {
		return model.ResourceRef{}, "", ErrClusterAccessDenied
	}
	d, err := client.AppsV1().Deployments(c.Target.Namespace).Get(ctx, c.Target.Name, metav1.GetOptions{})
	if err != nil || string(d.UID) != c.Target.UID || d.DeletionTimestamp != nil {
		return model.ResourceRef{}, "", ErrResourceOperationConflict
	}
	for _, container := range d.Spec.Template.Spec.Containers {
		if container.Name == c.Container {
			target := c.Target
			target.ResourceVersion = d.ResourceVersion
			return target, container.Image, nil
		}
	}
	return model.ResourceRef{}, "", ErrResourceOperationInvalid
}
