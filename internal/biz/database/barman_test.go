package database

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func TestBarmanServerIDFromBackupTask(t *testing.T) {
	tests := []struct {
		name        string
		scopeConfig string
		want        uint
		wantErr     string
	}{
		{
			name:        "numeric id",
			scopeConfig: `{"barmanServerId":25}`,
			want:        25,
		},
		{
			name:        "string id",
			scopeConfig: `{"barmanServerId":"25"}`,
			want:        25,
		},
		{
			name:        "empty config",
			scopeConfig: "",
			wantErr:     "缺少范围配置",
		},
		{
			name:        "invalid json",
			scopeConfig: `{"barmanServerId":25`,
			wantErr:     "不是合法 JSON",
		},
		{
			name:        "missing id",
			scopeConfig: `{"runnerHostId":29}`,
			wantErr:     "缺少 barmanServerId",
		},
		{
			name:        "invalid id",
			scopeConfig: `{"barmanServerId":0}`,
			wantErr:     "必须是正整数",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := barmanServerIDFromBackupTask(&DatabaseBackupTask{ScopeConfig: tt.scopeConfig})
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected error containing %q, got %v", tt.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("unexpected id: got %d want %d", got, tt.want)
			}
		})
	}
}

func TestParseBarmanServerMetadata(t *testing.T) {
	raw := `{
		"pg-main": {
			"retention_policy": "RECOVERY WINDOW OF 14 DAYS",
			"backup_method": "postgres",
			"streaming_archiver": "on",
			"archiver": "off",
			"slot_name": "barman_slot",
			"postgres_version": "16.2",
			"system_identifier": "7392211849478099211",
			"wal_segment_size": 16777216
		}
	}`
	metadata := parseBarmanServerMetadata(raw, "pg-main")
	if metadata.RetentionPolicy != "RECOVERY WINDOW OF 14 DAYS" {
		t.Fatalf("unexpected retention policy: %s", metadata.RetentionPolicy)
	}
	if metadata.BackupMethod != "postgres" || metadata.SlotName != "barman_slot" {
		t.Fatalf("unexpected method/slot: %s/%s", metadata.BackupMethod, metadata.SlotName)
	}
	if !metadata.StreamingArchiverEnabled || !metadata.StreamingArchiverKnown {
		t.Fatalf("expected streaming archiver enabled and known")
	}
	if metadata.ArchiverEnabled || !metadata.ArchiverKnown {
		t.Fatalf("expected archiver disabled but known")
	}
	if metadata.PGSystemIdentifier != "7392211849478099211" || metadata.WALSegmentSize != 16777216 {
		t.Fatalf("unexpected pg metadata: %+v", metadata)
	}
}

func TestBuildBarmanManagedConfigDisablesArchiverWhenSourceArchiveOff(t *testing.T) {
	server := &DatabaseBarmanServer{
		SourceInstanceID:         47,
		Name:                     "pg-main",
		BarmanServerName:         "pg_47_192.168.1.15-pg",
		BackupMethod:             "postgres",
		StreamingArchiverEnabled: true,
		ArchiverEnabled:          true,
		RetentionPolicy:          "RECOVERY WINDOW OF 30 DAYS",
	}
	runtime := &barmanRuntimeConfig{
		SourceHost:      "192.168.1.15",
		SourcePort:      5432,
		DatabaseName:    "postgres",
		Username:        "postgres",
		SSLMode:         "disable",
		PostgreSQLMajor: "14",
		ArchiveMode:     "off",
	}
	config := buildBarmanManagedConfig(server, runtime)
	if !strings.Contains(config, "streaming_archiver = on") {
		t.Fatalf("expected streaming archiver enabled, got:\n%s", config)
	}
	if !strings.Contains(config, "archiver = off") {
		t.Fatalf("expected archiver disabled when source archive_mode is off, got:\n%s", config)
	}
	if !strings.Contains(config, "slot_name = barman_pg_47") {
		t.Fatalf("expected deterministic slot name, got:\n%s", config)
	}
}

func TestDefaultBarmanSlotNameIgnoresInvalidStoredSlot(t *testing.T) {
	server := &DatabaseBarmanServer{
		SourceInstanceID: 47,
		SlotName:         "30",
	}
	if got := defaultBarmanSlotName(server); got != "barman_pg_47" {
		t.Fatalf("expected invalid stored slot to fall back to default, got %q", got)
	}
	server.SlotName = "custom_slot_1"
	if got := defaultBarmanSlotName(server); got != "custom_slot_1" {
		t.Fatalf("expected valid custom slot, got %q", got)
	}
}

