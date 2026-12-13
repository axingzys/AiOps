package database

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

func TestBuildRunnerToolProfileFromOutput(t *testing.T) {
	stdout := strings.Join([]string{
		"noise",
		"OPSHUB_PROFILE_FIELD os_family=ubuntu",
		"OPSHUB_PROFILE_FIELD os_version=22.04",
		"OPSHUB_PROFILE_FIELD os_pretty_name=Ubuntu 22.04.5 LTS",
		"OPSHUB_PROFILE_FIELD arch=x86_64",
		"OPSHUB_PROFILE_FIELD package_manager=apt",
		"OPSHUB_PROFILE_FIELD is_root=false",
		"OPSHUB_PROFILE_FIELD has_sudo=true",
		"OPSHUB_PROFILE_FIELD has_systemd=true",
		"OPSHUB_PROFILE_FIELD has_docker=true",
		"OPSHUB_PROFILE_FIELD tool.xtrabackup.path=/usr/bin/xtrabackup",
		"OPSHUB_PROFILE_FIELD tool.xtrabackup.version=xtrabackup version 8.0.35",
		"OPSHUB_PROFILE_FIELD tool.mysqlbinlog.path=/usr/bin/mysqlbinlog",
		"OPSHUB_PROFILE_FIELD tool.mysqlbinlog.version=mysqlbinlog Ver 8.0.44",
	}, "\n")
	profile, err := buildRunnerToolProfileFromOutput(9, stdout, time.Date(2026, 5, 3, 12, 0, 0, 0, time.Local), nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if profile.RunnerHostID != 9 || profile.OSFamily != "ubuntu" || profile.PackageManager != "apt" {
		t.Fatalf("unexpected profile: %+v", profile)
	}
	if !profile.HasSudo || !profile.HasDocker || profile.IsRoot {
		t.Fatalf("unexpected privilege flags: root=%v sudo=%v docker=%v", profile.IsRoot, profile.HasSudo, profile.HasDocker)
	}
	if !strings.Contains(profile.ToolManifestJSON, "xtrabackup") || !strings.Contains(profile.CapabilityJSON, "mysql_physical_backup") {
		t.Fatalf("tool/capability json not populated: %s / %s", profile.ToolManifestJSON, profile.CapabilityJSON)
	}
}

func TestBuildRunnerToolInstallScriptForAptMySQL80(t *testing.T) {
	host := &DatabaseRunnerHost{Model: gorm.Model{ID: 7}, Name: "runner-15", Host: "192.168.1.15", Port: 22}
	profile := &DatabaseRunnerToolProfile{
		RunnerHostID:   7,
		OSFamily:       "ubuntu",
		OSVersion:      "22.04",
		OSPrettyName:   "Ubuntu 22.04.5 LTS",
		Arch:           "x86_64",
		PackageManager: "apt",
		HasSudo:        true,
	}
	result := buildRunnerToolInstallScript(host, profile, &DatabaseRunnerToolInstallScriptRequest{
		Profiles:    []string{"mysql_80_physical", "mysql_binlog_archiver", "restore_runner"},
		InstallMode: "online",
		DryRun:      true,
	})
	if result.PackageManager != "apt" {
		t.Fatalf("unexpected package manager: %s", result.PackageManager)
	}
	for _, want := range []string{"percona-release setup pxb-80", "percona-xtrabackup-80", "mysql-client", "docker.io"} {
		if !strings.Contains(result.Script, want) {
			t.Fatalf("script missing %q:\n%s", want, result.Script)
		}
	}
	if !strings.Contains(result.Script, "command -v docker") {
		t.Fatalf("restore runner install should skip docker.io when docker already exists:\n%s", result.Script)
	}
	if len(result.Unsupported) != 0 {
		t.Fatalf("unexpected unsupported profiles: %+v", result.Unsupported)
	}
}

func TestBuildRunnerToolInstallScriptForAptMySQL84(t *testing.T) {
	host := &DatabaseRunnerHost{Model: gorm.Model{ID: 7}, Name: "runner-15", Host: "192.168.1.15", Port: 22}
	profile := &DatabaseRunnerToolProfile{
		RunnerHostID:   7,
		OSFamily:       "ubuntu",
		OSVersion:      "22.04",
		OSPrettyName:   "Ubuntu 22.04.5 LTS",
		Arch:           "x86_64",
		PackageManager: "apt",
		HasSudo:        true,
	}
	result := buildRunnerToolInstallScript(host, profile, &DatabaseRunnerToolInstallScriptRequest{
		Profiles:         []string{"mysql_84_physical", "mysql_binlog_archiver", "restore_runner"},
		TargetDBVersions: map[string]string{"mysql": "8.4"},
		InstallMode:      "online",
		DryRun:           true,
	})
	for _, want := range []string{"percona-release enable pxb-84-lts", "percona-xtrabackup-84", "mysql-client", "docker.io"} {
		if !strings.Contains(result.Script, want) {
			t.Fatalf("script missing %q:\n%s", want, result.Script)
		}
	}
	if strings.Contains(result.Script, "percona-release setup pxb-80") || strings.Contains(result.Script, "percona-xtrabackup-80") {
		t.Fatalf("script should not install XtraBackup 8.0:\n%s", result.Script)
	}
}

func TestValidateRunnerToolProfilesTargetVersionsRejectsMySQL84WithXtraBackup80(t *testing.T) {
	err := validateRunnerToolProfilesTargetVersions(
		[]string{"mysql_80_physical", "mysql_binlog_archiver"},
		map[string]string{"mysql": "8.4.9"},
	)
	if err == nil {
		t.Fatalf("expected MySQL 8.4 with XtraBackup 8.0 profile to be rejected")
	}
	if !strings.Contains(err.Error(), "MySQL 8.4") || !strings.Contains(err.Error(), "XtraBackup 8.4") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestBuildRunnerToolInstallScriptUnsupportedPackageManager(t *testing.T) {
	host := &DatabaseRunnerHost{Model: gorm.Model{ID: 7}, Name: "runner"}
	profile := &DatabaseRunnerToolProfile{RunnerHostID: 7, OSFamily: "suse", PackageManager: "zypper"}
	result := buildRunnerToolInstallScript(host, profile, &DatabaseRunnerToolInstallScriptRequest{Profiles: []string{"postgres_barman"}})
	if len(result.Unsupported) == 0 {
		t.Fatalf("expected unsupported warning")
	}
	if !strings.Contains(result.Script, "Unsupported package manager") {
		t.Fatalf("expected unsupported script, got:\n%s", result.Script)
	}
}

func TestBuildRunnerToolInstallExecutionScriptDryRunHasStages(t *testing.T) {
	host := &DatabaseRunnerHost{Model: gorm.Model{ID: 7}, Name: "runner", WorkDir: "/tmp/opshub-runner"}
	profile := &DatabaseRunnerToolProfile{RunnerHostID: 7, OSFamily: "ubuntu", OSVersion: "22.04", PackageManager: "apt", HasSudo: true}
	req := &DatabaseRunnerToolInstallRequest{
		Profiles:    []string{"mysql_binlog_archiver", "restore_runner"},
		InstallMode: "online",
		DryRun:      true,
		Reason:      "unit test",
	}
	script := buildRunnerToolInstallExecutionScript(host, profile, req, 99, nil, "")
	for _, want := range []string{
		runnerToolInstallStepMarker,
		runnerToolInstallResultMarker,
		"dry-run: script only",
		"job-99",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("execution script missing %q:\n%s", want, script)
		}
	}
}

func TestBuildRunnerToolInstallExecutionScriptWaitsForAptLock(t *testing.T) {
	host := &DatabaseRunnerHost{Model: gorm.Model{ID: 7}, Name: "runner", WorkDir: "/tmp/opshub-runner"}
	profile := &DatabaseRunnerToolProfile{RunnerHostID: 7, OSFamily: "ubuntu", OSVersion: "22.04", PackageManager: "apt", HasSudo: true}
	req := &DatabaseRunnerToolInstallRequest{
		Profiles:    []string{"mysql_84_physical", "mysql_binlog_archiver"},
		InstallMode: "online",
		Reason:      "unit test",
	}
	script := buildRunnerToolInstallExecutionScript(host, profile, req, 100, nil, "")
	for _, want := range []string{
		"apt_lock_pids()",
		"wait_for_apt_lock",
		"emit_step wait_apt_lock failed",
		"OPSHUB_APT_LOCK_WAIT_SECONDS",
		"log_tail_summary",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("execution script missing %q:\n%s", want, script)
		}
	}
}

