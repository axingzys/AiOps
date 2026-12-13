// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
)

const (
	// DefaultLegacyRetirementObservationWindow is a protocol minimum, not a
	// caller preference. A release process cannot shorten it through config or
	// an API argument.
	DefaultLegacyRetirementObservationWindow = 14 * 24 * time.Hour

	legacyRetirementEvidenceSchemaVersion   = "legacy-retirement-v1"
	legacyRetirementEvidenceSignatureDomain = "opshub:kubernetes:legacy-retirement:v1"
	legacyRetirementEvidenceMaximumBytes    = 256 * 1024
	legacyRetirementDecisionEvidenceMaxAge  = 24 * time.Hour
	legacyEdgeHTTPLogCoverageScope          = "legacy-ui-api-all-methods-statuses"
	legacyEdgeHTTPLogZeroCallsOutcome       = "zero-calls"
)

var (
	sha256ReceiptPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	keyIDPattern         = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
	legacyEvidenceUID    = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)
	legacyEnvironment    = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)
	legacyDeploymentUID  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
)

// LegacyRetirementVerificationConfig contains verification-only material. The
// private signing key must remain outside OpsHub, so an application process
// cannot manufacture a green PR-13 attestation for itself.
type LegacyRetirementVerificationConfig struct {
	KeyID                  string
	PublicKey              ed25519.PublicKey
	Environment            string
	DeploymentUID          string
	DatabaseIdentityDigest string
}

// LegacyRetirementGateResult is intentionally only a decision and a list of
// blockers. It never exposes a deletion callback or an executable cleanup
// plan.
type LegacyRetirementGateResult struct {
	Eligible bool     `json:"eligible"`
	Blockers []string `json:"blockers"`
}

// LegacyRetirementGate can only obtain evidence through its sealed durable
// source. Callers cannot pass booleans, counters, a shortened window, or an
// arbitrary evidence provider to Evaluate.
type LegacyRetirementGate struct {
	source legacyRetirementDurableSource
	now    func() time.Time
}

// legacyRetirementDurableSource has an unexported method so implementations
// outside this package cannot satisfy it. The production constructor below
// always installs the concrete GORM-backed, signature-verifying source.
type legacyRetirementDurableSource interface {
	collectLegacyRetirementEvidence(context.Context, time.Time) (legacyRetirementEvidence, error)
}

// NewLegacyRetirementGate creates a read-only gate. It deliberately exposes no
// evidence writer: a separately controlled release-evidence process must append
// signed rows to k8s_addon_legacy_retirement_evidence.
func NewLegacyRetirementGate(db *gorm.DB, verification LegacyRetirementVerificationConfig) (*LegacyRetirementGate, error) {
	if db == nil {
		return nil, errors.New("legacy retirement evidence database is unavailable")
	}
	keyID := strings.TrimSpace(verification.KeyID)
	if !keyIDPattern.MatchString(keyID) {
		return nil, errors.New("legacy retirement verification key ID is invalid")
	}
	if len(verification.PublicKey) != ed25519.PublicKeySize {
		return nil, errors.New("legacy retirement verification public key is invalid")
	}
	environment := strings.TrimSpace(verification.Environment)
	if !legacyEnvironment.MatchString(environment) {
		return nil, errors.New("legacy retirement environment is invalid")
	}
	deploymentUID := strings.TrimSpace(verification.DeploymentUID)
	if !legacyDeploymentUID.MatchString(deploymentUID) {
		return nil, errors.New("legacy retirement deployment UID is invalid")
	}
	databaseIdentityDigest := strings.TrimSpace(verification.DatabaseIdentityDigest)
	if !sha256ReceiptPattern.MatchString(databaseIdentityDigest) {
		return nil, errors.New("legacy retirement database identity digest is invalid")
	}
	publicKey := append(ed25519.PublicKey(nil), verification.PublicKey...)
	return &LegacyRetirementGate{
		source: &gormLegacyRetirementDurableSource{
			db: db, keyID: keyID, publicKey: publicKey, environment: environment,
			deploymentUID: deploymentUID, databaseIdentityDigest: databaseIdentityDigest,
		},
		now: func() time.Time { return time.Now().UTC() },
	}, nil
}

// Evaluate is deliberately read-only. Missing, malformed, unsigned or future
// evidence returns an ineligible result and an error. There is no PR-13
// deletion executor in this package.
func (gate *LegacyRetirementGate) Evaluate(ctx context.Context) (LegacyRetirementGateResult, error) {
	if gate == nil || gate.source == nil || gate.now == nil {
		err := errors.New("legacy retirement gate is not configured")
		return legacyRetirementEvidenceUnavailableResult(err), err
	}
	verificationNow := gate.now().UTC()
	if verificationNow.IsZero() {
		err := errors.New("legacy retirement gate clock is unavailable")
		return legacyRetirementEvidenceUnavailableResult(err), err
	}
	evidence, err := gate.source.collectLegacyRetirementEvidence(ctx, verificationNow)
	if err != nil {
		return legacyRetirementEvidenceUnavailableResult(err), err
	}
	evaluationNow := gate.now().UTC()
	if evaluationNow.IsZero() || evaluationNow.Before(verificationNow) {
		err := errors.New("legacy retirement gate clock regressed")
		return legacyRetirementEvidenceUnavailableResult(err), err
	}
	return evaluateLegacyRetirementEvidence(evidence, evaluationNow), nil
}

