#requires -Version 5.1
[CmdletBinding()]
param([ValidateSet('Prepare','Arm','Verify','List','Start')][string]$Action='List',
      [ValidateSet('cache','upgrade','release-upgrade')][string]$Scenario='cache',
      [string]$Phase='', [string]$RunID='',
      [ValidateSet('PowerOff','Process')][string]$Mode='PowerOff')
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
if($PSVersionTable.PSVersion.Major -lt 6){$env:PSModulePath=$PSHOME+'\Modules'}
$kit=[IO.Path]::GetFullPath($PSScriptRoot)
function Assert-OrdinaryPath([string]$Path){
 $p=[IO.Path]::GetFullPath($Path)
 if($p -notmatch '^[A-Za-z]:\\'){throw '请解压至虚拟机本机磁盘，不使用网络共享路径。'}
 if(([IO.DriveInfo]::new([IO.Path]::GetPathRoot($p))).DriveType -eq [IO.DriveType]::Network){throw '不支持映射网络盘或VMware共享目录，请先复制到虚拟机本机磁盘。'}
 while($p){if(Test-Path -LiteralPath $p){if((Get-Item -LiteralPath $p -Force).Attributes -band [IO.FileAttributes]::ReparsePoint){throw '工具和测试目录不支持链接。'}};$p=[IO.Path]::GetDirectoryName($p)}
}
Assert-OrdinaryPath $kit
$indexPath=Join-Path $kit '工具清单.json'
Assert-OrdinaryPath $indexPath
if((Get-Item -LiteralPath $indexPath).Length -gt 1MB){throw '工具清单过大。'}
$index=[IO.File]::ReadAllText($indexPath)|ConvertFrom-Json
if($index.format -ne 'WebDAVMount-RecoveryKit-2' -or $index.toolVersion -ne '1.1.0' -or
   $index.clientVersion -notmatch '^\d+\.\d+\.\d+$' -or $index.previousClientVersion -notmatch '^\d+\.\d+\.\d+$' -or
   [version]$index.previousClientVersion -ge [version]$index.clientVersion){throw '工具清单版本不匹配。'}
