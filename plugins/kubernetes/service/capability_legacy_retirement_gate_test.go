// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/gorm"
)

func TestLegacyRetirementGateRequiresTwoDistinctZeroHitWindowsAndSignedReceipts(t *testing.T) {
	now := time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)
	evidence := passingLegacyRetirementEvidenceForTest(now)
	result := evaluateLegacyRetirementEvidence(evidence, now)
	if !result.Eligible || len(result.Blockers) != 0 {
		t.Fatalf("passing evidence was blocked: %#v", result)
	}

	evidence.releaseWindows[1].serverHTTPHits = 1
	evidence.postWindowHTTPHits = 1
	evidence.decisionWatermark.attemptWatermark++
	evidence.decisionWatermark.failureWatermark++
	evidence.database.PendingOrRunningTasks = 2
	evidence.drillReceipts = evidence.drillReceipts[1:]
	result = evaluateLegacyRetirementEvidence(evidence, now)
	if result.Eligible {
		t.Fatal("unsafe retirement evidence was accepted")
	}
	joined := strings.Join(result.Blockers, "|")
	for _, expected := range []string{"服务端记录的旧入口调用", "最近稳定窗口结束后", "未成功持久化", "Pending/Running", "备份恢复"} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing blocker %q in %s", expected, joined)
		}
	}
}

func TestLegacyRetirementGateWindowMinimumCannotBeShortenedAndFutureEndIsRejected(t *testing.T) {
	now := time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)
	evidence := passingLegacyRetirementEvidenceForTest(now)
	evidence.releaseWindows[0].endedAt = evidence.releaseWindows[0].startedAt.Add(DefaultLegacyRetirementObservationWindow - time.Second)
	evidence.releaseWindows[1].endedAt = now.Add(time.Second)

	result := evaluateLegacyRetirementEvidence(evidence, now)
	joined := strings.Join(result.Blockers, "|")
	if result.Eligible || !strings.Contains(joined, "336h0m0s") || !strings.Contains(joined, "未来") {
		t.Fatalf("short or future window was accepted: %#v", result)
	}
}

func TestLegacyRetirementGateRequiresDistinctReleaseAndDeploymentDigests(t *testing.T) {
	now := time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)
	evidence := passingLegacyRetirementEvidenceForTest(now)
	evidence.releaseWindows[1].releaseImageDigest = evidence.releaseWindows[0].releaseImageDigest
	evidence.releaseWindows[1].deploymentReceiptDigest = evidence.releaseWindows[0].deploymentReceiptDigest
	evidence.releaseWindows[0].telemetryContinuityReceiptDigest = ""

	result := evaluateLegacyRetirementEvidence(evidence, now)
	joined := strings.Join(result.Blockers, "|")
	for _, expected := range []string{"相同 release image digest", "相同 deploy receipt digest", "遥测连续性凭据"} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing blocker %q in %#v", expected, result)
		}
	}
}

func TestLegacyRetirementGateRejectsStaleBundleAndPreWindowInventoryReceipt(t *testing.T) {
	now := time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)
	evidence := passingLegacyRetirementEvidenceForTest(now)
	evidence.bundleGeneratedAt = now.Add(-legacyRetirementDecisionEvidenceMaxAge - time.Second)
	evidence.bundleSignedAt = evidence.bundleGeneratedAt
	evidence.inventoryReceipt.completedAt = evidence.releaseWindows[1].startedAt

	result := evaluateLegacyRetirementEvidence(evidence, now)
	joined := strings.Join(result.Blockers, "|")
	if result.Eligible || !strings.Contains(joined, "已过期") || !strings.Contains(joined, "早于最近稳定窗口") {
		t.Fatalf("stale decision evidence was accepted: %#v", result)
	}
}

func TestLegacyRetirementGateFailsClosedOnWatermarkGapRegressionOrUnhealthyState(t *testing.T) {
	now := time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)
	evidence := passingLegacyRetirementEvidenceForTest(now)
	evidence.releaseWindows[0].telemetryStartWatermark.capturedAt = evidence.releaseWindows[0].startedAt.Add(time.Second)
	evidence.releaseWindows[0].telemetryStartWatermark.recorderStatus = "unhealthy"
	evidence.releaseWindows[1].telemetryEndWatermark.attemptWatermark = 0

	result := evaluateLegacyRetirementEvidence(evidence, now)
	joined := strings.Join(result.Blockers, "|")
	if result.Eligible || !strings.Contains(joined, "未完整覆盖") || !strings.Contains(joined, "记录器不健康") || !strings.Contains(joined, "watermark 发生回退") {
		t.Fatalf("invalid watermark evidence was accepted: %#v", result)
	}
}