func legacyRetirementEvidenceUnavailableResult(err error) LegacyRetirementGateResult {
	message := "PR-13 持久证据不可用或验签失败"
	if err != nil {
		message += ": " + err.Error()
	}
	return LegacyRetirementGateResult{Eligible: false, Blockers: []string{message}}
}

// The types below are private on purpose. A controller cannot construct one
// and hand it to the public gate. They are assembled only after a durable row
// has passed digest/signature verification and database-owned counters have
// been read in the same transaction.
type legacyRetirementEvidence struct {
	environment            string
	deploymentUID          string
	databaseIdentityDigest string
	releaseWindows         []legacyReleaseWindowEvidence
	database               LegacyDatabaseRetirementEvidence
	inventoryReceipt       legacyRetirementReceiptEvidence
	drillReceipts          []legacyRetirementReceiptEvidence
	edgeHTTPLogReceipt     legacyEdgeHTTPLogReceiptEvidence
	bundleGeneratedAt      time.Time
	bundleSignedAt         time.Time
	bundleEvidenceDigest   string
	decisionWatermark      legacyTelemetryWatermarkEvidence
	postWindowHTTPHits     uint64
}

type legacyReleaseWindowEvidence struct {
	releaseImageDigest               string
	deploymentReceiptDigest          string
	telemetryContinuityReceiptDigest string
	edgeHTTPLogReceiptDigest         string
	startedAt                        time.Time
	endedAt                          time.Time
	serverHTTPHits                   uint64
	telemetryStartWatermark          legacyTelemetryWatermarkEvidence
	telemetryEndWatermark            legacyTelemetryWatermarkEvidence
}

type legacyTelemetryWatermarkEvidence struct {
	capturedAt           time.Time
	recorderEpoch        string
	gapGeneration        uint64
	gapOpen              bool
	continuitySealDigest string
	continuitySealedAt   time.Time
	attemptWatermark     uint64
	successWatermark     uint64
	failureWatermark     uint64
	inFlight             uint64
	recorderStatus       string
}

type legacyRetirementReceiptEvidence struct {
	kind           string
	outcome        string
	evidenceDigest string
	completedAt    time.Time
}

type legacyEdgeHTTPLogReceiptEvidence struct {
	evidenceDigest  string
	coverageScope   string
	outcome         string
	observedHits    uint64
	coverageStarted time.Time
	coverageEnded   time.Time
}

