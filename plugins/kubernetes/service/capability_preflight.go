// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/lifecycle"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"gorm.io/gorm"
)

const (
	DefaultCapabilityPreflightTTL = 10 * time.Minute
	MaximumCapabilityPreflightTTL = 30 * time.Minute
)

var (
	ErrCapabilityPreflightDisabled            = errors.New("capability preflight is disabled")
	ErrCapabilityPreflightInvalid             = errors.New("capability preflight request is invalid")
	ErrCapabilityPreflightInlineSecret        = errors.New("inline secret material is forbidden")
	ErrCapabilityPreflightNotFound            = errors.New("capability preflight receipt not found")
	ErrCapabilityPreflightExpired             = errors.New("capability preflight receipt expired")
	ErrCapabilityPreflightIdempotencyConflict = errors.New("capability preflight idempotency conflict")
	ErrCapabilityPreflightEvidenceUnsafe      = errors.New("capability preflight evidence is unsafe")
)

var (
	capabilityPreflightUIDPattern    = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)
	capabilityPreflightKeyPattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,158}[a-z0-9]$|^[a-z0-9]$`)
	capabilityPreflightDigestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
	capabilityPreflightSafeCode      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
)

// CapabilityPreflightGate is deliberately injected by the isolated kind
// overlay. A nil gate, a gate error, or an unlisted pair denies the request.
type CapabilityPreflightGate interface {
	AllowsPreflight(ctx context.Context, clusterID uint64, packageKey string) (bool, error)
}

type CapabilityPreflightTarget struct {
	ClusterID  uint64
	PackageKey string
}

// StaticKindCapabilityPreflightGate is an exact cluster/package pair
// allowlist. Cluster names are intentionally not accepted as evidence that a
// target is kind.
type StaticKindCapabilityPreflightGate struct {
	targets map[string]struct{}
}

func NewStaticKindCapabilityPreflightGate(targets ...CapabilityPreflightTarget) *StaticKindCapabilityPreflightGate {
	gate := &StaticKindCapabilityPreflightGate{targets: make(map[string]struct{}, len(targets))}
	for _, target := range targets {
		packageKey := normalizeCapabilityPreflightPackageKey(target.PackageKey)
		if target.ClusterID == 0 || !capabilityPreflightKeyPattern.MatchString(packageKey) {
			continue
		}
		gate.targets[capabilityPreflightGateKey(target.ClusterID, packageKey)] = struct{}{}
	}
	return gate
}

func (g *StaticKindCapabilityPreflightGate) AllowsPreflight(_ context.Context, clusterID uint64, packageKey string) (bool, error) {
	if g == nil {
		return false, nil
	}
	_, allowed := g.targets[capabilityPreflightGateKey(clusterID, normalizeCapabilityPreflightPackageKey(packageKey))]
	return allowed, nil
}

func capabilityPreflightGateKey(clusterID uint64, packageKey string) string {
	return strconv.FormatUint(clusterID, 10) + "\x00" + packageKey
}

type CapabilityPreflightIntent struct {
	PackageKey       string                `json:"packageKey"`
	PackageVersion   string                `json:"packageVersionId"`
	Action           capability.ActionName `json:"action"`
	Target           json.RawMessage       `json:"target"`
	Values           json.RawMessage       `json:"values"`
	SecretReferences []string              `json:"secretRefs"`
}

type CapabilityPreflightCreateRequest struct {
	ClusterID      uint64
	ActorID        uint64
	ActorName      string
	IdempotencyKey string
	Intent         CapabilityPreflightIntent
}

type CapabilityPreflightResolveRequest struct {
	ClusterID uint64
	ActorID   uint64
	ActorName string
	Intent    CapabilityPreflightIntent
}

// ResolvedCapabilityPreflight is produced by the package/artifact resolver.
// The resolver is responsible for selecting an immutable artifact and the
// executor identity; callers cannot send either over HTTP.
type ResolvedCapabilityPreflight struct {
	PackageKey        string
	PackageVersionID  uint64
	PackageVersionUID string
	ArtifactDigest    string
	InstallationID    *uint64
	BaseRevisionID    *uint64
	BaseGeneration    uint64
	// EffectiveTarget is a server-derived replacement for the caller target.
	// Exceptional actions use it to bind authoritative lineage/baseline
	// evidence into the signed receipt without trusting client-supplied keys.
	EffectiveTarget json.RawMessage
	// ExpectedResourceInventoryJSON, when present, must exactly match the
	// deterministic chart render before a receipt can be persisted.
	ExpectedResourceInventoryJSON string
	Request                       lifecycle.PreflightRequest
}

type CapabilityPreflightResolver interface {
	Resolve(ctx context.Context, request CapabilityPreflightResolveRequest) (ResolvedCapabilityPreflight, error)
}

type CapabilityPreflightChangeType string

const (
	CapabilityPreflightChangeCreate    CapabilityPreflightChangeType = "Create"
	CapabilityPreflightChangeUpdate    CapabilityPreflightChangeType = "Update"
	CapabilityPreflightChangeUnchanged CapabilityPreflightChangeType = "Unchanged"
	CapabilityPreflightChangeConflict  CapabilityPreflightChangeType = "Conflict"
	CapabilityPreflightChangeUnknown   CapabilityPreflightChangeType = "Unknown"
	CapabilityPreflightChangeDelete    CapabilityPreflightChangeType = "Delete"
	CapabilityPreflightChangeRetain    CapabilityPreflightChangeType = "Retain"
)

type CapabilityPreflightChangeDecision struct {
	ResourceIdentity string
	ChangeType       CapabilityPreflightChangeType
	Summary          string
}

type CapabilityPreflightChangeSummarizer interface {
	Summarize(ctx context.Context, objects []lifecycle.RenderedObject) ([]CapabilityPreflightChangeDecision, error)
}

type scopedCapabilityPreflightChangeSummarizer interface {
	SummarizeScoped(ctx context.Context, scope capability.AuthorizationScope, objects []lifecycle.RenderedObject) ([]CapabilityPreflightChangeDecision, error)
}

type CapabilityPreflightRunResult struct {
	Result                     lifecycle.PreflightResult
	Bundle                     lifecycle.RenderedBundle // chart-only execution bundle
	DisplayBundle              lifecycle.RenderedBundle // chart plus server-derived, material-free metadata
	Changes                    []CapabilityPreflightChangeDecision
	ServerPrivatePhaseEvidence *lifecycle.ServerPrivatePhaseEvidence
}

type CapabilityPreflightRunner interface {
	Run(ctx context.Context, request lifecycle.PreflightRequest) (CapabilityPreflightRunResult, error)
}

// LifecycleCapabilityPreflightRunner is the production adapter. It always runs
// lifecycle.PreflightEngine first, then renders once more and requires the
// display digest to remain identical before producing display-only evidence.
type LifecycleCapabilityPreflightRunner struct {
	Engine   *lifecycle.PreflightEngine
	Changes  CapabilityPreflightChangeSummarizer
	CRDPhase interface {
		Preflight(context.Context, []lifecycle.RenderedObject) (lifecycle.CRDPhaseApproval, error)
	}
	SecretMaterializer interface {
		Preflight(
			context.Context,
			capability.SecretScope,
			capability.ExecutorIdentity,
			[]lifecycle.SecretMaterializationSpec,
		) (lifecycle.SecretMaterializationApproval, error)
	}
	RejectUnapprovedCRDs    bool
	RejectUnapprovedSecrets bool
}

func (runner LifecycleCapabilityPreflightRunner) Run(ctx context.Context, request lifecycle.PreflightRequest) (CapabilityPreflightRunResult, error) {
	if runner.Engine == nil || runner.Engine.Renderer == nil || runner.Changes == nil {
		return CapabilityPreflightRunResult{}, errors.New("capability preflight runner is not configured")
	}
	result, err := runner.Engine.Run(ctx, request)
	if err != nil {
		return CapabilityPreflightRunResult{}, err
	}
	bundle, err := runner.Engine.Renderer.Render(ctx, request.Render)
	if err != nil {
		return CapabilityPreflightRunResult{}, fmt.Errorf("render preflight display evidence: %w", err)
	}
	displayBundle, err := lifecycle.CombinedDisplayBundle(bundle, request.SecretMaterializations)
	if err != nil {
		return CapabilityPreflightRunResult{}, fmt.Errorf("build preflight display evidence: %w", err)
	}
	if request.DBOnly {
		bundle = lifecycle.RenderedBundle{RendererVersion: bundle.RendererVersion, CRDs: []lifecycle.RenderedObject{}, Regular: []lifecycle.RenderedObject{}, Hooks: []lifecycle.RenderedObject{}}
		displayBundle = bundle
	}
	if displayBundle.Digest() != result.DisplayManifestDigest {
		return CapabilityPreflightRunResult{}, lifecycle.ErrNonDeterministicChart
	}
	var changes []CapabilityPreflightChangeDecision
	if request.DBOnly {
		changes = []CapabilityPreflightChangeDecision{}
	} else if scoped, ok := runner.Changes.(scopedCapabilityPreflightChangeSummarizer); ok {
		changes, err = scoped.SummarizeScoped(ctx, request.Scope, displayBundle.Objects())
	} else {
		changes, err = runner.Changes.Summarize(ctx, displayBundle.Objects())
	}
	if err != nil {
		return CapabilityPreflightRunResult{}, fmt.Errorf("summarize preflight resource changes: %w", err)
	}
	var crdApproval *lifecycle.CRDPhaseApproval
	if len(bundle.CRDs) != 0 && !request.DBOnly {
		if runner.CRDPhase == nil {
			if runner.RejectUnapprovedCRDs {
				return CapabilityPreflightRunResult{}, errors.New("verified CRD phase approval is not enabled")
			}
		} else {
			approval, approvalErr := runner.CRDPhase.Preflight(ctx, bundle.CRDs)
			if approvalErr != nil {
				return CapabilityPreflightRunResult{}, fmt.Errorf("approve server-private CRD phase: %w", approvalErr)
			}
			crdApproval = &approval
		}
	}
	var secretApproval *lifecycle.SecretMaterializationApproval
	if len(request.SecretMaterializations) != 0 && !request.DBOnly {
		if runner.SecretMaterializer == nil {
			if runner.RejectUnapprovedSecrets {
				return CapabilityPreflightRunResult{}, errors.New("verified Secret materialization approval is not enabled")
			}
		} else {
			approval, approvalErr := runner.SecretMaterializer.Preflight(
				ctx,
				capability.SecretScope{
					TenantUID: request.Actor.TenantUID, ClusterUID: request.Scope.ClusterUID, Namespace: request.Scope.Namespace,
				},
				request.Executor,
				request.SecretMaterializations,
			)
			if approvalErr != nil {
				return CapabilityPreflightRunResult{}, fmt.Errorf("approve server-private Secret materialization: %w", approvalErr)
			}
			secretApproval = &approval
		}
	} else if len(request.SecretRefs) != 0 && runner.RejectUnapprovedSecrets {
		return CapabilityPreflightRunResult{}, errors.New("explicit SecretRef bindings are required")
	}
	privateEvidence, evidenceErr := lifecycle.NewServerPrivatePhaseEvidence(crdApproval, secretApproval)
	if evidenceErr != nil {
		return CapabilityPreflightRunResult{}, fmt.Errorf("encode server-private phase evidence: %w", evidenceErr)
	}
	return CapabilityPreflightRunResult{
		Result: result, Bundle: bundle, DisplayBundle: displayBundle,
		Changes: changes, ServerPrivatePhaseEvidence: privateEvidence,
	}, nil
}

// CapabilityPreflightRepository persists receipts, not bearer tokens. Its
// idempotent insert must serialize equal request scopes.
type CapabilityPreflightRepository interface {
	FindActiveByRequestScope(ctx context.Context, clusterID, actorID uint64, requestHash string, now time.Time) (model.Preflight, error)
	SaveIdempotent(ctx context.Context, receipt model.Preflight, now time.Time) (model.Preflight, bool, error)
	GetByUIDScope(ctx context.Context, uid string, clusterID, actorID uint64) (model.Preflight, error)
}

type capabilityPreflightTokenCodec interface {
	Mint(uid string, clusterID, actorID uint64, expiresAt time.Time) (string, error)
	Verify(token string, clusterID, actorID uint64, now time.Time) (string, time.Time, error)
	SignBinding(payload []byte) (string, string, error)
	VerifyBinding(payload []byte, expected, keyVersion string) bool
}

type HMACCapabilityPreflightTokenCodec struct {
	keyVersion string
	key        []byte
}

func NewHMACCapabilityPreflightTokenCodec(key []byte) (*HMACCapabilityPreflightTokenCodec, error) {
	return NewVersionedHMACCapabilityPreflightTokenCodec("receipt-hmac-v1", key)
}

func NewVersionedHMACCapabilityPreflightTokenCodec(keyVersion string, key []byte) (*HMACCapabilityPreflightTokenCodec, error) {
	if !capabilityPreflightSafeCode.MatchString(keyVersion) {
		return nil, errors.New("preflight receipt HMAC key version is invalid")
	}
	if len(key) < 32 {
		return nil, errors.New("preflight token HMAC key must contain at least 32 bytes")
	}
	return &HMACCapabilityPreflightTokenCodec{keyVersion: keyVersion, key: append([]byte(nil), key...)}, nil
}

func (codec *HMACCapabilityPreflightTokenCodec) Mint(uid string, clusterID, actorID uint64, expiresAt time.Time) (string, error) {
	if codec == nil || len(codec.key) < 32 || !capabilityPreflightUIDPattern.MatchString(uid) || clusterID == 0 || actorID == 0 {
		return "", errors.New("invalid preflight token scope")
	}
	expires := strconv.FormatInt(expiresAt.UTC().Unix(), 36)
	payload := capabilityPreflightTokenPayload(uid, clusterID, actorID, expires)
	mac := hmac.New(sha256.New, codec.key)
	_, _ = mac.Write([]byte(payload))
	return uid + "." + expires + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func (codec *HMACCapabilityPreflightTokenCodec) Verify(token string, clusterID, actorID uint64, now time.Time) (string, time.Time, error) {
	if codec == nil || len(codec.key) < 32 || clusterID == 0 || actorID == 0 || strings.TrimSpace(token) != token || len(token) > 160 {
		return "", time.Time{}, ErrCapabilityPreflightNotFound
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || !capabilityPreflightUIDPattern.MatchString(parts[0]) || parts[1] == "" {
		return "", time.Time{}, ErrCapabilityPreflightNotFound
	}
	expiresUnix, err := strconv.ParseInt(parts[1], 36, 64)
	if err != nil || expiresUnix <= 0 {
		return "", time.Time{}, ErrCapabilityPreflightNotFound
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(signature) != sha256.Size || base64.RawURLEncoding.EncodeToString(signature) != parts[2] {
		return "", time.Time{}, ErrCapabilityPreflightNotFound
	}
	payload := capabilityPreflightTokenPayload(parts[0], clusterID, actorID, parts[1])
	mac := hmac.New(sha256.New, codec.key)
	_, _ = mac.Write([]byte(payload))
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return "", time.Time{}, ErrCapabilityPreflightNotFound
	}
	expiresAt := time.Unix(expiresUnix, 0).UTC()
	if !now.UTC().Before(expiresAt) {
		return "", expiresAt, ErrCapabilityPreflightExpired
	}
	return parts[0], expiresAt, nil
}

func capabilityPreflightTokenPayload(uid string, clusterID, actorID uint64, expires string) string {
	return strings.Join([]string{uid, strconv.FormatUint(clusterID, 10), strconv.FormatUint(actorID, 10), expires}, "\x00")
}

func (codec *HMACCapabilityPreflightTokenCodec) SignBinding(payload []byte) (string, string, error) {
	if codec == nil || len(codec.key) < 32 || !capabilityPreflightSafeCode.MatchString(codec.keyVersion) || len(payload) == 0 {
		return "", "", errors.New("preflight receipt HMAC is not configured")
	}
	mac := hmac.New(sha256.New, codec.key)
	_, _ = mac.Write([]byte(codec.keyVersion + "\x00"))
	_, _ = mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil)), codec.keyVersion, nil
}

func (codec *HMACCapabilityPreflightTokenCodec) VerifyBinding(payload []byte, expected, keyVersion string) bool {
	if codec == nil || len(codec.key) < 32 || len(payload) == 0 || keyVersion != codec.keyVersion {
		return false
	}
	decoded, err := hex.DecodeString(expected)
	if err != nil || len(decoded) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, codec.key)
	_, _ = mac.Write([]byte(keyVersion + "\x00"))
	_, _ = mac.Write(payload)
	return hmac.Equal(decoded, mac.Sum(nil))
}

type CapabilityPreflightDiffSummary struct {
	Create int `json:"create"`
	Update int `json:"update"`
	// Delete and Retain are additive private evidence. omitempty preserves the
	// canonical JSON (and therefore HMAC/evidence digest) of pre-upgrade
	// receipts and already-submitted Operations during a rolling deployment.
	Delete    int `json:"delete,omitempty"`
	Retain    int `json:"retain,omitempty"`
	Unchanged int `json:"unchanged"`
	Conflict  int `json:"conflict"`
	Unknown   int `json:"unknown"`
	Total     int `json:"total"`
}

// CapabilityPreflightPublicDiffSummary always emits the complete v2 wire
// shape. It is deliberately separate from signed private persistence so
// additive counters cannot invalidate in-flight receipts.
type CapabilityPreflightPublicDiffSummary struct {
	Create    int `json:"create"`
	Update    int `json:"update"`
	Delete    int `json:"delete"`
	Retain    int `json:"retain"`
	Unchanged int `json:"unchanged"`
	Conflict  int `json:"conflict"`
	Unknown   int `json:"unknown"`
	Total     int `json:"total"`
}

type CapabilityPreflightRiskSummary struct {
	Critical         int `json:"critical"`
	High             int `json:"high"`
	Medium           int `json:"medium"`
	Low              int `json:"low"`
	RequiresApproval int `json:"requiresApproval"`
	Total            int `json:"total"`
}

// CapabilityPreflightKubernetesAccess is the stable public projection of the
// internal SAR request. Keeping this DTO separate avoids changing the signed
// persisted JSON representation consumed by already-running Operations during
// a rolling deployment.
type CapabilityPreflightKubernetesAccess struct {
	Group       string `json:"group"`
	Resource    string `json:"resource"`
	Subresource string `json:"subresource"`
	Verb        string `json:"verb"`
	Namespace   string `json:"namespace"`
	Name        string `json:"name"`
}

type CapabilityPreflightResourceChange struct {
	ResourceIdentity string                        `json:"resourceIdentity"`
	APIVersion       string                        `json:"apiVersion"`
	Kind             string                        `json:"kind"`
	Namespace        string                        `json:"namespace,omitempty"`
	Name             string                        `json:"name"`
	Phase            string                        `json:"phase"`
	ChangeType       CapabilityPreflightChangeType `json:"changeType"`
	Summary          string                        `json:"summary,omitempty"`
}

type CapabilityPreflightReceipt struct {
	SchemaVersion         string                                `json:"schemaVersion"`
	PreflightToken        string                                `json:"preflightToken"`
	PackageKey            string                                `json:"packageKey"`
	PackageVersionID      string                                `json:"packageVersionId"`
	Action                capability.ActionName                 `json:"action"`
	ActionSpec            json.RawMessage                       `json:"actionSpec"`
	ExpiresAt             string                                `json:"expiresAt"`
	DisplayManifestDigest string                                `json:"displayManifestDigest"`
	RendererVersion       string                                `json:"rendererVersion"`
	ResourceBaselineHash  string                                `json:"resourceBaselineHash"`
	RiskSetHash           string                                `json:"riskSetHash"`
	HMACProtected         bool                                  `json:"hmacProtected"`
	ReceiptHMACProtected  bool                                  `json:"receiptHmacProtected"`
	RiskSummary           CapabilityPreflightRiskSummary        `json:"riskSummary"`
	DiffSummary           CapabilityPreflightPublicDiffSummary  `json:"diffSummary"`
	Risks                 []lifecycle.Risk                      `json:"risks"`
	Permissions           []CapabilityPreflightKubernetesAccess `json:"permissions"`
	Replayed              bool                                  `json:"replayed"`
}

type CapabilityPreflightResourceChangesPayload struct {
	SchemaVersion         string                               `json:"schemaVersion"`
	PackageKey            string                               `json:"packageKey"`
	ExpiresAt             string                               `json:"expiresAt"`
	DisplayManifestDigest string                               `json:"displayManifestDigest"`
	Summary               CapabilityPreflightPublicDiffSummary `json:"summary"`
	Items                 []CapabilityPreflightResourceChange  `json:"items"`
}

type CapabilityPreflightRenderedManifestPayload struct {
	SchemaVersion         string `json:"schemaVersion"`
	PackageKey            string `json:"packageKey"`
	ExpiresAt             string `json:"expiresAt"`
	DisplayManifestDigest string `json:"displayManifestDigest"`
	RendererVersion       string `json:"rendererVersion"`
	Manifest              string `json:"manifest"`
	Redacted              bool   `json:"redacted"`
}

type persistedCapabilityPreflightResult struct {
	PackageKey                 string                                `json:"packageKey"`
	PackageVersionID           string                                `json:"packageVersionId"`
	Risks                      []lifecycle.Risk                      `json:"risks"`
	Permissions                []capability.KubernetesAccess         `json:"permissions"`
	RiskSummary                CapabilityPreflightRiskSummary        `json:"riskSummary"`
	DiffSummary                CapabilityPreflightDiffSummary        `json:"diffSummary"`
	ResourceChanges            []CapabilityPreflightResourceChange   `json:"resourceChanges"`
	RenderedManifest           string                                `json:"renderedManifest"`
	Redacted                   bool                                  `json:"redacted"`
	ExecutorRef                string                                `json:"executorRef"`
	ExecutorCredentialVersion  string                                `json:"executorCredentialVersion"`
	ReceiptBindingMAC          string                                `json:"receiptBindingMac"`
	ReceiptBindingKeyVersion   string                                `json:"receiptBindingKeyVersion"`
	EvidenceDigest             string                                `json:"evidenceDigest"`
	ClusterUID                 string                                `json:"clusterUid"`
	Namespace                  string                                `json:"namespace"`
	ReleaseName                string                                `json:"releaseName"`
	ActorUID                   string                                `json:"actorUid"`
	ActorTenantUID             string                                `json:"actorTenantUid"`
	CRDBaselineHash            string                                `json:"crdBaselineHash"`
	RegularBaselineHash        string                                `json:"regularBaselineHash"`
	SecretBaselineHash         string                                `json:"secretBaselineHash"`
	ServerPrivatePhaseEvidence *lifecycle.ServerPrivatePhaseEvidence `json:"serverPrivatePhaseEvidence,omitempty"`
	HelmMutationPlan           *lifecycle.HelmMutationPlan           `json:"helmMutationPlan,omitempty"`
}

// CapabilityPreflightExecutionBinding is deliberately not an HTTP DTO. A
// future operation submission path must obtain it from GetExecutionBinding and
// must not accept executor identity or credential version from the request.
type CapabilityPreflightExecutionBinding struct {
	PreflightUID              string
	ClusterID                 uint64
	ClusterUID                string
	ActorID                   uint64
	ActorUID                  string
	ActorTenantUID            string
	PackageKey                string
	PackageVersionID          uint64
	Action                    capability.ActionName
	ArtifactDigest            string
	DisplayManifestDigest     string
	ResourceBaselineHash      string
	RiskSetHash               string
	ExecutionBundleMAC        string
	ExecutionMACKeyVersion    string
	ExecutorRef               string
	ExecutorCredentialVersion string
	Namespace                 string
	ReleaseName               string
	InstallationUID           string
	OwnershipEpoch            uint64
	ExpiresAt                 time.Time
}

type CapabilityPreflightService struct {
	repository CapabilityPreflightRepository
	resolver   CapabilityPreflightResolver
	runner     CapabilityPreflightRunner
	gate       CapabilityPreflightGate
	tokens     capabilityPreflightTokenCodec
	ttl        time.Duration
	now        func() time.Time
}

func NewCapabilityPreflightService(
	repository CapabilityPreflightRepository,
	resolver CapabilityPreflightResolver,
	runner CapabilityPreflightRunner,
	gate CapabilityPreflightGate,
	tokens *HMACCapabilityPreflightTokenCodec,
	ttl time.Duration,
) (*CapabilityPreflightService, error) {
	if repository == nil || resolver == nil || runner == nil || tokens == nil {
		return nil, errors.New("capability preflight dependencies are incomplete")
	}
	if ttl == 0 {
		ttl = DefaultCapabilityPreflightTTL
	}
	if ttl < time.Minute || ttl > MaximumCapabilityPreflightTTL {
		return nil, errors.New("capability preflight TTL must be between one and thirty minutes")
	}
	return &CapabilityPreflightService{
		repository: repository, resolver: resolver, runner: runner, gate: gate, tokens: tokens, ttl: ttl,
		now: func() time.Time { return time.Now().UTC() },
	}, nil
}

func (service *CapabilityPreflightService) Create(ctx context.Context, request CapabilityPreflightCreateRequest) (CapabilityPreflightReceipt, error) {
	if service == nil || service.repository == nil || service.resolver == nil || service.runner == nil || service.tokens == nil {
		return CapabilityPreflightReceipt{}, errors.New("capability preflight service is unavailable")
	}
	intent, bodyHash, err := normalizeCapabilityPreflightIntent(request.Intent)
	if err != nil {
		return CapabilityPreflightReceipt{}, err
	}
	if request.ClusterID == 0 || request.ActorID == 0 || capability.ValidateIdempotencyKey(request.IdempotencyKey) != nil {
		return CapabilityPreflightReceipt{}, ErrCapabilityPreflightInvalid
	}
	if !capabilityPreflightActionAllowed(intent.Action) {
		return CapabilityPreflightReceipt{}, ErrCapabilityPreflightInvalid
	}
	if service.gate == nil {
		return CapabilityPreflightReceipt{}, ErrCapabilityPreflightDisabled
	}
	allowed, err := service.gate.AllowsPreflight(ctx, request.ClusterID, intent.PackageKey)
	if err != nil {
		return CapabilityPreflightReceipt{}, fmt.Errorf("evaluate preflight kind allowlist: %w", err)
	}
	if !allowed {
		return CapabilityPreflightReceipt{}, ErrCapabilityPreflightDisabled
	}
	now := service.now().UTC()
	requestScopePayload := strings.Join([]string{
		strconv.FormatUint(request.ClusterID, 10), strconv.FormatUint(request.ActorID, 10), intent.PackageKey, request.IdempotencyKey,
	}, "\x00")
	requestScopeHash, _, err := service.tokens.SignBinding([]byte("idempotency-scope\x00" + requestScopePayload))
	if err != nil {
		return CapabilityPreflightReceipt{}, err
	}
	existing, findErr := service.repository.FindActiveByRequestScope(ctx, request.ClusterID, request.ActorID, requestScopeHash, now)
	if findErr == nil {
		if existing.RenderContextHash != bodyHash {
			return CapabilityPreflightReceipt{}, ErrCapabilityPreflightIdempotencyConflict
		}
		persisted, decodeErr := decodePersistedCapabilityPreflightResult(existing.ResultJSON)
		if decodeErr != nil {
			return CapabilityPreflightReceipt{}, decodeErr
		}
		if verifyErr := service.verifyReceiptBinding(existing, persisted); verifyErr != nil {
			return CapabilityPreflightReceipt{}, verifyErr
		}
		token, tokenErr := service.tokens.Mint(existing.UID, existing.ClusterID, existing.OperatorID, existing.ExpiresAt)
		if tokenErr != nil {
			return CapabilityPreflightReceipt{}, tokenErr
		}
		return projectCapabilityPreflightReceipt(existing, persisted, token, true), nil
	}
	if !errors.Is(findErr, gorm.ErrRecordNotFound) {
		return CapabilityPreflightReceipt{}, findErr
	}

	resolved, err := service.resolver.Resolve(ctx, CapabilityPreflightResolveRequest{
		ClusterID: request.ClusterID, ActorID: request.ActorID, ActorName: strings.TrimSpace(request.ActorName), Intent: intent,
	})
	if err != nil {
		return CapabilityPreflightReceipt{}, err
	}
	if err := validateResolvedCapabilityPreflight(resolved, request, intent); err != nil {
		return CapabilityPreflightReceipt{}, err
	}
	run, err := service.runner.Run(ctx, resolved.Request)
	if err != nil {
		return CapabilityPreflightReceipt{}, err
	}
	if err := validateCapabilityExceptionalPreflightRun(resolved, run); err != nil {
		return CapabilityPreflightReceipt{}, err
	}
	if resolved.ExpectedResourceInventoryJSON != "" {
		if err := validateCapabilityPreflightResourceInventory(resolved.ExpectedResourceInventoryJSON, run.Bundle); err != nil {
			return CapabilityPreflightReceipt{}, err
		}
	}
	persisted, err := buildPersistedCapabilityPreflightResult(resolved, run)
	if err != nil {
		return CapabilityPreflightReceipt{}, err
	}
	persisted.EvidenceDigest, err = capabilityPreflightEvidenceDigest(persisted)
	if err != nil {
		return CapabilityPreflightReceipt{}, err
	}
	expiresAt := now.Add(service.ttl).Truncate(time.Second)
	uid, err := capability.NewUID()
	if err != nil {
		return CapabilityPreflightReceipt{}, err
	}
	commandJSON, valuesJSON, refsJSON, targetJSON, err := preflightPersistenceProjections(resolved, intent)
	if err != nil {
		return CapabilityPreflightReceipt{}, err
	}
	receipt := model.Preflight{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: uid},
		ClusterID:            request.ClusterID, OperatorID: request.ActorID, Action: string(intent.Action),
		InstallationID: resolved.InstallationID, PackageVersionID: resolved.PackageVersionID,
		ArtifactDigest: resolved.ArtifactDigest, TargetJSON: targetJSON, RequestHash: requestScopeHash,
		DisplayManifestDigest: run.Result.DisplayManifestDigest, ExecutionBundleMAC: run.Result.ExecutionBundleMAC,
		MACKeyVersion: run.Result.MACKeyVersion, RendererVersion: run.Result.RendererVersion,
		RenderContextHash: bodyHash, ResourceBaselineHash: run.Result.ResourceBaselineHash,
		CanonicalCommandJSONRedacted: commandJSON, EffectiveValuesRedactedJSON: valuesJSON,
		SecretRefVersionsJSON: refsJSON, BaseRevisionID: resolved.BaseRevisionID,
		BaseGeneration: resolved.BaseGeneration, RiskSetHash: run.Result.RiskSetHash,
		ExpiresAt:              expiresAt,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: now, UpdatedAt: now},
	}
	bindingPayload, err := capabilityPreflightReceiptBindingPayload(receipt, persisted)
	if err != nil {
		return CapabilityPreflightReceipt{}, err
	}
	persisted.ReceiptBindingMAC, persisted.ReceiptBindingKeyVersion, err = service.tokens.SignBinding(bindingPayload)
	if err != nil {
		return CapabilityPreflightReceipt{}, err
	}
	resultJSON, err := json.Marshal(persisted)
	if err != nil {
		return CapabilityPreflightReceipt{}, fmt.Errorf("encode preflight result: %w", err)
	}
	receipt.ResultJSON = string(resultJSON)
	stored, created, err := service.repository.SaveIdempotent(ctx, receipt, now)
	if err != nil {
		return CapabilityPreflightReceipt{}, err
	}
	storedResult, err := decodePersistedCapabilityPreflightResult(stored.ResultJSON)
	if err != nil {
		return CapabilityPreflightReceipt{}, err
	}
	if err := service.verifyReceiptBinding(stored, storedResult); err != nil {
		return CapabilityPreflightReceipt{}, err
	}
	token, err := service.tokens.Mint(stored.UID, stored.ClusterID, stored.OperatorID, stored.ExpiresAt)
	if err != nil {
		return CapabilityPreflightReceipt{}, err
	}
	return projectCapabilityPreflightReceipt(stored, storedResult, token, !created), nil
}

func (service *CapabilityPreflightService) GetResourceChanges(ctx context.Context, clusterID, actorID uint64, token string) (CapabilityPreflightResourceChangesPayload, error) {
	receipt, persisted, err := service.read(ctx, clusterID, actorID, token)
	if err != nil {
		return CapabilityPreflightResourceChangesPayload{}, err
	}
	return CapabilityPreflightResourceChangesPayload{
		SchemaVersion: capability.SchemaVersion, PackageKey: persisted.PackageKey,
		ExpiresAt: receipt.ExpiresAt.UTC().Format(time.RFC3339Nano), DisplayManifestDigest: receipt.DisplayManifestDigest,
		Summary: projectCapabilityPreflightDiffSummary(persisted.DiffSummary),
		Items:   append([]CapabilityPreflightResourceChange(nil), persisted.ResourceChanges...),
	}, nil
}

func (service *CapabilityPreflightService) GetRenderedManifest(ctx context.Context, clusterID, actorID uint64, token string) (CapabilityPreflightRenderedManifestPayload, error) {
	receipt, persisted, err := service.read(ctx, clusterID, actorID, token)
	if err != nil {
		return CapabilityPreflightRenderedManifestPayload{}, err
	}
	manifest, err := sanitizeStoredCapabilityPreflightManifest(persisted.RenderedManifest)
	if err != nil {
		return CapabilityPreflightRenderedManifestPayload{}, ErrCapabilityPreflightEvidenceUnsafe
	}
	return CapabilityPreflightRenderedManifestPayload{
		SchemaVersion: capability.SchemaVersion, PackageKey: persisted.PackageKey,
		ExpiresAt: receipt.ExpiresAt.UTC().Format(time.RFC3339Nano), DisplayManifestDigest: receipt.DisplayManifestDigest,
		RendererVersion: receipt.RendererVersion, Manifest: manifest, Redacted: true,
	}, nil
}

// GetExecutionBinding is the only supported bridge from a preflight receipt to
// a future Operation. In particular, ExecutorCredentialVersion is loaded from
// the verified receipt and never accepted from a submission body.
func (service *CapabilityPreflightService) GetExecutionBinding(ctx context.Context, clusterID, actorID uint64, token string) (CapabilityPreflightExecutionBinding, error) {
	receipt, persisted, err := service.read(ctx, clusterID, actorID, token)
	if err != nil {
		return CapabilityPreflightExecutionBinding{}, err
	}
	target, err := parseCapabilityOperationSubmissionTarget(receipt)
	if err != nil {
		return CapabilityPreflightExecutionBinding{}, ErrCapabilityPreflightEvidenceUnsafe
	}
	return CapabilityPreflightExecutionBinding{
		PreflightUID: receipt.UID, ClusterID: receipt.ClusterID, ActorID: receipt.OperatorID,
		ClusterUID: persisted.ClusterUID, ActorUID: persisted.ActorUID, ActorTenantUID: persisted.ActorTenantUID,
		PackageKey: persisted.PackageKey, PackageVersionID: receipt.PackageVersionID,
		Action: capability.ActionName(receipt.Action), ArtifactDigest: receipt.ArtifactDigest,
		DisplayManifestDigest: receipt.DisplayManifestDigest, ResourceBaselineHash: receipt.ResourceBaselineHash,
		RiskSetHash: receipt.RiskSetHash, ExecutionBundleMAC: receipt.ExecutionBundleMAC,
		ExecutionMACKeyVersion: receipt.MACKeyVersion, ExecutorRef: persisted.ExecutorRef,
		ExecutorCredentialVersion: persisted.ExecutorCredentialVersion, Namespace: persisted.Namespace,
		ReleaseName: persisted.ReleaseName, InstallationUID: target.InstallationUID,
		OwnershipEpoch: target.OwnershipEpoch, ExpiresAt: receipt.ExpiresAt.UTC(),
	}, nil
}

func (service *CapabilityPreflightService) read(ctx context.Context, clusterID, actorID uint64, token string) (model.Preflight, persistedCapabilityPreflightResult, error) {
	if service == nil || service.repository == nil || service.tokens == nil || clusterID == 0 || actorID == 0 {
		return model.Preflight{}, persistedCapabilityPreflightResult{}, ErrCapabilityPreflightNotFound
	}
	now := service.now().UTC()
	uid, tokenExpiry, err := service.tokens.Verify(token, clusterID, actorID, now)
	if err != nil {
		return model.Preflight{}, persistedCapabilityPreflightResult{}, err
	}
	receipt, err := service.repository.GetByUIDScope(ctx, uid, clusterID, actorID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.Preflight{}, persistedCapabilityPreflightResult{}, ErrCapabilityPreflightNotFound
		}
		return model.Preflight{}, persistedCapabilityPreflightResult{}, err
	}
	if !now.Before(receipt.ExpiresAt.UTC()) || receipt.ExpiresAt.UTC().Unix() != tokenExpiry.Unix() {
		return model.Preflight{}, persistedCapabilityPreflightResult{}, ErrCapabilityPreflightExpired
	}
	persisted, err := decodePersistedCapabilityPreflightResult(receipt.ResultJSON)
	if err != nil {
		return model.Preflight{}, persistedCapabilityPreflightResult{}, err
	}
	if normalizeCapabilityPreflightPackageKey(persisted.PackageKey) != persisted.PackageKey || persisted.PackageKey == "" {
		return model.Preflight{}, persistedCapabilityPreflightResult{}, ErrCapabilityPreflightEvidenceUnsafe
	}
	if err := service.verifyReceiptBinding(receipt, persisted); err != nil {
		return model.Preflight{}, persistedCapabilityPreflightResult{}, err
	}
	return receipt, persisted, nil
}

func (service *CapabilityPreflightService) verifyReceiptBinding(receipt model.Preflight, persisted persistedCapabilityPreflightResult) error {
	if service == nil || service.tokens == nil || !capabilityPreflightSafeCode.MatchString(persisted.ReceiptBindingKeyVersion) {
		return ErrCapabilityPreflightEvidenceUnsafe
	}
	evidenceDigest, err := capabilityPreflightEvidenceDigest(persisted)
	if err != nil || !hmac.Equal([]byte(evidenceDigest), []byte(persisted.EvidenceDigest)) || lifecycle.RiskSetHash(persisted.Risks) != receipt.RiskSetHash {
		return ErrCapabilityPreflightEvidenceUnsafe
	}
	payload, err := capabilityPreflightReceiptBindingPayload(receipt, persisted)
	if err != nil || !service.tokens.VerifyBinding(payload, persisted.ReceiptBindingMAC, persisted.ReceiptBindingKeyVersion) {
		return ErrCapabilityPreflightEvidenceUnsafe
	}
	return nil
}

func capabilityPreflightActionAllowed(action capability.ActionName) bool {
	switch action {
	case capability.ActionInstallationInstall, capability.ActionInstallationUpgrade,
		capability.ActionInstallationRollback, capability.ActionInstallationUninstall,
		capability.ActionInstallationReconcile, capability.ActionInstallationMigrate,
		capability.ActionInstallationResolveRecovery:
		return true
	default:
		return false
	}
}

func normalizeCapabilityPreflightIntent(intent CapabilityPreflightIntent) (CapabilityPreflightIntent, string, error) {
	intent.PackageKey = normalizeCapabilityPreflightPackageKey(intent.PackageKey)
	intent.PackageVersion = strings.ToUpper(strings.TrimSpace(intent.PackageVersion))
	if !capabilityPreflightKeyPattern.MatchString(intent.PackageKey) || !capabilityPreflightUIDPattern.MatchString(intent.PackageVersion) {
		return CapabilityPreflightIntent{}, "", ErrCapabilityPreflightInvalid
	}
	target, targetValue, err := canonicalCapabilityPreflightJSONObject(intent.Target)
	if err != nil {
		return CapabilityPreflightIntent{}, "", ErrCapabilityPreflightInvalid
	}
	values, valuesValue, err := canonicalCapabilityPreflightJSONObject(intent.Values)
	if err != nil {
		return CapabilityPreflightIntent{}, "", ErrCapabilityPreflightInvalid
	}
	if capabilityPreflightContainsInlineSecret(valuesValue) || capabilityPreflightContainsInlineSecret(targetValue) {
		return CapabilityPreflightIntent{}, "", ErrCapabilityPreflightInlineSecret
	}
	refs := make([]string, 0, len(intent.SecretReferences))
	seen := map[string]struct{}{}
	for _, raw := range intent.SecretReferences {
		ref, parseErr := capability.ParseSecretRef(raw)
		if parseErr != nil || ref.String() != raw {
			return CapabilityPreflightIntent{}, "", ErrCapabilityPreflightInvalid
		}
		if _, duplicate := seen[raw]; duplicate {
			continue
		}
		seen[raw] = struct{}{}
		refs = append(refs, raw)
	}
	sort.Strings(refs)
	intent.Target, intent.Values, intent.SecretReferences = target, values, refs
	bodyHash, err := capability.RequestHash(intent)
	if err != nil {
		return CapabilityPreflightIntent{}, "", err
	}
	return intent, bodyHash, nil
}

func canonicalCapabilityPreflightJSONObject(raw json.RawMessage) (json.RawMessage, map[string]any, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		raw = json.RawMessage(`{}`)
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	var value map[string]any
	if err := decoder.Decode(&value); err != nil || value == nil {
		return nil, nil, ErrCapabilityPreflightInvalid
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, nil, ErrCapabilityPreflightInvalid
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return nil, nil, err
	}
	return canonical, value, nil
}

func capabilityPreflightContainsInlineSecret(value any) bool {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			normalized := strings.ToLower(strings.NewReplacer("-", "", "_", "", ".", "").Replace(key))
			if capabilityPreflightSensitiveInputKey(normalized) && !capabilityPreflightReferenceKey(normalized) && !emptyCapabilityPreflightValue(child) {
				return true
			}
			if capabilityPreflightContainsInlineSecret(child) {
				return true
			}
		}
	case []any:
		for _, child := range typed {
			if capabilityPreflightContainsInlineSecret(child) {
				return true
			}
		}
	}
	return false
}

func capabilityPreflightSensitiveInputKey(key string) bool {
	for _, marker := range []string{"password", "passwd", "token", "apikey", "accesskey", "privatekey", "clientsecret", "credential", "authorization", "stringdata", "secretmaterial"} {
		if strings.Contains(key, marker) {
			return true
		}
	}
	return key == "data" || key == "secret"
}

func capabilityPreflightReferenceKey(key string) bool {
	return strings.Contains(key, "secretref") || strings.Contains(key, "secretname") || strings.HasPrefix(key, "existingsecret")
}

func emptyCapabilityPreflightValue(value any) bool {
	switch typed := value.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(typed) == ""
	case []any:
		return len(typed) == 0
	case map[string]any:
		return len(typed) == 0
	default:
		return false
	}
}

func normalizeCapabilityPreflightPackageKey(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func validateResolvedCapabilityPreflight(resolved ResolvedCapabilityPreflight, request CapabilityPreflightCreateRequest, intent CapabilityPreflightIntent) error {
	if normalizeCapabilityPreflightPackageKey(resolved.PackageKey) != intent.PackageKey || resolved.PackageVersionID == 0 ||
		strings.ToUpper(strings.TrimSpace(resolved.PackageVersionUID)) != intent.PackageVersion ||
		!capabilityPreflightDigestPattern.MatchString(resolved.ArtifactDigest) ||
		resolved.Request.Action != intent.Action || strings.TrimSpace(resolved.Request.Scope.ClusterUID) == "" ||
		strings.TrimSpace(resolved.Request.Scope.Namespace) == "" || strings.TrimSpace(resolved.Request.Render.Namespace) == "" ||
		!safeCapabilityOperationKubernetesName(resolved.Request.Scope.Namespace) ||
		!safeCapabilityOperationKubernetesName(resolved.Request.Render.Namespace) ||
		!safeCapabilityOperationKubernetesName(resolved.Request.Render.ReleaseName) ||
		resolved.Request.Scope.Namespace != resolved.Request.Render.Namespace ||
		strings.TrimSpace(resolved.Request.Actor.UID) == "" || strings.TrimSpace(resolved.Request.Actor.TenantUID) == "" ||
		strings.TrimSpace(resolved.Request.Executor.Ref) == "" ||
		!capabilityPreflightSafeCode.MatchString(resolved.Request.Executor.CredentialVersion) || len(resolved.Request.Render.ChartArchive) == 0 {
		return ErrCapabilityPreflightInvalid
	}
	if intent.Action == capability.ActionInstallationInstall {
		annotations := resolved.Request.Render.OwnershipAnnotations
		if len(annotations) != 2 || !capabilityPreflightUIDPattern.MatchString(strings.ToUpper(strings.TrimSpace(annotations[lifecycle.AnnotationInstallationUID]))) ||
			annotations[lifecycle.AnnotationOwnershipEpoch] != "1" {
			return ErrCapabilityPreflightInvalid
		}
	}
	if capabilityPreflightContainsInlineSecret(resolved.Request.Render.Values) {
		return ErrCapabilityPreflightInlineSecret
	}
	serverDerivedSecretRefs := len(intent.SecretReferences) == 0 &&
		capabilityPreflightRevisionInputsServerDerived(intent.Action)
	if !serverDerivedSecretRefs && len(resolved.Request.SecretRefs) != len(intent.SecretReferences) {
		return ErrCapabilityPreflightInvalid
	}
	refs := make([]string, 0, len(resolved.Request.SecretRefs))
	for _, ref := range resolved.Request.SecretRefs {
		if ref.String() == "" {
			return ErrCapabilityPreflightInvalid
		}
		refs = append(refs, ref.String())
	}
	sort.Strings(refs)
	if !serverDerivedSecretRefs {
		for index := range refs {
			if refs[index] != intent.SecretReferences[index] {
				return ErrCapabilityPreflightInvalid
			}
		}
	}
	installationUID := resolved.Request.Render.OwnershipAnnotations[lifecycle.AnnotationInstallationUID]
	ownershipEpoch, _ := strconv.ParseUint(resolved.Request.Render.OwnershipAnnotations[lifecycle.AnnotationOwnershipEpoch], 10, 64)
	if err := lifecycle.ValidateSecretMaterializationSpecs(
		capability.SecretScope{
			TenantUID:  resolved.Request.Actor.TenantUID,
			ClusterUID: resolved.Request.Scope.ClusterUID,
			Namespace:  resolved.Request.Scope.Namespace,
		},
		installationUID,
		ownershipEpoch,
		resolved.Request.SecretRefs,
		resolved.Request.SecretMaterializations,
	); err != nil {
		return ErrCapabilityPreflightInvalid
	}
	return nil
}

func capabilityPreflightRevisionInputsServerDerived(action capability.ActionName) bool {
	switch action {
	case capability.ActionInstallationRollback,
		capability.ActionInstallationReconcile,
		capability.ActionInstallationMigrate,
		capability.ActionInstallationResolveRecovery:
		return true
	default:
		return false
	}
}

func buildPersistedCapabilityPreflightResult(resolved ResolvedCapabilityPreflight, run CapabilityPreflightRunResult) (persistedCapabilityPreflightResult, error) {
	result := run.Result
	displayBundle, err := lifecycle.CombinedDisplayBundle(run.Bundle, resolved.Request.SecretMaterializations)
	if err != nil || (run.DisplayBundle.RendererVersion != "" && run.DisplayBundle.Digest() != displayBundle.Digest()) {
		return persistedCapabilityPreflightResult{}, ErrCapabilityPreflightEvidenceUnsafe
	}
	if !capabilityPreflightDigestPattern.MatchString(result.DisplayManifestDigest) ||
		!capabilityPreflightDigestPattern.MatchString(result.ResourceBaselineHash) ||
		!capabilityPreflightDigestPattern.MatchString(result.CRDBaselineHash) ||
		!capabilityPreflightDigestPattern.MatchString(result.RegularBaselineHash) ||
		!capabilityPreflightDigestPattern.MatchString(result.SecretBaselineHash) ||
		!capabilityPreflightDigestPattern.MatchString(result.RiskSetHash) ||
		!capabilityPreflightDigestPattern.MatchString(result.ExecutionBundleMAC) || !capabilityPreflightSafeCode.MatchString(result.MACKeyVersion) ||
		strings.TrimSpace(result.RendererVersion) == "" || displayBundle.Digest() != result.DisplayManifestDigest {
		return persistedCapabilityPreflightResult{}, ErrCapabilityPreflightEvidenceUnsafe
	}
	if len(run.Bundle.Hooks) != 0 || result.CRDCount != len(displayBundle.CRDs) || result.RegularCount != len(displayBundle.Regular) ||
		lifecycle.RiskSetHash(result.Risks) != result.RiskSetHash {
		return persistedCapabilityPreflightResult{}, ErrCapabilityPreflightEvidenceUnsafe
	}
	if err := lifecycle.ValidateServerPrivatePhaseEvidence(run.ServerPrivatePhaseEvidence); err != nil {
		return persistedCapabilityPreflightResult{}, ErrCapabilityPreflightEvidenceUnsafe
	}
	if _, err := lifecycle.CRDPhaseApprovalFromServerPrivateEvidence(run.ServerPrivatePhaseEvidence, run.Bundle.CRDs); err != nil {
		return persistedCapabilityPreflightResult{}, ErrCapabilityPreflightEvidenceUnsafe
	}
	if _, err := lifecycle.SecretMaterializationApprovalFromServerPrivateEvidence(
		run.ServerPrivatePhaseEvidence, resolved.Request.SecretMaterializations,
	); err != nil {
		return persistedCapabilityPreflightResult{}, ErrCapabilityPreflightEvidenceUnsafe
	}
	changes, diffSummary, err := projectCapabilityPreflightChanges(displayBundle, run.Changes, result.HelmMutationPlan)
	if err != nil {
		return persistedCapabilityPreflightResult{}, err
	}
	manifest, err := renderRedactedCapabilityPreflightManifest(displayBundle)
	if err != nil {
		return persistedCapabilityPreflightResult{}, err
	}
	risks := sanitizeCapabilityPreflightRisks(result.Risks)
	permissions := sanitizeCapabilityPreflightPermissions(result.Accesses)
	return persistedCapabilityPreflightResult{
		PackageKey: resolved.PackageKey, PackageVersionID: resolved.PackageVersionUID,
		Risks: risks, Permissions: permissions, RiskSummary: summarizeCapabilityPreflightRisks(risks),
		DiffSummary: diffSummary, ResourceChanges: changes, RenderedManifest: manifest, Redacted: true,
		ExecutorRef:                strings.TrimSpace(resolved.Request.Executor.Ref),
		ExecutorCredentialVersion:  strings.TrimSpace(resolved.Request.Executor.CredentialVersion),
		ClusterUID:                 strings.TrimSpace(resolved.Request.Scope.ClusterUID),
		Namespace:                  strings.TrimSpace(resolved.Request.Scope.Namespace),
		ReleaseName:                strings.TrimSpace(resolved.Request.Render.ReleaseName),
		ActorUID:                   strings.TrimSpace(resolved.Request.Actor.UID),
		ActorTenantUID:             strings.TrimSpace(resolved.Request.Actor.TenantUID),
		CRDBaselineHash:            result.CRDBaselineHash,
		RegularBaselineHash:        result.RegularBaselineHash,
		SecretBaselineHash:         result.SecretBaselineHash,
		ServerPrivatePhaseEvidence: run.ServerPrivatePhaseEvidence,
		HelmMutationPlan:           result.HelmMutationPlan,
	}, nil
}

func projectCapabilityPreflightChanges(
	bundle lifecycle.RenderedBundle,
	decisions []CapabilityPreflightChangeDecision,
	mutationPlan *lifecycle.HelmMutationPlan,
) ([]CapabilityPreflightResourceChange, CapabilityPreflightDiffSummary, error) {
	byIdentity := make(map[string]CapabilityPreflightChangeDecision, len(decisions))
	for _, decision := range decisions {
		if !validCapabilityPreflightChangeType(decision.ChangeType) || strings.TrimSpace(decision.ResourceIdentity) == "" {
			return nil, CapabilityPreflightDiffSummary{}, ErrCapabilityPreflightEvidenceUnsafe
		}
		if _, duplicate := byIdentity[decision.ResourceIdentity]; duplicate {
			return nil, CapabilityPreflightDiffSummary{}, ErrCapabilityPreflightEvidenceUnsafe
		}
		byIdentity[decision.ResourceIdentity] = decision
	}
	objects := bundle.Objects()
	if mutationPlan != nil && mutationPlan.Action == capability.ActionInstallationUninstall {
		// The rendered bundle is authoritative current-state evidence used to
		// verify Helm storage. It is not an uninstall target, so projecting it as
		// Update/Unchanged would contradict the signed Delete/Retain plan.
		objects = nil
		byIdentity = map[string]CapabilityPreflightChangeDecision{}
	}
	changes := make([]CapabilityPreflightResourceChange, 0, len(objects))
	summary := CapabilityPreflightDiffSummary{}
	for _, object := range objects {
		decision, found := byIdentity[object.Identity()]
		if !found {
			decision = CapabilityPreflightChangeDecision{ResourceIdentity: object.Identity(), ChangeType: CapabilityPreflightChangeUnknown}
		} else {
			delete(byIdentity, object.Identity())
		}
		phase := "regular"
		if object.CRD {
			phase = "crd"
		}
		change := CapabilityPreflightResourceChange{
			ResourceIdentity: object.Identity(), APIVersion: object.APIVersion, Kind: object.Kind,
			Namespace: object.Namespace, Name: object.Name, Phase: phase, ChangeType: decision.ChangeType,
			Summary: sanitizeCapabilityPreflightText(decision.Summary, 500),
		}
		changes = append(changes, change)
		addCapabilityPreflightDiffCount(&summary, change.ChangeType)
	}
	if len(byIdentity) != 0 {
		return nil, CapabilityPreflightDiffSummary{}, ErrCapabilityPreflightEvidenceUnsafe
	}
	if mutationPlan != nil {
		if err := lifecycle.ValidateHelmMutationPlan(*mutationPlan); err != nil {
			return nil, CapabilityPreflightDiffSummary{}, ErrCapabilityPreflightEvidenceUnsafe
		}
		for _, entry := range mutationPlan.Entries {
			changeType, summaryText := CapabilityPreflightChangeDelete, "RESOURCE_WILL_BE_DELETED"
			if entry.Disposition == lifecycle.HelmMutationDispositionRetain {
				changeType, summaryText = CapabilityPreflightChangeRetain, "RESOURCE_RETAINED_BY_POLICY"
			}
			phase := "regular"
			if entry.Kind == "CustomResourceDefinition" {
				phase = "crd"
			} else if entry.Kind == "Secret" {
				phase = "secret"
			}
			change := CapabilityPreflightResourceChange{
				ResourceIdentity: entry.Identity(), APIVersion: entry.APIVersion, Kind: entry.Kind,
				Namespace: entry.Namespace, Name: entry.Name, Phase: phase, ChangeType: changeType, Summary: summaryText,
			}
			changes = append(changes, change)
			addCapabilityPreflightDiffCount(&summary, changeType)
		}
	}
	summary.Total = len(changes)
	return changes, summary, nil
}

func validCapabilityPreflightChangeType(value CapabilityPreflightChangeType) bool {
	switch value {
	case CapabilityPreflightChangeCreate, CapabilityPreflightChangeUpdate, CapabilityPreflightChangeUnchanged,
		CapabilityPreflightChangeConflict, CapabilityPreflightChangeUnknown,
		CapabilityPreflightChangeDelete, CapabilityPreflightChangeRetain:
		return true
	default:
		return false
	}
}

func addCapabilityPreflightDiffCount(summary *CapabilityPreflightDiffSummary, change CapabilityPreflightChangeType) {
	switch change {
	case CapabilityPreflightChangeCreate:
		summary.Create++
	case CapabilityPreflightChangeUpdate:
		summary.Update++
	case CapabilityPreflightChangeDelete:
		summary.Delete++
	case CapabilityPreflightChangeRetain:
		summary.Retain++
	case CapabilityPreflightChangeUnchanged:
		summary.Unchanged++
	case CapabilityPreflightChangeConflict:
		summary.Conflict++
	default:
		summary.Unknown++
	}
}

func renderRedactedCapabilityPreflightManifest(bundle lifecycle.RenderedBundle) (string, error) {
	documents := make([]string, 0, len(bundle.Objects()))
	for _, object := range bundle.Objects() {
		redacted := redactCapabilityPreflightValue(object.Object)
		encoded, err := json.MarshalIndent(redacted, "", "  ")
		if err != nil {
			return "", ErrCapabilityPreflightEvidenceUnsafe
		}
		documents = append(documents, string(encoded))
	}
	return strings.Join(documents, "\n---\n"), nil
}

func sanitizeStoredCapabilityPreflightManifest(manifest string) (string, error) {
	if len(manifest) > 2<<20 {
		return "", ErrCapabilityPreflightEvidenceUnsafe
	}
	parts := strings.Split(manifest, "\n---\n")
	documents := make([]string, 0, len(parts))
	for _, part := range parts {
		if strings.TrimSpace(part) == "" {
			continue
		}
		decoder := json.NewDecoder(strings.NewReader(part))
		decoder.UseNumber()
		var object map[string]any
		if err := decoder.Decode(&object); err != nil || object == nil {
			return "", ErrCapabilityPreflightEvidenceUnsafe
		}
		var trailing any
		if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
			return "", ErrCapabilityPreflightEvidenceUnsafe
		}
		encoded, err := json.MarshalIndent(redactCapabilityPreflightValue(object), "", "  ")
		if err != nil {
			return "", ErrCapabilityPreflightEvidenceUnsafe
		}
		documents = append(documents, string(encoded))
	}
	return strings.Join(documents, "\n---\n"), nil
}

func redactCapabilityPreflightValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(typed))
		name, _ := typed["name"].(string)
		nameSensitive := capabilityPreflightSensitiveInputKey(strings.ToLower(strings.NewReplacer("-", "", "_", "", ".", "").Replace(name)))
		for key, child := range typed {
			normalized := strings.ToLower(strings.NewReplacer("-", "", "_", "", ".", "").Replace(key))
			if sensitiveJSONKey(key) || (nameSensitive && strings.EqualFold(key, "value")) {
				result[key] = "[REDACTED]"
				continue
			}
			if normalized == "managedfields" {
				continue
			}
			result[key] = redactCapabilityPreflightValue(child)
		}
		return result
	case []any:
		result := make([]any, len(typed))
		for index, child := range typed {
			result[index] = redactCapabilityPreflightValue(child)
		}
		return result
	case string:
		return sanitizeCapabilityPreflightText(typed, 1<<20)
	default:
		return typed
	}
}

func sanitizeCapabilityPreflightText(value string, maximumRunes int) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if capabilityOperationSensitiveText.MatchString(value) {
		return "[REDACTED]"
	}
	if parsed, err := url.Parse(value); err == nil && parsed.User != nil {
		return "[REDACTED]"
	}
	return truncateCapabilityOperationText(value, maximumRunes)
}

func sanitizeCapabilityPreflightRisks(risks []lifecycle.Risk) []lifecycle.Risk {
	result := make([]lifecycle.Risk, 0, len(risks))
	for _, risk := range risks {
		if !capabilityPreflightSafeCode.MatchString(risk.Code) {
			continue
		}
		risk.ResourceIdentity = sanitizeCapabilityPreflightText(risk.ResourceIdentity, 512)
		risk.Message = sanitizeCapabilityPreflightText(risk.Message, 500)
		switch strings.ToLower(strings.TrimSpace(risk.Severity)) {
		case "critical":
			risk.Severity = "Critical"
		case "high":
			risk.Severity = "High"
		case "medium":
			risk.Severity = "Medium"
		case "low":
			risk.Severity = "Low"
		default:
			risk.Severity = "Unknown"
		}
		result = append(result, risk)
	}
	return result
}

func sanitizeCapabilityPreflightPermissions(accesses []capability.KubernetesAccess) []capability.KubernetesAccess {
	result := make([]capability.KubernetesAccess, 0, len(accesses))
	for _, access := range accesses {
		access.Group = sanitizeCapabilityPreflightText(access.Group, 253)
		access.Resource = sanitizeCapabilityPreflightText(access.Resource, 253)
		access.Subresource = sanitizeCapabilityPreflightText(access.Subresource, 253)
		access.Verb = sanitizeCapabilityPreflightText(access.Verb, 32)
		access.Namespace = sanitizeCapabilityPreflightText(access.Namespace, 253)
		access.Name = sanitizeCapabilityPreflightText(access.Name, 253)
		result = append(result, access)
	}
	return result
}

func summarizeCapabilityPreflightRisks(risks []lifecycle.Risk) CapabilityPreflightRiskSummary {
	summary := CapabilityPreflightRiskSummary{Total: len(risks)}
	for _, risk := range risks {
		switch risk.Severity {
		case "Critical":
			summary.Critical++
		case "High":
			summary.High++
		case "Medium":
			summary.Medium++
		case "Low":
			summary.Low++
		}
		if risk.RequiresApproval {
			summary.RequiresApproval++
		}
	}
	return summary
}

func preflightPersistenceProjections(resolved ResolvedCapabilityPreflight, intent CapabilityPreflightIntent) (string, string, string, string, error) {
	command := redactCapabilityPreflightValue(map[string]any{
		"action": resolved.Request.Action, "releaseName": resolved.Request.Render.ReleaseName,
		"namespace": resolved.Request.Render.Namespace, "revision": resolved.Request.Render.Revision,
		"isUpgrade": resolved.Request.Render.IsUpgrade, "kubeVersion": resolved.Request.Render.KubeVersion,
		"apiVersions":          resolved.Request.Render.APIVersions,
		"ownershipAnnotations": resolved.Request.Render.OwnershipAnnotations,
		"executor": map[string]string{
			"ref": resolved.Request.Executor.Ref, "credentialVersion": resolved.Request.Executor.CredentialVersion,
		},
	})
	values := redactCapabilityPreflightValue(resolved.Request.Render.Values)
	refs := make([]map[string]string, 0, len(resolved.Request.SecretRefs))
	for _, ref := range resolved.Request.SecretRefs {
		record := map[string]string{"provider": string(ref.Provider)}
		switch ref.Provider {
		case capability.SecretProviderOpsHub:
			record["tenantUid"], record["secretUid"], record["version"] = ref.TenantUID, ref.SecretUID, ref.Version
		case capability.SecretProviderKubernetes:
			record["clusterUid"], record["namespace"], record["name"], record["resourceVersion"] = ref.ClusterUID, ref.Namespace, ref.Name, ref.ResourceVersion
		default:
			return "", "", "", "", ErrCapabilityPreflightInvalid
		}
		refs = append(refs, record)
	}
	targetJSON := intent.Target
	if len(bytes.TrimSpace(resolved.EffectiveTarget)) != 0 {
		targetJSON = resolved.EffectiveTarget
	}
	targetValue := map[string]any{}
	if err := json.Unmarshal(targetJSON, &targetValue); err != nil {
		return "", "", "", "", ErrCapabilityPreflightInvalid
	}
	redactedTarget, ok := redactCapabilityPreflightValue(targetValue).(map[string]any)
	if !ok {
		return "", "", "", "", ErrCapabilityPreflightEvidenceUnsafe
	}
	if len(resolved.Request.SecretMaterializations) == 0 {
		delete(redactedTarget, "secretRefBindings")
	} else {
		bindings := make([]lifecycle.SecretRefBinding, 0, len(resolved.Request.SecretMaterializations))
		for _, spec := range resolved.Request.SecretMaterializations {
			bindings = append(bindings, lifecycle.SecretRefBinding{
				BindingKey: spec.BindingKey, SecretRef: spec.Reference.String(),
				RequiredKeys: append([]string(nil), spec.RequiredKeys...),
			})
		}
		// These records are derived from a verified package schema and exact
		// canonical refs. Required key names are metadata (for example
		// "password"), not Secret material, and must survive persistence so the
		// Worker can revalidate the binding without trusting client input.
		redactedTarget["secretRefBindings"] = bindings
	}
	return marshalCapabilityPreflightSafeJSON(command, values, refs, redactedTarget)
}

func marshalCapabilityPreflightSafeJSON(values ...any) (string, string, string, string, error) {
	encoded := make([]string, len(values))
	for index, value := range values {
		bytes, err := json.Marshal(value)
		if err != nil {
			return "", "", "", "", err
		}
		encoded[index] = string(bytes)
	}
	return encoded[0], encoded[1], encoded[2], encoded[3], nil
}

func decodePersistedCapabilityPreflightResult(raw string) (persistedCapabilityPreflightResult, error) {
	var result persistedCapabilityPreflightResult
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil || !result.Redacted || result.PackageKey == "" ||
		strings.TrimSpace(result.ExecutorRef) == "" || strings.TrimSpace(result.ExecutorCredentialVersion) == "" ||
		strings.TrimSpace(result.ClusterUID) == "" || strings.TrimSpace(result.Namespace) == "" || strings.TrimSpace(result.ReleaseName) == "" ||
		strings.TrimSpace(result.ActorUID) == "" || strings.TrimSpace(result.ActorTenantUID) == "" ||
		!capabilityPreflightDigestPattern.MatchString(result.ReceiptBindingMAC) ||
		!capabilityPreflightSafeCode.MatchString(result.ReceiptBindingKeyVersion) ||
		!capabilityPreflightDigestPattern.MatchString(result.EvidenceDigest) {
		return persistedCapabilityPreflightResult{}, ErrCapabilityPreflightEvidenceUnsafe
	}
	if err := lifecycle.ValidateServerPrivatePhaseEvidence(result.ServerPrivatePhaseEvidence); err != nil {
		return persistedCapabilityPreflightResult{}, ErrCapabilityPreflightEvidenceUnsafe
	}
	if result.HelmMutationPlan != nil {
		if err := lifecycle.ValidateHelmMutationPlan(*result.HelmMutationPlan); err != nil {
			return persistedCapabilityPreflightResult{}, ErrCapabilityPreflightEvidenceUnsafe
		}
	}
	if result.ServerPrivatePhaseEvidence != nil && (!capabilityPreflightDigestPattern.MatchString(result.CRDBaselineHash) ||
		!capabilityPreflightDigestPattern.MatchString(result.RegularBaselineHash) ||
		!capabilityPreflightDigestPattern.MatchString(result.SecretBaselineHash)) {
		return persistedCapabilityPreflightResult{}, ErrCapabilityPreflightEvidenceUnsafe
	}
	// Defensive second-pass sanitization protects reads if a row was modified
	// outside this service.
	result.Risks = sanitizeCapabilityPreflightRisks(result.Risks)
	result.Permissions = sanitizeCapabilityPreflightPermissions(result.Permissions)
	for index := range result.ResourceChanges {
		result.ResourceChanges[index].Summary = sanitizeCapabilityPreflightText(result.ResourceChanges[index].Summary, 500)
	}
	return result, nil
}

func projectCapabilityPreflightReceipt(receipt model.Preflight, persisted persistedCapabilityPreflightResult, token string, replayed bool) CapabilityPreflightReceipt {
	return CapabilityPreflightReceipt{
		SchemaVersion: capability.SchemaVersion, PreflightToken: token, PackageKey: persisted.PackageKey,
		PackageVersionID: persisted.PackageVersionID, Action: capability.ActionName(receipt.Action),
		ActionSpec: extractCapabilityPreflightReceiptActionSpec(receipt.TargetJSON),
		ExpiresAt:  receipt.ExpiresAt.UTC().Format(time.RFC3339Nano), DisplayManifestDigest: receipt.DisplayManifestDigest,
		RendererVersion: receipt.RendererVersion, ResourceBaselineHash: receipt.ResourceBaselineHash,
		RiskSetHash: receipt.RiskSetHash, HMACProtected: receipt.ExecutionBundleMAC != "",
		ReceiptHMACProtected: persisted.ReceiptBindingMAC != "",
		RiskSummary:          persisted.RiskSummary, DiffSummary: projectCapabilityPreflightDiffSummary(persisted.DiffSummary),
		Risks: persisted.Risks, Permissions: projectCapabilityPreflightPermissions(persisted.Permissions), Replayed: replayed,
	}
}

func projectCapabilityPreflightDiffSummary(value CapabilityPreflightDiffSummary) CapabilityPreflightPublicDiffSummary {
	return CapabilityPreflightPublicDiffSummary{
		Create: value.Create, Update: value.Update, Delete: value.Delete, Retain: value.Retain,
		Unchanged: value.Unchanged, Conflict: value.Conflict, Unknown: value.Unknown, Total: value.Total,
	}
}

func projectCapabilityPreflightPermissions(values []capability.KubernetesAccess) []CapabilityPreflightKubernetesAccess {
	result := make([]CapabilityPreflightKubernetesAccess, len(values))
	for index, value := range values {
		result[index] = CapabilityPreflightKubernetesAccess{
			Group: value.Group, Resource: value.Resource, Subresource: value.Subresource,
			Verb: value.Verb, Namespace: value.Namespace, Name: value.Name,
		}
	}
	return result
}

func extractCapabilityPreflightReceiptActionSpec(targetJSON string) json.RawMessage {
	var target map[string]json.RawMessage
	decoder := json.NewDecoder(strings.NewReader(targetJSON))
	if err := decoder.Decode(&target); err != nil {
		return json.RawMessage(`{}`)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return json.RawMessage(`{}`)
	}
	actionSpec := target["actionSpec"]
	if len(bytes.TrimSpace(actionSpec)) == 0 {
		return json.RawMessage(`{}`)
	}
	canonical, _, err := canonicalCapabilityPreflightJSONObject(actionSpec)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return canonical
}

func capabilityPreflightReceiptBindingPayload(receipt model.Preflight, persisted persistedCapabilityPreflightResult) ([]byte, error) {
	targetJSON, err := capability.CanonicalizeStoredJSON(receipt.TargetJSON, 2<<20)
	if err != nil {
		return nil, ErrCapabilityPreflightEvidenceUnsafe
	}
	commandJSON, err := capability.CanonicalizeStoredJSON(receipt.CanonicalCommandJSONRedacted, 128<<10)
	if err != nil {
		return nil, ErrCapabilityPreflightEvidenceUnsafe
	}
	valuesJSON, err := capability.CanonicalizeStoredJSON(receipt.EffectiveValuesRedactedJSON, 2<<20)
	if err != nil {
		return nil, ErrCapabilityPreflightEvidenceUnsafe
	}
	secretRefsJSON, err := capability.CanonicalizeStoredJSON(receipt.SecretRefVersionsJSON, 256<<10)
	if err != nil {
		return nil, ErrCapabilityPreflightEvidenceUnsafe
	}
	payload := struct {
		PreflightUID              string                `json:"preflightUid"`
		ClusterID                 uint64                `json:"clusterId"`
		ActorID                   uint64                `json:"actorId"`
		PackageKey                string                `json:"packageKey"`
		PackageVersionID          uint64                `json:"packageVersionInternalId"`
		PackageVersionUID         string                `json:"packageVersionId"`
		Action                    capability.ActionName `json:"action"`
		InstallationID            *uint64               `json:"installationId"`
		BaseRevisionID            *uint64               `json:"baseRevisionId"`
		BaseGeneration            uint64                `json:"baseGeneration"`
		ArtifactDigest            string                `json:"artifactDigest"`
		RequestHash               string                `json:"requestHash"`
		RenderContextHash         string                `json:"renderContextHash"`
		TargetJSON                string                `json:"targetJson"`
		CanonicalCommandJSON      string                `json:"canonicalCommandJsonRedacted"`
		EffectiveValuesJSON       string                `json:"effectiveValuesJsonRedacted"`
		SecretRefVersionsJSON     string                `json:"secretRefVersionsJson"`
		DisplayManifestDigest     string                `json:"displayManifestDigest"`
		ResourceBaselineHash      string                `json:"resourceBaselineHash"`
		RiskSetHash               string                `json:"riskSetHash"`
		ExecutionBundleMAC        string                `json:"executionBundleMac"`
		ExecutionMACKeyVersion    string                `json:"executionMacKeyVersion"`
		ExecutorRef               string                `json:"executorRef"`
		ExecutorCredentialVersion string                `json:"executorCredentialVersion"`
		Namespace                 string                `json:"namespace"`
		ReleaseName               string                `json:"releaseName"`
		EvidenceDigest            string                `json:"evidenceDigest"`
		ExpiresAt                 string                `json:"expiresAt"`
	}{
		PreflightUID: receipt.UID, ClusterID: receipt.ClusterID, ActorID: receipt.OperatorID,
		PackageKey: persisted.PackageKey, PackageVersionID: receipt.PackageVersionID,
		PackageVersionUID: persisted.PackageVersionID, Action: capability.ActionName(receipt.Action),
		InstallationID: receipt.InstallationID, BaseRevisionID: receipt.BaseRevisionID, BaseGeneration: receipt.BaseGeneration,
		ArtifactDigest: receipt.ArtifactDigest, RequestHash: receipt.RequestHash, RenderContextHash: receipt.RenderContextHash,
		TargetJSON: targetJSON, CanonicalCommandJSON: commandJSON,
		EffectiveValuesJSON: valuesJSON, SecretRefVersionsJSON: secretRefsJSON,
		DisplayManifestDigest: receipt.DisplayManifestDigest, ResourceBaselineHash: receipt.ResourceBaselineHash,
		RiskSetHash: receipt.RiskSetHash, ExecutionBundleMAC: receipt.ExecutionBundleMAC,
		ExecutionMACKeyVersion: receipt.MACKeyVersion, ExecutorRef: persisted.ExecutorRef,
		ExecutorCredentialVersion: persisted.ExecutorCredentialVersion,
		Namespace:                 persisted.Namespace,
		ReleaseName:               persisted.ReleaseName,
		EvidenceDigest:            persisted.EvidenceDigest,
		ExpiresAt:                 receipt.ExpiresAt.UTC().Format(time.RFC3339Nano),
	}
	return json.Marshal(payload)
}

func capabilityPreflightEvidenceDigest(persisted persistedCapabilityPreflightResult) (string, error) {
	persisted.ReceiptBindingMAC = ""
	persisted.ReceiptBindingKeyVersion = ""
	persisted.EvidenceDigest = ""
	encoded, err := json.Marshal(persisted)
	if err != nil {
		return "", ErrCapabilityPreflightEvidenceUnsafe
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

func capabilityPreflightHash(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

type gormCapabilityPreflightRepository struct {
	db *gorm.DB
}

func NewGormCapabilityPreflightRepository(db *gorm.DB) CapabilityPreflightRepository {
	return &gormCapabilityPreflightRepository{db: db}
}

func (repository *gormCapabilityPreflightRepository) FindActiveByRequestScope(ctx context.Context, clusterID, actorID uint64, requestHash string, now time.Time) (model.Preflight, error) {
	if repository == nil || repository.db == nil {
		return model.Preflight{}, errors.New("preflight database is not configured")
	}
	var receipt model.Preflight
	err := repository.db.WithContext(ctx).
		Where("cluster_id = ? AND operator_id = ? AND request_hash = ? AND expires_at > ?", clusterID, actorID, requestHash, now.UTC()).
		Order("created_at DESC").First(&receipt).Error
	return receipt, err
}

func (repository *gormCapabilityPreflightRepository) SaveIdempotent(ctx context.Context, receipt model.Preflight, now time.Time) (stored model.Preflight, created bool, err error) {
	if repository == nil || repository.db == nil {
		return model.Preflight{}, false, errors.New("preflight database is not configured")
	}
	if repository.db.Dialector.Name() != "mysql" {
		return model.Preflight{}, false, errors.New("preflight persistence requires MySQL advisory locking")
	}
	lockName := "opshub:preflight:" + capabilityPreflightHash(strings.Join([]string{
		strconv.FormatUint(receipt.ClusterID, 10), strconv.FormatUint(receipt.OperatorID, 10), receipt.RequestHash,
	}, "\x00"))[:32]
	err = repository.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var acquired int
		if rawErr := tx.Raw("SELECT GET_LOCK(?, ?)", lockName, 5).Scan(&acquired).Error; rawErr != nil {
			return rawErr
		}
		if acquired != 1 {
			return errors.New("timed out acquiring preflight idempotency lock")
		}
		defer func() { _ = tx.Exec("SELECT RELEASE_LOCK(?)", lockName).Error }()

		var existing model.Preflight
		findErr := tx.Where("cluster_id = ? AND operator_id = ? AND request_hash = ? AND expires_at > ?",
			receipt.ClusterID, receipt.OperatorID, receipt.RequestHash, now.UTC()).
			Order("created_at DESC").First(&existing).Error
		switch {
		case findErr == nil:
			if existing.RenderContextHash != receipt.RenderContextHash {
				return ErrCapabilityPreflightIdempotencyConflict
			}
			stored, created = existing, false
			return nil
		case !errors.Is(findErr, gorm.ErrRecordNotFound):
			return findErr
		}
		if createErr := tx.Create(&receipt).Error; createErr != nil {
			return createErr
		}
		stored, created = receipt, true
		return nil
	})
	return stored, created, err
}

func (repository *gormCapabilityPreflightRepository) GetByUIDScope(ctx context.Context, uid string, clusterID, actorID uint64) (model.Preflight, error) {
	if repository == nil || repository.db == nil {
		return model.Preflight{}, errors.New("preflight database is not configured")
	}
	var receipt model.Preflight
	err := repository.db.WithContext(ctx).Where("uid = ? AND cluster_id = ? AND operator_id = ?", uid, clusterID, actorID).First(&receipt).Error
	return receipt, err
}

// MemoryCapabilityPreflightRepository is a race-safe test/dev double. The kind
// deployment should use the GORM repository so receipts survive restarts.
type MemoryCapabilityPreflightRepository struct {
	mu      sync.Mutex
	nextID  uint64
	byUID   map[string]model.Preflight
	byScope map[string]string
}

func NewMemoryCapabilityPreflightRepository() *MemoryCapabilityPreflightRepository {
	return &MemoryCapabilityPreflightRepository{nextID: 1, byUID: map[string]model.Preflight{}, byScope: map[string]string{}}
}

func (repository *MemoryCapabilityPreflightRepository) FindActiveByRequestScope(_ context.Context, clusterID, actorID uint64, requestHash string, now time.Time) (model.Preflight, error) {
	if repository == nil {
		return model.Preflight{}, errors.New("preflight repository is unavailable")
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	scope := strings.Join([]string{strconv.FormatUint(clusterID, 10), strconv.FormatUint(actorID, 10), requestHash}, "\x00")
	uid := repository.byScope[scope]
	receipt, found := repository.byUID[uid]
	if !found || !now.UTC().Before(receipt.ExpiresAt.UTC()) {
		return model.Preflight{}, gorm.ErrRecordNotFound
	}
	return receipt, nil
}

func (repository *MemoryCapabilityPreflightRepository) SaveIdempotent(_ context.Context, receipt model.Preflight, now time.Time) (model.Preflight, bool, error) {
	if repository == nil {
		return model.Preflight{}, false, errors.New("preflight repository is unavailable")
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	scope := strings.Join([]string{strconv.FormatUint(receipt.ClusterID, 10), strconv.FormatUint(receipt.OperatorID, 10), receipt.RequestHash}, "\x00")
	if uid := repository.byScope[scope]; uid != "" {
		existing := repository.byUID[uid]
		if now.UTC().Before(existing.ExpiresAt.UTC()) {
			if existing.RenderContextHash != receipt.RenderContextHash {
				return model.Preflight{}, false, ErrCapabilityPreflightIdempotencyConflict
			}
			return existing, false, nil
		}
	}
	receipt.ID = repository.nextID
	repository.nextID++
	repository.byUID[receipt.UID] = receipt
	repository.byScope[scope] = receipt.UID
	return receipt, true, nil
}

func (repository *MemoryCapabilityPreflightRepository) GetByUIDScope(_ context.Context, uid string, clusterID, actorID uint64) (model.Preflight, error) {
	if repository == nil {
		return model.Preflight{}, errors.New("preflight repository is unavailable")
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	receipt, found := repository.byUID[uid]
	if !found || receipt.ClusterID != clusterID || receipt.OperatorID != actorID {
		return model.Preflight{}, gorm.ErrRecordNotFound
	}
	return receipt, nil
}