func TestLegacyRetirementGateRejectsCrossWindowEpochRegressionAndFutureNestedTime(t *testing.T) {
	now := time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)
	evidence := passingLegacyRetirementEvidenceForTest(now)
	second := &evidence.releaseWindows[1]
	second.telemetryStartWatermark.attemptWatermark = 9
	second.telemetryStartWatermark.successWatermark = 9
	second.telemetryStartWatermark.recorderEpoch = "01ARZ3NDEKTSV4RRFFQ69G5FAY"
	second.telemetryEndWatermark.recorderEpoch = second.telemetryStartWatermark.recorderEpoch
	evidence.releaseWindows[0].telemetryEndWatermark.capturedAt = now.Add(time.Second)

	result := evaluateLegacyRetirementEvidence(evidence, now)
	joined := strings.Join(result.Blockers, "|")
	for _, expected := range []string{"recorder epoch 不连续", "watermark 发生回退", "晚于证据生成或门槛时间"} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("missing blocker %q in %#v", expected, result)
		}
	}
}

func TestLegacyRetirementGateRejectsOpenContinuityGapAndMissingEdgeReceipt(t *testing.T) {
	now := time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)
	evidence := passingLegacyRetirementEvidenceForTest(now)
	evidence.releaseWindows[0].telemetryStartWatermark.gapOpen = true
	evidence.edgeHTTPLogReceipt.evidenceDigest = ""

	result := evaluateLegacyRetirementEvidence(evidence, now)
	joined := strings.Join(result.Blockers, "|")
	if result.Eligible || !strings.Contains(joined, "无缺口 recorder epoch") || !strings.Contains(joined, "边缘 HTTP") {
		t.Fatalf("gap or missing edge receipt was accepted: %#v", result)
	}
}

func TestLegacyRetirementGateRequiresEdgeReceiptForUIAPIAndAllHTTPStatusesWithZeroHits(t *testing.T) {
	now := time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)
	evidence := passingLegacyRetirementEvidenceForTest(now)
	evidence.edgeHTTPLogReceipt.coverageScope = "legacy-api-successes-only"
	evidence.edgeHTTPLogReceipt.outcome = "partial"
	evidence.edgeHTTPLogReceipt.observedHits = 1

	result := evaluateLegacyRetirementEvidence(evidence, now)
	if result.Eligible || !strings.Contains(strings.Join(result.Blockers, "|"), "边缘 HTTP 零调用凭据") {
		t.Fatalf("partial edge receipt was accepted: %#v", result)
	}
}

func TestLegacyRetirementGatePublicEvaluationCanOnlyUseDurableSourceAndInjectedClock(t *testing.T) {
	now := time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)
	source := &legacyRetirementSourceStub{evidence: passingLegacyRetirementEvidenceForTest(now)}
	gate := &LegacyRetirementGate{source: source, now: func() time.Time { return now }}
	result, err := gate.Evaluate(context.Background())
	if err != nil || !result.Eligible || !source.gotNow.Equal(now) {
		t.Fatalf("durable evaluation result=%#v err=%v gotNow=%s", result, err, source.gotNow)
	}

	source.err = errors.New("durable evidence unavailable")
	result, err = gate.Evaluate(context.Background())
	if err == nil || result.Eligible || !strings.Contains(strings.Join(result.Blockers, "|"), "验签失败") {
		t.Fatalf("source failure did not fail closed: result=%#v err=%v", result, err)
	}
	result, err = (*LegacyRetirementGate)(nil).Evaluate(context.Background())
	if err == nil || result.Eligible {
		t.Fatalf("nil gate did not fail closed: result=%#v err=%v", result, err)
	}
}

