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

package asset

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/internal/biz/asset"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type hostRepo struct {
	db *gorm.DB
}

// NewHostRepo 创建主机仓库
func NewHostRepo(db *gorm.DB) asset.HostRepo {
	return &hostRepo{db: db}
}

// Create 创建主机
func (r *hostRepo) Create(ctx context.Context, host *asset.Host) error {
	return r.db.WithContext(ctx).Create(host).Error
}

// CreateOrUpdate 创建或恢复主机（如果IP已被软删除则恢复）
func (r *hostRepo) CreateOrUpdate(ctx context.Context, host *asset.Host) error {
	// 先查找是否存在该IP的记录（包括软删除的）
	var existing asset.Host
	err := r.db.WithContext(ctx).Unscoped().Where("ip = ?", host.IP).First(&existing).Error

	if err == nil {
		// 找到了记录
		if existing.DeletedAt.Valid {
			// 记录已被软删除，恢复它
			existing.Name = host.Name
			existing.GroupID = host.GroupID
			existing.Type = host.Type
			existing.MachineType = host.MachineType
			existing.MachineTypeSource = host.MachineTypeSource
			existing.MachineTypeLocked = host.MachineTypeLocked
			existing.MachineTypeConfidence = host.MachineTypeConfidence
			existing.MachineTypeDetectedAt = host.MachineTypeDetectedAt
			existing.MachineTypeEvidence = host.MachineTypeEvidence
			existing.MachineTypeConflict = host.MachineTypeConflict
			existing.MachineTypeConflictMsg = host.MachineTypeConflictMsg
			existing.VirtualizationVendor = host.VirtualizationVendor
			existing.HostRole = host.HostRole
			existing.HypervisorType = host.HypervisorType
			existing.ParentHostID = host.ParentHostID
			existing.CloudProvider = host.CloudProvider
			existing.CloudInstanceID = host.CloudInstanceID
			existing.CloudAccountID = host.CloudAccountID
			existing.OSType = host.OSType
			existing.SSHUser = host.SSHUser
			existing.IP = host.IP
			existing.Port = host.Port
			existing.CredentialID = host.CredentialID
			existing.ManagementMode = host.ManagementMode
			existing.ManagementPort = host.ManagementPort
			existing.ManagementCredentialID = host.ManagementCredentialID
			existing.CollectionModeExplicit = host.CollectionModeExplicit
			existing.WinRMPort = host.WinRMPort
			existing.WinRMCredentialID = host.WinRMCredentialID
			existing.SSHAccessEnabled = host.SSHAccessEnabled
			existing.DesktopEnabled = host.DesktopEnabled
			existing.DesktopProtocol = host.DesktopProtocol
			existing.DesktopPort = host.DesktopPort
			existing.DesktopCredentialID = host.DesktopCredentialID
			existing.DesktopSecurity = host.DesktopSecurity
			existing.DesktopIgnoreCert = host.DesktopIgnoreCert
			existing.Tags = host.Tags
			existing.Description = host.Description
			existing.Status = host.Status
			existing.CollectStatus = host.CollectStatus
			existing.CollectError = host.CollectError
			existing.LastCollectAt = host.LastCollectAt
			existing.AgentSiteGatewayID = host.AgentSiteGatewayID
			existing.AgentSiteGatewayBoundAt = host.AgentSiteGatewayBoundAt
			existing.DeletedAt.Time = *new(time.Time) // 清除删除时间
			existing.DeletedAt.Valid = false
			if err := r.db.WithContext(ctx).Unscoped().Save(&existing).Error; err != nil {
				return err
			}
			host.ID = existing.ID
			return nil
		}
		// 记录未被删除，返回错误
		return fmt.Errorf("IP地址 %s 已存在", host.IP)
	}

	// 没找到记录，创建新的
	return r.db.WithContext(ctx).Create(host).Error
}

// Update 更新主机
func (r *hostRepo) Update(ctx context.Context, host *asset.Host) error {
	return r.db.WithContext(ctx).Save(host).Error
}

func (r *hostRepo) UpdateFields(ctx context.Context, host *asset.Host, fields ...string) error {
	return r.db.WithContext(ctx).Model(host).Select(fields).Updates(host).Error
}

func (r *hostRepo) BatchUpdateGroupID(ctx context.Context, hostIDs []uint, groupID uint) error {
	if len(hostIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Model(&asset.Host{}).Where("id IN ?", hostIDs).Update("group_id", groupID).Error
}

func (r *hostRepo) CountChildrenByParentHostIDs(ctx context.Context, parentIDs []uint, accessibleHostIDs []uint) (map[uint]int, error) {
	counts := make(map[uint]int)
	if len(parentIDs) == 0 {
		return counts, nil
	}
	query, noRows := filterAccessibleHosts(r.db.WithContext(ctx).Model(&asset.Host{}), accessibleHostIDs)
	if noRows {
		return counts, nil
	}
	var rows []struct {
		ParentHostID uint
		Count        int
	}
	if err := query.Where("parent_host_id IN ?", parentIDs).
		Select("parent_host_id, COUNT(*) AS count").
		Group("parent_host_id").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		counts[row.ParentHostID] = row.Count
	}
	return counts, nil
}

var hostCollectionFields = []string{
	"OS", "Kernel", "Arch", "Hostname", "Uptime", "CPUCores", "CPUInfo", "CPUUsage",
	"MemoryTotal", "MemoryUsed", "MemoryUsage", "DiskTotal", "DiskUsed", "DiskUsage",
	"Status", "LastSeen", "LastCollectAt", "CollectStatus", "CollectError",
}

func (r *hostRepo) UpdateCollection(ctx context.Context, host *asset.Host, success bool) error {
	fields := []string{"Status", "CollectStatus", "CollectError", "LastCollectAt"}
	if success {
		fields = hostCollectionFields
	}
	// A collector in flight must not save its result after the user changes sources.
	query := r.db.WithContext(ctx).Model(host).Where(unboundSiteGatewaySelf)
	if host.ManagementMode == "" {
		query = query.Where("(management_mode = '' OR management_mode IS NULL)")
	} else {
		query = query.Where("management_mode = ?", host.ManagementMode)
	}
	return query.Select(fields).Updates(host).Error
}

func (r *hostRepo) RegisterAgent(ctx context.Context, host *asset.Host) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(host).Where(unboundSiteGatewaySelf).Select(
			"AgentID", "AgentVersion", "AgentPort", "AgentLastHeartbeatAt", "AgentLastReportAt", "AgentLastError",
		).Updates(host)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		// The original Linux install flow selected Agent automatically. An explicit
		// choice in the host settings takes priority, including during registration.
		return tx.Model(&asset.Host{}).
			Where("id = ? AND os_type = ? AND collection_mode_explicit = ? AND COALESCE(management_mode, '') <> ?",
				host.ID, asset.OSTypeLinux, false, asset.ManagementModeNone).
			Updates(map[string]any{
				"management_mode": asset.ManagementModeAgent,
				"management_port": host.AgentPort,
			}).Error
	})
}

func (r *hostRepo) UpdateAgentReport(ctx context.Context, host *asset.Host, previousAgentID string, decision asset.HostMachineIdentityDecision) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.Model(host).Where(unboundSiteGatewaySelf)
		if previousAgentID == "" {
			query = query.Where("(agent_id = '' OR agent_id IS NULL)")
		} else {
			query = query.Where("agent_id = ?", previousAgentID)
		}
		result := query.Select(
			"AgentID", "AgentVersion", "AgentPort", "AgentLastHeartbeatAt", "AgentLastReportAt", "AgentLastError",
			"PrimaryPrivateIP", "PrimaryPublicIP", "PublicNetworkJSON",
		).Updates(host)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			var matching int64
			if err := query.Count(&matching).Error; err != nil {
				return err
			}
			if matching == 0 {
				return gorm.ErrRecordNotFound
			}
		}
		if decision.Applied {
			if err := tx.Model(host).Where("machine_type_locked = ?", false).Select(
				"MachineType", "MachineTypeSource", "MachineTypeConfidence", "MachineTypeDetectedAt",
				"MachineTypeEvidence", "MachineTypeConflict", "MachineTypeConflictMsg", "VirtualizationVendor",
			).Updates(host).Error; err != nil {
				return err
			}
		} else if decision.Conflict {
			if err := tx.Model(host).Where("machine_type = ? AND machine_type_locked = ?", host.MachineType, host.MachineTypeLocked).
				Select("MachineTypeConflict", "MachineTypeConflictMsg").Updates(host).Error; err != nil {
				return err
			}
		}
		return tx.Model(host).Where("management_mode = ?", asset.ManagementModeAgent).
			Select(hostCollectionFields).Updates(host).Error
	})
}

// Delete 删除主机
func (r *hostRepo) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&asset.AgentSiteGateway{}).Where("self_host_id = ?", id).Updates(map[string]any{
			"self_host_id": nil, "self_report_at": nil, "self_requested_at": nil,
		}).Error; err != nil {
			return err
		}
		if err := tx.Model(&asset.Host{}).Where("parent_host_id = ?", id).Update("parent_host_id", 0).Error; err != nil {
			return err
		}
		return tx.Delete(&asset.Host{}, id).Error
	})
}

// GetByID 根据ID获取主机
func (r *hostRepo) GetByID(ctx context.Context, id uint) (*asset.Host, error) {
	var host asset.Host
	err := r.db.WithContext(ctx).First(&host, id).Error
	if err != nil {
		return nil, err
	}
	return &host, nil
}

