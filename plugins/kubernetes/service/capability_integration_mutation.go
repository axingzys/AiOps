// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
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
	"gorm.io/gorm/clause"
)

const (
	DefaultCapabilityIntegrationReceiptTTL = 5 * time.Minute
	MaximumCapabilityIntegrationReceiptTTL = 15 * time.Minute
	maximumCapabilityIntegrationConfigSize = 64 << 10
)

var (
	ErrCapabilityIntegrationDisabled            = errors.New("capability integration mutations are disabled")
	ErrCapabilityIntegrationInvalid             = errors.New("invalid capability integration request")
	ErrCapabilityIntegrationInlineSecret        = errors.New("inline integration secret material is forbidden")
	ErrCapabilityIntegrationDriverUnavailable   = errors.New("capability integration driver is unavailable")
	ErrCapabilityIntegrationTestFailed          = errors.New("capability integration connection test failed")
	ErrCapabilityIntegrationIdempotencyConflict = errors.New("capability integration idempotency key was reused")
	ErrCapabilityIntegrationTestRequired        = errors.New("capability integration test receipt is required")
	ErrCapabilityIntegrationTestNotFound        = errors.New("capability integration test receipt was not found")
	ErrCapabilityIntegrationTestExpired         = errors.New("capability integration test receipt expired")
	ErrCapabilityIntegrationTestRequestChanged  = errors.New("capability integration test request changed")
	ErrCapabilityIntegrationTestBaseChanged     = errors.New("capability integration test base changed")
	ErrCapabilityIntegrationTestAlreadyConsumed = errors.New("capability integration test receipt was already consumed")
	ErrCapabilityIntegrationReceiptUnsafe       = errors.New("capability integration test receipt failed integrity validation")
	ErrCapabilityIntegrationETagRequired        = errors.New("capability integration etag precondition is required")
	ErrCapabilityIntegrationInvalidETag         = errors.New("capability integration etag is invalid")
	ErrCapabilityIntegrationETagMismatch        = errors.New("capability integration etag does not match")
	ErrCapabilityIntegrationResourceExists      = errors.New("capability integration binding already exists")
	ErrCapabilityIntegrationAlreadyBound        = errors.New("capability integration is already bound")
	ErrCapabilityIntegrationNotBound            = errors.New("capability integration is not bound")
)

