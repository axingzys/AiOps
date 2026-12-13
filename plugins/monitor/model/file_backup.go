package model

import "time"

const (
	FileBackupModeManaged     = "managed"
	FileBackupModeMonitorOnly = "monitor_only"

	FileBackupSourceLocalPath          = "local_path"
	FileBackupSourceTerminalRecordings = "terminal_recordings"
	FileBackupSourceDesktopRecordings  = "desktop_recordings"
	FileBackupSourceSSHHost            = "ssh_host"

	FileBackupScheduleIntervalDays = "interval_days"
	FileBackupScheduleCron         = "cron"

	FileBackupDestinationLocal    = "local"
	FileBackupDestinationNFS      = "nfs"
	FileBackupDestinationExternal = "external"

	FileBackupChecksumNone   = "none"
	FileBackupChecksumSHA256 = "sha256"

	FileBackupRunStatusRunning = "running"
	FileBackupRunStatusSuccess = "success"
	FileBackupRunStatusFailed  = "failed"

	FileBackupScanStatusSuccess = "success"
	FileBackupScanStatusFailed  = "failed"
	FileBackupScanStatusPartial = "partial"

	FileBackupStatusOK         = "ok"
	FileBackupStatusMissing    = "missing"
	FileBackupStatusTooSmall   = "too_small"
	FileBackupStatusStale      = "stale"
	FileBackupStatusPartial    = "partial"
	FileBackupStatusScanFailed = "scan_failed"

	FileBackupVerifyPending = "pending"
	FileBackupVerifySuccess = "success"
	FileBackupVerifyFailed  = "failed"
	FileBackupVerifySkipped = "skipped"

	FileBackupTriggerManual   = "manual"
	FileBackupTriggerSchedule = "schedule"

	FileBackupAlertStatusFiring   = "firing"
	FileBackupAlertStatusResolved = "resolved"

	FileBackupAlertFailed           = "file_backup_failed"
	FileBackupAlertOverdue          = "file_backup_overdue"
	FileBackupAlertArtifactMissing  = "file_backup_artifact_missing"
	FileBackupAlertArtifactTooSmall = "file_backup_artifact_too_small"
	FileBackupAlertScanFailed       = "file_backup_scan_failed"

	FileBackupPathModeAll = "all_paths"
	FileBackupPathModeAny = "any_path"
	FileBackupPathModePer = "per_path"
)

