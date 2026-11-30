$ErrorActionPreference='Stop'
Set-Location (Split-Path $PSScriptRoot -Parent)
$root=Join-Path $PWD 'testdata'
New-Item -ItemType Directory -Path $root -Force | Out-Null
$content='WebDAV 中文读取验证 0123456789'
[IO.File]::WriteAllText((Join-Path $root '中文测试.txt'),$content,[Text.UTF8Encoding]::new($false))
$engine=Join-Path $PWD 'bin\rclone.exe'
$server=Start-Process -FilePath $engine -ArgumentList @('serve','webdav',('"'+$root+'"'),'--addr','127.0.0.1:18746') -WindowStyle Hidden -PassThru
try {
 $ready=$false
 for($i=0;$i -lt 30;$i++) {
  try { Invoke-WebRequest 'http://127.0.0.1:18746/' -TimeoutSec 1 | Out-Null; $ready=$true; break } catch {Start-Sleep -Milliseconds 200}
 }
 if(!$ready){throw '本机 WebDAV 服务未就绪'}
 $remote=':webdav,url=''http://127.0.0.1:18746'':'
 $listing=& .\bin\davmount.exe -remote $remote list
 if($LASTEXITCODE -ne 0){throw '目录读取失败'}
 $items=($listing -join "`n") | ConvertFrom-Json
 if('中文测试.txt' -notin $items.Name){throw '中文路径未列出'}
 $actual=(& $engine cat ($remote+'中文测试.txt')) -join "`n"
 if($LASTEXITCODE -ne 0 -or $actual -ne $content){throw '文件内容不一致'}
 $range=(& $engine cat ($remote+'中文测试.txt') --offset 0 --count 6) -join "`n"
 if($LASTEXITCODE -ne 0 -or $range -ne 'WebDAV'){throw '分段读取不一致'}
 Write-Output 'PASS: 实际 rclone WebDAV 目录、中文路径、文件字节与分段读取'
} finally {
 if(!$server.HasExited){Stop-Process -Id $server.Id}
}
