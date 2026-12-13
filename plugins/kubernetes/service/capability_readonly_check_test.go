package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestCapabilityReadOnlyDeploymentProbe(t *testing.T) {
	for _, test := range []struct {
		name, uid, labels, wantError string
		proxyStatus                  int
	}{
		{"ready", "kind-cluster-uid", `{"status":"success","data":["namespace"]}`, "", 200},
		{"wrong cluster", "other-cluster", "", "UID", 200},
		{"proxy forbidden", "kind-cluster-uid", "", "services/proxy RBAC", 403},
		{"invalid Loki", "kind-cluster-uid", `{"status":"error","data":[]}`, "labels response", 200},
	} {
		t.Run(test.name, func(t *testing.T) {
			var requests []string
			upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests = append(requests, r.URL.Path)
				if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer observer-token" {
					t.Errorf("probe did not use the dedicated read-only identity")
				}
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/v1/namespaces/kube-system":
					_, _ = w.Write([]byte(`{"metadata":{"uid":"` + test.uid + `"}}`))
				case "/api/v1/namespaces/logs/services/loki:3100/proxy/ready":
					w.WriteHeader(test.proxyStatus)
					_, _ = w.Write([]byte("upstream-body-must-not-leak"))
				case "/api/v1/namespaces/logs/services/loki:3100/proxy/loki/api/v1/labels":
					_, _ = w.Write([]byte(test.labels))
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
					w.WriteHeader(http.StatusForbidden)
				}
			}))
			defer upstream.Close()
			path := writeCapabilityReadOnlyTestRegistry(t, upstream, capabilityReadOnlyTestAuth())
			editCheckRegistry(t, path, func(registry *capabilityReadOnlyExecutorFile) {
				registry.Executors[0].LokiServices = []LokiReadOnlyService{{Namespace: "logs", Name: "loki", Port: "3100"}}
			})
			count, err := CheckCapabilityReadOnlyExecutors(context.Background(), path, true, true)
			if test.wantError == "" {
				if err != nil || count != 1 || len(requests) != 3 {
					t.Fatalf("count=%d requests=%v err=%v", count, requests, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), test.wantError) || strings.Contains(err.Error(), "upstream-body-must-not-leak") {
				t.Fatalf("expected safe %q failure, got %v", test.wantError, err)
			}
		})
	}
}

func TestCapabilityReadOnlyDeploymentCheckUsesProductionCredentialValidation(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("offline validation must not contact Kubernetes")
	}))
	defer upstream.Close()
	path := writeCapabilityReadOnlyTestRegistry(t, upstream, capabilityReadOnlyTestAuth())
	if count, err := CheckCapabilityReadOnlyExecutors(context.Background(), path, false, false); err != nil || count != 1 {
		t.Fatalf("valid registry: count=%d err=%v", count, err)
	}
	if _, err := CheckCapabilityReadOnlyExecutors(context.Background(), path, false, true); err == nil {
		t.Fatal("logging accepted a registry without a Loki allowlist")
	}
	editCheckRegistry(t, path, func(registry *capabilityReadOnlyExecutorFile) {
		if err := os.Chmod(registry.Executors[0].KubeconfigPath, 0o644); err != nil {
			t.Fatal(err)
		}
	})
	if _, err := CheckCapabilityReadOnlyExecutors(context.Background(), path, false, false); err == nil {
		t.Fatal("deployment accepted world-readable credentials")
	}
	if _, err := CheckCapabilityReadOnlyExecutors(context.Background(), path+".missing", false, false); err == nil {
		t.Fatal("deployment accepted a missing registry")
	}
}

func editCheckRegistry(t *testing.T, path string, edit func(*capabilityReadOnlyExecutorFile)) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var registry capabilityReadOnlyExecutorFile
	if err := json.Unmarshal(raw, &registry); err != nil {
		t.Fatal(err)
	}
	edit(&registry)
	raw, err = json.Marshal(registry)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCapabilityReadOnlyRequiredClustersCannotBeSatisfiedByAnotherCluster(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("missing cluster coverage must fail before contacting Kubernetes")
	}))
	defer upstream.Close()
	path := writeCapabilityReadOnlyTestRegistry(t, upstream, capabilityReadOnlyTestAuth())
	editCheckRegistry(t, path, func(registry *capabilityReadOnlyExecutorFile) {
		registry.Executors[0].LokiServices = []LokiReadOnlyService{{Namespace: "logs", Name: "loki-stack", Port: "3100"}}
	})
	if _, err := CheckCapabilityReadOnlyExecutors(context.Background(), path, true, true, 20, 2); !errors.Is(err, ErrCapabilityReadOnlyExecutorNotConfigured) || !strings.Contains(err.Error(), "clusterId=2") {
		t.Fatalf("another cluster hid missing production config: %v", err)
	}
	editCheckRegistry(t, path, func(registry *capabilityReadOnlyExecutorFile) {
		production := registry.Executors[0]
		production.ClusterID, production.LokiServices = 2, nil
		registry.Executors = append(registry.Executors, production)
	})
	if _, err := CheckCapabilityReadOnlyExecutors(context.Background(), path, true, true, 20, 2); err == nil || !strings.Contains(err.Error(), "clusterId=2: logging requires") {
		t.Fatalf("another cluster hid missing production allowlist: %v", err)
	}
	editCheckRegistry(t, path, func(registry *capabilityReadOnlyExecutorFile) {
		registry.Executors[1].LokiServices = registry.Executors[0].LokiServices
	})
	if count, err := CheckCapabilityReadOnlyExecutors(context.Background(), path, false, true, 20, 2, 2); err != nil || count != 2 {
		t.Fatalf("complete cluster coverage rejected: count=%d err=%v", count, err)
	}
}
