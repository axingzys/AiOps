#Requires -Version 5.1
#Requires -RunAsAdministrator
[CmdletBinding(DefaultParameterSetName = 'Install')]
param(
    [Parameter(Mandatory = $true, ParameterSetName = 'Install')]
    [string]$ConfigFile,
    [Parameter(ParameterSetName = 'Install')]
    [string]$EnrollmentTokenFile,
    [Parameter(ParameterSetName = 'Install')]
    [switch]$EnableOnlineUpgrade,
    [Parameter(Mandatory = $true, ParameterSetName = 'ManualUpgrade')]
    [switch]$ManualUpgrade,
    [Parameter(ParameterSetName = 'Install')]
    [Parameter(ParameterSetName = 'ManualUpgrade')]
    [ValidateNotNullOrEmpty()]
    [string]$FileUploadRoot,
    [Parameter(Mandatory = $true, ParameterSetName = 'Repair')]
    [switch]$RepairUpdater
)

$ErrorActionPreference = 'Stop'
$serviceName = 'OpsHubSiteGateway'
$firewallName = 'OpsHubSiteGateway-HTTPS'
$installDir = Join-Path $env:ProgramData 'OpsHub\SiteGateway'
$binary = Join-Path $installDir 'opshub-site-gateway.exe'
$config = Join-Path $installDir 'config.json'
$identity = Join-Path $installDir 'identity.json'
$updaterName = 'OpsHubSiteGatewayUpgrade'
$installedKey = Join-Path $installDir 'upgrade-public-key.pem'
$updater = Join-Path $installDir 'opshub-site-gateway-updater.exe'
$serviceCommand = '"{0}" --config "{1}"' -f $binary, $config
$utf8 = [System.Text.UTF8Encoding]::new($false)

function Invoke-Checked([string]$Command, [string[]]$Arguments) {
    & $Command @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw "$([System.IO.Path]::GetFileName($Command)) failed with exit code $LASTEXITCODE."
    }
}

function Protect-InstallDirectory([bool]$GrantService) {
    $directory = New-Item -ItemType Directory -Path $installDir -Force
    if ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint) {
        throw 'The gateway installation directory cannot be a junction or symbolic link.'
    }
    $admin = [Security.Principal.SecurityIdentifier]::new('S-1-5-32-544')
    $system = [Security.Principal.SecurityIdentifier]::new('S-1-5-18')
    $acl = [Security.AccessControl.DirectorySecurity]::new()
    $acl.SetOwner($admin)
    $acl.SetAccessRuleProtection($true, $false)
    foreach ($principal in @($admin, $system)) {
        $acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new(
            $principal, 'FullControl', 'ContainerInherit,ObjectInherit', 'None', 'Allow'))
    }
    if ($GrantService) {
        $serviceAccount = [Security.Principal.NTAccount]::new("NT SERVICE\$serviceName")
        $acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new(
            $serviceAccount, 'ReadAndExecute', 'ContainerInherit,ObjectInherit', 'None', 'Allow'))
    }
    Set-Acl -LiteralPath $installDir -AclObject $acl
}

