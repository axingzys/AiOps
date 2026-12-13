// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	authenticationv1 "k8s.io/api/authentication/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

func TestConfiguredCapabilityReadOnlyExecutorPinsIdentityAndBlocksCredentialAPIs(t *testing.T) {
	const clusterUID = "kind-cluster-uid"
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		if request.Header.Get("Authorization") != "Bearer observer-token" {
			t.Error("observer bearer token was not bound")
		}
		if request.Method != http.MethodGet || request.URL.Path != "/api/v1/namespaces/kube-system" {
			t.Errorf("unexpected upstream request: %s %s", request.Method, request.URL.Path)
		}
		response.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(response, `{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"kube-system","uid":"`+clusterUID+`"}}`)
	}))
	defer server.Close()

	registryPath := writeCapabilityReadOnlyTestRegistry(t, server, capabilityReadOnlyTestAuth())
	resolver := NewConfiguredCapabilityReadOnlyExecutorResolver(registryPath)
	executor, err := resolver.ResolveCapabilityReadOnlyExecutor(context.Background(), 20)
	if err != nil {
		t.Fatalf("resolve configured observer: %v", err)
	}
	if executor.ClusterUID != clusterUID || executor.Executor.Ref != "kubeconfig://capability-observer/kind" || executor.Executor.CredentialVersion != "cred-v7" {
		t.Fatalf("executor identity is not version-pinned: %+v", executor)
	}
	if executor.Kubernetes == nil || executor.APIRegistration == nil || executor.Metrics == nil || executor.Dynamic == nil {
		t.Fatal("configured observer did not bind every read-only client family")
	}
	namespace, err := executor.Kubernetes.CoreV1().Namespaces().Get(context.Background(), "kube-system", metav1.GetOptions{})
	if err != nil || string(namespace.UID) != clusterUID {
		t.Fatalf("read-only GET failed: namespace=%+v err=%v", namespace, err)
	}
	beforeBlockedCalls := requests.Load()
	if _, err := executor.Kubernetes.CoreV1().Secrets("default").Get(context.Background(), "forbidden", metav1.GetOptions{}); err == nil {
		t.Fatal("Kubernetes Secret GET escaped the capability observer transport")
	}
	if _, err := executor.Kubernetes.CoreV1().ServiceAccounts("default").CreateToken(
		context.Background(), "observer", &authenticationv1.TokenRequest{}, metav1.CreateOptions{},
	); err == nil {
		t.Fatal("ServiceAccount TokenRequest escaped the capability observer transport")
	}
	if requests.Load() != beforeBlockedCalls {
		t.Fatalf("blocked credential requests reached Kubernetes: before=%d after=%d", beforeBlockedCalls, requests.Load())
	}
}

func TestConfiguredCapabilityReadOnlyExecutorRejectsDynamicOrImpersonatedCredentials(t *testing.T) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	tests := []struct {
		name   string
		mutate func(*clientcmdapi.AuthInfo)
	}{
		{name: "exec", mutate: func(info *clientcmdapi.AuthInfo) {
			info.Token = ""
			info.Exec = &clientcmdapi.ExecConfig{Command: "credential-helper"}
		}},
		{name: "token file", mutate: func(info *clientcmdapi.AuthInfo) {
			info.Token = ""
			info.TokenFile = "/var/run/secrets/token"
		}},
		{name: "impersonation", mutate: func(info *clientcmdapi.AuthInfo) {
			info.Impersonate = "cluster-admin"
		}},
		{name: "client certificate", mutate: func(info *clientcmdapi.AuthInfo) {
			info.ClientCertificateData = []byte("certificate")
			info.ClientKeyData = []byte("key")
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			auth := capabilityReadOnlyTestAuth()
			test.mutate(auth)
			resolver := NewConfiguredCapabilityReadOnlyExecutorResolver(writeCapabilityReadOnlyTestRegistry(t, server, auth))
			if _, err := resolver.ResolveCapabilityReadOnlyExecutor(context.Background(), 20); !errors.Is(err, ErrCapabilityReadOnlyExecutorUnavailable) {
				t.Fatalf("unsafe credential was accepted: %v", err)
			}
		})
	}
}

