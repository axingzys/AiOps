package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
)

func TestBulkPodMonitorMetricsNamespacesZeroAndMissing(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	sample := func(namespace string, usage corev1.ResourceList) metricsv1beta1.PodMetrics {
		return metricsv1beta1.PodMetrics{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "same"}, Timestamp: metav1.NewTime(now), Window: metav1.Duration{Duration: 15 * time.Second}, Containers: []metricsv1beta1.ContainerMetrics{{Name: "app", Usage: usage}}}
	}
	items, status := bulkPodMonitorMetrics([]metricsv1beta1.PodMetrics{
		sample("one", corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("0"), corev1.ResourceMemory: resource.MustParse("0")}),
		sample("two", corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("1Mi")}),
	}, now)
	if len(items) != 2 || items["one/same"].CPUStr != "0m" || items["one/same"].MemoryStr != "0 B" {
		t.Fatalf("namespaces or real zero lost: %#v", items)
	}
	if items["two/same"].CPU != nil || items["two/same"].CPUStr != "—" || items["two/same"].MetricsStatus.State != "partial" || status.State != "partial" {
		t.Fatalf("missing metric must remain partial and nullable: %#v, %#v", items, status)
	}
	encoded, _ := json.Marshal(items["two/same"])
	if !strings.Contains(string(encoded), `"cpu":null`) {
		t.Fatalf("missing CPU encoded as a value: %s", encoded)
	}
	empty, noSample := bulkPodMonitorMetrics(nil, now)
	if len(empty) != 0 || noSample.State != "no_sample" {
		t.Fatalf("empty successful query is not missing provider: %#v", noSample)
	}
}
