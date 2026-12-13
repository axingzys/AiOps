package service

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrApplicationInvalid     = errors.New("应用参数无效")
	ErrApplicationNotFound    = errors.New("应用或记录不存在")
	ErrApplicationForbidden   = errors.New("当前主体不可访问应用")
	ErrApplicationUnavailable = errors.New("应用数据暂不可用")
	ErrApplicationLimit       = errors.New("应用或记录数量已达到上限")
)

type ApplicationBindingError struct{ Status string }

func (e *ApplicationBindingError) Error() string {
	return "目标当前不可绑定，请重新预览身份与权限"
}

const applicationMaxBindings = 20

type ApplicationRequest struct {
	Name           string `json:"name"`
	Description    string `json:"description"`
	Owner          string `json:"owner"`
	Environment    string `json:"environment"`
	BusinessSystem string `json:"businessSystem"`
	Visibility     string `json:"visibility"`
}
type ApplicationBindingRequest struct {
	Kind        string                  `json:"kind"`
	ResourceRef *model.ResourceRef      `json:"resourceRef,omitempty"`
	ExternalRef *model.ExternalAssetRef `json:"externalRef,omitempty"`
}
type ApplicationNoteRequest struct {
	Category string `json:"category"`
	Text     string `json:"text"`
}
type ApplicationService struct {
	db             *gorm.DB
	kubernetes     ApplicationKubernetesResolver
	external       ExternalAssetResolver
	operations     *ResourceOperationService
	authorizeActor func(context.Context, uint) error
}

func MigrateApplications(db *gorm.DB) error {
	return db.AutoMigrate(&model.Application{}, &model.ApplicationBinding{}, &model.ApplicationNote{})
}

func NewApplicationService(db *gorm.DB, clusters *ClusterService, operations *ResourceOperationService, external ExternalAssetResolver) *ApplicationService {
	s := &ApplicationService{db: db, operations: operations, external: external}
	if clusters != nil {
		s.kubernetes = NewApplicationKubernetesResolver(clusters)
	}
	s.authorizeActor = func(ctx context.Context, actor uint) error {
		if actor == 0 || db == nil {
			return ErrApplicationForbidden
		}
		var count int64
		if err := db.WithContext(ctx).Table("sys_user").Where("id = ? AND status = 1 AND deleted_at IS NULL", actor).Count(&count).Error; err != nil {
			return ErrApplicationUnavailable
		}
		if count != 1 {
			return ErrApplicationForbidden
		}
		return nil
	}
	return s
}

func applicationIDValid(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed.String() == id
}
func applicationTextValid(value string, max int) bool {
	return utf8.ValidString(value) && utf8.RuneCountInString(value) <= max && !strings.ContainsRune(value, '\x00')
}
func normalizeApplicationVisibility(value string) (string, error) {
	switch strings.TrimSpace(value) {
	case "", "private":
		return "private", nil
	case "shared":
		return "shared", nil
	default:
		return "", ErrApplicationInvalid
	}
}

func normalizeApplicationRequest(input ApplicationRequest) (ApplicationRequest, error) {
	input.Name, input.Description = strings.TrimSpace(input.Name), strings.TrimSpace(input.Description)
	input.Owner, input.Environment, input.BusinessSystem = strings.TrimSpace(input.Owner), strings.TrimSpace(input.Environment), strings.TrimSpace(input.BusinessSystem)
	visibility, err := normalizeApplicationVisibility(input.Visibility)
	if err != nil {
		return input, err
	}
	input.Visibility = visibility
	if input.Name == "" || !applicationTextValid(input.Name, 120) || !applicationTextValid(input.Description, 1000) || !applicationTextValid(input.Owner, 120) || !applicationTextValid(input.Environment, 120) || !applicationTextValid(input.BusinessSystem, 120) {
		return input, ErrApplicationInvalid
	}
	return input, nil
}

func (s *ApplicationService) isAdminActor(ctx context.Context, actor uint) bool {
	if actor == 0 || s.db == nil {
		return false
	}
	var count int64
	if err := s.db.WithContext(ctx).Table("sys_role AS roles").
		Joins("JOIN sys_user_role AS membership ON membership.role_id = roles.id").
		Where("membership.user_id = ? AND roles.code = 'admin' AND roles.status = 1 AND roles.deleted_at IS NULL", actor).
		Count(&count).Error; err != nil {
		return false
	}
	return count > 0
}

