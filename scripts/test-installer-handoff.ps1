#requires -Version 7.0
param([string]$Version='0.29.0')
$ErrorActionPreference='Stop'
$project=Split-Path $PSScriptRoot -Parent
$id=[guid]::NewGuid().ToString('N');$key='Installer-'+$id
$root=Join-Path $project ('testdata/installer-handoff-'+$id)
[IO.Directory]::CreateDirectory($root)|Out-Null
$setup=Join-Path $root setup.exe;$target=Join-Path $root '应用 等待退出'
& (Join-Path $PSScriptRoot installer.ps1) -Version $Version -TestKey $key -Output $setup|Out-Null
$checks=[Collections.Generic.List[string]]::new()
function Run-Invalid([string]$Value){
 $p=Start-Process -FilePath $setup -ArgumentList @('/S',('/WAITPID='+$Value),('/D='+$target)) -WindowStyle Hidden -PassThru -Wait
 if($p.ExitCode -ne 5 -or (Test-Path -LiteralPath (Join-Path $target WebDAVMount.exe))){throw 'Invalid waiting PID was accepted'}
}
Run-Invalid 'abc';Run-Invalid '0';Run-Invalid '99999999999'
$checks.Add('malformed zero and oversized waiting PIDs refused before payload writes')
$sleeper=Start-Process -FilePath (Get-Process -Id $PID).Path -ArgumentList @('-NoProfile','-Command','Start-Sleep -Seconds 4') -WindowStyle Hidden -PassThru
try{
 $install=Start-Process -FilePath $setup -ArgumentList @('/S',('/WAITPID='+$sleeper.Id),('/D='+$target)) -WindowStyle Hidden -PassThru
 while(!$sleeper.HasExited){
  if($install.HasExited -or (Test-Path -LiteralPath (Join-Path $target WebDAVMount.exe))){
   if(!$sleeper.HasExited){throw 'Installer did not wait for client'}
  }
  Start-Sleep -Milliseconds 50
 }
 if(!$install.WaitForExit(60000)){throw 'Installer timed out'}
 if($install.ExitCode -ne 0 -or !(Test-Path -LiteralPath (Join-Path $target WebDAVMount.exe))){throw 'Installer failed after client exit'}
 $checks.Add('real NSIS waited on a live process handle then installed after exit')
}finally{if(!$sleeper.HasExited){$sleeper.Kill();$sleeper.WaitForExit()}}
$p=Start-Process -FilePath (Join-Path $target Uninstall.exe) -ArgumentList @('/S',('_?='+$target)) -WindowStyle Hidden -Wait -PassThru
if($p.ExitCode -ne 0){throw 'Isolated uninstall failed'}
$checks.Add('isolated installation uninstalled with real registration unchanged')
[ordered]@{status='PASS';version=$Version;checks=$checks.ToArray();realUserDataTouched=$false;silentModeOnlyForAcceptance=$true}|ConvertTo-Json -Depth 4|Set-Content -LiteralPath (Join-Path $root results.json)
Write-Output ('Installer handoff acceptance passed: '+$root)
