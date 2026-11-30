#requires -Version 5.1
param([ValidateSet('Inspect','MissingComponents','InstallReady')][string]$Stage='Inspect',[switch]$DedicatedTestMachine,[string]$OutputRoot)
$ErrorActionPreference='Stop'
$manifest=Get-Content -LiteralPath (Join-Path $PSScriptRoot 'KIT.json') -Raw|ConvertFrom-Json
foreach($item in $manifest.files){
 if($item.name -notin @('portable.zip','setup.exe')){throw 'Unexpected kit entry'}
 if((Get-FileHash -LiteralPath (Join-Path $PSScriptRoot $item.name) -Algorithm SHA256).Hash -ne $item.sha256){throw 'Kit payload hash mismatch'}
}
$reg='HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\WebDAVMount'
if($Stage -ne 'Inspect'){
 if(!$DedicatedTestMachine){throw 'Use only in a dedicated clean test machine; pass -DedicatedTestMachine explicitly'}
 if((Test-Path $reg) -or (Test-Path (Join-Path $env:APPDATA 'WebDAVMount'))){throw 'Existing user installation/data found; refusing guest installation test'}
}
if(!$OutputRoot){$OutputRoot=Join-Path $env:LOCALAPPDATA ('WebDAVMount-acceptance-'+[guid]::NewGuid().ToString('N'))}
$OutputRoot=[IO.Path]::GetFullPath($OutputRoot)
if(Test-Path -LiteralPath $OutputRoot){throw 'Output directory must be new'}
[void][IO.Directory]::CreateDirectory($OutputRoot)
$record=[ordered]@{status='RUNNING';stage=$Stage;version=$manifest.version;operatorDeclaredDedicatedMachine=[bool]$DedicatedTestMachine;cleanEnvironmentIndependentlyVerified=$false;utc=[DateTime]::UtcNow.ToString('o');checks=@();manualMountAndGUI='NOT_RUN'}
try{
 Expand-Archive -LiteralPath (Join-Path $PSScriptRoot 'portable.zip') -DestinationPath (Join-Path $OutputRoot 'portable')
 $exe=Join-Path $OutputRoot ('portable\WebDAVMount-'+$manifest.version+'-windows-amd64\WebDAVMount.exe')
 if(!(Test-Path -LiteralPath $exe)){throw 'Portable executable missing'}
 $report=Join-Path $OutputRoot 'dependencies.json'
 $p=Start-Process -FilePath $exe -ArgumentList @('-check-dependencies','-report',('"'+$report+'"')) -WindowStyle Hidden -Wait -PassThru
 $dependencies=Get-Content -LiteralPath $report -Raw|ConvertFrom-Json
 if($dependencies.version -ne $manifest.version){throw 'Dependency report version mismatch'}
 $record.dependencyExitCode=$p.ExitCode
 $record.dependencies=$dependencies
 if($Stage -eq 'MissingComponents'){
  if($p.ExitCode -ne 2 -or $dependencies.ready){throw 'Expected missing-component refusal, but components are ready or unexpected failure'}
  if(!($dependencies.components|Where-Object{$_.name -eq 'rclone' -and $_.ready})){throw 'Bundled engine itself failed'}
  if(!($dependencies.components|Where-Object{$_.name -in @('WinFsp','WebView2') -and !$_.ready})){throw 'No external runtime absence observed'}
  $record.checks+= 'Missing external runtime detected; no component auto-install'
 }elseif($Stage -eq 'InstallReady'){
  if($p.ExitCode -ne 0 -or !$dependencies.ready){throw 'Install runtimes before InstallReady'}
  $target=Join-Path $OutputRoot '应用 安装'
  $setup=Start-Process -FilePath (Join-Path $PSScriptRoot 'setup.exe') -ArgumentList @('/S',('/D='+$target)) -WindowStyle Hidden -Wait -PassThru
  if($setup.ExitCode -ne 0){throw ('Installer failed '+$setup.ExitCode)}
  if((Get-ItemProperty $reg).InstallLocation -ne $target){throw 'Installation registration mismatch'}
  $installedReport=Join-Path $OutputRoot 'installed-dependencies.json'
  $p=Start-Process -FilePath (Join-Path $target 'WebDAVMount.exe') -ArgumentList @('-check-dependencies','-report',('"'+$installedReport+'"')) -WindowStyle Hidden -Wait -PassThru
  if($p.ExitCode -ne 0){throw 'Installed dependency check failed'}
  $record.checks+='Install in Chinese path and registered location; installed dependency check'
  $keep=Join-Path $target 'synthetic-user-data.txt';[IO.File]::WriteAllText($keep,'preserve')
  $runner=Join-Path $OutputRoot 'uninstall-runner.exe';Copy-Item -LiteralPath (Join-Path $target 'uninstall.exe') -Destination $runner
  $limit=[DateTime]::UtcNow.AddSeconds(15)
  do{$p=Start-Process -FilePath $runner -ArgumentList @('/S',('_?='+$target)) -WindowStyle Hidden -Wait -PassThru;if($p.ExitCode -ne 5){break};Start-Sleep -Milliseconds 200}while([DateTime]::UtcNow -lt $limit)
  if($p.ExitCode -ne 0 -or (Test-Path $reg) -or (Test-Path (Join-Path $target 'WebDAVMount.exe'))){throw 'Guest uninstall incomplete; retain output directory for diagnosis'}
  if([IO.File]::ReadAllText($keep) -ne 'preserve'){throw 'Uninstall removed synthetic user file'}
  $record.checks+='Uninstall removes program/registration, preserves extra data'
 }
 $record.status=if($Stage -eq 'Inspect'){'INSPECTED_NOT_CLEAN_ACCEPTANCE'}else{'PASS_STAGE_ONLY'}
}catch{$record.status='FAIL';$record.failure=$_.Exception.Message;throw}finally{
 $record|ConvertTo-Json -Depth 8|Set-Content -LiteralPath (Join-Path $OutputRoot 'results.json') -Encoding UTF8
 Write-Output ('Evidence: '+$OutputRoot)
}