func TestSummarizeRunnerToolInstallErrorUsesFailedStep(t *testing.T) {
	result := runnerToolInstallResult{Steps: []runnerToolInstallStep{
		{Name: "wait_apt_lock", Status: "running", Message: "checking"},
		{Name: "wait_apt_lock", Status: "failed", Message: "apt/dpkg 被占用超过 300s: 2380869 apt-get"},
	}}
	got := summarizeRunnerToolInstallError(assertAnError("Process exited with status 30"), result)
	if !strings.Contains(got, "apt/dpkg 锁阻塞") || !strings.Contains(got, "2380869") {
		t.Fatalf("unexpected summary: %s", got)
	}
}

type assertAnError string

func (e assertAnError) Error() string { return string(e) }

func TestActiveRunnerToolInstallJobReleasesStaleRunningJob(t *testing.T) {
	started := time.Now().Add(-45 * time.Minute)
	job := &DatabaseRunnerJob{
		Model:          gorm.Model{ID: 37, CreatedAt: started},
		JobType:        DatabaseRunnerJobTypeToolInstall,
		RunnerHostID:   45,
		Status:         DatabaseRunnerJobStatusRunning,
		StartedAt:      &started,
		HeartbeatAt:    &started,
		ErrorMessage:   "",
		CommandSummary: "old install",
	}
	repo := &runnerToolInstallJobRepoForTest{jobs: []*DatabaseRunnerJob{job}}
	uc := &UseCase{runnerJobRepo: repo}
	active, err := uc.activeRunnerToolInstallJob(context.Background(), &DatabaseRunnerHost{
		Model:          gorm.Model{ID: 45},
		TimeoutMinutes: defaultRunnerTimeoutMinutes,
	})
	if err != nil {
		t.Fatalf("activeRunnerToolInstallJob error = %v", err)
	}
	if active != nil {
		t.Fatalf("expected stale job to be released, got #%d", active.ID)
	}
	if repo.updateCount != 1 {
		t.Fatalf("updateCount = %d, want 1", repo.updateCount)
	}
	if job.Status != DatabaseRunnerJobStatusFailed || job.ExitCode != 124 {
		t.Fatalf("stale job not failed: status=%s exit=%d", job.Status, job.ExitCode)
	}
	if !strings.Contains(job.ErrorMessage, "释放互斥") {
		t.Fatalf("unexpected stale error: %s", job.ErrorMessage)
	}
}