func TestLegacyRetirementEvidenceEnvelopeRequiresDigestSignatureAndNonFutureMetadata(t *testing.T) {
	now := time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	document := passingLegacyRetirementDocumentForTest(now)
	contents, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(contents)
	row := legacyRetirementEvidenceEnvelopeRow{
		ID: 1, EvidenceUID: "01ARZ3NDEKTSV4RRFFQ69G5FAV", SchemaVersion: legacyRetirementEvidenceSchemaVersion,
		KeyID: "release-evidence-2026", EvidenceJSON: string(contents), EvidenceDigest: hex.EncodeToString(digest[:]), SignedAt: now.Add(-time.Hour),
	}
	row.Signature = ed25519.Sign(privateKey, legacyRetirementSignatureMessage(row))
	verified, err := verifyLegacyRetirementEvidenceEnvelope(
		row, row.KeyID, publicKey, document.Environment, document.DeploymentUID, document.DatabaseIdentityDigest, now,
	)
	if err != nil || verified.SchemaVersion != legacyRetirementEvidenceSchemaVersion {
		t.Fatalf("valid signed evidence failed: document=%#v err=%v", verified, err)
	}

	tampered := row
	tampered.EvidenceJSON += " "
	if _, err := verifyLegacyRetirementEvidenceEnvelope(tampered, row.KeyID, publicKey, document.Environment, document.DeploymentUID, document.DatabaseIdentityDigest, now); err == nil || !strings.Contains(err.Error(), "digest") {
		t.Fatalf("tampered evidence was accepted: %v", err)
	}
	wrongSignature := row
	wrongSignature.Signature = append([]byte(nil), row.Signature...)
	wrongSignature.Signature[0] ^= 0xff
	if _, err := verifyLegacyRetirementEvidenceEnvelope(wrongSignature, row.KeyID, publicKey, document.Environment, document.DeploymentUID, document.DatabaseIdentityDigest, now); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("invalid signature was accepted: %v", err)
	}
	future := row
	future.SignedAt = now.Add(time.Second)
	future.Signature = ed25519.Sign(privateKey, legacyRetirementSignatureMessage(future))
	if _, err := verifyLegacyRetirementEvidenceEnvelope(future, row.KeyID, publicKey, document.Environment, document.DeploymentUID, document.DatabaseIdentityDigest, now); err == nil || !strings.Contains(err.Error(), "metadata") {
		t.Fatalf("future evidence was accepted: %v", err)
	}
	if _, err := verifyLegacyRetirementEvidenceEnvelope(row, row.KeyID, publicKey, document.Environment, "another-deployment", document.DatabaseIdentityDigest, now); err == nil || !strings.Contains(err.Error(), "scope") {
		t.Fatalf("cross-deployment replay was accepted: %v", err)
	}
}

func TestNewLegacyRetirementGateRejectsMissingDatabaseOrVerificationKey(t *testing.T) {
	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	valid := LegacyRetirementVerificationConfig{
		KeyID: "release", PublicKey: publicKey, Environment: testLegacyEnvironment,
		DeploymentUID: testLegacyDeploymentUID, DatabaseIdentityDigest: testLegacyDatabaseIdentityDigest(),
	}
	if _, err := NewLegacyRetirementGate(nil, valid); err == nil {
		t.Fatal("nil database was accepted")
	}
	invalidKeyID := valid
	invalidKeyID.KeyID = ""
	if _, err := NewLegacyRetirementGate(&gorm.DB{}, invalidKeyID); err == nil {
		t.Fatal("empty key ID was accepted")
	}
	invalidKey := valid
	invalidKey.PublicKey = []byte("short")
	if _, err := NewLegacyRetirementGate(&gorm.DB{}, invalidKey); err == nil {
		t.Fatal("invalid public key was accepted")
	}
}

