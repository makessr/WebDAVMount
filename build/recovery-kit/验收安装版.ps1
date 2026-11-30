#requires -Version 5.1
[CmdletBinding()]
param([Parameter(Mandatory=$true)][ValidateSet('Start','Verify')][string]$Action,
      [ValidateSet('PowerOff','Process')][string]$Mode='PowerOff')
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
if($PSVersionTable.PSVersion.Major -eq 5){$env:PSModulePath=$PSHOME+'\Modules'}
if(![Environment]::Is64BitProcess){throw '请使用 64 位 Windows PowerShell。'}
$kit=[IO.Path]::GetFullPath($PSScriptRoot)
if($kit -notmatch '^[A-Z]:\\' -or ([IO.DriveInfo]::new([IO.Path]::GetPathRoot($kit))).DriveType -ne [IO.DriveType]::Fixed){throw '请将工具解压到虚拟机本机磁盘。'}
for($p=$kit;$p;$p=[IO.Path]::GetDirectoryName($p)){
 if(([IO.File]::GetAttributes($p) -band [IO.FileAttributes]::ReparsePoint)){throw '工具目录不支持链接。'}
}
$index=Get-Content -LiteralPath (Join-Path $kit '工具清单.json') -Raw -Encoding UTF8 | ConvertFrom-Json
if($index.format -cne 'WebDAVMount-Installed-Recovery-1' -or $index.testKey -cnotmatch '^Installer-[a-f0-9]{32}$'){throw '隔离工具清单无效。'}
$files=@('旧版测试安装包.exe','中断测试安装包.exe','新版测试安装包.exe','Update-WebDAVMount.ps1','Run-Installed.ps1','开始安装版验收.cmd','验证安装版恢复.cmd','使用说明.md')
if(@($index.files).Count -ne $files.Count){throw '工具清单内容不完整。'}
foreach($name in $files){
 $file=Join-Path $kit $name
 $expected=@($index.files | Where-Object name -CEQ $name)
 if($expected.Count -ne 1 -or ([IO.File]::GetAttributes($file) -band [IO.FileAttributes]::ReparsePoint) -or
    (Get-FileHash -LiteralPath $file).Hash -ne $expected[0].sha256){throw ('工具文件校验失败 '+$name)}
}
. (Join-Path $kit 'Update-WebDAVMount.ps1')

$run=Get-UpgradePath $kit 'run'
$target=Get-UpgradePath $kit 'run/app'
$baseline=Get-UpgradePath $kit 'run/baseline.json'
$registry='Software\WebDAVMount\Tests\'+$index.testKey
$startupRegistry=$registry+'-Run'
$ready=Get-UpgradePath $kit 'run/app/test-registry-ready'
$expired=Get-UpgradePath $kit 'run/app/test-registry-expired'
$userFiles=@('profiles.enc','cache/keep.txt','test-shortcuts/WebDAVMount.lnk','test-shortcuts/start/WebDAVMount.lnk')
$appCommand='"'+(Join-Path $target 'WebDAVMount.exe')+'"'

