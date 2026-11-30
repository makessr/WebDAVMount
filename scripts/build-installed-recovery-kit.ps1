#requires -Version 7.0
param([Parameter(Mandatory=$true)][string]$Destination,
      [string]$PreviousVersion='0.72.3',[string]$Version='0.72.4')
$ErrorActionPreference='Stop'
$project=Split-Path $PSScriptRoot -Parent
$Destination=[IO.Path]::GetFullPath($Destination)
if((Test-Path -LiteralPath $Destination) -or $PreviousVersion -notmatch '^\d+\.\d+\.\d+$' -or
   $Version -notmatch '^\d+\.\d+\.\d+$' -or [version]$PreviousVersion -ge [version]$Version){throw 'Choose a fresh destination and two increasing release versions.'}
. (Join-Path $project 'build/portable/Update-WebDAVMount.ps1')
function Read-Trial([string]$Release){
 $name="WebDAVMount-$Release-windows-amd64"
 $dist=Join-Path $project "dist/$name.zip"
 $trial=Join-Path (Split-Path $project -Parent) "试用交付/$Release"
 $line=@(Get-Content -LiteralPath (Join-Path $trial 'SHA256SUMS.txt') | Where-Object {$_ -match ('^[a-f0-9]{64}  '+[regex]::Escape("$name.zip")+'$')})
 if($line.Count -ne 1 -or (Get-UpgradeHash $dist) -cne $line[0].Substring(0,64)){throw "Trial portable archive differs from its delivery checksum $Release"}
 $zip=[IO.Compression.ZipFile]::OpenRead($dist)
 try{
  $stream=$zip.GetEntry("$name/SHA256SUMS.txt").Open()
  try{$hash=[Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($stream)).ToLowerInvariant()}finally{$stream.Dispose()}
  if($Release -eq $Version){
   $updater=$zip.GetEntry("$name/Update-WebDAVMount.ps1")
   [IO.Compression.ZipFileExtensions]::ExtractToFile($updater,(Join-Path $Destination 'Update-WebDAVMount.ps1'),$false)
  }
  return $hash
 }finally{$zip.Dispose()}
}
[IO.Directory]::CreateDirectory($Destination) | Out-Null
$previousManifest=Read-Trial $PreviousVersion
$currentManifest=Read-Trial $Version
$testKey='Installer-'+[guid]::NewGuid().ToString('N')
$builder=Join-Path $PSScriptRoot 'installer.ps1'
$installers=@(
 @{Version=$PreviousVersion;Output=(Join-Path $Destination '旧版测试安装包.exe')},
 @{Version=$Version;Output=(Join-Path $Destination '新版测试安装包.exe')},
 @{Version=$Version;Output=(Join-Path $Destination '中断测试安装包.exe');TestInterruptAfterRegistration=$true}
)
foreach($installer in $installers){& $builder @installer -TestKey $testKey | Out-Null}
$source=Join-Path $project 'build/recovery-kit'
$runner=[IO.File]::ReadAllText((Join-Path $source '验收安装版.ps1'))
[IO.File]::WriteAllText((Join-Path $Destination 'Run-Installed.ps1'),$runner,[Text.UTF8Encoding]::new($true))
[IO.File]::Copy((Join-Path $source '安装版使用说明.md'),(Join-Path $Destination '使用说明.md'))
foreach($entry in @(@('开始安装版验收.cmd','Start'),@('验证安装版恢复.cmd','Verify'))){
 $cmd="@echo off`r`npowershell.exe -NoProfile -ExecutionPolicy Bypass -File `"%~dp0Run-Installed.ps1`" -Action "+$entry[1]+"`r`npause`r`n"
 [IO.File]::WriteAllText((Join-Path $Destination $entry[0]),$cmd,[Text.Encoding]::ASCII)
}
$files=@(Get-ChildItem -LiteralPath $Destination -File | Where-Object Extension -ne '.sha256' | Sort-Object Name | ForEach-Object{
 [ordered]@{name=$_.Name;sha256=(Get-UpgradeHash $_.FullName)}
})
$index=[ordered]@{format='WebDAVMount-Installed-Recovery-1';testKey=$testKey;version=$Version;previousVersion=$PreviousVersion;previousManifest=$previousManifest;currentManifest=$currentManifest;files=$files}
$index | ConvertTo-Json -Depth 5 | Set-Content -LiteralPath (Join-Path $Destination '工具清单.json') -Encoding utf8NoBOM
Write-Output $Destination
