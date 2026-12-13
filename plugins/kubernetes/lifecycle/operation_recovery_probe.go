// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/model"
	"github.com/ydcloud-dy/opshub/plugins/kubernetes/operation"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
)

type HelmRecoveryObservationState string

const (
	HelmRecoveryNotStarted      HelmRecoveryObservationState = "NotStarted"
	HelmRecoverySucceeded       HelmRecoveryObservationState = "Succeeded"
	HelmRecoveryConfirmedFailed HelmRecoveryObservationState = "ConfirmedFailed"
	HelmRecoveryPending         HelmRecoveryObservationState = "Pending"
	HelmRecoveryUnknown         HelmRecoveryObservationState = "Unknown"
)

// HelmRecoveryObservation is deliberately small and contains no manifests,
// values, SecretRefs or credentials. The observer derives it from the Helm
// release and ownership/operation annotations using read-only Kubernetes calls.
type HelmRecoveryObservation struct {
	State      HelmRecoveryObservationState
	Result     HelmMutationResult
	RetryAfter time.Duration
	Code       string
	Message    string
}

type HelmMutationOutcomeObserver interface {
	ObserveHelmMutation(
		context.Context,
		operation.ExecutionGuard,
		model.Operation,
		HelmMutationRequest,
	) (HelmRecoveryObservation, error)
}

// SDKHelmMutationOutcomeObserver reads only Helm's Kubernetes Secret-backed
// release record through the pinned executor credential. It reports success
// only when the stored post-render manifest is byte-equivalent to the approved
// bundle. Ambiguous/partial states intentionally remain Unknown.
type SDKHelmMutationOutcomeObserver struct {
	Factory HelmConfigurationFactory
}

var _ HelmMutationOutcomeObserver = SDKHelmMutationOutcomeObserver{}

func (observer SDKHelmMutationOutcomeObserver) ObserveHelmMutation(
	ctx context.Context,
	_ operation.ExecutionGuard,
	_ model.Operation,
	request HelmMutationRequest,
) (HelmRecoveryObservation, error) {
	if observer.Factory == nil {
		return HelmRecoveryObservation{}, errors.New("Helm recovery configuration is unavailable")
	}
	readOnlyFactory, ok := observer.Factory.(ReadOnlyHelmConfigurationFactory)
	if !ok {
		return HelmRecoveryObservation{}, errors.New("Helm recovery factory is not read-only")
	}
	configuration, evidence, err := readOnlyFactory.ForExecutorReadOnly(
		ctx, request.ClusterUID, request.ExecutorCredentialIdentity, request.ExecutorCredentialVersion, request.Namespace,
	)
	if err != nil {
		return HelmRecoveryObservation{}, errors.New("Helm recovery configuration failed")
	}
	if err := validateHelmConfiguration(configuration, evidence, request); err != nil {
		return HelmRecoveryObservation{}, errors.New("Helm recovery configuration evidence is invalid")
	}
	latest, err := configuration.Releases.Last(request.ReleaseName)
	if err != nil {
		if errors.Is(err, driver.ErrReleaseNotFound) && request.Command == HelmInstall &&
			len(request.ApprovedBundle.CRDs) == 0 && len(request.SecretMaterializationSpecs) == 0 {
			return HelmRecoveryObservation{State: HelmRecoveryNotStarted}, nil
		}
		return HelmRecoveryObservation{State: HelmRecoveryUnknown}, nil
	}
	if latest == nil || latest.Info == nil || latest.Name != request.ReleaseName {
		return HelmRecoveryObservation{State: HelmRecoveryUnknown}, nil
	}
	status := latest.Info.Status
	switch status {
	case release.StatusPendingInstall, release.StatusPendingUpgrade, release.StatusPendingRollback, release.StatusUninstalling:
		return HelmRecoveryObservation{State: HelmRecoveryPending, RetryAfter: operation.DefaultHeartbeatInterval}, nil
	case release.StatusUninstalled:
		if request.Command != HelmUninstall {
			return HelmRecoveryObservation{State: HelmRecoveryUnknown}, nil
		}
		return HelmRecoveryObservation{State: HelmRecoverySucceeded, Result: HelmMutationResult{
			ReleaseName: latest.Name, Revision: latest.Version, Status: status.String(),
		}}, nil
	case release.StatusDeployed:
		if request.Command == HelmUninstall {
			return HelmRecoveryObservation{State: HelmRecoveryUnknown}, nil
		}
		verifier, verifyErr := NewVerifiedPostRenderer(request.ApprovedBundle, ownershipAnnotations(request))
		if verifyErr != nil {
			return HelmRecoveryObservation{State: HelmRecoveryUnknown}, nil
		}
		if _, verifyErr = verifier.Run(bytes.NewBufferString(latest.Manifest)); verifyErr != nil {
			return HelmRecoveryObservation{State: HelmRecoveryUnknown}, nil
		}
		return HelmRecoveryObservation{State: HelmRecoverySucceeded, Result: HelmMutationResult{
			ReleaseName: latest.Name, Revision: latest.Version, Status: status.String(),
		}}, nil
	case release.StatusFailed:
		return HelmRecoveryObservation{
			State: HelmRecoveryConfirmedFailed, Code: "HELM_RELEASE_FAILED",
			Message: "Helm recorded the release as failed.",
		}, nil
	default:
		return HelmRecoveryObservation{State: HelmRecoveryUnknown}, nil
	}
}

