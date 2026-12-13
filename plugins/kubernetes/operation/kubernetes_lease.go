// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	coordinationclient "k8s.io/client-go/kubernetes/typed/coordination/v1"
)

const (
	DefaultExecutionLeaseNamespace = "opshub-system"
	executionLeaseNamePrefix       = "opshub-addon-"
	executionLeaseManagedByLabel   = "app.kubernetes.io/managed-by"
	executionLeaseManagedByValue   = "opshub-capability-worker"
	executionLeaseOperationUID     = "capability.opshub.io/operation-uid"
	executionLeaseOperationID      = "capability.opshub.io/operation-id"
	executionLeaseScopeHash        = "capability.opshub.io/scope-sha256"
	executionLeaseFencingToken     = "capability.opshub.io/fencing-token"
)

// CoordinationLeaseProvider returns a Lease client built from the immutable
// executor credential selected for a cluster. Implementations must not fall
// back to an application-wide admin identity.
type CoordinationLeaseProvider interface {
	ForCluster(ctx context.Context, clusterID uint64) (coordinationclient.LeaseInterface, error)
}

type CoordinationLeaseProviderFunc func(context.Context, uint64) (coordinationclient.LeaseInterface, error)

func (provider CoordinationLeaseProviderFunc) ForCluster(ctx context.Context, clusterID uint64) (coordinationclient.LeaseInterface, error) {
	if provider == nil {
		return nil, errors.New("coordination lease provider is not configured")
	}
	return provider(ctx, clusterID)
}

// KubernetesLeaseManager is the target-cluster half of operation fencing.
// The namespace must already exist; this manager never creates it implicitly.
type KubernetesLeaseManager struct {
	Provider       CoordinationLeaseProvider
	Namespace      string
	Clock          Clock
	isolatedTarget *IsolatedKindTargetGate
}

// NewIsolatedKindKubernetesLeaseManager is the only lease composition accepted
// by an isolated Worker. Its provider is derived from the sealed kubeconfig;
// an unrelated client cannot be injected beside a valid target probe.
func NewIsolatedKindKubernetesLeaseManager(target *IsolatedKindTargetGate, namespace string) (*KubernetesLeaseManager, error) {
	if target == nil {
		return nil, ErrIsolatedKindTargetNotTrusted
	}
	namespace = strings.TrimSpace(namespace)
	if namespace == "" {
		namespace = DefaultExecutionLeaseNamespace
	}
	manager := &KubernetesLeaseManager{Namespace: namespace, Clock: systemClock{}, isolatedTarget: target}
	manager.Provider = isolatedKindCoordinationLeaseProvider{target: target, namespace: namespace}
	return manager, nil
}

func (manager *KubernetesLeaseManager) VerifyIsolatedKindTargetBinding(target *IsolatedKindTargetGate) error {
	if manager == nil || manager.isolatedTarget == nil || manager.isolatedTarget != target {
		return ErrIsolatedKindTargetNotTrusted
	}
	provider, ok := manager.Provider.(isolatedKindCoordinationLeaseProvider)
	if !ok || provider.target != target || provider.namespace != manager.Namespace {
		return ErrIsolatedKindTargetNotTrusted
	}
	return nil
}

type isolatedKindCoordinationLeaseProvider struct {
	target    *IsolatedKindTargetGate
	namespace string
}

func (provider isolatedKindCoordinationLeaseProvider) ForCluster(ctx context.Context, clusterID uint64) (coordinationclient.LeaseInterface, error) {
	if provider.target == nil {
		return nil, ErrIsolatedKindTargetNotTrusted
	}
	return provider.target.coordinationLeaseClient(ctx, clusterID, provider.namespace)
}

func NewKubernetesLeaseManager(provider CoordinationLeaseProvider, namespace string) *KubernetesLeaseManager {
	namespace = strings.TrimSpace(namespace)
	if namespace == "" {
		namespace = DefaultExecutionLeaseNamespace
	}
	return &KubernetesLeaseManager{Provider: provider, Namespace: namespace, Clock: systemClock{}}
}