func evaluateLegacyRetirementEvidence(evidence legacyRetirementEvidence, now time.Time) LegacyRetirementGateResult {
	blockers := make([]string, 0)
	if now.IsZero() {
		return LegacyRetirementGateResult{Eligible: false, Blockers: []string{"PR-13 门禁时间不可用"}}
	}
	if evidence.bundleEvidenceDigest == "" || evidence.bundleGeneratedAt.IsZero() || evidence.bundleSignedAt.IsZero() {
		blockers = append(blockers, "PR-13 签名证据包不完整")
	}
	if !legacyEnvironment.MatchString(evidence.environment) ||
		!legacyDeploymentUID.MatchString(evidence.deploymentUID) ||
		!sha256ReceiptPattern.MatchString(evidence.databaseIdentityDigest) {
		blockers = append(blockers, "PR-13 签名证据包未绑定有效的环境、部署和数据库身份")
	}
	if evidence.bundleGeneratedAt.After(now) || evidence.bundleSignedAt.After(now) {
		blockers = append(blockers, "PR-13 签名证据包来自未来时间")
	}
	if evidence.bundleGeneratedAt.After(evidence.bundleSignedAt) {
		blockers = append(blockers, "PR-13 证据生成时间晚于签名时间")
	}
	if now.Sub(evidence.bundleGeneratedAt) > legacyRetirementDecisionEvidenceMaxAge ||
		now.Sub(evidence.bundleSignedAt) > legacyRetirementDecisionEvidenceMaxAge {
		blockers = append(blockers, "PR-13 签名证据包已过期")
	}

	if len(evidence.releaseWindows) < 2 {
		blockers = append(blockers, "需要至少两个完整稳定发布观察窗口")
	}
	windows := append([]legacyReleaseWindowEvidence(nil), evidence.releaseWindows...)
	sort.Slice(windows, func(i, j int) bool { return windows[i].startedAt.Before(windows[j].startedAt) })
	seenImages := make(map[string]struct{}, len(windows))
	seenDeployments := make(map[string]struct{}, len(windows))
	var latestWindowEnd time.Time
	var earliestWindowStart time.Time
	var latestWindowWatermark legacyTelemetryWatermarkEvidence
	for index, window := range windows {
		label := fmt.Sprintf("window-%d", index+1)
		if sha256ReceiptPattern.MatchString(window.releaseImageDigest) {
			label = window.releaseImageDigest
		} else {
			blockers = append(blockers, fmt.Sprintf("发布窗口 %s 缺少有效 release image digest", label))
		}
		if _, duplicate := seenImages[window.releaseImageDigest]; duplicate && window.releaseImageDigest != "" {
			blockers = append(blockers, fmt.Sprintf("发布窗口 %s 与其他窗口使用相同 release image digest", label))
		}
		seenImages[window.releaseImageDigest] = struct{}{}
		if !sha256ReceiptPattern.MatchString(window.deploymentReceiptDigest) {
			blockers = append(blockers, fmt.Sprintf("发布窗口 %s 缺少有效 deploy receipt digest", label))
		}
		if _, duplicate := seenDeployments[window.deploymentReceiptDigest]; duplicate && window.deploymentReceiptDigest != "" {
			blockers = append(blockers, fmt.Sprintf("发布窗口 %s 与其他窗口使用相同 deploy receipt digest", label))
		}
		seenDeployments[window.deploymentReceiptDigest] = struct{}{}
		if !sha256ReceiptPattern.MatchString(window.telemetryContinuityReceiptDigest) {
			blockers = append(blockers, fmt.Sprintf("发布窗口 %s 缺少服务端遥测连续性凭据", label))
		}
		if !sha256ReceiptPattern.MatchString(window.edgeHTTPLogReceiptDigest) {
			blockers = append(blockers, fmt.Sprintf("发布窗口 %s 缺少权威边缘 HTTP 日志凭据", label))
		}
		if window.edgeHTTPLogReceiptDigest != evidence.edgeHTTPLogReceipt.evidenceDigest {
			blockers = append(blockers, fmt.Sprintf("发布窗口 %s 未绑定决策级边缘 HTTP 日志凭据", label))
		}
		if window.startedAt.IsZero() || window.endedAt.IsZero() || !window.endedAt.After(window.startedAt) ||
			window.endedAt.Sub(window.startedAt) < DefaultLegacyRetirementObservationWindow {
			blockers = append(blockers, fmt.Sprintf("发布窗口 %s 未达到 %s", label, DefaultLegacyRetirementObservationWindow))
		}
		if window.startedAt.After(now) || window.endedAt.After(now) {
			blockers = append(blockers, fmt.Sprintf("发布窗口 %s 尚未结束或结束时间来自未来", label))
		}
		if window.endedAt.After(evidence.bundleGeneratedAt) {
			blockers = append(blockers, fmt.Sprintf("发布窗口 %s 晚于证据生成时间", label))
		}
		if window.serverHTTPHits != 0 {
			blockers = append(blockers, fmt.Sprintf("发布窗口 %s 仍有服务端记录的旧入口调用", label))
		}
		blockers = append(blockers, validateLegacyTelemetryWatermarks(label, window, evidence.bundleGeneratedAt, now)...)
		if index > 0 && window.startedAt.Before(windows[index-1].endedAt) {
			blockers = append(blockers, fmt.Sprintf("发布窗口 %s 与前一窗口重叠", label))
		}
		if index > 0 {
			blockers = append(blockers, validateLegacyTelemetryCrossWindowContinuity(
				label, windows[index-1].telemetryEndWatermark, window.telemetryStartWatermark,
			)...)
		}
		if window.endedAt.After(latestWindowEnd) {
			latestWindowEnd = window.endedAt
			latestWindowWatermark = window.telemetryEndWatermark
		}
		if earliestWindowStart.IsZero() || window.startedAt.Before(earliestWindowStart) {
			earliestWindowStart = window.startedAt
		}
	}
	if !sha256ReceiptPattern.MatchString(evidence.edgeHTTPLogReceipt.evidenceDigest) ||
		evidence.edgeHTTPLogReceipt.coverageScope != legacyEdgeHTTPLogCoverageScope ||
		evidence.edgeHTTPLogReceipt.outcome != legacyEdgeHTTPLogZeroCallsOutcome ||
		evidence.edgeHTTPLogReceipt.observedHits != 0 ||
		evidence.edgeHTTPLogReceipt.coverageStarted.IsZero() ||
		evidence.edgeHTTPLogReceipt.coverageEnded.IsZero() ||
		evidence.edgeHTTPLogReceipt.coverageStarted.After(earliestWindowStart) ||
		!evidence.edgeHTTPLogReceipt.coverageEnded.Equal(evidence.bundleGeneratedAt) ||
		evidence.edgeHTTPLogReceipt.coverageEnded.After(now) {
		blockers = append(blockers, "权威边缘 HTTP 零调用凭据未覆盖全部稳定窗口至证据生成时刻")
	}

	if evidence.database.CapturedAt.IsZero() || evidence.database.CapturedAt.After(now) ||
		(!latestWindowEnd.IsZero() && evidence.database.CapturedAt.Before(latestWindowEnd)) {
		blockers = append(blockers, "旧数据映射与任务快照未在观察窗口结束后完成")
	}
	if evidence.database.UnmappedLegacyIDs != 0 {
		blockers = append(blockers, "仍有旧 ID 未生成映射或迁移问题")
	}
	if evidence.database.OpenMigrationIssues != 0 {
		blockers = append(blockers, "仍有未关闭的迁移问题")
	}
	if evidence.database.PendingOrRunningTasks != 0 {
		blockers = append(blockers, "仍有 Pending/Running 旧任务")
	}
	if !latestWindowEnd.IsZero() {
		if evidence.postWindowHTTPHits != 0 {
			blockers = append(blockers, "最近稳定窗口结束后仍有服务端记录的旧入口调用")
		}
		blockers = append(blockers, validateLegacyTelemetryContinuation(
			"最近稳定窗口结束后", latestWindowWatermark, evidence.decisionWatermark,
		)...)
	}

	blockers = append(blockers, validateLegacyRetirementReceipt(
		evidence.inventoryReceipt, "inventory-reconciliation", "matched", now, "数据库与集群 live inventory 尚未核对一致",
	)...)
	if !latestWindowEnd.IsZero() && evidence.inventoryReceipt.completedAt.Before(latestWindowEnd) {
		blockers = append(blockers, "数据库与集群 live inventory 凭据早于最近稳定窗口")
	}
	if evidence.inventoryReceipt.completedAt.After(evidence.bundleGeneratedAt) {
		blockers = append(blockers, "数据库与集群 live inventory 凭据晚于证据包生成时间")
	}
	requiredDrills := map[string]string{
		"backup-restore":    "备份恢复演练未通过",
		"mixed-version":     "混合版本演练未通过",
		"ownership-switch":  "ownership 切换演练未通过",
		"disaster-rollback": "灾难回滚演练未通过",
	}
	seenDrills := make(map[string]uint64, len(requiredDrills))
	for _, receipt := range evidence.drillReceipts {
		message, known := requiredDrills[receipt.kind]
		if !known {
			blockers = append(blockers, "存在未知的 PR-13 演练凭据: "+receipt.kind)
			continue
		}
		seenDrills[receipt.kind]++
		blockers = append(blockers, validateLegacyRetirementReceipt(receipt, receipt.kind, "passed", now, message)...)
		if receipt.completedAt.After(evidence.bundleGeneratedAt) {
			blockers = append(blockers, "PR-13 演练凭据晚于证据包生成时间: "+receipt.kind)
		}
	}
	for kind, message := range requiredDrills {
		if seenDrills[kind] == 0 {
			blockers = append(blockers, message)
		} else if seenDrills[kind] > 1 {
			blockers = append(blockers, "PR-13 演练凭据重复: "+kind)
		}
	}
	return LegacyRetirementGateResult{Eligible: len(blockers) == 0, Blockers: blockers}
}