function Write-Evidence([string]$Path,$Value){
 $data=[Text.Encoding]::UTF8.GetBytes(($Value | ConvertTo-Json -Depth 8))
 $stream=[IO.FileStream]::new($Path,[IO.FileMode]::CreateNew,[IO.FileAccess]::Write,[IO.FileShare]::None,4096,[IO.FileOptions]::WriteThrough)
 try{$stream.Write($data,0,$data.Length);$stream.Flush($true)}finally{$stream.Dispose()}
}
function Get-BootUTC {
 return (Get-CimInstance Win32_OperatingSystem).LastBootUpTime.ToUniversalTime()
}
function Get-Registration([string]$Version){
 $key=[Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($registry)
 try{
  if(!$key -or $key.GetValue('InstallLocation') -cne $target -or $key.GetValue('DisplayVersion') -cne $Version -or
     $key.GetValue('StartShortcut') -cne (Get-UpgradePath $target 'test-shortcuts/start/WebDAVMount.lnk') -or
     $key.GetValue('DesktopShortcut') -cne (Get-UpgradePath $target 'test-shortcuts/WebDAVMount.lnk')){throw '隔离安装登记不符。'}
 }finally{if($key){$key.Dispose()}}
}
function Assert-UserFiles($Saved){
 foreach($name in $userFiles){
  if((Get-UpgradeHash (Get-UpgradePath $target $name)) -cne $Saved.files.$name){throw ('测试配置、缓存或快捷方式发生变化 '+$name)}
 }
 $key=[Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($startupRegistry)
 try{
  if(!$key -or $key.GetValue('WebDAVMount') -cne $appCommand -or $key.GetValue('OtherApp') -cne 'keep'){throw '隔离登录启动项发生变化。'}
 }finally{if($key){$key.Dispose()}}
}
function Start-TestInstaller([string]$Name){
 return Start-Process -FilePath (Join-Path $kit $Name) -ArgumentList @('/S','/DESKTOP',('/D='+$target)) -WindowStyle Hidden -PassThru
}
function Wait-Installer($Process,[int]$Expected){
 $Process.WaitForExit()
 if($Process.ExitCode -ne $Expected){throw "安装器退出代码 $($Process.ExitCode)，预期 $Expected。请保留 run 目录。"}
}

if($Action -eq 'Start'){
 if($Mode -eq 'PowerOff'){
  $machine=Get-CimInstance Win32_ComputerSystem
  if(($machine.Manufacturer+' '+$machine.Model) -notmatch 'VMware|Virtual Machine|VirtualBox|KVM|QEMU|Xen|HVM|Parallels'){throw '请在已有快照的测试虚拟机运行。'}
 }
 if((Test-Path -LiteralPath $run) -or (Test-Path -LiteralPath "HKCU:\$registry") -or (Test-Path -LiteralPath "HKCU:\$startupRegistry")){throw '已存在本包的隔离案例。请先恢复测试虚拟机快照再重试。'}
 [IO.Directory]::CreateDirectory($run) | Out-Null
 Wait-Installer (Start-TestInstaller '旧版测试安装包.exe') 0
 Get-Registration $index.previousVersion
 [IO.File]::WriteAllText((Get-UpgradePath $target 'profiles.enc'),'isolated fixture')
 New-UpgradeParent (Get-UpgradePath $target 'cache/keep.txt')
 [IO.File]::WriteAllText((Get-UpgradePath $target 'cache/keep.txt'),'isolated cache')
 $key=[Microsoft.Win32.Registry]::CurrentUser.CreateSubKey($startupRegistry)
 try{$key.SetValue('WebDAVMount',$appCommand);$key.SetValue('OtherApp','keep');$key.Flush()}finally{$key.Dispose()}
 $files=@{}
 foreach($name in $userFiles){$files[$name]=Get-UpgradeHash (Get-UpgradePath $target $name)}
 $old=Read-UpgradeManifest $target $true
 if($old.ManifestHash -cne $index.previousManifest){throw '旧版程序文件与随包清单不符。'}
 Write-Evidence $baseline ([ordered]@{mode=$Mode;target=$target;bootUTC=(Get-BootUTC).ToString('o');oldManifest=$old.ManifestHash;uninstaller=(Get-UpgradeHash (Join-Path $target 'uninstall.exe'));files=$files})
 $previousValue=$env:WEBDAVMOUNT_TEST_POWER_OFF
 try{
  $env:WEBDAVMOUNT_TEST_POWER_OFF=if($Mode -eq 'PowerOff'){'1'}else{'0'}
  $process=Start-TestInstaller '中断测试安装包.exe'
 }finally{$env:WEBDAVMOUNT_TEST_POWER_OFF=$previousValue}
 while(!(Test-Path -LiteralPath $ready) -and !$process.HasExited){Start-Sleep -Milliseconds 500}
 if(!(Test-Path -LiteralPath $ready)){throw '安装器未到达登记提交检查点。请保留 run 目录。'}
 if($Mode -eq 'PowerOff'){
  Write-Host 'READY_FOR_VM_POWER_OFF' -ForegroundColor Yellow
  Write-Host '请在 5 分钟内强制关闭这台测试虚拟机。重启后运行「验证安装版恢复」。'
  Wait-Installer $process 7
  throw '检查点等待已结束。本次不能作为断电结果。'
 }
 Wait-Installer $process 7
 Write-Host 'READY_FOR_PROCESS_RECOVERY'
 return
}

$saved=Get-Content -LiteralPath $baseline -Raw -Encoding UTF8 | ConvertFrom-Json
if($saved.target -cne $target -or $saved.mode -notin @('PowerOff','Process') -or $saved.oldManifest -cne $index.previousManifest -or !(Test-Path -LiteralPath $ready -PathType Leaf) -or
   (Test-Path -LiteralPath $expired)){throw '检查点记录缺失、失效或与本目录不符。'}
$bootChanged=(Get-BootUTC) -gt [DateTime]::Parse($saved.bootUTC).ToUniversalTime()
if($saved.mode -eq 'PowerOff' -and !$bootChanged){throw '仍是启动验收时的 Windows 会话，请在虚拟机重启后验证。'}
$backups=@(Get-ChildItem -LiteralPath $target -Directory -Filter 'WebDAVMount-upgrade-backup-*')
if($backups.Count -ne 1){throw '隔离升级应有一份待恢复日志。'}
$journal=Get-UpgradePath $target ($backups[0].Name+'/UpgradeRecord.json')
$record=Get-Content -LiteralPath $journal -Raw | ConvertFrom-Json
if($record.status -cne 'prepared' -or $record.registration.key -cne $registry -or
   $record.registration.oldVersion -cne $index.previousVersion -or $record.registration.newVersion -cne $index.version){throw '待恢复日志与隔离登记不符。'}
$mutex=Get-UpgradeMutex $target
try{Restore-PendingUpgradeLocked $target}finally{$mutex.ReleaseMutex();$mutex.Dispose()}
Get-Registration $index.previousVersion
if((Read-UpgradeManifest $target $true).ManifestHash -cne $saved.oldManifest -or
   (Get-UpgradeHash (Join-Path $target 'uninstall.exe')) -cne $saved.uninstaller){throw '回滚未恢复原程序或卸载器。'}
Assert-UserFiles $saved
Wait-Installer (Start-TestInstaller '新版测试安装包.exe') 0
Get-Registration $index.version
if((Read-UpgradeManifest $target $true).ManifestHash -cne $index.currentManifest){throw '重新升级后程序清单不符。'}
Assert-UserFiles $saved
$status=if($saved.mode -eq 'PowerOff'){'PASS_RESTART_RECOVERY'}else{'PASS_PROCESS_RECOVERY'}
Write-Evidence (Join-Path $run 'result.json') ([ordered]@{status=$status;previousVersion=$index.previousVersion;version=$index.version;mode=$saved.mode;bootChanged=$bootChanged;programRestored=$true;registrationRestored=$true;shortcutsAndStartupPreserved=$true;settingsAndCachePreserved=$true;upgradeRetried=$true;physicalPowerOffProven=$false})
Write-Host ($status+' '+(Join-Path $run 'result.json')) -ForegroundColor Green
