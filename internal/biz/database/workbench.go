package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

const (
	DatabaseWorkbenchSectionBackup     = "backup"
	DatabaseWorkbenchSectionRestore    = "restore"
	DatabaseWorkbenchSectionAudit      = "audit"
	DatabaseWorkbenchSectionInspection = "inspection"
	DatabaseWorkbenchSectionCapacity   = "capacity"
	DatabaseWorkbenchSectionTopology   = "topology"
)

type DatabaseWorkbenchRequest struct {
	EffectivePermissions uint            `json:"-"`
	SectionAccess        map[string]bool `json:"-"`
}

type DatabaseWorkbenchInstanceVO struct {
	ID              uint   `json:"id"`
	Name            string `json:"name"`
	DBType          string `json:"dbType"`
	DBTypeText      string `json:"dbTypeText"`
	Engine          string `json:"engine"`
	Version         string `json:"version"`
	Host            string `json:"host"`
	Port            int    `json:"port"`
	Endpoint        string `json:"endpoint"`
	DefaultDatabase string `json:"defaultDatabase"`
	TLSEnabled      bool   `json:"tlsEnabled"`
	Status          string `json:"status"`
	StatusText      string `json:"statusText"`
	Environment     string `json:"environment"`
	BusinessSystem  string `json:"businessSystem"`
	Owner           string `json:"owner"`
	Tags            string `json:"tags"`
	Remark          string `json:"remark"`
	CreatedAt       string `json:"createdAt"`
	UpdatedAt       string `json:"updatedAt"`
}

type DatabaseWorkbenchFreshnessItemVO struct {
	Status     string `json:"status"`
	StatusText string `json:"statusText"`
	ObservedAt string `json:"observedAt,omitempty"`
	AgeSeconds int64  `json:"ageSeconds"`
}

type DatabaseWorkbenchFreshnessVO struct {
	ConnectionTest *DatabaseWorkbenchFreshnessItemVO `json:"connectionTest"`
	MetadataSync   *DatabaseWorkbenchFreshnessItemVO `json:"metadataSync"`
	Capacity       *DatabaseWorkbenchFreshnessItemVO `json:"capacity"`
	Replication    *DatabaseWorkbenchFreshnessItemVO `json:"replication"`
}

type DatabaseWorkbenchPermissionCapabilitiesVO struct {
	View           bool `json:"view"`
	Query          bool `json:"query"`
	Export         bool `json:"export"`
	Write          bool `json:"write"`
	Backup         bool `json:"backup"`
	Restore        bool `json:"restore"`
	Diagnosis      bool `json:"diagnosis"`
	Topology       bool `json:"topology"`
	Manage         bool `json:"manage"`
	QueryUnlimited bool `json:"queryUnlimited"`
	WriteExplain   bool `json:"writeExplain"`
	DDL            bool `json:"ddl"`
}

type DatabaseWorkbenchBackupRecordVO struct {
	ID                uint   `json:"id"`
	Status            string `json:"status"`
	StatusText        string `json:"statusText"`
	BackupType        string `json:"backupType"`
	BackupTypeText    string `json:"backupTypeText"`
	BackupMethod      string `json:"backupMethod"`
	BackupMethodText  string `json:"backupMethodText"`
	FileSize          int64  `json:"fileSize"`
	FileSizeText      string `json:"fileSizeText"`
	VerifyStatus      string `json:"verifyStatus"`
	VerifyStatusText  string `json:"verifyStatusText"`
	RestoreTestStatus string `json:"restoreTestStatus"`
	RestoreTestedAt   string `json:"restoreTestedAt,omitempty"`
	StartedAt         string `json:"startedAt,omitempty"`
	FinishedAt        string `json:"finishedAt,omitempty"`
	CreatedAt         string `json:"createdAt"`
}

type DatabaseWorkbenchBackupSummaryVO struct {
	TaskCount        int64                            `json:"taskCount"`
	EnabledTaskCount int64                            `json:"enabledTaskCount"`
	LatestRecord     *DatabaseWorkbenchBackupRecordVO `json:"latestRecord,omitempty"`
}

