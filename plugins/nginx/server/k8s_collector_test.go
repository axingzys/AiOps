package server

import (
	"testing"

	"github.com/ydcloud-dy/opshub/plugins/nginx/model"
)

func TestIngressDiagnosticLogDoesNotMatchAccessOrUnknownFormat(t *testing.T) {
	for _, line := range []string{
		"W1120 09:12:44.273501       7 controller.go:1184] Service has no active Endpoint",
		"2026/11/20 09:12:44 [error] 42#42: *181 upstream timed out",
	} {
		if !isIngressDiagnosticLog(line) {
			t.Errorf("diagnostic line was not recognized: %q", line)
		}
	}

	access := `192.0.2.10 - - [20/Nov/2026:09:12:44 +0800] "GET / HTTP/1.1" 200 123 "-" "probe" 62 0.015 [default-app-80] [] 10.0.0.1:80 123 0.015 200 request-id`
	if _, err := parseNginxLogLineForSource(access, &model.NginxSource{LogFormat: "combined"}); err != nil {
		t.Fatalf("ingress access line parsing failed: %v", err)
	}
	for _, line := range []string{access, "W1120 unknown format", `{"bad":"record"}`} {
		if isIngressDiagnosticLog(line) {
			t.Errorf("access or unknown line was ignored: %q", line)
		}
	}
}

func TestNewParseFailureSamplesDeduplicatesByStreamAndEnforcesQuota(t *testing.T) {
	existing := model.NginxParseFailureSample{FilePath: "pod-a?uid=1", LineHash: "hash"}
	sameLineNextPod := model.NginxParseFailureSample{FilePath: "pod-a?uid=2", LineHash: "hash"}
	fresh := model.NginxParseFailureSample{FilePath: "pod-a?uid=1", LineHash: "new"}
	input := []model.NginxParseFailureSample{existing, sameLineNextPod, sameLineNextPod, fresh}
	retained := []model.NginxParseFailureSample{existing}

	samples := newParseFailureSamples(input, retained, 2)
	if len(samples) != 2 || samples[0].FilePath != sameLineNextPod.FilePath || samples[1].LineHash != fresh.LineHash {
		t.Fatalf("unexpected retained samples: %+v", samples)
	}
	if samples := newParseFailureSamples(input, retained, 0); len(samples) != 0 {
		t.Fatalf("sample quota exceeded: %+v", samples)
	}
}