func validateLegacyRetirementReceipt(receipt legacyRetirementReceiptEvidence, expectedKind, expectedOutcome string, now time.Time, blocker string) []string {
	if receipt.kind != expectedKind || receipt.outcome != expectedOutcome ||
		!sha256ReceiptPattern.MatchString(receipt.evidenceDigest) || receipt.completedAt.IsZero() || receipt.completedAt.After(now) {
		return []string{blocker}
	}
	return nil
}

func validateLegacyTelemetryWatermarks(label string, window legacyReleaseWindowEvidence, bundleGeneratedAt, now time.Time) []string {
	start := window.telemetryStartWatermark
	end := window.telemetryEndWatermark
	blockers := make([]string, 0)
	if start.capturedAt.IsZero() || start.capturedAt.After(window.startedAt) ||
		end.capturedAt.IsZero() || end.capturedAt.Before(window.endedAt) {
		blockers = append(blockers, fmt.Sprintf("发布窗口 %s 的遥测 watermark 未完整覆盖观察区间", label))
	}
	if start.capturedAt.After(bundleGeneratedAt) || end.capturedAt.After(bundleGeneratedAt) ||
		start.capturedAt.After(now) || end.capturedAt.After(now) {
		blockers = append(blockers, fmt.Sprintf("发布窗口 %s 的遥测 watermark 晚于证据生成或门槛时间", label))
	}
	if !legacyEvidenceUID.MatchString(start.recorderEpoch) || start.recorderEpoch != end.recorderEpoch ||
		start.gapGeneration == 0 || start.gapGeneration != end.gapGeneration ||
		start.gapOpen || end.gapOpen {
		blockers = append(blockers, fmt.Sprintf("发布窗口 %s 未处于同一无缺口 recorder epoch", label))
	}
	if !sha256ReceiptPattern.MatchString(start.continuitySealDigest) ||
		start.continuitySealDigest != end.continuitySealDigest ||
		start.continuitySealDigest != window.telemetryContinuityReceiptDigest ||
		start.continuitySealedAt.IsZero() || !start.continuitySealedAt.Equal(end.continuitySealedAt) ||
		start.continuitySealedAt.After(start.capturedAt) || start.continuitySealedAt.After(bundleGeneratedAt) ||
		start.continuitySealedAt.After(now) {
		blockers = append(blockers, fmt.Sprintf("发布窗口 %s 缺少匹配的人工签名连续性 seal", label))
	}
	if start.recorderStatus != "healthy" || end.recorderStatus != "healthy" || start.inFlight != 0 || end.inFlight != 0 {
		blockers = append(blockers, fmt.Sprintf("发布窗口 %s 的遥测 watermark 显示记录器不健康", label))
	}
	if end.attemptWatermark < start.attemptWatermark ||
		end.successWatermark < start.successWatermark ||
		end.failureWatermark < start.failureWatermark {
		blockers = append(blockers, fmt.Sprintf("发布窗口 %s 的遥测 watermark 发生回退", label))
		return blockers
	}
	attempts := end.attemptWatermark - start.attemptWatermark
	successes := end.successWatermark - start.successWatermark
	failures := end.failureWatermark - start.failureWatermark
	if failures != 0 || attempts != successes {
		blockers = append(blockers, fmt.Sprintf("发布窗口 %s 存在未成功持久化的旧入口遥测", label))
	}
	return blockers
}

