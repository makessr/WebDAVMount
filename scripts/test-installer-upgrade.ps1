#requires -Version 7.0
param([string]$Version='0.21.0',[string]$PreviousVersion='0.20.0',[switch]$InterruptAfterRegistration,
      [string]$PortableArchive,[string]$PreviousPortableArchive)
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
$project=Split-Path $PSScriptRoot -Parent
. (Join-Path $PSScriptRoot 'windows-artifact-name.ps1')
$artifactBrand=Get-WindowsArtifactBrand $Version
if(!$PortableArchive){$PortableArchive=Join-Path $project "dist/$artifactBrand-$Version-windows-amd64.zip"}
$selectedArchive=[IO.Compression.ZipFile]::OpenRead([IO.Path]::GetFullPath($PortableArchive))
try{
    $entry=$selectedArchive.GetEntry("WebDAVMount-$Version-windows-amd64/WebDAVMount.exe")
    if(!$entry){throw 'Selected portable archive does not contain the desktop executable'}
    $stream=$entry.Open()
    try{$expectedExecutableHash=(Get-FileHash -InputStream $stream -Algorithm SHA256).Hash.ToLowerInvariant()}finally{$stream.Dispose()}
}finally{$selectedArchive.Dispose()}
$id=[guid]::NewGuid().ToString('N');$testKey='Installer-'+$id
$root=Join-Path $project ('testdata/installed-upgrade-'+$id)
[IO.Directory]::CreateDirectory($root)|Out-Null
$registryPath='Software\WebDAVMount\Tests\'+$testKey
$runPath=$registryPath+'-Run'
$target=Join-Path $root "应用 升级 O'Brien"
$checks=[Collections.Generic.List[string]]::new()
function Assert-UpgradeAcceptance([bool]$Condition,[string]$Message){if(!$Condition){throw $Message}}
function Read-Installed([string]$Name){
    $key=[Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($registryPath)
    if(!$key){return $null};try{return $key.GetValue($Name)}finally{$key.Dispose()}
}
function Run-Setup([string]$Exe,[int]$Expected){
    $p=Start-Process -FilePath $Exe -ArgumentList @('/S','/DESKTOP',('/D='+$target)) -WindowStyle Hidden -Wait -PassThru
    Assert-UpgradeAcceptance ($p.ExitCode -eq $Expected) ('Setup exit '+$p.ExitCode+' expected '+$Expected)
}
$oldSetup=Join-Path $root 'old-setup.exe';$newSetup=Join-Path $root 'new-setup.exe'
& (Join-Path $project 'scripts/installer.ps1') -Version $PreviousVersion -PortableArchive $PreviousPortableArchive -TestKey $testKey -Output $oldSetup | Out-Null
& (Join-Path $project 'scripts/installer.ps1') -Version $Version -PortableArchive $PortableArchive -TestKey $testKey -Output $newSetup | Out-Null
if($InterruptAfterRegistration){
 $interruptedSetup=Join-Path $root 'interrupt-setup.exe'
 & (Join-Path $project 'scripts/installer.ps1') -Version $Version -PortableArchive $PortableArchive -TestKey $testKey -Output $interruptedSetup -TestInterruptAfterRegistration | Out-Null
}
Run-Setup $oldSetup 0
. (Join-Path $project 'build/portable/Update-WebDAVMount.ps1')
$old=Read-UpgradeManifest $target $true
$oldUninstaller=Get-UpgradeHash (Join-Path $target 'uninstall.exe')
$start=Read-Installed 'StartShortcut';$desktop=Read-Installed 'DesktopShortcut'
$startHash=Get-UpgradeHash $start;$desktopHash=Get-UpgradeHash $desktop
$extra=Join-Path $target 'profiles.enc';[IO.File]::WriteAllText($extra,'synthetic configuration')
$cache=Join-Path $target 'cache/keep.txt';New-UpgradeParent $cache;[IO.File]::WriteAllText($cache,'synthetic cache')
$run=[Microsoft.Win32.Registry]::CurrentUser.CreateSubKey($runPath)
try{$run.SetValue('WebDAVMount',('"'+(Join-Path $target 'WebDAVMount.exe')+'"'));$run.SetValue('OtherApp','keep')}finally{$run.Dispose()}
$checks.Add('previous release installed in Chinese space and apostrophe path')
$lock=[IO.File]::Open((Join-Path $target 'WebDAVMount.exe'),[IO.FileMode]::Open,[IO.FileAccess]::Read,[IO.FileShare]::None)
try{Run-Setup $newSetup 7}finally{$lock.Dispose()}
Assert-UpgradeAcceptance ((Read-Installed 'DisplayVersion') -eq $PreviousVersion) 'Locked upgrade changed version'
Assert-UpgradeAcceptance ((Read-UpgradeManifest $target $true).ManifestHash -eq $old.ManifestHash) 'Locked upgrade changed files'
$checks.Add('locked executable refuses upgrade before writes')
$key=[Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($registryPath,$true)
try{$key.SetValue('DisplayVersion','999.0.0')}finally{$key.Dispose()}
Run-Setup $newSetup 7
Assert-UpgradeAcceptance ((Read-Installed 'DisplayVersion') -eq '999.0.0') 'Downgrade changed registration'
Assert-UpgradeAcceptance ((Read-UpgradeManifest $target $true).ManifestHash -eq $old.ManifestHash) 'Downgrade changed files'
$key=[Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($registryPath,$true)
try{$key.SetValue('DisplayVersion',$PreviousVersion)}finally{$key.Dispose()}
$checks.Add('downgrade refuses without changing installation')
$marker=Join-Path $target 'WebDAVMount.install';$markerText=[IO.File]::ReadAllText($marker)
[IO.File]::WriteAllText($marker,'invalid')
Run-Setup $newSetup 7
Assert-UpgradeAcceptance ([IO.File]::ReadAllText($marker) -eq 'invalid') 'Invalid marker overwritten'
[IO.File]::WriteAllText($marker,$markerText)
$checks.Add('invalid installation marker refuses without overwriting it')
$hasher=[Security.Cryptography.SHA256]::Create()
try{$lockName=([BitConverter]::ToString($hasher.ComputeHash([Text.Encoding]::UTF8.GetBytes((Get-UpgradeRoot $target).ToUpperInvariant())))).Replace('-','')}finally{$hasher.Dispose()}
$mutex=[Threading.Mutex]::new($false,('Local\WebDAVMount-Installer-'+$lockName));$owns=$mutex.WaitOne(0)
Assert-UpgradeAcceptance $owns 'Could not create upgrade contention fixture'
try{Run-Setup $newSetup 7}finally{$mutex.ReleaseMutex();$mutex.Dispose()}
Assert-UpgradeAcceptance ((Read-Installed 'DisplayVersion') -eq $PreviousVersion -and (Read-UpgradeManifest $target $true).ManifestHash -eq $old.ManifestHash) 'Concurrent upgrade refusal changed installation'
$checks.Add('another upgrade lock refuses without changing files or version')
if($InterruptAfterRegistration){
 Run-Setup $interruptedSetup 7
 $pending=@(Get-ChildItem -LiteralPath $target -Directory -Filter 'WebDAVMount-upgrade-backup-*')
 Assert-UpgradeAcceptance ($pending.Count -eq 1) 'Interrupted installer did not create exactly one journal'
 $pendingRecord=Join-Path $pending[0].FullName 'UpgradeRecord.json'
 $interrupted=Get-Content -LiteralPath $pendingRecord -Raw | ConvertFrom-Json
 $installedExe=Join-Path $target 'WebDAVMount.exe'
 Assert-UpgradeAcceptance ($interrupted.status -ceq 'prepared' -and $interrupted.registration.key -ceq $registryPath -and
    $interrupted.registration.oldVersion -ceq $PreviousVersion -and $interrupted.registration.newVersion -ceq $Version -and
    (Read-Installed 'DisplayVersion') -ceq $Version -and
    (Get-UpgradeHash $installedExe) -ceq $expectedExecutableHash) 'Installer did not stop after flushing the new registry version and replacing the executable'
 $checks.Add('real installer interrupted after publishing files and flushing the new registry version')

 $ps5=Join-Path $env:WINDIR 'System32/WindowsPowerShell/v1.0/powershell.exe'
 $updater=Join-Path $project 'build/portable/Update-WebDAVMount.ps1'
 & $ps5 -NoProfile -ExecutionPolicy Bypass -File $updater -TargetDirectory $target -RecoverOnly *> (Join-Path $root 'explicit-recovery.log')
 Assert-UpgradeAcceptance ($LASTEXITCODE -eq 0) 'Interrupted installation recovery failed'
 $recovery=Get-Content -LiteralPath $pendingRecord -Raw | ConvertFrom-Json
 $restored=Read-UpgradeManifest $target $true
 Assert-UpgradeAcceptance ($recovery.status -ceq 'recovered' -and (Read-Installed 'DisplayVersion') -ceq $PreviousVersion -and
    $restored.ManifestHash -ceq $old.ManifestHash -and
    (Get-UpgradeHash (Join-Path $target 'uninstall.exe')) -ceq $oldUninstaller) 'Recovery did not restore both the old program and its registration'
 $checks.Add('recovery restored registration version, old file manifest and uninstaller')
 Assert-UpgradeAcceptance ((Read-Installed 'StartShortcut') -ceq $start -and (Read-Installed 'DesktopShortcut') -ceq $desktop -and
    (Get-UpgradeHash $start) -ceq $startHash -and (Get-UpgradeHash $desktop) -ceq $desktopHash -and
    [IO.File]::ReadAllText($extra) -ceq 'synthetic configuration' -and [IO.File]::ReadAllText($cache) -ceq 'synthetic cache') 'Recovery changed shortcuts, configuration or cache'
 $run=[Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($runPath)
 try{
    Assert-UpgradeAcceptance ($run.GetValue('WebDAVMount') -ceq ('"'+(Join-Path $target 'WebDAVMount.exe')+'"') -and $run.GetValue('OtherApp') -ceq 'keep') 'Recovery changed startup values'
 }finally{$run.Dispose()}
 $checks.Add('recovery preserved shortcuts, startup values, configuration and cache')
}
Run-Setup $newSetup 0
Assert-UpgradeAcceptance ((Read-Installed 'DisplayVersion') -eq $Version) 'Upgrade version registration mismatch'
Assert-UpgradeAcceptance ((Read-Installed 'DisplayName') -ceq $artifactBrand) 'Upgrade display name mismatch'
$new=Read-UpgradeManifest $target $true
Assert-UpgradeAcceptance ($new.ManifestHash -ne $old.ManifestHash) 'Manifest did not change'
Assert-UpgradeAcceptance ((Get-UpgradeHash (Join-Path $target 'WebDAVMount.exe')) -ceq $expectedExecutableHash) 'Main binary is not from the selected portable package'
$backup=@(Get-ChildItem -LiteralPath $target -Directory -Filter 'WebDAVMount-upgrade-backup-*')
if($InterruptAfterRegistration){$backup=@($backup | Where-Object FullName -ne $pending[0].FullName)}
Assert-UpgradeAcceptance ($backup.Count -eq 1) 'Unexpected backup count'
$record=Get-Content -LiteralPath (Join-Path $backup[0].FullName 'UpgradeRecord.json') -Raw | ConvertFrom-Json
Assert-UpgradeAcceptance ($record.status -eq 'complete') 'Upgrade journal incomplete'
Assert-UpgradeAcceptance ((Get-UpgradeHash (Join-Path $backup[0].FullName 'uninstall.exe')) -eq $oldUninstaller) 'Old uninstaller backup mismatch'
foreach($name in $old.Files.Keys){Assert-UpgradeAcceptance ((Get-UpgradeHash (Join-Path $backup[0].FullName $name)) -eq $old.Files[$name]) ('Old backup mismatch '+$name)}
$checks.Add('cross-version upgrade installs verified payload and backs up previous files and uninstaller')
Assert-UpgradeAcceptance ((Get-UpgradeHash $start) -eq $startHash -and (Get-UpgradeHash $desktop) -eq $desktopHash) 'Shortcuts changed'
Assert-UpgradeAcceptance ([IO.File]::ReadAllText($extra) -eq 'synthetic configuration' -and [IO.File]::ReadAllText($cache) -eq 'synthetic cache') 'User files changed'
$run=[Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($runPath)
try{Assert-UpgradeAcceptance ($run.GetValue('WebDAVMount') -eq ('"'+(Join-Path $target 'WebDAVMount.exe')+'"') -and $run.GetValue('OtherApp') -eq 'keep') 'Startup registration changed'}finally{$run.Dispose()}
$checks.Add('config cache shortcut bytes and private startup values preserved')
$p=Start-Process -FilePath (Join-Path $target 'WebDAVMount.exe') -ArgumentList @('-check-dependencies','-report',(Join-Path $root 'dependencies.json')) -WindowStyle Hidden -Wait -PassThru
Assert-UpgradeAcceptance ($p.ExitCode -eq 0) 'Upgraded application dependency check failed'
$dependencies=Get-Content -LiteralPath (Join-Path $root 'dependencies.json') -Raw | ConvertFrom-Json
Assert-UpgradeAcceptance ($dependencies.version -eq $Version -and $dependencies.ready) 'Upgraded dependency report mismatch'
$checks.Add('upgraded application reports current version and ready dependencies')
$runner=Join-Path $root 'new-uninstaller.exe';Copy-Item -LiteralPath (Join-Path $target 'uninstall.exe') -Destination $runner
$deadline=[DateTime]::UtcNow.AddSeconds(15)
do{
    $p=Start-Process -FilePath $runner -ArgumentList @('/S',('_?='+$target)) -WindowStyle Hidden -Wait -PassThru
    if($p.ExitCode -ne 5){break};Start-Sleep -Milliseconds 200
}while([DateTime]::UtcNow -lt $deadline)
Assert-UpgradeAcceptance ($p.ExitCode -eq 0) 'Upgraded uninstaller failed'
Assert-UpgradeAcceptance (!(Test-Path (Join-Path $target 'WebDAVMount.exe')) -and $null -eq (Read-Installed 'InstallLocation')) 'Upgraded application not removed'
Assert-UpgradeAcceptance ((Test-Path $extra) -and (Test-Path $cache) -and (Test-Path $backup[0].FullName)) 'Uninstall removed retained data or backup'
Assert-UpgradeAcceptance (!(Test-Path $start) -and !(Test-Path $desktop)) 'Upgraded shortcuts not removed'
$run=[Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($runPath,$true)
try{Assert-UpgradeAcceptance ($null -eq $run.GetValue('WebDAVMount') -and $run.GetValue('OtherApp') -eq 'keep') 'Uninstaller startup cleanup wrong';$run.DeleteValue('OtherApp')}finally{$run.Dispose()}
[Microsoft.Win32.Registry]::CurrentUser.DeleteSubKey($runPath)
$checks.Add('new uninstaller removes new program and own startup value, preserves user files and old backup')
[ordered]@{status='PASS';version=$Version;previousVersion=$PreviousVersion;checks=$checks.ToArray();count=$checks.Count;processInterruptionAfterRegistration=[bool]$InterruptAfterRegistration;vmPowerOffTested=$false;realRegistrationChanged=$false;realShortcutsChanged=$false}|ConvertTo-Json -Depth 5|Set-Content -LiteralPath (Join-Path $root 'results.json')
Write-Output ('Installed upgrade acceptance passed: '+$root)