func (r *hostRepo) filteredHostQuery(ctx context.Context, filter asset.HostListQuery, includeClassification bool) (*gorm.DB, bool) {
	query := r.db.WithContext(ctx).Model(&asset.Host{})

	if keyword := strings.TrimSpace(filter.Keyword); keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where("(name LIKE ? OR ip LIKE ? OR tags LIKE ?)", like, like, like)
	}

	if len(filter.GroupIDs) > 0 {
		query = query.Where("group_id IN ?", filter.GroupIDs)
	}
	if filter.Ungrouped {
		query = query.Where(`NOT EXISTS (
			SELECT 1 FROM asset_group g WHERE g.id = hosts.group_id AND g.deleted_at IS NULL
		)`)
	}

	if filter.Status != nil {
		query = query.Where(`COALESCE(
			(SELECT CASE WHEN enabled = ? OR self_report_at IS NULL THEN -1
				WHEN self_report_at < ? THEN 0 ELSE 1 END
			 FROM asset_agent_site_gateways WHERE self_host_id = hosts.id),
			hosts.status) = ?`, false, time.Now().Add(-asset.SiteGatewaySelfReportTimeout), *filter.Status)
	}

	if sourceType := strings.TrimSpace(filter.SourceType); sourceType != "" {
		query = query.Where("type = ?", sourceType)
	}

	if filter.SiteGatewayID > 0 {
		query = query.Where(
			"(hosts.agent_site_gateway_id = ? OR EXISTS (SELECT 1 FROM asset_agent_site_gateways sg WHERE sg.id = ? AND sg.self_host_id = hosts.id))",
			filter.SiteGatewayID, filter.SiteGatewayID,
		)
	} else if filter.SiteScope == "direct" {
		query = query.Where(
			"(hosts.agent_site_gateway_id = 0 AND NOT EXISTS (SELECT 1 FROM asset_agent_site_gateways sg WHERE sg.self_host_id = hosts.id))",
		)
	}

	if role := strings.ToLower(strings.TrimSpace(filter.HostRole)); role != "" {
		if role == asset.HostRoleHypervisor {
			query = query.Where("hosts.host_role = ?", asset.HostRoleHypervisor)
		} else if role == asset.HostRoleStandard {
			query = query.Where("(hosts.host_role = ? OR hosts.host_role = '' OR hosts.host_role IS NULL)", asset.HostRoleStandard)
		}
	}

	if filter.ParentHostID > 0 {
		query = query.Where("hosts.parent_host_id = ?", filter.ParentHostID)
	}
	switch filter.ParentScope {
	case "unbound_vm":
		query = query.Where(
			`hosts.machine_type = ? AND COALESCE(hosts.host_role, '') <> ? AND (hosts.parent_host_id = 0 OR NOT EXISTS (
				SELECT 1 FROM (SELECT id FROM hosts WHERE deleted_at IS NULL) ph WHERE ph.id = hosts.parent_host_id
			))`,
			asset.HostMachineTypeVirtual, asset.HostRoleHypervisor,
		)
	case "standalone_physical":
		query = query.Where(
			"hosts.machine_type = ? AND COALESCE(hosts.host_role, '') <> ?",
			asset.HostMachineTypePhysical, asset.HostRoleHypervisor,
		)
	}

	if tag := strings.TrimSpace(filter.Tag); tag != "" {
		if tag == "__untagged__" {
			query = query.Where("(hosts.tags IS NULL OR TRIM(hosts.tags) = '')")
		} else {
			query = query.Where("CONCAT(',', LOWER(COALESCE(hosts.tags, '')), ',') LIKE ?", "%,"+strings.ToLower(tag)+",%")
		}
	}

	if includeClassification {
		switch filter.OSType {
		case asset.OSTypeLinux:
			query = query.Where("(os_type = ? OR os_type = '' OR os_type IS NULL)", asset.OSTypeLinux)
		case asset.OSTypeWindows:
			query = query.Where("os_type = ?", asset.OSTypeWindows)
		}

		switch asset.NormalizeHostMachineType(filter.MachineType) {
		case asset.HostMachineTypePhysical, asset.HostMachineTypeVirtual:
			if strings.TrimSpace(filter.MachineType) != "" {
				query = query.Where("machine_type = ?", asset.NormalizeHostMachineType(filter.MachineType))
			}
		case asset.HostMachineTypeUnknown:
			if strings.TrimSpace(filter.MachineType) != "" {
				query = query.Where("(machine_type = ? OR machine_type = '' OR machine_type IS NULL)", asset.HostMachineTypeUnknown)
			}
		}
	}

	return filterAccessibleHosts(query, filter.AccessibleHostIDs)
}

func filterAccessibleHosts(query *gorm.DB, accessibleHostIDs []uint) (*gorm.DB, bool) {
	// A non-nil empty slice explicitly means that the caller has no accessible
	// hosts. Keep this distinction from nil, which disables permission filtering.
	if accessibleHostIDs != nil {
		if len(accessibleHostIDs) == 0 {
			return query, true
		}
		query = query.Where("hosts.id IN ?", accessibleHostIDs)
	}

	return query, false
}

// List 列表查询
func (r *hostRepo) List(ctx context.Context, filter asset.HostListQuery) ([]*asset.Host, int64, error) {
	var hosts []*asset.Host
	var total int64

	query, noRows := r.filteredHostQuery(ctx, filter, true)
	if noRows {
		return []*asset.Host{}, 0, nil
	}

	err := query.Order("id DESC").Count(&total).Error
	if err != nil {
		return nil, 0, err
	}

	page := filter.Page
	if page < 1 {
		page = 1
	}
	pageSize := filter.PageSize
	if pageSize < 1 {
		pageSize = 20
	}
	err = query.Offset((page - 1) * pageSize).Limit(pageSize).Find(&hosts).Error
	if err != nil {
		return nil, 0, err
	}

	return hosts, total, nil
}

const hostMachineTypeFacetExpression = "CASE WHEN machine_type IN ('physical', 'virtual') THEN machine_type ELSE 'unknown' END"
const hostOSTypeFacetExpression = "COALESCE(NULLIF(os_type, ''), 'linux')"

func (r *hostRepo) machineTypeFacetQuery(ctx context.Context, filter asset.HostListQuery) (*gorm.DB, bool) {
	query, noRows := r.filteredHostQuery(ctx, filter, false)
	if noRows {
		return query, true
	}
	return query.
		Select(hostMachineTypeFacetExpression + " AS machine_type, " + hostOSTypeFacetExpression + " AS os_type, COUNT(*) AS count").
		Group(hostMachineTypeFacetExpression + ", " + hostOSTypeFacetExpression), false
}

// MachineTypeFacets returns classification totals under every active filter
// except MachineType and OSType, so the UI can switch tabs without losing counts.
func (r *hostRepo) MachineTypeFacets(ctx context.Context, filter asset.HostListQuery) (*asset.HostMachineTypeFacets, error) {
	result := &asset.HostMachineTypeFacets{}
	query, noRows := r.machineTypeFacetQuery(ctx, filter)
	if noRows {
		return result, nil
	}

	type facetRow struct {
		MachineType string `gorm:"column:machine_type"`
		OSType      string `gorm:"column:os_type"`
		Count       int64  `gorm:"column:count"`
	}
	rows := make([]facetRow, 0, 3)
	if err := query.Scan(&rows).Error; err != nil {
		return nil, err
	}

	for _, row := range rows {
		result.All += row.Count
		switch row.OSType {
		case asset.OSTypeLinux:
			result.Linux += row.Count
		case asset.OSTypeWindows:
			result.Windows += row.Count
		}
		switch asset.NormalizeHostMachineType(row.MachineType) {
		case asset.HostMachineTypePhysical:
			result.Physical += row.Count
		case asset.HostMachineTypeVirtual:
			result.Virtual += row.Count
		default:
			result.Unknown += row.Count
		}
	}
	return result, nil
}

// GetByGroupID 根据分组ID获取主机列表
func (r *hostRepo) GetByGroupID(ctx context.Context, groupID uint) ([]*asset.Host, error) {
	var hosts []*asset.Host
	err := r.db.WithContext(ctx).Where("group_id = ?", groupID).Find(&hosts).Error
	if err != nil {
		return nil, err
	}
	return hosts, nil
}

// GetByIP 根据IP获取主机
func (r *hostRepo) GetByIP(ctx context.Context, ip string) (*asset.Host, error) {
	var host asset.Host
	err := r.db.WithContext(ctx).Where("ip = ?", ip).First(&host).Error
	if err != nil {
		return nil, err
	}
	return &host, nil
}

// GetByCloudInstanceID 根据云实例ID获取主机
func (r *hostRepo) GetByCloudInstanceID(ctx context.Context, instanceID string) (*asset.Host, error) {
	var host asset.Host
	err := r.db.WithContext(ctx).Where("cloud_instance_id = ?", instanceID).First(&host).Error
	if err != nil {
		return nil, err
	}
	return &host, nil
}

// CountByCredentialID 统计使用指定凭证的主机数量
func (r *hostRepo) CountByCredentialID(ctx context.Context, credentialID uint) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&asset.Host{}).
		Where("credential_id = ? OR management_credential_id = ? OR winrm_credential_id = ? OR desktop_credential_id = ?",
			credentialID, credentialID, credentialID, credentialID).
		Count(&count).Error
	return count, err
}

// credentialRepo 凭证仓库
type credentialRepo struct {
	db *gorm.DB
}

const (
	credentialEnvelopePrefixV2  = "opshub:enc:v2:"
	credentialEnvelopeFormatV2  = "opshub:enc:v2"
	credentialEnvelopeAlgorithm = "A256GCM"
	credentialFileProvider      = "file"
	credentialFileWrapVersion   = byte(0x01)
	credentialWrappedDEKLength  = 1 + 12 + 32 + 16
)

type credentialEnvelopeV2 struct {
	Version    int
	Algorithm  string
	Provider   string
	KeyID      string
	WrappedDEK []byte
	Nonce      []byte
	Ciphertext []byte
}

