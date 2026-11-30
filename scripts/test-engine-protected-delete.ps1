#requires -Version 7.0
param([string]$EngineRoot)
$ErrorActionPreference = 'Stop'
$project = Split-Path $PSScriptRoot -Parent
if (!$EngineRoot) {
    $EngineRoot = Join-Path $project 'tools/rclone-v1.76.0-nosmb-remount1-proxy2-writeback2-move1'
}
$EngineRoot = (Resolve-Path -LiteralPath $EngineRoot).Path
$engine = Get-Content -LiteralPath (Join-Path $EngineRoot 'ENGINE.json') -Raw | ConvertFrom-Json
if ($engine.runtimeVersion -cne 'rclone v1.76.0-webdavmount-nosmb-remount1-proxy2-writeback2-move1') {
    throw 'Use the pinned protected rename engine source'
}
$source = Join-Path $EngineRoot 'source'
$backend = Join-Path $source 'backend/webdav'
$patch = Join-Path $project 'build/engine-nosmb/candidate-delete'
$run = Join-Path $project ('testdata/protected-delete-' + [guid]::NewGuid().ToString('N'))
[IO.Directory]::CreateDirectory($run) | Out-Null
$overlay = Get-Content -LiteralPath (Join-Path $EngineRoot 'overlay.json') -Raw | ConvertFrom-Json -AsHashtable
foreach ($pair in @(@('WEBDAV-DELETE.txt','webdavmount_delete_candidate.go'), @('WEBDAV-DELETE-TEST.txt','webdavmount_delete_candidate_test.go'), @('WEBDAV-COLLECTION.txt','webdavmount_collection_candidate.go'), @('WEBDAV-COLLECTION-CHANGE.txt','webdavmount_collection_change_candidate.go'))) {
    $destination = Join-Path $backend $pair[1]
    if (Test-Path -LiteralPath $destination) { throw "Unexpected file in release engine source: $destination" }
    $fixture = Join-Path $run $pair[1]
    Copy-Item -LiteralPath (Join-Path $patch $pair[0]) -Destination $fixture
    $overlay.Replace[$destination] = $fixture
}
$cache = Join-Path $source 'vfs/vfscache'
foreach ($pair in @(@('CACHE-COLLECTION.txt','webdavmount_collection_cache.go'), @('CACHE-COLLECTION-TEST.txt','webdavmount_collection_cache_test.go'), @('CACHE-COLLECTION-JOURNAL.txt','webdavmount_collection_journal.go'))) {
    $destination = Join-Path $cache $pair[1]
    if (Test-Path -LiteralPath $destination) { throw "Unexpected file in release engine source: $destination" }
    $fixture = Join-Path $run $pair[1]
    Copy-Item -LiteralPath (Join-Path $patch $pair[0]) -Destination $fixture
    $overlay.Replace[$destination] = $fixture
}
$overlayPath = Join-Path $run 'overlay.json'
$overlay | ConvertTo-Json | Set-Content -LiteralPath $overlayPath -Encoding utf8NoBOM
$env:GOWORK = 'off'
& go -C $source test -mod=readonly -overlay $overlayPath ./backend/webdav -run '^TestProtectedDeleteCandidate(AgainstStockDAV|CollectionValidator|CollectionLock)?$|^TestProtectedCollectionSnapshot' -count=1 -v
if ($LASTEXITCODE -ne 0) { throw "Conditional DELETE candidate check failed: $run" }
& go -C $source test -mod=readonly -overlay $overlayPath ./vfs/vfscache -run '^TestProtectedCollection(CacheGate|Journal)$' -count=1 -v
if ($LASTEXITCODE -ne 0) { throw "Collection cache candidate check failed: $run" }
Write-Output "Candidate checked with a source overlay: $run"
