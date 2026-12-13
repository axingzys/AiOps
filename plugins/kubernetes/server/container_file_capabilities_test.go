package server

import (
	"errors"
	"strings"
	"testing"
)

func TestClassifyContainerFileExecErrorDistinguishesCommandAndPathNotFound(t *testing.T) {
	tests := []struct {
		name      string
		err       error
		stderr    string
		wantCode  string
		wantState int
	}{
		{
			name:     "missing shell from exec",
			err:      errors.New(`exec: "sh": executable file not found in $PATH`),
			wantCode: "SHELL_NOT_FOUND",
		},
		{
			name:     "missing direct ls from exec",
			err:      errors.New(`exec: "ls": executable file not found in $PATH`),
			wantCode: "LIST_COMMAND_NOT_FOUND",
		},
		{
			name:     "missing ls inside shell",
			err:      errors.New("command terminated with exit code 127"),
			stderr:   "sh: ls: not found",
			wantCode: "LIST_COMMAND_NOT_FOUND",
		},
		{
			name:     "missing base64 inside shell",
			err:      errors.New("command terminated with exit code 127"),
			stderr:   "sh: base64: not found",
			wantCode: "BASE64_NOT_FOUND",
		},
		{
			name:     "missing target path",
			err:      errors.New("command terminated with exit code 2"),
			stderr:   "ls: /missing: No such file or directory",
			wantCode: "PATH_NOT_FOUND",
		},
		{
			name:     "path is not directory marker",
			err:      errors.New("command terminated with exit code 45"),
			stderr:   "PATH_NOT_DIRECTORY",
			wantCode: "PATH_NOT_DIRECTORY",
		},
		{
			name:     "exec forbidden",
			err:      errors.New(`pods "nginx" is forbidden: User cannot create resource "pods/exec"`),
			wantCode: "EXEC_FORBIDDEN",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := classifyContainerFileExecError(tt.err, tt.stderr)
			if got.errorCode != tt.wantCode {
				t.Fatalf("errorCode = %s, want %s; message=%s", got.errorCode, tt.wantCode, got.message)
			}
		})
	}
}

func TestParseContainerFileCapabilityOutputFullMode(t *testing.T) {
	output := strings.Join([]string{
		"hasSh=true",
		"hasBinSh=true",
		"hasLs=true",
		"hasStat=true",
		"hasFind=true",
		"hasCat=true",
		"hasWc=true",
		"hasTr=true",
		"hasDd=true",
		"hasDirname=true",
		"hasBase64=true",
		"hasTar=true",
		"hasMkdir=true",
		"hasRm=true",
		"hasRmdir=true",
		"hasMv=true",
		"user=root",
		"uid=0",
		"gid=0",
		"home=/root",
		"workdir=/",
	}, "\n")

	caps := parseContainerFileCapabilityOutput(output)
	if !caps.CanList || !caps.CanDownloadFile || !caps.CanUploadFile || !caps.CanCreateFile || !caps.CanCreateDirectory || !caps.CanRename || !caps.CanDelete {
		t.Fatalf("expected full core file capabilities, got %+v", caps)
	}
	if caps.Mode != "full" {
		t.Fatalf("mode = %s, want full", caps.Mode)
	}
	if !caps.CanOpenTerminal {
		t.Fatalf("CanOpenTerminal = false, want true when /bin/sh is available")
	}
	if len(caps.MissingCommands) != 0 {
		t.Fatalf("MissingCommands = %v, want empty", caps.MissingCommands)
	}
}

func TestFinalizeContainerFileCapabilitiesTerminalRequiresBinSh(t *testing.T) {
	caps := newContainerFileCapabilities()
	caps.HasSh = true
	caps.HasLs = true
	caps.HasBase64 = true
	caps.HasWc = true
	caps.HasTr = true
	finalizeContainerFileCapabilities(&caps)

	if !caps.CanList || !caps.CanDownloadFile {
		t.Fatalf("expected shell file capabilities, got %+v", caps)
	}
	if caps.CanOpenTerminal {
		t.Fatalf("CanOpenTerminal = true, want false without /bin/sh")
	}
	if got := caps.DisabledReasons["terminal"]; !strings.Contains(got, "/bin/sh") {
		t.Fatalf("terminal disabled reason = %q, want /bin/sh detail", got)
	}
}

func TestFinalizeContainerFileCapabilitiesUnsupportedWithoutShellOrList(t *testing.T) {
	caps := newContainerFileCapabilities()
	finalizeContainerFileCapabilities(&caps)

	if caps.CanList {
		t.Fatalf("CanList = true, want false")
	}
	if caps.Mode != "unsupported" {
		t.Fatalf("mode = %s, want unsupported", caps.Mode)
	}
	if caps.UnsupportedReason != "UNSUPPORTED_CONTAINER" {
		t.Fatalf("UnsupportedReason = %s, want UNSUPPORTED_CONTAINER", caps.UnsupportedReason)
	}
	if got := strings.Join(caps.MissingCommands, ","); got != "sh,ls" {
		t.Fatalf("MissingCommands = %v, want [sh ls]", caps.MissingCommands)
	}
}

func TestFinalizeContainerFileCapabilitiesDirectListOnly(t *testing.T) {
	caps := newContainerFileCapabilities()
	caps.HasLsDirect = true
	finalizeContainerFileCapabilities(&caps)

	if !caps.CanList {
		t.Fatalf("CanList = false, want true with direct ls")
	}
	if caps.CanDownloadFile || caps.CanUploadFile || caps.CanOpenTerminal {
		t.Fatalf("expected list-only capabilities without shell, got %+v", caps)
	}
	if caps.Mode != "listOnly" {
		t.Fatalf("mode = %s, want listOnly", caps.Mode)
	}
}