type credentialEnvelopeWireV2 struct {
	Version    int    `json:"v"`
	Algorithm  string `json:"alg"`
	Provider   string `json:"provider"`
	KeyID      string `json:"kid"`
	WrappedDEK string `json:"wrappedDek"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

type credentialFileKeyring struct {
	ActiveKeyID     string            `json:"activeKeyId"`
	Keys            map[string]string `json:"keys"`
	KeyFingerprints map[string]string `json:"keyFingerprints"`
}

// NewCredentialRepo 创建凭证仓库
func NewCredentialRepo(db *gorm.DB) asset.CredentialRepo {
	return &credentialRepo{db: db}
}

// RewrapCredentialSecrets migrates every stored secret to the active keyring key
// before the HTTP server starts. Legacy ciphertext is accepted only during this
// controlled startup migration and only when the operator explicitly provides
// OPSHUB_CREDENTIAL_LEGACY_KEY. Runtime reads never fall back to a source-code key.
func RewrapCredentialSecrets(ctx context.Context, db *gorm.DB) (int, error) {
	if db == nil {
		return 0, errors.New("凭据数据库未初始化")
	}
	activeKeyID, activeKey, err := loadActiveCredentialFileKey()
	if err != nil {
		return 0, err
	}
	defer zeroBytes(activeKey)

	legacyKeyValue := os.Getenv("OPSHUB_CREDENTIAL_LEGACY_KEY")
	_ = os.Unsetenv("OPSHUB_CREDENTIAL_LEGACY_KEY")
	legacyKey := []byte(legacyKeyValue)
	legacyKeyValue = ""
	defer zeroBytes(legacyKey)
	if len(legacyKey) != 0 && len(legacyKey) != 32 {
		return 0, errors.New("OPSHUB_CREDENTIAL_LEGACY_KEY 必须为 32 字节")
	}

	repo := &credentialRepo{db: db}
	updatedFields := 0
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var credentials []asset.Credential
		if err := tx.Unscoped().Find(&credentials).Error; err != nil {
			return err
		}
		for i := range credentials {
			credential := &credentials[i]
			updates := make(map[string]any, 3)
			for _, field := range []struct {
				column string
				scope  string
				value  string
			}{
				{column: "password", scope: "password", value: credential.Password},
				{column: "private_key", scope: "private_key", value: credential.PrivateKey},
				{column: "passphrase", scope: "passphrase", value: credential.Passphrase},
			} {
				next, changed, err := repo.rewrapStoredSecret(ctx, credential.ID, field.scope, field.value, activeKeyID, activeKey, legacyKey)
				if err != nil {
					return fmt.Errorf("凭据 %d 的 %s 迁移失败: %w", credential.ID, field.scope, err)
				}
				if changed {
					updates[field.column] = next
					updatedFields++
				}
			}
			if len(updates) > 0 {
				if err := tx.Unscoped().Model(&asset.Credential{}).Where("id = ?", credential.ID).Updates(updates).Error; err != nil {
					return err
				}
			}
		}

		if !tx.Migrator().HasTable(&asset.CredentialSecretVersion{}) {
			return nil
		}
		var versions []asset.CredentialSecretVersion
		if err := tx.Unscoped().Find(&versions).Error; err != nil {
			return err
		}
		for i := range versions {
			version := &versions[i]
			var payload credentialSecretVersionPayload
			if err := json.Unmarshal([]byte(version.EncryptedPayload), &payload); err != nil {
				return fmt.Errorf("凭据版本 %d 的密文载荷无效: %w", version.ID, err)
			}
			changed := false
			for _, field := range []struct {
				scope string
				value *string
			}{
				{scope: "password", value: &payload.Password},
				{scope: "private_key", value: &payload.PrivateKey},
				{scope: "passphrase", value: &payload.Passphrase},
			} {
				next, fieldChanged, err := repo.rewrapStoredSecret(ctx, version.CredentialID, field.scope, *field.value, activeKeyID, activeKey, legacyKey)
				if err != nil {
					return fmt.Errorf("凭据版本 %d 的 %s 迁移失败: %w", version.ID, field.scope, err)
				}
				if fieldChanged {
					*field.value = next
					changed = true
					updatedFields++
				}
			}
			if !changed {
				continue
			}
			encodedPayload, err := json.Marshal(&payload)
			if err != nil {
				return err
			}
			if err := tx.Unscoped().Model(&asset.CredentialSecretVersion{}).Where("id = ?", version.ID).Updates(map[string]any{
				"encrypted_payload": string(encodedPayload),
				"key_id":            activeKeyID,
			}).Error; err != nil {
				return err
			}
		}
		resourceCount, err := rewrapResourceSecrets(ctx, tx, activeKeyID, activeKey)
		if err != nil {
			return err
		}
		updatedFields += resourceCount
		return nil
	})
	if err != nil {
		return 0, err
	}
	return updatedFields, nil
}

func (r *credentialRepo) rewrapStoredSecret(
	ctx context.Context,
	credentialID uint,
	field, encoded, activeKeyID string,
	activeKey, legacyKey []byte,
) (string, bool, error) {
	if encoded == "" {
		return "", false, nil
	}
	if strings.HasPrefix(encoded, credentialEnvelopePrefixV2) {
		return rewrapCredentialEnvelopeV2(ctx, credentialID, field, encoded, activeKeyID, activeKey)
	}
	if len(legacyKey) == 0 {
		return "", false, errors.New("检测到旧版密文；请仅在本次升级时设置 OPSHUB_CREDENTIAL_LEGACY_KEY")
	}
	plaintext, err := decryptLegacyCredentialCiphertext(encoded, legacyKey)
	if err != nil {
		return "", false, err
	}
	next, err := r.encryptEnvelopeV2(ctx, credentialID, field, plaintext)
	if err != nil {
		return "", false, err
	}
	return next, true, nil
}

func decryptLegacyCredentialCiphertext(encoded string, key []byte) (string, error) {
	if len(key) != 32 {
		return "", errors.New("旧版凭据密钥长度无效")
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("旧版密文 Base64 无效: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(data) < gcm.NonceSize() {
		return "", errors.New("旧版密文长度无效")
	}
	plaintext, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], nil)
	if err != nil {
		return "", fmt.Errorf("旧版密文认证失败: %w", err)
	}
	defer zeroBytes(plaintext)
	return string(plaintext), nil
}

func rewrapCredentialEnvelopeV2(
	ctx context.Context,
	credentialID uint,
	field, encoded, activeKeyID string,
	activeKey []byte,
) (string, bool, error) {
	envelope, err := parseCredentialEnvelopeV2(encoded)
	if err != nil {
		return "", false, err
	}
	if envelope.Provider != credentialFileProvider {
		return "", false, fmt.Errorf("不支持的凭据密钥 Provider: %s", envelope.Provider)
	}
	if envelope.KeyID == activeKeyID {
		return encoded, false, nil
	}
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	previousKey, err := loadCredentialFileKey(envelope.KeyID)
	if err != nil {
		return "", false, err
	}
	defer zeroBytes(previousKey)
	scope := fmt.Sprintf("credentials/%d/%s", credentialID, field)
	dataKey, err := decryptCredentialFileDataKey(
		envelope.WrappedDEK,
		previousKey,
		credentialFileWrapAAD(envelope.KeyID, map[string]string{"scope": scope}),
	)
	if err != nil {
		return "", false, fmt.Errorf("解包旧数据密钥失败: %w", err)
	}
	defer zeroBytes(dataKey)
	wrappedDEK, err := encryptCredentialFileDataKey(
		dataKey,
		activeKey,
		credentialFileWrapAAD(activeKeyID, map[string]string{"scope": scope}),
	)
	if err != nil {
		return "", false, fmt.Errorf("使用活动密钥重包数据密钥失败: %w", err)
	}
	wire := credentialEnvelopeWireV2{
		Version:    envelope.Version,
		Algorithm:  envelope.Algorithm,
		Provider:   envelope.Provider,
		KeyID:      activeKeyID,
		WrappedDEK: base64.RawURLEncoding.EncodeToString(wrappedDEK),
		Nonce:      base64.RawURLEncoding.EncodeToString(envelope.Nonce),
		Ciphertext: base64.RawURLEncoding.EncodeToString(envelope.Ciphertext),
	}
	raw, err := json.Marshal(&wire)
	if err != nil {
		return "", false, err
	}
	return credentialEnvelopePrefixV2 + base64.RawURLEncoding.EncodeToString(raw), true, nil
}

func (r *credentialRepo) decryptWithScope(ctx context.Context, credentialID uint, field, ciphertext string) (string, error) {
	if ciphertext == "" {
		return "", nil
	}

	if !strings.HasPrefix(ciphertext, credentialEnvelopePrefixV2) {
		return "", errors.New("检测到未迁移的旧版凭据密文，已拒绝运行时解密")
	}
	return r.decryptEnvelopeV2(ctx, credentialID, field, ciphertext)
}

func (r *credentialRepo) decryptEnvelopeV2(ctx context.Context, credentialID uint, field, encoded string) (string, error) {
	if credentialID == 0 || field == "" {
		return "", errors.New("缺少新版凭据密文解密上下文")
	}
	envelope, err := parseCredentialEnvelopeV2(encoded)
	if err != nil {
		return "", err
	}
	if envelope.Provider != credentialFileProvider {
		return "", fmt.Errorf("不支持的凭据密钥 Provider: %s", envelope.Provider)
	}
	fileKey, err := loadCredentialFileKey(envelope.KeyID)
	if err != nil {
		return "", err
	}
	defer zeroBytes(fileKey)
	scope := fmt.Sprintf("credentials/%d/%s", credentialID, field)
	keyContext := map[string]string{
		"format":   credentialEnvelopeFormatV2,
		"provider": credentialFileProvider,
		"key_id":   envelope.KeyID,
		"scope":    scope,
	}
	aad := credentialFileWrapAAD(envelope.KeyID, keyContext)
	plaintextDEK, err := decryptCredentialFileDataKey(envelope.WrappedDEK, fileKey, aad)
	if err != nil {
		return "", fmt.Errorf("解密数据密钥失败: %w", err)
	}
	defer zeroBytes(plaintextDEK)

	block, err := aes.NewCipher(plaintextDEK)
	if err != nil {
		return "", fmt.Errorf("创建载荷 Cipher 失败: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("创建载荷 GCM 失败: %w", err)
	}
	plaintext, err := gcm.Open(nil, envelope.Nonce, envelope.Ciphertext, []byte("opshub:payload:v2\nalg="+credentialEnvelopeAlgorithm+"\nscope="+scope))
	if err != nil {
		return "", fmt.Errorf("解密载荷失败: %w", err)
	}
	defer zeroBytes(plaintext)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return string(plaintext), nil
}

func parseCredentialEnvelopeV2(encoded string) (credentialEnvelopeV2, error) {
	if !strings.HasPrefix(encoded, credentialEnvelopePrefixV2) {
		return credentialEnvelopeV2{}, errors.New("缺少新版凭据密文前缀")
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(strings.TrimPrefix(encoded, credentialEnvelopePrefixV2))
	if err != nil {
		return credentialEnvelopeV2{}, fmt.Errorf("解析新版凭据密文失败: %w", err)
	}
	var wire credentialEnvelopeWireV2
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return credentialEnvelopeV2{}, fmt.Errorf("解析新版凭据密文 JSON 失败: %w", err)
	}
	if wire.Version != 2 || wire.Algorithm != credentialEnvelopeAlgorithm {
		return credentialEnvelopeV2{}, fmt.Errorf("不支持的凭据密文版本或算法: v=%d alg=%s", wire.Version, wire.Algorithm)
	}
	wrappedDEK, err := base64.RawURLEncoding.Strict().DecodeString(wire.WrappedDEK)
	if err != nil {
		return credentialEnvelopeV2{}, fmt.Errorf("解析 wrappedDek 失败: %w", err)
	}
	nonce, err := base64.RawURLEncoding.Strict().DecodeString(wire.Nonce)
	if err != nil {
		return credentialEnvelopeV2{}, fmt.Errorf("解析 nonce 失败: %w", err)
	}
	ciphertext, err := base64.RawURLEncoding.Strict().DecodeString(wire.Ciphertext)
	if err != nil {
		return credentialEnvelopeV2{}, fmt.Errorf("解析 ciphertext 失败: %w", err)
	}
	return credentialEnvelopeV2{
		Version:    wire.Version,
		Algorithm:  wire.Algorithm,
		Provider:   wire.Provider,
		KeyID:      wire.KeyID,
		WrappedDEK: wrappedDEK,
		Nonce:      nonce,
		Ciphertext: ciphertext,
	}, nil
}

func loadCredentialFileKey(keyID string) ([]byte, error) {
	for _, path := range credentialKeyringCandidatePaths() {
		if strings.TrimSpace(path) == "" {
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var keyring credentialFileKeyring
		if err := json.Unmarshal(raw, &keyring); err != nil {
			return nil, fmt.Errorf("读取凭据 keyring 失败 %s: %w", path, err)
		}
		encoded, ok := keyring.Keys[keyID]
		if !ok {
			return nil, fmt.Errorf("凭据 keyring %s 中不存在 key %s", path, keyID)
		}
		key, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil || len(key) != 32 {
			zeroBytes(key)
			return nil, fmt.Errorf("凭据 keyring %s 的 key %s 格式无效", path, keyID)
		}
		if fp, ok := keyring.KeyFingerprints[keyID]; ok {
			decodedFP, fpErr := base64.StdEncoding.Strict().DecodeString(fp)
			sum := sha256.Sum256(key)
			if fpErr != nil || len(decodedFP) != sha256.Size || !bytes.Equal(decodedFP, sum[:]) {
				zeroBytes(key)
				return nil, fmt.Errorf("凭据 keyring %s 的 key %s 指纹校验失败", path, keyID)
			}
		}
		return key, nil
	}
	return nil, errors.New("未找到凭据 keyring 文件")
}

func loadActiveCredentialFileKey() (string, []byte, error) {
	for _, path := range credentialKeyringCandidatePaths() {
		if strings.TrimSpace(path) == "" {
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var keyring credentialFileKeyring
		if err := json.Unmarshal(raw, &keyring); err != nil {
			return "", nil, fmt.Errorf("读取凭据 keyring 失败 %s: %w", path, err)
		}
		keyID := strings.TrimSpace(keyring.ActiveKeyID)
		if keyID == "" {
			return "", nil, fmt.Errorf("凭据 keyring %s 未配置 activeKeyId", path)
		}
		encoded, ok := keyring.Keys[keyID]
		if !ok {
			return "", nil, fmt.Errorf("凭据 keyring %s 中不存在活动 key %s", path, keyID)
		}
		key, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil || len(key) != 32 {
			zeroBytes(key)
			return "", nil, fmt.Errorf("凭据 keyring %s 的活动 key %s 格式无效", path, keyID)
		}
		if fingerprint, ok := keyring.KeyFingerprints[keyID]; ok {
			decoded, decodeErr := base64.StdEncoding.Strict().DecodeString(fingerprint)
			sum := sha256.Sum256(key)
			if decodeErr != nil || len(decoded) != sha256.Size || !bytes.Equal(decoded, sum[:]) {
				zeroBytes(key)
				return "", nil, fmt.Errorf("凭据 keyring %s 的活动 key %s 指纹校验失败", path, keyID)
			}
		}
		return keyID, key, nil
	}
	return "", nil, errors.New("未找到凭据 keyring 文件")
}

func credentialKeyringCandidatePaths() []string {
	return []string{
		os.Getenv("OPSHUB_CREDENTIAL_KEYRING_FILE"),
		"/run/secrets/opshub/credential-keyring.json",
		"/app/secrets/credential-keyring.json",
		"secrets/credential-keyring.json",
	}
}

func credentialFileWrapAAD(keyID string, encryptionContext map[string]string) []byte {
	return []byte("opshub:dek-wrap:v1\nformat=" + credentialEnvelopeFormatV2 + "\nprovider=" + credentialFileProvider + "\nkey_id=" + keyID + "\nscope=" + encryptionContext["scope"])
}

func decryptCredentialFileDataKey(wrappedDEK, key, aad []byte) ([]byte, error) {
	if len(wrappedDEK) != credentialWrappedDEKLength || wrappedDEK[0] != credentialFileWrapVersion {
		return nil, errors.New("新版凭据数据密钥格式无效")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := wrappedDEK[1 : 1+gcm.NonceSize()]
	return gcm.Open(nil, nonce, wrappedDEK[1+gcm.NonceSize():], aad)
}

func encryptCredentialFileDataKey(dataKey, key, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	wrapped := make([]byte, 1, credentialWrappedDEKLength)
	wrapped[0] = credentialFileWrapVersion
	wrapped = append(wrapped, nonce...)
	wrapped = gcm.Seal(wrapped, nonce, dataKey, aad)
	return wrapped, nil
}

func (r *credentialRepo) encryptEnvelopeV2(ctx context.Context, credentialID uint, field, plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	if credentialID == 0 || strings.TrimSpace(field) == "" {
		return "", errors.New("缺少凭据密文加密上下文")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	keyID, fileKey, err := loadActiveCredentialFileKey()
	if err != nil {
		return "", err
	}
	defer zeroBytes(fileKey)

	dataKey := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, dataKey); err != nil {
		return "", err
	}
	defer zeroBytes(dataKey)

	scope := fmt.Sprintf("credentials/%d/%s", credentialID, field)
	keyContext := map[string]string{"scope": scope}
	wrappedDEK, err := encryptCredentialFileDataKey(dataKey, fileKey, credentialFileWrapAAD(keyID, keyContext))
	if err != nil {
		return "", fmt.Errorf("包装凭据数据密钥失败: %w", err)
	}

	block, err := aes.NewCipher(dataKey)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nil, nonce, []byte(plaintext), []byte("opshub:payload:v2\nalg="+credentialEnvelopeAlgorithm+"\nscope="+scope))
	wire := credentialEnvelopeWireV2{
		Version:    2,
		Algorithm:  credentialEnvelopeAlgorithm,
		Provider:   credentialFileProvider,
		KeyID:      keyID,
		WrappedDEK: base64.RawURLEncoding.EncodeToString(wrappedDEK),
		Nonce:      base64.RawURLEncoding.EncodeToString(nonce),
		Ciphertext: base64.RawURLEncoding.EncodeToString(ciphertext),
	}
	raw, err := json.Marshal(&wire)
	if err != nil {
		return "", err
	}
	return credentialEnvelopePrefixV2 + base64.RawURLEncoding.EncodeToString(raw), nil
}

func zeroBytes(data []byte) {
	for i := range data {
		data[i] = 0
	}
}

type credentialSecretVersionPayload struct {
	Password   string `json:"password,omitempty"`
	PrivateKey string `json:"privateKey,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
}

