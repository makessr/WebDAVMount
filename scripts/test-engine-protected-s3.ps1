#requires -Version 7.0
param([string]$EngineRoot, [switch]$WinFsp, [switch]$RustFS, [switch]$RustFSLargeMove, [string]$CloudBucket,
    [ValidateSet('AWS', 'R2')][string]$CloudProvider, [switch]$CloudPreflight, [switch]$CloudVersionedCopy)

$ErrorActionPreference = 'Stop'
if ($RustFSLargeMove) { $RustFS = $true }
if ([bool]$CloudBucket -ne [bool]$CloudProvider) {
    throw 'Specify both -CloudBucket and -CloudProvider to run cloud acceptance'
}
if ($CloudPreflight -and !$CloudBucket) {
    throw 'Specify -CloudBucket and -CloudProvider with -CloudPreflight'
}
if ($CloudVersionedCopy -and (!$CloudBucket -or $CloudProvider -ne 'AWS' -or $CloudPreflight)) {
    throw 'Specify -CloudBucket and -CloudProvider AWS for the dedicated versioned copy probe'
}
if ($CloudBucket) {
    foreach ($name in 'WEBDAVMOUNT_TEST_S3_ENDPOINT','WEBDAVMOUNT_TEST_S3_REGION','WEBDAVMOUNT_TEST_S3_ACCESS_KEY','WEBDAVMOUNT_TEST_S3_SECRET_KEY') {
        if ([string]::IsNullOrWhiteSpace([Environment]::GetEnvironmentVariable($name, 'Process'))) {
            throw "Cloud test configuration is missing: $name"
        }
    }
}
$project = Split-Path $PSScriptRoot -Parent
if (!$EngineRoot) {
    $EngineRoot = Join-Path $project 'tools/rclone-v1.76.0-nosmb-remount1-proxy2-writeback2-move1'
}
$EngineRoot = (Resolve-Path -LiteralPath $EngineRoot).Path
$engine = Get-Content -LiteralPath (Join-Path $EngineRoot 'ENGINE.json') -Raw | ConvertFrom-Json
$withCollections = $engine.runtimeVersion -cin @(
    'rclone v1.76.0-webdavmount-nosmb-remount1-proxy2-writeback2-move1-collection1',
    'rclone v1.76.0-webdavmount-nosmb-remount1-proxy2-writeback2-move1-collection2',
    'rclone v1.76.0-webdavmount-nosmb-remount1-proxy2-writeback2-move1-collection3'
)
if (!$withCollections -and $engine.runtimeVersion -cne 'rclone v1.76.0-webdavmount-nosmb-remount1-proxy2-writeback2-move1') {
    throw 'Use the pinned engine source'
}
$source = Join-Path $EngineRoot 'source'
$fixtures = Join-Path $project 'build/engine-nosmb/candidate-s3'
$run = Join-Path $project ('testdata/protected-s3-' + [guid]::NewGuid().ToString('N'))
[IO.Directory]::CreateDirectory($run) | Out-Null
$overlay = Get-Content -LiteralPath (Join-Path $EngineRoot 'overlay.json') -Raw | ConvertFrom-Json -AsHashtable
foreach ($pair in @(@('S3-WRITEBACK.txt','webdavmount_protected_s3.go'), @('S3-METADATA.txt','webdavmount_protected_s3_metadata.go'), @('S3-RECOVERY.txt','webdavmount_protected_s3_recovery.go'), @('S3-WRITEBACK-TEST.txt','webdavmount_protected_s3_test.go'), @('S3-RUSTFS-TEST.txt','webdavmount_protected_s3_rustfs_test.go'), @('S3-MULTIPART.txt','webdavmount_protected_s3_multipart.go'), @('S3-MULTIPART-TEST.txt','webdavmount_protected_s3_multipart_test.go'))) {
    $destination = Join-Path $source ('backend/s3/' + $pair[1])
    if (Test-Path -LiteralPath $destination) { throw "Unexpected file in release engine source: $destination" }
    $fixture = Join-Path $run $pair[1]
    Copy-Item -LiteralPath (Join-Path $fixtures $pair[0]) -Destination $fixture
    $overlay.Replace[$destination] = $fixture
}
foreach ($pair in @(@('S3-CACHE.txt','webdavmount_s3_cache.go'), @('S3-CACHE-TEST.txt','webdavmount_s3_cache_test.go'))) {
    $destination = Join-Path $source ('vfs/vfscache/' + $pair[1])
    $fixture = Join-Path $run $pair[1]
    if (Test-Path -LiteralPath $destination) { throw "Unexpected file in release engine source: $destination" }
    Copy-Item -LiteralPath (Join-Path $fixtures $pair[0]) -Destination $fixture
    $overlay.Replace[$destination] = $fixture
}

