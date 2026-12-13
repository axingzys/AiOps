package service

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

func TestNextIntervalFileBackupRunAt(t *testing.T) {
	loc := time.Local
	created := time.Date(2026, 6, 8, 1, 0, 0, 0, loc)
	policy := &model.FileBackupPolicy{
		Enabled:      true,
		ScheduleType: model.FileBackupScheduleIntervalDays,
		IntervalDays: 2,
		AnchorTime:   "02:00",
		CreatedAt:    created,
	}

	next, err := nextFileBackupRunAt(policy, time.Date(2026, 6, 8, 1, 30, 0, 0, loc))
	if err != nil {
		t.Fatalf("nextFileBackupRunAt returned error: %v", err)
	}
	want := time.Date(2026, 6, 8, 2, 0, 0, 0, loc)
	if next == nil || !next.Equal(want) {
		t.Fatalf("unexpected first next run: got %v want %v", next, want)
	}

	lastRun := time.Date(2026, 6, 8, 2, 0, 0, 0, loc)
	policy.LastRunAt = &lastRun
	next, err = nextFileBackupRunAt(policy, time.Date(2026, 6, 8, 3, 0, 0, 0, loc))
	if err != nil {
		t.Fatalf("nextFileBackupRunAt returned error after last run: %v", err)
	}
	want = time.Date(2026, 6, 10, 2, 0, 0, 0, loc)
	if next == nil || !next.Equal(want) {
		t.Fatalf("unexpected next run after last run: got %v want %v", next, want)
	}
}