func validateLegacyTelemetryCrossWindowContinuity(label string, previousEnd, nextStart legacyTelemetryWatermarkEvidence) []string {
	blockers := make([]string, 0)
	if nextStart.capturedAt.Before(previousEnd.capturedAt) ||
		nextStart.recorderEpoch != previousEnd.recorderEpoch ||
		nextStart.gapGeneration != previousEnd.gapGeneration ||
		nextStart.continuitySealDigest != previousEnd.continuitySealDigest ||
		!nextStart.continuitySealedAt.Equal(previousEnd.continuitySealedAt) {
		blockers = append(blockers, fmt.Sprintf("发布窗口 %s 与前一窗口的 recorder epoch 不连续", label))
	}
	if nextStart.attemptWatermark < previousEnd.attemptWatermark ||
		nextStart.successWatermark < previousEnd.successWatermark ||
		nextStart.failureWatermark < previousEnd.failureWatermark {
		blockers = append(blockers, fmt.Sprintf("发布窗口 %s 与前一窗口之间的遥测 watermark 发生回退", label))
	}
	return blockers
}

func validateLegacyTelemetryContinuation(label string, start, end legacyTelemetryWatermarkEvidence) []string {
	blockers := make([]string, 0)
	if end.capturedAt.IsZero() || end.capturedAt.Before(start.capturedAt) ||
		end.recorderStatus != "healthy" || end.inFlight != 0 || end.gapOpen ||
		end.recorderEpoch != start.recorderEpoch || end.gapGeneration != start.gapGeneration ||
		end.continuitySealDigest != start.continuitySealDigest ||
		!end.continuitySealedAt.Equal(start.continuitySealedAt) {
		blockers = append(blockers, label+"的服务端遥测记录器不健康")
	}
	if end.attemptWatermark < start.attemptWatermark || end.successWatermark < start.successWatermark || end.failureWatermark < start.failureWatermark {
		blockers = append(blockers, label+"的服务端遥测 watermark 发生回退")
		return blockers
	}
	if end.failureWatermark-start.failureWatermark != 0 ||
		end.attemptWatermark-start.attemptWatermark != end.successWatermark-start.successWatermark {
		blockers = append(blockers, label+"存在未成功持久化的服务端遥测")
	}
	return blockers
}

type legacyRetirementEvidenceEnvelopeRow struct {
	ID              uint64    `gorm:"column:id"`
	EvidenceUID     string    `gorm:"column:evidence_uid"`
	SchemaVersion   string    `gorm:"column:schema_version"`
	KeyID           string    `gorm:"column:key_id"`
	EvidenceJSON    string    `gorm:"column:evidence_json"`
	EvidenceDigest  string    `gorm:"column:evidence_digest"`
	Signature       []byte    `gorm:"column:signature"`
	SignedAtRFC3339 string    `gorm:"column:signed_at_rfc3339"`
	SignedAt        time.Time `gorm:"-"`
}

type legacyRetirementEvidenceDocument struct {
	SchemaVersion           string                            `json:"schemaVersion"`
	Environment             string                            `json:"environment"`
	DeploymentUID           string                            `json:"deploymentUid"`
	DatabaseIdentityDigest  string                            `json:"databaseIdentityDigest"`
	GeneratedAt             time.Time                         `json:"generatedAt"`
	ReleaseWindows          []legacyReleaseWindowDocument     `json:"releaseWindows"`
	InventoryReconciliation legacyRetirementReceiptDocument   `json:"inventoryReconciliation"`
	DrillReceipts           []legacyRetirementReceiptDocument `json:"drillReceipts"`
	EdgeHTTPLogReceipt      legacyEdgeHTTPLogReceiptDocument  `json:"edgeHttpLogReceipt"`
}

type legacyReleaseWindowDocument struct {
	ReleaseImageDigest               string                           `json:"releaseImageDigest"`
	DeploymentReceiptDigest          string                           `json:"deploymentReceiptDigest"`
	TelemetryContinuityReceiptDigest string                           `json:"telemetryContinuityReceiptDigest"`
	EdgeHTTPLogReceiptDigest         string                           `json:"edgeHttpLogReceiptDigest"`
	StartedAt                        time.Time                        `json:"startedAt"`
	EndedAt                          time.Time                        `json:"endedAt"`
	TelemetryStartWatermark          legacyTelemetryWatermarkDocument `json:"telemetryStartWatermark"`
	TelemetryEndWatermark            legacyTelemetryWatermarkDocument `json:"telemetryEndWatermark"`
}

type legacyTelemetryWatermarkDocument struct {
	CapturedAt           time.Time `json:"capturedAt"`
	RecorderEpoch        string    `json:"recorderEpoch"`
	GapGeneration        uint64    `json:"gapGeneration"`
	GapOpen              bool      `json:"gapOpen"`
	ContinuitySealDigest string    `json:"continuitySealDigest"`
	ContinuitySealedAt   time.Time `json:"continuitySealedAt"`
	AttemptWatermark     uint64    `json:"attemptWatermark"`
	SuccessWatermark     uint64    `json:"successWatermark"`
	FailureWatermark     uint64    `json:"failureWatermark"`
	InFlight             uint64    `json:"inFlight"`
	RecorderStatus       string    `json:"recorderStatus"`
}

type legacyRetirementReceiptDocument struct {
	Kind           string    `json:"kind"`
	Outcome        string    `json:"outcome"`
	EvidenceDigest string    `json:"evidenceDigest"`
	CompletedAt    time.Time `json:"completedAt"`
}

type legacyEdgeHTTPLogReceiptDocument struct {
	EvidenceDigest  string    `json:"evidenceDigest"`
	CoverageScope   string    `json:"coverageScope"`
	Outcome         string    `json:"outcome"`
	ObservedHits    uint64    `json:"observedHits"`
	CoverageStarted time.Time `json:"coverageStartedAt"`
	CoverageEnded   time.Time `json:"coverageEndedAt"`
}

