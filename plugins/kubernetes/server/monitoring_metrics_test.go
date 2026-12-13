package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	metrics "k8s.io/metrics/pkg/client/clientset/versioned"
)

func TestMonitorMetricsZeroIsDifferentFromMissing(t *testing.T) {
	now := time.Now()
	cpu, memory := monitorMetricsUsage(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("0"), corev1.ResourceMemory: resource.MustParse("0")})
	if cpu == nil || memory == nil || *cpu != 0 || *memory != 0 {
		t.Fatal("valid zero samples must remain present")
	}
	status := monitorSampleMetricsStatus(now, metav1.NewTime(now), metav1.Duration{Duration: 15 * time.Second}, cpu, memory)
	if status.State != "ready" {
		t.Fatalf("zero sample status = %s", status.State)
	}
	cpu, memory = monitorMetricsUsage(nil)
	status = monitorSampleMetricsStatus(now, metav1.NewTime(now), metav1.Duration{}, cpu, memory)
	if cpu != nil || memory != nil || status.State != "no_sample" || status.SampledAt != "" {
		t.Fatal("missing metrics must be null and have no invented sample time")
	}
	encoded, err := json.Marshal(podContainerMonitorItem{CPUUsedMilli: cpu, MemoryUsedBytes: memory, MetricsStatus: status})
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil || decoded["cpuUsedMilli"] != nil || decoded["memoryUsedBytes"] != nil {
		t.Fatalf("missing sample JSON = %s, err = %v", encoded, err)
	}
}

func TestMonitorMetricsAbsenceRequiresDiscoveryEvidence(t *testing.T) {
	resourceKind := schema.GroupResource{Group: "metrics.k8s.io", Resource: "pods"}
	for _, tc := range []struct {
		name          string
		queryErr      error
		discoveryCode int
		want          string
		wantDiscovery bool
	}{
		{"pod has no sample", apierrors.NewNotFound(resourceKind, "new-pod"), 200, "no_sample", true},
		{"API group absent", apierrors.NewNotFound(resourceKind, "new-pod"), 404, "not_provided", true},
		{"discovery permission denied", apierrors.NewNotFound(resourceKind, "new-pod"), 403, "unknown", true},
		{"discovery unavailable", apierrors.NewNotFound(resourceKind, "new-pod"), 503, "unknown", true},
		{"user lacks pod metrics permission", apierrors.NewForbidden(resourceKind, "pod", nil), 404, "forbidden", false},
		{"identity expired", apierrors.NewUnauthorized("expired"), 404, "connection_error", false},
		{"provider unavailable", apierrors.NewServiceUnavailable("provider"), 404, "unavailable", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requested := false
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requested = true
				if r.URL.Path != "/apis/metrics.k8s.io/v1beta1" {
					t.Errorf("unexpected probe path: %s", r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.discoveryCode)
				if tc.discoveryCode == 200 {
					_, _ = w.Write([]byte(`{"kind":"APIResourceList","apiVersion":"v1","groupVersion":"metrics.k8s.io/v1beta1","resources":[{"name":"pods","namespaced":true,"kind":"PodMetrics","verbs":["get","list"]}]}`))
				} else {
					_ = json.NewEncoder(w).Encode(metav1.Status{TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}, Status: "Failure", Code: int32(tc.discoveryCode), Reason: metav1.StatusReason(http.StatusText(tc.discoveryCode))})
				}
			}))
			defer server.Close()
			client, err := metrics.NewForConfig(&rest.Config{Host: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			status := monitorMetricsQueryError(context.Background(), client, tc.queryErr, time.Now())
			if status.State != tc.want || requested != tc.wantDiscovery {
				t.Fatalf("state = %s, discovery = %v; want %s/%v", status.State, requested, tc.want, tc.wantDiscovery)
			}
		})
	}
}

func TestMonitorMetricsAggregatesActualSampleAgeAndPartialCoverage(t *testing.T) {
	now := time.Date(2026, 10, 6, 6, 0, 0, 0, time.UTC)
	cpu, memory := int64(100), int64(128)
	window := metav1.Duration{Duration: 15 * time.Second}
	ready := monitorSampleMetricsStatus(now, metav1.NewTime(now.Add(-15*time.Second)), window, &cpu, &memory)
	old := monitorSampleMetricsStatus(now, metav1.NewTime(now.Add(-5*time.Minute)), window, &cpu, &memory)
	missing := monitorSampleMetricsStatus(now, metav1.Time{}, window, nil, nil)
	if old.State != "stale" {
		t.Fatalf("old sample state = %s", old.State)
	}
	aggregated := monitorAggregateMetricsStatus([]monitorMetricsStatus{ready, old}, ready, now)
	if aggregated.State != "stale" || aggregated.SampledAt != old.SampledAt || aggregated.SampledAt == aggregated.FetchedAt {
		t.Fatalf("aggregation must retain oldest sample timestamp: %#v", aggregated)
	}
	aggregated = monitorAggregateMetricsStatus([]monitorMetricsStatus{ready, missing}, ready, now)
	if aggregated.State != "partial" || aggregated.Coverage.Expected != 2 || aggregated.Coverage.Available != 1 {
		t.Fatalf("partial coverage = %#v", aggregated)
	}
	partialField := monitorSampleMetricsStatus(now, metav1.NewTime(now), window, &cpu, nil)
	if partialField.State != "partial" || partialField.Coverage.Available != 1 {
		t.Fatalf("one missing metric must keep the valid field: %#v", partialField)
	}
}

