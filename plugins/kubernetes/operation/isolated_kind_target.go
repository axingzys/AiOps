// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	coordinationclient "k8s.io/client-go/kubernetes/typed/coordination/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

const (
	IsolatedKindTargetSealSchema      = "opshub-isolated-kind-target-seal/v1"
	IsolatedKindTargetSealIssuer      = "opshub-kind-ci"
	IsolatedKindTargetSealAudience    = "opshub-capability-operation-worker"
	IsolatedKindTargetProvider        = "kind"
	IsolatedKindTargetReplaySchema    = "opshub-isolated-kind-target-replay/v1"
	DefaultIsolatedKindSealMaximumAge = 15 * time.Minute
	DefaultIsolatedKindSealClockSkew  = 30 * time.Second
	defaultIsolatedTargetProbeTimeout = 5 * time.Second
	maximumIsolatedTargetFileBytes    = 1 << 20
)

var (
	ErrIsolatedKindTargetNotTrusted = errors.New("isolated kind target is not trusted")
	isolatedKindIdentityPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,255}$`)
	isolatedKindContextPattern      = regexp.MustCompile(`^kind-[a-z0-9][a-z0-9.-]{0,127}$`)
	isolatedKindHexSHA256Pattern    = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// IsolatedKindTargetSealClaims is the immutable target authorization produced
// by a CI signer whose private key is never present in the Worker process.
// It contains identity references and digests only, never credential material.
type IsolatedKindTargetSealClaims struct {
	SchemaVersion      string    `json:"schemaVersion"`
	Issuer             string    `json:"issuer"`
	Audience           string    `json:"audience"`
	TargetProvider     string    `json:"targetProvider"`
	SealID             string    `json:"sealId"`
	TrustedKeyID       string    `json:"trustedKeyId"`
	WorkerID           string    `json:"workerId"`
	ClusterID          uint64    `json:"clusterId"`
	ClusterUID         string    `json:"clusterUid"`
	APIServer          string    `json:"apiServer"`
	CASHA256           string    `json:"caSha256"`
	Context            string    `json:"context"`
	CredentialIdentity string    `json:"credentialIdentity"`
	CredentialVersion  string    `json:"credentialVersion"`
	CredentialSHA256   string    `json:"credentialSha256"`
	KubeconfigSHA256   string    `json:"kubeconfigSha256"`
	IssuedAt           time.Time `json:"issuedAt"`
	ExpiresAt          time.Time `json:"expiresAt"`
}

// SignedIsolatedKindTargetSeal carries detached Ed25519 authorization. The
// private signing key must remain outside the Worker deployment.
type SignedIsolatedKindTargetSeal struct {
	Claims    IsolatedKindTargetSealClaims `json:"claims"`
	Signature string                       `json:"signature"`
}

// IsolatedKindTargetGateConfig references four separately controlled files.
// The replay directory must be durable for the lifetime of issued seals.
type IsolatedKindTargetGateConfig struct {
	SealPath             string
	TrustedPublicKeyPath string
	KubeconfigPath       string
}

// IsolatedKindTargetSealPayload returns the deterministic byte sequence an
// offline issuer signs. It performs no authorization and never accepts a key.
func IsolatedKindTargetSealPayload(claims IsolatedKindTargetSealClaims) ([]byte, error) {
	return json.Marshal(claims)
}

// IsolatedKindTargetTrustedKeyID is the non-secret identity bound into a seal.
func IsolatedKindTargetTrustedKeyID(publicKey ed25519.PublicKey) string {
	digest := sha256.Sum256(publicKey)
	return hex.EncodeToString(digest[:])
}

// IsolatedKindTargetKubeconfigSHA256 lets the isolated CI issuer bind the
// complete credential file without copying its contents into the seal.
func IsolatedKindTargetKubeconfigSHA256(content []byte) string {
	raw, err := clientcmd.Load(content)
	if err != nil {
		return ""
	}
	canonical, err := clientcmd.Write(*raw)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(canonical)
	return hex.EncodeToString(digest[:])
}

// IsolatedKindTargetCredentialSHA256 binds the credential actually resolved
// by client-go. It is a digest only; the seal never contains token/key bytes.
func IsolatedKindTargetCredentialSHA256(config *rest.Config) string {
	if !validIsolatedKindRESTConfig(config) {
		return ""
	}
	material := []byte("bearer\x00" + config.BearerToken)
	if len(config.CertData) != 0 {
		material = append([]byte("mtls\x00"), config.CertData...)
		material = append(material, 0)
		material = append(material, config.KeyData...)
	}
	digest := sha256.Sum256(material)
	return hex.EncodeToString(digest[:])
}

type isolatedKindTargetObservation struct {
	ClusterUID         string
	APIServer          string
	CASHA256           string
	Context            string
	CredentialIdentity string
	CredentialVersion  string
	CredentialSHA256   string
	KubeconfigSHA256   string
}

// The unexported method set prevents another package from fabricating a gate
// with an always-allow source. The only production implementation reads the
// signed files and probes the pinned Kubernetes endpoint.
type isolatedKindTargetSource interface {
	loadSeal(context.Context) (SignedIsolatedKindTargetSeal, string, error)
	observeTarget(context.Context, IsolatedKindTargetSealClaims) (isolatedKindTargetObservation, error)
}

type fileIsolatedKindTargetSource struct {
	sealPath       string
	kubeconfigPath string
	probeTimeout   time.Duration
}

// IsolatedKindTargetGate is deliberately concrete and has no exported fields.
// It cannot be assembled with an arbitrary callback from another package.
type IsolatedKindTargetGate struct {
	source       isolatedKindTargetSource
	trustedKey   ed25519.PublicKey
	trustedKeyID string
	now          func() time.Time

	mu              sync.Mutex
	claimed         bool
	claimedWorkerID string
	sealDigest      string
	claims          IsolatedKindTargetSealClaims
	replayStore     Store
}

// NewIsolatedKindTargetGate validates both the signed authorization and the
// live kube-system UID before returning. The seal is consumed exactly once by
// NewWorker, after all other Worker configuration has passed validation.
func NewIsolatedKindTargetGate(ctx context.Context, config IsolatedKindTargetGateConfig) (*IsolatedKindTargetGate, error) {
	if ctx == nil {
		return nil, ErrIsolatedKindTargetNotTrusted
	}
	publicKeyContent, err := readIsolatedTargetFile(config.TrustedPublicKeyPath, false)
	if err != nil {
		return nil, err
	}
	encodedPublicKey := strings.TrimSpace(string(publicKeyContent))
	publicKey, err := base64.StdEncoding.Strict().DecodeString(encodedPublicKey)
	if err != nil || len(publicKey) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: trusted Ed25519 public key is invalid", ErrIsolatedKindTargetNotTrusted)
	}
	if _, err := readIsolatedTargetFile(config.SealPath, false); err != nil {
		return nil, err
	}
	if _, err := readIsolatedTargetFile(config.KubeconfigPath, true); err != nil {
		return nil, err
	}
	source := &fileIsolatedKindTargetSource{
		sealPath: strings.TrimSpace(config.SealPath), kubeconfigPath: strings.TrimSpace(config.KubeconfigPath),
		probeTimeout: defaultIsolatedTargetProbeTimeout,
	}
	gate := &IsolatedKindTargetGate{
		source: source, trustedKey: ed25519.PublicKey(append([]byte(nil), publicKey...)),
		trustedKeyID: IsolatedKindTargetTrustedKeyID(publicKey), now: func() time.Time { return time.Now().UTC() },
	}
	if err := gate.Revalidate(ctx); err != nil {
		return nil, err
	}
	return gate, nil
}

// Revalidate reloads the seal and kubeconfig, verifies their immutable
// digests, probes the live namespace UID, and checks the durable replay marker.
func (gate *IsolatedKindTargetGate) Revalidate(ctx context.Context) error {
	if gate == nil || gate.source == nil || len(gate.trustedKey) != ed25519.PublicKeySize || gate.now == nil || ctx == nil {
		return ErrIsolatedKindTargetNotTrusted
	}
	gate.mu.Lock()
	claimed := gate.claimed
	claimedWorkerID := gate.claimedWorkerID
	pinnedDigest := gate.sealDigest
	pinnedClaims := gate.claims
	replayStore := gate.replayStore
	gate.mu.Unlock()

	seal, digest, err := gate.validateCurrent(ctx)
	if err != nil {
		return err
	}
	if !claimed {
		return nil
	}
	if !equalIsolatedSealDigest(digest, pinnedDigest) || seal.Claims != pinnedClaims || seal.Claims.WorkerID != claimedWorkerID {
		return fmt.Errorf("%w: consumed seal changed", ErrIsolatedKindTargetNotTrusted)
	}
	if replayStore == nil {
		return fmt.Errorf("%w: durable replay ledger is unavailable", ErrIsolatedKindTargetNotTrusted)
	}
	if err := replayStore.verifyIsolatedKindSealClaim(ctx, isolatedKindSealReplayClaim{
		SealID: seal.Claims.SealID, SealDigest: digest, WorkerID: claimedWorkerID,
		ClusterID: seal.Claims.ClusterID, ClusterUID: seal.Claims.ClusterUID,
		CredentialIdentity: seal.Claims.CredentialIdentity, KubeconfigSHA256: seal.Claims.KubeconfigSHA256,
		CredentialVersion: seal.Claims.CredentialVersion, CredentialSHA256: seal.Claims.CredentialSHA256,
		ExpiresAt: seal.Claims.ExpiresAt,
	}); err != nil {
		return err
	}
	return nil
}

// VerifiedClaims returns a copy of the currently signed and live-observed
// target identity. It never returns credential material. Before a Worker has
// consumed the seal it validates the current envelope and kube-system UID;
// afterwards Revalidate additionally requires the durable replay claim.
func (gate *IsolatedKindTargetGate) VerifiedClaims(ctx context.Context) (IsolatedKindTargetSealClaims, error) {
	if gate == nil || ctx == nil {
		return IsolatedKindTargetSealClaims{}, ErrIsolatedKindTargetNotTrusted
	}
	if err := gate.Revalidate(ctx); err != nil {
		return IsolatedKindTargetSealClaims{}, err
	}
	seal, _, err := gate.validateCurrent(ctx)
	if err != nil {
		return IsolatedKindTargetSealClaims{}, err
	}
	return seal.Claims, nil
}

// ResolveExecutorRESTConfig returns the exact static credential authorized by
// the signed seal. The caller must supply the durable executor identity, and
// the returned copy has proxying disabled. Dynamic auth plugins, file-backed
// credentials and alternate API origins have already been rejected by the
// target source. This method is intended for the isolated preflight/runtime
// composition; production executors must use independently attested identity.
func (gate *IsolatedKindTargetGate) ResolveExecutorRESTConfig(
	ctx context.Context,
	clusterUID, credentialIdentity, credentialVersion string,
) (*rest.Config, string, error) {
	claims, err := gate.VerifiedClaims(ctx)
	if err != nil {
		return nil, "", err
	}
	if clusterUID != claims.ClusterUID || credentialIdentity != claims.CredentialIdentity || credentialVersion != claims.CredentialVersion {
		return nil, "", fmt.Errorf("%w: requested executor identity does not match seal", ErrIsolatedKindTargetNotTrusted)
	}
	gate.mu.Lock()
	source, ok := gate.source.(*fileIsolatedKindTargetSource)
	gate.mu.Unlock()
	if !ok || source == nil {
		return nil, "", ErrIsolatedKindTargetNotTrusted
	}
	configuration, observation, err := source.restConfigAndObservation(ctx, claims)
	if err != nil || observation.ClusterUID != claims.ClusterUID || observation.APIServer != claims.APIServer ||
		observation.CASHA256 != claims.CASHA256 || observation.CredentialIdentity != claims.CredentialIdentity ||
		observation.CredentialVersion != claims.CredentialVersion || observation.KubeconfigSHA256 != claims.KubeconfigSHA256 {
		return nil, "", fmt.Errorf("%w: executor REST configuration changed", ErrIsolatedKindTargetNotTrusted)
	}
	configuration = rest.CopyConfig(configuration)
	configuration.Proxy = isolatedKindNoProxy
	configuration.Transport = nil
	configuration.WrapTransport = nil
	return configuration, observation.KubeconfigSHA256, nil
}

func (gate *IsolatedKindTargetGate) claim(ctx context.Context, store Store, workerID string) error {
	if gate == nil || ctx == nil || store == nil {
		return ErrIsolatedKindTargetNotTrusted
	}
	workerID = strings.TrimSpace(workerID)
	gate.mu.Lock()
	defer gate.mu.Unlock()
	if gate.claimed {
		return fmt.Errorf("%w: gate or seal was already consumed", ErrIsolatedKindTargetNotTrusted)
	}
	seal, digest, err := gate.validateCurrent(ctx)
	if err != nil {
		return err
	}
	if seal.Claims.WorkerID != workerID {
		return fmt.Errorf("%w: worker identity does not match seal", ErrIsolatedKindTargetNotTrusted)
	}
	if err := store.claimIsolatedKindSeal(ctx, isolatedKindSealReplayClaim{
		SealID: seal.Claims.SealID, SealDigest: digest, WorkerID: workerID,
		ClusterID: seal.Claims.ClusterID, ClusterUID: seal.Claims.ClusterUID,
		CredentialIdentity: seal.Claims.CredentialIdentity, KubeconfigSHA256: seal.Claims.KubeconfigSHA256,
		CredentialVersion: seal.Claims.CredentialVersion, CredentialSHA256: seal.Claims.CredentialSHA256,
		ClaimedAt: gate.now().UTC(), ExpiresAt: seal.Claims.ExpiresAt,
	}); err != nil {
		return err
	}
	gate.claimed = true
	gate.claimedWorkerID = workerID
	gate.sealDigest = digest
	gate.claims = seal.Claims
	gate.replayStore = store
	return nil
}

func (gate *IsolatedKindTargetGate) validateCurrent(ctx context.Context) (SignedIsolatedKindTargetSeal, string, error) {
	seal, digest, err := gate.source.loadSeal(ctx)
	if err != nil {
		return SignedIsolatedKindTargetSeal{}, "", err
	}
	if err := validateIsolatedKindTargetSeal(seal, gate.trustedKey, gate.trustedKeyID, gate.now().UTC()); err != nil {
		return SignedIsolatedKindTargetSeal{}, "", err
	}
	observation, err := gate.source.observeTarget(ctx, seal.Claims)
	if err != nil {
		return SignedIsolatedKindTargetSeal{}, "", err
	}
	if observation.ClusterUID != seal.Claims.ClusterUID || observation.APIServer != seal.Claims.APIServer ||
		observation.CASHA256 != seal.Claims.CASHA256 || observation.Context != seal.Claims.Context ||
		observation.CredentialIdentity != seal.Claims.CredentialIdentity || observation.CredentialSHA256 != seal.Claims.CredentialSHA256 ||
		observation.KubeconfigSHA256 != seal.Claims.KubeconfigSHA256 {
		return SignedIsolatedKindTargetSeal{}, "", fmt.Errorf("%w: live target identity does not match seal", ErrIsolatedKindTargetNotTrusted)
	}
	return seal, digest, nil
}

func (gate *IsolatedKindTargetGate) clusterID() (uint64, bool) {
	if gate == nil {
		return 0, false
	}
	gate.mu.Lock()
	defer gate.mu.Unlock()
	return gate.claims.ClusterID, gate.claimed && gate.claims.ClusterID != 0
}

func (gate *IsolatedKindTargetGate) validateClaim(claim Claim) error {
	clusterID, ok := gate.clusterID()
	if !ok || claim.Operation.ClusterID == nil || *claim.Operation.ClusterID != clusterID {
		return fmt.Errorf("%w: operation cluster is outside the sealed target", ErrIsolatedKindTargetNotTrusted)
	}
	return nil
}

// VerifyExecutorRESTTarget binds a durable operation bundle and the actual
// resolver-produced REST config to this consumed seal. It probes through that
// exact credential, not through the Gate's independent bootstrap client.
func (gate *IsolatedKindTargetGate) VerifyExecutorRESTTarget(
	ctx context.Context,
	clusterUID, credentialIdentity, credentialVersion, kubeconfigSHA256 string,
	configuration *rest.Config,
) error {
	if err := gate.Revalidate(ctx); err != nil {
		return err
	}
	gate.mu.Lock()
	claims := gate.claims
	claimed := gate.claimed
	gate.mu.Unlock()
	if !claimed || clusterUID != claims.ClusterUID || credentialIdentity != claims.CredentialIdentity ||
		credentialVersion != claims.CredentialVersion || !equalIsolatedSealDigest(kubeconfigSHA256, claims.KubeconfigSHA256) ||
		!validIsolatedKindRESTConfig(configuration) || configuration.Host != claims.APIServer ||
		configuration.Transport != nil || configuration.WrapTransport != nil {
		return fmt.Errorf("%w: executor REST target does not match durable bundle and seal", ErrIsolatedKindTargetNotTrusted)
	}
	caDigest := sha256.Sum256(configuration.CAData)
	if !equalIsolatedSealDigest(hex.EncodeToString(caDigest[:]), claims.CASHA256) ||
		!equalIsolatedSealDigest(IsolatedKindTargetCredentialSHA256(configuration), claims.CredentialSHA256) {
		return fmt.Errorf("%w: executor CA or credential changed", ErrIsolatedKindTargetNotTrusted)
	}
	probeConfig := rest.CopyConfig(configuration)
	probeConfig.Proxy = isolatedKindNoProxy
	probeConfig.Timeout = defaultIsolatedTargetProbeTimeout
	probe, err := kubernetes.NewForConfig(probeConfig)
	if err != nil {
		return ErrIsolatedKindTargetNotTrusted
	}
	probeCtx, cancel := context.WithTimeout(ctx, defaultIsolatedTargetProbeTimeout)
	defer cancel()
	namespace, err := probe.CoreV1().Namespaces().Get(probeCtx, "kube-system", metav1.GetOptions{})
	if err != nil || namespace == nil || string(namespace.UID) != claims.ClusterUID {
		return fmt.Errorf("%w: executor credential reached the wrong cluster", ErrIsolatedKindTargetNotTrusted)
	}
	return nil
}

// VerifyKubernetesMutationRequest is called immediately before each mutating
// RoundTrip, after VerifyExecutorRESTTarget has re-probed the actual client.
func (gate *IsolatedKindTargetGate) VerifyKubernetesMutationRequest(request *http.Request) error {
	if gate == nil || request == nil || request.URL == nil {
		return ErrIsolatedKindTargetNotTrusted
	}
	gate.mu.Lock()
	claims := gate.claims
	claimed := gate.claimed
	gate.mu.Unlock()
	parsed, err := url.Parse(claims.APIServer)
	if !claimed || err != nil || request.URL.Scheme != parsed.Scheme || request.URL.Host != parsed.Host || request.URL.User != nil {
		return fmt.Errorf("%w: mutation request origin is outside the sealed target", ErrIsolatedKindTargetNotTrusted)
	}
	return nil
}

func isolatedKindNoProxy(*http.Request) (*url.URL, error) { return nil, nil }

func validateIsolatedKindTargetSeal(seal SignedIsolatedKindTargetSeal, publicKey ed25519.PublicKey, keyID string, now time.Time) error {
	claims := seal.Claims
	if claims.SchemaVersion != IsolatedKindTargetSealSchema || claims.Issuer != IsolatedKindTargetSealIssuer ||
		claims.Audience != IsolatedKindTargetSealAudience || claims.TargetProvider != IsolatedKindTargetProvider {
		return fmt.Errorf("%w: invalid issuer, audience, provider, or schema", ErrIsolatedKindTargetNotTrusted)
	}
	if !isolatedKindHexSHA256Pattern.MatchString(claims.SealID) || !isolatedKindHexSHA256Pattern.MatchString(claims.TrustedKeyID) ||
		!isolatedKindHexSHA256Pattern.MatchString(claims.CASHA256) || !isolatedKindHexSHA256Pattern.MatchString(claims.KubeconfigSHA256) ||
		!isolatedKindHexSHA256Pattern.MatchString(claims.CredentialSHA256) ||
		claims.TrustedKeyID != keyID {
		return fmt.Errorf("%w: invalid or untrusted digest identity", ErrIsolatedKindTargetNotTrusted)
	}
	if claims.ClusterID == 0 || !isolatedKindIdentityPattern.MatchString(claims.ClusterUID) ||
		!isolatedKindIdentityPattern.MatchString(claims.WorkerID) || !isolatedKindContextPattern.MatchString(claims.Context) ||
		!isolatedKindIdentityPattern.MatchString(claims.CredentialIdentity) || !isolatedKindIdentityPattern.MatchString(claims.CredentialVersion) {
		return fmt.Errorf("%w: invalid cluster, worker, context, or credential identity", ErrIsolatedKindTargetNotTrusted)
	}
	parsedServer, err := url.Parse(claims.APIServer)
	if err != nil || parsedServer.Scheme != "https" || parsedServer.Host == "" || parsedServer.User != nil ||
		(parsedServer.Path != "" && parsedServer.Path != "/") || parsedServer.RawQuery != "" || parsedServer.Fragment != "" {
		return fmt.Errorf("%w: API server must be a canonical HTTPS origin", ErrIsolatedKindTargetNotTrusted)
	}
	if claims.IssuedAt.IsZero() || claims.ExpiresAt.IsZero() || claims.IssuedAt.Location() != time.UTC || claims.ExpiresAt.Location() != time.UTC ||
		!claims.ExpiresAt.After(claims.IssuedAt) || claims.ExpiresAt.Sub(claims.IssuedAt) > DefaultIsolatedKindSealMaximumAge ||
		claims.IssuedAt.After(now.Add(DefaultIsolatedKindSealClockSkew)) || !claims.ExpiresAt.After(now) {
		return fmt.Errorf("%w: seal is future-dated, expired, or exceeds maximum lifetime", ErrIsolatedKindTargetNotTrusted)
	}
	payload, err := IsolatedKindTargetSealPayload(claims)
	if err != nil {
		return ErrIsolatedKindTargetNotTrusted
	}
	signature, err := base64.StdEncoding.Strict().DecodeString(seal.Signature)
	if err != nil || len(signature) != ed25519.SignatureSize || !ed25519.Verify(publicKey, payload, signature) {
		return fmt.Errorf("%w: Ed25519 signature verification failed", ErrIsolatedKindTargetNotTrusted)
	}
	return nil
}

func (source *fileIsolatedKindTargetSource) loadSeal(ctx context.Context) (SignedIsolatedKindTargetSeal, string, error) {
	if source == nil || ctx == nil {
		return SignedIsolatedKindTargetSeal{}, "", ErrIsolatedKindTargetNotTrusted
	}
	if err := ctx.Err(); err != nil {
		return SignedIsolatedKindTargetSeal{}, "", err
	}
	content, err := readIsolatedTargetFile(source.sealPath, false)
	if err != nil {
		return SignedIsolatedKindTargetSeal{}, "", err
	}
	var seal SignedIsolatedKindTargetSeal
	if err := decodeStrictIsolatedJSON(content, &seal); err != nil {
		return SignedIsolatedKindTargetSeal{}, "", fmt.Errorf("%w: decode signed seal", ErrIsolatedKindTargetNotTrusted)
	}
	digest := sha256.Sum256(content)
	return seal, hex.EncodeToString(digest[:]), nil
}

func (source *fileIsolatedKindTargetSource) observeTarget(ctx context.Context, claims IsolatedKindTargetSealClaims) (isolatedKindTargetObservation, error) {
	_, observation, err := source.restConfigAndObservation(ctx, claims)
	return observation, err
}

func (source *fileIsolatedKindTargetSource) restConfigAndObservation(ctx context.Context, claims IsolatedKindTargetSealClaims) (*rest.Config, isolatedKindTargetObservation, error) {
	if source == nil || ctx == nil {
		return nil, isolatedKindTargetObservation{}, ErrIsolatedKindTargetNotTrusted
	}
	content, err := readIsolatedTargetFile(source.kubeconfigPath, true)
	if err != nil {
		return nil, isolatedKindTargetObservation{}, err
	}
	kubeconfigDigest := IsolatedKindTargetKubeconfigSHA256(content)
	if !equalIsolatedSealDigest(kubeconfigDigest, claims.KubeconfigSHA256) {
		return nil, isolatedKindTargetObservation{}, fmt.Errorf("%w: kubeconfig digest changed", ErrIsolatedKindTargetNotTrusted)
	}
	raw, err := clientcmd.Load(content)
	if err != nil || raw.CurrentContext != claims.Context {
		return nil, isolatedKindTargetObservation{}, fmt.Errorf("%w: kubeconfig context changed", ErrIsolatedKindTargetNotTrusted)
	}
	contextConfig := raw.Contexts[claims.Context]
	if contextConfig == nil || contextConfig.Cluster == "" || contextConfig.AuthInfo != claims.CredentialIdentity || contextConfig.Namespace != "" {
		return nil, isolatedKindTargetObservation{}, fmt.Errorf("%w: kubeconfig context identity is invalid", ErrIsolatedKindTargetNotTrusted)
	}
	authInfo := raw.AuthInfos[contextConfig.AuthInfo]
	if !validIsolatedKindAuthInfo(authInfo) {
		return nil, isolatedKindTargetObservation{}, fmt.Errorf("%w: dynamic, external, or ambiguous credential is forbidden", ErrIsolatedKindTargetNotTrusted)
	}
	cluster := raw.Clusters[contextConfig.Cluster]
	if cluster == nil || cluster.Server != claims.APIServer || cluster.InsecureSkipTLSVerify || cluster.ProxyURL != "" ||
		cluster.CertificateAuthority != "" || len(cluster.CertificateAuthorityData) == 0 || cluster.TLSServerName != "" {
		return nil, isolatedKindTargetObservation{}, fmt.Errorf("%w: kubeconfig cluster transport is invalid", ErrIsolatedKindTargetNotTrusted)
	}
	caDigest := sha256.Sum256(cluster.CertificateAuthorityData)
	caSHA := hex.EncodeToString(caDigest[:])
	if !equalIsolatedSealDigest(caSHA, claims.CASHA256) {
		return nil, isolatedKindTargetObservation{}, fmt.Errorf("%w: Kubernetes CA changed", ErrIsolatedKindTargetNotTrusted)
	}
	overrides := &clientcmd.ConfigOverrides{CurrentContext: claims.Context}
	restConfig, err := clientcmd.NewNonInteractiveClientConfig(*raw, claims.Context, overrides, nil).ClientConfig()
	if err != nil {
		return nil, isolatedKindTargetObservation{}, fmt.Errorf("%w: build Kubernetes client", ErrIsolatedKindTargetNotTrusted)
	}
	restConfig = rest.CopyConfig(restConfig)
	if !validIsolatedKindRESTConfig(restConfig) || restConfig.Host != claims.APIServer {
		return nil, isolatedKindTargetObservation{}, fmt.Errorf("%w: resolved Kubernetes credential is invalid", ErrIsolatedKindTargetNotTrusted)
	}
	restConfig.Proxy = isolatedKindNoProxy
	restConfig.Timeout = source.probeTimeout
	probeCtx, cancel := context.WithTimeout(ctx, source.probeTimeout)
	defer cancel()
	client, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		return nil, isolatedKindTargetObservation{}, fmt.Errorf("%w: build Kubernetes probe", ErrIsolatedKindTargetNotTrusted)
	}
	namespace, err := client.CoreV1().Namespaces().Get(probeCtx, "kube-system", metav1.GetOptions{})
	if err != nil || namespace == nil || namespace.UID == "" {
		return nil, isolatedKindTargetObservation{}, fmt.Errorf("%w: live cluster UID probe failed", ErrIsolatedKindTargetNotTrusted)
	}
	return restConfig, isolatedKindTargetObservation{
		ClusterUID: string(namespace.UID), APIServer: cluster.Server, CASHA256: caSHA,
		Context: raw.CurrentContext, CredentialIdentity: contextConfig.AuthInfo, CredentialVersion: claims.CredentialVersion,
		CredentialSHA256: IsolatedKindTargetCredentialSHA256(restConfig), KubeconfigSHA256: kubeconfigDigest,
	}, nil
}

func (gate *IsolatedKindTargetGate) coordinationLeaseClient(ctx context.Context, clusterID uint64, namespace string) (coordinationclient.LeaseInterface, error) {
	if err := gate.Revalidate(ctx); err != nil {
		return nil, err
	}
	sealedClusterID, ok := gate.clusterID()
	if !ok || clusterID != sealedClusterID || strings.TrimSpace(namespace) == "" {
		return nil, ErrIsolatedKindTargetNotTrusted
	}
	gate.mu.Lock()
	claims := gate.claims
	source, ok := gate.source.(*fileIsolatedKindTargetSource)
	gate.mu.Unlock()
	if !ok || source == nil {
		return nil, ErrIsolatedKindTargetNotTrusted
	}
	configuration, observation, err := source.restConfigAndObservation(ctx, claims)
	if err != nil || observation.ClusterUID != claims.ClusterUID {
		return nil, ErrIsolatedKindTargetNotTrusted
	}
	client, err := kubernetes.NewForConfig(configuration)
	if err != nil {
		return nil, ErrIsolatedKindTargetNotTrusted
	}
	return client.CoordinationV1().Leases(namespace), nil
}

func validIsolatedKindAuthInfo(info *clientcmdapi.AuthInfo) bool {
	if info == nil || info.TokenFile != "" || info.Username != "" || info.Password != "" || info.ClientCertificate != "" || info.ClientKey != "" ||
		info.AuthProvider != nil || info.Exec != nil || info.Impersonate != "" || len(info.ImpersonateGroups) != 0 || len(info.ImpersonateUserExtra) != 0 {
		return false
	}
	hasToken := info.Token != "" && info.Token == strings.TrimSpace(info.Token) && !strings.ContainsAny(info.Token, "\r\n") && len(info.Token) <= 16*1024
	hasCertificate := len(info.ClientCertificateData) != 0 && len(info.ClientKeyData) != 0
	return hasToken != hasCertificate
}

func validIsolatedKindRESTConfig(config *rest.Config) bool {
	if config == nil || config.BearerTokenFile != "" || config.Username != "" || config.Password != "" || config.CertFile != "" || config.KeyFile != "" ||
		config.CAFile != "" || config.Insecure || config.ExecProvider != nil || config.AuthProvider != nil || config.TLSClientConfig.ServerName != "" ||
		config.Impersonate.UserName != "" || len(config.Impersonate.Groups) != 0 || len(config.Impersonate.Extra) != 0 || len(config.CAData) == 0 {
		return false
	}
	hasToken := config.BearerToken != "" && config.BearerToken == strings.TrimSpace(config.BearerToken) && !strings.ContainsAny(config.BearerToken, "\r\n")
	hasCertificate := len(config.CertData) != 0 && len(config.KeyData) != 0
	return hasToken != hasCertificate
}

func readIsolatedTargetFile(path string, private bool) ([]byte, error) {
	path = strings.TrimSpace(path)
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, fmt.Errorf("%w: security file path must be absolute and clean", ErrIsolatedKindTargetNotTrusted)
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > maximumIsolatedTargetFileBytes {
		return nil, fmt.Errorf("%w: security file is missing or invalid", ErrIsolatedKindTargetNotTrusted)
	}
	if (private && info.Mode().Perm()&0o077 != 0) || (!private && info.Mode().Perm()&0o022 != 0) {
		return nil, fmt.Errorf("%w: security file permissions are too broad", ErrIsolatedKindTargetNotTrusted)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%w: open security file", ErrIsolatedKindTargetNotTrusted)
	}
	defer file.Close()
	openedInfo, err := file.Stat()
	if err != nil || !os.SameFile(info, openedInfo) || !openedInfo.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: security file changed while opening", ErrIsolatedKindTargetNotTrusted)
	}
	content, err := io.ReadAll(io.LimitReader(file, maximumIsolatedTargetFileBytes+1))
	if err != nil || len(content) == 0 || len(content) > maximumIsolatedTargetFileBytes {
		return nil, fmt.Errorf("%w: read security file", ErrIsolatedKindTargetNotTrusted)
	}
	return content, nil
}

func decodeStrictIsolatedJSON(content []byte, target any) error {
	decoder := json.NewDecoder(strings.NewReader(string(content)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("trailing JSON data")
	}
	return nil
}

func equalIsolatedSealDigest(left, right string) bool {
	if len(left) != sha256.Size*2 || len(right) != sha256.Size*2 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(left), []byte(right)) == 1
}
