package server

import (
	"reflect"
	"testing"
)

func TestLoggingContextMergePreservesOccurrencesAndAnchorIdentity(t *testing.T) {
	previous := loggingLogLine{UnixNano: "9", Message: "retry", Labels: map[string]string{"stream": "stdout"}}
	anchor := loggingLogLine{UnixNano: "10", Message: "retry", Pod: "api", Container: "app", Labels: map[string]string{"stream": "stdout", "pod": "api", "container": "app"}}
	otherStream := anchor
	otherStream.Labels = map[string]string{"stream": "stderr", "pod": "api", "container": "app"}
	following := loggingLogLine{UnixNano: "11", Message: "completed"}
	before := []loggingLogLine{previous, previous}
	after := []loggingLogLine{anchor, otherStream, anchor, following}

	merged := mergeLoggingContextLines(before, after)
	want := []loggingLogLine{previous, previous, anchor, otherStream, anchor, following}
	if !reflect.DeepEqual(merged, want) {
		t.Fatalf("context lost occurrences, reordered timestamp ties, or changed anchor identity: got %#v, want %#v", merged, want)
	}
	anchorKey := loggingLineKey(anchor)
	anchorOccurrences := 0
	for _, line := range merged {
		if loggingLineKey(line) == anchorKey {
			anchorOccurrences++
		}
	}
	if anchorOccurrences != 2 {
		t.Fatalf("anchor identity matches %d occurrences, want 2", anchorOccurrences)
	}
}

func TestLoggingContextMergeOrdersBeforeRowsWithoutMutatingInputs(t *testing.T) {
	newer := loggingLogLine{UnixNano: "10", Message: "newer"}
	older := loggingLogLine{UnixNano: "9", Message: "older"}
	anchor := loggingLogLine{UnixNano: "11", Message: "anchor"}
	before := make([]loggingLogLine, 2, 4)
	before[0], before[1] = newer, older
	before[:4][2] = loggingLogLine{Message: "unused capacity"}
	after := []loggingLogLine{anchor}
	merged := mergeLoggingContextLines(before, after)
	if !reflect.DeepEqual(merged, []loggingLogLine{older, newer, anchor}) {
		t.Fatalf("context is not chronologically ordered: %#v", merged)
	}
	if !reflect.DeepEqual(before, []loggingLogLine{newer, older}) || before[:4][2].Message != "unused capacity" || !reflect.DeepEqual(after, []loggingLogLine{anchor}) {
		t.Fatal("merge mutated input slices or their spare capacity")
	}
	if lines := mergeLoggingContextLines(nil, nil); lines == nil || len(lines) != 0 {
		t.Fatalf("empty context should serialize as an empty list: %#v", lines)
	}
}