type DatabaseWorkbenchRestoreSummaryVO struct {
	ID              uint   `json:"id"`
	BackupRecordID  uint   `json:"backupRecordId"`
	Status          string `json:"status"`
	StatusText      string `json:"statusText"`
	RestoreMode     string `json:"restoreMode"`
	RestoreModeText string `json:"restoreModeText"`
	StartedAt       string `json:"startedAt,omitempty"`
	FinishedAt      string `json:"finishedAt,omitempty"`
	CreatedAt       string `json:"createdAt"`
}

type DatabaseWorkbenchInspectionSummaryVO struct {
	ID          uint   `json:"id"`
	Status      string `json:"status"`
	StatusText  string `json:"statusText"`
	HealthScore int    `json:"healthScore"`
	RiskLevel   string `json:"riskLevel"`
	RiskText    string `json:"riskText"`
	Summary     string `json:"summary"`
	GeneratedAt string `json:"generatedAt,omitempty"`
	CreatedAt   string `json:"createdAt"`
}

type DatabaseWorkbenchCapacitySummaryVO struct {
	TotalSizeBytes int64  `json:"totalSizeBytes"`
	TotalSizeText  string `json:"totalSizeText"`
	SchemaCount    int    `json:"schemaCount"`
	TableCount     int    `json:"tableCount"`
	RowCount       int64  `json:"rowCount"`
	CollectedAt    string `json:"collectedAt"`
}

type DatabaseWorkbenchTopologySummaryVO struct {
	Supported              bool   `json:"supported"`
	RequiresLiveCollection bool   `json:"requiresLiveCollection"`
	RelationshipCount      int64  `json:"relationshipCount"`
	Role                   string `json:"role"`
	RoleText               string `json:"roleText"`
	HealthStatus           string `json:"healthStatus"`
	HealthStatusText       string `json:"healthStatusText"`
	SecondsBehindSource    int    `json:"secondsBehindSource"`
	CheckedAt              string `json:"checkedAt,omitempty"`
	Message                string `json:"message"`
}

type DatabaseWorkbenchOperationVO struct {
	ID           uint   `json:"id"`
	Action       string `json:"action"`
	ActionText   string `json:"actionText"`
	Status       string `json:"status"`
	StatusText   string `json:"statusText"`
	RiskLevel    string `json:"riskLevel"`
	RiskText     string `json:"riskText"`
	OperatorID   uint   `json:"operatorId"`
	OperatorName string `json:"operatorName"`
	DurationMs   int64  `json:"durationMs"`
	CreatedAt    string `json:"createdAt"`
}

type DatabaseInstanceWorkbenchVO struct {
	GeneratedAt            string                                     `json:"generatedAt"`
	Instance               *DatabaseWorkbenchInstanceVO               `json:"instance"`
	Freshness              *DatabaseWorkbenchFreshnessVO              `json:"freshness"`
	EffectivePermissions   uint                                       `json:"effectivePermissions"`
	PermissionCapabilities *DatabaseWorkbenchPermissionCapabilitiesVO `json:"permissionCapabilities"`
	Capabilities           SupportedTypeCapabilitiesVO                `json:"capabilities"`
	SectionAccess          map[string]bool                            `json:"sectionAccess"`
	UnavailableReasons     map[string]string                          `json:"unavailableReasons,omitempty"`
	BackupSummary          *DatabaseWorkbenchBackupSummaryVO          `json:"backupSummary,omitempty"`
	RestoreSummary         *DatabaseWorkbenchRestoreSummaryVO         `json:"restoreSummary,omitempty"`
	InspectionSummary      *DatabaseWorkbenchInspectionSummaryVO      `json:"inspectionSummary,omitempty"`
	CapacitySummary        *DatabaseWorkbenchCapacitySummaryVO        `json:"capacitySummary,omitempty"`
	TopologySummary        *DatabaseWorkbenchTopologySummaryVO        `json:"topologySummary,omitempty"`
	RecentOperations       []*DatabaseWorkbenchOperationVO            `json:"recentOperations,omitempty"`
}

