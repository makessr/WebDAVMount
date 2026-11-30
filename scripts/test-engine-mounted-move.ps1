#requires -Version 7.0
param([string]$EngineRoot)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$project = Split-Path $PSScriptRoot -Parent
if (!$EngineRoot) {
    $EngineRoot = Join-Path $project 'tools/rclone-v1.76.0-nosmb-remount1-proxy2-writeback2'
}
$EngineRoot = (Resolve-Path -LiteralPath $EngineRoot).Path
$source = Join-Path $EngineRoot 'source'
$engine = Get-Content -LiteralPath (Join-Path $EngineRoot 'ENGINE.json') -Raw | ConvertFrom-Json
if ($engine.runtimeVersion -cne 'rclone v1.76.0-webdavmount-nosmb-remount1-proxy2-writeback2') {
    throw 'Use the pinned writeback2 engine source'
}
if ((go version) -cne $engine.goVersion) { throw 'Use the pinned engine Go version' }

$out = Join-Path $project ('testdata/winfsp-protected-move-' + [guid]::NewGuid().ToString('N'))
[IO.Directory]::CreateDirectory($out) | Out-Null
& node (Join-Path $project 'build/engine-nosmb/candidate-move/apply-mounted-move.cjs') $source $EngineRoot $out
if ($LASTEXITCODE -ne 0) { throw "Candidate overlay failed: $out" }

$env:GOWORK = 'off'
$env:CGO_ENABLED = '0'
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
$binary = Join-Path $out 'rclone.exe'
$suffix = 'webdavmount-nosmb-remount1-proxy2-writeback2-move1'
& go -C $source build -mod=readonly -buildvcs=false -trimpath -tags cmount -ldflags "-X github.com/rclone/rclone/fs.VersionSuffix=$suffix" -overlay (Join-Path $out overlay.json) -o $binary .
if ($LASTEXITCODE -ne 0) { throw "Candidate build failed: $out" }

$old = [Environment]::GetEnvironmentVariable('WEBDAVMOUNT_MOVE_ENGINE', 'Process')
try {
    $env:WEBDAVMOUNT_MOVE_ENGINE = $binary
    & go -C $project test ./desktop/windows -run '^TestProtectedRenameWinFsp$' -count=1 -v
    if ($LASTEXITCODE -ne 0) { throw "WinFsp candidate check failed: $out" }
} finally {
    [Environment]::SetEnvironmentVariable('WEBDAVMOUNT_MOVE_ENGINE', $old, 'Process')
}
Get-FileHash -LiteralPath $binary
