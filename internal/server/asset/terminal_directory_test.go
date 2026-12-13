package asset

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestTerminalDirectoryMarkerAcrossEveryChunkBoundary(t *testing.T) {
	for split := 0; split < 100; split++ {
		d := newTerminalDirectoryIdentity()
		input := []byte("banner" + string(d.prefix) + "321\x1fprompt")
		at := min(split, len(input))
		first := d.filter(input[:at])
		output := append(first, d.filter(input[at:])...)
		if string(output) != "bannerprompt" || d.pid != 321 {
			t.Fatalf("split %d: %q, PID %d", split, output, d.pid)
		}
	}
}

func TestTerminalDirectoryReadsBoundProcessWorkingDirectory(t *testing.T) {
	d := &terminalDirectory{identity: &terminalDirectoryIdentity{pid: os.Getpid()}}
	d.execute = func(ctx context.Context, command string) ([]byte, error) {
		if !strings.Contains(command, fmt.Sprintf("p=%d", os.Getpid())) {
			t.Fatal("probe not bound to session")
		}
		return exec.CommandContext(ctx, "sh", "-c", command).Output()
	}
	event := d.sample(context.Background())
	path, _ := os.Getwd()
	if event.Status != "ready" || event.Path != path {
		t.Fatalf("unexpected directory: %+v", event)
	}
	if (&terminalDirectory{}).sample(context.Background()).Status != "unsupported" {
		t.Fatal("missing integration must be explicit")
	}
}

func TestTerminalDirectoryIgnoresForeignMarkersAndControlCharacters(t *testing.T) {
	d := newTerminalDirectoryIdentity()
	data := []byte(string(d.prefix) + "not-a-pid\x1f")
	if string(d.filter(data)) != string(data) || d.pid != 0 {
		t.Fatal("invalid marker accepted")
	}
	probe := &terminalDirectory{identity: &terminalDirectoryIdentity{pid: 123}, execute: func(context.Context, string) ([]byte, error) {
		return []byte("\x1eopshub-cwd=/tmp/bad\npath\n\x1f"), nil
	}}
	if probe.sample(context.Background()).Status == "ready" {
		t.Fatal("invalid path accepted")
	}
}
