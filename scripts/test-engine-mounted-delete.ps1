#requires -Version 7.0
param([string]$EngineRoot, [switch]$Collection)
$ErrorActionPreference = 'Stop'
$project = Split-Path $PSScriptRoot -Parent
if (!$EngineRoot) { $EngineRoot = Join-Path $project 'tools/rclone-v1.76.0-nosmb-remount1-proxy2-writeback2-move1' }
$EngineRoot = (Resolve-Path -LiteralPath $EngineRoot).Path
$manifest = Get-Content -LiteralPath (Join-Path $EngineRoot 'ENGINE.json') -Raw | ConvertFrom-Json
if ($manifest.runtimeVersion -cne 'rclone v1.76.0-webdavmount-nosmb-remount1-proxy2-writeback2-move1' -or $manifest.goVersion -cne (go version)) {
    throw 'Use the pinned engine source and Go toolchain'
}
$out = Join-Path $project ('testdata/winfsp-delete-' + [guid]::NewGuid().ToString('N'))
[IO.Directory]::CreateDirectory($out) | Out-Null
$source = Join-Path $EngineRoot 'source'
$overlayOptions = @(); if ($Collection) { $overlayOptions += '--collection' }
& node (Join-Path $project 'build/engine-nosmb/candidate-delete/apply-mounted-delete.cjs') $source $EngineRoot $out @overlayOptions
if ($LASTEXITCODE -ne 0) { throw "Candidate overlay failed: $out" }
$env:GOWORK='off'
$env:CGO_ENABLED='0'
$env:GOOS='windows'
$env:GOARCH='amd64'
$binary=Join-Path $out 'rclone.exe'
& go -C $source build -mod=readonly -buildvcs=false -trimpath -tags cmount -ldflags '-X github.com/rclone/rclone/fs.VersionSuffix=webdavmount-nosmb-remount1-proxy2-writeback2-move1-delete1' -overlay (Join-Path $out overlay.json) -o $binary .
if ($LASTEXITCODE -ne 0) { throw "Candidate build failed: $out" }
$deleteBefore=[Environment]::GetEnvironmentVariable('WEBDAVMOUNT_DELETE_ENGINE','Process')
$collectionBefore=[Environment]::GetEnvironmentVariable('WEBDAVMOUNT_COLLECTION_ENGINE','Process')
$moveBefore=[Environment]::GetEnvironmentVariable('WEBDAVMOUNT_MOVE_ENGINE','Process')
try {
    $env:WEBDAVMOUNT_DELETE_ENGINE=$binary
    $env:WEBDAVMOUNT_MOVE_ENGINE=$binary
    if ($Collection) { $env:WEBDAVMOUNT_COLLECTION_ENGINE = $binary }
    $testFilter = if ($Collection) { '^TestProtectedCollectionWinFsp$' } else { '^TestProtected(Delete|Rename|CaseRename)WinFsp$' }
    & go -C $project test ./desktop/windows -run $testFilter -count=1 -v
    if ($LASTEXITCODE -ne 0) { throw "Candidate failed WinFsp verification: $out" }
} finally {
    [Environment]::SetEnvironmentVariable('WEBDAVMOUNT_DELETE_ENGINE',$deleteBefore,'Process')
    [Environment]::SetEnvironmentVariable('WEBDAVMOUNT_COLLECTION_ENGINE',$collectionBefore,'Process')
    [Environment]::SetEnvironmentVariable('WEBDAVMOUNT_MOVE_ENGINE',$moveBefore,'Process')
}
Get-FileHash -LiteralPath $binary
