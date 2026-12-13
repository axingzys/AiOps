package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// CheckCapabilityReadOnlyExecutors uses the production loader and restricted
// transport. It needs neither the OpsHub database nor administrator credentials.
// Errors identify the failing stage without echoing kubeconfigs or upstream bodies.
func CheckCapabilityReadOnlyExecutors(ctx context.Context, path string, probe, requireLoki bool, requiredClusterIDs ...uint64) (int, error) {
	executors, err := loadCapabilityReadOnlyExecutors(path)
	if err != nil {
		return 0, err
	}
	// Check the requested coverage before making any network request. A healthy
	// development cluster must not hide a missing production cluster.
	for _, id := range requiredClusterIDs {
		executor, ok := executors[id]
		if id == 0 || !ok {
			return 0, fmt.Errorf("clusterId=%d: %w", id, ErrCapabilityReadOnlyExecutorNotConfigured)
		}
		if requireLoki && len(executor.lokiServices) == 0 {
			return 0, fmt.Errorf("clusterId=%d: logging requires an explicit lokiServices allowlist entry", id)
		}
	}
	if requireLoki {
		found := false
		for _, executor := range executors {
			found = found || len(executor.lokiServices) > 0
		}
		if !found {
			return 0, fmt.Errorf("logging requires at least one explicit lokiServices allowlist entry")
		}
	}
	if !probe {
		return len(executors), nil
	}
	ids := make([]uint64, 0, len(executors))
	for id := range executors {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		if err := probeCapabilityReadOnlyExecutor(ctx, executors[id]); err != nil {
			return 0, fmt.Errorf("clusterId=%d: %w", id, err)
		}
	}
	return len(executors), nil
}

func probeCapabilityReadOnlyExecutor(ctx context.Context, executor CapabilityReadOnlyExecutor) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	namespace, err := executor.Kubernetes.CoreV1().Namespaces().Get(ctx, "kube-system", metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("cannot read kube-system; check API connectivity, CA, token and namespace GET permission")
	}
	if string(namespace.UID) != executor.ClusterUID {
		return fmt.Errorf("kube-system UID does not match the registered cluster")
	}
	for _, target := range executor.lokiServices {
		for _, path := range []string{"ready", "loki/api/v1/labels"} {
			var status int
			request := executor.Kubernetes.CoreV1().RESTClient().Get().Namespace(target.Namespace).
				Resource("services").Name(target.Name + ":" + target.Port).SubResource("proxy")
			for _, segment := range strings.Split(path, "/") {
				request = request.Suffix(segment)
			}
			raw, err := request.Do(ctx).StatusCode(&status).Raw()
			if err != nil || status != http.StatusOK {
				return fmt.Errorf("Loki %s/%s:%s /%s failed (HTTP %d); check Service, port and services/proxy RBAC", target.Namespace, target.Name, target.Port, path, status)
			}
			if path == "loki/api/v1/labels" {
				var response struct {
					Status string   `json:"status"`
					Data   []string `json:"data"`
				}
				if json.Unmarshal(raw, &response) != nil || response.Status != "success" || response.Data == nil {
					return fmt.Errorf("Loki %s/%s:%s returned an invalid labels response", target.Namespace, target.Name, target.Port)
				}
			}
		}
	}
	return nil
}