func (manager *KubernetesLeaseManager) Acquire(ctx context.Context, request ExecutionLeaseRequest) (ExecutionLease, error) {
	if err := validateExecutionLeaseRequest(request); err != nil {
		return nil, err
	}
	if manager == nil || manager.Provider == nil {
		return nil, errors.New("kubernetes execution lease manager is not configured")
	}
	clock := manager.Clock
	if clock == nil {
		clock = systemClock{}
	}
	namespace := strings.TrimSpace(manager.Namespace)
	if namespace == "" {
		namespace = DefaultExecutionLeaseNamespace
	}
	client, err := manager.Provider.ForCluster(ctx, *request.ClusterID)
	if err != nil {
		return nil, fmt.Errorf("build cluster coordination client: %w", err)
	}
	if client == nil {
		return nil, errors.New("cluster coordination client is nil")
	}

	now := clock.Now().UTC()
	name, scopeHash := executionLeaseName(request.ScopeKey)
	holder := executionLeaseHolder(request.WorkerID, request.LeaseToken)
	expected := executionLeaseAnnotations(request, scopeHash)
	durationSeconds := executionLeaseDurationSeconds(request.TTL)

	existing, err := client.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		created, createErr := client.Create(ctx, &coordinationv1.Lease{
			ObjectMeta: metav1.ObjectMeta{
				Name:        name,
				Labels:      map[string]string{executionLeaseManagedByLabel: executionLeaseManagedByValue},
				Annotations: expected,
			},
			Spec: coordinationv1.LeaseSpec{
				HolderIdentity:       stringPointer(holder),
				LeaseDurationSeconds: &durationSeconds,
				AcquireTime:          microTimePointer(now),
				RenewTime:            microTimePointer(now),
				LeaseTransitions:     int32Pointer(0),
			},
		}, metav1.CreateOptions{})
		if createErr != nil {
			if apierrors.IsAlreadyExists(createErr) || apierrors.IsConflict(createErr) {
				return nil, ErrScopeBusy
			}
			return nil, fmt.Errorf("create kubernetes execution lease: %w", createErr)
		}
		return newKubernetesExecutionLease(client, namespace, created, holder, expected, clock), nil
	}
	if err != nil {
		return nil, fmt.Errorf("read kubernetes execution lease: %w", err)
	}
	if executionLeaseOwnedBy(existing, holder, expected) && executionLeaseLive(existing, now) {
		return newKubernetesExecutionLease(client, namespace, existing, holder, expected, clock), nil
	}
	if executionLeaseLive(existing, now) {
		return nil, ErrScopeBusy
	}

	replacement := existing.DeepCopy()
	replacement.Labels = copyStringMap(replacement.Labels)
	replacement.Labels[executionLeaseManagedByLabel] = executionLeaseManagedByValue
	replacement.Annotations = expected
	replacement.Spec.HolderIdentity = stringPointer(holder)
	replacement.Spec.LeaseDurationSeconds = &durationSeconds
	replacement.Spec.AcquireTime = microTimePointer(now)
	replacement.Spec.RenewTime = microTimePointer(now)
	transitions := int32(1)
	if existing.Spec.LeaseTransitions != nil && *existing.Spec.LeaseTransitions < math.MaxInt32 {
		transitions = *existing.Spec.LeaseTransitions + 1
	}
	replacement.Spec.LeaseTransitions = &transitions
	updated, err := client.Update(ctx, replacement, metav1.UpdateOptions{})
	if err != nil {
		if apierrors.IsConflict(err) || apierrors.IsNotFound(err) {
			return nil, ErrScopeBusy
		}
		return nil, fmt.Errorf("take over expired kubernetes execution lease: %w", err)
	}
	return newKubernetesExecutionLease(client, namespace, updated, holder, expected, clock), nil
}

func validateExecutionLeaseRequest(request ExecutionLeaseRequest) error {
	if request.ClusterID == nil || *request.ClusterID == 0 {
		return errors.New("kubernetes execution lease requires a cluster id")
	}
	if strings.TrimSpace(request.OperationUID) == "" || request.OperationID == 0 || strings.TrimSpace(request.ScopeKey) == "" {
		return errors.New("kubernetes execution lease requires operation and scope identities")
	}
	if strings.TrimSpace(request.WorkerID) == "" || strings.TrimSpace(request.LeaseToken) == "" || request.FencingToken == 0 {
		return errors.New("kubernetes execution lease requires complete fencing identity")
	}
	if request.TTL <= 0 || request.TTL > time.Hour {
		return errors.New("kubernetes execution lease TTL must be between zero and one hour")
	}
	return nil
}

func executionLeaseName(scopeKey string) (string, string) {
	digest := sha256.Sum256([]byte(scopeKey))
	hexDigest := hex.EncodeToString(digest[:])
	return executionLeaseNamePrefix + hexDigest[:40], hexDigest
}

func executionLeaseHolder(workerID, leaseToken string) string {
	digest := sha256.Sum256([]byte(strings.TrimSpace(workerID) + "\x00" + strings.TrimSpace(leaseToken)))
	return "opshub-worker-" + hex.EncodeToString(digest[:])
}