type gormLegacyRetirementDurableSource struct {
	db                     *gorm.DB
	keyID                  string
	publicKey              ed25519.PublicKey
	environment            string
	deploymentUID          string
	databaseIdentityDigest string
}

type legacyTelemetryRecorderDecisionRow struct {
	RecorderEpoch             string  `gorm:"column:recorder_epoch"`
	GapGeneration             uint64  `gorm:"column:gap_generation"`
	GapOpen                   bool    `gorm:"column:gap_open"`
	ContinuitySealDigest      *string `gorm:"column:continuity_seal_digest"`
	ContinuitySealedAtRFC3339 string  `gorm:"column:continuity_sealed_at_rfc3339"`
	AttemptWatermark          uint64  `gorm:"column:attempt_watermark"`
	SuccessWatermark          uint64  `gorm:"column:success_watermark"`
	FailureWatermark          uint64  `gorm:"column:failure_watermark"`
	InFlight                  uint64  `gorm:"column:in_flight"`
	Healthy                   bool    `gorm:"column:healthy"`
}

type legacyDatabaseIdentityRow struct {
	ServerUUID   string `gorm:"column:server_uuid"`
	DatabaseName string `gorm:"column:database_name"`
}

func collectLegacyDatabaseIdentityDigest(db *gorm.DB) (string, error) {
	if db == nil {
		return "", errors.New("legacy retirement database identity is unavailable")
	}
	var row legacyDatabaseIdentityRow
	result := db.Raw(`SELECT @@server_uuid AS server_uuid, DATABASE() AS database_name`).Scan(&row)
	if result.Error != nil {
		return "", fmt.Errorf("read legacy retirement database identity: %w", result.Error)
	}
	serverUUID := strings.ToLower(strings.TrimSpace(row.ServerUUID))
	databaseName := strings.TrimSpace(row.DatabaseName)
	if result.RowsAffected != 1 || serverUUID == "" || databaseName == "" {
		return "", errors.New("legacy retirement database identity is incomplete")
	}
	digest := sha256.Sum256([]byte(strings.Join([]string{"mysql-v1", serverUUID, databaseName}, "\n")))
	return "sha256:" + hex.EncodeToString(digest[:]), nil
}