func (uc *UseCase) GetInstanceWorkbench(ctx context.Context, instanceID uint, req *DatabaseWorkbenchRequest) (*DatabaseInstanceWorkbenchVO, error) {
	if uc == nil || uc.instanceRepo == nil {
		return nil, fmt.Errorf("数据库实例仓库未配置")
	}
	if instanceID == 0 {
		return nil, fmt.Errorf("数据库实例ID不能为空")
	}
	instance, err := uc.instanceRepo.GetByID(ctx, instanceID)
	if err != nil || instance == nil {
		return nil, fmt.Errorf("数据库实例不存在")
	}
	if req == nil {
		req = &DatabaseWorkbenchRequest{}
	}
	now := time.Now()
	capabilities := uc.supportedCapabilitiesForType(instance.DBType)
	result := &DatabaseInstanceWorkbenchVO{
		GeneratedAt:            now.Format("2006-01-02 15:04:05"),
		Instance:               toDatabaseWorkbenchInstance(instance),
		Freshness:              baseWorkbenchFreshness(instance, now),
		EffectivePermissions:   req.EffectivePermissions,
		PermissionCapabilities: databaseWorkbenchPermissionCapabilities(req.EffectivePermissions),
		Capabilities:           capabilities,
		SectionAccess:          copyWorkbenchSectionAccess(req.SectionAccess),
		UnavailableReasons:     make(map[string]string),
	}

	if result.SectionAccess[DatabaseWorkbenchSectionBackup] {
		if uc.backupTaskRepo == nil || uc.backupRecordRepo == nil {
			result.UnavailableReasons[DatabaseWorkbenchSectionBackup] = "备份数据仓库未配置"
		} else if err := uc.loadWorkbenchBackup(ctx, instanceID, result); err != nil {
			return nil, fmt.Errorf("查询实例备份摘要失败: %w", err)
		}
	}
	if result.SectionAccess[DatabaseWorkbenchSectionRestore] {
		if uc.restoreJobRepo == nil {
			result.UnavailableReasons[DatabaseWorkbenchSectionRestore] = "恢复演练仓库未配置"
		} else if err := uc.loadWorkbenchRestore(ctx, instanceID, result); err != nil {
			return nil, fmt.Errorf("查询实例恢复演练摘要失败: %w", err)
		}
	}
	if result.SectionAccess[DatabaseWorkbenchSectionInspection] {
		if uc.inspectionReportRepo == nil {
			result.UnavailableReasons[DatabaseWorkbenchSectionInspection] = "巡检报告仓库未配置"
		} else if err := uc.loadWorkbenchInspection(ctx, instanceID, result); err != nil {
			return nil, fmt.Errorf("查询实例巡检摘要失败: %w", err)
		}
	}
	if result.SectionAccess[DatabaseWorkbenchSectionCapacity] {
		if uc.capacitySnapshotRepo == nil {
			result.UnavailableReasons[DatabaseWorkbenchSectionCapacity] = "容量快照仓库未配置"
		} else if err := uc.loadWorkbenchCapacity(ctx, instanceID, now, result); err != nil {
			return nil, fmt.Errorf("查询实例容量摘要失败: %w", err)
		}
	}
	if result.SectionAccess[DatabaseWorkbenchSectionTopology] {
		if err := uc.loadWorkbenchTopology(ctx, instance, capabilities, now, result); err != nil {
			return nil, fmt.Errorf("查询实例拓扑摘要失败: %w", err)
		}
	}
	if result.SectionAccess[DatabaseWorkbenchSectionAudit] {
		if uc.auditRepo == nil {
			result.UnavailableReasons[DatabaseWorkbenchSectionAudit] = "操作审计仓库未配置"
		} else if err := uc.loadWorkbenchOperations(ctx, instanceID, result); err != nil {
			return nil, fmt.Errorf("查询实例最近操作失败: %w", err)
		}
	}
	return result, nil
}

func (uc *UseCase) supportedCapabilitiesForType(dbType string) SupportedTypeCapabilitiesVO {
	for _, item := range uc.SupportedTypes() {
		if item != nil && normalizeDBType(item.Type) == normalizeDBType(dbType) {
			return item.Capabilities
		}
	}
	return SupportedTypeCapabilitiesVO{
		ConnectionTest:    supportedCapability(false, "数据库类型不受支持"),
		Metadata:          supportedCapability(false, "数据库类型不受支持"),
		Query:             supportedCapability(false, "数据库类型不受支持"),
		Topology:          supportedCapability(false, "数据库类型不受支持"),
		Backup:            supportedCapability(false, "数据库类型不受支持"),
		Restore:           supportedCapability(false, "数据库类型不受支持"),
		Capacity:          supportedCapability(false, "数据库类型不受支持"),
		Diagnosis:         supportedCapability(false, "数据库类型不受支持"),
		Inspection:        supportedCapability(false, "数据库类型不受支持"),
		ReplicationHealth: supportedCapability(false, "数据库类型不受支持"),
	}
}

