param([string]$EvidenceDirectory)
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
$project=Split-Path $PSScriptRoot -Parent
if(!$EvidenceDirectory){$EvidenceDirectory=Join-Path $project ('testdata\upgrade-recovery-'+[guid]::NewGuid().ToString('N'))}
# Existing tests also provide isolated synthetic package constructors.
. (Join-Path $PSScriptRoot 'test-update.ps1') -EvidenceDirectory $EvidenceDirectory
$recoveryResults=[Collections.Generic.List[object]]::new()
$child=Join-Path $EvidenceDirectory 'interrupt.ps1'
@'
param($Updater,$Source,$Target,$Phase,$RegistryKey)
$ErrorActionPreference='Stop'
. $Updater
$registration=$null
if($RegistryKey){$registration=@{key=$RegistryKey;oldVersion='1.0.0';newVersion='2.0.0'}}
Invoke-WebDAVMountUpdate -Source $Source -Target $Target -Registration $registration -CommitPoint {param($Point) if($Point -eq $Phase){[Environment]::Exit(91)}} -AfterInstall {
 param($Name)
 if($Name -eq $Phase){[Environment]::Exit(91)}
} -BeforeComplete {
 if($Phase -eq 'registration'){
  $base=[Microsoft.Win32.RegistryKey]::OpenBaseKey([Microsoft.Win32.RegistryHive]::CurrentUser,[Microsoft.Win32.RegistryView]::Registry64)
  $key=$base.OpenSubKey($RegistryKey,$true);$key.SetValue('DisplayVersion','2.0.0');$key.Flush();$key.Dispose();$base.Dispose()
  [Environment]::Exit(91)
 }
} | Out-Null
throw 'Requested interruption did not happen'
'@ | Set-Content -LiteralPath $child -Encoding UTF8
$updater=Join-Path $project 'build\portable\Update-WebDAVMount.ps1'
$index=0
foreach($phase in @('prepared','entry-moved','rclone.exe','THIRD_PARTY_NOTICES.txt','SHA256SUMS.txt','WebDAVMount.exe','torn','corrupt-backup','registration','complete','recovery-resume')){
 $index++
 $old=New-TestPackage ('recovery-old-'+$index) 'old' $false
 $new=New-TestPackage ('recovery-new-'+$index) 'new' $true
 $before=Read-UpgradeManifest $old $false
 $marker=Join-Path $old 'user.txt';[IO.File]::WriteAllText($marker,'must remain')
 $keyName=$null;$base=$null
 try{
  if($phase -eq 'registration'){
   $keyName='Software\WebDAVMount\Tests\Installer-'+[guid]::NewGuid().ToString('N')
   $base=[Microsoft.Win32.RegistryKey]::OpenBaseKey([Microsoft.Win32.RegistryHive]::CurrentUser,[Microsoft.Win32.RegistryView]::Registry64)
   $k=$base.CreateSubKey($keyName);$k.SetValue('InstallLocation',$old);$k.SetValue('DisplayVersion','1.0.0');$k.Flush();$k.Dispose()
  }
  $stopAt=$phase;if($phase -in @('torn','corrupt-backup')){$stopAt='rclone.exe'}
  if($phase -eq 'recovery-resume'){$stopAt='WebDAVMount.exe'}
  $childArgs=@('-NoProfile','-ExecutionPolicy','Bypass','-File',$child,'-Updater',$updater,'-Source',$new,'-Target',$old,'-Phase',$stopAt)
  if($keyName){$childArgs+=@('-RegistryKey',$keyName)}
  & "$env:WINDIR\System32\WindowsPowerShell\v1.0\powershell.exe" @childArgs
  if($LASTEXITCODE -ne 91){throw ('Child did not terminate at commit point: '+$phase+'; exit='+$LASTEXITCODE)}
  $backup=@(Get-ChildItem -LiteralPath $old -Directory -Filter 'WebDAVMount-upgrade-backup-*')[0].FullName
  $record=Get-Content -LiteralPath (Join-Path $backup 'UpgradeRecord.json') -Raw|ConvertFrom-Json
  if($phase -eq 'complete'){
   Assert-UpdateTest ($record.status -eq 'complete') 'Durable complete record missing'
   $expected=Read-UpgradeManifest $new $true
   $mutex=Get-UpgradeMutex $old
   try{Restore-PendingUpgradeLocked $old;Restore-PendingUpgradeLocked $old}finally{$mutex.ReleaseMutex();$mutex.Dispose()}
   $installed=Read-UpgradeManifest $old $true
   Assert-UpdateTest ($installed.ManifestHash -eq $expected.ManifestHash) 'Recovery rolled back an already completed update'
   Assert-UpdateTest ([IO.File]::ReadAllText($marker) -eq 'must remain') 'User file changed'
   $recoveryResults.Add([ordered]@{phase=$phase;result='PASS';abruptProcessExit=$true;userFilePreserved=$true;committedVersionPreserved=$true})
   continue
  }
  Assert-UpdateTest ($record.status -eq 'prepared') 'Durable prepared record missing'
  Test-Rejected 'check only requires explicit recovery' {Restore-PendingUpgradeLocked $old -ValidateOnly}
  if($phase -eq 'corrupt-backup'){
   [IO.File]::WriteAllText((Join-Path $backup 'rclone.exe'),'corrupted')
   $currentHash=Get-UpgradeHash (Join-Path $old 'rclone.exe')
   Test-Rejected 'corrupt backup refuses recovery' {Restore-PendingUpgradeLocked $old}
   Assert-UpdateTest ((Get-UpgradeHash (Join-Path $old 'rclone.exe')) -eq $currentHash) 'Corrupt backup changed current files'
  }else{
   if($phase -eq 'torn'){[IO.File]::WriteAllText((Join-Path $old 'rclone.exe'),'torn-current-bytes')}
   $mutex=Get-UpgradeMutex $old
   try{
    if($phase -eq 'recovery-resume'){
     # Seed the on-disk state of a recovery interrupted after one file was restored.
     $items=@($record.files|ForEach-Object {[pscustomobject]@{Name=$_.name;OldHash=$_.oldHash;Hash=$_.newHash;BackupOnly=$_.backupOnly}})
     Write-UpgradeRecord $backup 'recovering' $items $null
     Copy-UpgradeDurable (Join-Path $backup 'rclone.exe') (Join-Path $old 'rclone.exe')
     Assert-UpdateTest ((Get-UpgradeHash (Join-Path $old 'rclone.exe')) -eq $before.Files['rclone.exe']) 'Fixture did not restore rclone'
     Assert-UpdateTest ((Get-UpgradeHash (Join-Path $old 'WebDAVMount.exe')) -ne $before.Files['WebDAVMount.exe']) 'Fixture did not leave the entry point from the new release'
    }
    Restore-PendingUpgradeLocked $old
    Restore-PendingUpgradeLocked $old
   }finally{$mutex.ReleaseMutex();$mutex.Dispose()}
   $restored=Read-UpgradeManifest $old $false
   Assert-UpdateTest ($restored.ManifestHash -eq $before.ManifestHash) 'Old manifest not restored'
   if($phase -eq 'recovery-resume'){
    Assert-UpdateTest (!(Test-Path -LiteralPath (Join-Path $old 'licenses/fixture/THIRD-PARTY-LICENSE'))) 'Recovery left a new-only file'
    Assert-UpdateTest ((Get-Content -LiteralPath (Join-Path $backup 'UpgradeRecord.json') -Raw|ConvertFrom-Json).status -eq 'recovered') 'Recovery journal was not finalized'
   }
   if($phase -eq 'torn'){
    $conflicts=@(Get-ChildItem -LiteralPath (Join-Path $backup 'recovery-conflicts') -Recurse -File)
    Assert-UpdateTest ($conflicts.Count -eq 1 -and [IO.File]::ReadAllText($conflicts[0].FullName) -eq 'torn-current-bytes') 'Torn bytes not preserved'
   }
   if($keyName){$k=$base.OpenSubKey($keyName);try{Assert-UpdateTest ($k.GetValue('DisplayVersion') -eq '1.0.0') 'Registration not restored'}finally{$k.Dispose()}}
   $retry=Invoke-WebDAVMountUpdate -Source $new -Target $old
   Assert-UpdateTest ($retry.Status -eq 'updated') 'Retry after recovery failed'
  }
  Assert-UpdateTest ([IO.File]::ReadAllText($marker) -eq 'must remain') 'User file changed'
  $recoveryResults.Add([ordered]@{phase=$phase;result='PASS';abruptProcessExit=$true;userFilePreserved=$true})
 }finally{if($base){$base.DeleteSubKeyTree($keyName,$false);$base.Dispose()}}
}
[ordered]@{status='PASS';cases=$recoveryResults;scope='Synthetic packages, Windows PowerShell 5.1 abrupt process exit. Not physical power loss or firmware flush validation.'}|ConvertTo-Json -Depth 8|Set-Content -LiteralPath (Join-Path $EvidenceDirectory 'recovery-results.json') -Encoding UTF8
Write-Output ('Upgrade interruption recovery passed: '+$EvidenceDirectory)
