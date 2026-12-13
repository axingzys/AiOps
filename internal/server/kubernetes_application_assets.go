package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	dbbiz "github.com/ydcloud-dy/opshub/internal/biz/database"
	rbacbiz "github.com/ydcloud-dy/opshub/internal/biz/rbac"
	systembiz "github.com/ydcloud-dy/opshub/internal/biz/system"
	dbdata "github.com/ydcloud-dy/opshub/internal/data/database"
	rbacdata "github.com/ydcloud-dy/opshub/internal/data/rbac"
	systemdata "github.com/ydcloud-dy/opshub/internal/data/system"
	k8smodel "github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	k8sservice "github.com/ydcloud-dy/opshub/plugins/kubernetes/service"
	"gorm.io/gorm"
)

// This bridge reuses the assets' permission model, with an additional active
// principal/role check. It never loads credentials, SQL, snapshots or error text.
type applicationAssetResolver struct{ db *gorm.DB }

var _ k8sservice.ExternalAssetResolver = (*applicationAssetResolver)(nil)
var errApplicationAssetUnavailable = errors.New("关联资产来源暂不可用")

type applicationAssetMetadata struct {
	ID        uint
	Name      string
	CreatedAt time.Time
}

func applicationAssetTable(kind string) string {
	switch kind {
	case "host":
		return "hosts"
	case "database":
		return "database_instances"
	}
	return ""
}

func applicationAssetIdentity(kind string, meta applicationAssetMetadata) string {
	sum := sha256.Sum256([]byte(kind + "/" + strconv.FormatUint(uint64(meta.ID), 10) + "/" + meta.CreatedAt.UTC().Format(time.RFC3339Nano)))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func (r *applicationAssetResolver) activePrincipal(ctx context.Context, actor uint) (bool, error) {
	if actor == 0 || r.db == nil {
		return false, k8sservice.ErrClusterAccessDenied
	}
	var count int64
	if err := r.db.WithContext(ctx).Table("sys_user").Where("id = ? AND status = 1 AND deleted_at IS NULL", actor).Count(&count).Error; err != nil {
		return false, errApplicationAssetUnavailable
	}
	if count != 1 {
		return false, k8sservice.ErrClusterAccessDenied
	}
	err := r.db.WithContext(ctx).Table("sys_role AS roles").Joins("JOIN sys_user_role AS membership ON membership.role_id = roles.id").Where("membership.user_id = ? AND roles.code = 'admin' AND roles.status = 1 AND roles.deleted_at IS NULL", actor).Count(&count).Error
	if err != nil {
		return false, errApplicationAssetUnavailable
	}
	return count > 0, nil
}

func (r *applicationAssetResolver) menuAllowed(ctx context.Context, actor uint, admin bool, code string) (bool, error) {
	if admin {
		return true, nil
	}
	now := time.Now()
	var count int64
	err := r.db.WithContext(ctx).Table("sys_menu AS menus").
		Where(`menus.code = ? AND menus.status = 1 AND menus.deleted_at IS NULL AND (
			EXISTS (
				SELECT 1 FROM sys_role_menu AS grants
				JOIN sys_user_role AS membership ON membership.role_id = grants.role_id
				JOIN sys_role AS roles ON roles.id = membership.role_id AND roles.status = 1 AND roles.deleted_at IS NULL
				WHERE grants.menu_id = menus.id AND membership.user_id = ?
			) OR EXISTS (
				SELECT 1 FROM sys_user_menu AS ugrants
				WHERE ugrants.menu_id = menus.id AND ugrants.user_id = ?
				  AND (ugrants.expires_at IS NULL OR ugrants.expires_at > ?)
			)
		)`, code, actor, actor, now).Count(&count).Error
	return count > 0, err
}

func (r *applicationAssetResolver) permissions(ctx context.Context, actor uint, ref k8smodel.ExternalAssetRef, admin bool) (uint, error) {
	switch ref.Kind {
	case "database":
		ok, err := r.menuAllowed(ctx, actor, admin, "database:instance:view")
		if err != nil || !ok {
			return 0, err
		}
		if admin {
			return dbbiz.DatabasePermissionAll, nil
		}
		mode, enforced, err := r.databasePermissionState(ctx)
		if err != nil {
			return 0, err
		}
		explicit, err := dbdata.NewDatabasePermissionRepo(r.db).GetUserInstancePermissions(ctx, actor, ref.ID)
		if err != nil {
			return 0, err
		}
		if mode == dbbiz.DatabasePermissionModeOpenCompat || (mode == dbbiz.DatabasePermissionModeAutoCompat && !enforced) {
			return (explicit & dbbiz.DatabasePermissionElevated) | dbbiz.DatabasePermissionCompatibility, nil
		}
		return explicit, nil
	case "host":
		if admin {
			return 1, nil
		}
		allowed, err := rbacdata.NewAssetPermissionRepo(r.db).CheckHostOperationPermission(ctx, actor, ref.ID, rbacbiz.PermissionView)
		if !allowed {
			return 0, err
		}
		return rbacbiz.PermissionView, nil
	}
	return 0, nil
}

func (r *applicationAssetResolver) resolve(ctx context.Context, actor uint, ref k8smodel.ExternalAssetRef) (k8smodel.ExternalAssetResolution, applicationAssetMetadata, uint, bool) {
	result := k8smodel.ExternalAssetResolution{Status: "forbidden", VerifiedAt: time.Now().UTC()}
	var meta applicationAssetMetadata
	if ref.ID == 0 || applicationAssetTable(ref.Kind) == "" || len(ref.Identity) > 128 {
		return result, meta, 0, false
	}
	admin, err := r.activePrincipal(ctx, actor)
	if err != nil {
		if !errors.Is(err, k8sservice.ErrClusterAccessDenied) {
			result.Status = "unavailable"
		}
		return result, meta, 0, false
	}
	permissions, err := r.permissions(ctx, actor, ref, admin)
	if err != nil {
		result.Status = "unavailable"
		return result, meta, 0, admin
	}
	if permissions&1 == 0 {
		return result, meta, 0, admin
	}
	err = r.db.WithContext(ctx).Table(applicationAssetTable(ref.Kind)).Select("id, name, created_at").Where("id = ? AND deleted_at IS NULL", ref.ID).Take(&meta).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		result.Status = "missing"
		return result, meta, permissions, admin
	}
	if err != nil || meta.CreatedAt.IsZero() {
		result.Status = "unavailable"
		return result, meta, permissions, admin
	}
	identity := applicationAssetIdentity(ref.Kind, meta)
	if ref.Identity != "" && ref.Identity != identity {
		result.Status = "stale"
		return result, meta, permissions, admin
	}
	ref.Identity = identity
	result.Ref, result.Status, result.DisplayName = ref, "ready", meta.Name
	return result, meta, permissions, admin
}