$destination = Join-Path $source 'vfs/webdavmount_s3_review.go'
if (Test-Path -LiteralPath $destination) { throw "Unexpected file in release engine source: $destination" }
$fixture = Join-Path $run 'webdavmount_s3_review.go'
Copy-Item -LiteralPath (Join-Path $fixtures 'S3-RECOVERY-RC.txt') -Destination $fixture
$overlay.Replace[$destination] = $fixture

$destination = Join-Path $source 'vfs/webdavmount_s3_delete.go'
if (Test-Path -LiteralPath $destination) { throw "Unexpected file in release engine source: $destination" }
$fixture = Join-Path $run 'webdavmount_s3_delete.go'
Copy-Item -LiteralPath (Join-Path $fixtures 'S3-VFS-DELETE.txt') -Destination $fixture
$overlay.Replace[$destination] = $fixture

foreach ($pair in @(@('S3-DELETE.txt','webdavmount_protected_s3_delete.go'), @('S3-DELETE-TEST.txt','webdavmount_protected_s3_delete_test.go'), @('S3-MOVE.txt','webdavmount_protected_s3_move.go'))) {
    $destination = Join-Path $source ('backend/s3/' + $pair[1])
    if (Test-Path -LiteralPath $destination) { throw "Unexpected file in release engine source: $destination" }
    $fixture = Join-Path $run $pair[1]
    Copy-Item -LiteralPath (Join-Path $fixtures $pair[0]) -Destination $fixture
    $overlay.Replace[$destination] = $fixture
}

function Add-SourceOverlay($relativePath, $pairs) {
    $destination = Join-Path $source $relativePath
    $input = if ($overlay.Replace.ContainsKey($destination)) { $overlay.Replace[$destination] } else { $destination }
    $text = [IO.File]::ReadAllText($input).Replace("`r`n","`n")
    foreach ($pair in $pairs) {
        if ($text.Split($pair[0], [StringSplitOptions]::None).Length -ne 2) { throw "Missing unique source anchor: $relativePath" }
        $text = $text.Replace($pair[0], $pair[1])
    }
    $output = Join-Path $run ([IO.Path]::GetFileName($destination))
    [IO.File]::WriteAllText($output, $text, [Text.UTF8Encoding]::new($false))
    $overlay.Replace[$destination] = $output
}