func TestScanFileBackupSourceRespectsGlobsAndStability(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	oldTime := now.Add(-10 * time.Minute)

	writeTestFile(t, filepath.Join(root, "call-001.wav"), "audio")
	writeTestFile(t, filepath.Join(root, "call-002.wav"), "new-audio")
	writeTestFile(t, filepath.Join(root, "skip.tmp"), "tmp")
	if err := os.Chtimes(filepath.Join(root, "call-001.wav"), oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(root, "skip.tmp"), oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	policy := &model.FileBackupPolicy{
		SourceType:       model.FileBackupSourceLocalPath,
		SourcePaths:      []string{root},
		IncludeGlobs:     []string{"*.wav"},
		StabilitySeconds: 120,
	}

	result, err := scanFileBackupSource(policy, now)
	if err != nil {
		t.Fatalf("scanFileBackupSource returned error: %v", err)
	}
	if result.FileCount != 1 {
		t.Fatalf("unexpected file count: got %d want 1", result.FileCount)
	}
	if result.Files[0].RelPath != "call-001.wav" {
		t.Fatalf("unexpected file selected: %s", result.Files[0].RelPath)
	}
}

func TestCreateFileBackupArchiveCreatesTarGz(t *testing.T) {
	source := t.TempDir()
	destination := t.TempDir()
	now := time.Now()
	oldTime := now.Add(-10 * time.Minute)
	sourceFile := filepath.Join(source, "recording.wav")
	writeTestFile(t, sourceFile, "archive me")
	if err := os.Chtimes(sourceFile, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	policy := &model.FileBackupPolicy{
		Name:             "Daily Recordings",
		SourceType:       model.FileBackupSourceLocalPath,
		SourcePaths:      []string{source},
		StabilitySeconds: 120,
		ChecksumMode:     model.FileBackupChecksumSHA256,
	}
	scan, err := scanFileBackupSource(policy, now)
	if err != nil {
		t.Fatalf("scanFileBackupSource returned error: %v", err)
	}
	result, err := createFileBackupArchive(policy, scan, destination, now)
	if err != nil {
		t.Fatalf("createFileBackupArchive returned error: %v", err)
	}
	if result.FileCount != 1 || result.TotalBytes == 0 || result.Checksum == "" {
		t.Fatalf("unexpected archive metadata: %+v", result)
	}
	if result.VerifyStatus != model.FileBackupVerifySuccess {
		t.Fatalf("unexpected verify status: %s", result.VerifyStatus)
	}
	if _, err := os.Stat(result.ArtifactPath); err != nil {
		t.Fatalf("artifact was not created: %v", err)
	}

	file, err := os.Open(result.ArtifactPath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	gzr, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer gzr.Close()
	tr := tar.NewReader(gzr)
	header, err := tr.Next()
	if err != nil {
		t.Fatal(err)
	}
	if header.Name != "recording.wav" {
		t.Fatalf("unexpected archive entry: %s", header.Name)
	}
}

func TestCreateFileBackupArchiveCleansExpiredManagedArtifacts(t *testing.T) {
	source := t.TempDir()
	destination := t.TempDir()
	now := time.Now()
	oldFileTime := now.Add(-10 * time.Minute)
	sourceFile := filepath.Join(source, "recording.wav")
	writeTestFile(t, sourceFile, "archive me")
	if err := os.Chtimes(sourceFile, oldFileTime, oldFileTime); err != nil {
		t.Fatal(err)
	}

	oldArtifact := filepath.Join(destination, "daily-recordings-20260501-020000.tar.gz")
	writeTestFile(t, oldArtifact, "old")
	oldArtifactTime := now.Add(-48 * time.Hour)
	if err := os.Chtimes(oldArtifact, oldArtifactTime, oldArtifactTime); err != nil {
		t.Fatal(err)
	}

	policy := &model.FileBackupPolicy{
		Name:             "Daily Recordings",
		SourceType:       model.FileBackupSourceLocalPath,
		SourcePaths:      []string{source},
		StabilitySeconds: 120,
		RetentionDays:    1,
		ChecksumMode:     model.FileBackupChecksumSHA256,
	}
	scan, err := scanFileBackupSource(policy, now)
	if err != nil {
		t.Fatalf("scanFileBackupSource returned error: %v", err)
	}
	result, err := createFileBackupArchive(policy, scan, destination, now)
	if err != nil {
		t.Fatalf("createFileBackupArchive returned error: %v", err)
	}
	if result.CleanupCount != 1 || result.CleanupBytes == 0 {
		t.Fatalf("unexpected cleanup result: %+v", result)
	}
	if _, err := os.Stat(oldArtifact); !os.IsNotExist(err) {
		t.Fatalf("old artifact was not cleaned: %v", err)
	}
}

func TestFileBackupGlobMatchSupportsRecursivePatterns(t *testing.T) {
	if !fileBackupGlobMatch("**/*.wav", "2026/06/09/audio-001.wav") {
		t.Fatalf("expected recursive glob to match nested wav")
	}
	if !fileBackupGlobMatch("2026/**/*.tar.gz", "2026/06/db/full.tar.gz") {
		t.Fatalf("expected recursive glob with prefix to match")
	}
	if fileBackupGlobMatch("2026/**/*.wav", "2025/06/audio.wav") {
		t.Fatalf("unexpected match outside prefix")
	}
	if !matchesFileBackupGlobs("2026/06/audio.wav", "audio.wav", []string{"**/*.wav"}, []string{"*.tmp"}) {
		t.Fatalf("expected include glob to match")
	}
	if matchesFileBackupGlobs("2026/06/audio.tmp", "audio.tmp", []string{"**/*"}, []string{"*.tmp"}) {
		t.Fatalf("expected exclude glob to reject tmp file")
	}
}

func TestValidateRemoteScanPathRejectsUnsafePaths(t *testing.T) {
	for _, remotePath := range []string{"", "relative/path", "/", "/proc", "/proc/1", "/sys", "/dev/sda", "/run/app"} {
		if err := validateRemoteScanPath(remotePath); err == nil {
			t.Fatalf("expected path %q to be rejected", remotePath)
		}
	}
	if err := validateRemoteScanPath("/data/file-backups"); err != nil {
		t.Fatalf("expected data path to be accepted: %v", err)
	}
}

func TestEvaluateRemotePathResultsAllPathsAndNewArtifact(t *testing.T) {
	now := time.Date(2026, 6, 9, 3, 0, 0, 0, time.Local)
	cutoff := now.Add(-25 * time.Hour)
	latest := now.Add(-10 * time.Minute)
	latest2 := now.Add(-5 * time.Minute)
	policy := &model.FileBackupPolicy{
		Name:       "remote recordings",
		SourceType: model.FileBackupSourceSSHHost,
		RuleConfig: model.FileBackupRuleConfig{
			Include:            []string{"**/*.wav"},
			PathMode:           model.FileBackupPathModeAll,
			RequireNewArtifact: true,
		},
		LastSeenFingerprint: "a.wav|10|100",
	}

	summary := evaluateRemotePathResults(policy, "192.168.1.9", []FileBackupRemotePathResult{
		{
			Path:              "/data/a",
			BackupStatus:      model.FileBackupStatusOK,
			MatchedFileCount:  1,
			TotalBytes:        10,
			LatestModTime:     &latest,
			LatestFingerprint: "a.wav|10|100",
		},
		{
			Path:              "/data/b",
			BackupStatus:      model.FileBackupStatusOK,
			MatchedFileCount:  1,
			TotalBytes:        10,
			LatestModTime:     &latest2,
			LatestFingerprint: "b.wav|10|101",
		},
	}, now, cutoff, 5)
	if summary.BackupStatus != model.FileBackupStatusOK {
		t.Fatalf("expected latest fingerprint from second path to pass, got %s/%s", summary.BackupStatus, summary.ReasonCode)
	}

	policy.LastSeenFingerprint = "b.wav|10|101"
	summary = evaluateRemotePathResults(policy, "192.168.1.9", []FileBackupRemotePathResult{
		{
			Path:              "/data/a",
			BackupStatus:      model.FileBackupStatusOK,
			MatchedFileCount:  1,
			TotalBytes:        10,
			LatestModTime:     &latest,
			LatestFingerprint: "b.wav|10|101",
		},
	}, now, cutoff, 5)
	if summary.BackupStatus != model.FileBackupStatusStale || summary.ReasonCode != "artifact_not_new" {
		t.Fatalf("expected reused fingerprint to be stale, got %s/%s", summary.BackupStatus, summary.ReasonCode)
	}

	summary = evaluateRemotePathResults(policy, "192.168.1.9", []FileBackupRemotePathResult{
		{Path: "/data/a", BackupStatus: model.FileBackupStatusOK, MatchedFileCount: 1, TotalBytes: 10, LatestModTime: &latest, LatestFingerprint: "c.wav|10|102"},
		{Path: "/data/b", BackupStatus: model.FileBackupStatusMissing, ReasonCode: "artifact_missing", Message: "missing"},
	}, now, cutoff, 5)
	if summary.BackupStatus != model.FileBackupStatusMissing {
		t.Fatalf("expected all_paths to fail when one path is missing, got %s", summary.BackupStatus)
	}
}

func writeTestFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestSharedDestinationRetentionDoesNotDeletePeerPolicies(t *testing.T) {
	source := t.TempDir()
	destination := t.TempDir()
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.Local)
	oldTime := now.Add(-10 * time.Minute)
	srcFile := filepath.Join(source, "report.txt")
	writeTestFile(t, srcFile, "payload")
	if err := os.Chtimes(srcFile, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	finance := &model.FileBackupPolicy{
		ID:               11,
		Name:             "财务",
		SourceType:       model.FileBackupSourceLocalPath,
		SourcePaths:      []string{source},
		StabilitySeconds: 60,
		RetentionDays:    30,
	}
	sales := &model.FileBackupPolicy{
		ID:               12,
		Name:             "销售",
		SourceType:       model.FileBackupSourceLocalPath,
		SourcePaths:      []string{source},
		StabilitySeconds: 60,
		RetentionDays:    1,
	}

	scan, err := scanFileBackupSource(finance, now)
	if err != nil {
		t.Fatal(err)
	}
	twoDaysAgo := now.Add(-48 * time.Hour)
	financeRes, err := createFileBackupArchive(finance, scan, destination, twoDaysAgo)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(financeRes.ArtifactPath, twoDaysAgo, twoDaysAgo); err != nil {
		t.Fatal(err)
	}

	// Same-second exclusive naming check for same policy
	financeRes2, err := createFileBackupArchive(finance, scan, destination, twoDaysAgo)
	if err != nil {
		t.Fatal(err)
	}
	if financeRes2.ArtifactPath == financeRes.ArtifactPath {
		t.Fatalf("expected exclusive filename for same-second run, got %s", financeRes2.ArtifactPath)
	}

	// Unattributed legacy archive in root directory must also remain untouched
	legacyRootArchive := filepath.Join(destination, "file-backup-20260601-020000.tar.gz")
	writeTestFile(t, legacyRootArchive, "legacy")
	if err := os.Chtimes(legacyRootArchive, twoDaysAgo, twoDaysAgo); err != nil {
		t.Fatal(err)
	}

	// Running 1-day retention policy "销售" must NOT delete 2-day-old "财务" archive or legacy root archive
	salesScan, err := scanFileBackupSource(sales, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := createFileBackupArchive(sales, salesScan, destination, now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(financeRes.ArtifactPath); err != nil {
		t.Fatalf("peer policy archive was mistakenly deleted: %v", err)
	}
	if _, err := os.Stat(legacyRootArchive); err != nil {
		t.Fatalf("unattributed legacy root archive was mistakenly deleted: %v", err)
	}

	// Also verify prefix overlap ("daily" vs "daily-monthly") without DB IDs
	dailyMonthly := filepath.Join(destination, "daily-monthly-20260601-020000.tar.gz")
	writeTestFile(t, dailyMonthly, "monthly")
	if err := os.Chtimes(dailyMonthly, twoDaysAgo, twoDaysAgo); err != nil {
		t.Fatal(err)
	}
	dailyPolicy := &model.FileBackupPolicy{
		Name:             "daily",
		SourceType:       model.FileBackupSourceLocalPath,
		SourcePaths:      []string{source},
		StabilitySeconds: 60,
		RetentionDays:    1,
	}
	if _, err := createFileBackupArchive(dailyPolicy, salesScan, destination, now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dailyMonthly); err != nil {
		t.Fatalf("daily-monthly archive was mistakenly deleted by daily policy: %v", err)
	}
}

func TestMultiSourceArchiveIsolatesDuplicateFileNames(t *testing.T) {
	dirA := filepath.Join(t.TempDir(), "service-a")
	dirB := filepath.Join(t.TempDir(), "service-b")
	if err := os.MkdirAll(dirA, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dirB, 0755); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	oldTime := now.Add(-5 * time.Minute)
	fileA := filepath.Join(dirA, "config.txt")
	fileB := filepath.Join(dirB, "config.txt")
	writeTestFile(t, fileA, "from-service-a")
	writeTestFile(t, fileB, "from-service-b")
	_ = os.Chtimes(fileA, oldTime, oldTime)
	_ = os.Chtimes(fileB, oldTime, oldTime)

	policy := &model.FileBackupPolicy{
		ID:               21,
		Name:             "multi-root",
		SourceType:       model.FileBackupSourceLocalPath,
		SourcePaths:      []string{dirA, dirB},
		StabilitySeconds: 60,
	}
	scan, err := scanFileBackupSource(policy, now)
	if err != nil {
		t.Fatal(err)
	}
	if scan.FileCount != 2 || scan.Files[0].RelPath == scan.Files[1].RelPath {
		t.Fatalf("expected two distinct archive paths, got %+v", scan.Files)
	}

	res, err := createFileBackupArchive(policy, scan, t.TempDir(), now)
	if err != nil {
		t.Fatalf("createFileBackupArchive failed: %v", err)
	}
	f, err := os.Open(res.ArtifactPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	contents := map[string]string{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		contents[hdr.Name] = string(b)
	}
	if len(contents) != 2 {
		t.Fatalf("expected 2 distinct tar entries, got %v", contents)
	}
	foundA, foundB := false, false
	for _, body := range contents {
		if body == "from-service-a" {
			foundA = true
		}
		if body == "from-service-b" {
			foundB = true
		}
	}
	if !foundA || !foundB {
		t.Fatalf("restored archive contents lost data: %v", contents)
	}
}

func TestFailedArchiveVerificationPreservesExistingBackups(t *testing.T) {
	source := t.TempDir()
	destination := t.TempDir()
	now := time.Now()
	oldTime := now.Add(-10 * time.Minute)
	srcFile := filepath.Join(source, "data.txt")
	writeTestFile(t, srcFile, "good-data")
	_ = os.Chtimes(srcFile, oldTime, oldTime)

	policy := &model.FileBackupPolicy{
		ID:               31,
		Name:             "critical-backup",
		SourceType:       model.FileBackupSourceLocalPath,
		SourcePaths:      []string{source},
		StabilitySeconds: 60,
		RetentionDays:    1,
	}
	goodScan, err := scanFileBackupSource(policy, now)
	if err != nil {
		t.Fatal(err)
	}
	expiredTime := now.Add(-48 * time.Hour)
	goodRes, err := createFileBackupArchive(policy, goodScan, destination, expiredTime)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(goodRes.ArtifactPath, expiredTime, expiredTime)

	// Force verifyFileBackupArchive mismatch (expectedFileCount = 2 while only 1 file written)
	badScan := &fileBackupScanResult{
		Roots:      goodScan.Roots,
		Files:      goodScan.Files,
		FileCount:  2,
		TotalBytes: goodScan.TotalBytes,
	}
	if _, err := createFileBackupArchive(policy, badScan, destination, now); err == nil {
		t.Fatal("expected verification failure when expectedFileCount mismatches")
	}
	if _, err := os.Stat(goodRes.ArtifactPath); err != nil {
		t.Fatalf("last valid backup was deleted despite new backup verification failure: %v", err)
	}
}

func TestFileBackupPolicyOverdueAtRespectsCronAndIgnoresFailedRuns(t *testing.T) {
	loc := time.Local
	lastSuccess := time.Date(2026, 6, 8, 2, 0, 0, 0, loc) // Monday 02:00
	failedRun := time.Date(2026, 6, 8, 3, 0, 0, 0, loc)

	hourly := &model.FileBackupPolicy{
		Enabled:       true,
		ScheduleType:  model.FileBackupScheduleCron,
		Schedule:      "0 * * * *",
		IntervalDays:  1,
		GraceMinutes:  60,
		LastSuccessAt: &lastSuccess,
		LastRunAt:     &failedRun,
	}
	if got, want := fileBackupPolicyOverdueAt(hourly), lastSuccess.Add(2*time.Hour); !got.Equal(want) {
		t.Fatalf("hourly cron overdue mismatch: got %v want %v", got, want)
	}

	weekly := &model.FileBackupPolicy{
		Enabled:       true,
		ScheduleType:  model.FileBackupScheduleCron,
		Schedule:      "0 2 * * 1",
		IntervalDays:  1,
		GraceMinutes:  60,
		LastSuccessAt: &lastSuccess,
	}
	if got, want := fileBackupPolicyOverdueAt(weekly), lastSuccess.Add(169*time.Hour); !got.Equal(want) {
		t.Fatalf("weekly cron overdue mismatch: got %v want %v", got, want)
	}
}
