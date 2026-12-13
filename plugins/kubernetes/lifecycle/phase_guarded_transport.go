package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"k8s.io/client-go/rest"
)

type isolatedPhaseRequestMode uint8

const (
	isolatedPhaseRequestDryRun isolatedPhaseRequestMode = iota + 1
	isolatedPhaseRequestExecute
)

type isolatedPhaseRequestBinding struct {
	mode         isolatedPhaseRequestMode
	guard        ExecutionGuard
	check        ExecutionCheck
	dryRunTarget *helmMutationTransportTarget
	dryRunVerb   string
}

type isolatedPhaseRequestContextKey struct{}

type helmMutationTransportPolicyContextKey struct{}

func withHelmMutationTransportPolicy(ctx context.Context, policy *helmMutationTransportPolicy) context.Context {
	return context.WithValue(ctx, helmMutationTransportPolicyContextKey{}, policy)
}

func withIsolatedPhaseDryRun(
	ctx context.Context,
	target helmMutationTransportTarget,
	verb string,
) context.Context {
	copyOfTarget := target
	return context.WithValue(ctx, isolatedPhaseRequestContextKey{}, isolatedPhaseRequestBinding{
		mode: isolatedPhaseRequestDryRun, dryRunTarget: &copyOfTarget, dryRunVerb: verb,
	})
}

func withIsolatedPhaseExecution(ctx context.Context, guard ExecutionGuard, check ExecutionCheck) context.Context {
	return context.WithValue(ctx, isolatedPhaseRequestContextKey{}, isolatedPhaseRequestBinding{
		mode: isolatedPhaseRequestExecute, guard: guard, check: check,
	})
}

func guardIsolatedPhaseRESTConfig(
	configuration *rest.Config,
	target sealedPhaseTarget,
	clusterUID, credentialIdentity, credentialVersion string,
) (*rest.Config, error) {
	if configuration == nil || target == nil || strings.TrimSpace(clusterUID) == "" ||
		strings.TrimSpace(credentialIdentity) == "" || strings.TrimSpace(credentialVersion) == "" {
		return nil, errIsolatedPhaseNotEnabled
	}
	copyOfConfig := rest.CopyConfig(configuration)
	requestTimeout := queryNeutralRequestTimeout(copyOfConfig.Timeout)
	// The phase boundary verifies exact JSON identity and UID/resourceVersion
	// CAS. Pin JSON so typed core clients cannot silently switch Secret writes
	// to protobuf and bypass that verifier.
	copyOfConfig.ContentType = "application/json"
	copyOfConfig.AcceptContentTypes = "application/json"
	// A rest.Config timeout is encoded by client-go as a `timeout` query
	// parameter on every request. Exact signed mutation routes intentionally do
	// not authorize that ambient parameter; the phase already carries the
	// caller's bounded context deadline.
	copyOfConfig.Timeout = 0
	copyOfConfig.Wrap(func(next http.RoundTripper) http.RoundTripper {
		guarded := isolatedPhaseGuardedRoundTripper{
			next: next, target: target, clusterUID: clusterUID,
			credentialIdentity: credentialIdentity, credentialVersion: credentialVersion,
		}
		return queryNeutralTimeoutRoundTripper{next: guarded, timeout: requestTimeout}
	})
	return copyOfConfig, nil
}

type isolatedPhaseGuardedRoundTripper struct {
	next               http.RoundTripper
	target             sealedPhaseTarget
	clusterUID         string
	credentialIdentity string
	credentialVersion  string
}

func (transport isolatedPhaseGuardedRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	if request == nil || transport.next == nil || transport.target == nil {
		return nil, errors.New("isolated phase transport is incomplete")
	}
	if !isKubernetesMutationMethod(request.Method) {
		return transport.next.RoundTrip(request)
	}
	binding, ok := request.Context().Value(isolatedPhaseRequestContextKey{}).(isolatedPhaseRequestBinding)
	if !ok {
		return nil, errors.New("isolated phase mutation has no private request binding")
	}
	if err := transport.target.Verify(
		request.Context(), transport.clusterUID, transport.credentialIdentity, transport.credentialVersion,
	); err != nil {
		return nil, fmt.Errorf("isolated phase target changed: %w", err)
	}
	switch binding.mode {
	case isolatedPhaseRequestDryRun:
		body, err := authorizeIsolatedPhaseDryRun(request, binding)
		if err != nil {
			return nil, errors.New("isolated phase dry-run binding cannot authorize a live mutation")
		}
		defer zeroBytes(body)
	case isolatedPhaseRequestExecute:
		if len(request.URL.Query()["dryRun"]) != 0 || binding.guard == nil ||
			(binding.check.Phase != PhaseBeforeCRDResourceMutation && binding.check.Phase != PhaseBeforeSecretResourceMutation) {
			return nil, errors.New("isolated phase execution binding is invalid")
		}
		if err := binding.guard.Check(request.Context(), binding.check); err != nil {
			return nil, fmt.Errorf("isolated phase claim fence rejected mutation: %w", err)
		}
		policy, _ := request.Context().Value(helmMutationTransportPolicyContextKey{}).(*helmMutationTransportPolicy)
		if policy == nil {
			return nil, errHelmMutationTransportDenied
		}
		mutation, err := policy.authorize(request)
		if err != nil {
			return nil, errHelmMutationTransportDenied
		}
		defer zeroBytes(mutation.body)
		response, roundTripErr := transport.next.RoundTrip(request)
		return policy.complete(mutation, response, roundTripErr)
	default:
		return nil, errors.New("isolated phase request mode is invalid")
	}
	return transport.next.RoundTrip(request)
}