func (s *ApplicationService) decorateApplications(ctx context.Context, actor uint, admin bool, items []model.Application) {
	if len(items) == 0 {
		return
	}
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
		if items[i].Visibility != "shared" {
			items[i].Visibility = "private"
		}
		items[i].CreatedByMe = items[i].ActorID == actor
		items[i].CanManage = items[i].ActorID == actor || admin
	}
	if s.db == nil {
		return
	}
	type countRow struct {
		ApplicationID string
		Total         int
	}
	var counts []countRow
	if err := s.db.WithContext(ctx).Model(&model.ApplicationBinding{}).
		Select("application_id, COUNT(*) AS total").
		Where("application_id IN ?", ids).
		Group("application_id").
		Scan(&counts).Error; err == nil {
		byID := make(map[string]int, len(counts))
		for _, c := range counts {
			byID[c.ApplicationID] = c.Total
		}
		for i := range items {
			items[i].BindingCount = byID[items[i].ID]
		}
	}
}

func (s *ApplicationService) List(ctx context.Context, actor uint) ([]model.Application, bool, error) {
	if err := s.authorizeActor(ctx, actor); err != nil {
		return nil, false, err
	}
	items := []model.Application{}
	if err := s.db.WithContext(ctx).Where("actor_id = ? OR visibility = ?", actor, "shared").Order("updated_at DESC, created_at DESC, id DESC").Limit(101).Find(&items).Error; err != nil {
		return nil, false, ErrApplicationUnavailable
	}
	truncated := len(items) > 100
	if truncated {
		items = items[:100]
	}
	s.decorateApplications(ctx, actor, s.isAdminActor(ctx, actor), items)
	return items, truncated, nil
}
func (s *ApplicationService) Get(ctx context.Context, actor uint, id string) (*model.Application, error) {
	if err := s.authorizeActor(ctx, actor); err != nil {
		return nil, err
	}
	if !applicationIDValid(id) {
		return nil, ErrApplicationNotFound
	}
	var app model.Application
	err := s.db.WithContext(ctx).Where("id = ? AND (actor_id = ? OR visibility = ?)", id, actor, "shared").First(&app).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrApplicationNotFound
	}
	if err != nil {
		return nil, ErrApplicationUnavailable
	}
	slice := []model.Application{app}
	s.decorateApplications(ctx, actor, s.isAdminActor(ctx, actor), slice)
	return &slice[0], nil
}
func (s *ApplicationService) requireManageable(ctx context.Context, actor uint, id string) (*model.Application, bool, error) {
	app, err := s.Get(ctx, actor, id)
	if err != nil {
		return nil, false, err
	}
	admin := s.isAdminActor(ctx, actor)
	if app.ActorID != actor && !admin {
		return nil, false, ErrApplicationForbidden
	}
	return app, admin, nil
}
func applicationManageableLocked(tx *gorm.DB, actor uint, admin bool, id string) error {
	var app model.Application
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&app).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrApplicationNotFound
	}
	if err != nil {
		return err
	}
	if app.ActorID != actor {
		if app.Visibility != "shared" {
			return ErrApplicationNotFound
		}
		if !admin {
			return ErrApplicationForbidden
		}
	}
	return nil
}
func applicationReadableLocked(tx *gorm.DB, actor uint, id string) (*model.Application, error) {
	var app model.Application
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND (actor_id = ? OR visibility = ?)", id, actor, "shared").First(&app).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrApplicationNotFound
	}
	if err != nil {
		return nil, err
	}
	return &app, nil
}
func applicationDBError(err error) error {
	if err == nil || errors.Is(err, ErrApplicationNotFound) || errors.Is(err, ErrApplicationForbidden) || errors.Is(err, ErrApplicationLimit) {
		return err
	}
	return ErrApplicationUnavailable
}
func (s *ApplicationService) Create(ctx context.Context, actor uint, input ApplicationRequest) (*model.Application, error) {
	if err := s.authorizeActor(ctx, actor); err != nil {
		return nil, err
	}
	input, err := normalizeApplicationRequest(input)
	if err != nil {
		return nil, err
	}
	app := model.Application{ID: uuid.NewString(), ActorID: actor, Visibility: input.Visibility, Name: input.Name, Description: input.Description, Owner: input.Owner, Environment: input.Environment, BusinessSystem: input.BusinessSystem}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user struct{ ID uint }
		if err := tx.Table("sys_user").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND status = 1 AND deleted_at IS NULL", actor).Take(&user).Error; err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&model.Application{}).Where("actor_id = ?", actor).Count(&count).Error; err != nil {
			return err
		}
		if count >= 100 {
			return ErrApplicationLimit
		}
		return tx.Create(&app).Error
	})
	if err != nil {
		return nil, applicationDBError(err)
	}
	app.CanManage = true
	app.CreatedByMe = true
	return &app, nil
}
func (s *ApplicationService) Update(ctx context.Context, actor uint, id string, input ApplicationRequest) (*model.Application, error) {
	_, admin, err := s.requireManageable(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	input, err = normalizeApplicationRequest(input)
	if err != nil {
		return nil, err
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := applicationManageableLocked(tx, actor, admin, id); err != nil {
			return err
		}
		return tx.Model(&model.Application{}).Where("id = ?", id).Updates(map[string]interface{}{"name": input.Name, "description": input.Description, "owner": input.Owner, "environment": input.Environment, "business_system": input.BusinessSystem, "visibility": input.Visibility}).Error
	})
	if err != nil {
		return nil, applicationDBError(err)
	}
	return s.Get(ctx, actor, id)
}
func (s *ApplicationService) Delete(ctx context.Context, actor uint, id string) error {
	_, admin, err := s.requireManageable(ctx, actor, id)
	if err != nil {
		return err
	}
	return applicationDBError(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := applicationManageableLocked(tx, actor, admin, id); err != nil {
			return err
		}
		if err := tx.Where("application_id = ?", id).Delete(&model.ApplicationBinding{}).Error; err != nil {
			return err
		}
		if err := tx.Where("application_id = ?", id).Delete(&model.ApplicationNote{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", id).Delete(&model.Application{}).Error
	}))
}