func TestPodMonitorMetricsPartialTotalsDoNotInventPercentages(t *testing.T) {
	now := time.Now()
	pod := &corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}, {Name: "worker"}}}}
	for index := range pod.Spec.Containers {
		pod.Spec.Containers[index].Resources.Requests = corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m")}
		pod.Spec.Containers[index].Resources.Limits = corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("200m")}
	}
	sample := &metricsv1beta1.PodMetrics{Timestamp: metav1.NewTime(now), Containers: []metricsv1beta1.ContainerMetrics{{Name: "app", Usage: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("150m"), corev1.ResourceMemory: resource.MustParse("0")}}}}
	fallback := newMonitorMetricsStatus("no_sample", "METRICS_SAMPLE_MISSING", "", now)
	containers, status := podMonitorContainers(pod, sample, fallback, now)
	cpu, memory, cpuRequest, _, cpuLimit, _ := podMonitorResourceTotals(containers)
	if status.State != "partial" || status.Coverage.Available != 1 || cpu == nil || *cpu != 150 || memory == nil || *memory != 0 || containers[1].CPUUsedMilli != nil {
		t.Fatalf("partial total/state incorrect: %#v / %#v", status, containers)
	}
	requestPercent, limitPercent := podMonitorPercentages(containers, true, cpu, cpuRequest, cpuLimit)
	if requestPercent != nil || limitPercent != nil {
		t.Fatal("partial usage must not become a percentage of complete Pod requests/limits")
	}
	requestPercent, limitPercent = podMonitorPercentages(containers[:1], true, cpu, 100, 200)
	if requestPercent == nil || *requestPercent != 150 || limitPercent == nil || *limitPercent != 75 {
		t.Fatal("complete percentages must preserve usage over request, without clamping")
	}
}

func TestPodMonitorMetricsRejectsPreviousPodAndDeniedQueries(t *testing.T) {
	now := time.Now()
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: "prod", UID: "new", CreationTimestamp: metav1.NewTime(now.Add(-time.Minute))}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}}}
	sample := &metricsv1beta1.PodMetrics{ObjectMeta: metav1.ObjectMeta{UID: "old"}, Timestamp: metav1.NewTime(now), Containers: []metricsv1beta1.ContainerMetrics{{Name: "app", Usage: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("1Mi")}}}}
	fallback := newMonitorMetricsStatus("no_sample", "METRICS_SAMPLE_MISSING", "", now)
	containers, status := podMonitorContainers(pod, sample, fallback, now)
	if status.State != "no_sample" || containers[0].CPUUsedMilli != nil {
		t.Fatal("old Pod UID sample attributed to new Pod")
	}
	sample.UID = ""
	sample.Timestamp = metav1.NewTime(now.Add(-2 * time.Minute))
	containers, status = podMonitorContainers(pod, sample, fallback, now)
	if status.State != "no_sample" || containers[0].CPUUsedMilli != nil {
		t.Fatal("sample older than Pod creation attributed to recreated Pod")
	}
	sample.Timestamp = metav1.NewTime(now)
	denied := newMonitorMetricsStatus("forbidden", "METRICS_FORBIDDEN", "", now)
	containers, status = podMonitorContainers(pod, sample, denied, now)
	if status.State != "forbidden" || containers[0].CPUUsedMilli != nil || containers[0].MetricsStatus.State != "forbidden" {
		t.Fatal("failed authorization must not retain a previous sample")
	}
}

func TestWorkloadMonitorMetricsCoverageAndContainerScope(t *testing.T) {
	now := time.Now()
	pods := &corev1.PodList{Items: []corev1.Pod{{ObjectMeta: metav1.ObjectMeta{Name: "sampled", Namespace: "prod"}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}}}, {ObjectMeta: metav1.ObjectMeta{Name: "waiting", Namespace: "prod"}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}}}}}
	samples := map[string]metricsv1beta1.PodMetrics{"sampled": {Timestamp: metav1.NewTime(now), Containers: []metricsv1beta1.ContainerMetrics{{Name: "app", Usage: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("0"), corev1.ResourceMemory: resource.MustParse("0")}}, {Name: "debug", Usage: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("1Mi")}}}}}
	fallback := newMonitorMetricsStatus("no_sample", "METRICS_SAMPLE_MISSING", "", now)
	overview, status := workloadPodOverview(pods, samples, fallback, now)
	if status.State != "partial" || status.Coverage.Expected != 2 || status.Coverage.Available != 1 {
		t.Fatalf("workload coverage = %#v", status)
	}
	encoded, err := json.Marshal(overview)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Items []struct {
			Name string `json:"name"`
			CPU  *int64 `json:"cpuUsedMilli"`
		} `json:"items"`
	}
	if err := json.Unmarshal(encoded, &result); err != nil {
		t.Fatal(err)
	}
	if result.Items[0].Name != "sampled" || result.Items[0].CPU == nil || *result.Items[0].CPU != 0 || result.Items[1].CPU != nil {
		t.Fatalf("sort must retain real zero before missing; regular-container scope must agree with Pod details: %s", encoded)
	}
}