func (r *applicationAssetResolver) Resolve(ctx context.Context, actor uint, ref k8smodel.ExternalAssetRef) (k8smodel.ExternalAssetResolution, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	result, _, _, _ := r.resolve(ctx, actor, ref)
	return result, nil
}

func applicationAssetLink(ref k8smodel.ExternalAssetRef, window k8smodel.EvidenceWindow, tab string) *k8smodel.EvidenceLink {
	query := map[string]string{"from": window.From.UTC().Format(time.RFC3339Nano), "to": window.To.UTC().Format(time.RFC3339Nano), "assetIdentity": ref.Identity, "tab": tab}
	path := ""
	switch ref.Kind {
	case "host":
		path = "/asset/hosts/" + strconv.FormatUint(uint64(ref.ID), 10)
	case "database":
		path = "/asset/databases"
		query["instanceId"] = strconv.FormatUint(uint64(ref.ID), 10)
	}
	return &k8smodel.EvidenceLink{Path: path, Query: query}
}

func evidenceRecordStatus(status string) string {
	switch strings.ToLower(status) {
	case "success", "succeeded", "completed":
		return "succeeded"
	case "failed", "error", "timeout":
		return "failed"
	case "running", "pending", "cancelled", "canceled", "partial_failed", "partialfailed", "partial_success":
		return strings.ToLower(status)
	}
	return "unknown"
}

