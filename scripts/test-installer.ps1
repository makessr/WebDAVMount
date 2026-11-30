#requires -Version 7.0
param([string]$Version='0.25.0')
$ErrorActionPreference='Stop'
$project=Split-Path $PSScriptRoot -Parent
$id=[guid]::NewGuid().ToString('N');$testKey='Installer-'+$id
$root=Join-Path $project ('testdata/installer-'+$id)
[IO.Directory]::CreateDirectory($root)|Out-Null
$setup=Join-Path $root 'setup.exe'
& (Join-Path $PSScriptRoot 'installer.ps1') -Version $Version -TestKey $testKey -Output $setup|Out-Null
$registryPath='Software\WebDAVMount\Tests\'+$testKey
$runPath=$registryPath+'-Run'
$target=Join-Path $root '应用 程序'
$checks=[Collections.Generic.List[string]]::new()
function Assert-Installer([bool]$Value,[string]$Message){if(!$Value){throw $Message}}
function Run-Setup([string]$Directory,[int]$Expected){
 $p=Start-Process -FilePath $setup -ArgumentList @('/S','/DESKTOP',('/D='+$Directory)) -WindowStyle Hidden -Wait -PassThru
 Assert-Installer ($p.ExitCode -eq $Expected) ('Unexpected install exit: '+$p.ExitCode+' expected '+$Expected)
}
function Read-InstallValue([string]$Name){
 $key=[Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($registryPath)
 if(!$key){return $null};try{return $key.GetValue($Name)}finally{$key.Dispose()}
}
function Assert-Installed{
 Assert-Installer (Test-Path -LiteralPath (Join-Path $target 'WebDAVMount.exe')) 'Main executable missing'
 Assert-Installer ((Read-InstallValue 'InstallLocation') -eq $target) 'Installation registration mismatch'
}
$occupied=Join-Path $root 'occupied';[IO.Directory]::CreateDirectory($occupied)|Out-Null
[IO.File]::WriteAllText((Join-Path $occupied 'keep.txt'),'keep')
Run-Setup $occupied 4
Assert-Installer (!(Test-Path -LiteralPath (Join-Path $occupied 'WebDAVMount.exe'))) 'Non-empty target changed'
$checks.Add('non-empty directory refused')
Run-Setup $target 0
Assert-Installed
. (Join-Path $project 'build/portable/Update-WebDAVMount.ps1')
Read-UpgradeManifest $target $true|Out-Null
Assert-Installer ((Read-InstallValue 'DisplayVersion') -eq $Version) 'Display version mismatch'
$shell=New-Object -ComObject WScript.Shell
foreach($path in @((Join-Path $target 'test-shortcuts/start/WebDAVMount.lnk'),(Join-Path $target 'test-shortcuts/WebDAVMount.lnk'))){
 Assert-Installer (Test-Path -LiteralPath $path) 'Shortcut missing'
 Assert-Installer ($shell.CreateShortcut($path).TargetPath -eq (Join-Path $target 'WebDAVMount.exe')) 'Shortcut target mismatch'
}
[void][Runtime.InteropServices.Marshal]::FinalReleaseComObject($shell)
$checks.Add('fresh install, Chinese path, payload hashes, both shortcuts and private registration')
Run-Setup (Join-Path $root 'second-install') 0
Assert-Installed
Assert-Installer (!(Test-Path -LiteralPath (Join-Path $root 'second-install'))) 'Upgrade created a second installation'
$checks.Add('registered installation upgraded in place despite alternate directory request')
$check=Start-Process -FilePath (Join-Path $target 'WebDAVMount.exe') -ArgumentList @('-check-dependencies','-report',(Join-Path $root 'dependencies.json')) -WindowStyle Hidden -Wait -PassThru
Assert-Installer ($check.ExitCode -eq 0) 'Installed executable dependency check failed'
# Native process teardown/scanners can briefly retain the engine image after
# the parent self-check exits. Require exclusive access before the next test.
$deadline=[DateTime]::UtcNow.AddSeconds(10)
do{
 $available=$true
 foreach($file in Get-ChildItem -LiteralPath $target -Recurse -File){
  try{$probe=[IO.File]::Open($file.FullName,[IO.FileMode]::Open,[IO.FileAccess]::ReadWrite,[IO.FileShare]::None);$probe.Dispose()}catch{$available=$false;break}
 }
 if(!$available){Start-Sleep -Milliseconds 100}
}while(!$available -and [DateTime]::UtcNow -lt $deadline)
Assert-Installer $available 'Installed files still occupied after self-check'
$runner=Join-Path $root 'uninstall-runner.exe'
Copy-Item -LiteralPath (Join-Path $target 'uninstall.exe') -Destination $runner
function Run-Uninstall([string]$Directory,[int]$Expected){
 $deadline=[DateTime]::UtcNow.AddSeconds(15)
 do{
  $p=Start-Process -FilePath $runner -ArgumentList @('/S',('_?='+$Directory)) -WindowStyle Hidden -Wait -PassThru
  if($Expected -eq 0 -and $p.ExitCode -eq 5){
   Read-UpgradeManifest $Directory $true|Out-Null
   Assert-Installer ((Read-InstallValue 'InstallLocation') -eq $Directory) 'Occupied uninstall changed registration'
   Start-Sleep -Milliseconds 200
  }else{break}
 }while([DateTime]::UtcNow -lt $deadline)
 if($p.ExitCode -ne $Expected -and (Test-Path -LiteralPath (Join-Path $Directory 'test-lock-failure.txt'))){Write-Output ([IO.File]::ReadAllText((Join-Path $Directory 'test-lock-failure.txt')))}
 Assert-Installer ($p.ExitCode -eq $Expected) ('Unexpected uninstall exit: '+$p.ExitCode+' expected '+$Expected)
}
$handle=$null
$deadline=[DateTime]::UtcNow.AddSeconds(15)
do{
 try{$handle=[IO.File]::Open((Join-Path $target 'WebDAVMount.exe'),[IO.FileMode]::Open,[IO.FileAccess]::Read,[IO.FileShare]::None)}
 catch [IO.IOException]{
  if([DateTime]::UtcNow -ge $deadline){throw}
  Start-Sleep -Milliseconds 100
 }
}while($null -eq $handle)
try{Run-Uninstall $target 5}finally{$handle.Dispose()}
Assert-Installed;$checks.Add('locked main executable blocks uninstall before deletion')
$external=Join-Path $root 'outside.txt';[IO.File]::WriteAllText($external,'outside')
$key=[Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($registryPath,$true)
try{$originalShortcut=$key.GetValue('StartShortcut');$key.SetValue('StartShortcut',$external)}finally{$key.Dispose()}
Run-Uninstall $target 4
Assert-Installer ([IO.File]::ReadAllText($external) -eq 'outside') 'External file changed'
$key=[Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($registryPath,$true)
try{$key.SetValue('StartShortcut',$originalShortcut)}finally{$key.Dispose()}
Assert-Installed;$checks.Add('tampered shortcut registration rejected without deleting external file')
$extra=Join-Path $target 'profiles.enc';[IO.File]::WriteAllText($extra,'synthetic local config')
$cache=Join-Path $target 'cache';[IO.Directory]::CreateDirectory($cache)|Out-Null
[IO.File]::WriteAllText((Join-Path $cache 'keep.txt'),'synthetic cache')
$run=[Microsoft.Win32.Registry]::CurrentUser.CreateSubKey($runPath)
try{$run.SetValue('WebDAVMount','"C:\OtherApp\WebDAVMount.exe"');$run.SetValue('OtherApp','keep')}finally{$run.Dispose()}
Run-Uninstall $target 0
Assert-Installer (!(Test-Path -LiteralPath (Join-Path $target 'WebDAVMount.exe'))) 'Program not removed'
Assert-Installer ((Read-InstallValue 'InstallLocation') -eq $null) 'Installation registration remains'
Assert-Installer ([IO.File]::ReadAllText($extra) -eq 'synthetic local config') 'Extra config file changed'
Assert-Installer ([IO.File]::ReadAllText((Join-Path $cache 'keep.txt')) -eq 'synthetic cache') 'Extra cache file changed'
Assert-Installer (!(Test-Path -LiteralPath (Join-Path $target 'test-shortcuts/start/WebDAVMount.lnk'))) 'Start shortcut remains'
$run=[Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($runPath)
try{Assert-Installer ($run.GetValue('WebDAVMount') -eq '"C:\OtherApp\WebDAVMount.exe"') 'Different installation startup entry changed';Assert-Installer ($run.GetValue('OtherApp') -eq 'keep') 'Other startup entry changed'}finally{$run.Dispose()}
$checks.Add('uninstall preserves extra config/cache, other startup entry and different installation path')
$target=Join-Path $root 'matching-startup'
Run-Setup $target 0
$run=[Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($runPath,$true)
try{$run.SetValue('WebDAVMount',('"'+(Join-Path $target 'WebDAVMount.exe')+'"'))}finally{$run.Dispose()}
Run-Uninstall $target 0
$run=[Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($runPath,$true)
try{Assert-Installer ($null -eq $run.GetValue('WebDAVMount')) 'Own startup value remains';Assert-Installer ($run.GetValue('OtherApp') -eq 'keep') 'Unrelated startup value removed';$run.DeleteValue('OtherApp')}finally{$run.Dispose()}
[Microsoft.Win32.Registry]::CurrentUser.DeleteSubKey($runPath)
$checks.Add('matching startup entry removed; unrelated value preserved; test registry cleaned')
$report=[ordered]@{status='PASS';version=$Version;testKey=$testKey;checks=$checks.ToArray();count=$checks.Count;realUninstallRegistrationChanged=$false;realStartupRegistrationChanged=$false;realShortcutsChanged=$false}
$report|ConvertTo-Json -Depth 5|Set-Content -LiteralPath (Join-Path $root 'results.json') -Encoding UTF8
Write-Output ('Installer acceptance passed: '+$root)