func TestBuildBarmanManagedConfigEnablesArchiverWhenSourceArchiveOn(t *testing.T) {
	server := &DatabaseBarmanServer{
		BarmanServerName:         "pg-main",
		StreamingArchiverEnabled: true,
		ArchiverEnabled:          true,
	}
	runtime := &barmanRuntimeConfig{
		SourceHost:   "127.0.0.1",
		SourcePort:   5432,
		DatabaseName: "postgres",
		Username:     "postgres",
		SSLMode:      "disable",
		ArchiveMode:  "on",
	}
	config := buildBarmanManagedConfig(server, runtime)
	if !strings.Contains(config, "archiver = on") {
		t.Fatalf("expected archiver enabled when source archive_mode is on, got:\n%s", config)
	}
}

func TestBuildBarmanManagedConfigDefaultsInvalidRetentionPolicy(t *testing.T) {
	server := &DatabaseBarmanServer{
		BarmanServerName: "pg-main",
		RetentionPolicy:  `{"description":"Minimum redundancy requirements","message":"satisfied (0/0)"}`,
	}
	runtime := &barmanRuntimeConfig{
		SourceHost:   "127.0.0.1",
		SourcePort:   5432,
		DatabaseName: "postgres",
		Username:     "postgres",
		SSLMode:      "disable",
	}
	config := buildBarmanManagedConfig(server, runtime)
	if strings.Contains(config, `{"description"`) {
		t.Fatalf("generated config must not include status JSON as retention policy:\n%s", config)
	}
	if !strings.Contains(config, "retention_policy = "+defaultBarmanRetentionPolicy) {
		t.Fatalf("expected default retention policy, got:\n%s", config)
	}
}

func TestParseBarmanServerMetadataIgnoresStatusRetentionSummary(t *testing.T) {
	raw := `{
		"pg-main": {
			"minimum_redundancy": {"description":"Minimum redundancy requirements","message":"satisfied (0/0)"},
			"retention_policies": {"description":"Retention policies","message":"not enforced"}
		}
	}`
	metadata := parseBarmanServerMetadata(raw, "pg-main")
	if metadata.RetentionPolicy != "" {
		t.Fatalf("status summary must not overwrite configured retention policy: %s", metadata.RetentionPolicy)
	}
}

func TestBuildBarmanEnsureConfigDoesNotOverwriteRunnerTmp(t *testing.T) {
	server := &DatabaseBarmanServer{BarmanServerName: "pg-main"}
	runtime := &barmanRuntimeConfig{
		SourceHost:       "127.0.0.1",
		SourcePort:       5432,
		DatabaseName:     "postgres",
		Username:         "postgres",
		Password:         "secret",
		ManagedConfig:    true,
		ManagedConfigURI: "/etc/barman.d/pg-main.conf",
	}
	script := strings.Join(buildBarmanEnsureConfigLines(server, runtime), "\n")
	if strings.Contains(script, `; tmp="${target}.opshub.$$"`) || strings.Contains(script, ` tmp="${target}.opshub.$$"`) {
		t.Fatalf("pgpass helper must not overwrite main runner tmp variable:\n%s", script)
	}
	if !strings.Contains(script, `pgpass_tmp="${target}.opshub.$$"`) {
		t.Fatalf("expected isolated pgpass temp variable:\n%s", script)
	}
}

func TestBuildBarmanBackupScriptSwitchesWALBeforeBackup(t *testing.T) {
	server := &DatabaseBarmanServer{BarmanServerName: "pg-main"}
	script := buildBarmanBackupScript(server)
	switchIndex := strings.Index(script, `run_barman switch-wal --archive --archive-timeout`)
	backupIndex := strings.Index(script, `run_barman backup --wait --wait-timeout "$BACKUP_WAIT_TIMEOUT_SECONDS" "$SERVER"`)
	if switchIndex < 0 {
		t.Fatalf("expected backup script to switch WAL before backup, got:\n%s", script)
	}
	if backupIndex < 0 {
		t.Fatalf("expected backup script to wait for required WALs during barman backup, got:\n%s", script)
	}
	if switchIndex > backupIndex {
		t.Fatalf("expected switch-wal before backup, got:\n%s", script)
	}
	if !strings.Contains(script, `OPSHUB_BARMAN_SWITCH_WAL_EXIT`) {
		t.Fatalf("expected switch-wal marker in backup script, got:\n%s", script)
	}
}

func TestBuildBarmanWALSyncScriptDoesNotSwitchWALAndSkipsFailedBackups(t *testing.T) {
	server := &DatabaseBarmanServer{BarmanServerName: "pg-main"}
	script := buildBarmanWALSyncScript(server, 10)
	if strings.Contains(script, "switch-wal") {
		t.Fatalf("WAL sync script must not switch WAL; it should only sync existing catalog:\n%s", script)
	}
	for _, want := range []string{
		`backup_status="$(extract_show_status "$show_json")"`,
		`DONE|WAITING_FOR_WALS`,
		`continue`,
		`run_barman list-files "$SERVER" "$backup_id"`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("WAL sync script missing %q:\n%s", want, script)
		}
	}
}