function Resolve-GatewayUploadRoot([string]$Path) {
    if ($Path -notmatch '^[A-Za-z]:\\[^:*?<>|"]+$') {
        throw 'Use an absolute local Windows directory for fileUploadRoot.'
    }
    $fullPath = [IO.Path]::GetFullPath($Path).TrimEnd('\')
    $installation = [IO.Path]::GetFullPath($installDir).TrimEnd('\')
    $transferTree = Join-Path $installation 'Transfers'
    $comparison = [StringComparison]::OrdinalIgnoreCase
    if ($fullPath.Length -le 2 -or
        $installation.Equals($fullPath, $comparison) -or
        $installation.StartsWith($fullPath + '\', $comparison) -or
        ($fullPath.StartsWith($installation + '\', $comparison) -and
            -not $fullPath.Equals($transferTree, $comparison) -and
            -not $fullPath.StartsWith($transferTree + '\', $comparison))) {
        throw 'Choose a dedicated upload directory separate from the gateway program and identity.'
    }
    for ($directory = [IO.DirectoryInfo]::new($fullPath); $null -ne $directory; $directory = $directory.Parent) {
        $item = Get-Item -LiteralPath $directory.FullName -Force -ErrorAction SilentlyContinue
        if ($item -and (-not $item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint))) {
            throw 'The upload directory must use ordinary local directories without junctions or symbolic links.'
        }
    }
    return $fullPath
}

function Grant-GatewayTransferAccess([string]$UploadRoot) {
    $serviceAccount = [Security.Principal.NTAccount]::new("NT SERVICE\$serviceName")
    $serviceRule = [Security.AccessControl.FileSystemAccessRule]::new(
        $serviceAccount, 'Modify', 'ContainerInherit,ObjectInherit', 'None', 'Allow')
    foreach ($path in @($UploadRoot, (Join-Path $installDir 'file-transfer-state'))) {
        $directory = [IO.Directory]::CreateDirectory($path)
        if ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint) {
            throw 'Gateway upload and receipt directories cannot be junctions or symbolic links.'
        }
        $acl = Get-Acl -LiteralPath $directory.FullName
        $acl.SetAccessRule($serviceRule)
        Set-Acl -LiteralPath $directory.FullName -AclObject $acl
    }
}

function Replace-InstalledGatewayConfig([string]$JSON) {
    $temporary = Join-Path $installDir ("install-config-" + [guid]::NewGuid().ToString('N') + '.tmp')
    try {
        [IO.File]::WriteAllText($temporary, $JSON, $utf8)
        [IO.File]::Replace($temporary, $config, [NullString]::Value)
    } finally {
        if (Test-Path -LiteralPath $temporary) { Remove-Item -LiteralPath $temporary -Force }
    }
}

function Wait-GatewayHealth([string]$SiteURL) {
    $endpoint = $SiteURL.TrimEnd('/') + '/health'
    $oldProtocols = [Net.ServicePointManager]::SecurityProtocol
    try {
        [Net.ServicePointManager]::SecurityProtocol = $oldProtocols -bor [Net.SecurityProtocolType]::Tls12
        for ($attempt = 0; $attempt -lt 15; $attempt++) {
            try {
                $request = [Net.HttpWebRequest]::Create($endpoint)
                $request.Proxy = $null
                $request.AllowAutoRedirect = $false
                $request.Timeout = 4000
                $response = $request.GetResponse()
                try {
                    $reader = [IO.StreamReader]::new($response.GetResponseStream())
                    try {
                        $reply = $reader.ReadToEnd() | ConvertFrom-Json
                        if ([int]$response.StatusCode -eq 200 -and $null -ne $reply.code -and $reply.code -eq 0) { return }
                    } finally {
                        $reader.Dispose()
                    }
                    $reason = "HTTP $([int]$response.StatusCode)"
                } finally {
                    $response.Dispose()
                }
            } catch {
                $reason = $_.Exception.GetBaseException().Message
            }
            Start-Sleep -Seconds 1
        }
        throw "The gateway did not become healthy at $endpoint. $reason Check the Application log for $serviceName."
    } finally {
        [Net.ServicePointManager]::SecurityProtocol = $oldProtocols
    }
}

function Update-GatewayManually([string]$SiteURL, [string]$UploadRoot) {
    $directory = Get-Item -LiteralPath $installDir
    if ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint) {
        throw 'The gateway installation directory cannot be a junction or symbolic link.'
    }
    $candidate = Join-Path $installDir 'manual-upgrade-candidate.exe'
    $previous = Join-Path $installDir 'manual-upgrade-previous.exe'
    $originalJSON = $null
    $changedConfig = $false
    if ($UploadRoot) {
        Grant-GatewayTransferAccess $UploadRoot
        $originalJSON = [IO.File]::ReadAllText($config)
        $upgradeSettings = $originalJSON | ConvertFrom-Json
        $upgradeSettings | Add-Member -NotePropertyName fileUploadRoot -NotePropertyValue $UploadRoot -Force
    }
    try {
        $replaceBinary = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash -ne $checksum
        if ($replaceBinary) {
            if (Test-Path -LiteralPath $previous) {
                throw 'An interrupted manual upgrade must be rolled back before installing a different package.'
            }
            if (Test-Path -LiteralPath $candidate) { Remove-Item -LiteralPath $candidate -Force }
            Copy-Item -LiteralPath $packageBinary -Destination $candidate
            if ((Get-FileHash -LiteralPath $candidate -Algorithm SHA256).Hash -ne $checksum) {
                throw 'The staged executable does not match the package checksum.'
            }
        }
        if ($replaceBinary -or $UploadRoot) {
            Stop-Service -Name $serviceName
            if ($UploadRoot) {
                Replace-InstalledGatewayConfig ($upgradeSettings | ConvertTo-Json -Depth 8 -Compress)
                $changedConfig = $true
            }
            $checkBinary = if ($replaceBinary) { $candidate } else { $binary }
            Invoke-Checked $checkBinary @('--config', $config, '--check')
            if ($replaceBinary) { [IO.File]::Replace($candidate, $binary, $previous) }
        }
        Start-Service -Name $serviceName
        Wait-GatewayHealth $SiteURL
    } catch {
        $failure = $_.Exception.GetBaseException().Message
        try {
            if ($changedConfig -or (Test-Path -LiteralPath $previous)) {
                Stop-Service -Name $serviceName
            }
            if ($changedConfig) {
                Replace-InstalledGatewayConfig $originalJSON
            }
            if (Test-Path -LiteralPath $previous) {
                [IO.File]::Replace($previous, $binary, [NullString]::Value)
            }
            Start-Service -Name $serviceName
            Wait-GatewayHealth $SiteURL
        } catch {
            $recovery = $_.Exception.GetBaseException().Message
            throw "Manual upgrade failed. $failure Automatic recovery also failed. $recovery"
        }
        throw "Manual upgrade failed. $failure The previous gateway is healthy."
    } finally {
        if (Test-Path -LiteralPath $candidate) { Remove-Item -LiteralPath $candidate -Force }
    }
    if (Test-Path -LiteralPath $previous) { Remove-Item -LiteralPath $previous -Force }
    Write-Host "$serviceName is healthy after manual upgrade."
}

function Install-GatewayUpdater([string]$PublicKey) {
    if (-not (Test-Path -LiteralPath $updater) -or (Get-FileHash -LiteralPath $updater).Hash -ne $checksum) {
        Copy-Item -LiteralPath $packageBinary -Destination $updater -Force
    }
    if (-not (Test-Path -LiteralPath $installedKey)) {
        Copy-Item -LiteralPath $PublicKey -Destination $installedKey
    }
    try {
        $action = New-ScheduledTaskAction -Execute $updater -Argument '--update-once' -WorkingDirectory $installDir
        $timer = New-ScheduledTaskTrigger -Once -At (Get-Date).AddMinutes(1) -RepetitionInterval (New-TimeSpan -Minutes 1)
        $startup = New-ScheduledTaskTrigger -AtStartup
        $principal = New-ScheduledTaskPrincipal -UserId 'SYSTEM' -LogonType ServiceAccount -RunLevel Highest
        $taskSettings = New-ScheduledTaskSettingsSet -MultipleInstances IgnoreNew -StartWhenAvailable `
            -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -ExecutionTimeLimit (New-TimeSpan -Minutes 8)
        Register-ScheduledTask -TaskName $updaterName -Action $action -Trigger @($timer, $startup) `
            -Principal $principal -Settings $taskSettings -Force | Out-Null
    } catch {
        Write-Verbose $_.Exception.Message
        # Use a single recurring trigger on systems that reject the combined task.
        $taskRun = '\"{0}\" --update-once' -f $updater
        $arguments = '/Create /TN "{0}" /SC MINUTE /MO 1 /RU SYSTEM /RL HIGHEST /TR "{1}" /F /HRESULT' -f $updaterName, $taskRun
        $scheduler = Join-Path $env:windir 'System32\schtasks.exe'
        $process = Start-Process -FilePath $scheduler -ArgumentList $arguments -NoNewWindow -Wait -PassThru
        if ($process.ExitCode -ne 0) {
            throw "Gateway service is running. Online updater registration failed (schtasks exit code $($process.ExitCode)). Run the installer with -RepairUpdater to retry."
        }
    }
}

if (-not [Environment]::Is64BitOperatingSystem -or $env:PROCESSOR_ARCHITECTURE -ne 'AMD64') {
    throw 'Run the installer in 64-bit Windows PowerShell on Windows x64.'
}
$packageBinary = Join-Path $PSScriptRoot 'opshub-site-gateway.exe'
$packageSums = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'SHA256SUMS')
$checksum = (($packageSums | Select-Object -First 1).Trim() -split '\s+')[0]
if ($checksum -notmatch '^[0-9a-fA-F]{64}$' -or (Get-FileHash -LiteralPath $packageBinary -Algorithm SHA256).Hash -ne $checksum) {
    throw 'The gateway executable does not match the package checksum.'
}
$packageKey = Join-Path $PSScriptRoot 'upgrade-public-key.pem'
$hasReleaseKey = Test-Path -LiteralPath $packageKey -PathType Leaf
if (($ManualUpgrade -or $EnableOnlineUpgrade -or $RepairUpdater) -and -not $hasReleaseKey) {
    throw 'Download the signed Windows gateway package from OpsCenter.'
}
if ($hasReleaseKey) {
    $keyChecksum = $packageSums | Where-Object { $_ -match '^[0-9a-fA-F]{64}\s+upgrade-public-key\.pem$' }
    if (-not $keyChecksum -or (Get-FileHash -LiteralPath $packageKey -Algorithm SHA256).Hash -ne ($keyChecksum -split '\s+')[0]) {
        throw 'The gateway release public key checksum is invalid.'
    }
}
if ($ManualUpgrade -or $RepairUpdater) { $ConfigFile = $config }
$inputConfig = (Resolve-Path -LiteralPath $ConfigFile).ProviderPath
$settings = Get-Content -LiteralPath $inputConfig -Raw | ConvertFrom-Json
if ($FileUploadRoot) {
    $FileUploadRoot = Resolve-GatewayUploadRoot $FileUploadRoot
    $settings | Add-Member -NotePropertyName fileUploadRoot -NotePropertyValue $FileUploadRoot -Force
} elseif (-not $ManualUpgrade -and -not $RepairUpdater -and $settings.fileUploadRoot) {
    $settings.fileUploadRoot = Resolve-GatewayUploadRoot ([string]$settings.fileUploadRoot)
}
if ($settings.listen -notmatch '^(\d{1,3}(?:\.\d{1,3}){3}):([1-9]\d{0,4})$') {
    throw 'Set listen to the local IPv4 address and HTTPS port.'
}
$localIP = $Matches[1]
$localPort = [int]$Matches[2]
$address = [Net.IPAddress]::Parse($localIP)
$site = [Uri]$settings.siteUrl
if ($address.Equals([Net.IPAddress]::Any) -or $localPort -gt 65535 -or
    -not $site.IsAbsoluteUri -or $site.Scheme -ne 'https' -or $site.Port -ne $localPort) {
    throw 'Set a specific listen address and a siteUrl with the same HTTPS port.'
}
$sources = @($settings.nodeNetworks | Where-Object { $_ })
if ($sources.Count -eq 0 -or @($sources | Where-Object { $_ -notmatch '/[1-9][0-9]*$' }).Count -ne 0) {
    throw 'Set nodeNetworks to the approved node CIDRs for the gateway firewall rule.'
}
$settings | Add-Member -NotePropertyName identityFile -NotePropertyValue $identity -Force
$files = @{}
foreach ($field in @('certFile', 'keyFile', 'centralCaFile', 'knownHostsFile', 'winrmCaFile')) {
    if (-not $settings.$field) { continue }
    $path = [string]$settings.$field
    if (-not [IO.Path]::IsPathRooted($path)) { $path = Join-Path (Split-Path $inputConfig) $path }
    $settings.$field = (Resolve-Path -LiteralPath $path).ProviderPath
    $files[$field] = $settings.$field
}
$preflightJSON = $settings | ConvertTo-Json -Depth 8 -Compress
foreach ($field in $files.Keys) {
    $settings.$field = Join-Path $installDir ($field + '.pem')
}
$installedJSON = $settings | ConvertTo-Json -Depth 8 -Compress

$upgradeLock = [Threading.Mutex]::new($false, 'Global\OpsHubSiteGatewayUpgrade')
$locked = $false
try {
    try { $locked = $upgradeLock.WaitOne(0) } catch [Threading.AbandonedMutexException] { $locked = $true }
    if (-not $locked) { throw 'The site gateway is processing an online upgrade.' }

    if ($hasReleaseKey -and (Test-Path -LiteralPath $installedKey) -and
        (Get-FileHash -LiteralPath $installedKey).Hash -ne (Get-FileHash -LiteralPath $packageKey).Hash) {
        throw 'The package uses a different gateway release signing key.'
    }
    if (Test-Path -LiteralPath (Join-Path $installDir 'upgrade-state.json')) {
        throw 'The gateway has a pending online upgrade or rollback. Complete recovery before changing the installation.'
    }

    $existing = Get-CimInstance -ClassName Win32_Service -Filter "Name='$serviceName'"
    if ($existing -and $existing.PathName -ne $serviceCommand) {
        throw "An unrelated service already uses the name $serviceName."
    }
    if ($ManualUpgrade) {
        if (-not $existing -or -not (Test-Path -LiteralPath $identity -PathType Leaf)) {
            throw 'Manual upgrade requires an installed, enrolled gateway.'
        }
        Update-GatewayManually $settings.siteUrl $FileUploadRoot
        return
    }
    if ($RepairUpdater) {
        if (-not $existing -or $existing.State -ne 'Running' -or
            -not (Test-Path -LiteralPath $identity -PathType Leaf)) {
            throw 'Updater repair requires a signed package and a running, enrolled gateway.'
        }
        $installedVersion = & $binary --version
        if ($LASTEXITCODE -ne 0 -or -not $installedVersion) {
            throw 'Install a gateway version that supports online updates first.'
        }
        Install-GatewayUpdater $packageKey
        Write-Host "$updaterName is scheduled. $serviceName is running."
        return
    }
    if ($existing -and $existing.State -ne 'Stopped') {
        $sameFiles = $true
        foreach ($field in $files.Keys) {
            $target = $settings.$field
            if (-not (Test-Path -LiteralPath $target -PathType Leaf) -or
                (Get-FileHash -LiteralPath $target).Hash -ne (Get-FileHash -LiteralPath $files[$field]).Hash) {
                $sameFiles = $false
                break
            }
        }
        if ($existing.State -eq 'Running' -and
            $sameFiles -and
            (Get-Content -LiteralPath $config -Raw) -ceq $installedJSON -and
            (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash -eq $checksum) {
            Wait-GatewayHealth $settings.siteUrl
            if ($EnableOnlineUpgrade) { Install-GatewayUpdater $packageKey }
            Write-Host "$serviceName is running with the installed configuration."
            return
        }
        throw "Stop $serviceName before changing the gateway installation."
    }

    if (-not (Test-Path -LiteralPath $identity -PathType Leaf)) {
        if (-not $EnrollmentTokenFile) { throw 'Provide the one-time enrollment token file for first installation.' }
        $EnrollmentTokenFile = (Resolve-Path -LiteralPath $EnrollmentTokenFile).ProviderPath
    } elseif (Test-Path -LiteralPath $config -PathType Leaf) {
        $oldConfig = Get-Content -LiteralPath $config -Raw | ConvertFrom-Json
        if ($oldConfig.centralUrl.TrimEnd('/') -ne $settings.centralUrl.TrimEnd('/') -or
            $oldConfig.siteUrl.TrimEnd('/') -ne $settings.siteUrl.TrimEnd('/')) {
            throw 'The installed identity belongs to a different gateway address or OpsCenter.'
        }
    }

    $tempConfig = [IO.Path]::GetTempFileName()
    try {
        [IO.File]::WriteAllText($tempConfig, $preflightJSON, $utf8)
        Invoke-Checked $packageBinary @('--config', $tempConfig, '--check')
    } finally {
        Remove-Item -LiteralPath $tempConfig -Force
    }

    Protect-InstallDirectory $false
    if ($packageBinary -ne $binary) { Copy-Item -LiteralPath $packageBinary -Destination $binary -Force }
    foreach ($field in $files.Keys) {
        if ($files[$field] -ne $settings.$field) {
            Copy-Item -LiteralPath $files[$field] -Destination $settings.$field -Force
        }
    }
    if (-not (Test-Path -LiteralPath $config) -or (Get-Content -LiteralPath $config -Raw) -cne $installedJSON) {
        [IO.File]::WriteAllText($config, $installedJSON, $utf8)
    }

    if (-not $existing) {
        New-Service -Name $serviceName -BinaryPathName $serviceCommand -DisplayName 'OpsCenter Site Gateway' -StartupType Manual | Out-Null
    }
    Invoke-Checked sc.exe @('config', $serviceName, 'obj=', 'NT AUTHORITY\LocalService')
    Invoke-Checked sc.exe @('sidtype', $serviceName, 'unrestricted')
    Invoke-Checked sc.exe @('failure', $serviceName, 'reset=', '86400', 'actions=', 'restart/5000/restart/15000/restart/60000')
    Invoke-Checked sc.exe @('failureflag', $serviceName, '1')
    Protect-InstallDirectory $true
    if ($settings.fileUploadRoot) { Grant-GatewayTransferAccess $settings.fileUploadRoot }
    if (-not [Diagnostics.EventLog]::SourceExists($serviceName)) {
        New-EventLog -LogName Application -Source $serviceName
    }

    if (-not (Test-Path -LiteralPath $identity -PathType Leaf)) {
        Invoke-Checked $binary @('--config', $config, '--enroll-only', '--enroll-token-file', $EnrollmentTokenFile)
    }

    $rule = @{
        Direction = 'Inbound'
        Action = 'Allow'
        Profile = 'Any'
        Enabled = 'True'
        Protocol = 'TCP'
        LocalAddress = $localIP
        LocalPort = $localPort
        RemoteAddress = $sources
        Program = $binary
    }
    if (Get-NetFirewallRule -Name $firewallName -ErrorAction SilentlyContinue) {
        Set-NetFirewallRule -Name $firewallName @rule
    } else {
        New-NetFirewallRule -Name $firewallName -DisplayName 'OpsCenter Site Gateway HTTPS' @rule | Out-Null
    }

    try {
        Start-Service -Name $serviceName
        Wait-GatewayHealth $settings.siteUrl
        Set-Service -Name $serviceName -StartupType Automatic
    } catch {
        Stop-Service -Name $serviceName -ErrorAction SilentlyContinue
        throw
    }
    if ($EnableOnlineUpgrade) { Install-GatewayUpdater $packageKey }
    Write-Host "$serviceName is healthy and starts automatically."
} finally {
    if ($locked) { $upgradeLock.ReleaseMutex() }
    $upgradeLock.Dispose()
}