func insertCredentialSecretVersion(tx *gorm.DB, credential *asset.Credential, createdBy uint, retireCurrent, allowEmpty bool) error {
	if credential == nil || credential.ID == 0 || !tx.Migrator().HasTable(&asset.CredentialSecretVersion{}) {
		return nil
	}
	if !allowEmpty && credential.Password == "" && credential.PrivateKey == "" && credential.Passphrase == "" {
		return nil
	}
	for field, encoded := range map[string]string{
		"password": credential.Password, "private_key": credential.PrivateKey, "passphrase": credential.Passphrase,
	} {
		if encoded != "" && !strings.HasPrefix(encoded, credentialEnvelopePrefixV2) {
			return fmt.Errorf("拒绝为 %s 写入旧版凭据版本快照", field)
		}
	}
	payload, err := json.Marshal(&credentialSecretVersionPayload{
		Password:   credential.Password,
		PrivateKey: credential.PrivateKey,
		Passphrase: credential.Passphrase,
	})
	if err != nil {
		return err
	}
	var maxVersion uint
	if err := tx.Model(&asset.CredentialSecretVersion{}).
		Where("credential_id = ?", credential.ID).
		Select("COALESCE(MAX(version), 0)").Scan(&maxVersion).Error; err != nil {
		return err
	}
	if retireCurrent && maxVersion > 0 {
		if err := tx.Model(&asset.CredentialSecretVersion{}).
			Where("credential_id = ? AND state = ?", credential.ID, "current").
			Update("state", "retired").Error; err != nil {
			return err
		}
	}
	keyID := "legacy"
	for _, encoded := range []string{credential.Password, credential.PrivateKey, credential.Passphrase} {
		if !strings.HasPrefix(encoded, credentialEnvelopePrefixV2) {
			continue
		}
		if envelope, parseErr := parseCredentialEnvelopeV2(encoded); parseErr == nil {
			keyID = envelope.KeyID
			break
		}
	}
	now := time.Now()
	return tx.Create(&asset.CredentialSecretVersion{
		CredentialID:     credential.ID,
		Version:          maxVersion + 1,
		EncryptedPayload: string(payload),
		KeyID:            keyID,
		State:            "current",
		ActivatedAt:      &now,
		CreatedBy:        createdBy,
	}).Error
}

// Create 创建凭证
func (r *credentialRepo) Create(ctx context.Context, credential *asset.Credential) error {
	asset.NormalizeCredentialMetadata(credential)
	password := credential.Password
	privateKey := credential.PrivateKey
	passphrase := credential.Passphrase
	credential.Password = ""
	credential.PrivateKey = ""
	credential.Passphrase = ""

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(credential).Error; err != nil {
			return err
		}
		updates := make(map[string]any, 3)
		for _, field := range []struct {
			column    string
			scope     string
			plaintext string
		}{
			{column: "password", scope: "password", plaintext: password},
			{column: "private_key", scope: "private_key", plaintext: privateKey},
			{column: "passphrase", scope: "passphrase", plaintext: passphrase},
		} {
			if field.plaintext == "" {
				continue
			}
			encrypted, err := r.encryptEnvelopeV2(ctx, credential.ID, field.scope, field.plaintext)
			if err != nil {
				return fmt.Errorf("加密%s失败: %w", field.scope, err)
			}
			updates[field.column] = encrypted
			switch field.column {
			case "password":
				credential.Password = encrypted
			case "private_key":
				credential.PrivateKey = encrypted
			case "passphrase":
				credential.Passphrase = encrypted
			}
		}
		if len(updates) > 0 {
			if err := tx.Model(&asset.Credential{}).Where("id = ?", credential.ID).Updates(updates).Error; err != nil {
				return err
			}
		}
		return insertCredentialSecretVersion(tx, credential, credential.SecretChangedBy, false, false)
	})
	if err != nil {
		// 避免调用者在失败后误以为这些字段仍是可写明文。
		credential.Password = ""
		credential.PrivateKey = ""
		credential.Passphrase = ""
	}
	return err
}