func toDatabaseWorkbenchInstance(item *DatabaseInstance) *DatabaseWorkbenchInstanceVO {
	return &DatabaseWorkbenchInstanceVO{
		ID:              item.ID,
		Name:            item.Name,
		DBType:          item.DBType,
		DBTypeText:      DBTypeText(item.DBType),
		Engine:          item.Engine,
		Version:         item.Version,
		Host:            item.Host,
		Port:            item.Port,
		Endpoint:        fmt.Sprintf("%s:%d", item.Host, item.Port),
		DefaultDatabase: item.DefaultDatabase,
		TLSEnabled:      item.TLSEnabled,
		Status:          item.Status,
		StatusText:      InstanceStatusText(item.Status),
		Environment:     item.Environment,
		BusinessSystem:  item.BusinessSystem,
		Owner:           item.Owner,
		Tags:            item.Tags,
		Remark:          item.Remark,
		CreatedAt:       item.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdatedAt:       item.UpdatedAt.Format("2006-01-02 15:04:05"),
	}
}

func baseWorkbenchFreshness(instance *DatabaseInstance, now time.Time) *DatabaseWorkbenchFreshnessVO {
	return &DatabaseWorkbenchFreshnessVO{
		ConnectionTest: workbenchFreshness(instance.LastTestAt, now, 24*time.Hour),
		MetadataSync:   workbenchFreshness(instance.LastSyncAt, now, 7*24*time.Hour),
		Capacity:       workbenchFreshness(nil, now, 24*time.Hour),
		Replication:    workbenchFreshness(nil, now, 30*time.Minute),
	}
}

func workbenchFreshness(observedAt *time.Time, now time.Time, freshFor time.Duration) *DatabaseWorkbenchFreshnessItemVO {
	if observedAt == nil || observedAt.IsZero() {
		return &DatabaseWorkbenchFreshnessItemVO{Status: "never", StatusText: "暂无数据", AgeSeconds: -1}
	}
	age := now.Sub(*observedAt)
	if age < 0 {
		age = 0
	}
	status, statusText := "fresh", "数据新鲜"
	if age > freshFor {
		status, statusText = "stale", "数据已滞后"
	}
	return &DatabaseWorkbenchFreshnessItemVO{
		Status:     status,
		StatusText: statusText,
		ObservedAt: observedAt.Format("2006-01-02 15:04:05"),
		AgeSeconds: int64(age.Seconds()),
	}
}

func databaseWorkbenchPermissionCapabilities(mask uint) *DatabaseWorkbenchPermissionCapabilitiesVO {
	return &DatabaseWorkbenchPermissionCapabilitiesVO{
		View:           mask&DatabasePermissionView != 0,
		Query:          mask&DatabasePermissionQuery != 0,
		Export:         mask&DatabasePermissionExport != 0,
		Write:          mask&DatabasePermissionWrite != 0,
		Backup:         mask&DatabasePermissionBackup != 0,
		Restore:        mask&DatabasePermissionRestore != 0,
		Diagnosis:      mask&DatabasePermissionDiagnosis != 0,
		Topology:       mask&DatabasePermissionTopology != 0,
		Manage:         mask&DatabasePermissionManage != 0,
		QueryUnlimited: mask&DatabasePermissionQueryUnlimited != 0,
		WriteExplain:   mask&DatabasePermissionWriteExplain != 0,
		DDL:            mask&DatabasePermissionDDL != 0,
	}
}

func copyWorkbenchSectionAccess(access map[string]bool) map[string]bool {
	result := map[string]bool{
		DatabaseWorkbenchSectionBackup:     false,
		DatabaseWorkbenchSectionRestore:    false,
		DatabaseWorkbenchSectionAudit:      false,
		DatabaseWorkbenchSectionInspection: false,
		DatabaseWorkbenchSectionCapacity:   false,
		DatabaseWorkbenchSectionTopology:   false,
	}
	for key := range result {
		result[key] = access[key]
	}
	return result
}