func TestParseBarmanBackupCatalog(t *testing.T) {
	raw := `{
		"pg-main": {
			"backup_id": "20260429T010203",
			"status": "DONE",
			"backup_type": "full",
			"begin_time": "2026-04-29 01:02:03",
			"end_time": "2026-04-29 01:12:03",
			"size": "1.5 GB",
			"system_identifier": "7392211849478099211",
			"timeline": "3",
			"begin_wal": "000000030000000A00000010",
			"end_wal": "000000030000000A00000018",
			"begin_lsn": "A/10000028",
			"end_lsn": "A/18000098"
		}
	}`
	record := parseBarmanBackupCatalog("20260429T010203", "pg-main", raw)
	if record.Status != DatabaseBackupStatusSuccess || record.BackupLevel != DatabaseBackupLevelFull {
		t.Fatalf("unexpected status/level: %s/%s", record.Status, record.BackupLevel)
	}
	if record.FileSize != 1610612736 {
		t.Fatalf("unexpected size: %d", record.FileSize)
	}
	if record.StartedAt == nil || record.FinishedAt == nil {
		t.Fatalf("expected begin/end times")
	}
	if record.TimelineID != "3" || record.WALStart == "" || record.WALEnd == "" || record.StartLSN == "" || record.EndLSN == "" {
		t.Fatalf("unexpected WAL metadata: %+v", record)
	}
}

func TestShouldSyncBarmanBackupCatalogSkipsFailedBackups(t *testing.T) {
	if shouldSyncBarmanBackupCatalog(barmanBackupCatalogRecord{Status: DatabaseBackupStatusFailed}) {
		t.Fatalf("failed Barman backups must not be synced into backup records")
	}
	if shouldSyncBarmanBackupCatalog(barmanBackupCatalogRecord{Status: DatabaseBackupStatusRunning}) {
		t.Fatalf("running Barman backups must not be synced into backup records")
	}
	if !shouldSyncBarmanBackupCatalog(barmanBackupCatalogRecord{Status: DatabaseBackupStatusSuccess}) {
		t.Fatalf("successful Barman backups should be synced")
	}
}

func TestDeriveBarmanCheckStatusTreatsOnlyFailedBackupsAsHealthy(t *testing.T) {
	raw := `{
		"pg-main": {
			"postgresql": {"status": "OK"},
			"receive_wal_running": {"status": "OK"},
			"failed_backups": {"status": "FAILED", "hint": "there are 1 failed backups"}
		}
	}`
	if got := deriveBarmanCheckStatus(1, raw, "pg-main"); got != DatabaseBarmanServerStatusHealthy {
		t.Fatalf("expected only failed_backups to be treated as healthy, got %s", got)
	}

	raw = `{
		"pg-main": {
			"postgresql": {"status": "OK"},
			"wal_archive": {"status": "FAILED", "hint": "please make sure WAL shipping is setup"},
			"failed_backups": {"status": "FAILED", "hint": "there are 1 failed backups"}
		}
	}`
	if got := deriveBarmanCheckStatus(1, raw, "pg-main"); got != DatabaseBarmanServerStatusDegraded {
		t.Fatalf("expected wal_archive failure to remain degraded, got %s", got)
	}
}

func TestExtractBarmanBackupIDs(t *testing.T) {
	listText := "20260429T010203 - Wed Apr 29\ninvalid/id should-skip\n20260429T020304 - Wed Apr 29\n"
	listJSON := `{"pg-main":[{"backup_id":"20260429T030405"}]}`
	ids := extractBarmanBackupIDs(listJSON, listText)
	expected := []string{"20260429T010203", "20260429T020304", "20260429T030405"}
	if len(ids) != len(expected) {
		t.Fatalf("unexpected ids: %#v", ids)
	}
	for i := range expected {
		if ids[i] != expected[i] {
			t.Fatalf("unexpected id at %d: %s", i, ids[i])
		}
	}
}

func TestParseBarmanShowOutputs(t *testing.T) {
	showJSON := `{"backup_id":"20260429T010203"}`
	showErr := ""
	stdout := "OPSHUB_BARMAN_SHOW_BACKUP=20260429T010203|0|" +
		base64.StdEncoding.EncodeToString([]byte(showJSON)) + "|" +
		base64.StdEncoding.EncodeToString([]byte(showErr)) + "\n"
	outputs := parseBarmanShowOutputs(stdout)
	if len(outputs) != 1 {
		t.Fatalf("unexpected show outputs: %#v", outputs)
	}
	if outputs[0].BackupID != "20260429T010203" || outputs[0].ExitCode != 0 || outputs[0].ShowJSON != showJSON {
		t.Fatalf("unexpected output: %+v", outputs[0])
	}
}