// Update 更新凭证
func (r *credentialRepo) Update(ctx context.Context, credential *asset.Credential) error {
	asset.NormalizeCredentialMetadata(credential)
	updates := map[string]any{
		"name":             credential.Name,
		"protocol":         credential.Protocol,
		"type":             credential.Type,
		"category":         credential.Category,
		"target_type":      credential.TargetType,
		"auth_method":      credential.AuthMethod,
		"status":           credential.Status,
		"username":         credential.Username,
		"domain":           credential.Domain,
		"owner":            credential.Owner,
		"environment":      credential.Environment,
		"tags":             credential.Tags,
		"expires_at":       credential.ExpiresAt,
		"verify_status":    credential.VerifyStatus,
		"last_verified_at": credential.LastVerifiedAt,
		"description":      credential.Description,
	}

	secretChanged := false
	for _, field := range []struct {
		column  string
		scope   string
		value   string
		changed bool
	}{
		{column: "password", scope: "password", value: credential.Password, changed: credential.PasswordChanged},
		{column: "private_key", scope: "private_key", value: credential.PrivateKey, changed: credential.PrivateKeyChanged},
		{column: "passphrase", scope: "passphrase", value: credential.Passphrase, changed: credential.PassphraseChanged},
	} {
		if !field.changed {
			continue
		}
		secretChanged = true
		if field.value == "" {
			updates[field.column] = ""
			switch field.column {
			case "password":
				credential.Password = ""
			case "private_key":
				credential.PrivateKey = ""
			case "passphrase":
				credential.Passphrase = ""
			}
			continue
		}
		encrypted, err := r.encryptEnvelopeV2(ctx, credential.ID, field.scope, field.value)
		if err != nil {
			return fmt.Errorf("加密%s失败: %w", field.scope, err)
		}
		updates[field.column] = encrypted
		switch field.column {
		case "password":
			credential.Password = encrypted
		case "private_key":
			credential.PrivateKey = encrypted
		case "passphrase":
			credential.Passphrase = encrypted
		}
	}
	if secretChanged {
		updates["verify_status"] = asset.CredentialVerifyUnverified
		updates["last_verified_at"] = nil
		credential.VerifyStatus = asset.CredentialVerifyUnverified
		credential.LastVerifiedAt = nil
	} else {
		// 元数据更新既不需要版本快照，也不应开启一个额外事务；这条独立
		// 路径还保证永远不会把模型中已存在的密文重新写回或再次加密。
		return r.db.WithContext(ctx).Model(&asset.Credential{}).Where("id = ?", credential.ID).Updates(updates).Error
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if secretChanged && tx.Migrator().HasTable(&asset.CredentialSecretVersion{}) {
			var versionCount int64
			if err := tx.Model(&asset.CredentialSecretVersion{}).Where("credential_id = ?", credential.ID).Count(&versionCount).Error; err != nil {
				return err
			}
			if versionCount == 0 {
				var stored asset.Credential
				if err := tx.First(&stored, credential.ID).Error; err != nil {
					return err
				}
				if err := insertCredentialSecretVersion(tx, &stored, credential.SecretChangedBy, false, false); err != nil {
					return err
				}
			}
		}
		if err := tx.Model(&asset.Credential{}).Where("id = ?", credential.ID).Updates(updates).Error; err != nil {
			return err
		}
		if secretChanged {
			return insertCredentialSecretVersion(tx, credential, credential.SecretChangedBy, true, true)
		}
		return nil
	})
}

// Delete 删除凭证
func (r *credentialRepo) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var credential asset.Credential
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").
			Where("id = ?", id).Find(&credential).Error; err != nil {
			return err
		}
		bindings, err := (&credentialRepo{db: tx}).ListBindings(ctx, id)
		if err != nil {
			return err
		}
		if len(bindings) > 0 {
			return &asset.CredentialInUseError{Bindings: bindings}
		}
		return tx.Delete(&asset.Credential{}, id).Error
	})
}

// GetByID 根据ID获取凭证
func (r *credentialRepo) GetByID(ctx context.Context, id uint) (*asset.Credential, error) {
	var credential asset.Credential
	err := r.db.WithContext(ctx).First(&credential, id).Error
	if err != nil {
		return nil, err
	}
	asset.NormalizeCredentialMetadata(&credential)
	return &credential, nil
}

// GetByIDDecrypted 根据ID获取凭证（解密后的）
func (r *credentialRepo) GetByIDDecrypted(ctx context.Context, id uint) (*asset.Credential, error) {
	credential, err := r.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	// 所有实际取密路径都从这里经过。停用和过期因此具备立即撤销语义，
	// 而不是仅从下拉选项中隐藏。
	if err := asset.ValidateCredentialForBinding(credential, asset.CredentialOptionQuery{}); err != nil {
		return nil, err
	}

	// 解密敏感信息
	if credential.Password != "" {
		decrypted, err := r.decryptWithScope(ctx, id, "password", credential.Password)
		if err != nil {
			return nil, fmt.Errorf("解密密码失败: %w", err)
		}
		credential.Password = decrypted
	}

	if credential.PrivateKey != "" {
		decrypted, err := r.decryptWithScope(ctx, id, "private_key", credential.PrivateKey)
		if err != nil {
			return nil, fmt.Errorf("解密私钥失败: %w", err)
		}
		credential.PrivateKey = decrypted
	}

	if credential.Passphrase != "" {
		decrypted, err := r.decryptWithScope(ctx, id, "passphrase", credential.Passphrase)
		if err != nil {
			return nil, fmt.Errorf("解密私钥密码失败: %w", err)
		}
		credential.Passphrase = decrypted
	}

	return credential, nil
}

// List 列表查询
func (r *credentialRepo) List(ctx context.Context, filter asset.CredentialListQuery) ([]*asset.Credential, int64, error) {
	var credentials []*asset.Credential
	var total int64

	query := r.db.WithContext(ctx).Model(&asset.Credential{})

	if keyword := strings.TrimSpace(filter.Keyword); keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where("name LIKE ? OR username LIKE ? OR owner LIKE ? OR tags LIKE ?", like, like, like, like)
	}
	if value := strings.TrimSpace(filter.Category); value != "" {
		query = query.Where("category = ?", value)
	}
	if value := strings.TrimSpace(filter.TargetType); value != "" {
		query = query.Where("target_type = ?", value)
	}
	if value := strings.TrimSpace(filter.AuthMethod); value != "" {
		query = query.Where("auth_method = ?", value)
	}
	if value := strings.TrimSpace(filter.Status); value != "" {
		query = query.Where("status = ?", value)
	}
	if value := strings.TrimSpace(filter.Environment); value != "" {
		query = query.Where("environment = ?", value)
	}
	if value := strings.TrimSpace(filter.VerifyStatus); value != "" {
		query = query.Where("verify_status = ?", value)
	}

	err := query.Order("id DESC").Count(&total).Error
	if err != nil {
		return nil, 0, err
	}

	page, pageSize := filter.Page, filter.PageSize
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 200 {
		pageSize = 20
	}
	err = query.Offset((page - 1) * pageSize).Limit(pageSize).Find(&credentials).Error
	if err != nil {
		return nil, 0, err
	}

	for _, credential := range credentials {
		asset.NormalizeCredentialMetadata(credential)
	}
	return credentials, total, nil
}

// GetAll 获取所有凭证
func (r *credentialRepo) GetAll(ctx context.Context) ([]*asset.Credential, error) {
	var credentials []*asset.Credential
	err := r.db.WithContext(ctx).Order("id DESC").Find(&credentials).Error
	if err != nil {
		return nil, err
	}
	for _, credential := range credentials {
		asset.NormalizeCredentialMetadata(credential)
	}
	return credentials, nil
}

func (r *credentialRepo) ListBindings(ctx context.Context, credentialID uint) ([]*asset.CredentialBinding, error) {
	grouped, err := r.listBindings(ctx, []uint{credentialID})
	if err != nil {
		return nil, err
	}
	bindings := grouped[credentialID]
	if bindings == nil {
		bindings = make([]*asset.CredentialBinding, 0)
	}
	return bindings, nil
}

func (r *credentialRepo) GetUsageSummaries(ctx context.Context, credentialIDs []uint) (map[uint]*asset.CredentialUsageSummary, error) {
	result := make(map[uint]*asset.CredentialUsageSummary, len(credentialIDs))
	for _, id := range credentialIDs {
		result[id] = &asset.CredentialUsageSummary{}
	}
	bindings, err := r.listBindings(ctx, credentialIDs)
	if err != nil {
		return nil, err
	}
	for credentialID, items := range bindings {
		summary := result[credentialID]
		if summary == nil {
			summary = &asset.CredentialUsageSummary{}
			result[credentialID] = summary
		}
		seen := make(map[string]struct{}, len(items))
		for _, item := range items {
			key := fmt.Sprintf("%s:%d", item.ResourceType, item.ResourceID)
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			switch item.ResourceType {
			case "host":
				summary.Hosts++
			case "database_instance":
				summary.DatabaseInstances++
			case "runner_host":
				summary.RunnerHosts++
			case "secret_profile":
				summary.SecretProfiles++
			case "k8s_governance_scan":
				summary.KubernetesScans++
			case "file_backup_policy":
				summary.FileBackupPolicies++
			case "availability_monitor":
				summary.AvailabilityMonitors++
			case "network_device":
				summary.NetworkDevices++
			}
		}
		summary.Total = summary.Hosts + summary.DatabaseInstances + summary.RunnerHosts + summary.SecretProfiles + summary.KubernetesScans + summary.FileBackupPolicies + summary.AvailabilityMonitors + summary.NetworkDevices
	}
	return result, nil
}

func (r *credentialRepo) UpdateVerification(ctx context.Context, id uint, verifiedAt time.Time, status string) error {
	return r.db.WithContext(ctx).Model(&asset.Credential{}).Where("id = ?", id).Updates(map[string]any{
		"last_verified_at": verifiedAt,
		"verify_status":    status,
	}).Error
}

func (r *credentialRepo) CreateAuditEvent(ctx context.Context, event *asset.CredentialAuditEvent) error {
	if event == nil || !r.db.Migrator().HasTable(&asset.CredentialAuditEvent{}) {
		return nil
	}
	return r.db.WithContext(ctx).Create(event).Error
}

