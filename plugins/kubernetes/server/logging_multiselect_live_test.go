package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func TestLoggingMultiSelectionLiveLoki(t *testing.T) {
	endpoint := os.Getenv("OPSHUB_TEST_LOKI_URL")
	if endpoint == "" {
		t.Skip("OPSHUB_TEST_LOKI_URL is not set")
	}
	if !strings.HasPrefix(endpoint, "http://127.0.0.1:") {
		t.Fatal("live fixture requires a loopback disposable Loki")
	}
	start := time.Now().UTC().Add(-5 * time.Second).Truncate(time.Millisecond)
	end := start.Add(time.Second)
	namespace := "opshub-multi-test-" + strconv.FormatInt(start.UnixNano(), 10)
	streams := []any{}
	add := func(ns, cluster, pod, container, workload string, messages ...string) {
		values := [][]string{}
		for i, message := range messages {
			values = append(values, []string{strconv.FormatInt(start.Add(time.Duration(i/2)*time.Millisecond).UnixNano(), 10), message})
		}
		streams = append(streams, map[string]any{"stream": map[string]string{"namespace": ns, "cluster": cluster, "pod": pod, "container": container, "workload": workload, "workload_kind": "Deployment", "stream": strconv.Itoa(len(streams))}, "values": values})
	}
	add(namespace, "one", "api.v1", "app", "alpha", "same occurrence")
	add(namespace, "one", "api.v1", "app", "alpha", "same occurrence")
	add(namespace, "one", "api.v1", "sidecar", "alpha", "sidecar log")
	add(namespace, "one", "api-2", "app", "beta", "other pod", "other pod later", "last log")
	add(namespace, "one", "apiXv1", "app", "unselected", "regex must be literal")
	add(namespace, "two", "api.v1", "app", "alpha", "wrong cluster")
	add(namespace+"-other", "one", "api.v1", "app", "alpha", "wrong namespace")
	payload, _ := json.Marshal(map[string]any{"streams": streams})
	response, err := http.Post(endpoint+"/loki/api/v1/push", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("push %d: %s", response.StatusCode, body)
	}
	h, cfg := loggingExplorerTestBackend(t, func(w http.ResponseWriter, r *http.Request) {
		upstream, err := http.Get(endpoint + "/loki/api/v1/query_range?" + r.URL.RawQuery)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		defer upstream.Body.Close()
		w.WriteHeader(upstream.StatusCode)
		_, _ = io.Copy(w, upstream.Body)
	})
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/deployments/") {
			fmt.Fprint(w, `{"apiVersion":"apps/v1","kind":"Deployment","spec":{"selector":{"matchLabels":{"app":"test"}}}}`)
			return
		}
		fmt.Fprint(w, `{"apiVersion":"v1","kind":"Pod","spec":{"containers":[{"name":"app"},{"name":"sidecar"}]}}`)
	}))
	defer api.Close()
	client, err := kubernetes.NewForConfig(&rest.Config{Host: api.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(context.Background(), loggingAccessContextKey{}, &loggingAccessScope{Namespaces: []string{namespace}, actor: client})
	cfg.DataScope = loggingDataScope{Mode: "shared", ClusterLabel: "cluster", ClusterValue: "one"}
	cfg.LabelCompatibility = map[string]bool{"namespace": true, "pod": true, "container": true, "workload": true, "workload_kind": true}
	for _, tc := range []struct {
		name string
		req  loggingContextQueryRequest
		want []string
	}{
		{"pods", loggingContextQueryRequest{Scope: "pod", Pods: []string{"api.v1", "api-2", "api.v1"}}, []string{"same occurrence", "same occurrence", "sidecar log", "other pod", "other pod later", "last log"}},
		{"containers", loggingContextQueryRequest{Scope: "container", Pods: []string{"api.v1"}, Containers: []string{"sidecar", "app"}}, []string{"same occurrence", "same occurrence", "sidecar log"}},
		{"workloads", loggingContextQueryRequest{Scope: "workload", WorkloadKind: "Deployment", WorkloadNames: []string{"beta", "alpha"}}, []string{"same occurrence", "same occurrence", "sidecar log", "other pod", "other pod later", "last log"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.req.Namespace = namespace
			plan, err := h.buildLoggingContextQuery(ctx, client, cfg, tc.req)
			if err != nil {
				t.Fatal(err)
			}
			sort.Strings(tc.want)
			for _, direction := range []string{"forward", "backward"} {
				t.Run(direction, func(t *testing.T) {
					got := []string{}
					cursor := ""
					previous := ""
					for pageNumber := 0; ; pageNumber++ {
						if pageNumber > 10 {
							t.Fatal("pagination did not finish")
						}
						page, err := h.executeLoggingContextPage(ctx, 20, 77, cfg, plan, start, end, 2, direction, cursor)
						if err != nil {
							t.Fatal(err)
						}
						if len(page.Lines) > 2 {
							t.Fatal("global page limit exceeded")
						}
						for _, line := range page.Lines {
							if previous != "" && ((direction == "forward" && line.UnixNano < previous) || (direction == "backward" && line.UnixNano > previous)) {
								t.Fatal("merged result is not globally ordered")
							}
							previous = line.UnixNano
							got = append(got, line.Message)
							if line.Pod == "" || line.Container == "" || line.Labels["cluster"] != "one" {
								t.Fatalf("lost source/isolation: %+v", line)
							}
						}
						cursor = page.NextCursor
						if cursor == "" {
							break
						}
					}
					sort.Strings(got)
					if !reflect.DeepEqual(got, tc.want) {
						t.Fatalf("lost/duplicated occurrences: got=%v want=%v", got, tc.want)
					}
				})
			}
		})
	}
}