func TestLegacyRetirementDurableSourceVerifiesThenAggregatesDatabaseAndServerHTTPFacts(t *testing.T) {
	now := time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	document := passingLegacyRetirementDocumentForTest(now)
	contents, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(contents)
	row := legacyRetirementEvidenceEnvelopeRow{
		ID: 9, EvidenceUID: "01ARZ3NDEKTSV4RRFFQ69G5FAW", SchemaVersion: legacyRetirementEvidenceSchemaVersion,
		KeyID: "release-evidence-2026", EvidenceJSON: string(contents), EvidenceDigest: hex.EncodeToString(digest[:]), SignedAt: now.Add(-time.Hour),
	}
	row.Signature = ed25519.Sign(privateKey, legacyRetirementSignatureMessage(row))

	db, mock, cleanup := shadowImporterSQLMock(t)
	defer cleanup()
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("FROM k8s_addon_legacy_telemetry_recorder_state\nWHERE singleton_key = ?\nFOR SHARE")).
		WithArgs(legacyTelemetryRecorderSingletonKey).
		WillReturnRows(sqlmock.NewRows([]string{
			"recorder_epoch", "gap_generation", "gap_open", "continuity_seal_digest", "continuity_sealed_at_rfc3339",
			"attempt_watermark", "success_watermark", "failure_watermark", "in_flight", "healthy",
		}).AddRow(testLegacyRecorderEpoch, 1, false, testSHA256Digest(21), document.ReleaseWindows[0].TelemetryStartWatermark.ContinuitySealedAt.Format(time.RFC3339Nano), 10, 10, 0, 0, true))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT DATE_FORMAT(UTC_TIMESTAMP(3), '%Y-%m-%dT%H:%i:%s.%fZ') AS captured_at_rfc3339")).
		WillReturnRows(sqlmock.NewRows([]string{"captured_at_rfc3339"}).AddRow(now.Format("2006-01-02T15:04:05.000000Z")))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT @@server_uuid AS server_uuid, DATABASE() AS database_name")).
		WillReturnRows(sqlmock.NewRows([]string{"server_uuid", "database_name"}).AddRow(testLegacyDatabaseServerUUID, testLegacyDatabaseName))
	mock.ExpectQuery(regexp.QuoteMeta("FROM k8s_addon_legacy_retirement_evidence")).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "evidence_uid", "schema_version", "key_id", "evidence_json", "evidence_digest", "signature", "signed_at_rfc3339",
		}).AddRow(row.ID, row.EvidenceUID, row.SchemaVersion, row.KeyID, row.EvidenceJSON, row.EvidenceDigest, row.Signature, row.SignedAt.Format(time.RFC3339Nano)))
	mock.ExpectQuery("SELECT[[:space:]]+\\(SELECT COUNT").
		WillReturnRows(sqlmock.NewRows([]string{
			"legacy_addons", "legacy_tasks", "mapped_legacy_ids", "unmapped_legacy_ids",
			"open_migration_issues", "resolved_migration_issues", "pending_or_running_tasks",
		}).AddRow(6, 37, 43, 0, 0, 2, 0))
	for _, window := range document.ReleaseWindows {
		mock.ExpectQuery(regexp.QuoteMeta("FROM k8s_addon_legacy_endpoint_hits\nWHERE method <> 'SPA_REDIRECT'")).
			WithArgs(window.EndedAt, window.StartedAt).
			WillReturnRows(sqlmock.NewRows([]string{"server_http_hits"}).AddRow(0))
	}
	mock.ExpectQuery(regexp.QuoteMeta("FROM k8s_addon_legacy_endpoint_hits\nWHERE method <> 'SPA_REDIRECT'")).
		WithArgs(now, document.ReleaseWindows[1].EndedAt).
		WillReturnRows(sqlmock.NewRows([]string{"server_http_hits"}).AddRow(0))
	mock.ExpectCommit()

	source := &gormLegacyRetirementDurableSource{
		db: db, keyID: row.KeyID, publicKey: publicKey, environment: document.Environment,
		deploymentUID: document.DeploymentUID, databaseIdentityDigest: document.DatabaseIdentityDigest,
	}
	evidence, err := source.collectLegacyRetirementEvidence(context.Background(), now)
	if err != nil {
		t.Fatalf("collect durable evidence: %v", err)
	}
	result := evaluateLegacyRetirementEvidence(evidence, now)
	if !result.Eligible {
		t.Fatalf("verified durable evidence was blocked: %#v", result)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

type legacyRetirementSourceStub struct {
	evidence legacyRetirementEvidence
	err      error
	gotNow   time.Time
}

func (source *legacyRetirementSourceStub) collectLegacyRetirementEvidence(_ context.Context, now time.Time) (legacyRetirementEvidence, error) {
	source.gotNow = now
	return source.evidence, source.err
}

func passingLegacyRetirementEvidenceForTest(now time.Time) legacyRetirementEvidence {
	secondEnd := now.Add(-24 * time.Hour)
	secondStart := secondEnd.Add(-DefaultLegacyRetirementObservationWindow)
	firstEnd := secondStart
	firstStart := firstEnd.Add(-DefaultLegacyRetirementObservationWindow)
	generatedAt := secondEnd.Add(time.Hour)
	continuitySealedAt := firstStart.Add(-time.Hour)
	edgeReceiptDigest := testSHA256Digest(41)
	return legacyRetirementEvidence{
		environment: testLegacyEnvironment, deploymentUID: testLegacyDeploymentUID,
		databaseIdentityDigest: testLegacyDatabaseIdentityDigest(),
		releaseWindows: []legacyReleaseWindowEvidence{
			passingLegacyReleaseWindowForTest(testSHA256Digest(1), testSHA256Digest(11), testSHA256Digest(21), edgeReceiptDigest, firstStart, firstEnd, continuitySealedAt, 10),
			passingLegacyReleaseWindowForTest(testSHA256Digest(2), testSHA256Digest(12), testSHA256Digest(21), edgeReceiptDigest, secondStart, secondEnd, continuitySealedAt, 10),
		},
		database: LegacyDatabaseRetirementEvidence{CapturedAt: generatedAt},
		inventoryReceipt: legacyRetirementReceiptEvidence{
			kind: "inventory-reconciliation", outcome: "matched", evidenceDigest: testSHA256Digest(30), completedAt: generatedAt,
		},
		drillReceipts: []legacyRetirementReceiptEvidence{
			{kind: "backup-restore", outcome: "passed", evidenceDigest: testSHA256Digest(31), completedAt: generatedAt},
			{kind: "mixed-version", outcome: "passed", evidenceDigest: testSHA256Digest(32), completedAt: generatedAt},
			{kind: "ownership-switch", outcome: "passed", evidenceDigest: testSHA256Digest(33), completedAt: generatedAt},
			{kind: "disaster-rollback", outcome: "passed", evidenceDigest: testSHA256Digest(34), completedAt: generatedAt},
		},
		edgeHTTPLogReceipt: legacyEdgeHTTPLogReceiptEvidence{
			evidenceDigest: edgeReceiptDigest, coverageScope: legacyEdgeHTTPLogCoverageScope,
			outcome: legacyEdgeHTTPLogZeroCallsOutcome, observedHits: 0,
			coverageStarted: firstStart, coverageEnded: generatedAt,
		},
		bundleGeneratedAt: generatedAt, bundleSignedAt: generatedAt.Add(time.Minute), bundleEvidenceDigest: strings.Repeat("a", 64),
		decisionWatermark: legacyTelemetryWatermarkEvidence{
			capturedAt: generatedAt, recorderEpoch: testLegacyRecorderEpoch, gapGeneration: 1,
			continuitySealDigest: testSHA256Digest(21), continuitySealedAt: continuitySealedAt,
			attemptWatermark: 10, successWatermark: 10, recorderStatus: "healthy",
		},
	}
}

func passingLegacyReleaseWindowForTest(imageDigest, deployDigest, continuityDigest, edgeReceiptDigest string, start, end, continuitySealedAt time.Time, watermark uint64) legacyReleaseWindowEvidence {
	return legacyReleaseWindowEvidence{
		releaseImageDigest: imageDigest, deploymentReceiptDigest: deployDigest,
		telemetryContinuityReceiptDigest: continuityDigest, edgeHTTPLogReceiptDigest: edgeReceiptDigest,
		startedAt: start, endedAt: end,
		telemetryStartWatermark: legacyTelemetryWatermarkEvidence{
			capturedAt: start, recorderEpoch: testLegacyRecorderEpoch, gapGeneration: 1,
			continuitySealDigest: continuityDigest, continuitySealedAt: continuitySealedAt,
			attemptWatermark: watermark, successWatermark: watermark, recorderStatus: "healthy",
		},
		telemetryEndWatermark: legacyTelemetryWatermarkEvidence{
			capturedAt: end, recorderEpoch: testLegacyRecorderEpoch, gapGeneration: 1,
			continuitySealDigest: continuityDigest, continuitySealedAt: continuitySealedAt,
			attemptWatermark: watermark, successWatermark: watermark, recorderStatus: "healthy",
		},
	}
}

func passingLegacyRetirementDocumentForTest(now time.Time) legacyRetirementEvidenceDocument {
	evidence := passingLegacyRetirementEvidenceForTest(now)
	document := legacyRetirementEvidenceDocument{
		SchemaVersion: legacyRetirementEvidenceSchemaVersion, Environment: evidence.environment,
		DeploymentUID: evidence.deploymentUID, DatabaseIdentityDigest: evidence.databaseIdentityDigest,
		GeneratedAt: evidence.bundleGeneratedAt,
		InventoryReconciliation: legacyRetirementReceiptDocument{
			Kind: evidence.inventoryReceipt.kind, Outcome: evidence.inventoryReceipt.outcome,
			EvidenceDigest: evidence.inventoryReceipt.evidenceDigest, CompletedAt: evidence.inventoryReceipt.completedAt,
		},
		EdgeHTTPLogReceipt: legacyEdgeHTTPLogReceiptDocument{
			EvidenceDigest:  evidence.edgeHTTPLogReceipt.evidenceDigest,
			CoverageScope:   evidence.edgeHTTPLogReceipt.coverageScope,
			Outcome:         evidence.edgeHTTPLogReceipt.outcome,
			ObservedHits:    evidence.edgeHTTPLogReceipt.observedHits,
			CoverageStarted: evidence.edgeHTTPLogReceipt.coverageStarted,
			CoverageEnded:   evidence.edgeHTTPLogReceipt.coverageEnded,
		},
	}
	for _, receipt := range evidence.drillReceipts {
		document.DrillReceipts = append(document.DrillReceipts, legacyRetirementReceiptDocument{
			Kind: receipt.kind, Outcome: receipt.outcome, EvidenceDigest: receipt.evidenceDigest, CompletedAt: receipt.completedAt,
		})
	}
	for _, window := range evidence.releaseWindows {
		document.ReleaseWindows = append(document.ReleaseWindows, legacyReleaseWindowDocument{
			ReleaseImageDigest: window.releaseImageDigest, DeploymentReceiptDigest: window.deploymentReceiptDigest,
			TelemetryContinuityReceiptDigest: window.telemetryContinuityReceiptDigest,
			EdgeHTTPLogReceiptDigest:         window.edgeHTTPLogReceiptDigest,
			StartedAt:                        window.startedAt, EndedAt: window.endedAt,
			TelemetryStartWatermark: legacyTelemetryWatermarkDocument{
				CapturedAt: window.telemetryStartWatermark.capturedAt, RecorderEpoch: window.telemetryStartWatermark.recorderEpoch,
				GapGeneration: window.telemetryStartWatermark.gapGeneration, GapOpen: window.telemetryStartWatermark.gapOpen,
				ContinuitySealDigest: window.telemetryStartWatermark.continuitySealDigest, ContinuitySealedAt: window.telemetryStartWatermark.continuitySealedAt,
				AttemptWatermark: window.telemetryStartWatermark.attemptWatermark,
				SuccessWatermark: window.telemetryStartWatermark.successWatermark, FailureWatermark: window.telemetryStartWatermark.failureWatermark,
				InFlight: window.telemetryStartWatermark.inFlight, RecorderStatus: window.telemetryStartWatermark.recorderStatus,
			},
			TelemetryEndWatermark: legacyTelemetryWatermarkDocument{
				CapturedAt: window.telemetryEndWatermark.capturedAt, RecorderEpoch: window.telemetryEndWatermark.recorderEpoch,
				GapGeneration: window.telemetryEndWatermark.gapGeneration, GapOpen: window.telemetryEndWatermark.gapOpen,
				ContinuitySealDigest: window.telemetryEndWatermark.continuitySealDigest, ContinuitySealedAt: window.telemetryEndWatermark.continuitySealedAt,
				AttemptWatermark: window.telemetryEndWatermark.attemptWatermark,
				SuccessWatermark: window.telemetryEndWatermark.successWatermark, FailureWatermark: window.telemetryEndWatermark.failureWatermark,
				InFlight: window.telemetryEndWatermark.inFlight, RecorderStatus: window.telemetryEndWatermark.recorderStatus,
			},
		})
	}
	return document
}

func testSHA256Digest(value int) string {
	return "sha256:" + fmt.Sprintf("%064x", value)
}

const (
	testLegacyEnvironment        = "production"
	testLegacyDeploymentUID      = "opshub-web-api-release-2026-09-05"
	testLegacyRecorderEpoch      = "01ARZ3NDEKTSV4RRFFQ69G5FAX"
	testLegacyDatabaseServerUUID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	testLegacyDatabaseName       = "opshub"
)

func testLegacyDatabaseIdentityDigest() string {
	digest := sha256.Sum256([]byte("mysql-v1\n" + testLegacyDatabaseServerUUID + "\n" + testLegacyDatabaseName))
	return "sha256:" + hex.EncodeToString(digest[:])
}
