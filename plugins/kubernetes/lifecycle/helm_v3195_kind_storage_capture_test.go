//go:build kind

// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package lifecycle

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/ydcloud-dy/opshub/plugins/kubernetes/capability"
)

// TestKindHelmV3195SDKStorageWireCapture runs the real SDK action, Helm
// Secret driver, guarded transport and Kubernetes API server. Diagnostics are
// hashes, lengths and JSON key sets only; raw release data is never logged.
func TestKindHelmV3195SDKStorageWireCapture(t *testing.T) {
	kubeconfig := os.Getenv("KUBECONFIG")
	if kubeconfig == "" {
		t.Fatal("KUBECONFIG is required")
	}
	rawConfig, err := clientcmd.LoadFromFile(kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	if rawConfig.CurrentContext != "kind-opshub-capability-ci" {
		t.Fatalf("refusing capture against non-kind context %q", rawConfig.CurrentContext)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	configuration, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewForConfig(configuration)
	if err != nil {
		t.Fatal(err)
	}
	planner, err := NewKubernetesPreflightRuntime(configuration)
	if err != nil {
		t.Fatal(err)
	}
	namespace := "opshub-storage-capture-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if _, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: namespace},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), time.Minute)
		defer cleanupCancel()
		_ = client.CoreV1().Namespaces().Delete(cleanupCtx, namespace, metav1.DeleteOptions{})
	})

	capture := &helmV3195KindStorageCapture{}
	transportGuard := &kindMutationGuard{clusterUID: "kind-opshub-capability-ci"}
	lifecycle := HelmLifecycle{
		Factory: GuardedHelmConfigurationFactory{
			Resolver: helmV3195CapturingKindResolver{kubeconfig: kubeconfig, capture: capture},
			Guard:    transportGuard,
		},
		Runtime: SDKHelmActionRuntime{}, Guard: &kindExecutionGuard{clusterUID: transportGuard.clusterUID},
	}
	request := HelmMutationRequest{
		Command: HelmInstall, Action: capability.ActionInstallationInstall,
		ClusterUID: transportGuard.clusterUID, InstallationUID: "01KINDSTORAGECAPTURE000000", OperationUID: "01KINDSTORAGECAPTUREOP0000",
		ExecutorCredentialIdentity: contextConfigIdentity(t, kubeconfig), ExecutorCredentialVersion: "kind-admin-v1",
		OwnershipEpoch: 1, ReleaseName: "storage-capture", Namespace: namespace, Timeout: 60 * time.Second,
		ChartArchive: archiveChartDirectory(t, "../testdata/charts/deterministic-v1"),
		Values: map[string]interface{}{
			"message": "release-v1", "persistence": map[string]interface{}{"enabled": true, "size": "16Mi"},
		},
	}
	request.ApprovedBundle = renderApprovedBundle(t, request, 1, false)
	prepareKindHelmMutation(t, ctx, planner, &request, CurrentHelmReleaseEvidence{})
	_, executeErr := lifecycle.Execute(ctx, request)
	requestBody, responseBody, reached := capture.snapshot()
	defer zeroBytes(requestBody)
	defer zeroBytes(responseBody)
	if executeErr != nil {
		t.Fatalf("real SDK install failed: %v; upstreamReached=%t request={%s} response={%s} policy={%s}",
			executeErr, reached, helmV3195SanitizedReleaseSummary(requestBody),
			helmV3195SanitizedReleaseSummary(responseBody),
			helmV3195StoragePolicyDiagnostic(t, request, requestBody, responseBody))
	}
	if !reached || len(requestBody) == 0 || len(responseBody) == 0 {
		t.Fatal("real SDK storage POST was not captured")
	}
}

type helmV3195CapturingKindResolver struct {
	kubeconfig string
	capture    *helmV3195KindStorageCapture
}

func (resolver helmV3195CapturingKindResolver) Resolve(
	_ context.Context,
	_, _ string,
	credentialVersion string,
) (genericclioptions.RESTClientGetter, string, error) {
	flags := genericclioptions.NewConfigFlags(false)
	flags.KubeConfig = &resolver.kubeconfig
	return &helmV3195CapturingRESTGetter{RESTClientGetter: flags, capture: resolver.capture}, credentialVersion, nil
}

type helmV3195CapturingRESTGetter struct {
	genericclioptions.RESTClientGetter
	capture *helmV3195KindStorageCapture
}

func (getter *helmV3195CapturingRESTGetter) ToRESTConfig() (*rest.Config, error) {
	configuration, err := getter.RESTClientGetter.ToRESTConfig()
	if err != nil {
		return nil, err
	}
	configuration = rest.CopyConfig(configuration)
	configuration.Wrap(func(next http.RoundTripper) http.RoundTripper {
		return &helmV3195KindStorageCaptureRoundTripper{next: next, capture: getter.capture}
	})
	return configuration, nil
}

type helmV3195KindStorageCapture struct {
	mu           sync.Mutex
	requestBody  []byte
	responseBody []byte
	reached      bool
}

func (capture *helmV3195KindStorageCapture) snapshot() ([]byte, []byte, bool) {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	return append([]byte(nil), capture.requestBody...), append([]byte(nil), capture.responseBody...), capture.reached
}