// ConservativeHelmOperationRecoveryProbe never interprets transport failure as
// proof that a mutation did or did not happen. Only an explicit observer state
// may retry or finalize; every error/unknown state becomes a persistent
// Failed(RECOVERY_REQUIRED) through the generic worker.
type ConservativeHelmOperationRecoveryProbe struct {
	Observer HelmMutationOutcomeObserver
}

var _ HelmOperationRecoveryProbe = ConservativeHelmOperationRecoveryProbe{}

func (probe ConservativeHelmOperationRecoveryProbe) RecoverHelmMutation(
	ctx context.Context,
	guard operation.ExecutionGuard,
	durable model.Operation,
	request HelmMutationRequest,
) (operation.RecoveryDecision, error) {
	if probe.Observer == nil || guard == nil || durable.ID == 0 || request.OperationUID != durable.UID {
		return recoveryRequiredDecision("RECOVERY_EVIDENCE_UNAVAILABLE", "Recovery evidence is unavailable."), nil
	}
	observation, err := probe.Observer.ObserveHelmMutation(ctx, guard, durable, request)
	if err != nil {
		return recoveryRequiredDecision("RECOVERY_OBSERVATION_FAILED", "The release outcome could not be determined."), nil
	}
	switch observation.State {
	case HelmRecoverySucceeded:
		minimumRevision := 1
		if request.Command == HelmUninstall {
			minimumRevision = 0
		}
		if observation.Result.ReleaseName != request.ReleaseName || observation.Result.Revision < minimumRevision || strings.TrimSpace(observation.Result.Status) == "" {
			return recoveryRequiredDecision("RECOVERY_EVIDENCE_INVALID", "Recovery returned incomplete success evidence."), nil
		}
		return operation.RecoveryDecision{Disposition: operation.RecoverySucceeded, Result: operation.ExecutionResult{
			SummaryJSONRedacted: recoverySummary(observation.Result),
			Value:               HelmOperationExecutionValue{Request: request, Result: observation.Result},
		}}, nil
	case HelmRecoveryNotStarted:
		if len(request.ApprovedBundle.CRDs) != 0 || len(request.SecretMaterializationSpecs) != 0 {
			return recoveryRequiredDecision(
				"RECOVERY_PHASE_OUTCOME_UNKNOWN",
				"A pre-Helm mutation phase may have started; operator recovery is required.",
			), nil
		}
		return operation.RecoveryDecision{
			Disposition: operation.RecoveryRetry,
			Failure: operation.SanitizedFailure{
				Code: "RECOVERY_CONFIRMED_NOT_STARTED", Message: "Recovery confirmed that no mutation started.",
				Retryable: true, OutcomeUncertain: false,
			},
		}, nil
	case HelmRecoveryConfirmedFailed:
		code, message := safeRecoveryCodeMessage(observation.Code, observation.Message,
			"RECOVERY_CONFIRMED_FAILURE", "Recovery confirmed that the mutation failed.")
		return operation.RecoveryDecision{
			Disposition: operation.RecoveryFailed,
			Failure:     operation.SanitizedFailure{Code: code, Message: message, OutcomeUncertain: false},
		}, nil
	case HelmRecoveryPending:
		delay := observation.RetryAfter
		if delay < operation.DefaultBusyDelayMin {
			delay = operation.DefaultBusyDelayMin
		}
		if delay > operation.DefaultBusyDelayMax {
			delay = operation.DefaultBusyDelayMax
		}
		return operation.RecoveryDecision{Disposition: operation.RecoveryWait, RetryAfter: delay}, nil
	case HelmRecoveryUnknown:
		return recoveryRequiredDecision("RECOVERY_REQUIRED", "The release outcome remains uncertain."), nil
	default:
		return recoveryRequiredDecision("RECOVERY_EVIDENCE_INVALID", "Recovery returned an unsupported observation state."), nil
	}
}