func authorizeIsolatedPhaseDryRun(request *http.Request, binding isolatedPhaseRequestBinding) ([]byte, error) {
	target := binding.dryRunTarget
	if request == nil || request.URL == nil || target == nil || target.storage || target.name == "" ||
		binding.dryRunVerb == "" || kubernetesMutationVerb(request.Method) != binding.dryRunVerb ||
		len(request.TransferEncoding) != 0 || request.Header.Get("Content-Encoding") != "" ||
		request.URL.RawPath != "" || strings.Contains(request.URL.EscapedPath(), "%") {
		return nil, errHelmMutationTransportDenied
	}
	route, err := parseKubernetesMutationRoute(request.URL.EscapedPath())
	if err != nil || route.group != target.group || route.version != target.version || route.resource != target.resource ||
		route.namespace != target.namespace ||
		(binding.dryRunVerb == "create" && !route.collection) ||
		(binding.dryRunVerb != "create" && (route.collection || route.name != target.name)) {
		return nil, errHelmMutationTransportDenied
	}
	wantQuery := ""
	switch target.phase {
	case helmMutationTargetPhaseCRD:
		if binding.dryRunVerb != "patch" {
			return nil, errHelmMutationTransportDenied
		}
		wantQuery = "dryRun=All&fieldManager=" + crdPhaseFieldManager + "&fieldValidation=Strict&force=false"
	case helmMutationTargetPhaseSecret:
		if binding.dryRunVerb != "create" && binding.dryRunVerb != "update" {
			return nil, errHelmMutationTransportDenied
		}
		wantQuery = "dryRun=All&fieldManager=" + secretMaterializationFieldManager + "&fieldValidation=Strict"
	default:
		return nil, errHelmMutationTransportDenied
	}
	if request.URL.RawQuery != wantQuery {
		return nil, errHelmMutationTransportDenied
	}
	body, envelope, err := readIsolatedPhaseDryRunBody(request, target.phase, binding.dryRunVerb)
	if err != nil || envelope.apiVersion != targetAPIVersion(target) || envelope.kind != target.kind ||
		envelope.name != target.name || envelope.namespace != target.namespace || envelope.generateName != "" {
		zeroBytes(body)
		return nil, errHelmMutationTransportDenied
	}
	if binding.dryRunVerb == "create" {
		if envelope.uid != "" || envelope.resourceVersion != "" {
			zeroBytes(body)
			return nil, errHelmMutationTransportDenied
		}
	} else if binding.dryRunVerb == "update" &&
		(target.uid == "" || target.resourceVersion == "" || envelope.uid != target.uid || envelope.resourceVersion != target.resourceVersion) {
		zeroBytes(body)
		return nil, errHelmMutationTransportDenied
	}
	setHelmMutationRequestBody(request, body)
	return body, nil
}

func readIsolatedPhaseDryRunBody(
	request *http.Request,
	phase, verb string,
) ([]byte, helmMutationObjectEnvelope, error) {
	if request == nil || request.Body == nil || request.ContentLength < 0 ||
		request.ContentLength > maximumHelmMutationTransportBodyBytes {
		return nil, helmMutationObjectEnvelope{}, errHelmMutationTransportDenied
	}
	contentType := strings.TrimSpace(strings.Split(request.Header.Get("Content-Type"), ";")[0])
	if phase == helmMutationTargetPhaseCRD {
		if verb != "patch" || contentType != "application/apply-patch+yaml" {
			return nil, helmMutationObjectEnvelope{}, errHelmMutationTransportDenied
		}
	} else if phase != helmMutationTargetPhaseSecret || contentType != "application/json" {
		return nil, helmMutationObjectEnvelope{}, errHelmMutationTransportDenied
	}
	body, err := io.ReadAll(io.LimitReader(request.Body, maximumHelmMutationTransportBodyBytes+1))
	_ = request.Body.Close()
	if err != nil || len(body) == 0 || len(body) > maximumHelmMutationTransportBodyBytes ||
		request.ContentLength != int64(len(body)) || rejectDuplicateJSONKeysBounded(body, 64, 200_000) != nil {
		zeroBytes(body)
		return nil, helmMutationObjectEnvelope{}, errHelmMutationTransportDenied
	}
	envelope, err := decodeHelmMutationObjectEnvelope(body)
	if err != nil {
		zeroBytes(body)
		return nil, helmMutationObjectEnvelope{}, errHelmMutationTransportDenied
	}
	return body, envelope, nil
}