$portable="WebDAVMount-$($index.clientVersion)-windows-amd64"
$previous="WebDAVMount-$($index.previousClientVersion)-windows-amd64"
$required=@('RecoveryCheck.exe','Run-Check.ps1','Update-WebDAVMount.ps1','使用说明.md',"$portable.zip","$previous.zip","WebDAVMount-$($index.clientVersion)-reviewed-dependency-sources.zip",'Start-Cache.cmd','Start-Upgrade.cmd','Verify.cmd')
if(@($index.files).Count -ne $required.Count){throw '工具文件清单数量不匹配。'}
foreach($name in $required){if(@($index.files|Where-Object name -eq $name).Count -ne 1){throw '工具文件清单缺失或重复。'}}
foreach($entry in $index.files){
 if($entry.name -notmatch '^[^\\/:]+$' -or $entry.name -in @('.','..') -or $entry.sha256 -cnotmatch '^[a-f0-9]{64}$'){throw '工具清单路径无效。'}
 $file=Join-Path $kit $entry.name;Assert-OrdinaryPath $file
 if(!(Test-Path -LiteralPath $file -PathType Leaf) -or (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash.ToLowerInvariant() -cne $entry.sha256){throw ('工具完整性检查失败：'+$entry.name)}
}
. (Join-Path $kit 'Update-WebDAVMount.ps1')
$runs=Join-Path $kit 'runs';Assert-OrdinaryPath $runs
function New-Record([string]$Path,$Value){
 Assert-OrdinaryPath $Path
 $data=[Text.UTF8Encoding]::new($false).GetBytes(($Value|ConvertTo-Json -Depth 12))
 $f=[IO.FileStream]::new($Path,[IO.FileMode]::CreateNew,[IO.FileAccess]::Write,[IO.FileShare]::None,4096,[IO.FileOptions]::WriteThrough)
 try{$f.Write($data,0,$data.Length);$f.Flush($true)}finally{$f.Dispose()}
}
function Read-Record([string]$Path){Assert-OrdinaryPath $Path;if((Get-Item -LiteralPath $Path).Length -gt 1MB){throw '测试记录过大。'};return ([IO.File]::ReadAllText($Path)|ConvertFrom-Json)}
function Get-BootTime {return (Get-CimInstance Win32_OperatingSystem).LastBootUpTime.ToUniversalTime().ToString('o')}
function Assert-VirtualMachine {
 $machine=Get-CimInstance Win32_ComputerSystem
 if(($machine.Manufacturer+' '+$machine.Model) -notmatch 'VMware|Virtual Machine|VirtualBox|KVM|QEMU|Xen|HVM|Parallels'){throw '断电等待仅允许在识别出的虚拟机中运行。本机验证可显式选择 -Mode Process；不要关闭宿主机电源。'}
}
function Ensure-Engine {
 $runtime=Join-Path $kit 'runtime';Assert-OrdinaryPath $runtime
 [IO.Directory]::CreateDirectory($runtime)|Out-Null
 $engine=Join-Path $runtime 'rclone.exe';Assert-OrdinaryPath $engine
 if(!(Test-Path -LiteralPath $engine)){
  Add-Type -AssemblyName System.IO.Compression.FileSystem
  $zip=[IO.Compression.ZipFile]::OpenRead((Join-Path $kit "$portable.zip"))
  try{$entry=$zip.GetEntry("$portable/rclone.exe");if(!$entry){throw '引擎文件缺失。'};$inputFile=$entry.Open();$outputFile=[IO.File]::Open($engine,[IO.FileMode]::CreateNew);try{$inputFile.CopyTo($outputFile);$outputFile.Flush($true)}finally{$inputFile.Dispose();$outputFile.Dispose()}}finally{$zip.Dispose()}
 }
 if((Get-FileHash -LiteralPath $engine -Algorithm SHA256).Hash.ToLowerInvariant() -cne $index.engineSHA256){throw '隔离引擎校验失败，请保留记录并重新解压工具包。'}
}
function Invoke-CacheTool([string]$Operation){
 $names=@('WEBDAVMOUNT_VM_ACTION','WEBDAVMOUNT_VM_RUN','WEBDAVMOUNT_VM_MODE');$previous=@{}
 foreach($name in $names){$previous[$name]=[Environment]::GetEnvironmentVariable($name,'Process')}
 try{
  $env:WEBDAVMOUNT_VM_ACTION=$Operation;$env:WEBDAVMOUNT_VM_RUN=$RunID;$env:WEBDAVMOUNT_VM_MODE=$Mode.ToLowerInvariant()
  & (Join-Path $kit 'RecoveryCheck.exe') '-test.run=^TestVMCacheRecoveryHarness$' '-test.count=1' '-test.timeout=7m' '-test.v'
  $exit=$LASTEXITCODE
  if($Operation -eq 'arm' -and $Mode -eq 'Process' -and $exit -eq 91){return}
  if($exit -ne 0){throw ('缓存验收未完成，退出码 '+$exit+'。保留本次目录与输出日志。')}
 }finally{foreach($name in $names){[Environment]::SetEnvironmentVariable($name,$previous[$name],'Process')}}
}
function New-FixturePackage([string]$Folder,[string]$Text){
 [IO.Directory]::CreateDirectory($Folder)|Out-Null;$lines=@()
 foreach($name in @('WebDAVMount.exe','rclone.exe','使用说明.txt','THIRD_PARTY_NOTICES.txt','RCLONE-README.txt','Update-WebDAVMount.ps1')){
  $file=Join-Path $Folder $name
  if($name -eq 'Update-WebDAVMount.ps1'){Copy-UpgradeDurable (Join-Path $kit $name) $file}else{$bytes=[Text.UTF8Encoding]::new($false).GetBytes($Text+':'+$name);$f=[IO.File]::Open($file,[IO.FileMode]::CreateNew);try{$f.Write($bytes,0,$bytes.Length);$f.Flush($true)}finally{$f.Dispose()}}
  $lines+=(Get-UpgradeHash $file)+'  '+$name
 }
 [IO.File]::WriteAllLines((Join-Path $Folder 'SHA256SUMS.txt'),$lines,[Text.UTF8Encoding]::new($false))
 $f=[IO.File]::Open((Join-Path $Folder 'SHA256SUMS.txt'),[IO.FileMode]::Open,[IO.FileAccess]::ReadWrite);try{$f.Flush($true)}finally{$f.Dispose()}
}
function Wait-Interruption([string]$Point){
 New-Record (Join-Path $root 'READY.json') @{phase=$Point;mode=$Mode;utc=[DateTime]::UtcNow.ToString('o')}
 Write-Host "READY_FOR_VM_POWER_OFF: $Point" -ForegroundColor Yellow
 Write-Host "本次编号：$RunID"
 if($Mode -eq 'Process'){[Environment]::Exit(91)}
 Write-Host '现在可在 VMware 菜单中对【这台测试虚拟机】执行电源→关闭电源。不要选择正常关机，不要关闭宿主机。'
 Start-Sleep -Seconds 300
 New-Record (Join-Path $root 'WAIT_EXPIRED.json') @{phase=$Point}
 [Environment]::Exit(92)
}

# The release archives have a single versioned root, extracted only in this case.
function Expand-FixtureRelease([string]$Name,[string]$Slot){
 $destination=Get-UpgradePath $root 'extract'
 Expand-Archive -LiteralPath (Join-Path $kit "$Name.zip") -DestinationPath $destination
 $from=Get-UpgradePath $root "extract/$Name"
 $to=Get-UpgradePath $root $Slot
 [IO.Directory]::Move($from,$to)
}

if($Action -eq 'List'){
 if(Test-Path -LiteralPath $runs){Get-ChildItem -LiteralPath $runs -Directory | ForEach-Object {if($_.Name -match '^[a-f0-9]{32}$'){$c=Read-Record (Join-Path $_.FullName 'case.json');[pscustomobject]@{RunID=$_.Name;Scenario=$c.scenario;Phase=$c.phase}}}|Format-Table -AutoSize}
 return
}
if($Action -eq 'Start' -and $Mode -eq 'PowerOff'){Assert-VirtualMachine}
if($Action -in @('Prepare','Start')){
 if($RunID){throw '准备新案例时不指定RunID；每次生成独立目录。'}
 if(!$Phase){if($Scenario -eq 'cache'){$Phase='settings'}else{$Phase='WebDAVMount.exe'}}
 $allowed=@('prepared','entry-moved','rclone.exe','SHA256SUMS.txt','WebDAVMount.exe','complete')
 if($Scenario -eq 'cache'){$allowed=@('ready','published','settings','engine','history','finished')}
 if($Phase -notin $allowed){throw ('不支持该检查点，可用值：'+($allowed -join ', '))}
 $RunID=[guid]::NewGuid().ToString('N');$root=Join-Path $runs $RunID;Assert-OrdinaryPath $root
 [IO.Directory]::CreateDirectory($root)|Out-Null
 New-Record (Join-Path $root 'case.json') @{format='WebDAVMount-VM-Recovery-1';scenario=$Scenario;phase=$Phase;clientVersion=$index.clientVersion;bootUTC=(Get-BootTime);kitPath=$kit}
 if($Scenario -eq 'cache'){Ensure-Engine;Invoke-CacheTool 'prepare'}else{
  if($Scenario -eq 'release-upgrade'){
   Expand-FixtureRelease $previous 'old'
   Expand-FixtureRelease $portable 'new'
  }else{
   New-FixturePackage (Join-Path $root 'old') 'synthetic-old'
   New-FixturePackage (Join-Path $root 'new') 'synthetic-new'
  }
  New-Record (Join-Path $root 'upgrade-baseline.json') @{oldManifest=(Read-UpgradeManifest (Join-Path $root 'old') $false).ManifestHash;newManifest=(Read-UpgradeManifest (Join-Path $root 'new') $true).ManifestHash}
  New-Record (Join-Path $root 'old\user-fixture.json') @{synthetic='must remain'}
 }
 Write-Host "已准备隔离案例：$RunID"
 Write-Host "断电重启后运行：.\Run-Check.ps1 -Action Verify -RunID $RunID"
 if($Action -eq 'Prepare'){return};$Action='Arm'
}
if($Action -eq 'Verify' -and !$RunID){
 Get-ChildItem -LiteralPath $runs -Directory | Sort-Object LastWriteTime -Descending | ForEach-Object {if($_.Name -match '^[a-f0-9]{32}$'){$c=Read-Record (Join-Path $_.FullName 'case.json');Write-Host ($_.Name+'  '+$c.scenario+'  '+$c.phase)}}
 $RunID=Read-Host '输入本次要验证的完整编号'
}
if($RunID -notmatch '^[a-f0-9]{32}$'){throw '请指定List中显示的完整RunID。'}
$root=Join-Path $runs $RunID;Assert-OrdinaryPath $root
$case=Read-Record (Join-Path $root 'case.json')
if($case.format -ne 'WebDAVMount-VM-Recovery-1' -or $case.clientVersion -ne $index.clientVersion -or $case.scenario -notin @('cache','upgrade','release-upgrade') -or !([string]$case.kitPath).Equals($kit,[StringComparison]::OrdinalIgnoreCase)){throw '案例身份或目录不匹配。准备案例后请保留工具位置不变。'}
if($Action -eq 'Arm'){
 if($Mode -eq 'PowerOff'){Assert-VirtualMachine}
 if(Test-Path -LiteralPath (Join-Path $root 'READY.json')){throw '该案例已到达检查点，请Verify或准备新案例，不重复Arm。'}
 New-Record (Join-Path $root 'ARMED.json') @{bootUTC=(Get-BootTime);mode=$Mode;phase=$case.phase}
 Write-Host "等待检查点。编号：$RunID"
 Write-Host '看到 READY_FOR_VM_POWER_OFF 后才操作虚拟机电源；等待最多5分钟。缓存程序输出也会显示该标记。'
 Write-Host '请在 VMware 中对【这台测试虚拟机】选择电源→关闭电源；不要正常关机，不要关闭宿主机电源。'
 if($case.scenario -eq 'cache'){Ensure-Engine;Invoke-CacheTool 'arm'}else{
  $point=[string]$case.phase
  Invoke-WebDAVMountUpdate -Source (Join-Path $root 'new') -Target (Join-Path $root 'old') -AfterInstall {param($Name) if($Name -eq $point){Wait-Interruption $Name}} -CommitPoint {param($At) if($At -eq $point){Wait-Interruption $At}}|Out-Null
 }
 return
}
if($Action -eq 'Verify'){
 $armed=Read-Record (Join-Path $root 'ARMED.json');$ready=Read-Record (Join-Path $root 'READY.json')
 if($ready.phase -ne $case.phase -or $armed.phase -ne $case.phase -or $ready.mode -ne $armed.mode -or
    $armed.mode -notin @('Process','PowerOff')){throw '检查点记录不一致。'}
 $rebooted=(Get-BootTime) -ne $armed.bootUTC
 $expired=Test-Path -LiteralPath (Join-Path $root 'WAIT_EXPIRED.json')
 if($expired){throw '检查点等待已超时，此案例不能用于断电验收。请保留记录并新建案例。'}
 if($case.scenario -eq 'cache'){Ensure-Engine;Invoke-CacheTool 'verify'}else{
  $baseline=Read-Record (Join-Path $root 'upgrade-baseline.json');$target=Join-Path $root 'old'
  $source=Join-Path $root 'new'
  if((Read-UpgradeManifest $source $true).ManifestHash -cne $baseline.newManifest){throw '待升级文件与准备时的清单不符。'}
  $mutex=Get-UpgradeMutex $target
  try{Restore-PendingUpgradeLocked $target}finally{$mutex.ReleaseMutex();$mutex.Dispose()}
  $expected=$baseline.oldManifest;if($case.phase -eq 'complete'){$expected=$baseline.newManifest}
  if((Read-UpgradeManifest $target $false).ManifestHash -cne $expected){throw '升级回退结果不符合原始清单。'}
  $user=Read-Record (Join-Path $target 'user-fixture.json');if($user.synthetic -ne 'must remain'){throw '额外文件发生变化。'}
  $result=Invoke-WebDAVMountUpdate -Source $source -Target $target
  if($result.Status -ne 'updated' -or (Read-UpgradeManifest $target $true).ManifestHash -cne $baseline.newManifest){throw '恢复后升级重试未通过。'}
 }
 $report=[ordered]@{status='PASS_PROCESS_RECOVERY';scenario=$case.scenario;phase=$case.phase;clientImplementation=$index.clientVersion;bootChanged=$rebooted;armedMode=$armed.mode;waitExpired=$expired;physicalPowerOffProven=$false;scope='Isolated fixture and real recovery functions; no installed desktop UI or real provider data.'}
 if($case.scenario -eq 'release-upgrade'){$report.previousClientVersion=$index.previousClientVersion;$report.realPortablePackages=$true}
 if($rebooted -and $armed.mode -eq 'PowerOff' -and !$expired){$report.status='PASS_RESTART_RECOVERY'}
 $file=Join-Path $root ('result-'+[guid]::NewGuid().ToString('N')+'.json');New-Record $file $report
 Write-Host ($report.status+': '+$file) -ForegroundColor Green
 Write-Host '重启时间变化只能证明发生过重启；是否在VMware中强制断电须由测试者说明，不自动判定完整断电保障。'
}