func (r *applicationAssetResolver) databasePermissionState(ctx context.Context) (string, bool, error) {
	mode := dbbiz.DatabasePermissionModeAutoCompat
	config, err := systemdata.NewConfigRepo(r.db).GetByKey(ctx, systembiz.ConfigKeyDatabaseInstancePermissionMode)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", false, err
	}
	if err == nil && config != nil {
		parsed, ok := dbbiz.ParseDatabasePermissionMode(config.Value)
		if ok {
			mode = parsed
		}
	}
	hasRules, err := dbdata.NewDatabasePermissionRepo(r.db).HasAnyRules(ctx)
	if err != nil {
		return "", false, err
	}
	return mode, dbbiz.DatabasePermissionsEnforced(mode, hasRules), nil
}

func (r *applicationAssetResolver) databaseAuditAccess(ctx context.Context, actor uint, admin bool) (*dbbiz.DatabaseAuditAccess, error) {
	if admin {
		return nil, nil
	}
	mode, enforced, err := r.databasePermissionState(ctx)
	if err != nil || mode == dbbiz.DatabasePermissionModeOpenCompat {
		return nil, err
	}
	return &dbbiz.DatabaseAuditAccess{
		UserID:        actor,
		Required:      dbbiz.DatabasePermissionView,
		Compatibility: !enforced,
		Strict:        mode == dbbiz.DatabasePermissionModeWhitelist,
	}, nil
}

