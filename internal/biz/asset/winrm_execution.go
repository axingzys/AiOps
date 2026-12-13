package asset

import (
	"context"
	"strings"

	"github.com/masterzen/winrm"
)

type winRMCommandRunner interface {
	RunWithContextWithString(context.Context, string, string) (string, string, int, error)
}

func winRMPowerShellCommand(script string) string {
	return strings.Replace(winrm.Powershell(script), "powershell.exe", `"%SystemRoot%\System32\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -NonInteractive`, 1)
}

// Keep the command line short and resolve PowerShell without depending on the
// target's PATH. Send the actual script through the encrypted WinRM stdin stream.
func runWinRMPowerShell(ctx context.Context, client winRMCommandRunner, script string) (string, string, int, error) {
	bootstrap := `$ErrorActionPreference = 'Stop'
[Console]::InputEncoding = New-Object System.Text.UTF8Encoding($false)
$env:Path = "$env:SystemRoot\System32;$env:SystemRoot\System32\WindowsPowerShell\v1.0;$env:Path"
$opshubScript = [Console]::In.ReadToEnd()
if ([string]::IsNullOrWhiteSpace($opshubScript)) { throw 'WinRM did not receive the PowerShell script' }
& ([ScriptBlock]::Create($opshubScript))`
	return client.RunWithContextWithString(ctx, winRMPowerShellCommand(bootstrap), script)
}

func winRMAuthModes(port int) []winRMAuthMode {
	// Basic authentication needs TLS. NTLM seals each SOAP message even on
	// HTTP, including stdin; an authentication failure must not send plaintext.
	if port == 5986 {
		return []winRMAuthMode{winRMAuthNTLM, winRMAuthBasic}
	}
	return []winRMAuthMode{winRMAuthNTLM}
}
