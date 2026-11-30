#requires -Version 7.0
param([switch]$Download,[switch]$Plan,[switch]$LegacyBridge,[string]$ExpectedVersion,[string]$ReportDirectory,
      [ValidateSet('amd64','arm64')][string]$Architecture='amd64')
$ErrorActionPreference='Stop'
$project=Split-Path $PSScriptRoot -Parent
if($LegacyBridge){
 if($Architecture -cne 'amd64'){throw 'Legacy bridge only supports AMD64'}
 if($Download){throw 'Legacy bridge mode checks metadata only; use the installed old client for download acceptance'}
 if($ExpectedVersion -and $ExpectedVersion -cne '0.72.6'){throw 'The legacy bridge is fixed at version 0.72.6'}
 $ExpectedVersion='0.72.6'
}
if(!$ExpectedVersion){$source=[IO.File]::ReadAllText((Join-Path $project 'desktop/windows/version.go'));if($source -notmatch 'const appVersion = "([0-9]+\.[0-9]+\.[0-9]+)"'){throw 'Cannot read client version'};$ExpectedVersion=$Matches[1]}
if($ExpectedVersion -notmatch '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'){throw 'Invalid expected version'}
$planData=[ordered]@{expectedVersion=$ExpectedVersion;architecture=$Architecture;legacyBridge=[bool]$LegacyBridge;metadataTimeout='3m';downloadEnabled=[bool]$Download;downloadTestTimeout='35m';productDownloadTimeout='30m';installerExecuted=$false}
if($Plan){return [pscustomobject]$planData}
if(!$ReportDirectory){$ReportDirectory=Join-Path $project ('testdata/public-acceptance-'+[guid]::NewGuid().ToString('N'))}
$ReportDirectory=[IO.Path]::GetFullPath($ReportDirectory)
if(Test-Path -LiteralPath $ReportDirectory){throw 'Report directory already exists'}
[IO.Directory]::CreateDirectory($ReportDirectory)|Out-Null
$names=@('WEBDAVMOUNT_PUBLIC_UPDATE_ARCHITECTURE','WEBDAVMOUNT_PUBLIC_UPDATE_INVENTORY','WEBDAVMOUNT_PUBLIC_UPDATE_INVENTORY_REPORT','WEBDAVMOUNT_PUBLIC_UPDATE_LEGACY_BRIDGE','WEBDAVMOUNT_PUBLIC_UPDATE_ACCEPTANCE','WEBDAVMOUNT_PUBLIC_UPDATE_DOWNLOAD','WEBDAVMOUNT_PUBLIC_UPDATE_SINGLE_STREAM','WEBDAVMOUNT_PUBLIC_UPDATE_SINGLE_REPORT','WEBDAVMOUNT_PUBLIC_UPDATE_RESUMABLE','WEBDAVMOUNT_PUBLIC_UPDATE_RESUMABLE_REPORT')
$saved=@{};foreach($name in $names){$saved[$name]=[Environment]::GetEnvironmentVariable($name,'Process');[Environment]::SetEnvironmentVariable($name,$null,'Process')}
Push-Location $project
try{
 $env:WEBDAVMOUNT_PUBLIC_UPDATE_ARCHITECTURE=$Architecture
 $env:WEBDAVMOUNT_PUBLIC_UPDATE_INVENTORY='1'
 if($LegacyBridge){$env:WEBDAVMOUNT_PUBLIC_UPDATE_LEGACY_BRIDGE='1'}
 $env:WEBDAVMOUNT_PUBLIC_UPDATE_INVENTORY_REPORT=Join-Path $ReportDirectory 'inventory.json'
 & go test -timeout 3m -count=1 -run '^TestPublicUpdateInventoryAcceptance$' -v ./desktop/windows *> (Join-Path $ReportDirectory 'inventory.log')
 if($LASTEXITCODE -ne 0){throw 'Public inventory test failed; see inventory.log'}
 $inventory=Get-Content -LiteralPath $env:WEBDAVMOUNT_PUBLIC_UPDATE_INVENTORY_REPORT -Raw|ConvertFrom-Json
 if($inventory.publishedVersion -cne $ExpectedVersion -or $inventory.architecture -cne $Architecture){throw 'Published version or architecture differs from the plan; download not started'}
 if($Download){
  $env:WEBDAVMOUNT_PUBLIC_UPDATE_RESUMABLE='1'
  $env:WEBDAVMOUNT_PUBLIC_UPDATE_RESUMABLE_REPORT=Join-Path $ReportDirectory 'download.json'
  & go test -timeout 35m -count=1 -run '^TestPublicResumableDownloadAcceptance$' -v ./desktop/windows *> (Join-Path $ReportDirectory 'download.log')
  if($LASTEXITCODE -ne 0){throw 'Public download test failed; see download.log'}
  $downloadReport=Get-Content -LiteralPath $env:WEBDAVMOUNT_PUBLIC_UPDATE_RESUMABLE_REPORT -Raw|ConvertFrom-Json
  if($downloadReport.publishedVersion -cne $ExpectedVersion -or $downloadReport.result -ne 'PASS_RESUMABLE_PRODUCTION_DOWNLOADER'){throw 'Download acceptance report does not match expected release'}
 }
 [ordered]@{status='PASS';plan=$planData;downloadPerformed=[bool]$Download;reportDirectory=$ReportDirectory}|ConvertTo-Json -Depth 4|Set-Content -LiteralPath (Join-Path $ReportDirectory 'results.json')
 Write-Output ('Public update acceptance passed: '+$ReportDirectory)
}catch{
 [ordered]@{status='FAIL';plan=$planData;error=$_.Exception.Message}|ConvertTo-Json -Depth 4|Set-Content -LiteralPath (Join-Path $ReportDirectory 'results.json')
 throw
}finally{
 Pop-Location
 foreach($name in $names){[Environment]::SetEnvironmentVariable($name,$saved[$name],'Process')}
}
