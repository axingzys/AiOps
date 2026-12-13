package agentprocess

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestPreviewResultRequiresCompleteFreshRequestedMetrics(t *testing.T) {
	now := time.Now()
	zero := 0.0
	valid := Result{Complete: true, Count: 0, CollectedAt: now}
	if !valid.ValidFor(Request{}, now, 30*time.Second) {
		t.Fatal("a complete zero count is valid")
	}
	for _, test := range []struct {
		name    string
		result  Result
		request Request
	}{
		{"incomplete", Result{Count: 45, CollectedAt: now}, Request{}},
		{"negative", Result{Complete: true, Count: -1, CollectedAt: now}, Request{}},
		{"expired", Result{Complete: true, CollectedAt: now.Add(-31 * time.Second)}, Request{}},
		{"future", Result{Complete: true, CollectedAt: now.Add(time.Minute)}, Request{}},
		{"missing time", Result{Complete: true}, Request{}},
		{"missing cpu", valid, Request{IncludeCPU: true}},
		{"missing memory", valid, Request{IncludeMemory: true}},
		{"nan", Result{Complete: true, CollectedAt: now, CPUPercent: floatPointer(math.NaN())}, Request{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.result.ValidFor(test.request, now, 30*time.Second) {
				t.Fatal("invalid sample accepted")
			}
		})
	}
	valid.CPUPercent, valid.MemoryPercent = &zero, &zero
	if !valid.ValidFor(Request{IncludeCPU: true, IncludeMemory: true}, now, 30*time.Second) {
		t.Fatal("zero usage must be supported")
	}
}

func floatPointer(value float64) *float64 { return &value }

func TestPreviewRequestValidationAndPatternIdentity(t *testing.T) {
	for _, request := range []Request{{}, {NameRegex: "["}, {NameRegex: "java", CmdlineRegex: "["}, {NameRegex: strings.Repeat("x", 4097)}} {
		if _, _, err := request.Compile(); err == nil {
			t.Fatalf("accepted invalid request: %#v", request)
		}
	}
	name, command, err := (Request{NameRegex: "^java$", CmdlineRegex: "twms"}).Compile()
	if err != nil || !name.MatchString("java") || !command.MatchString("java -jar twms.jar") {
		t.Fatal("valid matching request rejected")
	}
	if PatternKey("java", "twms") == PatternKey("java", "other") {
		t.Fatal("different commands shared an identity")
	}
}
