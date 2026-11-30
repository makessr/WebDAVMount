#requires -Version 7.0
param([string]$EngineSource)
$ErrorActionPreference = 'Stop'
$project = Split-Path $PSScriptRoot -Parent
if (!$EngineSource) {
    $EngineSource = Join-Path $project 'tools/rclone-v1.76.0-nosmb-remount1-proxy2-writeback2/source'
}
$EngineSource = (Resolve-Path -LiteralPath $EngineSource).Path
$backend = Join-Path $EngineSource 'backend/webdav'
if (!(Test-Path -LiteralPath (Join-Path $backend 'webdavmount_write.go') -PathType Leaf)) {
    throw 'The engine candidate requires a guarded writeback2 source tree'
}
$patch = Join-Path $project 'build/engine-nosmb/candidate-move'
$run = Join-Path $project ('testdata/protected-move-' + [guid]::NewGuid().ToString('N'))
[IO.Directory]::CreateDirectory($run) | Out-Null
$overlay = @{}
foreach ($pair in @(@('WEBDAV-MOVE.txt','webdavmount_move_candidate.go'), @('WEBDAV-MOVE-TEST.txt','webdavmount_move_candidate_test.go'))) {
    $destination = Join-Path $backend $pair[1]
    if (Test-Path -LiteralPath $destination) { throw "Unexpected file in existing engine source: $destination" }
    $fixture = Join-Path $run $pair[1]
    Copy-Item -LiteralPath (Join-Path $patch $pair[0]) -Destination $fixture
    $overlay[$destination] = $fixture
}
$overlayPath = Join-Path $run 'overlay.json'
@{ Replace = $overlay } | ConvertTo-Json | Set-Content -LiteralPath $overlayPath -Encoding utf8NoBOM
$env:GOWORK = 'off'
& go -C $EngineSource test -mod=readonly -overlay $overlayPath ./backend/webdav -run '^TestProtectedRenameCandidate$' -count=1 -v
if ($LASTEXITCODE -ne 0) { throw "Conditional MOVE candidate check failed: $run" }
Write-Output "Candidate checked with a source overlay: $run"