type helmV3195KindStorageCaptureRoundTripper struct {
	next    http.RoundTripper
	capture *helmV3195KindStorageCapture
}

func (transport *helmV3195KindStorageCaptureRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	storageCreate := request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/secrets") && request.URL.RawQuery == ""
	if !storageCreate {
		return transport.next.RoundTrip(request)
	}
	body, err := io.ReadAll(request.Body)
	if err != nil {
		return nil, err
	}
	request.Body = io.NopCloser(bytes.NewReader(body))
	transport.capture.mu.Lock()
	zeroBytes(transport.capture.requestBody)
	transport.capture.requestBody = append(transport.capture.requestBody[:0], body...)
	transport.capture.reached = true
	transport.capture.mu.Unlock()
	response, roundTripErr := transport.next.RoundTrip(request)
	zeroBytes(body)
	if roundTripErr != nil || response == nil || response.Body == nil {
		return response, roundTripErr
	}
	responseBody, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil {
		zeroBytes(responseBody)
		return nil, err
	}
	// The outer guarded transport still owns and validates the response after
	// this capture layer returns. Give it an independent buffer before wiping
	// the bytes acquired by this test transport.
	restoredResponseBody := append([]byte(nil), responseBody...)
	response.Body = io.NopCloser(bytes.NewReader(restoredResponseBody))
	response.ContentLength = int64(len(restoredResponseBody))
	transport.capture.mu.Lock()
	zeroBytes(transport.capture.responseBody)
	transport.capture.responseBody = append(transport.capture.responseBody[:0], responseBody...)
	transport.capture.mu.Unlock()
	zeroBytes(responseBody)
	return response, nil
}

func helmV3195StoragePolicyDiagnostic(
	t *testing.T,
	request HelmMutationRequest,
	requestBody, responseBody []byte,
) string {
	t.Helper()
	policy, err := buildHelmMutationTransportPolicy(request)
	if err != nil {
		return "build=denied"
	}
	secretName := "sh.helm.release.v1." + request.ReleaseName + ".v1"
	target := policy.targets[helmTransportTargetKey("", "v1", "secrets", request.Namespace, secretName, helmMutationTargetPhaseHelm)]
	requestStatus, requestManifest, requestImmutable, requestErr := validateHelmStorageMutationEnvelope(
		requestBody, target, request.ReleaseName, "create", false,
	)
	responseStatus, responseManifest, responseImmutable, responseErr := validateHelmStorageMutationEnvelope(
		responseBody, target, request.ReleaseName, "create", true,
	)
	allowed := make([]string, 0, len(target.storageDigests["create\x00pending-install"]))
	for digest := range target.storageDigests["create\x00pending-install"] {
		allowed = append(allowed, strings.ReplaceAll(digest, "\x00", "/"))
	}
	sort.Strings(allowed)
	return fmt.Sprintf("request=%v:%s/%s/%s response=%v:%s/%s/%s allowed=%v",
		requestErr, requestStatus, requestManifest, requestImmutable,
		responseErr, responseStatus, responseManifest, responseImmutable, allowed)
}

func helmV3195SanitizedReleaseSummary(body []byte) string {
	if len(body) == 0 {
		return "empty"
	}
	var document map[string]json.RawMessage
	if json.Unmarshal(body, &document) != nil {
		return "outer=unparseable"
	}
	var metadata map[string]json.RawMessage
	_ = json.Unmarshal(document["metadata"], &metadata)
	var labels map[string]string
	_ = json.Unmarshal(metadata["labels"], &labels)
	releaseJSON, err := helmV3195DecodeStorageReleaseJSON(document["data"])
	if err != nil {
		return fmt.Sprintf("outer=%v metadata=%v labels=%v release=unparseable", helmV3195SortedRawKeys(document), helmV3195SortedRawKeys(metadata), helmV3195SortedStringKeys(labels))
	}
	defer zeroBytes(releaseJSON)
	var record map[string]json.RawMessage
	if json.Unmarshal(releaseJSON, &record) != nil {
		return "release=unparseable"
	}
	var info map[string]json.RawMessage
	_ = json.Unmarshal(record["info"], &info)
	var status string
	_ = json.Unmarshal(info["status"], &status)
	chartDigest, chartLength := helmV3195RawDigest(record["chart"])
	configDigest, configLength := helmV3195RawDigest(record["config"])
	notesDigest, notesLength := helmV3195RawDigest(info["notes"])
	hooksDigest, hooksLength := helmV3195RawDigest(record["hooks"])
	manifestDigest, manifestLength := helmV3195RawDigest(record["manifest"])
	return fmt.Sprintf("outer=%v metadata=%v labels=%v release=%v info=%v status=%s chart=%d:%s config=%d:%s notes=%d:%s hooks=%d:%s manifest=%d:%s",
		helmV3195SortedRawKeys(document), helmV3195SortedRawKeys(metadata), helmV3195SortedStringKeys(labels),
		helmV3195SortedRawKeys(record), helmV3195SortedRawKeys(info), status,
		chartLength, chartDigest, configLength, configDigest, notesLength, notesDigest,
		hooksLength, hooksDigest, manifestLength, manifestDigest)
}

func helmV3195RawDigest(raw []byte) (string, int) {
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), len(raw)
}