func (uc *UseCase) loadWorkbenchBackup(ctx context.Context, instanceID uint, result *DatabaseInstanceWorkbenchVO) error {
	tasks, total, err := uc.backupTaskRepo.List(ctx, &DatabaseBackupTaskListRequest{Page: 1, PageSize: 5000, InstanceID: instanceID})
	if err != nil {
		return err
	}
	enabled := int64(0)
	for _, task := range tasks {
		if task != nil && task.Enabled {
			enabled++
		}
	}
	records, _, err := uc.backupRecordRepo.List(ctx, &DatabaseBackupRecordListRequest{Page: 1, PageSize: 1, InstanceID: instanceID})
	if err != nil {
		return err
	}
	summary := &DatabaseWorkbenchBackupSummaryVO{TaskCount: total, EnabledTaskCount: enabled}
	if len(records) > 0 && records[0] != nil {
		item := records[0]
		summary.LatestRecord = &DatabaseWorkbenchBackupRecordVO{
			ID:                item.ID,
			Status:            item.Status,
			StatusText:        BackupStatusText(item.Status),
			BackupType:        item.BackupType,
			BackupTypeText:    BackupTypeText(item.BackupType),
			BackupMethod:      item.BackupMethod,
			BackupMethodText:  BackupMethodText(item.BackupMethod),
			FileSize:          item.FileSize,
			FileSizeText:      humanizeBytes(item.FileSize),
			VerifyStatus:      item.VerifyStatus,
			VerifyStatusText:  BackupVerifyStatusText(item.VerifyStatus),
			RestoreTestStatus: item.RestoreTestStatus,
			RestoreTestedAt:   formatTime(item.RestoreTestedAt),
			StartedAt:         formatTime(item.StartedAt),
			FinishedAt:        formatTime(item.FinishedAt),
			CreatedAt:         item.CreatedAt.Format("2006-01-02 15:04:05"),
		}
	}
	result.BackupSummary = summary
	return nil
}

func (uc *UseCase) loadWorkbenchRestore(ctx context.Context, instanceID uint, result *DatabaseInstanceWorkbenchVO) error {
	items, _, err := uc.restoreJobRepo.List(ctx, &DatabaseRestoreJobListRequest{Page: 1, PageSize: 1, SourceInstanceID: instanceID})
	if err != nil {
		return err
	}
	if len(items) == 0 || items[0] == nil {
		return nil
	}
	item := items[0]
	result.RestoreSummary = &DatabaseWorkbenchRestoreSummaryVO{
		ID:              item.ID,
		BackupRecordID:  item.BackupRecordID,
		Status:          item.Status,
		StatusText:      BackupStatusText(item.Status),
		RestoreMode:     item.RestoreMode,
		RestoreModeText: RestoreModeText(item.RestoreMode),
		StartedAt:       formatTime(item.StartedAt),
		FinishedAt:      formatTime(item.FinishedAt),
		CreatedAt:       item.CreatedAt.Format("2006-01-02 15:04:05"),
	}
	return nil
}

func (uc *UseCase) loadWorkbenchInspection(ctx context.Context, instanceID uint, result *DatabaseInstanceWorkbenchVO) error {
	items, _, err := uc.inspectionReportRepo.List(ctx, &DatabaseInspectionReportListRequest{Page: 1, PageSize: 1, InstanceID: instanceID})
	if err != nil {
		return err
	}
	if len(items) == 0 || items[0] == nil {
		return nil
	}
	item := items[0]
	result.InspectionSummary = &DatabaseWorkbenchInspectionSummaryVO{
		ID:          item.ID,
		Status:      item.Status,
		StatusText:  BackupStatusText(item.Status),
		HealthScore: item.HealthScore,
		RiskLevel:   item.RiskLevel,
		RiskText:    QueryRiskLevelText(item.RiskLevel),
		Summary:     item.Summary,
		GeneratedAt: formatTime(item.GeneratedAt),
		CreatedAt:   item.CreatedAt.Format("2006-01-02 15:04:05"),
	}
	return nil
}