func (source *gormLegacyRetirementDurableSource) collectLegacyRetirementEvidence(ctx context.Context, now time.Time) (legacyRetirementEvidence, error) {
	if source == nil || source.db == nil || len(source.publicKey) != ed25519.PublicKeySize || !keyIDPattern.MatchString(source.keyID) ||
		!legacyEnvironment.MatchString(source.environment) || !legacyDeploymentUID.MatchString(source.deploymentUID) ||
		!sha256ReceiptPattern.MatchString(source.databaseIdentityDigest) {
		return legacyRetirementEvidence{}, errors.New("legacy retirement durable source is not configured")
	}
	var collected legacyRetirementEvidence
	err := source.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Lock the recorder state before establishing any consistent-read
		// snapshot. Begin and Complete both update/lock this row first, so a
		// request that started before this boundary is either fully visible or is
		// represented by in_flight. New requests wait until this read-only gate
		// snapshot has completed.
		var decisionState legacyTelemetryRecorderDecisionRow
		stateResult := tx.Raw(`SELECT recorder_epoch, gap_generation, gap_open,
continuity_seal_digest,
DATE_FORMAT(continuity_sealed_at, '%Y-%m-%dT%H:%i:%s.%fZ') AS continuity_sealed_at_rfc3339,
attempt_watermark, success_watermark,
failure_watermark, in_flight, healthy
FROM k8s_addon_legacy_telemetry_recorder_state
WHERE singleton_key = ?
FOR SHARE`, legacyTelemetryRecorderSingletonKey).Scan(&decisionState)
		if stateResult.Error != nil {
			return fmt.Errorf("read legacy telemetry recorder decision state: %w", stateResult.Error)
		}
		if stateResult.RowsAffected != 1 {
			return errors.New("legacy telemetry recorder decision state is missing")
		}
		capturedAt, err := readLegacyDatabaseNowUTC(tx)
		if err != nil {
			return err
		}
		databaseIdentityDigest, err := collectLegacyDatabaseIdentityDigest(tx)
		if err != nil {
			return err
		}
		if databaseIdentityDigest != source.databaseIdentityDigest {
			return errors.New("legacy retirement database identity does not match pinned configuration")
		}

		var row legacyRetirementEvidenceEnvelopeRow
		result := tx.Raw(`SELECT id, evidence_uid, schema_version, key_id, evidence_json,
evidence_digest, signature,
DATE_FORMAT(signed_at, '%Y-%m-%dT%H:%i:%s.%fZ') AS signed_at_rfc3339
FROM k8s_addon_legacy_retirement_evidence
ORDER BY signed_at DESC, id DESC
LIMIT 1
FOR SHARE`).Scan(&row)
		if result.Error != nil {
			return fmt.Errorf("read signed legacy retirement evidence: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return errors.New("signed legacy retirement evidence is missing")
		}
		row.SignedAt, err = parseNullableLegacyRFC3339UTC(row.SignedAtRFC3339)
		if err != nil || row.SignedAt.IsZero() {
			return errors.New("signed legacy retirement evidence time is invalid")
		}
		document, err := verifyLegacyRetirementEvidenceEnvelope(
			row, source.keyID, source.publicKey, source.environment, source.deploymentUID,
			source.databaseIdentityDigest, now,
		)
		if err != nil {
			return err
		}
		databaseEvidence, err := collectLegacyDatabaseRetirementEvidenceWithDBAt(tx, capturedAt)
		if err != nil {
			return err
		}
		settled := decisionState.AttemptWatermark >= decisionState.SuccessWatermark &&
			decisionState.AttemptWatermark-decisionState.SuccessWatermark == decisionState.FailureWatermark
		sealedAt, err := parseNullableLegacyRFC3339UTC(decisionState.ContinuitySealedAtRFC3339)
		if err != nil {
			return err
		}
		sealDigest := stringValue(decisionState.ContinuitySealDigest)
		sealed := legacyEvidenceUID.MatchString(decisionState.RecorderEpoch) && decisionState.GapGeneration > 0 &&
			!decisionState.GapOpen && sha256ReceiptPattern.MatchString(sealDigest) && !sealedAt.IsZero() && !sealedAt.After(capturedAt)
		decisionStatus := "unhealthy"
		if decisionState.Healthy && decisionState.InFlight == 0 && settled && sealed {
			decisionStatus = "healthy"
		}
		assembled := legacyRetirementEvidence{
			environment:            document.Environment,
			deploymentUID:          document.DeploymentUID,
			databaseIdentityDigest: document.DatabaseIdentityDigest,
			database:               databaseEvidence,
			bundleGeneratedAt:      document.GeneratedAt,
			bundleSignedAt:         row.SignedAt,
			bundleEvidenceDigest:   row.EvidenceDigest,
			inventoryReceipt:       legacyRetirementReceiptFromDocument(document.InventoryReconciliation),
			edgeHTTPLogReceipt: legacyEdgeHTTPLogReceiptEvidence{
				evidenceDigest:  document.EdgeHTTPLogReceipt.EvidenceDigest,
				coverageScope:   document.EdgeHTTPLogReceipt.CoverageScope,
				outcome:         document.EdgeHTTPLogReceipt.Outcome,
				observedHits:    document.EdgeHTTPLogReceipt.ObservedHits,
				coverageStarted: document.EdgeHTTPLogReceipt.CoverageStarted,
				coverageEnded:   document.EdgeHTTPLogReceipt.CoverageEnded,
			},
			drillReceipts:  make([]legacyRetirementReceiptEvidence, 0, len(document.DrillReceipts)),
			releaseWindows: make([]legacyReleaseWindowEvidence, 0, len(document.ReleaseWindows)),
			decisionWatermark: legacyTelemetryWatermarkEvidence{
				capturedAt: capturedAt, recorderEpoch: decisionState.RecorderEpoch,
				gapGeneration: decisionState.GapGeneration, gapOpen: decisionState.GapOpen,
				continuitySealDigest: sealDigest, continuitySealedAt: sealedAt,
				attemptWatermark: decisionState.AttemptWatermark,
				successWatermark: decisionState.SuccessWatermark, failureWatermark: decisionState.FailureWatermark,
				inFlight: decisionState.InFlight, recorderStatus: decisionStatus,
			},
		}
		for _, receipt := range document.DrillReceipts {
			assembled.drillReceipts = append(assembled.drillReceipts, legacyRetirementReceiptFromDocument(receipt))
		}
		var latestWindowEnd time.Time
		for _, window := range document.ReleaseWindows {
			var serverHTTPHits uint64
			// SPA_REDIRECT is best-effort client telemetry and is deliberately
			// excluded. Only the begin-before-handler server recorder is an
			// authoritative zero-call fact for the retirement gate.
			query := tx.Raw(`SELECT COALESCE(SUM(hit_count), 0) AS server_http_hits
	FROM k8s_addon_legacy_endpoint_hits
	WHERE method <> 'SPA_REDIRECT'
	  AND first_seen_at <= ?
	  AND last_seen_at >= ?`, window.EndedAt, window.StartedAt).Scan(&serverHTTPHits)
			if query.Error != nil {
				return fmt.Errorf("read legacy server HTTP telemetry: %w", query.Error)
			}
			if query.RowsAffected != 1 {
				return errors.New("legacy server HTTP telemetry aggregate is incomplete")
			}
			assembled.releaseWindows = append(assembled.releaseWindows, legacyReleaseWindowEvidence{
				releaseImageDigest:               window.ReleaseImageDigest,
				deploymentReceiptDigest:          window.DeploymentReceiptDigest,
				telemetryContinuityReceiptDigest: window.TelemetryContinuityReceiptDigest,
				edgeHTTPLogReceiptDigest:         window.EdgeHTTPLogReceiptDigest,
				startedAt:                        window.StartedAt,
				endedAt:                          window.EndedAt,
				serverHTTPHits:                   serverHTTPHits,
				telemetryStartWatermark:          legacyTelemetryWatermarkFromDocument(window.TelemetryStartWatermark),
				telemetryEndWatermark:            legacyTelemetryWatermarkFromDocument(window.TelemetryEndWatermark),
			})
			if window.EndedAt.After(latestWindowEnd) {
				latestWindowEnd = window.EndedAt
			}
		}
		if !latestWindowEnd.IsZero() {
			postWindowQuery := tx.Raw(`SELECT COALESCE(SUM(hit_count), 0) AS server_http_hits
	FROM k8s_addon_legacy_endpoint_hits
	WHERE method <> 'SPA_REDIRECT'
	  AND first_seen_at <= ?
	  AND last_seen_at >= ?`, capturedAt, latestWindowEnd).Scan(&assembled.postWindowHTTPHits)
			if postWindowQuery.Error != nil {
				return fmt.Errorf("read post-window legacy server HTTP telemetry: %w", postWindowQuery.Error)
			}
			if postWindowQuery.RowsAffected != 1 {
				return errors.New("post-window legacy server HTTP telemetry aggregate is incomplete")
			}
		}
		collected = assembled
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return legacyRetirementEvidence{}, err
	}
	return collected, nil
}