func TestCollectBarmanWALCatalogRecordsUsesListFilesForGapDetection(t *testing.T) {
	showJSON := `{
		"pg-main": {
			"backup_id": "20260429T010203",
			"status": "DONE",
			"begin_time": "2026-04-29 01:02:03",
			"end_time": "2026-04-29 01:12:03",
			"system_identifier": "7392211849478099211",
			"begin_wal": "000000010000000000000001",
			"end_wal": "000000010000000000000003",
			"begin_lsn": "0/1000000",
			"end_lsn": "0/3000000"
		}
	}`
	filesOutput := "000000010000000000000001\n000000010000000000000003\n"
	stdout := "OPSHUB_BARMAN_SHOW_BACKUP=20260429T010203|0|" +
		base64.StdEncoding.EncodeToString([]byte(showJSON)) + "|\n" +
		"OPSHUB_BARMAN_LIST_FILES=20260429T010203|0|" +
		base64.StdEncoding.EncodeToString([]byte(filesOutput)) + "|\n"
	records := collectBarmanWALCatalogRecords(&DatabaseBarmanServer{
		BarmanServerName:   "pg-main",
		PGSystemIdentifier: "7392211849478099211",
		WALSegmentSize:     16777216,
	}, stdout)
	if len(records) != 2 {
		t.Fatalf("expected list-files records without fallback fill, got %d: %+v", len(records), records)
	}
	status, _ := classifyBarmanWALCatalog(records)
	if status != DatabaseLogChainStatusMissingWAL {
		t.Fatalf("expected missing_wal, got %s", status)
	}
}

func TestCollectBarmanWALCatalogRecordsFallsBackToShowBackupRange(t *testing.T) {
	showJSON := `{
		"pg-main": {
			"backup_id": "20260429T010203",
			"status": "DONE",
			"begin_time": "2026-04-29 01:02:03",
			"end_time": "2026-04-29 01:12:03",
			"begin_wal": "000000010000000000000001",
			"end_wal": "000000010000000000000003"
		}
	}`
	stdout := "OPSHUB_BARMAN_SHOW_BACKUP=20260429T010203|0|" +
		base64.StdEncoding.EncodeToString([]byte(showJSON)) + "|\n" +
		"OPSHUB_BARMAN_LIST_FILES=20260429T010203|1||" +
		base64.StdEncoding.EncodeToString([]byte("list-files unsupported")) + "\n"
	records := collectBarmanWALCatalogRecords(&DatabaseBarmanServer{BarmanServerName: "pg-main", WALSegmentSize: 16777216}, stdout)
	if len(records) != 3 {
		t.Fatalf("expected fallback range records, got %d: %+v", len(records), records)
	}
	status, _ := classifyBarmanWALCatalog(records)
	if status != DatabaseLogChainStatusComplete {
		t.Fatalf("expected complete, got %s", status)
	}
}

func TestClassifyBarmanWALCatalogTimelineHistoryGap(t *testing.T) {
	records := []barmanWALCatalogRecord{{
		FileName:   "000000030000000000000001",
		TimelineID: "00000003",
		SegmentNo:  "1",
	}}
	status, timelineStatus := classifyBarmanWALCatalog(records)
	if status != DatabaseLogChainStatusComplete || timelineStatus != DatabaseLogChainStatusTimelineGap {
		t.Fatalf("unexpected status: %s/%s", status, timelineStatus)
	}
}

func TestParseBarmanBackupRunnerResult(t *testing.T) {
	showJSON := `{"pg-main":{"backup_id":"20260429T010203","status":"DONE"}}`
	stdout := "OPSHUB_BARMAN_BACKUP_EXIT=0\n" +
		"OPSHUB_BARMAN_BACKUP_ID=20260429T010203\n" +
		"OPSHUB_BARMAN_SHOW_BACKUP=20260429T010203|0|" +
		base64.StdEncoding.EncodeToString([]byte(showJSON)) + "|\n"
	result := parseBarmanBackupRunnerResult(
		&DatabaseBarmanServer{BarmanServerName: "pg-main"},
		&DatabaseRunnerHost{Host: "runner", Port: 22},
		stdout,
		"",
		0,
		nil,
		time.Now(),
		time.Now(),
	)
	if result.BackupExitCode != 0 || result.BackupID != "20260429T010203" || result.ShowJSON != showJSON {
		t.Fatalf("unexpected result: %+v", result)
	}
}
