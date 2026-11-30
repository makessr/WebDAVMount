#requires -Version 7.0
param([Parameter(Mandatory=$true)][string]$KitDirectory)
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
$kit=[IO.Path]::GetFullPath($KitDirectory)
$project=Split-Path $PSScriptRoot -Parent
if(!$kit.StartsWith((Join-Path $project 'testdata')+'\',[StringComparison]::OrdinalIgnoreCase)){throw 'Self-test requires a fresh candidate under project testdata.'}
$ps5=Join-Path $env:WINDIR 'System32\WindowsPowerShell\v1.0\powershell.exe'
$script=Join-Path $kit 'Run-Check.ps1'
$index=Get-Content -LiteralPath (Join-Path $kit '工具清单.json') -Raw | ConvertFrom-Json
$records=[Collections.Generic.List[object]]::new()
& (Join-Path $kit 'RecoveryCheck.exe') *> (Join-Path $kit 'guard-direct-exe.log')
if($LASTEXITCODE -ne 2){throw 'Direct helper launch was not refused'}
function Invoke-Kit([string[]]$Arguments,[string]$Log,[int]$Expected=0){
 & $ps5 -NoProfile -ExecutionPolicy Bypass -File $script @Arguments *> $Log
 if($LASTEXITCODE -ne $Expected){Get-Content -LiteralPath $Log -Tail 20;throw ('Kit self-test exit '+$LASTEXITCODE+' expected '+$Expected)}
}
function Prepare-Case([string]$Scenario,[string]$Phase,[string]$Label){
 Invoke-Kit @('-Action','Prepare','-Scenario',$Scenario,'-Phase',$Phase) (Join-Path $kit ($Label+'-prepare.log'))
 return (Get-ChildItem -LiteralPath (Join-Path $kit 'runs') -Directory|Sort-Object LastWriteTime -Descending|Select-Object -First 1).Name
}
$i=0
foreach($scenario in @('cache','upgrade','release-upgrade')){
 $phases=@('ready','published','settings','engine','history','finished')
 if($scenario -eq 'upgrade'){$phases=@('prepared','entry-moved','rclone.exe','SHA256SUMS.txt','WebDAVMount.exe','complete')}
 if($scenario -eq 'release-upgrade'){$phases=@('WebDAVMount.exe')}
 foreach($phase in $phases){
  $i++;$label='case-'+$i
  $id=Prepare-Case $scenario $phase $label
  $expected=0;if($scenario -ne 'cache'){$expected=91}
  Invoke-Kit @('-Action','Arm','-RunID',$id,'-Mode','Process') (Join-Path $kit ($label+'-arm.log')) $expected
  $run=Join-Path $kit ('runs\'+$id)
  if($scenario -eq 'release-upgrade'){
   $oldExe=Get-FileHash -LiteralPath (Join-Path $run 'old/WebDAVMount.exe')
   $newExe=Get-FileHash -LiteralPath (Join-Path $run 'new/WebDAVMount.exe')
   if($oldExe.Hash -cne $newExe.Hash){throw 'Real update entry point was not replaced before interruption'}
  }
  Invoke-Kit @('-Action','Verify','-RunID',$id) (Join-Path $kit ($label+'-verify.log'))
  $file=Get-ChildItem -LiteralPath (Join-Path $kit ('runs\'+$id)) -File -Filter 'result-*.json'|Select-Object -First 1
  $result=[IO.File]::ReadAllText($file.FullName)|ConvertFrom-Json
  if($result.status -ne 'PASS_PROCESS_RECOVERY' -or $result.bootChanged -or $result.physicalPowerOffProven -or $result.waitExpired){throw 'Process exercise falsely claimed physical reboot/power loss'}
  if($result.clientImplementation -cne $index.clientVersion -or ($scenario -eq 'release-upgrade' -and (!$result.realPortablePackages -or $result.previousClientVersion -cne $index.previousClientVersion))){throw 'Process exercise reported the wrong release version'}
  $records.Add([ordered]@{scenario=$scenario;phase=$phase;runID=$id;result=$result.status;physicalPowerOffProven=$false})
 }
}
# Manifest protection, invalid IDs, source/profile tampering and directory escape.
$readme=Join-Path $kit '使用说明.md';$before=[IO.File]::ReadAllBytes($readme)
try{
 [IO.File]::WriteAllText($readme,'synthetic tamper')
 Invoke-Kit @('-Action','List') (Join-Path $kit 'guard-integrity.log') 1
}finally{[IO.File]::WriteAllBytes($readme,$before)}
Invoke-Kit @('-Action','Arm','-RunID','..\outside','-Mode','Process') (Join-Path $kit 'guard-traversal.log') 1
$id=Prepare-Case 'cache' 'settings' 'guard-profiles'
$profile=Join-Path $kit ('runs\'+$id+'\state\profiles.enc')
[IO.File]::WriteAllText($profile,'synthetic corruption')
Invoke-Kit @('-Action','Arm','-RunID',$id,'-Mode','Process') (Join-Path $kit 'guard-profiles.log') 1
if([IO.File]::ReadAllText((Join-Path $kit 'guard-profiles.log')) -notmatch 'fixture profiles changed before engine startup'){throw 'Profiles were not rejected before engine startup'}
$id=Prepare-Case 'cache' 'settings' 'guard-cache-path'
$config=Join-Path $kit ('runs\'+$id+'\state\cache-settings.json')
$outside=Join-Path $project ('testdata\vmkit-outside-'+[guid]::NewGuid().ToString('N'))
[IO.File]::WriteAllText($config,(@{baseDir=$outside;maxGiB=2}|ConvertTo-Json),[Text.UTF8Encoding]::new($false))
Invoke-Kit @('-Action','Arm','-RunID',$id,'-Mode','Process') (Join-Path $kit 'guard-cache-path.log') 1
if((Test-Path -LiteralPath $outside) -or [IO.File]::ReadAllText((Join-Path $kit 'guard-cache-path.log')) -notmatch 'fixture cache settings escaped owned directories'){throw 'Cache path guard failed'}
$id=Prepare-Case 'upgrade' 'prepared' 'guard-expired'
Invoke-Kit @('-Action','Arm','-RunID',$id,'-Mode','Process') (Join-Path $kit 'guard-expired-arm.log') 91
[IO.File]::WriteAllText((Join-Path $kit ('runs\'+$id+'\WAIT_EXPIRED.json')),'{"synthetic":true}')
Invoke-Kit @('-Action','Verify','-RunID',$id) (Join-Path $kit 'guard-expired.log') 1
$indexHash=(Get-FileHash -LiteralPath (Join-Path $kit '工具清单.json')).Hash
[ordered]@{status='PASS_PROCESS_EXERCISE';toolVersion=$index.toolVersion;clientImplementation=$index.clientVersion;previousClientVersion=$index.previousClientVersion;kitIndexSHA256=$indexHash;powershell='Windows PowerShell 5.1';cases=$records;caseCount=$records.Count;guardCount=6;physicalPowerOffTested=$false;realClientInstallChanged=$false;realProfilesRead=$false;automaticPowerCommands=$false;scope='Process exit exercises only. VM hard power-off remains manual.'}|ConvertTo-Json -Depth 10|Set-Content -LiteralPath (Join-Path $kit 'self-test-results.json') -Encoding UTF8
Write-Output ('Recovery kit: 13 process exercises and 6 protection checks passed: '+$kit)