func executionLeaseAnnotations(request ExecutionLeaseRequest, scopeHash string) map[string]string {
	return map[string]string{
		executionLeaseOperationUID: request.OperationUID,
		executionLeaseOperationID:  strconv.FormatUint(request.OperationID, 10),
		executionLeaseScopeHash:    scopeHash,
		executionLeaseFencingToken: strconv.FormatUint(request.FencingToken, 10),
	}
}

func executionLeaseDurationSeconds(ttl time.Duration) int32 {
	seconds := int64(math.Ceil(ttl.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	if seconds > math.MaxInt32 {
		seconds = math.MaxInt32
	}
	return int32(seconds)
}

func executionLeaseOwnedBy(lease *coordinationv1.Lease, holder string, annotations map[string]string) bool {
	if lease == nil || lease.Spec.HolderIdentity == nil || *lease.Spec.HolderIdentity != holder {
		return false
	}
	for key, expected := range annotations {
		if lease.Annotations[key] != expected {
			return false
		}
	}
	return true
}

func executionLeaseLive(lease *coordinationv1.Lease, now time.Time) bool {
	if lease == nil || lease.Spec.HolderIdentity == nil || strings.TrimSpace(*lease.Spec.HolderIdentity) == "" || lease.Spec.LeaseDurationSeconds == nil {
		return false
	}
	reference := lease.Spec.RenewTime
	if reference == nil {
		reference = lease.Spec.AcquireTime
	}
	if reference == nil || *lease.Spec.LeaseDurationSeconds <= 0 {
		return false
	}
	expiresAt := reference.Time.Add(time.Duration(*lease.Spec.LeaseDurationSeconds) * time.Second)
	return now.Before(expiresAt)
}

type kubernetesExecutionLease struct {
	client      coordinationclient.LeaseInterface
	namespace   string
	name        string
	holder      string
	annotations map[string]string
	clock       Clock
}

func newKubernetesExecutionLease(client coordinationclient.LeaseInterface, namespace string, lease *coordinationv1.Lease, holder string, annotations map[string]string, clock Clock) *kubernetesExecutionLease {
	return &kubernetesExecutionLease{
		client: client, namespace: namespace, name: lease.Name, holder: holder,
		annotations: copyStringMap(annotations), clock: clock,
	}
}

func (lease *kubernetesExecutionLease) Check(ctx context.Context) error {
	current, err := lease.current(ctx)
	if err != nil {
		return err
	}
	if !executionLeaseOwnedBy(current, lease.holder, lease.annotations) || !executionLeaseLive(current, lease.clock.Now().UTC()) {
		return ErrLeaseLost
	}
	return nil
}

func (lease *kubernetesExecutionLease) Renew(ctx context.Context, ttl time.Duration) error {
	if ttl <= 0 || ttl > time.Hour {
		return ErrLeaseLost
	}
	current, err := lease.current(ctx)
	if err != nil {
		return err
	}
	now := lease.clock.Now().UTC()
	if !executionLeaseOwnedBy(current, lease.holder, lease.annotations) || !executionLeaseLive(current, now) {
		return ErrLeaseLost
	}
	durationSeconds := executionLeaseDurationSeconds(ttl)
	current.Spec.LeaseDurationSeconds = &durationSeconds
	current.Spec.RenewTime = microTimePointer(now)
	if _, err := lease.client.Update(ctx, current, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("%w: renew kubernetes execution lease: %v", ErrLeaseLost, err)
	}
	return nil
}

func (lease *kubernetesExecutionLease) Release(ctx context.Context) error {
	current, err := lease.current(ctx)
	if apierrors.IsNotFound(errors.Unwrap(err)) || apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !executionLeaseOwnedBy(current, lease.holder, lease.annotations) {
		return ErrLeaseLost
	}
	uid := current.UID
	resourceVersion := current.ResourceVersion
	err = lease.client.Delete(ctx, lease.name, metav1.DeleteOptions{
		Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &resourceVersion},
	})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: release kubernetes execution lease: %v", ErrLeaseLost, err)
	}
	return nil
}

func (lease *kubernetesExecutionLease) current(ctx context.Context) (*coordinationv1.Lease, error) {
	if lease == nil || lease.client == nil || lease.clock == nil || lease.name == "" {
		return nil, ErrLeaseLost
	}
	current, err := lease.client.Get(ctx, lease.name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("%w: read kubernetes execution lease: %v", ErrLeaseLost, err)
	}
	return current, nil
}

func copyStringMap(source map[string]string) map[string]string {
	result := make(map[string]string, len(source)+1)
	for key, value := range source {
		result[key] = value
	}
	return result
}

func microTimePointer(value time.Time) *metav1.MicroTime {
	result := metav1.NewMicroTime(value.UTC())
	return &result
}

func int32Pointer(value int32) *int32 { return &value }
