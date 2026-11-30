#requires -Version 7.0
param([Parameter(Mandatory=$true)][string]$KitDirectory)
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
$project=Split-Path $PSScriptRoot -Parent
. "$env:LOCALAPPDATA\Programs\MultiPanDev\Activate.ps1"
$candidate=[IO.Path]::GetFullPath($KitDirectory)
if(!$candidate.StartsWith((Join-Path $project 'testdata')+'\',[StringComparison]::OrdinalIgnoreCase)){throw 'Only a tested project candidate may be packaged.'}
$indexPath=Join-Path $candidate '工具清单.json'
$index=[IO.File]::ReadAllText($indexPath)|ConvertFrom-Json
$version=$index.clientVersion
$toolVersion=$index.toolVersion
if($index.format -ne 'WebDAVMount-RecoveryKit-2' -or $toolVersion -ne '1.1.0' -or $version -notmatch '^\d+\.\d+\.\d+$'){throw 'Invalid kit index version.'}
$proof=[IO.File]::ReadAllText((Join-Path $candidate 'self-test-results.json'))|ConvertFrom-Json
if($proof.status -ne 'PASS_PROCESS_EXERCISE' -or $proof.caseCount -ne 13 -or $proof.guardCount -ne 6 -or $proof.physicalPowerOffTested -or
   $proof.clientImplementation -cne $version -or $proof.toolVersion -cne $toolVersion -or $proof.previousClientVersion -cne $index.previousClientVersion -or
   $proof.kitIndexSHA256 -cne (Get-FileHash -LiteralPath $indexPath).Hash -or
   @($proof.cases | Where-Object { $_.scenario -eq 'release-upgrade' -and $_.result -eq 'PASS_PROCESS_RECOVERY' }).Count -ne 1){throw 'Acceptance proof missing or incorrectly scoped.'}
$names=@($index.files|ForEach-Object{$_.name})+@('工具清单.json','SHA256SUMS.txt')
if($names.Count -ne 12){throw 'Unexpected public kit file count.'}
foreach($entry in $index.files){if($entry.name -notmatch '^[^\\/:]+$' -or $entry.name -in @('.','..') -or (Get-FileHash -LiteralPath (Join-Path $candidate $entry.name) -Algorithm SHA256).Hash.ToLowerInvariant() -cne $entry.sha256){throw 'Candidate bytes changed after build.'}}
$helperInfo=& go version -m (Join-Path $candidate 'RecoveryCheck.exe')
if($LASTEXITCODE -ne 0){throw 'Helper module inventory unavailable.'}
$clientPath=Join-Path $project "bin/WebDAVMount-$version.exe"
$clientInfo=& go version -m $clientPath
if($LASTEXITCODE -ne 0){throw 'Client module inventory unavailable.'}
$helperDeps=@($helperInfo|ForEach-Object{if($_ -match '^\s*dep\s+(\S+)\s+(\S+)'){$Matches[1]+'@'+$Matches[2]}})
$clientDeps=@($clientInfo|ForEach-Object{if($_ -match '^\s*dep\s+(\S+)\s+(\S+)'){$Matches[1]+'@'+$Matches[2]}})
if(!$helperDeps.Count -or @($helperDeps|Where-Object{$_ -notin $clientDeps}).Count){throw 'Additional helper dependency notices require review.'}
$portable="WebDAVMount-$version-windows-amd64"
$clientArchive=[IO.Compression.ZipFile]::OpenRead((Join-Path $candidate "$portable.zip"))
try{
 $stream=$clientArchive.GetEntry("$portable/WebDAVMount.exe").Open()
 try{$clientHash=[Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($stream))}
 finally{$stream.Dispose()}
}finally{$clientArchive.Dispose()}
if($clientHash -cne (Get-FileHash -LiteralPath $clientPath).Hash){throw 'Client used for dependency inventory differs from the bundled version.'}
$homeDirectory='F:\WebDAVMount\断电验收工具'
$delivery=Join-Path $homeDirectory $toolVersion
$archive=Join-Path $homeDirectory "WebDAVMount-$version-recovery-kit-$toolVersion.zip"
if((Test-Path -LiteralPath $delivery) -or (Test-Path -LiteralPath $archive)){throw 'Preserve existing tool delivery.'}
[IO.Directory]::CreateDirectory($delivery)|Out-Null
foreach($name in $names){Copy-Item -LiteralPath (Join-Path $candidate $name) -Destination (Join-Path $delivery $name)}
Compress-Archive -LiteralPath $delivery -DestinationPath $archive -CompressionLevel Optimal
Add-Type -AssemblyName System.IO.Compression.FileSystem
$zip=[IO.Compression.ZipFile]::OpenRead($archive)
try{
 $files=@($zip.Entries|Where-Object{$_.Name})
 if($files.Count -ne $names.Count){throw 'Archive contains unexpected files.'}
 $prefix="$toolVersion/"
 foreach($entry in $files){
  $relative=$entry.FullName.Replace('\','/')
  if(!$relative.StartsWith($prefix,[StringComparison]::Ordinal) -or $relative.Substring($prefix.Length) -notin $names){throw 'Archive contains non-public test data.'}
  $stream=$entry.Open();$sha=[Security.Cryptography.SHA256]::Create()
  try{$actual=([BitConverter]::ToString($sha.ComputeHash($stream))).Replace('-','').ToLowerInvariant()}finally{$sha.Dispose();$stream.Dispose()}
  $expected=(Get-FileHash -LiteralPath (Join-Path $delivery $relative.Substring($prefix.Length))).Hash.ToLowerInvariant()
  if($actual -cne $expected){throw 'Archive bytes mismatch.'}
 }
}finally{$zip.Dispose()}
$archiveHash=(Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash.ToLowerInvariant()
[IO.File]::WriteAllText(($archive+'.sha256'),($archiveHash+'  '+[IO.Path]::GetFileName($archive)),[Text.UTF8Encoding]::new($false))
$report=[ordered]@{status='PASS_LOCAL_RECOVERY_KIT';toolVersion=$toolVersion;clientVersion=$version;previousClientVersion=$index.previousClientVersion;clientReleaseRebuilt=$false;candidate=$candidate;delivery=$delivery;archive=$archive;archiveSHA256=$archiveHash;files=$names.Count;processCases=$proof.caseCount;protectionCases=$proof.guardCount;physicalPowerLossTested=$false;manualVMActionRequired=$true;noAutomaticPowerCommands=$true;testRunsAndLogsExcluded=$true;sourceCompanionPreserved=$true;additionalGoDependencies=@();clientEXESHA256=$clientHash.ToLowerInvariant()}
$report|ConvertTo-Json -Depth 8|Set-Content -LiteralPath (Join-Path $project "testdata/final-vm-recovery-kit-$toolVersion.json") -Encoding UTF8
Write-Output ('Recovery kit packaged and verified: '+$archive)