type runnerToolInstallJobRepoForTest struct {
	jobs        []*DatabaseRunnerJob
	updateCount int
}

func (r *runnerToolInstallJobRepoForTest) Create(ctx context.Context, item *DatabaseRunnerJob) error {
	r.jobs = append(r.jobs, item)
	return nil
}

func (r *runnerToolInstallJobRepoForTest) Update(ctx context.Context, item *DatabaseRunnerJob) error {
	r.updateCount++
	return nil
}

func (r *runnerToolInstallJobRepoForTest) GetByID(ctx context.Context, id uint) (*DatabaseRunnerJob, error) {
	for _, item := range r.jobs {
		if item != nil && item.ID == id {
			return item, nil
		}
	}
	return nil, fmt.Errorf("not found")
}

func (r *runnerToolInstallJobRepoForTest) List(ctx context.Context, req *DatabaseRunnerJobListRequest) ([]*DatabaseRunnerJob, int64, error) {
	result := make([]*DatabaseRunnerJob, 0)
	for _, item := range r.jobs {
		if item == nil {
			continue
		}
		if req != nil {
			if req.RunnerHostID > 0 && item.RunnerHostID != req.RunnerHostID {
				continue
			}
			if req.JobType != "" && item.JobType != req.JobType {
				continue
			}
			if req.Status != "" && item.Status != req.Status {
				continue
			}
		}
		result = append(result, item)
	}
	return result, int64(len(result)), nil
}

func TestParseRunnerToolInstallStepsAndResult(t *testing.T) {
	stdout := strings.Join([]string{
		"noise",
		"OPSHUB_RUNNER_TOOL_STEP=detect_os|success|ubuntu 22.04",
		"OPSHUB_RUNNER_TOOL_STEP=install_packages|skipped|dry-run",
		"OPSHUB_RUNNER_TOOL_RESULT=eyJsb2dQYXRoIjoiL3RtcC9pbnN0YWxsLmxvZyIsIm1hbmlmZXN0UGF0aCI6Ii90bXAvbWFuaWZlc3QuanNvbiJ9",
	}, "\n")
	steps := parseRunnerToolInstallSteps(stdout)
	if len(steps) != 2 || steps[0].Name != "detect_os" || steps[1].Status != "skipped" {
		t.Fatalf("unexpected steps: %+v", steps)
	}
	result := parseRunnerToolInstallResult(stdout)
	if result["logPath"] != "/tmp/install.log" || result["manifestPath"] != "/tmp/manifest.json" {
		t.Fatalf("unexpected result payload: %+v", result)
	}
}

func TestValidateRunnerToolOfflinePackageMetadataMismatch(t *testing.T) {
	profile := &DatabaseRunnerToolProfile{OSFamily: "ubuntu", OSVersion: "22.04", Arch: "x86_64", PackageManager: "apt"}
	pkg := &DatabaseRunnerToolOfflinePackage{
		OSFamily:       "rocky",
		OSVersion:      "9",
		Arch:           "x86_64",
		PackageManager: "dnf",
		ProfilesJSON:   `["restore_runner"]`,
		StoragePath:    "/not/exist",
	}
	err := validateRunnerToolOfflinePackageForProfile(profile, pkg, []string{"restore_runner"})
	if err == nil {
		t.Fatalf("expected validation error")
	}
}