func (uc *UseCase) loadWorkbenchCapacity(ctx context.Context, instanceID uint, now time.Time, result *DatabaseInstanceWorkbenchVO) error {
	item, err := uc.capacitySnapshotRepo.LatestInstance(ctx, instanceID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if item == nil {
		return nil
	}
	result.CapacitySummary = &DatabaseWorkbenchCapacitySummaryVO{
		TotalSizeBytes: item.TotalSizeBytes,
		TotalSizeText:  humanizeBytes(item.TotalSizeBytes),
		SchemaCount:    item.SchemaCount,
		TableCount:     item.TableCount,
		RowCount:       item.RowCount,
		CollectedAt:    item.CollectedAt.Format("2006-01-02 15:04:05"),
	}
	result.Freshness.Capacity = workbenchFreshness(&item.CollectedAt, now, 24*time.Hour)
	return nil
}

func (uc *UseCase) loadWorkbenchTopology(ctx context.Context, instance *DatabaseInstance, capabilities SupportedTypeCapabilitiesVO, now time.Time, result *DatabaseInstanceWorkbenchVO) error {
	summary := &DatabaseWorkbenchTopologySummaryVO{
		Supported:           capabilities.Topology.Supported,
		Role:                DatabaseReplicationRoleUnknown,
		RoleText:            ReplicationRoleText(DatabaseReplicationRoleUnknown),
		HealthStatus:        DatabaseReplicaHealthUnknown,
		HealthStatusText:    ReplicaHealthText(DatabaseReplicaHealthUnknown),
		SecondsBehindSource: -1,
	}
	result.TopologySummary = summary
	if !capabilities.Topology.Supported {
		summary.Message = capabilities.Topology.Reason
		return nil
	}
	if !capabilities.ReplicationHealth.Supported {
		summary.RequiresLiveCollection = true
		summary.Message = "请进入拓扑页执行实时采集"
		return nil
	}
	if uc.instanceReplicaRepo == nil || uc.replicationCheckRepo == nil {
		result.TopologySummary = nil
		result.UnavailableReasons[DatabaseWorkbenchSectionTopology] = "复制状态仓库未配置"
		return nil
	}
	_, total, err := uc.instanceReplicaRepo.List(ctx, &DatabaseInstanceReplicaListRequest{Page: 1, PageSize: 1, InstanceID: instance.ID})
	if err != nil {
		return err
	}
	summary.RelationshipCount = total
	check, err := uc.replicationCheckRepo.LatestByInstanceID(ctx, instance.ID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			summary.Message = "暂无复制健康检查记录"
			return nil
		}
		return err
	}
	if check == nil {
		summary.Message = "暂无复制健康检查记录"
		return nil
	}
	summary.Role = check.RoleDetected
	summary.RoleText = ReplicationRoleText(check.RoleDetected)
	summary.HealthStatus = check.HealthStatus
	summary.HealthStatusText = ReplicaHealthText(check.HealthStatus)
	summary.SecondsBehindSource = check.SecondsBehindSource
	summary.CheckedAt = formatTime(check.CheckedAt)
	summary.Message = "最近一次复制健康检查"
	result.Freshness.Replication = workbenchFreshness(check.CheckedAt, now, 30*time.Minute)
	return nil
}

func (uc *UseCase) loadWorkbenchOperations(ctx context.Context, instanceID uint, result *DatabaseInstanceWorkbenchVO) error {
	items, _, err := uc.auditRepo.List(ctx, &DatabaseQueryAuditListRequest{Page: 1, PageSize: 10, InstanceID: instanceID})
	if err != nil {
		return err
	}
	result.RecentOperations = make([]*DatabaseWorkbenchOperationVO, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		action := normalizeAuditAction(item.AuditAction)
		result.RecentOperations = append(result.RecentOperations, &DatabaseWorkbenchOperationVO{
			ID:           item.ID,
			Action:       action,
			ActionText:   QueryAuditActionText(action),
			Status:       item.Status,
			StatusText:   QueryStatusText(item.Status),
			RiskLevel:    item.RiskLevel,
			RiskText:     QueryRiskLevelText(item.RiskLevel),
			OperatorID:   item.OperatorID,
			OperatorName: strings.TrimSpace(item.OperatorName),
			DurationMs:   item.DurationMs,
			CreatedAt:    item.CreatedAt.Format("2006-01-02 15:04:05"),
		})
	}
	return nil
}