type FileBackupPolicy struct {
	ID                    uint       `gorm:"primarykey" json:"id"`
	Name                  string     `gorm:"type:varchar(120);not null" json:"name"`
	CreatedBy             uint       `gorm:"column:created_by;not null;default:0;index" json:"createdBy"`
	Enabled               bool       `gorm:"type:tinyint(1);not null;default:1;index" json:"enabled"`
	Mode                  string     `gorm:"type:varchar(30);not null;default:'managed';index" json:"mode"`
	SourceType            string     `gorm:"type:varchar(40);not null;default:'local_path';index" json:"sourceType"`
	SourcePathsJSON       string     `gorm:"column:source_paths_json;type:text" json:"-"`
	IncludeGlobsJSON      string     `gorm:"column:include_globs_json;type:text" json:"-"`
	ExcludeGlobsJSON      string     `gorm:"column:exclude_globs_json;type:text" json:"-"`
	SourceConfigJSON      string     `gorm:"column:source_config_json;type:text" json:"-"`
	RuleConfigJSON        string     `gorm:"column:rule_config_json;type:text" json:"-"`
	ScheduleType          string     `gorm:"type:varchar(30);not null;default:'interval_days'" json:"scheduleType"`
	Schedule              string     `gorm:"type:varchar(120)" json:"schedule"`
	IntervalDays          int        `gorm:"type:int;not null;default:1" json:"intervalDays"`
	AnchorTime            string     `gorm:"column:anchor_time;type:varchar(20);not null;default:'02:00'" json:"anchorTime"`
	GraceMinutes          int        `gorm:"column:grace_minutes;type:int;not null;default:60" json:"graceMinutes"`
	StabilitySeconds      int        `gorm:"column:stability_seconds;type:int;not null;default:120" json:"stabilitySeconds"`
	DestinationType       string     `gorm:"type:varchar(30);not null;default:'local'" json:"destinationType"`
	DestinationPath       string     `gorm:"column:destination_path;type:varchar(500)" json:"destinationPath"`
	RetentionDays         int        `gorm:"column:retention_days;type:int;not null;default:30" json:"retentionDays"`
	MinFileCount          int        `gorm:"column:min_file_count;type:int;not null;default:1" json:"minFileCount"`
	MinTotalBytes         int64      `gorm:"column:min_total_bytes;type:bigint;not null;default:1" json:"minTotalBytes"`
	ChecksumMode          string     `gorm:"type:varchar(30);not null;default:'sha256'" json:"checksumMode"`
	ChannelIDsJSON        string     `gorm:"column:channel_ids_json;type:text" json:"-"`
	NextRunAt             *time.Time `gorm:"type:datetime(3);index" json:"nextRunAt"`
	LastRunAt             *time.Time `gorm:"type:datetime(3);index" json:"lastRunAt"`
	LastSuccessAt         *time.Time `gorm:"type:datetime(3);index" json:"lastSuccessAt"`
	LastScanAt            *time.Time `gorm:"type:datetime(3);index" json:"lastScanAt"`
	LastSeenFingerprint   string     `gorm:"column:last_seen_fingerprint;type:varchar(500)" json:"lastSeenFingerprint"`
	LastSeenLatestModTime *time.Time `gorm:"column:last_seen_latest_mod_time;type:datetime(3);index" json:"lastSeenLatestModTime"`
	LastStatus            string     `gorm:"type:varchar(30);index" json:"lastStatus"`
	LastMessage           string     `gorm:"type:text" json:"lastMessage"`
	CreatedAt             time.Time  `json:"createdAt"`
	UpdatedAt             time.Time  `json:"updatedAt"`

	SourcePaths  []string               `gorm:"-" json:"sourcePaths"`
	IncludeGlobs []string               `gorm:"-" json:"includeGlobs"`
	ExcludeGlobs []string               `gorm:"-" json:"excludeGlobs"`
	ChannelIDs   []uint                 `gorm:"-" json:"channelIds"`
	SourceConfig FileBackupSourceConfig `gorm:"-" json:"sourceConfig"`
	RuleConfig   FileBackupRuleConfig   `gorm:"-" json:"ruleConfig"`
}

func (FileBackupPolicy) TableName() string {
	return "file_backup_policies"
}

type FileBackupRun struct {
	ID                 uint       `gorm:"primarykey" json:"id"`
	PolicyID           uint       `gorm:"not null;index" json:"policyId"`
	PolicyName         string     `gorm:"type:varchar(120)" json:"policyName"`
	TriggerType        string     `gorm:"type:varchar(30);not null;index" json:"triggerType"`
	Status             string     `gorm:"type:varchar(30);not null;index" json:"status"`
	SourceSnapshotJSON string     `gorm:"column:source_snapshot_json;type:text" json:"-"`
	ArtifactURI        string     `gorm:"column:artifact_uri;type:varchar(800)" json:"artifactUri"`
	ArtifactName       string     `gorm:"column:artifact_name;type:varchar(255)" json:"artifactName"`
	FileCount          int        `gorm:"column:file_count;type:int;not null;default:0" json:"fileCount"`
	TotalBytes         int64      `gorm:"column:total_bytes;type:bigint;not null;default:0" json:"totalBytes"`
	ChecksumSHA256     string     `gorm:"column:checksum_sha256;type:varchar(128)" json:"checksumSha256"`
	ScanStatus         string     `gorm:"column:scan_status;type:varchar(30);index" json:"scanStatus"`
	BackupStatus       string     `gorm:"column:backup_status;type:varchar(30);index" json:"backupStatus"`
	ReasonCode         string     `gorm:"column:reason_code;type:varchar(80);index" json:"reasonCode"`
	LatestModTime      *time.Time `gorm:"column:latest_mod_time;type:datetime(3);index" json:"latestModTime"`
	VerifyStatus       string     `gorm:"column:verify_status;type:varchar(30);not null;default:'pending'" json:"verifyStatus"`
	VerifyMessage      string     `gorm:"column:verify_message;type:text" json:"verifyMessage"`
	CleanupCount       int        `gorm:"column:cleanup_count;type:int;not null;default:0" json:"cleanupCount"`
	CleanupBytes       int64      `gorm:"column:cleanup_bytes;type:bigint;not null;default:0" json:"cleanupBytes"`
	ManifestJSON       string     `gorm:"column:manifest_json;type:longtext" json:"-"`
	StartedAt          time.Time  `gorm:"type:datetime(3);not null;index" json:"startedAt"`
	FinishedAt         *time.Time `gorm:"type:datetime(3);index" json:"finishedAt"`
	DurationMs         int64      `gorm:"column:duration_ms;type:bigint;not null;default:0" json:"durationMs"`
	ErrorMessage       string     `gorm:"type:text" json:"errorMessage"`
	CreatedAt          time.Time  `json:"createdAt"`

	SourceSnapshot []string               `gorm:"-" json:"sourceSnapshot"`
	Manifest       map[string]interface{} `gorm:"-" json:"manifest,omitempty"`
}

