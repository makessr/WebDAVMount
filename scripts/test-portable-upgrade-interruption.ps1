#requires -Version 7.0
param(
    [Parameter(Mandatory=$true)][string]$PreviousArchive,
    [Parameter(Mandatory=$true)][string]$CurrentArchive,
    [string]$EvidenceDirectory,
    [string]$Updater
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
if (!$EvidenceDirectory) {
    $EvidenceDirectory = Join-Path ([IO.Path]::GetTempPath()) ('wdr-' + [guid]::NewGuid().ToString('N').Substring(0, 8))
}
$EvidenceDirectory = [IO.Path]::GetFullPath($EvidenceDirectory)
if (Test-Path -LiteralPath $EvidenceDirectory) { throw 'Use a new test evidence directory' }
[IO.Directory]::CreateDirectory($EvidenceDirectory) | Out-Null

function Expand-PortableFixture([string]$Archive, [string]$Name) {
    $archivePath = (Resolve-Path -LiteralPath $Archive).Path
    if ([IO.Path]::GetFileName($archivePath) -cnotmatch '^WebDAVMount-(\d+\.\d+\.\d+)-windows-amd64\.zip$') {
        throw 'Expected a versioned WebDAVMount portable ZIP'
    }
    $version = $Matches[1]
    $directory = Join-Path $EvidenceDirectory $Name
    Expand-Archive -LiteralPath $archivePath -DestinationPath $directory
    return [pscustomobject]@{
        Version = $version
        Root = Join-Path $directory ([IO.Path]::GetFileNameWithoutExtension($archivePath))
        ArchiveHash = (Get-FileHash -LiteralPath $archivePath).Hash.ToLowerInvariant()
    }
}
function Assert-InstalledVersion($Package, [string]$Target, [string]$Stage) {
    $program = Join-Path $Target 'WebDAVMount.exe'
    $report = Join-Path $EvidenceDirectory ($Stage + '-dependencies.json')
    $process = Start-Process -FilePath $program -ArgumentList @('--check-dependencies', '--report', ('"' + $report + '"')) -WindowStyle Hidden -Wait -PassThru
    if ($process.ExitCode -ne 0) { throw "Dependency check failed at $Stage" }
    $result = Get-Content -LiteralPath $report -Raw | ConvertFrom-Json
    if (!$result.ready -or $result.version -cne $Package.Version) {
        throw "Unexpected program version or dependencies at $Stage"
    }
}

$old = Expand-PortableFixture $PreviousArchive 'previous'
$new = Expand-PortableFixture $CurrentArchive 'current'
if ([version]$old.Version -ge [version]$new.Version) { throw 'Current version must be newer' }
if ($Updater) {
    $Updater = (Resolve-Path -LiteralPath $Updater).Path
} else {
    $Updater = Join-Path $new.Root 'Update-WebDAVMount.ps1'
}
. $Updater
$updaterHash = Get-UpgradeHash $Updater
$previous = Read-UpgradeManifest $old.Root $true
$current = Read-UpgradeManifest $new.Root $true
if ($previous.Files['WebDAVMount.exe'] -ceq $current.Files['WebDAVMount.exe']) { throw 'Desktop executable did not change' }

$marker = Join-Path $old.Root 'profiles.enc'
[IO.File]::WriteAllText($marker, 'isolated configuration fixture')
$markerHash = Get-UpgradeHash $marker
$fixture = Join-Path $EvidenceDirectory 'interrupt.ps1'
@'
param($Source, $Target, $Updater)
$ErrorActionPreference = 'Stop'
. $Updater
Invoke-WebDAVMountUpdate -Source $Source -Target $Target -AfterInstall {
    param($Name)
    if ($Name -ceq 'WebDAVMount.exe') { [Environment]::Exit(91) }
} | Out-Null
throw 'The requested interruption point was not reached'
'@ | Set-Content -LiteralPath $fixture -Encoding utf8BOM
$windowsPowerShell = Join-Path $env:WINDIR 'System32/WindowsPowerShell/v1.0/powershell.exe'
& $windowsPowerShell -NoProfile -ExecutionPolicy Bypass -File $fixture -Source $new.Root -Target $old.Root -Updater $Updater
if ($LASTEXITCODE -ne 91) { throw "Unexpected interruption exit code: $LASTEXITCODE" }
if ((Get-UpgradeHash (Join-Path $old.Root 'WebDAVMount.exe')) -cne $current.Files['WebDAVMount.exe']) {
    throw 'The new executable was not observed at the interruption point'
}
$backups = @(Get-ChildItem -LiteralPath $old.Root -Directory -Filter 'WebDAVMount-upgrade-backup-*')
if ($backups.Count -ne 1) { throw 'Expected exactly one recovery backup' }
$journal = Join-Path $backups[0].FullName 'UpgradeRecord.json'
if ((Get-Content -LiteralPath $journal -Raw | ConvertFrom-Json).status -cne 'prepared') {
    throw 'The interrupted update did not retain its prepared journal'
}
Write-Output "Interrupted $($old.Version) -> $($new.Version) after replacing WebDAVMount.exe"

$mutex = Get-UpgradeMutex $old.Root
try {
    $recoveryRequired = $false
    try { Restore-PendingUpgradeLocked $old.Root -ValidateOnly } catch {
        if ($_.Exception.Message -notmatch 'interrupted update needs recovery') { throw }
        $recoveryRequired = $true
    }
    if (!$recoveryRequired) { throw 'Validation did not notice the incomplete transaction' }
    Restore-PendingUpgradeLocked $old.Root
    Restore-PendingUpgradeLocked $old.Root
} finally {
    $mutex.ReleaseMutex()
    $mutex.Dispose()
}
$restored = Read-UpgradeManifest $old.Root $true
if ($restored.ManifestHash -cne $previous.ManifestHash -or
    (Get-Content -LiteralPath $journal -Raw | ConvertFrom-Json).status -cne 'recovered' -or
    (Get-UpgradeHash $marker) -cne $markerHash) {
    throw 'Recovered old package or configuration differs from the pre-upgrade state'
}
Assert-InstalledVersion $old $old.Root 'restored'
Write-Output "Recovered and verified $($old.Version)"

$retry = Invoke-WebDAVMountUpdate -Source $new.Root -Target $old.Root
if ($retry.Status -cne 'updated' -or (Read-UpgradeManifest $old.Root $true).ManifestHash -cne $current.ManifestHash -or
    (Get-UpgradeHash $marker) -cne $markerHash) {
    throw 'Upgrade retry did not reach the target version or retain the configuration'
}
Assert-InstalledVersion $new $old.Root 'retried'
[ordered]@{
    status = 'PASS'
    previousVersion = $old.Version
    currentVersion = $new.Version
    previousArchiveSha256 = $old.ArchiveHash
    currentArchiveSha256 = $new.ArchiveHash
    updaterSha256 = $updaterHash
    interruptionPoint = 'after desktop executable replacement'
    originalProgramRestored = $true
    repeatRecoverySucceeded = $true
    upgradeRetried = $true
    configurationUnchanged = $true
    realRegistrationChanged = $false
    physicalPowerOffTested = $false
} | ConvertTo-Json | Set-Content -LiteralPath (Join-Path $EvidenceDirectory 'results.json') -Encoding utf8NoBOM
Write-Output ('Portable upgrade interruption recovery passed: ' + $EvidenceDirectory)