func (r *credentialRepo) ListSecretVersions(ctx context.Context, credentialID uint) ([]*asset.CredentialSecretVersion, error) {
	if !r.db.Migrator().HasTable(&asset.CredentialSecretVersion{}) {
		return []*asset.CredentialSecretVersion{}, nil
	}
	var items []*asset.CredentialSecretVersion
	if err := r.db.WithContext(ctx).Where("credential_id = ?", credentialID).Order("version DESC").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *credentialRepo) ListAuditEvents(ctx context.Context, credentialID uint, limit int) ([]*asset.CredentialAuditEvent, error) {
	if !r.db.Migrator().HasTable(&asset.CredentialAuditEvent{}) {
		return []*asset.CredentialAuditEvent{}, nil
	}
	if limit < 1 || limit > 200 {
		limit = 50
	}
	var items []*asset.CredentialAuditEvent
	if err := r.db.WithContext(ctx).Where("credential_id = ?", credentialID).Order("id DESC").Limit(limit).Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *credentialRepo) listBindings(ctx context.Context, credentialIDs []uint) (map[uint][]*asset.CredentialBinding, error) {
	result := make(map[uint][]*asset.CredentialBinding, len(credentialIDs))
	if len(credentialIDs) == 0 {
		return result, nil
	}
	requested := make(map[uint]struct{}, len(credentialIDs))
	seen := make(map[uint]map[string]struct{}, len(credentialIDs))
	for _, id := range credentialIDs {
		if id == 0 {
			continue
		}
		requested[id] = struct{}{}
		result[id] = make([]*asset.CredentialBinding, 0)
		seen[id] = make(map[string]struct{})
	}
	appendBinding := func(credentialID uint, binding *asset.CredentialBinding) {
		if binding == nil {
			return
		}
		if _, ok := requested[credentialID]; !ok {
			return
		}
		key := fmt.Sprintf("%s:%d:%s", binding.ResourceType, binding.ResourceID, binding.Purpose)
		if _, exists := seen[credentialID][key]; exists {
			return
		}
		seen[credentialID][key] = struct{}{}
		result[credentialID] = append(result[credentialID], binding)
	}

	if r.db.Migrator().HasTable(&asset.NetworkDevice{}) {
		var rows []asset.NetworkDevice
		if err := r.db.WithContext(ctx).Select("id", "name", "device_type", "credential_id").
			Where("credential_id IN ?", credentialIDs).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			appendBinding(row.CredentialID, &asset.CredentialBinding{
				ResourceType: "network_device", ResourceID: row.ID, ResourceName: row.Name,
				Purpose: asset.NetworkDeviceCredentialPurpose, TargetType: row.DeviceType, Status: "active",
			})
		}
	}

	for _, source := range []struct{ table, purpose, target string }{
		{(asset.NetworkDeviceMonitor{}).TableName(), asset.NetworkDeviceSNMPPurpose, "snmp"},
		{(asset.NetworkDeviceVPN{}).TableName(), asset.NetworkDeviceVPNPurpose, "firewall"},
	} {
		if !r.db.Migrator().HasTable(source.table) {
			continue
		}
		var rows []struct {
			ID           uint
			Name         string
			CredentialID uint
			Enabled      bool
		}
		err := r.db.WithContext(ctx).Table(source.table+" AS monitor").
			Select("d.id, d.name, monitor.credential_id, monitor.enabled").
			Joins("JOIN asset_network_devices d ON d.id = monitor.device_id").
			Where("monitor.credential_id IN ?", credentialIDs).Scan(&rows).Error
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			status := "inactive"
			if row.Enabled {
				status = "active"
			}
			appendBinding(row.CredentialID, &asset.CredentialBinding{
				ResourceType: "network_device", ResourceID: row.ID, ResourceName: row.Name,
				Purpose: source.purpose, TargetType: source.target, Status: status,
			})
		}
	}

	if r.db.Migrator().HasTable("hosts") {
		var rows []struct {
			ID                     uint
			Name                   string
			OSType                 string
			CredentialID           uint
			ManagementCredentialID uint
			WinRMCredentialID      uint `gorm:"column:winrm_credential_id"`
			DesktopEnabled         bool
			DesktopCredentialID    uint
		}
		err := r.db.WithContext(ctx).Table("hosts").
			Select("id, name, os_type, credential_id, management_credential_id, winrm_credential_id, desktop_enabled, desktop_credential_id").
			Where("deleted_at IS NULL AND (credential_id IN ? OR management_credential_id IN ? OR winrm_credential_id IN ? OR desktop_credential_id IN ?)",
				credentialIDs, credentialIDs, credentialIDs, credentialIDs).
			Find(&rows).Error
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			targetType := strings.ToLower(strings.TrimSpace(row.OSType))
			if targetType != "windows" {
				targetType = "linux"
			}
			for _, credentialID := range []uint{row.CredentialID, row.ManagementCredentialID, row.WinRMCredentialID} {
				appendBinding(credentialID, &asset.CredentialBinding{ResourceType: "host", ResourceID: row.ID, ResourceName: row.Name, Purpose: "host.management", TargetType: targetType, Status: "active"})
			}
			if row.DesktopCredentialID > 0 {
				status := "inactive"
				if row.DesktopEnabled {
					status = "active"
				}
				appendBinding(row.DesktopCredentialID, &asset.CredentialBinding{ResourceType: "host", ResourceID: row.ID, ResourceName: row.Name, Purpose: "host.desktop", TargetType: "windows", Status: status})
			}
		}
	}

	if r.db.Migrator().HasTable("database_instances") {
		var rows []struct {
			ID           uint
			Name         string
			DBType       string
			Status       string
			CredentialID uint
		}
		if err := r.db.WithContext(ctx).Table("database_instances").Select("id, name, db_type, status, credential_id").Where("deleted_at IS NULL AND credential_id IN ?", credentialIDs).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			appendBinding(row.CredentialID, &asset.CredentialBinding{ResourceType: "database_instance", ResourceID: row.ID, ResourceName: row.Name, Purpose: "database.connection", TargetType: row.DBType, Status: row.Status})
		}
	}

	if r.db.Migrator().HasTable("database_runner_hosts") {
		var rows []struct {
			ID           uint
			Name         string
			RunnerType   string
			Status       string
			CredentialID uint
		}
		if err := r.db.WithContext(ctx).Table("database_runner_hosts").Select("id, name, runner_type, status, credential_id").Where("deleted_at IS NULL AND credential_id IN ?", credentialIDs).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			appendBinding(row.CredentialID, &asset.CredentialBinding{ResourceType: "runner_host", ResourceID: row.ID, ResourceName: row.Name, Purpose: "runner.execution", TargetType: "linux", Status: row.Status})
		}
	}

	if r.db.Migrator().HasTable("database_secret_profiles") {
		var rows []struct {
			ID           uint
			Name         string
			SecretType   string
			Status       string
			CredentialID uint
		}
		if err := r.db.WithContext(ctx).Table("database_secret_profiles").Select("id, name, secret_type, status, credential_id").Where("deleted_at IS NULL AND credential_id IN ?", credentialIDs).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			appendBinding(row.CredentialID, &asset.CredentialBinding{ResourceType: "secret_profile", ResourceID: row.ID, ResourceName: row.Name, Purpose: "backup.secret", TargetType: row.SecretType, Status: row.Status})
		}
	}

	// Kubernetes 治理扫描是历史上直接持有 credential_id 的消费者。
	// 该表来自可选插件且没有 deleted_at，因此逐列探测后再查询，保证未安装
	// 插件或旧版本部署仍可正常启动。按 cluster_id 聚合可避免同一集群的多次
	// 扫描把使用计数放大。
	if r.db.Migrator().HasTable("k8s_entry_governance_scans") &&
		r.db.Migrator().HasColumn("k8s_entry_governance_scans", "credential_id") &&
		r.db.Migrator().HasColumn("k8s_entry_governance_scans", "cluster_id") &&
		r.db.Migrator().HasColumn("k8s_entry_governance_scans", "scan_id") &&
		r.db.Migrator().HasColumn("k8s_entry_governance_scans", "state") {
		var rows []struct {
			ScanID       string
			ClusterID    uint
			State        string
			CredentialID uint
		}
		if err := r.db.WithContext(ctx).Table("k8s_entry_governance_scans").
			Select("scan_id, cluster_id, state, credential_id").
			Where("credential_id IN ?", credentialIDs).
			Order("cluster_id ASC, scan_id DESC").
			Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			resourceName := fmt.Sprintf("K8s 集群 #%d", row.ClusterID)
			if row.ClusterID == 0 {
				resourceName = "治理扫描 " + row.ScanID
			}
			status := strings.TrimSpace(row.State)
			if status == "" {
				status = "active"
			}
			appendBinding(row.CredentialID, &asset.CredentialBinding{
				ResourceType: "k8s_governance_scan",
				ResourceID:   row.ClusterID,
				ResourceName: resourceName,
				Purpose:      "kubernetes.governance.scan",
				TargetType:   "kubernetes",
				Status:       status,
			})
		}
	}

	// 文件备份插件的直接 SSH 模式把 credentialId 保存在 JSON 中，而不是独立列。
	// 将这种历史引用纳入详情和删除保护；引用资产主机的模式由 hosts 表负责保护。
	if r.db.Migrator().HasTable("file_backup_policies") &&
		r.db.Migrator().HasColumn("file_backup_policies", "source_config_json") {
		var rows []struct {
			ID               uint
			Name             string
			Enabled          bool
			SourceType       string
			SourceConfigJSON string
		}
		if err := r.db.WithContext(ctx).Table("file_backup_policies").
			Select("id, name, enabled, source_type, source_config_json").
			Where("source_config_json IS NOT NULL AND source_config_json <> ''").
			Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			var source struct {
				CredentialID uint `json:"credentialId"`
			}
			if json.Unmarshal([]byte(row.SourceConfigJSON), &source) != nil || source.CredentialID == 0 {
				continue
			}
			status := "disabled"
			if row.Enabled {
				status = "active"
			}
			appendBinding(source.CredentialID, &asset.CredentialBinding{
				ResourceType: "file_backup_policy",
				ResourceID:   row.ID,
				ResourceName: row.Name,
				Purpose:      "backup.source",
				TargetType:   "linux",
				Status:       status,
			})
		}
	}

	if r.db.Migrator().HasTable("availability_monitors") {
		var rows []struct {
			ID                uint
			Type              string
			Name              string
			CredentialID      uint
			ProxyCredentialID uint
			Enabled           bool
		}
		if err := r.db.WithContext(ctx).Table("availability_monitors").Select("id,name,type,credential_id,enabled,CAST(JSON_UNQUOTE(JSON_EXTRACT(options, '$.proxyCredentialId')) AS UNSIGNED) AS proxy_credential_id").Where("deleted_at IS NULL AND (credential_id IN ? OR JSON_EXTRACT(options, '$.proxyCredentialId') IN ?)", credentialIDs, credentialIDs).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			status := "disabled"
			if row.Enabled {
				status = "active"
			}
			appendBinding(row.CredentialID, &asset.CredentialBinding{ResourceType: "availability_monitor", ResourceID: row.ID, ResourceName: row.Name, Purpose: "monitor.availability", TargetType: row.Type, Status: status})
			appendBinding(row.ProxyCredentialID, &asset.CredentialBinding{ResourceType: "availability_monitor", ResourceID: row.ID, ResourceName: row.Name, Purpose: "monitor.availability.proxy", TargetType: "proxy", Status: status})
		}
	}
	if r.db.Migrator().HasTable(&asset.CredentialBindingRecord{}) {
		var rows []*asset.CredentialBindingRecord
		if err := r.db.WithContext(ctx).Where("credential_id IN ? AND status <> ?", credentialIDs, "deleted").Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			appendBinding(row.CredentialID, &asset.CredentialBinding{
				ResourceType: row.ResourceType,
				ResourceID:   row.ResourceID,
				ResourceName: fmt.Sprintf("%s #%d", row.ResourceType, row.ResourceID),
				Purpose:      row.Purpose,
				TargetType:   row.TargetType,
				Status:       row.Status,
			})
		}
	}
	return result, nil
}