func verifyLegacyRetirementEvidenceEnvelope(
	row legacyRetirementEvidenceEnvelopeRow,
	expectedKeyID string,
	publicKey ed25519.PublicKey,
	expectedEnvironment string,
	expectedDeploymentUID string,
	expectedDatabaseIdentityDigest string,
	now time.Time,
) (legacyRetirementEvidenceDocument, error) {
	if row.SchemaVersion != legacyRetirementEvidenceSchemaVersion || row.KeyID != expectedKeyID || row.SignedAt.IsZero() || row.SignedAt.After(now) {
		return legacyRetirementEvidenceDocument{}, errors.New("legacy retirement evidence envelope metadata is invalid")
	}
	if !legacyEvidenceUID.MatchString(row.EvidenceUID) || len(row.EvidenceJSON) == 0 || len(row.EvidenceJSON) > legacyRetirementEvidenceMaximumBytes {
		return legacyRetirementEvidenceDocument{}, errors.New("legacy retirement evidence envelope is incomplete")
	}
	computedDigest := sha256.Sum256([]byte(row.EvidenceJSON))
	if len(row.EvidenceDigest) != sha256.Size*2 || row.EvidenceDigest != strings.ToLower(row.EvidenceDigest) {
		return legacyRetirementEvidenceDocument{}, errors.New("legacy retirement evidence digest is not canonical")
	}
	claimedDigest, err := hex.DecodeString(row.EvidenceDigest)
	if err != nil || len(claimedDigest) != sha256.Size || subtle.ConstantTimeCompare(computedDigest[:], claimedDigest) != 1 {
		return legacyRetirementEvidenceDocument{}, errors.New("legacy retirement evidence digest mismatch")
	}
	if len(row.Signature) != ed25519.SignatureSize || !ed25519.Verify(publicKey, legacyRetirementSignatureMessage(row), row.Signature) {
		return legacyRetirementEvidenceDocument{}, errors.New("legacy retirement evidence signature is invalid")
	}
	decoder := json.NewDecoder(io.LimitReader(strings.NewReader(row.EvidenceJSON), legacyRetirementEvidenceMaximumBytes+1))
	decoder.DisallowUnknownFields()
	var document legacyRetirementEvidenceDocument
	if err := decoder.Decode(&document); err != nil {
		return legacyRetirementEvidenceDocument{}, fmt.Errorf("decode legacy retirement evidence: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return legacyRetirementEvidenceDocument{}, errors.New("legacy retirement evidence must contain one JSON object")
	}
	if document.SchemaVersion != row.SchemaVersion || document.GeneratedAt.IsZero() || document.GeneratedAt.After(row.SignedAt) || document.GeneratedAt.After(now) {
		return legacyRetirementEvidenceDocument{}, errors.New("legacy retirement evidence document metadata is invalid")
	}
	if document.Environment != expectedEnvironment || document.DeploymentUID != expectedDeploymentUID ||
		document.DatabaseIdentityDigest != expectedDatabaseIdentityDigest {
		return legacyRetirementEvidenceDocument{}, errors.New("legacy retirement evidence scope does not match this deployment")
	}
	return document, nil
}

func legacyRetirementSignatureMessage(row legacyRetirementEvidenceEnvelopeRow) []byte {
	return []byte(strings.Join([]string{
		legacyRetirementEvidenceSignatureDomain,
		row.EvidenceUID,
		row.SchemaVersion,
		row.KeyID,
		row.SignedAt.UTC().Format(time.RFC3339Nano),
		strings.ToLower(row.EvidenceDigest),
	}, "\n"))
}

func legacyRetirementReceiptFromDocument(receipt legacyRetirementReceiptDocument) legacyRetirementReceiptEvidence {
	return legacyRetirementReceiptEvidence{
		kind: receipt.Kind, outcome: receipt.Outcome, evidenceDigest: receipt.EvidenceDigest, completedAt: receipt.CompletedAt,
	}
}

func legacyTelemetryWatermarkFromDocument(watermark legacyTelemetryWatermarkDocument) legacyTelemetryWatermarkEvidence {
	return legacyTelemetryWatermarkEvidence{
		capturedAt: watermark.CapturedAt, recorderEpoch: watermark.RecorderEpoch,
		gapGeneration: watermark.GapGeneration, gapOpen: watermark.GapOpen,
		continuitySealDigest: watermark.ContinuitySealDigest, continuitySealedAt: watermark.ContinuitySealedAt,
		attemptWatermark: watermark.AttemptWatermark,
		successWatermark: watermark.SuccessWatermark, failureWatermark: watermark.FailureWatermark,
		inFlight: watermark.InFlight, recorderStatus: watermark.RecorderStatus,
	}
}

var _ legacyRetirementDurableSource = (*gormLegacyRetirementDurableSource)(nil)
