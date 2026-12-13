package asset

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ydcloud-dy/opshub/pkg/redact"
)

type windowsAgentBundle struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

const (
	windowsTargetRunning = "target_running"
	windowsTargetStopped = "target_stopped"
	windowsPreviousReady = "previous_ready"
)

func (uc *AgentUseCase) windowsAgentBundles() (string, error) {
	bundles := make(map[string]windowsAgentBundle, 2)
	for _, arch := range []string{"amd64", "arm64"} {
		name := uc.agentCfg.GetBinaryName() + "-windows-" + arch
		bundle, err := hashWindowsAgentBundle(filepath.Join(uc.agentCfg.GetBundleDir(), name))
		if err != nil {
			return "", fmt.Errorf("读取平台的 Windows Agent 安装包 %s: %w", arch, err)
		}
		bundles[arch] = bundle
	}
	data, err := json.Marshal(bundles)
	return string(data), err
}

func hashWindowsAgentBundle(path string) (windowsAgentBundle, error) {
	file, err := os.Open(path)
	if err != nil {
		return windowsAgentBundle{}, err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	return windowsAgentBundle{SHA256: fmt.Sprintf("%x", hash.Sum(nil)), Size: size}, err
}

func (uc *AgentUseCase) upgradeInstalledWindowsAgent(ctx context.Context, target *Host, credential *Credential,
	binary, service, baseURL string, progress func(string, string) error,
) error {
	bundles, err := uc.windowsAgentBundles()
	if err != nil {
		return err
	}
	prefix := "$binary = " + powerShellSingleQuote(binary) +
		"\n$service = " + powerShellSingleQuote(service) +
		"\n$download = " + powerShellSingleQuote(baseURL+"/api/v1/public/agents/download/windows") +
		"\n$packages = " + powerShellSingleQuote(bundles) + "\n"
	return runWindowsAgentUpgrade(ctx, uc.windowsAgentRunner(target, credential), prefix, progress)
}

func runWindowsAgentUpgrade(ctx context.Context, run windowsAgentCommand, prefix string, progress func(string, string) error) error {
	if err := progress("windows_prepare", "正在核对服务路径并准备安装包"); err != nil {
		return err
	}
	stdout, stderr, code, err := run(ctx, prefix+windowsUpgradeScript(windowsPrepareAgentBundle, "prepared"))
	if err := checkWindowsUpgradeReceipt("prepared", stdout, stderr, code, err); err != nil {
		return err
	}
	return switchWindowsAgent(ctx, run, prefix, progress)
}

func switchWindowsAgent(ctx context.Context, run windowsAgentCommand, prefix string, progress func(string, string) error) error {
	apply := prefix + windowsUpgradeScript(windowsApplyAgentBundle, "applied")
	message := "安装包校验通过，正在替换程序并验证服务"
	for attempt := 0; ; attempt++ {
		if err := progress("windows_apply", message); err != nil {
			return err
		}
		stdout, stderr, code, runErr := run(ctx, apply)
		applyErr := checkWindowsUpgradeReceipt("applied", stdout, stderr, code, runErr)
		if applyErr == nil || ctx.Err() != nil {
			return applyErr
		}
		if err := progress("windows_reconcile", "切换结果待确认，正在核对安装文件和服务状态"); err != nil {
			return errors.Join(applyErr, err)
		}
		state, err := checkWindowsAgentState(ctx, run, prefix)
		if err != nil {
			return fmt.Errorf("%v，复核状态失败，%w", applyErr, err)
		}
		if state == windowsTargetRunning {
			// The worker still waits for a fresh report from the target version.
			return nil
		}
		if attempt > 0 || (code != 0 && !isRetryableWinRMCheck(runErr)) {
			return applyErr
		}
		message = "已核对服务与安装文件，正在继续切换"
	}
}

func checkWindowsAgentState(ctx context.Context, run windowsAgentCommand, prefix string) (string, error) {
	script := prefix + windowsUpgradeScript(windowsInspectAgentBundle, "inspected")
	var state string
	err := retryWinRMCheck(ctx, func() error {
		stdout, stderr, code, runErr := run(ctx, script)
		if err := checkWindowsUpgradeReceipt("inspected", stdout, stderr, code, runErr); err != nil {
			cause := runErr
			if runErr == nil && (code == 0 || strings.Contains(stdout, "OPSHUB_AGENT_STEP busy")) {
				cause = errWinRMCheckIncomplete
			}
			return &winRMCheckError{err.Error(), cause}
		}
		for line := range strings.SplitSeq(stdout, "\n") {
			if value, ok := strings.CutPrefix(trimWinRMOutput(line), "OPSHUB_AGENT_STATE "); ok {
				switch value {
				case windowsTargetRunning, windowsTargetStopped, windowsPreviousReady:
					state = value
					return nil
				}
			}
		}
		return &winRMCheckError{"未收到可验证的 Windows Agent 服务状态", errWinRMCheckIncomplete}
	})
	return state, err
}

func windowsUpgradeScript(operation, receipt string) string {
	if receipt != "prepared" {
		operation = windowsAgentLock + operation + windowsAgentUnlock
	}
	return windowsAgentUpgradeSetup + "\ntry {\n" + operation +
		"\n  [Console]::Out.WriteLine('OPSHUB_AGENT_OK " + receipt + "')\n" +
		`} catch {
  [Console]::Error.WriteLine($_.Exception.Message)
  exit 1
}
exit 0
`
}

const windowsAgentUpgradeSetup = `
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
function Step([string]$name) { [Console]::Out.WriteLine('OPSHUB_AGENT_STEP ' + $name) }
function Read-AgentService {
  $s = Get-CimInstance Win32_Service -Filter ("Name='" + $service.Replace("'", "''") + "'")
  if ($s.State -eq 'Running' -and $s.ProcessId -gt 0) {
    $exe = (Get-CimInstance Win32_Process -Filter ("ProcessId=" + $s.ProcessId)).ExecutablePath
  } elseif ($s.State -eq 'Stopped' -and $s.PathName -match '^\s*(?:"([^"]+)"|([^\s"]+))(\s|$)') {
    $exe = $Matches[1] + $Matches[2]
  } elseif ($s.State -in @('Start Pending', 'Stop Pending')) {
    Step 'busy'
    throw 'Agent 服务正在切换'
  }
  if ($exe -ine $binary) { throw '无法确认 Agent 服务状态及运行路径' }
  return $s
}
function Test-Package([string]$file) {
  if (-not (Test-Path -LiteralPath $file -PathType Leaf)) { return $false }
  if ((Get-Item -LiteralPath $file).Length -ne $package.size) { return $false }
  return (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash -ieq $package.sha256
}
Step 'package'
$binary = [System.IO.Path]::GetFullPath($binary)
$arch = $env:PROCESSOR_ARCHITEW6432
if (-not $arch) { $arch = $env:PROCESSOR_ARCHITECTURE }
$arch = $arch.ToLowerInvariant()
$package = (ConvertFrom-Json -InputObject $packages).$arch
if ($null -eq $package) { throw '当前系统架构没有对应的 Agent 安装包' }
$candidate = $binary + '.upgrade.pending'
`

const windowsPrepareAgentBundle = `
  Step 'path'
  if ((Read-AgentService).State -ne 'Running') { throw 'OpsHub Agent 服务当前未运行' }
  Step 'hash'
  if (-not (Test-Package $binary) -and -not (Test-Package $candidate)) {
    $name = [regex]::Escape([System.IO.Path]::GetFileName($binary))
    $previous = Get-ChildItem -LiteralPath ([System.IO.Path]::GetDirectoryName($binary)) -File |
      Where-Object { $_.Name -match ('^' + $name + '\.[a-f0-9]{32}\.exe$') -and $_.Length -eq $package.size } |
      Sort-Object LastWriteTime -Descending | Select-Object -First 5
    $matching = $previous | Where-Object { Test-Package $_.FullName } | Select-Object -First 1
    if ($matching) {
      Move-Item -LiteralPath $matching.FullName -Destination $candidate -Force
    } else {
      Step 'download'
      Invoke-WebRequest -UseBasicParsing -Uri ($download + '/' + $arch) -OutFile $candidate -TimeoutSec 420
    }
    Step 'hash'
    if (-not (Test-Package $candidate)) { throw '安装包的大小或 SHA-256 与平台发布版本不一致' }
  }
`

// A disconnected WinRM session may still be applying the package. Serialize
// the switch and its read-back on the host, including across WinRM sessions.
const windowsAgentLock = `
  $lock = New-Object System.Threading.Mutex -ArgumentList $false, 'Global\OpsHubAgentUpgrade'
  $locked = $false
  try {
    try { $locked = $lock.WaitOne(0) } catch [System.Threading.AbandonedMutexException] { $locked = $true }
    if (-not $locked) { Step 'busy'; throw '另一条 Agent 切换命令仍在运行' }
`

const windowsAgentUnlock = `
  } finally {
    if ($locked) { $lock.ReleaseMutex() }
    $lock.Dispose()
  }
`

const windowsApplyAgentBundle = `
  Step 'path'
  $old = Read-AgentService
  Step 'hash'
  $installed = Test-Package $binary
  if (-not $installed) {
    if ($old.State -ne 'Running') { throw '旧版 Agent 服务当前未运行' }
    if (-not (Test-Package $candidate)) { throw '待安装文件的 SHA-256 校验失败' }
    Step 'stop'
    Stop-Service -Name $service
    try {
      (Get-Service -Name $service).WaitForStatus('Stopped', [TimeSpan]::FromSeconds(30))
      Step 'replace'
      [System.IO.File]::Replace($candidate, $binary, [NullString]::Value)
    } catch {
      Start-Service -Name $service
      throw
    }
  }
  if (-not $installed -or $old.State -eq 'Stopped') {
    Step 'start'
    Start-Service -Name $service
    (Get-Service -Name $service).WaitForStatus('Running', [TimeSpan]::FromSeconds(30))
  }
  Step 'runtime'
  $running = Read-AgentService
  if ($running.State -ne 'Running' -or (-not $installed -and $running.ProcessId -eq $old.ProcessId)) {
    throw 'Agent 服务未切换到新版进程'
  }
  if (-not (Test-Package $binary)) { throw '正式安装文件的 SHA-256 校验失败' }
`

const windowsInspectAgentBundle = `
  Step 'runtime'
  $instance = Read-AgentService
  if (Test-Package $binary) {
    $state = 'target_' + $instance.State.ToLowerInvariant()
  } elseif ($instance.State -eq 'Running' -and (Test-Package $candidate)) {
    $state = 'previous_ready'
  } else { throw '无法验证现有服务和待安装文件' }
  [Console]::Out.WriteLine('OPSHUB_AGENT_STATE ' + $state)
`

func checkWindowsUpgradeReceipt(expected, stdout, stderr string, exitCode int, err error) error {
	step := map[string]string{"prepared": "准备安装包", "applied": "切换服务", "inspected": "复核服务"}[expected]
	steps := map[string]string{
		"package": "选择安装包", "path": "核对服务路径", "hash": "校验安装包",
		"download": "下载安装包", "stop": "停止旧服务", "replace": "替换程序",
		"start": "启动服务", "runtime": "验证服务进程", "busy": "等待切换结束",
	}
	finalStep := "runtime"
	if expected == "prepared" {
		finalStep = "hash"
	}
	ok := false
	lastStep := ""
	for line := range strings.SplitSeq(stdout, "\n") {
		line = trimWinRMOutput(line)
		if stage, found := strings.CutPrefix(line, "OPSHUB_AGENT_STEP "); found && steps[stage] != "" {
			step = steps[stage]
			lastStep = stage
		}
		if line == "OPSHUB_AGENT_OK "+expected && lastStep == finalStep {
			ok = true
		}
	}
	if err == nil && exitCode == 0 && ok {
		return nil
	}
	return fmt.Errorf("%s失败，%s", step, describeWinRMDiagnostic(err, stderr, exitCode, "未收到完成确认"))
}

func describeWinRMDiagnostic(err error, stderr string, exitCode int, fallback string) string {
	var parts []string
	if err != nil {
		if winRMFaultCode(err) == winRMOperationTimeoutCode {
			parts = append(parts, "WinRM 操作超时（"+winRMOperationTimeoutCode+"）")
		} else {
			parts = append(parts, err.Error())
		}
	}
	if exitCode != 0 {
		parts = append(parts, fmt.Sprintf("退出码 %d", exitCode))
	}
	if stderr = trimWinRMOutput(stderr); stderr != "" {
		parts = append(parts, stderr)
	}
	if len(parts) == 0 {
		return fallback
	}
	line := strings.Join(strings.Fields(redact.MaskSensitive(strings.Join(parts, "，"))), " ")
	return trimAgentUpgradeMessage(line)
}

func trimAgentUpgradeMessage(message string) string {
	runes := []rune(message)
	if len(runes) > 350 {
		return string(runes[:350]) + "…"
	}
	return message
}