func (FileBackupRun) TableName() string {
	return "file_backup_runs"
}

type FileBackupSourceConfig struct {
	Type               string   `json:"type"`
	AssetHostID        uint     `json:"assetHostId"`
	Host               string   `json:"host"`
	Port               int      `json:"port"`
	Username           string   `json:"username"`
	CredentialID       uint     `json:"credentialId"`
	Paths              []string `json:"paths"`
	ScanMode           string   `json:"scanMode"`
	ScanTimeoutSeconds int      `json:"scanTimeoutSeconds"`
	MaxScanDepth       int      `json:"maxScanDepth"`
	MaxScanFiles       int      `json:"maxScanFiles"`
	FollowSymlink      bool     `json:"followSymlink"`
	StrictHostKeyCheck bool     `json:"strictHostKeyCheck"`
	HostKeyFingerprint string   `json:"hostKeyFingerprint"`
}

type FileBackupRuleConfig struct {
	Include            []string `json:"include"`
	Exclude            []string `json:"exclude"`
	MinFileCount       int      `json:"minFileCount"`
	MinFileBytes       int64    `json:"minFileBytes"`
	MinTotalBytes      int64    `json:"minTotalBytes"`
	StabilitySeconds   int      `json:"stabilitySeconds"`
	PathMode           string   `json:"pathMode"`
	RequireNewArtifact bool     `json:"requireNewArtifact"`
	SampleLimit        int      `json:"sampleLimit"`
}

type FileBackupAlertState struct {
	ID             uint       `gorm:"primarykey" json:"id"`
	PolicyID       uint       `gorm:"not null;index" json:"policyId"`
	PolicyName     string     `gorm:"type:varchar(120)" json:"policyName"`
	Fingerprint    string     `gorm:"type:varchar(160);not null;uniqueIndex" json:"fingerprint"`
	IssueType      string     `gorm:"type:varchar(80);not null;index" json:"issueType"`
	AlertType      string     `gorm:"type:varchar(80);not null;index" json:"alertType"`
	Severity       string     `gorm:"type:varchar(30);not null;default:'warning';index" json:"severity"`
	Status         string     `gorm:"type:varchar(30);not null;index" json:"status"`
	Message        string     `gorm:"type:text" json:"message"`
	FirstFiredAt   *time.Time `gorm:"type:datetime(3)" json:"firstFiredAt"`
	LastFiredAt    *time.Time `gorm:"type:datetime(3);index" json:"lastFiredAt"`
	LastNotifiedAt *time.Time `gorm:"type:datetime(3)" json:"lastNotifiedAt"`
	ResolvedAt     *time.Time `gorm:"type:datetime(3);index" json:"resolvedAt"`
	NotifyCount    int        `gorm:"type:int;not null;default:0" json:"notifyCount"`
	RawJSON        string     `gorm:"column:raw_json;type:text" json:"-"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`

	Raw map[string]interface{} `gorm:"-" json:"raw,omitempty"`
}

func (FileBackupAlertState) TableName() string {
	return "file_backup_alert_states"
}
