package asset

import (
	"context"
	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (r *hostInspectionRepo) EnsureInspectionTemplates(ctx context.Context, templates []*asset.HostInspectionTemplate) error {
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&templates).Error
}
func (r *hostInspectionRepo) ListInspectionTemplates(ctx context.Context, owner uint) ([]*asset.HostInspectionTemplate, error) {
	result := []*asset.HostInspectionTemplate{}
	err := r.db.WithContext(ctx).Where("builtin_key IS NOT NULL OR created_by = ?", owner).Order("builtin_key IS NULL ASC, id ASC").Find(&result).Error
	return result, err
}
func (r *hostInspectionRepo) GetInspectionTemplate(ctx context.Context, id uint) (*asset.HostInspectionTemplate, error) {
	var result asset.HostInspectionTemplate
	err := r.db.WithContext(ctx).First(&result, id).Error
	return &result, err
}
func (r *hostInspectionRepo) CreateInspectionTemplate(ctx context.Context, model *asset.HostInspectionTemplate) error {
	return r.db.WithContext(ctx).Create(model).Error
}
func (r *hostInspectionRepo) UpdateInspectionTemplate(ctx context.Context, model *asset.HostInspectionTemplate, version int) error {
	result := r.db.WithContext(ctx).Model(&asset.HostInspectionTemplate{}).Where("id = ? AND version = ? AND created_by = ? AND builtin_key IS NULL", model.ID, version, model.CreatedBy).Updates(map[string]any{"monitor_mode": model.MonitorMode, "report_window": model.ReportWindow, "appendices_json": model.AppendicesJSON, "name": model.Name, "description": model.Description, "categories_json": model.CategoriesJSON, "thresholds_json": model.ThresholdsJSON, "monitor_rule_ids_json": model.MonitorRuleIDsJSON, "allowed_exposed_ports_json": model.AllowedExposedPortsJSON, "excluded_app_log_rule_names_json": model.ExcludedAppLogRuleNamesJSON, "version": version + 1})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return asset.ErrInspectionTemplateConflict
	}
	return r.db.WithContext(ctx).First(model, model.ID).Error
}
func (r *hostInspectionRepo) DeleteInspectionTemplate(ctx context.Context, id, owner uint) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var model asset.HostInspectionTemplate
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&model, id).Error; err != nil {
			return err
		}
		if model.BuiltinKey != nil || model.CreatedBy != owner {
			return asset.ErrInspectionTemplateForbidden
		}
		var count int64
		if err := tx.Model(&asset.HostInspectionSchedule{}).Where("template_id = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return asset.ErrInspectionTemplateInUse
		}
		return tx.Delete(&model).Error
	})
}

var _ asset.HostInspectionTemplateRepo = (*hostInspectionRepo)(nil)
