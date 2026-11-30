$ErrorActionPreference='Stop'
Set-Location (Split-Path $PSScriptRoot -Parent)
$runRoot=Join-Path $PWD ('testdata\mount-'+[guid]::NewGuid().ToString('N'))
$source=Join-Path $runRoot 'source'
New-Item -ItemType Directory -Path $source -Force | Out-Null
$listener=[Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,0)
$listener.Start(); $port=$listener.LocalEndpoint.Port; $listener.Stop()
$listener.Start(); $controlPort=$listener.LocalEndpoint.Port; $listener.Stop()
$drive=$null
foreach($letter in 90..68){$candidate=([char]$letter).ToString()+':';if(!(Test-Path ($candidate+'\'))){$drive=$candidate;break}}
if(!$drive){throw '没有可用盘符'}
$text='WebDAV 盘符中文验证'
[IO.File]::WriteAllText((Join-Path $source '中文测试.txt'),$text,[Text.UTF8Encoding]::new($false))
$bytes=[byte[]]::new(8MB)
[Random]::new(42).NextBytes($bytes)
[IO.File]::WriteAllBytes((Join-Path $source '随机读取.bin'),$bytes)
$config=Join-Path $runRoot 'rclone.conf'
[IO.File]::WriteAllText($config,"[localtest]`ntype = webdav`nurl = http://127.0.0.1:$port/`nvendor = other`n")
$engine=Join-Path $PWD 'bin\rclone.exe'
$server=$null; $mount=$null
$secret=[guid]::NewGuid().ToString('N')
$headers=@{Authorization=('Basic '+[Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes('test:'+$secret)))}
$control="http://127.0.0.1:$controlPort"
try {
 $server=Start-Process $engine -ArgumentList @('serve','webdav',('"'+$source+'"'),'--addr',"127.0.0.1:$port") -WindowStyle Hidden -PassThru -RedirectStandardError (Join-Path $runRoot 'server.log')
 $ready=$false
 for($i=0;$i -lt 40;$i++){try{Invoke-WebRequest "http://127.0.0.1:$port/" -TimeoutSec 1 | Out-Null;$ready=$true;break}catch{Start-Sleep -Milliseconds 200}}
 if(!$ready){throw '服务未启动'}
 # Only this child inherits the temporary control settings; restore parent environment immediately.
 $names=@('RCLONE_RC','RCLONE_RC_ADDR','RCLONE_RC_USER','RCLONE_RC_PASS')
 $old=@{};foreach($name in $names){$old[$name]=[Environment]::GetEnvironmentVariable($name)}
 try {
  $env:RCLONE_RC='true';$env:RCLONE_RC_ADDR="127.0.0.1:$controlPort";$env:RCLONE_RC_USER='test';$env:RCLONE_RC_PASS=$secret
  $mount=Start-Process (Join-Path $PWD 'bin\davmount.exe') -ArgumentList @('-config',('"'+$config+'"'),'-remote','localtest:','-drive',$drive,'-cache',('"'+(Join-Path $runRoot 'cache')+'"'),'mount') -WindowStyle Hidden -PassThru -RedirectStandardError (Join-Path $runRoot 'mount.log')
 } finally {foreach($name in $names){[Environment]::SetEnvironmentVariable($name,$old[$name])}}
 $ready=$false
 for($i=0;$i -lt 100;$i++){if(Test-Path ($drive+'\中文测试.txt')){$ready=$true;break};if($mount.HasExited){throw ('挂载进程退出: '+(Get-Content (Join-Path $runRoot 'mount.log') -Raw))};Start-Sleep -Milliseconds 200}
 if(!$ready){throw '挂载超时'}
 if([IO.File]::ReadAllText($drive+'\中文测试.txt') -ne $text){throw '中文内容不一致'}
 $stream=[IO.File]::OpenRead($drive+'\随机读取.bin')
 try {foreach($offset in @(7000000,0,4194304,12345)){
  $stream.Seek($offset,[IO.SeekOrigin]::Begin) | Out-Null
  $buffer=[byte[]]::new(4096);$total=0
  while($total -lt $buffer.Length){$count=$stream.Read($buffer,$total,$buffer.Length-$total);if($count -eq 0){throw '提前EOF'};$total+=$count}
  for($i=0;$i -lt $buffer.Length;$i++){if($buffer[$i] -ne $bytes[$offset+$i]){throw '随机读取字节不一致'}}
 }} finally {$stream.Dispose()}
 $denied=$false
 try {[IO.File]::WriteAllText($drive+'\禁止写入.txt','must fail')}catch [IO.IOException]{$denied=$true}catch [UnauthorizedAccessException]{$denied=$true}
 if(!$denied -or (Test-Path (Join-Path $source '禁止写入.txt'))){throw '只读限制失败'}
 Stop-Process -Id $server.Id; $server.WaitForExit()
 if([IO.File]::ReadAllText($drive+'\中文测试.txt') -ne $text){throw '离线缓存读取失败'}
 Invoke-RestMethod ($control+'/core/quit') -Method Post -Headers $headers -ContentType 'application/json' -Body '{}' -TimeoutSec 5 | Out-Null
 if(!$mount.WaitForExit(10000)){throw '退出超时'}
 for($i=0;$i -lt 30 -and (Test-Path ($drive+'\'));$i++){Start-Sleep -Milliseconds 200}
 if(Test-Path ($drive+'\')){throw '退出后盘符残留'}
 Write-Output "PASS: $drive 实挂载、中文文件、8MiB文件四处随机读、拒绝写入、断网后已缓存文件读取、API退出与盘符清理"
 Write-Output "Evidence: $runRoot"
} finally {
 if($mount -and !$mount.HasExited){
  try {Invoke-RestMethod ($control+'/core/quit') -Method Post -Headers $headers -ContentType 'application/json' -Body '{}' -TimeoutSec 3 | Out-Null}catch{}
  if(!$mount.WaitForExit(5000)){
   Get-CimInstance Win32_Process -Filter "ParentProcessId = $($mount.Id)" | Where-Object Name -eq 'rclone.exe' | ForEach-Object {Stop-Process -Id $_.ProcessId -ErrorAction SilentlyContinue}
   Stop-Process -Id $mount.Id -ErrorAction SilentlyContinue
  }
 }
 if($server -and !$server.HasExited){Stop-Process -Id $server.Id}
}
