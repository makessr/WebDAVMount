#requires -Version 7.0
$ErrorActionPreference='Stop'
$project=Split-Path $PSScriptRoot -Parent
$runner=Join-Path $PSScriptRoot 'verify-public-update.ps1'
$root=Join-Path $project ('testdata/public-runner-tests-'+[guid]::NewGuid().ToString('N'))
[IO.Directory]::CreateDirectory($root)|Out-Null
$global:wdmRunnerCalls=@();$global:wdmRunnerMode='normal'
# An isolated fake test process: no network and no installer invocation.
function go {
 $global:wdmRunnerCalls+=,@($args)
 if($global:wdmRunnerMode -eq 'fail'){$global:LASTEXITCODE=1;return}
 if($args -contains '^TestPublicUpdateInventoryAcceptance$'){
  @{publishedVersion=$(if($env:WEBDAVMOUNT_PUBLIC_UPDATE_LEGACY_BRIDGE -eq '1'){'0.72.6'}elseif($global:wdmRunnerMode -eq 'wrong'){'0.1.0'}else{'0.25.3'})}|ConvertTo-Json|Set-Content $env:WEBDAVMOUNT_PUBLIC_UPDATE_INVENTORY_REPORT
 }else{
  @{publishedVersion='0.25.3';result='PASS_RESUMABLE_PRODUCTION_DOWNLOADER'}|ConvertTo-Json|Set-Content $env:WEBDAVMOUNT_PUBLIC_UPDATE_RESUMABLE_REPORT
 }
 $global:LASTEXITCODE=0
}
$name='WEBDAVMOUNT_PUBLIC_UPDATE_DOWNLOAD';$old=[Environment]::GetEnvironmentVariable($name,'Process')
try{
 $env:WEBDAVMOUNT_PUBLIC_UPDATE_DOWNLOAD='original-sentinel'
 $p=& $runner -Plan;if($p.downloadEnabled -or $p.downloadTestTimeout -ne '35m'){throw 'Unsafe default plan'}
 & $runner -ExpectedVersion 0.25.3 -ReportDirectory (Join-Path $root 'metadata')|Out-Null
 if($global:wdmRunnerCalls.Count -ne 1 -or $env:WEBDAVMOUNT_PUBLIC_UPDATE_DOWNLOAD -ne 'original-sentinel'){throw 'Default downloaded or environment not restored'}
 $global:wdmRunnerCalls=@()
 & $runner -LegacyBridge -ReportDirectory (Join-Path $root 'bridge')|Out-Null
 if($global:wdmRunnerCalls.Count -ne 1){throw 'Legacy bridge should only check inventory'}
 foreach($invalid in @(@{LegacyBridge=$true;Download=$true},@{LegacyBridge=$true;ExpectedVersion='0.72.7'})){
  $refused=$false;try{& $runner @invalid -Plan|Out-Null}catch{$refused=$true}
  if(!$refused){throw 'Invalid legacy bridge options were accepted'}
 }
 $global:wdmRunnerCalls=@()
 & $runner -Download -ExpectedVersion 0.25.3 -ReportDirectory (Join-Path $root 'download')|Out-Null
 if($global:wdmRunnerCalls.Count -ne 2 -or $global:wdmRunnerCalls[1] -notcontains '35m'){throw 'Missing explicit download timeout'}
 foreach($mode in @('wrong','fail')){
  $global:wdmRunnerMode=$mode;$global:wdmRunnerCalls=@();$target=Join-Path $root $mode;$refused=$false
  try{& $runner -Download -ExpectedVersion 0.25.3 -ReportDirectory $target|Out-Null}catch{$refused=$true}
  if(!$refused -or $global:wdmRunnerCalls.Count -ne 1 -or (Get-Content (Join-Path $target 'results.json') -Raw|ConvertFrom-Json).status -ne 'FAIL' -or $env:WEBDAVMOUNT_PUBLIC_UPDATE_DOWNLOAD -ne 'original-sentinel'){throw 'Failure gate/report/environment broken'}
 }
 $refused=$false;try{& $runner -ReportDirectory (Join-Path $root 'metadata')|Out-Null}catch{$refused=$true};if(!$refused){throw 'Existing evidence overwritten'}
 @{status='PASS';checks=@('default metadata only','legacy bridge uses a fixed version and metadata only','explicit 35m download budget','version mismatch blocks download','failed process cannot pass','existing evidence preserved','environment restored');networkUsed=$false}|ConvertTo-Json|Set-Content (Join-Path $root 'results.json')
 Write-Output ('Runner checks passed: '+$root)
}finally{[Environment]::SetEnvironmentVariable($name,$old,'Process')}
