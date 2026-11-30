#requires -Version 7.0
param([string]$Destination,[string]$PreviousVersion='0.72.3')
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
$project=Split-Path $PSScriptRoot -Parent
Set-Location $project
. "$env:LOCALAPPDATA\Programs\MultiPanDev\Activate.ps1"
if([IO.File]::ReadAllText((Join-Path $project 'desktop/windows/version.go')) -notmatch 'const appVersion = "(\d+\.\d+\.\d+)"'){throw 'Cannot determine client implementation version.'}
$version=$Matches[1]
if($PreviousVersion -notmatch '^\d+\.\d+\.\d+$' -or [version]$PreviousVersion -ge [version]$version){throw 'Choose an earlier versioned trial package.'}
$portable="WebDAVMount-$version-windows-amd64"
$previous="WebDAVMount-$PreviousVersion-windows-amd64"
$artifactNames=@("$portable.zip","$previous.zip","WebDAVMount-$version-reviewed-dependency-sources.zip")
if(!$Destination){$Destination=Join-Path $project ('testdata\vmkit-'+[guid]::NewGuid().ToString('N').Substring(0,8))}
$Destination=[IO.Path]::GetFullPath($Destination)
if(Test-Path -LiteralPath $Destination){throw 'Kit destination already exists; preserve it.'}
[IO.Directory]::CreateDirectory($Destination)|Out-Null
go test -c -trimpath -ldflags '-s -w' -o (Join-Path $Destination 'RecoveryCheck.exe') ./desktop/windows
if($LASTEXITCODE -ne 0){throw 'Recovery helper compilation failed'}
$text=[IO.File]::ReadAllText((Join-Path $project 'build/recovery-kit/验收.ps1'))
[IO.File]::WriteAllText((Join-Path $Destination 'Run-Check.ps1'),$text,[Text.UTF8Encoding]::new($true))
Copy-Item -LiteralPath (Join-Path $project 'build/recovery-kit/使用说明.md') -Destination $Destination
foreach($name in $artifactNames){
 $fromVersion=if($name -eq "$previous.zip"){$PreviousVersion}else{$version}
 $folder=Join-Path (Split-Path $project -Parent) "试用交付/$fromVersion"
 $file=Join-Path $folder $name
 $expected=@(Get-Content -LiteralPath (Join-Path $folder 'SHA256SUMS.txt') | Where-Object { $_ -match ('^[0-9a-f]{64}  '+[regex]::Escape($name)+'$') })
 if($expected.Count -ne 1 -or $expected[0].Substring(0,64) -ne (Get-FileHash -LiteralPath $file).Hash){throw "Trial artifact integrity failure: $name"}
 Copy-Item -LiteralPath $file -Destination $Destination
}
$engineSHA256=(Get-FileHash -LiteralPath (Join-Path $project 'bin/rclone.exe')).Hash.ToLowerInvariant()
foreach($name in @($previous,$portable)){
 $archive=[IO.Compression.ZipFile]::OpenRead((Join-Path $Destination "$name.zip"))
 try{
  $engineEntry=$archive.GetEntry("$name/rclone.exe")
  $engineStream=$engineEntry.Open()
  try{$engineHash=[Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($engineStream))}
  finally{$engineStream.Dispose()}
  if($engineHash -ne $engineSHA256){throw 'Trial packages must share the verified engine and source companion.'}
  if($name -eq $portable){
   $entry=$archive.GetEntry("$portable/Update-WebDAVMount.ps1")
   [IO.Compression.ZipFileExtensions]::ExtractToFile($entry,(Join-Path $Destination 'Update-WebDAVMount.ps1'),$false)
  }
 }finally{$archive.Dispose()}
}
$updaterHash=(Get-FileHash -LiteralPath (Join-Path $Destination 'Update-WebDAVMount.ps1')).Hash
if($updaterHash -ne (Get-FileHash -LiteralPath (Join-Path $project 'build/portable/Update-WebDAVMount.ps1')).Hash){throw 'Project updater differs from the verified current trial artifact.'}
foreach($item in @(@('Start-Cache.cmd','-Action Start -Scenario cache -Phase published'),@('Start-Upgrade.cmd','-Action Start -Scenario release-upgrade -Phase WebDAVMount.exe'),@('Verify.cmd','-Action Verify'))){
 $text="@echo off`r`npowershell.exe -NoProfile -ExecutionPolicy Bypass -File `"%~dp0Run-Check.ps1`" "+$item[1]+"`r`npause`r`n"
 [IO.File]::WriteAllText((Join-Path $Destination $item[0]),$text,[Text.Encoding]::ASCII)
}
$files=@(Get-ChildItem -LiteralPath $Destination -File | Sort-Object Name | ForEach-Object{[ordered]@{name=$_.Name;sha256=(Get-FileHash -LiteralPath $_.FullName -Algorithm SHA256).Hash.ToLowerInvariant()}})
$index=[ordered]@{format='WebDAVMount-RecoveryKit-2';toolVersion='1.1.0';clientVersion=$version;previousClientVersion=$PreviousVersion;engineSHA256=$engineSHA256;files=$files;automaticPowerCommands=$false;syntheticUserDataOnly=$true;physicalPowerLossValidated=$false}
[IO.File]::WriteAllText((Join-Path $Destination '工具清单.json'),($index|ConvertTo-Json -Depth 8),[Text.UTF8Encoding]::new($true))
$lines=Get-ChildItem -LiteralPath $Destination -File | Sort-Object Name | ForEach-Object{(Get-FileHash -LiteralPath $_.FullName -Algorithm SHA256).Hash.ToLowerInvariant()+'  '+$_.Name}
[IO.File]::WriteAllLines((Join-Path $Destination 'SHA256SUMS.txt'),$lines,[Text.UTF8Encoding]::new($false))
Write-Output ('Recovery kit built: '+$Destination)