// cloudAccountRepo 云平台账号仓库
type cloudAccountRepo struct {
	db *gorm.DB
}

// NewCloudAccountRepo 创建云平台账号仓库
func NewCloudAccountRepo(db *gorm.DB) asset.CloudAccountRepo {
	return &cloudAccountRepo{db: db}
}

// Create 创建云平台账号
func (r *cloudAccountRepo) Create(ctx context.Context, account *asset.CloudAccount) error {
	if account == nil {
		return nil
	}
	rawSecret := account.SecretKey
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		account.SecretKey = ""
		if err := tx.Create(account).Error; err != nil {
			return err
		}
		if rawSecret == "" {
			return nil
		}
		encrypted, err := EncryptCompatibleResourceSecret(ctx, tx, CloudAccountSecretKeyScope, account.ID, rawSecret)
		if err != nil {
			return err
		}
		return tx.Model(account).UpdateColumn("secret_key", encrypted).Error
	})
	account.SecretKey = rawSecret
	return err
}

// Update 更新云平台账号
func (r *cloudAccountRepo) Update(ctx context.Context, account *asset.CloudAccount) error {
	if account == nil {
		return nil
	}
	rawSecret := account.SecretKey
	if rawSecret != "" && !strings.HasPrefix(rawSecret, resourceSecretEnvelopeMarker) {
		encrypted, err := EncryptCompatibleResourceSecret(ctx, r.db, CloudAccountSecretKeyScope, account.ID, rawSecret)
		if err != nil {
			return err
		}
		account.SecretKey = encrypted
	}
	err := r.db.WithContext(ctx).Save(account).Error
	account.SecretKey = rawSecret
	return err
}

// Delete 删除云平台账号
func (r *cloudAccountRepo) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&asset.CloudAccount{}, id).Error
}

// GetByID 根据ID获取云平台账号
func (r *cloudAccountRepo) GetByID(ctx context.Context, id uint) (*asset.CloudAccount, error) {
	var account asset.CloudAccount
	err := r.db.WithContext(ctx).First(&account, id).Error
	if err != nil {
		return nil, err
	}
	if account.SecretKey != "" {
		plain, decErr := ReadCompatibleResourceSecret(ctx, r.db, CloudAccountSecretKeyScope, account.ID, account.SecretKey)
		if decErr != nil {
			return nil, decErr
		}
		account.SecretKey = plain
	}
	return &account, nil
}

// List 列表查询
func (r *cloudAccountRepo) List(ctx context.Context, page, pageSize int) ([]*asset.CloudAccount, int64, error) {
	var accounts []*asset.CloudAccount
	var total int64

	query := r.db.WithContext(ctx).Model(&asset.CloudAccount{})

	err := query.Order("id DESC").Count(&total).Error
	if err != nil {
		return nil, 0, err
	}

	err = query.Offset((page - 1) * pageSize).Limit(pageSize).Find(&accounts).Error
	if err != nil {
		return nil, 0, err
	}
	for _, acc := range accounts {
		if acc != nil && acc.SecretKey != "" {
			plain, decErr := ReadCompatibleResourceSecret(ctx, r.db, CloudAccountSecretKeyScope, acc.ID, acc.SecretKey)
			if decErr != nil {
				return nil, 0, decErr
			}
			acc.SecretKey = plain
		}
	}

	return accounts, total, nil
}

// GetAll 获取所有启用的云平台账号
func (r *cloudAccountRepo) GetAll(ctx context.Context) ([]*asset.CloudAccount, error) {
	var accounts []*asset.CloudAccount
	err := r.db.WithContext(ctx).Order("id DESC").Find(&accounts).Error
	if err != nil {
		return nil, err
	}
	for _, acc := range accounts {
		if acc != nil && acc.SecretKey != "" {
			plain, decErr := ReadCompatibleResourceSecret(ctx, r.db, CloudAccountSecretKeyScope, acc.ID, acc.SecretKey)
			if decErr != nil {
				return nil, decErr
			}
			acc.SecretKey = plain
		}
	}
	return accounts, nil
}

type virtualizationPlatformRepo struct {
	db *gorm.DB
}

func NewVirtualizationPlatformRepo(db *gorm.DB) asset.VirtualizationPlatformRepo {
	return &virtualizationPlatformRepo{db: db}
}

func (r *virtualizationPlatformRepo) Create(ctx context.Context, platform *asset.VirtualizationPlatform) error {
	return r.db.WithContext(ctx).Create(platform).Error
}

func (r *virtualizationPlatformRepo) Update(ctx context.Context, platform *asset.VirtualizationPlatform) error {
	return r.db.WithContext(ctx).Save(platform).Error
}

func (r *virtualizationPlatformRepo) Delete(ctx context.Context, id uint) error {
	return r.db.WithContext(ctx).Delete(&asset.VirtualizationPlatform{}, id).Error
}

func (r *virtualizationPlatformRepo) GetByID(ctx context.Context, id uint) (*asset.VirtualizationPlatform, error) {
	var item asset.VirtualizationPlatform
	if err := r.db.WithContext(ctx).First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *virtualizationPlatformRepo) List(ctx context.Context, page, pageSize int, keyword string) ([]*asset.VirtualizationPlatform, int64, error) {
	var (
		items []*asset.VirtualizationPlatform
		total int64
	)

	query := r.db.WithContext(ctx).Model(&asset.VirtualizationPlatform{})
	if kw := strings.TrimSpace(keyword); kw != "" {
		like := "%" + kw + "%"
		query = query.Where("name LIKE ? OR endpoint LIKE ? OR provider LIKE ?", like, like, like)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := query.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (r *virtualizationPlatformRepo) ListEnabled(ctx context.Context) ([]*asset.VirtualizationPlatform, error) {
	var items []*asset.VirtualizationPlatform
	if err := r.db.WithContext(ctx).
		Where("status = ?", "enabled").
		Order("id ASC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

type virtualizationClusterRepo struct {
	db *gorm.DB
}

func NewVirtualizationClusterRepo(db *gorm.DB) asset.VirtualizationClusterRepo {
	return &virtualizationClusterRepo{db: db}
}

func (r *virtualizationClusterRepo) UpsertBatch(ctx context.Context, items []*asset.VirtualizationCluster) error {
	if len(items) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "platform_id"}, {Name: "external_id"}},
			DoUpdates: clause.AssignmentColumns([]string{
				"name",
				"datacenter",
				"host_count",
				"guest_count",
				"status",
				"last_collected_at",
				"raw_payload_digest",
				"updated_at",
				"deleted_at",
			}),
		}).
		Create(&items).Error
}

func (r *virtualizationClusterRepo) GetByID(ctx context.Context, id uint) (*asset.VirtualizationCluster, error) {
	var item asset.VirtualizationCluster
	if err := r.db.WithContext(ctx).First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *virtualizationClusterRepo) ListByPlatformID(ctx context.Context, platformID uint) ([]*asset.VirtualizationCluster, error) {
	var items []*asset.VirtualizationCluster
	if err := r.db.WithContext(ctx).
		Where("platform_id = ?", platformID).
		Order("id DESC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

type virtualizationHostRepo struct {
	db *gorm.DB
}

func NewVirtualizationHostRepo(db *gorm.DB) asset.VirtualizationHostRepo {
	return &virtualizationHostRepo{db: db}
}

func (r *virtualizationHostRepo) UpsertBatch(ctx context.Context, items []*asset.VirtualizationHost) error {
	if len(items) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "platform_id"}, {Name: "external_id"}},
			DoUpdates: clause.AssignmentColumns([]string{
				"cluster_id",
				"name",
				"management_ip",
				"cpu_model",
				"cpu_cores",
				"memory_total_mb",
				"memory_used_mb",
				"guest_count",
				"status",
				"last_collected_at",
				"updated_at",
				"deleted_at",
			}),
		}).
		Create(&items).Error
}

func (r *virtualizationHostRepo) UpdateAssetBinding(ctx context.Context, id, assetHostID uint, bindingType string, confidence int, boundAt *time.Time) error {
	updates := map[string]any{
		"asset_host_id":            assetHostID,
		"asset_binding_type":       strings.TrimSpace(bindingType),
		"asset_binding_confidence": confidence,
		"asset_bound_at":           boundAt,
	}
	return r.db.WithContext(ctx).Model(&asset.VirtualizationHost{}).Where("id = ?", id).Updates(updates).Error
}

func (r *virtualizationHostRepo) GetByID(ctx context.Context, id uint) (*asset.VirtualizationHost, error) {
	var item asset.VirtualizationHost
	if err := r.db.WithContext(ctx).First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *virtualizationHostRepo) ListByPlatformID(ctx context.Context, platformID uint) ([]*asset.VirtualizationHost, error) {
	var items []*asset.VirtualizationHost
	if err := r.db.WithContext(ctx).
		Where("platform_id = ?", platformID).
		Order("id DESC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

type virtualizationGuestRepo struct {
	db *gorm.DB
}

func NewVirtualizationGuestRepo(db *gorm.DB) asset.VirtualizationGuestRepo {
	return &virtualizationGuestRepo{db: db}
}

func (r *virtualizationGuestRepo) UpsertBatch(ctx context.Context, items []*asset.VirtualizationGuest) error {
	if len(items) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "platform_id"}, {Name: "external_id"}},
			DoUpdates: clause.AssignmentColumns([]string{
				"cluster_id",
				"host_id",
				"name",
				"os_type",
				"power_state",
				"cpu_count",
				"memory_mb",
				"primary_ip",
				"tools_status",
				"binding_status",
				"last_collected_at",
				"updated_at",
				"deleted_at",
			}),
		}).
		Create(&items).Error
}