func (r *applicationAssetResolver) Evidence(ctx context.Context, actor uint, ref k8smodel.ExternalAssetRef, window k8smodel.EvidenceWindow) ([]k8smodel.EvidenceSourceResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if ref.Identity == "" || k8sservice.ValidateEvidenceWindow(window) != nil {
		return nil, errApplicationAssetUnavailable
	}
	resolution, meta, permissions, admin := r.resolve(ctx, actor, ref)
	collected := time.Now().UTC()
	makeSource := func(name, status string) k8smodel.EvidenceSourceResult {
		return k8smodel.EvidenceSourceResult{Source: name, Status: status, Items: []k8smodel.EvidenceItem{}, CollectedAt: collected}
	}
	if resolution.Status != "ready" {
		status := "forbidden"
		if resolution.Status == "unavailable" {
			status = "unavailable"
		}
		result := makeSource(ref.Kind, status)
		result.WarningCode = "binding_" + resolution.Status
		return []k8smodel.EvidenceSourceResult{result}, nil
	}
	// This is a navigation source, not a sampled time series or a health check.
	details := makeSource(ref.Kind+"-details", "linked")
	details.Link = applicationAssetLink(ref, window, "instances")
	if ref.Kind == "host" {
		details.Link.Query["tab"] = "overview"
	}
	details.WarningCode = "source_page_uses_own_filters"
	metrics := makeSource(ref.Kind+"-metrics", "linked")
	metrics.Link = applicationAssetLink(ref, window, "diagnosis")
	metrics.WarningCode = "not_collected_source_page_uses_own_filters"
	if ref.Kind == "host" {
		metrics.Link.Query["tab"] = "performance"
	}
	if ref.Kind == "database" {
		code, bit := "database:diagnosis:view", uint(dbbiz.DatabasePermissionDiagnosis)
		allowed, err := r.menuAllowed(ctx, actor, admin, code)
		if err != nil {
			metrics.Status = "unavailable"
		} else if !allowed || permissions&bit == 0 {
			metrics.Status = "forbidden"
		}
		if metrics.Status != "linked" {
			metrics.Link = nil
			metrics.WarningCode = ""
		}
	}
	source := makeSource(ref.Kind+"-records", "empty")
	table, column, title := "", "instance_id", ""
	switch ref.Kind {
	case "host":
		table, column, title = "asset_host_inspection_reports", "host_id", "主机巡检记录"
	case "database":
		table, title = "database_query_audits", "数据库操作记录"
		allowed, err := r.menuAllowed(ctx, actor, admin, "database:audit:view")
		if err != nil {
			source.Status = "unavailable"
		} else if !allowed {
			source.Status = "forbidden"
		}
	}
	loadRecords := func(auditAccess *dbbiz.DatabaseAuditAccess) k8smodel.EvidenceSourceResult {
		source := makeSource(ref.Kind+"-records", "empty")
		var records []struct {
			ID        uint
			Status    string
			CreatedAt time.Time
		}
		from := window.From
		if meta.CreatedAt.After(from) {
			from = meta.CreatedAt
		}
		query := r.db.WithContext(ctx).Table(table).Select("id, status, created_at").
			Where(column+" = ? AND deleted_at IS NULL AND created_at >= ? AND created_at <= ?", ref.ID, from, window.To)
		if auditAccess != nil {
			accessCtx := dbbiz.WithDatabaseAuditAccess(ctx, *auditAccess)
			query = query.Scopes(dbdata.AuditDatabaseScope(accessCtx))
		}
		err := query.Order("created_at DESC,id DESC").Limit(101).Find(&records).Error
		if err != nil {
			source.Status = "unavailable"
		} else {
			if len(records) > 100 {
				records = records[:100]
				source.Truncated = true
			}
			for _, record := range records {
				when := record.CreatedAt.UTC()
				link := applicationAssetLink(ref, window, "audit")
				link.Query["recordId"] = strconv.FormatUint(uint64(record.ID), 10)
				if ref.Kind == "host" {
					link.Path = "/asset/host-inspections"
					link.Query["hostId"] = strconv.FormatUint(uint64(ref.ID), 10)
					delete(link.Query, "tab")
				}
				source.Items = append(source.Items, k8smodel.EvidenceItem{ID: source.Source + ":" + strconv.FormatUint(uint64(record.ID), 10), Source: source.Source, Kind: "record", Title: title, Status: evidenceRecordStatus(record.Status), Severity: "unknown", EventTime: nil, ReceivedAt: &when, CollectedAt: collected, TimeBasis: "record_created_at", Link: link})
			}
			if len(source.Items) > 0 {
				source.Status = "available"
				source.WarningCode = "current_status_of_records_created_in_window"
			}
		}
		return source
	}
	if source.Status == "empty" {
		var auditAccess *dbbiz.DatabaseAuditAccess
		var scopeErr error
		if ref.Kind == "database" {
			auditAccess, scopeErr = r.databaseAuditAccess(ctx, actor, admin)
		}
		if scopeErr != nil {
			source.Status = "unavailable"
		} else {
			source = loadRecords(auditAccess)
		}
	}

	// Recheck after reads before returning even a navigation link; cached names
	// and collected metadata must not outlive a revoke during a slow DB request.
	fresh, _, freshPermissions, freshAdmin := r.resolve(ctx, actor, ref)
	if fresh.Status != "ready" {
		denied := makeSource(ref.Kind, "forbidden")
		if fresh.Status == "unavailable" {
			denied.Status = "unavailable"
		}
		denied.WarningCode = "binding_" + fresh.Status
		return []k8smodel.EvidenceSourceResult{denied}, nil
	}
	if ref.Kind != "host" {
		metricCode, metricBit := "database:diagnosis:view", uint(dbbiz.DatabasePermissionDiagnosis)
		metricAllowed, metricErr := r.menuAllowed(ctx, actor, freshAdmin, metricCode)
		if metricErr != nil || !metricAllowed || freshPermissions&metricBit == 0 {
			metrics = makeSource(ref.Kind+"-metrics", "forbidden")
			if metricErr != nil {
				metrics.Status = "unavailable"
			}
		}
		code := "database:audit:view"
		allowed, err := r.menuAllowed(ctx, actor, freshAdmin, code)
		if err != nil || !allowed {
			source = makeSource(ref.Kind+"-records", "forbidden")
			if err != nil {
				source.Status = "unavailable"
			}
		} else if source.Status == "available" || source.Status == "empty" {
			freshAccess, err := r.databaseAuditAccess(ctx, actor, freshAdmin)
			if err != nil {
				source = makeSource(ref.Kind+"-records", "unavailable")
			} else if freshAccess != nil {
				// The instance View bit can survive a database grant revocation.
				// Reapply the current catalogue rule before returning record metadata.
				source = loadRecords(freshAccess)
			}
		}
	}
	return []k8smodel.EvidenceSourceResult{details, metrics, source}, nil
}
