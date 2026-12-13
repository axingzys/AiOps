package asset

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/masterzen/winrm"
)

func TestWindowsUpgradeRequiresVerifiedRemoteCompletion(t *testing.T) {
	tests := []struct {
		name, phase, stdout, stderr, want string
		exit                              int
	}{
		{name: "empty successful exit", phase: "prepared", want: "准备安装包失败，未收到完成确认"},
		{name: "download alone", phase: "prepared", stdout: "OPSHUB_AGENT_STEP download\r\n", want: "下载安装包失败"},
		{name: "missing runtime check", phase: "applied", stdout: "OPSHUB_AGENT_STEP replace\nOPSHUB_AGENT_OK applied", want: "替换程序失败"},
		{name: "denied replacement", phase: "applied", stdout: "OPSHUB_AGENT_STEP replace\n", stderr: "Access is denied", exit: 1, want: "替换程序失败，退出码 1，Access is denied"},
		{name: "prepared", phase: "prepared", stdout: "OPSHUB_AGENT_STEP hash\r\nOPSHUB_AGENT_OK prepared\r\n"},
		{name: "applied", phase: "applied", stdout: "OPSHUB_AGENT_STEP runtime\r\nOPSHUB_AGENT_OK applied\r\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := checkWindowsUpgradeReceipt(tc.phase, tc.stdout, tc.stderr, tc.exit, nil)
			if tc.want == "" && err != nil {
				t.Fatal(err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestWindowsUpgradeReconcilesBeforeRepeatingUnconfirmedSwitch(t *testing.T) {
	for _, tc := range []struct {
		name       string
		state      string
		wantRetry  bool
		wantErr    bool
		applyError error
		applyExit  int
	}{
		{name: "installed and running after timeout", state: windowsTargetRunning, applyError: newWinRMTimeoutFault(), applyExit: 1},
		{name: "old service and verified candidate", state: windowsPreviousReady, wantRetry: true},
		{name: "new package installed and service stopped", state: windowsTargetStopped, wantRetry: true},
		{name: "cannot verify staged bundle or service", wantErr: true},
		{name: "explicit apply failure with old version", state: windowsPreviousReady, applyExit: 1, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stages []string
			var calls []string
			applyCalls := 0
			run := func(_ context.Context, script string) (string, string, int, error) {
				switch {
				case strings.Contains(script, "OPSHUB_AGENT_OK prepared"):
					calls = append(calls, "prepare")
					return "OPSHUB_AGENT_STEP hash\r\nOPSHUB_AGENT_OK prepared\r\n", "", 0, nil
				case strings.Contains(script, "OPSHUB_AGENT_OK inspected"):
					calls = append(calls, "inspect")
					if tc.state == "" {
						return "OPSHUB_AGENT_STEP runtime\n", "cannot verify installed file", 1, nil
					}
					return "OPSHUB_AGENT_STEP runtime\nOPSHUB_AGENT_STATE " + tc.state + "\nOPSHUB_AGENT_OK inspected\n", "", 0, nil
				case strings.Contains(script, "OPSHUB_AGENT_OK applied"):
					calls = append(calls, "apply")
					applyCalls++
					if applyCalls == 1 {
						return "OPSHUB_AGENT_STEP replace\n", "", tc.applyExit, tc.applyError
					}
					return "OPSHUB_AGENT_STEP runtime\nOPSHUB_AGENT_OK applied\n", "", 0, nil
				default:
					t.Fatal("unexpected Windows command")
					return "", "", 0, nil
				}
			}
			err := runWindowsAgentUpgrade(t.Context(), run, "", func(stage, _ string) error {
				stages = append(stages, stage)
				return nil
			})
			if (err != nil) != tc.wantErr {
				t.Fatalf("unexpected switch result: %v", err)
			}
			wantCalls := []string{"prepare", "apply", "inspect"}
			wantStages := []string{"windows_prepare", "windows_apply", "windows_reconcile"}
			if tc.wantRetry {
				wantCalls = append(wantCalls, "apply")
				wantStages = append(wantStages, "windows_apply")
			}
			if !slices.Equal(calls, wantCalls) || !slices.Equal(stages, wantStages) {
				t.Fatalf("commands = %v, stages = %v", calls, stages)
			}
		})
	}
}

func TestWinRMAgentPreflightRetriesTransientFault(t *testing.T) {
	var commands []string
	run := func(_ context.Context, script string) (string, string, int, error) {
		switch {
		case strings.Contains(script, "OPSHUB_WINRM_READY"):
			commands = append(commands, "identify")
			if len(commands) == 1 {
				return "", "", 1, newWinRMTimeoutFault()
			}
			return "OPSHUB_WINRM_READY\r\n", "", 0, nil
		case strings.Contains(script, "Invoke-WebRequest"):
			commands = append(commands, "callback")
			return "200\r\n", "", 0, nil
		default:
			t.Fatal("unexpected preflight command")
			return "", "", 0, nil
		}
	}
	if err := checkWinRMAgentConnectivity(t.Context(), run, "test-host", "http://localhost/health"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"identify", "identify", "callback"}; !slices.Equal(commands, want) {
		t.Fatalf("preflight commands = %v", commands)
	}
}

func TestWinRMAgentPreflightStopsOnAuthenticationError(t *testing.T) {
	calls := 0
	err := checkWinRMAgentConnectivity(t.Context(), func(context.Context, string) (string, string, int, error) {
		calls++
		return "", "", 1, errors.New("WinRM authentication failed")
	}, "test-host", "http://localhost/health")
	if calls != 1 || err == nil || !strings.Contains(err.Error(), "authentication failed") {
		t.Fatalf("calls = %d, error = %v", calls, err)
	}
}

func newWinRMTimeoutFault() error {
	return &winrm.ExecuteCommandError{
		Inner: errors.New("received error response"),
		Body:  `<Envelope><Body><Fault><WSManFault Code="2150858793"/></Fault></Body></Envelope>`,
	}
}
