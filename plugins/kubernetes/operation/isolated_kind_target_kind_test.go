//go:build kind

// Copyright (c) 2026 DYCloud J.
// SPDX-License-Identifier: MIT

package operation

import (
	"context"
	"crypto/ed25519"
	cryptorand "crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// TestKindIsolatedWorkerTargetSeal proves the concrete gate against the real,
// disposable kind control plane supplied by CI. It never mutates Kubernetes;
// the only target call made by the gate is GET kube-system.
func TestKindIsolatedWorkerTargetSeal(t *testing.T) {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	raw, err := rules.Load()
	if err != nil {
		t.Fatalf("load kind kubeconfig: %v", err)
	}
	currentContext := raw.CurrentContext
	contextConfig := raw.Contexts[currentContext]
	if !strings.HasPrefix(currentContext, "kind-") || contextConfig == nil {
		t.Fatalf("refusing non-kind context %q", currentContext)
	}
	cluster := raw.Clusters[contextConfig.Cluster]
	authInfo := raw.AuthInfos[contextConfig.AuthInfo]
	if cluster == nil || authInfo == nil || !strings.HasPrefix(cluster.Server, "https://") || len(cluster.CertificateAuthorityData) == 0 {
		t.Fatal("kind kubeconfig is not self-contained")
	}

	minified := clientcmdapi.Config{
		CurrentContext: currentContext,
		Contexts:       map[string]*clientcmdapi.Context{currentContext: contextConfig.DeepCopy()},
		Clusters:       map[string]*clientcmdapi.Cluster{contextConfig.Cluster: cluster.DeepCopy()},
		AuthInfos:      map[string]*clientcmdapi.AuthInfo{contextConfig.AuthInfo: authInfo.DeepCopy()},
	}
	kubeconfigContent, err := clientcmd.Write(minified)
	if err != nil {
		t.Fatal(err)
	}
	restConfig, err := clientcmd.RESTConfigFromKubeConfig(kubeconfigContent)
	if err != nil {
		t.Fatal(err)
	}
	restConfig = rest.CopyConfig(restConfig)
	restConfig.Proxy = nil
	client, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		t.Fatal(err)
	}
	namespace, err := client.CoreV1().Namespaces().Get(context.Background(), "kube-system", metav1.GetOptions{})
	if err != nil || namespace.UID == "" {
		t.Fatalf("read live kind cluster UID: %v", err)
	}

	publicKey, privateKey, err := ed25519.GenerateKey(cryptorand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	caDigest := sha256.Sum256(cluster.CertificateAuthorityData)
	sealNonce := make([]byte, 32)
	if _, err := cryptorand.Read(sealNonce); err != nil {
		t.Fatal(err)
	}
	claims := IsolatedKindTargetSealClaims{
		SchemaVersion: IsolatedKindTargetSealSchema, Issuer: IsolatedKindTargetSealIssuer,
		Audience: IsolatedKindTargetSealAudience, TargetProvider: IsolatedKindTargetProvider,
		SealID: hex.EncodeToString(sealNonce), TrustedKeyID: IsolatedKindTargetTrustedKeyID(publicKey),
		WorkerID: "kind-ci-operation-worker", ClusterID: 20, ClusterUID: string(namespace.UID), APIServer: cluster.Server,
		CASHA256: hex.EncodeToString(caDigest[:]), Context: currentContext, CredentialIdentity: contextConfig.AuthInfo,
		CredentialVersion: "kind-admin-v1", CredentialSHA256: IsolatedKindTargetCredentialSHA256(restConfig),
		KubeconfigSHA256: IsolatedKindTargetKubeconfigSHA256(kubeconfigContent),
		IssuedAt:         now.Add(-time.Minute), ExpiresAt: now.Add(10 * time.Minute),
	}
	payload, err := IsolatedKindTargetSealPayload(claims)
	if err != nil {
		t.Fatal(err)
	}
	sealContent, err := json.Marshal(SignedIsolatedKindTargetSeal{
		Claims: claims, Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(privateKey, payload)),
	})
	if err != nil {
		t.Fatal(err)
	}

	directory := t.TempDir()
	writePrivate := func(name string, content []byte) string {
		t.Helper()
		path := filepath.Join(directory, name)
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	gate, err := NewIsolatedKindTargetGate(context.Background(), IsolatedKindTargetGateConfig{
		SealPath:             writePrivate("target-seal.json", sealContent),
		TrustedPublicKeyPath: writePrivate("issuer.pub", []byte(base64.StdEncoding.EncodeToString(publicKey))),
		KubeconfigPath:       writePrivate("writer.kubeconfig", kubeconfigContent),
	})
	if err != nil {
		t.Fatalf("validate live kind target: %v", err)
	}
	store := &fakeStore{}
	worker, err := NewWorker(WorkerConfig{
		Environment: WorkerEnvironmentIsolated, WorkerID: claims.WorkerID, IsolatedKindTarget: gate,
	}, store, NewExecutorRegistry(), &fakeLeaseManager{isolatedTarget: gate}, newTestSealedExecutionGuard(t, nil))
	if err != nil {
		t.Fatalf("construct sealed kind worker: %v", err)
	}
	if err := worker.PendingCycle(context.Background()); err != nil {
		t.Fatalf("sealed kind worker cycle: %v", err)
	}
	request := store.lastPendingRequest()
	if request.ClusterID == nil || *request.ClusterID != claims.ClusterID {
		t.Fatalf("worker claim was not scoped to kind target: %+v", request)
	}
	if err := gate.VerifyExecutorRESTTarget(
		context.Background(), claims.ClusterUID, claims.CredentialIdentity, claims.CredentialVersion,
		claims.KubeconfigSHA256, restConfig,
	); err != nil {
		t.Fatalf("live executor REST binding rejected: %v", err)
	}
	if err := gate.VerifyExecutorRESTTarget(
		context.Background(), "different-kind-cluster", claims.CredentialIdentity, claims.CredentialVersion,
		claims.KubeconfigSHA256, restConfig,
	); !errors.Is(err, ErrIsolatedKindTargetNotTrusted) {
		t.Fatalf("wrong durable cluster binding error = %v, want ErrIsolatedKindTargetNotTrusted", err)
	}
}