Add-SourceOverlay 'backend/s3/s3.go' @(
    @('type Object struct {', "type Object struct {`n`tprotectedWriteTag string`n`tprotectedWriteVersion string`n`tprotectedWriteKnown bool"),
    @('o.setMD5FromEtag(deref(info.ETag))', "o.protectedWriteTag = deref(info.ETag)`n`to.setMD5FromEtag(deref(info.ETag))"),
    @('o.setMD5FromEtag(deref(resp.ETag))', "if !o.protectedWriteKnown { o.protectedWriteTag, o.protectedWriteVersion, o.protectedWriteKnown = deref(resp.ETag), deref(resp.VersionId), true }`n`to.setMD5FromEtag(deref(resp.ETag))"),
    @('func (o *Object) SetModTime(ctx context.Context, modTime time.Time) error {', @'
func (o *Object) SetModTime(ctx context.Context, modTime time.Time) error {
    if o.fs.WebDAVMountProtectedWrite() {
        // S3 changes the timestamp by replacing the object through CopyObject.
        // Reject that replacement on protected mounts.
        return fs.ErrorCantSetModTime
    }
'@),
    @('// read size from ContentLength or ContentRange', @'
if o.fs.WebDAVMountProtectedWrite() && o.protectedWriteKnown &&
    (deref(resp.ETag) != o.protectedWriteTag || deref(resp.VersionId) != o.protectedWriteVersion) {
    _ = resp.Body.Close()
    return nil, s3ProtectedWriteConflict{}
}
// read size from ContentLength or ContentRange
'@)
)
$attempt = @'
if guarded, ok := item.c.fremote.(interface{ WebDAVMountSingleAttemptWriteback() bool }); ok && guarded.WebDAVMountSingleAttemptWriteback() {
    if !item.info.Dirty { return nil }
    if item.info.WriteNeedsReview { return errors.New("protected S3 write requires review before another upload") }
    if err := item.prepareS3WriteIntent(); err != nil { return err }
    item.s3CommitRunning = true
    defer func() { item.s3CommitRunning = false }()
}
// Transfer the temp file to the remote
'@
$identified = @'
identified, ok := item.c.fremote.(interface{
    WebDAVMountSingleAttemptWriteback() bool
    WebDAVMountIdentifiedWriteback(context.Context, string, string, bool, fs.Object, string, string, func(string) error) (fs.Object, error)
})
id, cacheDigest := item.info.S3WriteID, item.info.S3CacheDigest
unlockMutexForCall(&item.mu, func() {
    if ok && identified.WebDAVMountSingleAttemptWriteback() {
        o, err = identified.WebDAVMountIdentifiedWriteback(ctx, name, base, absent, cacheObj, id, cacheDigest, func(digest string) error {
            return item.recordS3Metadata(ctx, id, digest)
        })
        return
    }
'@

$protectedSave = @'
if guarded, ok := item.c.fremote.(interface{ WebDAVMountSingleAttemptWriteback() bool }); ok && guarded.WebDAVMountSingleAttemptWriteback() {
    return item.c.saveProtectedS3Metadata(osPathMeta, item.info)
}
out, err := os.Create(osPathMeta)
'@
Add-SourceOverlay 'vfs/vfscache/item.go' @(
    @('if statErr != nil {', 'if statErr != nil && !c.supportsS3Review() {'),
    @('if statErr == nil {', @'
if statErr != nil && c.supportsS3Review() && exists && err == nil && !item.info.Dirty {
    item._removeMeta("clean cache file is unavailable")
}
// A pending S3 item's saved size is the size of the edit, even after a restart.
if statErr == nil && (!c.supportsS3Review() || !item.info.Dirty) {
'@),
    @("func (item *Item) _getSize() (size int64, err error) {`n`tfi, err := item._stat()", @'
func (item *Item) _getSize() (size int64, err error) {
    fi, err := item._stat()
    if item.c.supportsS3Review() && item.info.Dirty &&
        (err != nil || !fi.Mode().IsRegular() || fi.Size() != item.info.Size) {
        return 0, errS3PendingCacheSize
    }
'@),
    @('err = item._checkObject(o)', @'
if item.c.supportsS3Review() && item.info.Dirty {
    if _, err := item._getSize(); err != nil { return err }
}
err = item._checkObject(o)
'@),
    @('// Object has disappeared if cacheObj == nil', @'
if item.c.supportsS3Review() && (cacheObj == nil || cacheObj.Size() != item.info.Size) {
    return errS3PendingCacheSize
}
// Object has disappeared if cacheObj == nil
'@),
    @('func (item *Item) Open(o fs.Object) (err error) {', @'
func (item *Item) Open(o fs.Object) (err error) {
    if source, ok := o.(interface{ WebDAVMountS3EditBase(context.Context) (fs.Object, error) }); ok && item.c.supportsS3Review() {
        o, err = source.WebDAVMountS3EditBase(item.c.ctx)
        if err != nil { return err }
    }
'@),
    @('out, err := os.Create(osPathMeta)', $protectedSave),
    @('WriteBase string', "WriteBase string`n`tWriteNeedsReview bool`n`tS3WriteID string`n`tS3MetadataDigest string`n`tS3CacheDigest string"),
    @('type Item struct {', "type Item struct {`n`ts3CommitRunning bool"),
    @('// Transfer the temp file to the remote', $attempt),
    @("`t`tunlockMutexForCall(&item.mu, func() {", $identified),
    @('checkErr(item._save())', @'
if item.c.supportsS3Review() && item.info.Dirty && item.modified {
    if err == nil {
        checkErr(item.sealS3PendingCache())
    } else {
        item.info.S3CacheDigest = ""
    }
}
checkErr(item._save())
if err != nil && item.c.supportsS3Review() { return err }
'@),
    @('        item.c.writeConflicts.Delete(name)', "        item.info.WriteNeedsReview = false`n        item.info.S3WriteID, item.info.S3MetadataDigest, item.info.S3CacheDigest = """", """", """"`n        item.c.writeConflicts.Delete(name)")
)
Add-SourceOverlay 'vfs/vfscache/cache.go' @(
    @('type Cache struct {', "type Cache struct {`n`ts3MetadataStaging string"),
    @('metaRoot:   metaOSPath,', ('metaRoot:   metaOSPath,' + "`n" + '        s3MetadataStaging: file.UNCPath(filepath.Join(parentOSPath, "vfsMeta", ".wdm-s3-writeback")),')),
    @('out["hashType"] = c.hashType', ('out["hashType"] = c.hashType' + "`n" + '    if c.supportsS3Review() { out["s3ReviewCount"] = c.S3ReviewQueue()["total"] }'))
)
Add-SourceOverlay 'vfs/vfs.go' @(
    @('type VFS struct {', "type VFS struct {`n`tS3DeleteLock sync.RWMutex"),
    @('out["protectedRenameBlocked"] = blockedRenames', ('out["protectedRenameBlocked"] = blockedRenames' + "`n" + '    if vfs.S3DeleteEnabled() { out["s3DeleteReview"] = vfs.cache.S3DeletePending() }'))
)
$s3MountReadLock = @'
    if fsys.VFS.S3DeleteEnabled() {
        fsys.VFS.S3DeleteLock.RLock()
        defer fsys.VFS.S3DeleteLock.RUnlock()
    }
'@
Add-SourceOverlay 'cmd/cmount/fs.go' @(
    @('func (fsys *FS) OpenEx(path string, fi *fuse.FileInfo_t) (errc int) {', ('func (fsys *FS) OpenEx(path string, fi *fuse.FileInfo_t) (errc int) {' + "`n" + $s3MountReadLock)),
    @('func (fsys *FS) CreateEx(filePath string, mode uint32, fi *fuse.FileInfo_t) (errc int) {', ('func (fsys *FS) CreateEx(filePath string, mode uint32, fi *fuse.FileInfo_t) (errc int) {' + "`n" + $s3MountReadLock)),
    @('func (fsys *FS) Truncate(path string, size int64, fh uint64) (errc int) {', ('func (fsys *FS) Truncate(path string, size int64, fh uint64) (errc int) {' + "`n" + $s3MountReadLock)),
    @('func (fsys *FS) Release(path string, fh uint64) (errc int) {', ('func (fsys *FS) Release(path string, fh uint64) (errc int) {' + "`n" + $s3MountReadLock)),
    @('func (fsys *FS) Rename(oldPath string, newPath string) (errc int) {', @'
func (fsys *FS) Rename(oldPath string, newPath string) (errc int) {
    if fsys.VFS.S3MoveEnabled() { return translateError(fsys.VFS.S3Move(oldPath, newPath)) }
'@),
    @('func (fsys *FS) Unlink(filePath string) (errc int) {', @'
func (fsys *FS) Unlink(filePath string) (errc int) {
    if fsys.VFS.S3DeleteEnabled() { return translateError(fsys.VFS.S3Delete(filePath)) }
'@)
)
$overlayPath = Join-Path $run 'overlay.json'
$overlay | ConvertTo-Json | Set-Content -LiteralPath $overlayPath -Encoding utf8NoBOM
$env:GOWORK = 'off'
& go -C $source test -mod=readonly -overlay $overlayPath ./backend/s3 -run '^TestProtectedS3Candidate' -count=1 -v
if ($LASTEXITCODE -ne 0) { throw "Protected S3 candidate failed: $run" }
& go -C $source test -mod=readonly -overlay $overlayPath ./vfs/vfscache -run '^TestProtectedS3CacheCandidate$' -count=1 -v
if ($LASTEXITCODE -ne 0) { throw "Protected S3 cache candidate failed: $run" }
if ($WinFsp) {
    if (!$IsWindows -or $engine.goVersion -cne (go version)) { throw 'WinFsp test requires the pinned Windows Go toolchain' }
    $binary=Join-Path $run 'rclone.exe'
    & go -C $source build -mod=readonly -buildvcs=false -trimpath -tags cmount -ldflags '-X github.com/rclone/rclone/fs.VersionSuffix=webdavmount-s3-candidate' -overlay $overlayPath -o $binary .
    if ($LASTEXITCODE -ne 0) { throw "S3 candidate build failed: $run" }
    $previous=[Environment]::GetEnvironmentVariable('WEBDAVMOUNT_S3_ENGINE','Process')
    $previousCollection=[Environment]::GetEnvironmentVariable('WEBDAVMOUNT_COLLECTION_ENGINE','Process')
    try {
        $env:WEBDAVMOUNT_S3_ENGINE=$binary
        & go -C $project test ./desktop/windows -run '^TestProtectedS3(Desktop)?WinFsp$' -count=1 -timeout=100s -v
        if ($LASTEXITCODE -ne 0) { throw "S3 candidate WinFsp test failed: $run" }
        if ($withCollections) {
            $env:WEBDAVMOUNT_COLLECTION_ENGINE=$binary
            & go -C $project test ./desktop/windows -run '^TestProtectedCollectionWinFsp$' -count=1 -timeout=100s -v
            if ($LASTEXITCODE -ne 0) { throw "Combined engine collection test failed: $run" }
        }
    } finally {
        [Environment]::SetEnvironmentVariable('WEBDAVMOUNT_S3_ENGINE',$previous,'Process')
        [Environment]::SetEnvironmentVariable('WEBDAVMOUNT_COLLECTION_ENGINE',$previousCollection,'Process')
    }
    Get-FileHash -LiteralPath $binary
}
if ($RustFS) {
    $envNames=@('RUSTFS_ACCESS_KEY','RUSTFS_SECRET_KEY','WEBDAVMOUNT_RUSTFS_ENDPOINT','WEBDAVMOUNT_RUSTFS_LARGE_MOVE')
    $previous=@{}
    foreach ($envName in $envNames) { $previous[$envName]=[Environment]::GetEnvironmentVariable($envName,'Process') }
    $id=$null
    try {
        $env:RUSTFS_ACCESS_KEY='wdmtest'+[guid]::NewGuid().ToString('N').Substring(0,16)
        $env:RUSTFS_SECRET_KEY=[guid]::NewGuid().ToString('N')
        $image='rustfs/rustfs@sha256:b81d16a90ee25bd9511280127ca1471788c6e874cf0f0da759645f46b2dc1d74'
        $id=& docker run --rm -d --publish '127.0.0.1::9000' --tmpfs '/data:rw,uid=10001,gid=10001,mode=0700' --env RUSTFS_ACCESS_KEY --env RUSTFS_SECRET_KEY $image
        if ($LASTEXITCODE -ne 0 -or $id -notmatch '^[0-9a-f]{64}$') { throw 'Failed to start disposable RustFS' }
        $bound=& docker port $id '9000/tcp'
        if ($LASTEXITCODE -ne 0 -or $bound -notmatch '^127\.0\.0\.1:\d+$') { throw 'RustFS was not bound to an isolated loopback port' }
        $env:WEBDAVMOUNT_RUSTFS_ENDPOINT='http://'+$bound
        $env:WEBDAVMOUNT_RUSTFS_LARGE_MOVE=if ($RustFSLargeMove) { '1' } else { '0' }
        $ready=$false
        for ($attempt=0; $attempt -lt 25; $attempt++) {
            try {
                $probe=Invoke-WebRequest -Uri ($env:WEBDAVMOUNT_RUSTFS_ENDPOINT+'/health') -TimeoutSec 2 -SkipHttpErrorCheck
                if ($probe.StatusCode -lt 500) { $ready=$true; break }
            } catch { Start-Sleep -Milliseconds 350 }
        }
        if (!$ready) { throw 'Disposable RustFS did not become reachable' }
        Write-Output "Testing RustFS 1.0.5 using image $image"
        & go -C $source test -mod=readonly -overlay $overlayPath ./backend/s3 -run '^TestProtectedS3RustFS$' -count=1 -v
        if ($LASTEXITCODE -ne 0) { throw "RustFS acceptance failed: $run" }
    } finally {
        if ($id -match '^[0-9a-f]{64}$') {
            & docker stop $id | Out-Null
            if ($LASTEXITCODE -ne 0) { Write-Warning 'Docker did not confirm disposable fixture shutdown' }
        }
        foreach ($envName in $envNames) { [Environment]::SetEnvironmentVariable($envName,$previous[$envName],'Process') }
    }
}

Write-Output "Candidate checked with a source overlay: $run"


if ($CloudBucket) {
    $previousBucket = $env:WEBDAVMOUNT_TEST_S3_BUCKET
    $previousProvider = $env:WEBDAVMOUNT_TEST_S3_PROVIDER
    $previousPreflight = $env:WEBDAVMOUNT_TEST_S3_PREFLIGHT
    $previousVersionedCopy = $env:WEBDAVMOUNT_TEST_S3_VERSIONED_COPY
    try {
        $env:WEBDAVMOUNT_TEST_S3_BUCKET = $CloudBucket
        $env:WEBDAVMOUNT_TEST_S3_PROVIDER = $CloudProvider
        $env:WEBDAVMOUNT_TEST_S3_PREFLIGHT = if ($CloudPreflight) { '1' } else { $null }
        $env:WEBDAVMOUNT_TEST_S3_VERSIONED_COPY = if ($CloudVersionedCopy) { '1' } else { $null }
        & go -C $source test -mod=readonly -overlay $overlayPath ./backend/s3 -run '^TestProtectedS3CloudBucket$' -count=1 -v
        if ($LASTEXITCODE -ne 0) { throw "Cloud S3 acceptance failed: $run" }
    } finally {
        $env:WEBDAVMOUNT_TEST_S3_BUCKET = $previousBucket
        $env:WEBDAVMOUNT_TEST_S3_PROVIDER = $previousProvider
        $env:WEBDAVMOUNT_TEST_S3_PREFLIGHT = $previousPreflight
        $env:WEBDAVMOUNT_TEST_S3_VERSIONED_COPY = $previousVersionedCopy
    }
}
