package server

import "testing"

func TestShouldLoadCurrentPrometheusBinding(t *testing.T) {
	if !shouldLoadCurrentPrometheusBinding(nil) {
		t.Fatal("nil binding should load current Prometheus binding")
	}
	if !shouldLoadCurrentPrometheusBinding(&prometheusBindingConfig{}) {
		t.Fatal("unbound binding should load current Prometheus binding")
	}
	if shouldLoadCurrentPrometheusBinding(&prometheusBindingConfig{Bound: true}) {
		t.Fatal("bound binding should not load current Prometheus binding")
	}
}