func recoveryRequiredDecision(code, message string) operation.RecoveryDecision {
	return operation.RecoveryDecision{
		Disposition: operation.RecoveryRequiresOperator,
		Failure: operation.SanitizedFailure{
			Code: code, Message: message, Retryable: false, OutcomeUncertain: true,
		},
	}
}

func safeRecoveryCodeMessage(code, message, defaultCode, defaultMessage string) (string, string) {
	code = strings.TrimSpace(code)
	message = strings.TrimSpace(message)
	if !durableCodePattern.MatchString(code) {
		code = defaultCode
	}
	if message == "" || len(message) > 500 || containsSensitiveRecoveryText(message) {
		message = defaultMessage
	}
	return code, message
}

func containsSensitiveRecoveryText(value string) bool {
	normalized := strings.ToLower(value)
	for _, marker := range []string{"authorization", "bearer ", "password", "passwd", "private key", "private_key", "kubeconfig", "client secret", "access token", "refresh token"} {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return false
}

func recoverySummary(result HelmMutationResult) string {
	// These fields are constrained identifiers/status values. strconv/json is
	// intentionally avoided here so no process-local executor value can leak.
	return `{"releaseName":` + quoteRecoveryValue(result.ReleaseName) +
		`,"revision":` + formatRecoveryRevision(result.Revision) +
		`,"status":` + quoteRecoveryValue(result.Status) +
		`,"fallback":` + formatRecoveryBool(result.Fallback) + `}`
}

func quoteRecoveryValue(value string) string {
	// Helm release names/status do not contain control characters in valid
	// evidence. Fail closed to an empty JSON string if an observer violates it.
	for _, character := range value {
		if character < 0x20 || character == '\\' || character == '"' {
			return `""`
		}
	}
	return `"` + value + `"`
}

func formatRecoveryRevision(value int) string {
	if value <= 0 {
		return "0"
	}
	// Avoid pulling arbitrary observer formatting into durable event details.
	const digits = "0123456789"
	buffer := make([]byte, 0, 20)
	for value > 0 {
		buffer = append(buffer, digits[value%10])
		value /= 10
	}
	for left, right := 0, len(buffer)-1; left < right; left, right = left+1, right-1 {
		buffer[left], buffer[right] = buffer[right], buffer[left]
	}
	return string(buffer)
}

func formatRecoveryBool(value bool) string {
	if value {
		return "true"
	}
	return "false"
}