func validateApplicationBinding(input ApplicationBindingRequest, preview bool) error {
	switch input.Kind {
	case "kubernetes":
		r := input.ResourceRef
		if r == nil || input.ExternalRef != nil || r.ClusterID == 0 || r.Version == "" || r.Resource == "" || r.Kind == "" || r.Name == "" || r.UID == "" {
			return ErrApplicationInvalid
		}
		for _, value := range []string{r.APIGroup, r.Version, r.Resource, r.Kind, r.Namespace, r.Name, r.UID, r.ResourceVersion} {
			if len(value) > 253 || strings.ContainsAny(value, "/\\\x00\r\n") {
				return ErrApplicationInvalid
			}
		}
	case "external":
		r := input.ExternalRef
		if r == nil || input.ResourceRef != nil || r.ID == 0 || (r.Kind != "host" && r.Kind != "database") || len(r.Identity) > 256 || !applicationTextValid(r.Identity, 256) || (!preview && r.Identity == "") {
			return ErrApplicationInvalid
		}
	default:
		return ErrApplicationInvalid
	}
	return nil
}
func applicationBindingStatus(status string) string {
	switch status {
	case "ready", "forbidden", "missing", "stale", "unavailable":
		return status
	default:
		return "unavailable"
	}
}
func (s *ApplicationService) resolveBinding(ctx context.Context, actor uint, binding model.ApplicationBinding) model.ApplicationBindingView {
	view := model.ApplicationBindingView{BindingID: binding.ID, Kind: binding.Kind, Status: "unavailable"}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if binding.Kind == "kubernetes" && binding.ResourceRef != nil && s.kubernetes != nil {
		resolved, err := s.kubernetes.Resolve(ctx, actor, *binding.ResourceRef)
		if err != nil {
			return view
		}
		view.Status = applicationBindingStatus(resolved.Status)
		if view.Status == "ready" && resolved.Ref.Key() != binding.ResourceRef.Key() {
			view.Status = "stale"
		}
		if view.Status == "ready" {
			view.ResourceRef = &resolved.Ref
			view.DisplayName = resolved.DisplayName
			view.VerifiedAt = &resolved.VerifiedAt
		}
	} else if binding.Kind == "external" && binding.ExternalRef != nil && s.external != nil {
		resolved, err := s.external.Resolve(ctx, actor, *binding.ExternalRef)
		if err != nil {
			return view
		}
		view.Status = applicationBindingStatus(resolved.Status)
		if view.Status == "ready" && (resolved.Ref.Kind != binding.ExternalRef.Kind || resolved.Ref.ID != binding.ExternalRef.ID || resolved.Ref.Identity == "" || (binding.ExternalRef.Identity != "" && resolved.Ref.Identity != binding.ExternalRef.Identity)) {
			view.Status = "stale"
		}
		if view.Status == "ready" {
			view.ExternalRef = &resolved.Ref
			view.DisplayName = resolved.DisplayName
			view.VerifiedAt = &resolved.VerifiedAt
		}
	}
	return view
}
func (s *ApplicationService) PreviewBinding(ctx context.Context, actor uint, id string, input ApplicationBindingRequest) (*model.ApplicationBindingView, error) {
	if _, _, err := s.requireManageable(ctx, actor, id); err != nil {
		return nil, err
	}
	if err := validateApplicationBinding(input, true); err != nil {
		return nil, err
	}
	view := s.resolveBinding(ctx, actor, model.ApplicationBinding{Kind: input.Kind, ResourceRef: input.ResourceRef, ExternalRef: input.ExternalRef})
	return &view, nil
}
func (s *ApplicationService) Bind(ctx context.Context, actor uint, id string, input ApplicationBindingRequest) (*model.ApplicationBindingView, error) {
	_, admin, err := s.requireManageable(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if err := validateApplicationBinding(input, false); err != nil {
		return nil, err
	}
	binding := model.ApplicationBinding{ID: uuid.NewString(), ApplicationID: id, ActorID: actor, Kind: input.Kind, ResourceRef: input.ResourceRef, ExternalRef: input.ExternalRef}
	view := s.resolveBinding(ctx, actor, binding)
	if view.Status != "ready" {
		return nil, &ApplicationBindingError{view.Status}
	}
	binding.ResourceRef, binding.ExternalRef = view.ResourceRef, view.ExternalRef
	if binding.ResourceRef != nil {
		binding.TargetHash = operationDigest([]string{binding.Kind, binding.ResourceRef.Key()})
	} else {
		binding.TargetHash = operationDigest([]interface{}{binding.Kind, binding.ExternalRef.Kind, binding.ExternalRef.ID, binding.ExternalRef.Identity})
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := applicationManageableLocked(tx, actor, admin, id); err != nil {
			return err
		}
		var existing model.ApplicationBinding
		err := tx.Where("application_id = ? AND target_hash = ?", id, binding.TargetHash).First(&existing).Error
		if err == nil {
			binding = existing
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var count int64
		if err := tx.Model(&model.ApplicationBinding{}).Where("application_id = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count >= applicationMaxBindings {
			return ErrApplicationLimit
		}
		return tx.Create(&binding).Error
	})
	if err != nil {
		return nil, applicationDBError(err)
	}
	// A persisted reference is never authority to display a stale identity.
	view = s.resolveBinding(ctx, actor, binding)
	return &view, nil
}
func (s *ApplicationService) bindings(ctx context.Context, actor uint, id string) ([]model.ApplicationBinding, error) {
	if _, err := s.Get(ctx, actor, id); err != nil {
		return nil, err
	}
	items := []model.ApplicationBinding{}
	if err := s.db.WithContext(ctx).Where("application_id = ?", id).Order("created_at ASC, id ASC").Limit(applicationMaxBindings).Find(&items).Error; err != nil {
		return nil, ErrApplicationUnavailable
	}
	return items, nil
}
func (s *ApplicationService) Bindings(ctx context.Context, actor uint, id string) ([]model.ApplicationBindingView, error) {
	items, err := s.bindings(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	views := make([]model.ApplicationBindingView, len(items))
	for i, binding := range items {
		views[i] = model.ApplicationBindingView{BindingID: binding.ID, Kind: binding.Kind, Status: "unavailable"}
	}
	applicationParallel(ctx, len(items), func(i int) { views[i] = s.resolveBinding(ctx, actor, items[i]) })
	if err := s.authorizeActor(ctx, actor); err != nil {
		return nil, err
	}
	return views, nil
}
func (s *ApplicationService) Unbind(ctx context.Context, actor uint, id, bindingID string) error {
	_, admin, err := s.requireManageable(ctx, actor, id)
	if err != nil {
		return err
	}
	if !applicationIDValid(bindingID) {
		return ErrApplicationNotFound
	}
	return applicationDBError(s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := applicationManageableLocked(tx, actor, admin, id); err != nil {
			return err
		}
		result := tx.Where("id = ? AND application_id = ?", bindingID, id).Delete(&model.ApplicationBinding{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrApplicationNotFound
		}
		return nil
	}))
}

func (s *ApplicationService) resolveNoteAuthorNames(ctx context.Context, actor uint, items []model.ApplicationNote) {
	if len(items) == 0 || s.db == nil {
		return
	}
	actorSet := make(map[uint]struct{}, len(items))
	actorIDs := make([]uint, 0, len(items))
	for i := range items {
		if _, ok := actorSet[items[i].ActorID]; !ok && items[i].ActorID > 0 {
			actorSet[items[i].ActorID] = struct{}{}
			actorIDs = append(actorIDs, items[i].ActorID)
		}
	}
	names := make(map[uint]string, len(actorIDs))
	if len(actorIDs) > 0 && s.db.Migrator().HasColumn("sys_user", "username") {
		type userRow struct {
			ID       uint
			Username string
			RealName string
		}
		var rows []userRow
		cols := "id, username"
		if s.db.Migrator().HasColumn("sys_user", "real_name") {
			cols = "id, username, real_name"
		}
		if err := s.db.WithContext(ctx).Table("sys_user").Select(cols).Where("id IN ?", actorIDs).Scan(&rows).Error; err == nil {
			for _, row := range rows {
				display := strings.TrimSpace(row.RealName)
				if display == "" {
					display = strings.TrimSpace(row.Username)
				}
				if display != "" {
					names[row.ID] = display
				}
			}
		}
	}
	for i := range items {
		if name := names[items[i].ActorID]; name != "" {
			items[i].AuthorName = name
		} else if items[i].ActorID == actor {
			items[i].AuthorName = "当前账号"
		} else {
			items[i].AuthorName = "团队成员"
		}
	}
}

func (s *ApplicationService) AddNote(ctx context.Context, actor uint, id string, input ApplicationNoteRequest) (*model.ApplicationNote, error) {
	if _, err := s.Get(ctx, actor, id); err != nil {
		return nil, err
	}
	input.Text = strings.TrimSpace(input.Text)
	if input.Text == "" || !applicationTextValid(input.Text, 2000) {
		return nil, ErrApplicationInvalid
	}
	switch input.Category {
	case "fact", "assessment", "action", "verification":
	default:
		return nil, ErrApplicationInvalid
	}
	note := model.ApplicationNote{ID: uuid.NewString(), ApplicationID: id, ActorID: actor, Category: input.Category, Text: input.Text}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := applicationReadableLocked(tx, actor, id); err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&model.ApplicationNote{}).Where("application_id = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count >= 1000 {
			return ErrApplicationLimit
		}
		return tx.Create(&note).Error
	})
	if err != nil {
		return nil, applicationDBError(err)
	}
	slice := []model.ApplicationNote{note}
	s.resolveNoteAuthorNames(ctx, actor, slice)
	slice[0].CanDelete = true
	return &slice[0], nil
}
func (s *ApplicationService) Notes(ctx context.Context, actor uint, id string, window *model.EvidenceWindow) ([]model.ApplicationNote, bool, error) {
	app, err := s.Get(ctx, actor, id)
	if err != nil {
		return nil, false, err
	}
	items := []model.ApplicationNote{}
	query := s.db.WithContext(ctx).Where("application_id = ?", id)
	if window != nil {
		query = query.Where("created_at >= ? AND created_at < ?", window.From, window.To)
	}
	if err := query.Order("created_at DESC, id DESC").Limit(201).Find(&items).Error; err != nil {
		return nil, false, ErrApplicationUnavailable
	}
	truncated := len(items) > 200
	if truncated {
		items = items[:200]
	}
	s.resolveNoteAuthorNames(ctx, actor, items)
	for i := range items {
		items[i].CanDelete = items[i].ActorID == actor || app.CanManage
	}
	return items, truncated, nil
}
func (s *ApplicationService) DeleteNote(ctx context.Context, actor uint, id, noteID string) error {
	app, err := s.Get(ctx, actor, id)
	if err != nil {
		return err
	}
	if !applicationIDValid(noteID) {
		return ErrApplicationNotFound
	}
	var note model.ApplicationNote
	if err := s.db.WithContext(ctx).Where("id = ? AND application_id = ?", noteID, id).First(&note).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrApplicationNotFound
		}
		return ErrApplicationUnavailable
	}
	if note.ActorID != actor && !app.CanManage {
		return ErrApplicationForbidden
	}
	result := s.db.WithContext(ctx).Where("id = ? AND application_id = ?", noteID, id).Delete(&model.ApplicationNote{})
	if result.Error != nil {
		return ErrApplicationUnavailable
	}
	if result.RowsAffected != 1 {
		return ErrApplicationNotFound
	}
	return nil
}