var (
	capabilityIntegrationKeyPattern     = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9._-]{0,118}[a-z0-9])?$`)
	capabilityIntegrationUIDPattern     = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)
	capabilityIntegrationSafeCode       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,95}$`)
	capabilityIntegrationServerName     = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	capabilityIntegrationSafeRequestID  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,119}$`)
	capabilityIntegrationSHA256         = regexp.MustCompile(`^[a-f0-9]{64}$`)
	capabilityIntegrationSensitiveToken = regexp.MustCompile(`(?i)(password|passwd|token|api.?key|access.?key|private.?key|client.?secret|credential|authorization|cookie|string.?data|secret.?material)`)
)

type CapabilityIntegrationIntent string

const (
	CapabilityIntegrationIntentCreate CapabilityIntegrationIntent = "create"
	CapabilityIntegrationIntentUpdate CapabilityIntegrationIntent = "update"
	CapabilityIntegrationIntentRebind CapabilityIntegrationIntent = "rebind"
	CapabilityIntegrationIntentUnbind CapabilityIntegrationIntent = "unbind"
)

type CapabilityIntegrationTLSInput struct {
	Mode        string  `json:"mode"`
	ServerName  *string `json:"serverName,omitempty"`
	CASecretRef *string `json:"caSecretRef,omitempty"`
}

type CapabilityIntegrationConfiguration struct {
	EndpointURL   string                        `json:"endpointUrl"`
	AuthSecretRef *string                       `json:"authSecretRef,omitempty"`
	TLS           CapabilityIntegrationTLSInput `json:"tls"`
	Config        json.RawMessage               `json:"config"`
}

type CapabilityIntegrationTestRequest struct {
	ClusterID      uint64                             `json:"-"`
	ActorID        uint64                             `json:"-"`
	ActorName      string                             `json:"-"`
	IdempotencyKey string                             `json:"-"`
	IntegrationKey string                             `json:"integrationKey"`
	Intent         CapabilityIntegrationIntent        `json:"intent"`
	Configuration  CapabilityIntegrationConfiguration `json:"configuration"`
}

type CapabilityIntegrationMutationRequest struct {
	ClusterID      uint64                             `json:"-"`
	ActorID        uint64                             `json:"-"`
	ActorName      string                             `json:"-"`
	IdempotencyKey string                             `json:"-"`
	RequestID      string                             `json:"-"`
	TraceID        *string                            `json:"-"`
	Intent         CapabilityIntegrationIntent        `json:"-"`
	IfMatch        string                             `json:"-"`
	IfNoneMatch    bool                               `json:"-"`
	IntegrationKey string                             `json:"integrationKey,omitempty"`
	TestToken      string                             `json:"testToken,omitempty"`
	RequestHash    string                             `json:"requestHash,omitempty"`
	Configuration  CapabilityIntegrationConfiguration `json:"configuration,omitempty"`
}

type CapabilityIntegrationTestBase struct {
	BindingID  *string `json:"bindingId"`
	Generation uint64  `json:"generation"`
	ETag       *string `json:"etag"`
}

type CapabilityIntegrationTestReceiptPayload struct {
	SchemaVersion string                        `json:"schemaVersion"`
	TestToken     string                        `json:"testToken"`
	RequestHash   string                        `json:"requestHash"`
	Intent        CapabilityIntegrationIntent   `json:"intent"`
	Base          CapabilityIntegrationTestBase `json:"base"`
	ExpiresAt     string                        `json:"expiresAt"`
	Replayed      bool                          `json:"-"`
}

type CapabilityIntegrationMutationResult struct {
	Payload  capability.IntegrationDetailPayload
	Replayed bool
	Created  bool
}

type CapabilityIntegrationSecurityContext struct {
	Actor      capability.ActorIdentity
	Executor   capability.ExecutorIdentity
	ClusterUID string
}

type CapabilityIntegrationSecurityResolver interface {
	ResolveIntegrationSecurity(context.Context, uint64, uint64) (CapabilityIntegrationSecurityContext, error)
}

type CapabilityIntegrationAuthorizer interface {
	Authorize(context.Context, capability.ActorIdentity, capability.ExecutorIdentity, capability.ActionName, capability.AuthorizationScope, []capability.KubernetesAccess) error
}

// CapabilityIntegrationMutationGate is supplied only by an isolated kind
// overlay. A nil/empty gate always denies both tests and mutations.
type CapabilityIntegrationMutationGate interface {
	AllowsIntegration(context.Context, uint64, string) (bool, error)
}

type CapabilityIntegrationTarget struct {
	ClusterID      uint64
	IntegrationKey string
}

type StaticKindCapabilityIntegrationGate struct {
	targets map[string]struct{}
}

func NewStaticKindCapabilityIntegrationGate(targets ...CapabilityIntegrationTarget) *StaticKindCapabilityIntegrationGate {
	gate := &StaticKindCapabilityIntegrationGate{targets: make(map[string]struct{}, len(targets))}
	for _, target := range targets {
		key := normalizeCapabilityIntegrationKey(target.IntegrationKey)
		if target.ClusterID == 0 || !capabilityIntegrationKeyPattern.MatchString(key) {
			continue
		}
		gate.targets[capabilityIntegrationTargetKey(target.ClusterID, key)] = struct{}{}
	}
	return gate
}

func (gate *StaticKindCapabilityIntegrationGate) AllowsIntegration(_ context.Context, clusterID uint64, integrationKey string) (bool, error) {
	if gate == nil {
		return false, nil
	}
	_, allowed := gate.targets[capabilityIntegrationTargetKey(clusterID, normalizeCapabilityIntegrationKey(integrationKey))]
	return allowed, nil
}

func capabilityIntegrationTargetKey(clusterID uint64, integrationKey string) string {
	return strconv.FormatUint(clusterID, 10) + "\x00" + integrationKey
}

type CapabilityIntegrationProbeResult struct {
	Health       capability.HealthStatus `json:"health"`
	Capabilities map[string]bool         `json:"capabilities"`
}

type CapabilityIntegrationDriverConfig struct {
	IntegrationKey     string
	EndpointURL        string
	TLSMode            string
	ServerName         string
	NonSensitiveConfig json.RawMessage
	AuthSecretRef      *capability.CanonicalSecretRef
	CASecretRef        *capability.CanonicalSecretRef
}

type CapabilityIntegrationConnectionTest struct {
	Config   CapabilityIntegrationDriverConfig
	Actor    capability.ActorIdentity
	Executor capability.ExecutorIdentity
	// HTTPClient revalidates DNS on every connection and redirect, disables
	// ambient proxies/cookies, and enforces the configured response limits.
	// Trusted drivers must use this client for all endpoint traffic.
	HTTPClient *http.Client
}

type CapabilityIntegrationDriver interface {
	ValidateConfig(context.Context, CapabilityIntegrationDriverConfig) error
	TestConnection(context.Context, CapabilityIntegrationConnectionTest) (CapabilityIntegrationProbeResult, error)
}

type CapabilityIntegrationDriverRegistry interface {
	IntegrationDriver(string) (CapabilityIntegrationDriver, bool)
}

type StaticCapabilityIntegrationDriverRegistry map[string]CapabilityIntegrationDriver

func (registry StaticCapabilityIntegrationDriverRegistry) IntegrationDriver(key string) (CapabilityIntegrationDriver, bool) {
	driver, found := registry[normalizeCapabilityIntegrationKey(key)]
	return driver, found && driver != nil
}

type CapabilityIntegrationRepository interface {
	GetBinding(context.Context, uint64, string) (model.IntegrationBinding, error)
	FindReceiptByIdempotency(context.Context, uint64, uint64, string, string) (model.IntegrationTestReceipt, error)
	SaveReceiptIdempotent(context.Context, model.IntegrationTestReceipt) (model.IntegrationTestReceipt, bool, error)
	ApplyMutation(context.Context, capabilityIntegrationMutationCommand, capabilityIntegrationReceiptCodec) (CapabilityIntegrationMutationResult, error)
}

type capabilityIntegrationReceiptCodec interface {
	Mint(string, uint64, uint64, time.Time) (string, error)
	Verify(string, uint64, uint64, time.Time) (string, bool, error)
	SignBinding([]byte) (string, string, error)
	VerifyBinding([]byte, string, string) bool
}

type HMACCapabilityIntegrationTokenCodec struct {
	keyVersion string
	key        []byte
}

func NewHMACCapabilityIntegrationTokenCodec(key []byte) (*HMACCapabilityIntegrationTokenCodec, error) {
	return NewVersionedHMACCapabilityIntegrationTokenCodec("integration-receipt-v1", key)
}

func NewVersionedHMACCapabilityIntegrationTokenCodec(keyVersion string, key []byte) (*HMACCapabilityIntegrationTokenCodec, error) {
	if !capabilityIntegrationSafeCode.MatchString(keyVersion) {
		return nil, errors.New("integration receipt HMAC key version is invalid")
	}
	if len(key) < 32 {
		return nil, errors.New("integration receipt HMAC key must contain at least 32 bytes")
	}
	return &HMACCapabilityIntegrationTokenCodec{keyVersion: keyVersion, key: append([]byte(nil), key...)}, nil
}

func (codec *HMACCapabilityIntegrationTokenCodec) Mint(uid string, clusterID, actorID uint64, expiresAt time.Time) (string, error) {
	if codec == nil || len(codec.key) < 32 || !capabilityIntegrationUIDPattern.MatchString(uid) || clusterID == 0 || actorID == 0 {
		return "", errors.New("invalid integration receipt token scope")
	}
	expires := strconv.FormatInt(expiresAt.UTC().Unix(), 36)
	payload := capabilityIntegrationTokenPayload(uid, clusterID, actorID, expires)
	mac := hmac.New(sha256.New, codec.key)
	_, _ = mac.Write([]byte(payload))
	return uid + "." + expires + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// Verify returns the receipt UID even when the signed token is expired. The
// transaction may then replay an already-completed idempotent mutation, while
// still rejecting an expired, unconsumed receipt.
func (codec *HMACCapabilityIntegrationTokenCodec) Verify(token string, clusterID, actorID uint64, now time.Time) (string, bool, error) {
	if codec == nil || len(codec.key) < 32 || clusterID == 0 || actorID == 0 || strings.TrimSpace(token) != token || len(token) > 180 {
		return "", false, ErrCapabilityIntegrationTestNotFound
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || !capabilityIntegrationUIDPattern.MatchString(parts[0]) || parts[1] == "" {
		return "", false, ErrCapabilityIntegrationTestNotFound
	}
	expiresUnix, err := strconv.ParseInt(parts[1], 36, 64)
	if err != nil || expiresUnix <= 0 {
		return "", false, ErrCapabilityIntegrationTestNotFound
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(signature) != sha256.Size || base64.RawURLEncoding.EncodeToString(signature) != parts[2] {
		return "", false, ErrCapabilityIntegrationTestNotFound
	}
	mac := hmac.New(sha256.New, codec.key)
	_, _ = mac.Write([]byte(capabilityIntegrationTokenPayload(parts[0], clusterID, actorID, parts[1])))
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return "", false, ErrCapabilityIntegrationTestNotFound
	}
	return parts[0], !now.UTC().Before(time.Unix(expiresUnix, 0).UTC()), nil
}

func (codec *HMACCapabilityIntegrationTokenCodec) SignBinding(payload []byte) (string, string, error) {
	if codec == nil || len(codec.key) < 32 || len(payload) == 0 {
		return "", "", errors.New("integration receipt HMAC is not configured")
	}
	mac := hmac.New(sha256.New, codec.key)
	_, _ = mac.Write([]byte(codec.keyVersion + "\x00"))
	_, _ = mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil)), codec.keyVersion, nil
}

func (codec *HMACCapabilityIntegrationTokenCodec) VerifyBinding(payload []byte, expected, keyVersion string) bool {
	if codec == nil || len(codec.key) < 32 || keyVersion != codec.keyVersion || len(payload) == 0 {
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

func capabilityIntegrationTokenPayload(uid string, clusterID, actorID uint64, expires string) string {
	return strings.Join([]string{uid, strconv.FormatUint(clusterID, 10), strconv.FormatUint(actorID, 10), expires}, "\x00")
}

type CapabilityIntegrationService struct {
	repository     CapabilityIntegrationRepository
	security       CapabilityIntegrationSecurityResolver
	authorizer     CapabilityIntegrationAuthorizer
	gate           CapabilityIntegrationMutationGate
	drivers        CapabilityIntegrationDriverRegistry
	endpointPolicy lifecycle.IntegrationEndpointPolicy
	tokens         capabilityIntegrationReceiptCodec
	ttl            time.Duration
	now            func() time.Time
	newUID         func() (string, error)
}

func NewCapabilityIntegrationService(
	db *gorm.DB,
	security CapabilityIntegrationSecurityResolver,
	authorizer CapabilityIntegrationAuthorizer,
	gate CapabilityIntegrationMutationGate,
	drivers CapabilityIntegrationDriverRegistry,
	endpointPolicy lifecycle.IntegrationEndpointPolicy,
	tokens *HMACCapabilityIntegrationTokenCodec,
	ttl time.Duration,
) (*CapabilityIntegrationService, error) {
	if db == nil {
		return nil, errors.New("integration database is not configured")
	}
	return NewCapabilityIntegrationServiceWithRepository(
		&gormCapabilityIntegrationRepository{db: db}, security, authorizer, gate, drivers, endpointPolicy, tokens, ttl,
	)
}

func NewCapabilityIntegrationServiceWithRepository(
	repository CapabilityIntegrationRepository,
	security CapabilityIntegrationSecurityResolver,
	authorizer CapabilityIntegrationAuthorizer,
	gate CapabilityIntegrationMutationGate,
	drivers CapabilityIntegrationDriverRegistry,
	endpointPolicy lifecycle.IntegrationEndpointPolicy,
	tokens capabilityIntegrationReceiptCodec,
	ttl time.Duration,
) (*CapabilityIntegrationService, error) {
	if repository == nil || security == nil || authorizer == nil || drivers == nil || tokens == nil {
		return nil, errors.New("integration service dependencies are incomplete")
	}
	if ttl == 0 {
		ttl = DefaultCapabilityIntegrationReceiptTTL
	}
	if ttl < time.Minute || ttl > MaximumCapabilityIntegrationReceiptTTL {
		return nil, errors.New("integration receipt TTL must be between one and fifteen minutes")
	}
	if endpointPolicy.DNSResolver == nil {
		endpointPolicy = lifecycle.DefaultIntegrationEndpointPolicy()
	}
	return &CapabilityIntegrationService{
		repository: repository, security: security, authorizer: authorizer, gate: gate, drivers: drivers,
		endpointPolicy: endpointPolicy, tokens: tokens, ttl: ttl,
		now: func() time.Time { return time.Now().UTC() }, newUID: capability.NewUID,
	}, nil
}

func (service *CapabilityIntegrationService) Test(ctx context.Context, request CapabilityIntegrationTestRequest) (CapabilityIntegrationTestReceiptPayload, error) {
	if service == nil || service.repository == nil || service.security == nil || service.authorizer == nil || service.drivers == nil || service.tokens == nil {
		return CapabilityIntegrationTestReceiptPayload{}, ErrCapabilityIntegrationDisabled
	}
	request.IntegrationKey = normalizeCapabilityIntegrationKey(request.IntegrationKey)
	request.ActorName = normalizeCapabilityIntegrationActorName(request.ActorName, request.ActorID)
	request.IdempotencyKey = strings.TrimSpace(request.IdempotencyKey)
	if request.ClusterID == 0 || request.ActorID == 0 || !capabilityIntegrationKeyPattern.MatchString(request.IntegrationKey) ||
		capability.ValidateIdempotencyKey(request.IdempotencyKey) != nil || !capabilityIntegrationTestIntent(request.Intent) {
		return CapabilityIntegrationTestReceiptPayload{}, ErrCapabilityIntegrationInvalid
	}
	if err := service.authorizeGate(ctx, request.ClusterID, request.IntegrationKey); err != nil {
		return CapabilityIntegrationTestReceiptPayload{}, err
	}
	security, err := service.resolveSecurity(ctx, request.ClusterID, request.ActorID)
	if err != nil {
		return CapabilityIntegrationTestReceiptPayload{}, err
	}
	configuration, err := canonicalizeCapabilityIntegrationConfiguration(ctx, request.IntegrationKey, request.Configuration, security, service.endpointPolicy)
	if err != nil {
		return CapabilityIntegrationTestReceiptPayload{}, err
	}
	base, err := service.integrationTestBase(ctx, request.ClusterID, request.IntegrationKey, request.Intent)
	if err != nil {
		return CapabilityIntegrationTestReceiptPayload{}, err
	}
	requestHash, err := capabilityIntegrationRequestHash(request.ClusterID, request.ActorID, request.IntegrationKey, request.Intent, base, configuration)
	if err != nil {
		return CapabilityIntegrationTestReceiptPayload{}, err
	}
	if err := service.authorize(ctx, security, capability.ActionIntegrationTest, configuration); err != nil {
		return CapabilityIntegrationTestReceiptPayload{}, err
	}

	existing, findErr := service.repository.FindReceiptByIdempotency(ctx, request.ClusterID, request.ActorID, request.IntegrationKey, request.IdempotencyKey)
	if findErr == nil {
		if existing.RequestHash != requestHash {
			return CapabilityIntegrationTestReceiptPayload{}, ErrCapabilityIntegrationIdempotencyConflict
		}
		persisted, decodeErr := decodePersistedCapabilityIntegrationResult(existing.ResultJSON)
		if decodeErr != nil || !verifyCapabilityIntegrationReceipt(existing, persisted, service.tokens) {
			return CapabilityIntegrationTestReceiptPayload{}, ErrCapabilityIntegrationReceiptUnsafe
		}
		if !service.now().UTC().Before(existing.ExpiresAt.UTC()) {
			return CapabilityIntegrationTestReceiptPayload{}, ErrCapabilityIntegrationTestExpired
		}
		return service.projectTestReceipt(existing, true)
	}
	if !errors.Is(findErr, gorm.ErrRecordNotFound) {
		return CapabilityIntegrationTestReceiptPayload{}, findErr
	}

	driver, found := service.drivers.IntegrationDriver(request.IntegrationKey)
	if !found {
		return CapabilityIntegrationTestReceiptPayload{}, ErrCapabilityIntegrationDriverUnavailable
	}
	if err := driver.ValidateConfig(ctx, configuration.driverConfig); err != nil {
		return CapabilityIntegrationTestReceiptPayload{}, fmt.Errorf("%w: %v", ErrCapabilityIntegrationInvalid, err)
	}
	httpClient, err := lifecycle.NewIntegrationHTTPClient(service.endpointPolicy)
	if err != nil {
		return CapabilityIntegrationTestReceiptPayload{}, ErrCapabilityIntegrationDriverUnavailable
	}
	probe, err := driver.TestConnection(ctx, CapabilityIntegrationConnectionTest{
		Config: configuration.driverConfig, Actor: security.Actor, Executor: security.Executor, HTTPClient: httpClient,
	})
	if err != nil {
		return CapabilityIntegrationTestReceiptPayload{}, fmt.Errorf("%w: %v", ErrCapabilityIntegrationTestFailed, err)
	}
	probe, err = normalizeCapabilityIntegrationProbe(probe)
	if err != nil {
		return CapabilityIntegrationTestReceiptPayload{}, err
	}

	now := service.now().UTC().Truncate(time.Millisecond)
	uid, err := service.newUID()
	if err != nil {
		return CapabilityIntegrationTestReceiptPayload{}, err
	}
	expiresAt := now.Add(service.ttl).Truncate(time.Second)
	baseUID, baseETag := base.BindingID, base.ETag
	receipt := model.IntegrationTestReceipt{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: uid},
		ClusterID:            request.ClusterID, IntegrationKey: request.IntegrationKey, OperatorID: request.ActorID,
		Intent: string(request.Intent), BaseBindingUID: baseUID, BaseGeneration: base.Generation, BaseETag: baseETag,
		CanonicalConfigRedacted: string(configuration.redactedJSON), RequestHash: requestHash,
		IdempotencyKey: request.IdempotencyKey, SecretRefVersion: optionalCapabilityIntegrationString(string(configuration.secretRefsJSON)),
		ExpiresAt: expiresAt, CreatedAt: now,
	}
	persisted := persistedCapabilityIntegrationReceiptResult{
		Probe: probe, ExecutorRef: security.Executor.Ref, ExecutorCredentialVersion: security.Executor.CredentialVersion,
	}
	bindingPayload, err := capabilityIntegrationReceiptBindingPayload(receipt, persisted)
	if err != nil {
		return CapabilityIntegrationTestReceiptPayload{}, err
	}
	persisted.ReceiptBindingMAC, persisted.ReceiptBindingKeyVersion, err = service.tokens.SignBinding(bindingPayload)
	if err != nil {
		return CapabilityIntegrationTestReceiptPayload{}, err
	}
	encodedResult, err := json.Marshal(persisted)
	if err != nil {
		return CapabilityIntegrationTestReceiptPayload{}, err
	}
	receipt.ResultJSON = string(encodedResult)
	stored, created, err := service.repository.SaveReceiptIdempotent(ctx, receipt)
	if err != nil {
		return CapabilityIntegrationTestReceiptPayload{}, err
	}
	storedResult, err := decodePersistedCapabilityIntegrationResult(stored.ResultJSON)
	if err != nil || !verifyCapabilityIntegrationReceipt(stored, storedResult, service.tokens) {
		return CapabilityIntegrationTestReceiptPayload{}, ErrCapabilityIntegrationReceiptUnsafe
	}
	if stored.RequestHash != requestHash {
		return CapabilityIntegrationTestReceiptPayload{}, ErrCapabilityIntegrationIdempotencyConflict
	}
	return service.projectTestReceipt(stored, !created)
}

func (service *CapabilityIntegrationService) Create(ctx context.Context, request CapabilityIntegrationMutationRequest) (CapabilityIntegrationMutationResult, error) {
	request.Intent = CapabilityIntegrationIntentCreate
	return service.mutate(ctx, request)
}

func (service *CapabilityIntegrationService) Update(ctx context.Context, request CapabilityIntegrationMutationRequest) (CapabilityIntegrationMutationResult, error) {
	request.Intent = CapabilityIntegrationIntentUpdate
	return service.mutate(ctx, request)
}

func (service *CapabilityIntegrationService) Rebind(ctx context.Context, request CapabilityIntegrationMutationRequest) (CapabilityIntegrationMutationResult, error) {
	request.Intent = CapabilityIntegrationIntentRebind
	return service.mutate(ctx, request)
}

func (service *CapabilityIntegrationService) Unbind(ctx context.Context, request CapabilityIntegrationMutationRequest) (CapabilityIntegrationMutationResult, error) {
	request.Intent = CapabilityIntegrationIntentUnbind
	return service.mutate(ctx, request)
}

func (service *CapabilityIntegrationService) mutate(ctx context.Context, request CapabilityIntegrationMutationRequest) (CapabilityIntegrationMutationResult, error) {
	if service == nil || service.repository == nil || service.security == nil || service.authorizer == nil || service.tokens == nil {
		return CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationDisabled
	}
	request.IntegrationKey = normalizeCapabilityIntegrationKey(request.IntegrationKey)
	request.ActorName = normalizeCapabilityIntegrationActorName(request.ActorName, request.ActorID)
	request.IdempotencyKey = strings.TrimSpace(request.IdempotencyKey)
	if request.ClusterID == 0 || request.ActorID == 0 || !capabilityIntegrationKeyPattern.MatchString(request.IntegrationKey) ||
		capability.ValidateIdempotencyKey(request.IdempotencyKey) != nil || !capabilityIntegrationMutationIntent(request.Intent) {
		return CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationInvalid
	}
	if err := validateCapabilityIntegrationHTTPPrecondition(request); err != nil {
		return CapabilityIntegrationMutationResult{}, err
	}
	if err := service.authorizeGate(ctx, request.ClusterID, request.IntegrationKey); err != nil {
		return CapabilityIntegrationMutationResult{}, err
	}
	security, err := service.resolveSecurity(ctx, request.ClusterID, request.ActorID)
	if err != nil {
		return CapabilityIntegrationMutationResult{}, err
	}

	configuration := canonicalCapabilityIntegrationConfiguration{}
	if request.Intent != CapabilityIntegrationIntentUnbind {
		if strings.TrimSpace(request.TestToken) == "" || strings.TrimSpace(request.RequestHash) == "" {
			return CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationTestRequired
		}
		if !capabilityIntegrationSHA256.MatchString(strings.TrimSpace(request.RequestHash)) {
			return CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationInvalid
		}
		configuration, err = canonicalizeCapabilityIntegrationConfiguration(ctx, request.IntegrationKey, request.Configuration, security, service.endpointPolicy)
		if err != nil {
			return CapabilityIntegrationMutationResult{}, err
		}
		driver, found := service.drivers.IntegrationDriver(request.IntegrationKey)
		if !found {
			return CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationDriverUnavailable
		}
		if err := driver.ValidateConfig(ctx, configuration.driverConfig); err != nil {
			return CapabilityIntegrationMutationResult{}, fmt.Errorf("%w: %v", ErrCapabilityIntegrationInvalid, err)
		}
	}
	action := capability.ActionIntegrationBind
	if request.Intent == CapabilityIntegrationIntentUnbind {
		action = capability.ActionIntegrationUnbind
	}
	if err := service.authorize(ctx, security, action, configuration); err != nil {
		return CapabilityIntegrationMutationResult{}, err
	}

	receiptUID := ""
	tokenExpired := false
	if request.Intent != CapabilityIntegrationIntentUnbind {
		receiptUID, tokenExpired, err = service.tokens.Verify(strings.TrimSpace(request.TestToken), request.ClusterID, request.ActorID, service.now())
		if err != nil {
			return CapabilityIntegrationMutationResult{}, err
		}
	}
	newBindingUID := ""
	if request.Intent == CapabilityIntegrationIntentCreate {
		newBindingUID, err = service.newUID()
		if err != nil {
			return CapabilityIntegrationMutationResult{}, err
		}
	}
	idempotencyDigest := sha256.Sum256([]byte(request.IdempotencyKey))
	mutationRequestHash := ""
	if request.Intent != CapabilityIntegrationIntentUnbind {
		mutationRequestHash, err = capability.RequestHash(struct {
			SchemaVersion      string                      `json:"schemaVersion"`
			ClusterID          string                      `json:"clusterId"`
			ActorID            string                      `json:"actorId"`
			IntegrationKey     string                      `json:"integrationKey"`
			Intent             CapabilityIntegrationIntent `json:"intent"`
			ReceiptRequestHash string                      `json:"receiptRequestHash"`
			Configuration      json.RawMessage             `json:"configuration"`
			SecretRefs         json.RawMessage             `json:"secretRefs"`
		}{
			SchemaVersion: capability.SchemaVersion, ClusterID: strconv.FormatUint(request.ClusterID, 10),
			ActorID: strconv.FormatUint(request.ActorID, 10), IntegrationKey: request.IntegrationKey,
			Intent: request.Intent, ReceiptRequestHash: strings.TrimSpace(request.RequestHash),
			Configuration: configuration.redactedJSON, SecretRefs: configuration.secretRefsJSON,
		})
	} else {
		mutationRequestHash, err = capability.RequestHash(struct {
			SchemaVersion  string                      `json:"schemaVersion"`
			ClusterID      string                      `json:"clusterId"`
			ActorID        string                      `json:"actorId"`
			IntegrationKey string                      `json:"integrationKey"`
			Intent         CapabilityIntegrationIntent `json:"intent"`
			IfMatch        string                      `json:"ifMatch"`
		}{
			SchemaVersion: capability.SchemaVersion, ClusterID: strconv.FormatUint(request.ClusterID, 10),
			ActorID: strconv.FormatUint(request.ActorID, 10), IntegrationKey: request.IntegrationKey,
			Intent: request.Intent, IfMatch: request.IfMatch,
		})
	}
	if err != nil {
		return CapabilityIntegrationMutationResult{}, err
	}
	command := capabilityIntegrationMutationCommand{
		ClusterID: request.ClusterID, ActorID: request.ActorID, ActorName: request.ActorName,
		IntegrationKey: request.IntegrationKey, Intent: request.Intent, ReceiptUID: receiptUID,
		TokenExpired: tokenExpired, ClientRequestHash: strings.TrimSpace(request.RequestHash),
		IdempotencyKeyHash: hex.EncodeToString(idempotencyDigest[:]), IfMatch: request.IfMatch,
		IfNoneMatch: request.IfNoneMatch, Configuration: configuration, Security: security,
		MutationRequestHash: mutationRequestHash,
		RequestID:           normalizeCapabilityIntegrationRequestID(request.RequestID, idempotencyDigest),
		TraceID:             normalizeCapabilityIntegrationTraceID(request.TraceID), Now: service.now().UTC().Truncate(time.Millisecond), NewBindingUID: newBindingUID,
	}
	return service.repository.ApplyMutation(ctx, command, service.tokens)
}

func (service *CapabilityIntegrationService) authorizeGate(ctx context.Context, clusterID uint64, integrationKey string) error {
	if service.gate == nil {
		return ErrCapabilityIntegrationDisabled
	}
	allowed, err := service.gate.AllowsIntegration(ctx, clusterID, integrationKey)
	if err != nil {
		return fmt.Errorf("evaluate integration kind allowlist: %w", err)
	}
	if !allowed {
		return ErrCapabilityIntegrationDisabled
	}
	return nil
}

func (service *CapabilityIntegrationService) resolveSecurity(ctx context.Context, clusterID, actorID uint64) (CapabilityIntegrationSecurityContext, error) {
	security, err := service.security.ResolveIntegrationSecurity(ctx, clusterID, actorID)
	if err != nil {
		return CapabilityIntegrationSecurityContext{}, err
	}
	if strings.TrimSpace(security.Actor.UID) == "" || strings.TrimSpace(security.Actor.TenantUID) == "" ||
		strings.TrimSpace(security.Executor.Ref) == "" || strings.TrimSpace(security.Executor.CredentialVersion) == "" ||
		strings.TrimSpace(security.ClusterUID) == "" {
		return CapabilityIntegrationSecurityContext{}, errors.New("integration security context is incomplete")
	}
	return security, nil
}

func (service *CapabilityIntegrationService) authorize(
	ctx context.Context,
	security CapabilityIntegrationSecurityContext,
	action capability.ActionName,
	configuration canonicalCapabilityIntegrationConfiguration,
) error {
	accesses := make([]capability.KubernetesAccess, 0, 2)
	for _, ref := range []*capability.CanonicalSecretRef{configuration.authSecretRef, configuration.caSecretRef} {
		if ref == nil || ref.Provider != capability.SecretProviderKubernetes {
			continue
		}
		accesses = append(accesses, capability.KubernetesAccess{Group: "", Resource: "secrets", Verb: "get", Namespace: ref.Namespace, Name: ref.Name})
	}
	return service.authorizer.Authorize(ctx, security.Actor, security.Executor, action,
		capability.AuthorizationScope{ClusterUID: security.ClusterUID}, accesses)
}

func (service *CapabilityIntegrationService) integrationTestBase(
	ctx context.Context,
	clusterID uint64,
	integrationKey string,
	intent CapabilityIntegrationIntent,
) (CapabilityIntegrationTestBase, error) {
	binding, err := service.repository.GetBinding(ctx, clusterID, integrationKey)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if intent == CapabilityIntegrationIntentCreate {
			return CapabilityIntegrationTestBase{}, nil
		}
		return CapabilityIntegrationTestBase{}, ErrCapabilityIntegrationETagMismatch
	}
	if err != nil {
		return CapabilityIntegrationTestBase{}, err
	}
	switch intent {
	case CapabilityIntegrationIntentCreate:
		return CapabilityIntegrationTestBase{}, ErrCapabilityIntegrationResourceExists
	case CapabilityIntegrationIntentUpdate:
		if !strings.EqualFold(binding.BindingStatus, "Bound") {
			return CapabilityIntegrationTestBase{}, ErrCapabilityIntegrationNotBound
		}
	case CapabilityIntegrationIntentRebind:
		if !strings.EqualFold(binding.BindingStatus, "Unbound") {
			return CapabilityIntegrationTestBase{}, ErrCapabilityIntegrationAlreadyBound
		}
	}
	etag := capability.ETag(binding.UID, binding.Generation, binding.UpdatedAt)
	uid := binding.UID
	return CapabilityIntegrationTestBase{BindingID: &uid, Generation: binding.Generation, ETag: &etag}, nil
}

func (service *CapabilityIntegrationService) projectTestReceipt(receipt model.IntegrationTestReceipt, replayed bool) (CapabilityIntegrationTestReceiptPayload, error) {
	token, err := service.tokens.Mint(receipt.UID, receipt.ClusterID, receipt.OperatorID, receipt.ExpiresAt)
	if err != nil {
		return CapabilityIntegrationTestReceiptPayload{}, err
	}
	return CapabilityIntegrationTestReceiptPayload{
		SchemaVersion: capability.SchemaVersion, TestToken: token, RequestHash: receipt.RequestHash,
		Intent:    CapabilityIntegrationIntent(receipt.Intent),
		Base:      CapabilityIntegrationTestBase{BindingID: cloneCapabilityIntegrationString(receipt.BaseBindingUID), Generation: receipt.BaseGeneration, ETag: cloneCapabilityIntegrationString(receipt.BaseETag)},
		ExpiresAt: capability.RFC3339(receipt.ExpiresAt), Replayed: replayed,
	}, nil
}

func normalizeCapabilityIntegrationKey(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func capabilityIntegrationTestIntent(intent CapabilityIntegrationIntent) bool {
	return intent == CapabilityIntegrationIntentCreate || intent == CapabilityIntegrationIntentUpdate || intent == CapabilityIntegrationIntentRebind
}

func capabilityIntegrationMutationIntent(intent CapabilityIntegrationIntent) bool {
	return capabilityIntegrationTestIntent(intent) || intent == CapabilityIntegrationIntentUnbind
}

func normalizeCapabilityIntegrationActorName(value string, actorID uint64) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return strconv.FormatUint(actorID, 10)
	}
	runes := []rune(value)
	if len(runes) > 160 {
		return string(runes[:160])
	}
	return value
}

func normalizeCapabilityIntegrationRequestID(value string, digest [sha256.Size]byte) string {
	value = strings.TrimSpace(value)
	if capabilityIntegrationSafeRequestID.MatchString(value) {
		return value
	}
	return "integration-" + hex.EncodeToString(digest[:12])
}

func normalizeCapabilityIntegrationTraceID(value *string) *string {
	if value == nil {
		return nil
	}
	normalized := strings.TrimSpace(*value)
	if !capabilityIntegrationSafeRequestID.MatchString(normalized) {
		return nil
	}
	return &normalized
}

func validateCapabilityIntegrationHTTPPrecondition(request CapabilityIntegrationMutationRequest) error {
	switch request.Intent {
	case CapabilityIntegrationIntentCreate:
		if !request.IfNoneMatch {
			return ErrCapabilityIntegrationETagRequired
		}
		if request.IfMatch != "" {
			return ErrCapabilityIntegrationInvalidETag
		}
	case CapabilityIntegrationIntentUpdate, CapabilityIntegrationIntentRebind, CapabilityIntegrationIntentUnbind:
		if strings.TrimSpace(request.IfMatch) == "" {
			return ErrCapabilityIntegrationETagRequired
		}
		if _, err := capability.QuoteETag(request.IfMatch); err != nil {
			return ErrCapabilityIntegrationInvalidETag
		}
		if request.IfNoneMatch {
			return ErrCapabilityIntegrationInvalidETag
		}
	default:
		return ErrCapabilityIntegrationInvalid
	}
	return nil
}

type canonicalCapabilityIntegrationConfiguration struct {
	endpointURL    string
	authSecretRef  *capability.CanonicalSecretRef
	caSecretRef    *capability.CanonicalSecretRef
	tlsJSON        json.RawMessage
	configJSON     json.RawMessage
	redactedJSON   json.RawMessage
	secretRefsJSON json.RawMessage
	driverConfig   CapabilityIntegrationDriverConfig
}

type capabilityIntegrationStoredSecretRefs struct {
	Auth *string `json:"auth,omitempty"`
	CA   *string `json:"ca,omitempty"`
}

func canonicalizeCapabilityIntegrationConfiguration(
	ctx context.Context,
	integrationKey string,
	input CapabilityIntegrationConfiguration,
	security CapabilityIntegrationSecurityContext,
	policy lifecycle.IntegrationEndpointPolicy,
) (canonicalCapabilityIntegrationConfiguration, error) {
	endpoint := strings.TrimSpace(input.EndpointURL)
	if endpoint == "" || len(endpoint) > 1000 {
		return canonicalCapabilityIntegrationConfiguration{}, ErrCapabilityIntegrationInvalid
	}
	validated, err := lifecycle.ValidateIntegrationEndpoint(ctx, endpoint, policy)
	if err != nil || validated.URL == nil || validated.URL.RawQuery != "" {
		return canonicalCapabilityIntegrationConfiguration{}, fmt.Errorf("%w: unsafe integration endpoint", ErrCapabilityIntegrationInvalid)
	}
	validated.URL.Fragment = ""
	validated.URL.User = nil
	endpoint = validated.URL.String()
	if strings.Contains(endpoint, "@") || len(endpoint) > 1000 {
		return canonicalCapabilityIntegrationConfiguration{}, ErrCapabilityIntegrationInvalid
	}

	configJSON, configValue, err := decodeStrictCapabilityIntegrationJSONObject(input.Config)
	if err != nil {
		return canonicalCapabilityIntegrationConfiguration{}, ErrCapabilityIntegrationInvalid
	}
	if capabilityIntegrationContainsSecretInput(configValue) {
		return canonicalCapabilityIntegrationConfiguration{}, ErrCapabilityIntegrationInlineSecret
	}

	mode := strings.ToLower(strings.TrimSpace(input.TLS.Mode))
	switch mode {
	case "", "system", "systemca":
		mode = "SystemCA"
	case "custom-ca", "customca":
		mode = "CustomCA"
	default:
		return canonicalCapabilityIntegrationConfiguration{}, ErrCapabilityIntegrationInvalid
	}
	serverName := ""
	if input.TLS.ServerName != nil {
		serverName = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(*input.TLS.ServerName), "."))
		if serverName != "" && (!capabilityIntegrationServerName.MatchString(serverName) || strings.Contains(serverName, "..")) {
			return canonicalCapabilityIntegrationConfiguration{}, ErrCapabilityIntegrationInvalid
		}
	}
	scope := capability.SecretScope{TenantUID: security.Actor.TenantUID, ClusterUID: security.ClusterUID}
	authRef, authRaw, err := parseCapabilityIntegrationSecretRef(input.AuthSecretRef, scope)
	if err != nil {
		return canonicalCapabilityIntegrationConfiguration{}, err
	}
	caRef, caRaw, err := parseCapabilityIntegrationSecretRef(input.TLS.CASecretRef, scope)
	if err != nil {
		return canonicalCapabilityIntegrationConfiguration{}, err
	}
	if mode == "CustomCA" && caRef == nil {
		return canonicalCapabilityIntegrationConfiguration{}, ErrCapabilityIntegrationInvalid
	}
	if mode == "SystemCA" && caRef != nil {
		return canonicalCapabilityIntegrationConfiguration{}, ErrCapabilityIntegrationInvalid
	}
	if authRef != nil && authRef.Provider == capability.SecretProviderKubernetes {
		scope.Namespace = authRef.Namespace
		if err := authRef.ValidateScope(scope); err != nil {
			return canonicalCapabilityIntegrationConfiguration{}, ErrCapabilityIntegrationInvalid
		}
	}
	if caRef != nil && caRef.Provider == capability.SecretProviderKubernetes {
		scope.Namespace = caRef.Namespace
		if err := caRef.ValidateScope(scope); err != nil {
			return canonicalCapabilityIntegrationConfiguration{}, ErrCapabilityIntegrationInvalid
		}
	}

	tlsPersistence := map[string]any{"mode": mode, "customCAConfigured": caRef != nil}
	if serverName != "" {
		tlsPersistence["serverName"] = serverName
	}
	if caRaw != nil {
		tlsPersistence["caSecretRef"] = *caRaw
	}
	tlsJSON, err := json.Marshal(tlsPersistence)
	if err != nil {
		return canonicalCapabilityIntegrationConfiguration{}, err
	}
	redacted := map[string]any{
		"endpointUrl": endpoint,
		"auth":        map[string]any{"configured": authRef != nil},
		"tls":         map[string]any{"mode": mode, "serverName": optionalCapabilityIntegrationStringValue(serverName), "customCAConfigured": caRef != nil},
		"config":      configValue,
	}
	redactedJSON, err := json.Marshal(redacted)
	if err != nil {
		return canonicalCapabilityIntegrationConfiguration{}, err
	}
	secretRefsJSON, err := json.Marshal(capabilityIntegrationStoredSecretRefs{Auth: authRaw, CA: caRaw})
	if err != nil || len(secretRefsJSON) > 512 {
		return canonicalCapabilityIntegrationConfiguration{}, ErrCapabilityIntegrationInvalid
	}
	return canonicalCapabilityIntegrationConfiguration{
		endpointURL: endpoint, authSecretRef: authRef, caSecretRef: caRef,
		tlsJSON: tlsJSON, configJSON: configJSON, redactedJSON: redactedJSON, secretRefsJSON: secretRefsJSON,
		driverConfig: CapabilityIntegrationDriverConfig{
			IntegrationKey: integrationKey, EndpointURL: endpoint, TLSMode: mode, ServerName: serverName,
			NonSensitiveConfig: append(json.RawMessage(nil), configJSON...), AuthSecretRef: authRef, CASecretRef: caRef,
		},
	}, nil
}

func parseCapabilityIntegrationSecretRef(raw *string, scope capability.SecretScope) (*capability.CanonicalSecretRef, *string, error) {
	if raw == nil {
		return nil, nil, nil
	}
	value := strings.TrimSpace(*raw)
	if value == "" || value != *raw {
		return nil, nil, ErrCapabilityIntegrationInvalid
	}
	ref, err := capability.ParseSecretRef(value)
	if err != nil || ref.String() != value {
		return nil, nil, ErrCapabilityIntegrationInvalid
	}
	validationScope := scope
	if ref.Provider == capability.SecretProviderKubernetes {
		validationScope.Namespace = ref.Namespace
	}
	if err := ref.ValidateScope(validationScope); err != nil {
		return nil, nil, ErrCapabilityIntegrationInvalid
	}
	canonical := ref.String()
	return &ref, &canonical, nil
}

func decodeStrictCapabilityIntegrationJSONObject(raw json.RawMessage) (json.RawMessage, map[string]any, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		raw = json.RawMessage(`{}`)
	}
	if len(raw) > maximumCapabilityIntegrationConfigSize {
		return nil, nil, ErrCapabilityIntegrationInvalid
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	value, err := decodeCapabilityIntegrationJSONValue(decoder, 0)
	if err != nil {
		return nil, nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, nil, ErrCapabilityIntegrationInvalid
	}
	object, ok := value.(map[string]any)
	if !ok || object == nil {
		return nil, nil, ErrCapabilityIntegrationInvalid
	}
	canonical, err := json.Marshal(object)
	if err != nil {
		return nil, nil, err
	}
	return canonical, object, nil
}

func decodeCapabilityIntegrationJSONValue(decoder *json.Decoder, depth int) (any, error) {
	if depth > 32 {
		return nil, ErrCapabilityIntegrationInvalid
	}
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	delimiter, isDelimiter := token.(json.Delim)
	if !isDelimiter {
		return token, nil
	}
	switch delimiter {
	case '{':
		result := map[string]any{}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			key, ok := keyToken.(string)
			if !ok || key == "" || len(key) > 256 {
				return nil, ErrCapabilityIntegrationInvalid
			}
			if _, duplicate := result[key]; duplicate {
				return nil, ErrCapabilityIntegrationInvalid
			}
			child, err := decodeCapabilityIntegrationJSONValue(decoder, depth+1)
			if err != nil {
				return nil, err
			}
			result[key] = child
		}
		if end, err := decoder.Token(); err != nil || end != json.Delim('}') {
			return nil, ErrCapabilityIntegrationInvalid
		}
		return result, nil
	case '[':
		result := []any{}
		for decoder.More() {
			child, err := decodeCapabilityIntegrationJSONValue(decoder, depth+1)
			if err != nil {
				return nil, err
			}
			result = append(result, child)
			if len(result) > 4096 {
				return nil, ErrCapabilityIntegrationInvalid
			}
		}
		if end, err := decoder.Token(); err != nil || end != json.Delim(']') {
			return nil, ErrCapabilityIntegrationInvalid
		}
		return result, nil
	default:
		return nil, ErrCapabilityIntegrationInvalid
	}
}

func capabilityIntegrationContainsSecretInput(value any) bool {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			normalized := strings.ToLower(strings.NewReplacer("-", "", "_", "", ".", "").Replace(key))
			if (capabilityIntegrationSensitiveToken.MatchString(normalized) || strings.Contains(normalized, "secretref") || normalized == "secret" || normalized == "data") && !emptyCapabilityPreflightValue(child) {
				return true
			}
			if capabilityIntegrationContainsSecretInput(child) {
				return true
			}
		}
	case []any:
		for _, child := range typed {
			if capabilityIntegrationContainsSecretInput(child) {
				return true
			}
		}
	}
	return false
}

func normalizeCapabilityIntegrationProbe(probe CapabilityIntegrationProbeResult) (CapabilityIntegrationProbeResult, error) {
	switch probe.Health {
	case capability.HealthHealthy, capability.HealthDegraded:
	default:
		return CapabilityIntegrationProbeResult{}, ErrCapabilityIntegrationTestFailed
	}
	if probe.Capabilities == nil {
		probe.Capabilities = map[string]bool{}
	}
	canonical := make(map[string]bool, len(probe.Capabilities))
	keys := make([]string, 0, len(probe.Capabilities))
	for originalKey := range probe.Capabilities {
		key := normalizeCapabilityIntegrationKey(originalKey)
		if key != originalKey || !capabilityIntegrationKeyPattern.MatchString(key) {
			return CapabilityIntegrationProbeResult{}, ErrCapabilityIntegrationTestFailed
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		canonical[key] = probe.Capabilities[key]
	}
	probe.Capabilities = canonical
	return probe, nil
}

func capabilityIntegrationRequestHash(
	clusterID, actorID uint64,
	integrationKey string,
	intent CapabilityIntegrationIntent,
	base CapabilityIntegrationTestBase,
	configuration canonicalCapabilityIntegrationConfiguration,
) (string, error) {
	return capability.RequestHash(struct {
		SchemaVersion  string                        `json:"schemaVersion"`
		ClusterID      string                        `json:"clusterId"`
		ActorID        string                        `json:"actorId"`
		IntegrationKey string                        `json:"integrationKey"`
		Intent         CapabilityIntegrationIntent   `json:"intent"`
		Base           CapabilityIntegrationTestBase `json:"base"`
		Configuration  json.RawMessage               `json:"configuration"`
		SecretRefs     json.RawMessage               `json:"secretRefs"`
	}{
		SchemaVersion: capability.SchemaVersion, ClusterID: strconv.FormatUint(clusterID, 10), ActorID: strconv.FormatUint(actorID, 10),
		IntegrationKey: integrationKey, Intent: intent, Base: base,
		Configuration: configuration.redactedJSON, SecretRefs: configuration.secretRefsJSON,
	})
}

type persistedCapabilityIntegrationReceiptResult struct {
	Probe                     CapabilityIntegrationProbeResult  `json:"probe"`
	ExecutorRef               string                            `json:"executorRef"`
	ExecutorCredentialVersion string                            `json:"executorCredentialVersion"`
	ReceiptBindingMAC         string                            `json:"receiptBindingMac"`
	ReceiptBindingKeyVersion  string                            `json:"receiptBindingKeyVersion"`
	Consumption               *capabilityIntegrationConsumption `json:"consumption,omitempty"`
}

type capabilityIntegrationConsumption struct {
	Intent             CapabilityIntegrationIntent         `json:"intent"`
	IdempotencyKeyHash string                              `json:"idempotencyKeyHash"`
	RequestHash        string                              `json:"requestHash"`
	Result             capability.IntegrationDetailPayload `json:"result"`
}

func decodePersistedCapabilityIntegrationResult(raw string) (persistedCapabilityIntegrationReceiptResult, error) {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	var result persistedCapabilityIntegrationReceiptResult
	if err := decoder.Decode(&result); err != nil {
		return persistedCapabilityIntegrationReceiptResult{}, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return persistedCapabilityIntegrationReceiptResult{}, ErrCapabilityIntegrationReceiptUnsafe
	}
	return result, nil
}

func capabilityIntegrationReceiptBindingPayload(receipt model.IntegrationTestReceipt, result persistedCapabilityIntegrationReceiptResult) ([]byte, error) {
	canonicalConfig, err := capability.CanonicalizeStoredJSON(receipt.CanonicalConfigRedacted, 2<<20)
	if err != nil {
		return nil, ErrCapabilityIntegrationReceiptUnsafe
	}
	return json.Marshal(struct {
		UID                     string                           `json:"uid"`
		ClusterID               string                           `json:"clusterId"`
		IntegrationKey          string                           `json:"integrationKey"`
		OperatorID              string                           `json:"operatorId"`
		Intent                  string                           `json:"intent"`
		BaseBindingUID          *string                          `json:"baseBindingUid"`
		BaseGeneration          uint64                           `json:"baseGeneration"`
		BaseETag                *string                          `json:"baseEtag"`
		CanonicalConfigRedacted json.RawMessage                  `json:"canonicalConfigRedacted"`
		RequestHash             string                           `json:"requestHash"`
		IdempotencyKeyHash      string                           `json:"idempotencyKeyHash"`
		SecretRefVersion        *string                          `json:"secretRefVersion"`
		CreatedAt               string                           `json:"createdAt"`
		ExpiresAt               string                           `json:"expiresAt"`
		Probe                   CapabilityIntegrationProbeResult `json:"probe"`
		ExecutorRef             string                           `json:"executorRef"`
		ExecutorVersion         string                           `json:"executorCredentialVersion"`
	}{
		UID: receipt.UID, ClusterID: strconv.FormatUint(receipt.ClusterID, 10), IntegrationKey: receipt.IntegrationKey,
		OperatorID: strconv.FormatUint(receipt.OperatorID, 10), Intent: receipt.Intent,
		BaseBindingUID: receipt.BaseBindingUID, BaseGeneration: receipt.BaseGeneration, BaseETag: receipt.BaseETag,
		CanonicalConfigRedacted: json.RawMessage(canonicalConfig), RequestHash: receipt.RequestHash,
		IdempotencyKeyHash: capabilityIntegrationStringSHA256(receipt.IdempotencyKey), SecretRefVersion: receipt.SecretRefVersion,
		CreatedAt: receipt.CreatedAt.UTC().Format(time.RFC3339Nano), ExpiresAt: receipt.ExpiresAt.UTC().Format(time.RFC3339Nano),
		Probe: result.Probe, ExecutorRef: result.ExecutorRef, ExecutorVersion: result.ExecutorCredentialVersion,
	})
}

func verifyCapabilityIntegrationReceipt(receipt model.IntegrationTestReceipt, result persistedCapabilityIntegrationReceiptResult, codec capabilityIntegrationReceiptCodec) bool {
	payload, err := capabilityIntegrationReceiptBindingPayload(receipt, result)
	return err == nil && codec != nil && codec.VerifyBinding(payload, result.ReceiptBindingMAC, result.ReceiptBindingKeyVersion)
}

type capabilityIntegrationMutationCommand struct {
	ClusterID           uint64
	ActorID             uint64
	ActorName           string
	IntegrationKey      string
	Intent              CapabilityIntegrationIntent
	ReceiptUID          string
	TokenExpired        bool
	ClientRequestHash   string
	IdempotencyKeyHash  string
	MutationRequestHash string
	IfMatch             string
	IfNoneMatch         bool
	Configuration       canonicalCapabilityIntegrationConfiguration
	Security            CapabilityIntegrationSecurityContext
	RequestID           string
	TraceID             *string
	Now                 time.Time
	NewBindingUID       string
}

func applyCapabilityIntegrationReceiptMutation(
	current *model.IntegrationBinding,
	receipt model.IntegrationTestReceipt,
	command capabilityIntegrationMutationCommand,
	codec capabilityIntegrationReceiptCodec,
) (model.IntegrationBinding, string, CapabilityIntegrationMutationResult, error) {
	result, err := decodePersistedCapabilityIntegrationResult(receipt.ResultJSON)
	if err != nil || !verifyCapabilityIntegrationReceipt(receipt, result, codec) {
		return model.IntegrationBinding{}, "", CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationReceiptUnsafe
	}
	if receipt.ClusterID != command.ClusterID || receipt.OperatorID != command.ActorID || receipt.IntegrationKey != command.IntegrationKey {
		return model.IntegrationBinding{}, "", CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationTestNotFound
	}
	if receipt.ConsumedAt != nil || receipt.ConsumedBindingID != nil || result.Consumption != nil {
		if result.Consumption != nil && result.Consumption.Intent == command.Intent &&
			result.Consumption.IdempotencyKeyHash == command.IdempotencyKeyHash && result.Consumption.RequestHash == command.ClientRequestHash {
			return model.IntegrationBinding{}, receipt.ResultJSON, CapabilityIntegrationMutationResult{Payload: result.Consumption.Result, Replayed: true, Created: command.Intent == CapabilityIntegrationIntentCreate}, nil
		}
		return model.IntegrationBinding{}, "", CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationTestAlreadyConsumed
	}
	if command.TokenExpired || !command.Now.Before(receipt.ExpiresAt.UTC()) {
		return model.IntegrationBinding{}, "", CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationTestExpired
	}
	if CapabilityIntegrationIntent(receipt.Intent) != command.Intent || command.ClientRequestHash == "" || command.ClientRequestHash != receipt.RequestHash {
		return model.IntegrationBinding{}, "", CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationTestRequestChanged
	}
	if result.ExecutorRef != command.Security.Executor.Ref || result.ExecutorCredentialVersion != command.Security.Executor.CredentialVersion {
		return model.IntegrationBinding{}, "", CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationTestBaseChanged
	}
	base := CapabilityIntegrationTestBase{BindingID: cloneCapabilityIntegrationString(receipt.BaseBindingUID), Generation: receipt.BaseGeneration, ETag: cloneCapabilityIntegrationString(receipt.BaseETag)}
	expectedRequestHash, err := capabilityIntegrationRequestHash(command.ClusterID, command.ActorID, command.IntegrationKey, command.Intent, base, command.Configuration)
	if err != nil || expectedRequestHash != receipt.RequestHash {
		return model.IntegrationBinding{}, "", CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationTestRequestChanged
	}

	created := false
	var binding model.IntegrationBinding
	switch command.Intent {
	case CapabilityIntegrationIntentCreate:
		if !command.IfNoneMatch {
			return model.IntegrationBinding{}, "", CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationETagRequired
		}
		if current != nil {
			return model.IntegrationBinding{}, "", CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationResourceExists
		}
		if receipt.BaseBindingUID != nil || receipt.BaseGeneration != 0 || receipt.BaseETag != nil {
			return model.IntegrationBinding{}, "", CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationTestBaseChanged
		}
		binding = model.IntegrationBinding{
			CapabilityV2Identity: model.CapabilityV2Identity{UID: command.NewBindingUID},
			ClusterID:            command.ClusterID, IntegrationKey: command.IntegrationKey,
			CreatedBy: command.ActorID,
			CapabilityV2Timestamps: model.CapabilityV2Timestamps{
				CreatedAt: command.Now,
			},
		}
		created = true
	case CapabilityIntegrationIntentUpdate, CapabilityIntegrationIntentRebind:
		if current == nil {
			return model.IntegrationBinding{}, "", CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationETagMismatch
		}
		binding = cloneCapabilityIntegrationBinding(*current)
		currentETag := capability.ETag(binding.UID, binding.Generation, binding.UpdatedAt)
		if command.IfMatch != currentETag {
			return model.IntegrationBinding{}, "", CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationETagMismatch
		}
		if receipt.BaseBindingUID == nil || *receipt.BaseBindingUID != binding.UID || receipt.BaseGeneration != binding.Generation ||
			receipt.BaseETag == nil || *receipt.BaseETag != currentETag {
			return model.IntegrationBinding{}, "", CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationTestBaseChanged
		}
		if command.Intent == CapabilityIntegrationIntentUpdate && !strings.EqualFold(binding.BindingStatus, "Bound") {
			return model.IntegrationBinding{}, "", CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationNotBound
		}
		if command.Intent == CapabilityIntegrationIntentRebind && !strings.EqualFold(binding.BindingStatus, "Unbound") {
			return model.IntegrationBinding{}, "", CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationAlreadyBound
		}
	default:
		return model.IntegrationBinding{}, "", CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationInvalid
	}

	capabilitiesJSON, err := json.Marshal(result.Probe.Capabilities)
	if err != nil {
		return model.IntegrationBinding{}, "", CapabilityIntegrationMutationResult{}, err
	}
	var authRef *string
	if command.Configuration.authSecretRef != nil {
		authRef = optionalCapabilityIntegrationString(command.Configuration.authSecretRef.String())
	}
	binding.EndpointURL = optionalCapabilityIntegrationString(command.Configuration.endpointURL)
	binding.AuthSecretRef = authRef
	binding.TLSConfigJSON = string(command.Configuration.tlsJSON)
	binding.ConfigJSON = string(command.Configuration.configJSON)
	binding.BindingStatus = "Bound"
	binding.Generation++
	binding.ObservedGeneration = binding.Generation
	binding.HealthStatus = string(result.Probe.Health)
	binding.CapabilitiesJSON = string(capabilitiesJSON)
	testedAt := receipt.CreatedAt.UTC()
	binding.LastTestedAt = &testedAt
	binding.UpdatedBy = command.ActorID
	binding.UpdatedAt = command.Now

	payload, err := projectCapabilityIntegrationMutation(binding, command.Now)
	if err != nil {
		return model.IntegrationBinding{}, "", CapabilityIntegrationMutationResult{}, err
	}
	result.Consumption = &capabilityIntegrationConsumption{
		Intent: command.Intent, IdempotencyKeyHash: command.IdempotencyKeyHash,
		RequestHash: command.ClientRequestHash, Result: payload,
	}
	resultJSON, err := json.Marshal(result)
	if err != nil {
		return model.IntegrationBinding{}, "", CapabilityIntegrationMutationResult{}, err
	}
	return binding, string(resultJSON), CapabilityIntegrationMutationResult{Payload: payload, Created: created}, nil
}

func applyCapabilityIntegrationUnbind(current *model.IntegrationBinding, command capabilityIntegrationMutationCommand) (model.IntegrationBinding, CapabilityIntegrationMutationResult, error) {
	if current == nil {
		return model.IntegrationBinding{}, CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationETagMismatch
	}
	binding := cloneCapabilityIntegrationBinding(*current)
	if command.IfMatch != capability.ETag(binding.UID, binding.Generation, binding.UpdatedAt) {
		return model.IntegrationBinding{}, CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationETagMismatch
	}
	if !strings.EqualFold(binding.BindingStatus, "Bound") {
		return model.IntegrationBinding{}, CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationNotBound
	}
	binding.EndpointURL = nil
	binding.AuthSecretRef = nil
	binding.TLSConfigJSON = `{}`
	binding.ConfigJSON = `{}`
	binding.BindingStatus = "Unbound"
	binding.Generation++
	binding.ObservedGeneration = 0
	binding.HealthStatus = string(capability.HealthUnknown)
	binding.CapabilitiesJSON = `{}`
	binding.LastTestedAt = nil
	binding.UpdatedBy = command.ActorID
	binding.UpdatedAt = command.Now
	payload, err := projectCapabilityIntegrationMutation(binding, command.Now)
	if err != nil {
		return model.IntegrationBinding{}, CapabilityIntegrationMutationResult{}, err
	}
	return binding, CapabilityIntegrationMutationResult{Payload: payload}, nil
}

func projectCapabilityIntegrationMutation(binding model.IntegrationBinding, now time.Time) (capability.IntegrationDetailPayload, error) {
	projected, err := projectIntegration(binding, nil, now)
	if err != nil {
		return capability.IntegrationDetailPayload{}, err
	}
	return capability.IntegrationDetailPayload{SchemaVersion: capability.SchemaVersion, Binding: projected}, nil
}

type capabilityIntegrationAuditPayload struct {
	Action         string                               `json:"action"`
	BindingUID     string                               `json:"bindingUid"`
	ClusterID      string                               `json:"clusterId"`
	IntegrationKey string                               `json:"integrationKey"`
	Generation     uint64                               `json:"generation"`
	BindingStatus  string                               `json:"bindingStatus"`
	RequestHash    string                               `json:"requestHash"`
	ReplayResult   *capability.IntegrationDetailPayload `json:"replayResult"`
}

func newCapabilityIntegrationOutbox(binding model.IntegrationBinding, command capabilityIntegrationMutationCommand) (model.AuditOutbox, error) {
	uid, err := capability.NewUID()
	if err != nil {
		return model.AuditOutbox{}, err
	}
	payload := capabilityIntegrationAuditPayload{
		Action: string(command.Intent), BindingUID: binding.UID, ClusterID: strconv.FormatUint(binding.ClusterID, 10),
		IntegrationKey: binding.IntegrationKey, Generation: binding.Generation, BindingStatus: binding.BindingStatus,
		RequestHash: command.MutationRequestHash,
	}
	projected, err := projectCapabilityIntegrationMutation(binding, command.Now)
	if err != nil {
		return model.AuditOutbox{}, err
	}
	payload.ReplayResult = &projected
	encoded, err := json.Marshal(payload)
	if err != nil {
		return model.AuditOutbox{}, err
	}
	eventType := map[CapabilityIntegrationIntent]string{
		CapabilityIntegrationIntentCreate: "IntegrationBound",
		CapabilityIntegrationIntentUpdate: "IntegrationUpdated",
		CapabilityIntegrationIntentRebind: "IntegrationRebound",
		CapabilityIntegrationIntentUnbind: "IntegrationUnbound",
	}[command.Intent]
	dedupeKey := capabilityIntegrationAuditDedupeKey(command)
	return model.AuditOutbox{
		CapabilityV2Identity: model.CapabilityV2Identity{UID: uid}, AggregateType: "integration", AggregateUID: binding.UID,
		EventType: eventType, PayloadRedactedJSON: string(encoded), RequestID: command.RequestID, TraceID: command.TraceID,
		ActorID: command.ActorID, ActorName: command.ActorName, DedupeKey: dedupeKey,
		DeliveryStatus: "Pending", AvailableAt: command.Now,
		CapabilityV2Timestamps: model.CapabilityV2Timestamps{CreatedAt: command.Now, UpdatedAt: command.Now},
	}, nil
}

func capabilityIntegrationAuditDedupeKey(command capabilityIntegrationMutationCommand) string {
	scope := sha256.Sum256([]byte(strings.Join([]string{
		strconv.FormatUint(command.ActorID, 10), strconv.FormatUint(command.ClusterID, 10), command.IntegrationKey,
	}, "\x00")))
	return "integration-mutation:" + hex.EncodeToString(scope[:12]) + ":" + command.IdempotencyKeyHash
}

func capabilityIntegrationStringSHA256(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

type gormCapabilityIntegrationRepository struct {
	db *gorm.DB
}

func (repository *gormCapabilityIntegrationRepository) GetBinding(ctx context.Context, clusterID uint64, integrationKey string) (model.IntegrationBinding, error) {
	if repository == nil || repository.db == nil {
		return model.IntegrationBinding{}, errors.New("integration database is not configured")
	}
	var binding model.IntegrationBinding
	err := repository.db.WithContext(ctx).Where("cluster_id = ? AND integration_key = ?", clusterID, integrationKey).Take(&binding).Error
	return binding, err
}

func (repository *gormCapabilityIntegrationRepository) FindReceiptByIdempotency(
	ctx context.Context,
	clusterID, actorID uint64,
	integrationKey, idempotencyKey string,
) (model.IntegrationTestReceipt, error) {
	if repository == nil || repository.db == nil {
		return model.IntegrationTestReceipt{}, errors.New("integration database is not configured")
	}
	var receipt model.IntegrationTestReceipt
	err := repository.db.WithContext(ctx).Where(
		"operator_id = ? AND cluster_id = ? AND integration_key = ? AND idempotency_key = ?",
		actorID, clusterID, integrationKey, idempotencyKey,
	).Take(&receipt).Error
	return receipt, err
}

func (repository *gormCapabilityIntegrationRepository) SaveReceiptIdempotent(
	ctx context.Context,
	receipt model.IntegrationTestReceipt,
) (stored model.IntegrationTestReceipt, created bool, err error) {
	if repository == nil || repository.db == nil {
		return model.IntegrationTestReceipt{}, false, errors.New("integration database is not configured")
	}
	if repository.db.Dialector.Name() != "mysql" {
		return model.IntegrationTestReceipt{}, false, errors.New("integration receipt persistence requires MySQL advisory locking")
	}
	lockDigest := sha256.Sum256([]byte(strings.Join([]string{
		strconv.FormatUint(receipt.OperatorID, 10), strconv.FormatUint(receipt.ClusterID, 10), receipt.IntegrationKey, receipt.IdempotencyKey,
	}, "\x00")))
	lockName := "opshub:integration-test:" + hex.EncodeToString(lockDigest[:16])
	err = repository.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var acquired int
		if rawErr := tx.Raw("SELECT GET_LOCK(?, ?)", lockName, 5).Scan(&acquired).Error; rawErr != nil {
			return rawErr
		}
		if acquired != 1 {
			return errors.New("timed out acquiring integration receipt idempotency lock")
		}
		defer func() { _ = tx.Exec("SELECT RELEASE_LOCK(?)", lockName).Error }()

		var existing model.IntegrationTestReceipt
		findErr := tx.Where("operator_id = ? AND cluster_id = ? AND integration_key = ? AND idempotency_key = ?",
			receipt.OperatorID, receipt.ClusterID, receipt.IntegrationKey, receipt.IdempotencyKey).Take(&existing).Error
		switch {
		case findErr == nil:
			if existing.RequestHash != receipt.RequestHash {
				return ErrCapabilityIntegrationIdempotencyConflict
			}
			stored, created = existing, false
			return nil
		case !errors.Is(findErr, gorm.ErrRecordNotFound):
			return findErr
		}
		if err := tx.Create(&receipt).Error; err != nil {
			return err
		}
		stored, created = receipt, true
		return nil
	})
	return stored, created, err
}

func (repository *gormCapabilityIntegrationRepository) ApplyMutation(
	ctx context.Context,
	command capabilityIntegrationMutationCommand,
	codec capabilityIntegrationReceiptCodec,
) (mutation CapabilityIntegrationMutationResult, err error) {
	if repository == nil || repository.db == nil {
		return CapabilityIntegrationMutationResult{}, errors.New("integration database is not configured")
	}
	if repository.db.Dialector.Name() != "mysql" {
		return CapabilityIntegrationMutationResult{}, errors.New("integration mutation persistence requires MySQL locking")
	}
	scopeDigest := sha256.Sum256([]byte(capabilityIntegrationTargetKey(command.ClusterID, command.IntegrationKey)))
	lockName := "opshub:integration:" + hex.EncodeToString(scopeDigest[:16])
	err = repository.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var acquired int
		if rawErr := tx.Raw("SELECT GET_LOCK(?, ?)", lockName, 5).Scan(&acquired).Error; rawErr != nil {
			return rawErr
		}
		if acquired != 1 {
			return errors.New("timed out acquiring integration mutation lock")
		}
		defer func() { _ = tx.Exec("SELECT RELEASE_LOCK(?)", lockName).Error }()

		if replay, found, err := findCapabilityIntegrationMutationReplay(tx, command); err != nil {
			return err
		} else if found {
			mutation = replay
			return nil
		}

		var receipt model.IntegrationTestReceipt
		if command.Intent != CapabilityIntegrationIntentUnbind {
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where(
				"uid = ? AND cluster_id = ? AND operator_id = ?", command.ReceiptUID, command.ClusterID, command.ActorID,
			).Take(&receipt).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrCapabilityIntegrationTestNotFound
				}
				return err
			}
		}

		var binding model.IntegrationBinding
		bindingErr := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where(
			"cluster_id = ? AND integration_key = ?", command.ClusterID, command.IntegrationKey,
		).Take(&binding).Error
		var current *model.IntegrationBinding
		switch {
		case bindingErr == nil:
			current = &binding
		case errors.Is(bindingErr, gorm.ErrRecordNotFound):
			current = nil
		default:
			return bindingErr
		}
		// Recheck after row-lock acquisition. This closes the race where two
		// different receipts reuse one mutation Idempotency-Key concurrently.
		if replay, found, err := findCapabilityIntegrationMutationReplay(tx, command); err != nil {
			return err
		} else if found {
			mutation = replay
			return nil
		}

		if command.Intent == CapabilityIntegrationIntentUnbind {
			updated, result, err := applyCapabilityIntegrationUnbind(current, command)
			if err != nil {
				return err
			}
			if err := persistCapabilityIntegrationBindingUpdate(tx, updated); err != nil {
				return err
			}
			outbox, err := newCapabilityIntegrationOutbox(updated, command)
			if err != nil {
				return err
			}
			if err := tx.Create(&outbox).Error; err != nil {
				return err
			}
			mutation = result
			return nil
		}

		updated, receiptResultJSON, result, err := applyCapabilityIntegrationReceiptMutation(current, receipt, command, codec)
		if err != nil {
			return err
		}
		if result.Replayed {
			mutation = result
			return nil
		}
		if result.Created {
			if err := tx.Create(&updated).Error; err != nil {
				if capabilityIntegrationDuplicateError(err) {
					return ErrCapabilityIntegrationResourceExists
				}
				return err
			}
		} else if err := persistCapabilityIntegrationBindingUpdate(tx, updated); err != nil {
			return err
		}
		consumedAt := command.Now
		consume := tx.Model(&model.IntegrationTestReceipt{}).
			Where("id = ? AND consumed_at IS NULL AND consumed_binding_id IS NULL", receipt.ID).
			Updates(map[string]any{"consumed_binding_id": updated.ID, "consumed_at": consumedAt, "result_json": receiptResultJSON})
		if consume.Error != nil {
			return consume.Error
		}
		if consume.RowsAffected != 1 {
			return ErrCapabilityIntegrationTestAlreadyConsumed
		}
		outbox, err := newCapabilityIntegrationOutbox(updated, command)
		if err != nil {
			return err
		}
		if err := tx.Create(&outbox).Error; err != nil {
			return err
		}
		mutation = result
		return nil
	})
	return mutation, err
}

func persistCapabilityIntegrationBindingUpdate(tx *gorm.DB, binding model.IntegrationBinding) error {
	result := tx.Model(&model.IntegrationBinding{}).Where("id = ? AND generation = ?", binding.ID, binding.Generation-1).Updates(map[string]any{
		"endpoint_url": binding.EndpointURL, "auth_secret_ref": binding.AuthSecretRef,
		"tls_config_json": binding.TLSConfigJSON, "config_json": binding.ConfigJSON,
		"binding_status": binding.BindingStatus, "generation": binding.Generation,
		"observed_generation": binding.ObservedGeneration, "health_status": binding.HealthStatus,
		"capabilities_json": binding.CapabilitiesJSON, "last_tested_at": binding.LastTestedAt,
		"updated_by": binding.UpdatedBy, "updated_at": binding.UpdatedAt,
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrCapabilityIntegrationTestBaseChanged
	}
	return nil
}

func findCapabilityIntegrationMutationReplay(tx *gorm.DB, command capabilityIntegrationMutationCommand) (CapabilityIntegrationMutationResult, bool, error) {
	var outbox model.AuditOutbox
	err := tx.Where("dedupe_key = ?", capabilityIntegrationAuditDedupeKey(command)).Take(&outbox).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return CapabilityIntegrationMutationResult{}, false, nil
	}
	if err != nil {
		return CapabilityIntegrationMutationResult{}, false, err
	}
	var payload capabilityIntegrationAuditPayload
	decoder := json.NewDecoder(strings.NewReader(outbox.PayloadRedactedJSON))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil || payload.ReplayResult == nil {
		return CapabilityIntegrationMutationResult{}, false, ErrCapabilityIntegrationReceiptUnsafe
	}
	if payload.Action != string(command.Intent) || payload.RequestHash != command.MutationRequestHash {
		return CapabilityIntegrationMutationResult{}, false, ErrCapabilityIntegrationIdempotencyConflict
	}
	return CapabilityIntegrationMutationResult{
		Payload: *payload.ReplayResult, Replayed: true, Created: command.Intent == CapabilityIntegrationIntentCreate,
	}, true, nil
}

func capabilityIntegrationDuplicateError(err error) bool {
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "duplicate entry") || strings.Contains(lower, "unique constraint")
}

// MemoryCapabilityIntegrationRepository is a race-safe kind/test repository.
// Production wiring uses the MySQL repository so receipt consumption and audit
// outbox insertion remain durable across process restarts.
type MemoryCapabilityIntegrationRepository struct {
	mu            sync.Mutex
	nextBindingID uint64
	nextReceiptID uint64
	bindings      map[string]model.IntegrationBinding
	receipts      map[string]model.IntegrationTestReceipt
	receiptByIdem map[string]string
	outboxes      map[string]model.AuditOutbox
}

func NewMemoryCapabilityIntegrationRepository() *MemoryCapabilityIntegrationRepository {
	return &MemoryCapabilityIntegrationRepository{
		nextBindingID: 1, nextReceiptID: 1, bindings: map[string]model.IntegrationBinding{},
		receipts: map[string]model.IntegrationTestReceipt{}, receiptByIdem: map[string]string{}, outboxes: map[string]model.AuditOutbox{},
	}
}

func (repository *MemoryCapabilityIntegrationRepository) GetBinding(_ context.Context, clusterID uint64, integrationKey string) (model.IntegrationBinding, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	binding, found := repository.bindings[capabilityIntegrationTargetKey(clusterID, integrationKey)]
	if !found {
		return model.IntegrationBinding{}, gorm.ErrRecordNotFound
	}
	return cloneCapabilityIntegrationBinding(binding), nil
}

func (repository *MemoryCapabilityIntegrationRepository) FindReceiptByIdempotency(
	_ context.Context,
	clusterID, actorID uint64,
	integrationKey, idempotencyKey string,
) (model.IntegrationTestReceipt, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	uid := repository.receiptByIdem[capabilityIntegrationReceiptIdemKey(clusterID, actorID, integrationKey, idempotencyKey)]
	receipt, found := repository.receipts[uid]
	if !found {
		return model.IntegrationTestReceipt{}, gorm.ErrRecordNotFound
	}
	return cloneCapabilityIntegrationReceipt(receipt), nil
}

func (repository *MemoryCapabilityIntegrationRepository) SaveReceiptIdempotent(
	_ context.Context,
	receipt model.IntegrationTestReceipt,
) (model.IntegrationTestReceipt, bool, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	key := capabilityIntegrationReceiptIdemKey(receipt.ClusterID, receipt.OperatorID, receipt.IntegrationKey, receipt.IdempotencyKey)
	if uid := repository.receiptByIdem[key]; uid != "" {
		existing := repository.receipts[uid]
		if existing.RequestHash != receipt.RequestHash {
			return model.IntegrationTestReceipt{}, false, ErrCapabilityIntegrationIdempotencyConflict
		}
		return cloneCapabilityIntegrationReceipt(existing), false, nil
	}
	receipt.ID = repository.nextReceiptID
	repository.nextReceiptID++
	repository.receipts[receipt.UID] = cloneCapabilityIntegrationReceipt(receipt)
	repository.receiptByIdem[key] = receipt.UID
	return cloneCapabilityIntegrationReceipt(receipt), true, nil
}

func (repository *MemoryCapabilityIntegrationRepository) ApplyMutation(
	_ context.Context,
	command capabilityIntegrationMutationCommand,
	codec capabilityIntegrationReceiptCodec,
) (CapabilityIntegrationMutationResult, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	dedupeKey := capabilityIntegrationAuditDedupeKey(command)
	if outbox, found := repository.outboxes[dedupeKey]; found {
		var payload capabilityIntegrationAuditPayload
		if err := json.Unmarshal([]byte(outbox.PayloadRedactedJSON), &payload); err != nil || payload.ReplayResult == nil {
			return CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationReceiptUnsafe
		}
		if payload.Action != string(command.Intent) || payload.RequestHash != command.MutationRequestHash {
			return CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationIdempotencyConflict
		}
		return CapabilityIntegrationMutationResult{
			Payload: *payload.ReplayResult, Replayed: true, Created: command.Intent == CapabilityIntegrationIntentCreate,
		}, nil
	}
	bindingKey := capabilityIntegrationTargetKey(command.ClusterID, command.IntegrationKey)
	binding, bindingFound := repository.bindings[bindingKey]
	var current *model.IntegrationBinding
	if bindingFound {
		copy := cloneCapabilityIntegrationBinding(binding)
		current = &copy
	}
	if command.Intent == CapabilityIntegrationIntentUnbind {
		updated, result, err := applyCapabilityIntegrationUnbind(current, command)
		if err != nil {
			return CapabilityIntegrationMutationResult{}, err
		}
		repository.bindings[bindingKey] = cloneCapabilityIntegrationBinding(updated)
		outbox, err := newCapabilityIntegrationOutbox(updated, command)
		if err != nil {
			return CapabilityIntegrationMutationResult{}, err
		}
		repository.outboxes[dedupeKey] = outbox
		return result, nil
	}
	receipt, receiptFound := repository.receipts[command.ReceiptUID]
	if !receiptFound {
		return CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationTestNotFound
	}
	updated, receiptJSON, result, err := applyCapabilityIntegrationReceiptMutation(current, receipt, command, codec)
	if err != nil || result.Replayed {
		return result, err
	}
	if result.Created {
		if bindingFound {
			return CapabilityIntegrationMutationResult{}, ErrCapabilityIntegrationResourceExists
		}
		updated.ID = repository.nextBindingID
		repository.nextBindingID++
	}
	repository.bindings[bindingKey] = cloneCapabilityIntegrationBinding(updated)
	consumedAt := command.Now
	receipt.ConsumedAt = &consumedAt
	receipt.ConsumedBindingID = &updated.ID
	receipt.ResultJSON = receiptJSON
	repository.receipts[receipt.UID] = cloneCapabilityIntegrationReceipt(receipt)
	outbox, err := newCapabilityIntegrationOutbox(updated, command)
	if err != nil {
		return CapabilityIntegrationMutationResult{}, err
	}
	repository.outboxes[dedupeKey] = outbox
	return result, nil
}

func capabilityIntegrationReceiptIdemKey(clusterID, actorID uint64, integrationKey, idempotencyKey string) string {
	return strings.Join([]string{strconv.FormatUint(actorID, 10), strconv.FormatUint(clusterID, 10), integrationKey, idempotencyKey}, "\x00")
}

func cloneCapabilityIntegrationBinding(value model.IntegrationBinding) model.IntegrationBinding {
	value.EndpointURL = cloneCapabilityIntegrationString(value.EndpointURL)
	value.AuthSecretRef = cloneCapabilityIntegrationString(value.AuthSecretRef)
	if value.LastTestedAt != nil {
		copy := *value.LastTestedAt
		value.LastTestedAt = &copy
	}
	return value
}

func cloneCapabilityIntegrationReceipt(value model.IntegrationTestReceipt) model.IntegrationTestReceipt {
	value.BaseBindingUID = cloneCapabilityIntegrationString(value.BaseBindingUID)
	value.BaseETag = cloneCapabilityIntegrationString(value.BaseETag)
	value.SecretRefVersion = cloneCapabilityIntegrationString(value.SecretRefVersion)
	if value.ConsumedBindingID != nil {
		copy := *value.ConsumedBindingID
		value.ConsumedBindingID = &copy
	}
	if value.ConsumedAt != nil {
		copy := *value.ConsumedAt
		value.ConsumedAt = &copy
	}
	return value
}

func cloneCapabilityIntegrationString(value *string) *string {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func optionalCapabilityIntegrationString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func optionalCapabilityIntegrationStringValue(value string) any {
	if value == "" {
		return nil
	}
	return value
}