func (r *virtualizationGuestRepo) GetByID(ctx context.Context, id uint) (*asset.VirtualizationGuest, error) {
	var item asset.VirtualizationGuest
	if err := r.db.WithContext(ctx).First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *virtualizationGuestRepo) List(ctx context.Context, req *asset.VirtualizationGuestListRequest) ([]*asset.VirtualizationGuest, int64, error) {
	var (
		items []*asset.VirtualizationGuest
		total int64
	)

	query := r.db.WithContext(ctx).Model(&asset.VirtualizationGuest{})

	if req != nil {
		if req.PlatformID > 0 {
			query = query.Where("platform_id = ?", req.PlatformID)
		}
		if req.ClusterID > 0 {
			query = query.Where("cluster_id = ?", req.ClusterID)
		}
		if state := strings.TrimSpace(req.PowerState); state != "" {
			query = query.Where("power_state = ?", state)
		}
		switch strings.TrimSpace(req.Bound) {
		case "bound":
			query = query.Where("binding_status = ?", "bound")
		case "unbound":
			query = query.Where("binding_status <> ?", "bound")
		}
		if kw := strings.TrimSpace(req.Keyword); kw != "" {
			like := "%" + kw + "%"
			query = query.Where("name LIKE ? OR external_id LIKE ? OR primary_ip LIKE ?", like, like, like)
		}
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	page := 1
	pageSize := 10
	if req != nil {
		if req.Page > 0 {
			page = req.Page
		}
		if req.PageSize > 0 {
			pageSize = req.PageSize
		}
	}

	if err := query.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (r *virtualizationGuestRepo) ListByPlatformID(ctx context.Context, platformID uint) ([]*asset.VirtualizationGuest, error) {
	var items []*asset.VirtualizationGuest
	if err := r.db.WithContext(ctx).
		Where("platform_id = ?", platformID).
		Order("id DESC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

type virtualizationGuestBindingRepo struct {
	db *gorm.DB
}

func NewVirtualizationGuestBindingRepo(db *gorm.DB) asset.VirtualizationGuestBindingRepo {
	return &virtualizationGuestBindingRepo{db: db}
}

func (r *virtualizationGuestBindingRepo) Create(ctx context.Context, binding *asset.VirtualizationGuestBinding) error {
	return r.db.WithContext(ctx).Create(binding).Error
}

func (r *virtualizationGuestBindingRepo) Update(ctx context.Context, binding *asset.VirtualizationGuestBinding) error {
	return r.db.WithContext(ctx).Save(binding).Error
}

func (r *virtualizationGuestBindingRepo) GetActiveByGuestID(ctx context.Context, guestID uint) (*asset.VirtualizationGuestBinding, error) {
	var binding asset.VirtualizationGuestBinding
	if err := r.db.WithContext(ctx).
		Where("guest_id = ? AND status = ?", guestID, "active").
		First(&binding).Error; err != nil {
		return nil, err
	}
	return &binding, nil
}

func (r *virtualizationGuestBindingRepo) GetByGuestID(ctx context.Context, guestID uint) (*asset.VirtualizationGuestBinding, error) {
	var binding asset.VirtualizationGuestBinding
	if err := r.db.WithContext(ctx).
		Where("guest_id = ?", guestID).
		Order("id DESC").
		First(&binding).Error; err != nil {
		return nil, err
	}
	return &binding, nil
}

type virtualizationSyncJobRepo struct {
	db *gorm.DB
}

func NewVirtualizationSyncJobRepo(db *gorm.DB) asset.VirtualizationSyncJobRepo {
	return &virtualizationSyncJobRepo{db: db}
}

func (r *virtualizationSyncJobRepo) Create(ctx context.Context, job *asset.VirtualizationSyncJob) error {
	return r.db.WithContext(ctx).Create(job).Error
}

func (r *virtualizationSyncJobRepo) Update(ctx context.Context, job *asset.VirtualizationSyncJob) error {
	return r.db.WithContext(ctx).Save(job).Error
}

func (r *virtualizationSyncJobRepo) ListByPlatformID(ctx context.Context, platformID uint, page, pageSize int) ([]*asset.VirtualizationSyncJob, int64, error) {
	var (
		items []*asset.VirtualizationSyncJob
		total int64
	)
	query := r.db.WithContext(ctx).Model(&asset.VirtualizationSyncJob{}).Where("platform_id = ?", platformID)

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := query.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

type virtualizationPlatformMetricRepo struct {
	db *gorm.DB
}

func NewVirtualizationPlatformMetricRepo(db *gorm.DB) asset.VirtualizationPlatformMetricRepo {
	return &virtualizationPlatformMetricRepo{db: db}
}

func (r *virtualizationPlatformMetricRepo) Create(ctx context.Context, item *asset.VirtualizationPlatformMetric) error {
	return r.db.WithContext(ctx).Create(item).Error
}

func (r *virtualizationPlatformMetricRepo) ListByPlatformID(ctx context.Context, platformID uint, start, end time.Time) ([]*asset.VirtualizationPlatformMetric, error) {
	var items []*asset.VirtualizationPlatformMetric
	query := r.db.WithContext(ctx).
		Where("platform_id = ?", platformID).
		Where("collected_at >= ?", start).
		Where("collected_at <= ?", end).
		Order("collected_at ASC")
	if err := query.Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

type virtualizationClusterMetricRepo struct {
	db *gorm.DB
}

func NewVirtualizationClusterMetricRepo(db *gorm.DB) asset.VirtualizationClusterMetricRepo {
	return &virtualizationClusterMetricRepo{db: db}
}

func (r *virtualizationClusterMetricRepo) CreateBatch(ctx context.Context, items []*asset.VirtualizationClusterMetric) error {
	if len(items) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Create(&items).Error
}

func (r *virtualizationClusterMetricRepo) ListByClusterID(ctx context.Context, clusterID uint, start, end time.Time) ([]*asset.VirtualizationClusterMetric, error) {
	var items []*asset.VirtualizationClusterMetric
	query := r.db.WithContext(ctx).
		Where("cluster_id = ?", clusterID).
		Where("collected_at >= ?", start).
		Where("collected_at <= ?", end).
		Order("collected_at ASC")
	if err := query.Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

type virtualizationActionLogRepo struct {
	db *gorm.DB
}

func NewVirtualizationActionLogRepo(db *gorm.DB) asset.VirtualizationActionLogRepo {
	return &virtualizationActionLogRepo{db: db}
}

func (r *virtualizationActionLogRepo) Create(ctx context.Context, item *asset.VirtualizationActionLog) error {
	return r.db.WithContext(ctx).Create(item).Error
}

func (r *virtualizationActionLogRepo) Update(ctx context.Context, item *asset.VirtualizationActionLog) error {
	return r.db.WithContext(ctx).Save(item).Error
}

func (r *virtualizationActionLogRepo) List(ctx context.Context, req *asset.VirtualizationActionLogListRequest) ([]*asset.VirtualizationActionLog, int64, error) {
	var (
		items []*asset.VirtualizationActionLog
		total int64
	)

	query := r.db.WithContext(ctx).Model(&asset.VirtualizationActionLog{})
	if req != nil {
		if req.PlatformID > 0 {
			query = query.Where("platform_id = ?", req.PlatformID)
		}
		if req.GuestID > 0 {
			query = query.Where("guest_id = ?", req.GuestID)
		}
		if action := strings.TrimSpace(req.Action); action != "" {
			query = query.Where("action = ?", action)
		}
		if status := strings.TrimSpace(req.Status); status != "" {
			query = query.Where("status = ?", status)
		}
		if kw := strings.TrimSpace(req.Keyword); kw != "" {
			like := "%" + kw + "%"
			query = query.Where("target_name LIKE ? OR operator_name LIKE ? OR reason LIKE ? OR result_message LIKE ?", like, like, like, like)
		}
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	page := 1
	pageSize := 10
	if req != nil {
		if req.Page > 0 {
			page = req.Page
		}
		if req.PageSize > 0 {
			pageSize = req.PageSize
		}
	}

	if err := query.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

const (
	virtualizationOnboardConflictPolicyKey  = "virtualization_onboard_conflict_policy"
	virtualizationWriteOperationsEnabledKey = "virtualization_write_operations_enabled"
)

type sysConfigRecord struct {
	ID    uint   `gorm:"primaryKey"`
	Key   string `gorm:"column:key"`
	Value string `gorm:"column:value"`
}

func (sysConfigRecord) TableName() string {
	return "sys_config"
}

type virtualizationPolicyRepo struct {
	db *gorm.DB
}

func NewVirtualizationPolicyRepo(db *gorm.DB) asset.VirtualizationPolicyRepo {
	return &virtualizationPolicyRepo{db: db}
}

func (r *virtualizationPolicyRepo) GetOnboardConflictPolicy(ctx context.Context) (string, error) {
	var item sysConfigRecord
	if err := r.db.WithContext(ctx).
		Where("`key` = ?", virtualizationOnboardConflictPolicyKey).
		First(&item).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return asset.VirtualizationOnboardPolicyStrict, nil
		}
		return "", err
	}

	policy := strings.TrimSpace(item.Value)
	if policy == "" {
		return asset.VirtualizationOnboardPolicyStrict, nil
	}
	return policy, nil
}

func (r *virtualizationPolicyRepo) SaveOnboardConflictPolicy(ctx context.Context, policy string) error {
	policy = strings.TrimSpace(policy)
	if policy == "" {
		policy = asset.VirtualizationOnboardPolicyStrict
	}

	var item sysConfigRecord
	err := r.db.WithContext(ctx).
		Where("`key` = ?", virtualizationOnboardConflictPolicyKey).
		First(&item).Error
	if err == nil {
		item.Value = policy
		return r.db.WithContext(ctx).Model(&sysConfigRecord{}).Where("id = ?", item.ID).Updates(map[string]any{
			"value": policy,
		}).Error
	}
	if err != gorm.ErrRecordNotFound {
		return err
	}

	return r.db.WithContext(ctx).Create(&sysConfigRecord{
		Key:   virtualizationOnboardConflictPolicyKey,
		Value: policy,
	}).Error
}

func (r *virtualizationPolicyRepo) GetWriteOperationsEnabled(ctx context.Context) (bool, error) {
	var item sysConfigRecord
	if err := r.db.WithContext(ctx).
		Where("`key` = ?", virtualizationWriteOperationsEnabledKey).
		First(&item).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return false, nil
		}
		return false, err
	}

	value := strings.TrimSpace(strings.ToLower(item.Value))
	switch value {
	case "1", "true", "yes", "on":
		return true, nil
	default:
		return false, nil
	}
}

func (r *virtualizationPolicyRepo) SaveWriteOperationsEnabled(ctx context.Context, enabled bool) error {
	value := "0"
	if enabled {
		value = "1"
	}

	var item sysConfigRecord
	err := r.db.WithContext(ctx).
		Where("`key` = ?", virtualizationWriteOperationsEnabledKey).
		First(&item).Error
	if err == nil {
		item.Value = value
		return r.db.WithContext(ctx).Model(&sysConfigRecord{}).Where("id = ?", item.ID).Updates(map[string]any{
			"value": value,
		}).Error
	}
	if err != gorm.ErrRecordNotFound {
		return err
	}

	return r.db.WithContext(ctx).Create(&sysConfigRecord{
		Key:   virtualizationWriteOperationsEnabledKey,
		Value: value,
	}).Error
}