func TestCapabilityReadOnlyTransportRejectsWritesSecretsAndCrossOrigin(t *testing.T) {
	var calls atomic.Int32
	transport := capabilityReadOnlyRoundTripper{
		scheme: "https",
		host:   "cluster.example.test",
		next: roundTripperFunc(func(request *http.Request) (*http.Response, error) {
			calls.Add(1)
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("{}")), Request: request}, nil
		}),
	}
	allowed, _ := http.NewRequest(http.MethodGet, "https://cluster.example.test/api/v1/namespaces/kube-system", nil)
	if _, err := transport.RoundTrip(allowed); err != nil {
		t.Fatalf("allowlisted GET was blocked: %v", err)
	}
	blocked := []*http.Request{}
	for method, rawURL := range map[string]string{
		http.MethodPost:   "https://cluster.example.test/api/v1/namespaces/default/serviceaccounts/observer/token",
		http.MethodPatch:  "https://cluster.example.test/api/v1/namespaces/default/configmaps/sample",
		http.MethodGet:    "https://cluster.example.test/api/v1/namespaces/default/secrets/sample",
		http.MethodDelete: "https://cluster.example.test/api/v1/namespaces/default/pods/sample",
	} {
		request, _ := http.NewRequest(method, rawURL, nil)
		blocked = append(blocked, request)
	}
	crossOrigin, _ := http.NewRequest(http.MethodGet, "https://attacker.example.test/api/v1/nodes", nil)
	blocked = append(blocked, crossOrigin)
	for _, request := range blocked {
		if _, err := transport.RoundTrip(request); err == nil {
			t.Errorf("unsafe request was allowed: %s %s", request.Method, request.URL)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("blocked requests reached underlying transport: %d calls", calls.Load())
	}
}

func TestMissingCapabilityReadOnlyExecutorFailsClosed(t *testing.T) {
	resolver := NewConfiguredCapabilityReadOnlyExecutorResolver("")
	if _, err := resolver.ResolveCapabilityReadOnlyExecutor(context.Background(), 20); !errors.Is(err, ErrCapabilityReadOnlyExecutorUnavailable) {
		t.Fatalf("missing registry must fail closed: %v", err)
	}
}

func capabilityReadOnlyTestAuth() *clientcmdapi.AuthInfo {
	return &clientcmdapi.AuthInfo{Token: "observer-token"}
}

func writeCapabilityReadOnlyTestRegistry(t *testing.T, server *httptest.Server, auth *clientcmdapi.AuthInfo) string {
	t.Helper()
	certificatePEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	caHash := sha256.Sum256(certificatePEM)
	raw := clientcmdapi.Config{
		CurrentContext: "readonly",
		Contexts: map[string]*clientcmdapi.Context{
			"readonly": {Cluster: "target", AuthInfo: "observer"},
		},
		Clusters: map[string]*clientcmdapi.Cluster{
			"target": {Server: server.URL, CertificateAuthorityData: certificatePEM},
		},
		AuthInfos: map[string]*clientcmdapi.AuthInfo{"observer": auth},
	}
	directory := t.TempDir()
	kubeconfigPath := filepath.Join(directory, "observer.kubeconfig")
	if err := clientcmd.WriteToFile(raw, kubeconfigPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(kubeconfigPath, 0o600); err != nil {
		t.Fatal(err)
	}
	registry := capabilityReadOnlyExecutorFile{
		SchemaVersion: capabilityReadOnlyExecutorSchemaVersion,
		Executors: []capabilityReadOnlyExecutorFileEntry{{
			ClusterID: 20, ClusterUID: "kind-cluster-uid", ExecutorRef: "kubeconfig://capability-observer/kind",
			CredentialVersion: "cred-v7", KubeconfigPath: kubeconfigPath, Context: "readonly",
			APIServer: server.URL, CASHA256: hex.EncodeToString(caHash[:]),
		}},
	}
	content, err := json.Marshal(registry)
	if err != nil {
		t.Fatal(err)
	}
	registryPath := filepath.Join(directory, "registry.json")
	if err := os.WriteFile(registryPath, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return registryPath
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (function roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return function(request)
}
