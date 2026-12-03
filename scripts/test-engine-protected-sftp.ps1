#requires -Version 7.0
param([Parameter(Mandatory)][string]$EngineRoot, [switch]$WinFsp, [switch]$EngineOnly)

$ErrorActionPreference = 'Stop'
$project = Split-Path -Parent $PSScriptRoot
$EngineRoot = (Resolve-Path -LiteralPath $EngineRoot).Path
$source = Join-Path $EngineRoot 'source'
$fixture = Join-Path $project 'build/engine-nosmb/candidate-sftp'
$run = Join-Path (Join-Path $project 'testdata') ('protected-sftp-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $run | Out-Null
$overlay = Get-Content -LiteralPath (Join-Path $EngineRoot 'overlay.json') -Raw | ConvertFrom-Json -AsHashtable
foreach ($artifact in @(
    @('SFTP-CREATE','backend/sftp/mountbridge_create_candidate.go'),
    @('SFTP-CREATE-TEST','backend/sftp/mountbridge_create_candidate_test.go'),
    @('SFTP-MOUNT','backend/sftp/mountbridge_create_mount.go'),
    @('SFTP-CACHE','vfs/vfscache/mountbridge_create_cache.go'),
    @('SFTP-CREATE-UNIT-TEST','backend/sftp/mountbridge_create_unit_test.go')
)) {
    $copy = Join-Path $run (Split-Path -Leaf $artifact[1])
    Copy-Item -LiteralPath (Join-Path $fixture ($artifact[0]+'.txt')) -Destination $copy
    $overlay.Replace[(Join-Path $source $artifact[1])] = $copy
}
function Patch-SFTPSource([string]$relative, [array]$replacements) {
    $destination = Join-Path $source $relative
    $original = $overlay.Replace[$destination]
    if (!$original) { $original = $destination }
    $text = [IO.File]::ReadAllText($original).Replace(([string][char]13+[char]10),[string][char]10)
    foreach ($pair in $replacements) {
        if ([regex]::Matches($text, [regex]::Escape($pair[0])).Count -ne 1) {
            throw "Expected one insertion point in $relative for $($pair[0])"
        }
        $text = $text.Replace($pair[0],$pair[1])
    }
    $copy = Join-Path $run ($relative.Replace('/','-'))
    [IO.File]::WriteAllText($copy,$text)
    $overlay.Replace[$destination] = $copy
}
$backend = @()
foreach ($signature in @(
    'func (f *Fs) Put(ctx context.Context, in io.Reader, src fs.ObjectInfo, options ...fs.OpenOption) (fs.Object, error) {',
    'func (f *Fs) PutStream(ctx context.Context, in io.Reader, src fs.ObjectInfo, options ...fs.OpenOption) (fs.Object, error) {',
    'func (f *Fs) Move(ctx context.Context, src fs.Object, remote string) (fs.Object, error) {'
)) {
    $backend += ,@($signature, ($signature + [char]10 + '    if f.WebDAVMountProtectedWrite() { return nil, errSFTPPublishUnsupported }'))
}
foreach ($signature in @(
    'func (f *Fs) Mkdir(ctx context.Context, dir string) error {',
    'func (f *Fs) Rmdir(ctx context.Context, dir string) error {',
    'func (f *Fs) DirMove(ctx context.Context, src fs.Fs, srcRemote, dstRemote string) error {'
)) {
    $backend += ,@($signature, ($signature + [char]10 + '    if f.WebDAVMountProtectedWrite() { return errSFTPPublishUnsupported }'))
}
foreach ($signature in @(
    'func (o *Object) Remove(ctx context.Context) error {',
    'func (o *Object) Update(ctx context.Context, in io.Reader, src fs.ObjectInfo, options ...fs.OpenOption) error {'
)) {
    $backend += ,@($signature, ($signature + [char]10 + '    if o.fs.WebDAVMountProtectedWrite() { return errSFTPPublishUnsupported }'))
}
$modtime = 'func (o *Object) SetModTime(ctx context.Context, modTime time.Time) error {'
$backend += ,@($modtime, ($modtime + [char]10 + '    if o.fs.WebDAVMountProtectedWrite() { return nil }'))
$iterator = 'for _, info := range infos {'
$backend += ,@($iterator, ($iterator + [char]10 + '    if f.WebDAVMountProtectedWrite() && isSFTPCreateStage(info.Name()) { continue }'))
Patch-SFTPSource 'backend/sftp/sftp.go' $backend
Patch-SFTPSource 'vfs/file.go' (,
    @('// Open the correct sort of handle', @"
    if backend, ok := f.Fs().(interface{ WebDAVMountSFTPCreateScope() string }); write && ok && backend.WebDAVMountSFTPCreateScope() != "" {
        cache := f.VFS().cache
        if f.DirEntry() != nil || cache == nil || f.VFS().Opt.CacheMode < vfscommon.CacheModeWrites || cache.SFTPCreatePending(f.CachePath()) {
            return nil, EPERM
        }
    }
    // Open the correct sort of handle
"@)
)
Patch-SFTPSource 'vfs/vfscache/cache.go' @(
    @('type Cache struct {', ('type Cache struct {' + [char]10 + '    sftpStaging string')),
    @('metaRoot:   metaOSPath,', ('metaRoot:   metaOSPath,' + [char]10 + '        sftpStaging: file.UNCPath(filepath.Join(parentOSPath, ".mountbridge-sftp-create")),'))
)
$store = @"
        if sftpJournal != "" {
            if item.opens != 0 || item.sftpWriteRunning || !absent {
                return errors.New("protected SFTP write requires a closed new file")
            }
            if err := item.syncSFTPPending(cacheObj.Size()); err != nil {
                return err
            }
            if err := createDir(item.c.sftpStaging); err != nil {
                return err
            }
            item.sftpWriteRunning = true
            defer func() { item.sftpWriteRunning = false }()
        }
        unlockMutexForCall(&item.mu, func() {
            if sftpJournal != "" {
                backend := item.c.fremote.(interface{
                    WebDAVMountSFTPWriteback(context.Context, string, bool, fs.Object, string) (fs.Object, error)
                })
                o, err = backend.WebDAVMountSFTPWriteback(ctx, name, absent, cacheObj, sftpJournal)
                return
            }
"@
Patch-SFTPSource 'vfs/vfscache/item.go' @(
    @('type Item struct {', ('type Item struct {' + [char]10 + '    sftpWriteRunning bool')),
    @('out, err := os.Create(osPathMeta)', ('if item.c.sftpCreateJournal(item.name) != "" { return item.c.saveSFTPCacheMetadata(osPathMeta, item.info) }' + [char]10 + '    out, err := os.Create(osPathMeta)')),
    @('func (item *Item) _store(ctx context.Context, storeFn StoreFn) (err error) {', ('func (item *Item) _store(ctx context.Context, storeFn StoreFn) (err error) {' + [char]10 + '    sftpJournal := item.c.sftpCreateJournal(item.name)')),
    @("unlockMutexForCall(&item.mu, func() {`n`t`t`tif guarded, ok := item.c.fremote", ($store + [char]10 + '            if guarded, ok := item.c.fremote')),
    @("// Show item is clean and is eligible for cache removal`n`titem.info.Dirty = false", @"
    // Show item is clean and is eligible for cache removal
    if sftpJournal != "" {
        item.info.WriteNew = false
    }
    item.info.Dirty = false
"@),
    @("err = item._save()`n`tif err != nil {`n`t`tfs.Errorf(item.name, ""vfs cache: failed to write metadata file: %v"", err)", @"
    err = item._save()
    if err != nil {
        if sftpJournal != "" {
            item.info.Dirty, item.info.WriteNew = true, true
            return err
        }
        fs.Errorf(item.name, "vfs cache: failed to write metadata file: %v", err)
"@),
    @("// defer log.Trace(o, ""item=%p"", item)(""err=%v"", &err)`n`titem.mu.Lock()`n`tdefer item.mu.Unlock()", @"
    // defer log.Trace(o, "item=%p", item)("err=%v", &err)
    item.mu.Lock()
    defer item.mu.Unlock()
    if item.sftpWriteRunning {
        return errors.New("protected SFTP upload is using the cache")
    }
"@)
)
$overlayFile = Join-Path $run 'overlay.json'
$overlay | ConvertTo-Json | Set-Content -LiteralPath $overlayFile -Encoding utf8NoBOM
if ($EngineOnly) {
    $env:GOWORK = 'off'
    $binary = Join-Path $run 'rclone.exe'
    & go -C $source build -mod=readonly -buildvcs=false -trimpath -tags cmount -ldflags '-X github.com/rclone/rclone/fs.VersionSuffix=webdavmount-sftp-create-candidate' -overlay $overlayFile -o $binary .
    if ($LASTEXITCODE -ne 0) { throw "Failed to build the SFTP candidate engine: $run" }
    & go -C $source test -mod=readonly -overlay $overlayFile ./backend/sftp -run '^(TestSFTPCreateScopeGateUnit|TestReclaimSFTPCreateUnit|TestProtectedSFTPCreateOpenSSH)$' -count=1 -v -timeout=120s
    if ($LASTEXITCODE -ne 0) { throw "SFTP candidate unit tests failed: $run" }
    Write-Output "SFTP candidate engine built: $binary"
    return
}$envNames = @('WEBDAVMOUNT_SFTP_TEST_CONTAINER','WEBDAVMOUNT_SFTP_ENGINE','WEBDAVMOUNT_SFTP_TEST_PORT','WEBDAVMOUNT_SFTP_TEST_HOST_KEY','WEBDAVMOUNT_SFTP_TEST_PASSWORD','GOWORK')
$previous = @{}
foreach ($key in $envNames) { $previous[$key] = [Environment]::GetEnvironmentVariable($key, 'Process') }
$id = $null
try {
    if ($WinFsp -and !$IsWindows) { throw 'WinFsp acceptance requires Windows' }
    $env:GOWORK = 'off'
    if ($WinFsp) {
        $binary = Join-Path $run 'rclone.exe'
        & go -C $source build -mod=readonly -buildvcs=false -trimpath -tags cmount -ldflags '-X github.com/rclone/rclone/fs.VersionSuffix=webdavmount-sftp-create-candidate' -overlay $overlayFile -o $binary .
        if ($LASTEXITCODE -ne 0) { throw "Failed to build the SFTP mount candidate: $run" }
        $env:WEBDAVMOUNT_SFTP_ENGINE = $binary
    }
    $ports = @()
    if ($WinFsp) { $ports = @('--publish','127.0.0.1::22') }
    $id = & docker run --rm -d @ports ubuntu:24.04 sleep 300
    if ($LASTEXITCODE -ne 0 -or $id -notmatch '^[a-f0-9]{64}$') {
        throw 'Could not start the isolated OpenSSH environment'
    }
    $packages = if ($WinFsp) { 'openssh-server' } else { 'openssh-sftp-server' }
    & docker exec $id sh -c ('apt-get update -qq && apt-get install -y -qq --no-install-recommends ' + $packages + ' && mkdir /publication-probe') *> (Join-Path $run 'openssh-install.log')
    if ($LASTEXITCODE -ne 0) { throw "Could not prepare SFTP: $run" }
    $env:WEBDAVMOUNT_SFTP_TEST_CONTAINER = $id
    & go -C $source test -mod=readonly -overlay $overlayFile ./backend/sftp -run '^TestProtectedSFTPCreateOpenSSH$' -count=1 -v -timeout=60s
    if ($LASTEXITCODE -ne 0) { throw "Protected SFTP test failed: $run" }
    if ($WinFsp) {
        & docker exec $id sh -c "useradd -m -s /bin/sh mountfixture && mkdir -p /run/sshd && chown mountfixture:mountfixture /publication-probe && printf 'original contents' > /publication-probe/existing.txt"
        if ($LASTEXITCODE -ne 0) { throw "Could not prepare the isolated SSH account: $run" }
        $env:WEBDAVMOUNT_SFTP_TEST_PASSWORD = [guid]::NewGuid().ToString('N')
        ('mountfixture:' + $env:WEBDAVMOUNT_SFTP_TEST_PASSWORD) | & docker exec -i $id sh -c "tr -d '\r' | chpasswd"
        if ($LASTEXITCODE -ne 0) { throw "Could not provision the isolated SSH account: $run" }
        & docker exec $id /usr/sbin/sshd -o PasswordAuthentication=yes -o PermitRootLogin=no -o AllowUsers=mountfixture
        if ($LASTEXITCODE -ne 0) { throw "Could not start the isolated SSH listener: $run" }
        $address = & docker port $id '22/tcp'
        if ($LASTEXITCODE -ne 0 -or $address -notmatch '^127\.0\.0\.1:(\d+)$') { throw 'Expected a loopback-only SSH listener' }
        $env:WEBDAVMOUNT_SFTP_TEST_PORT = $Matches[1]
        $hostKey = & docker exec $id cat '/etc/ssh/ssh_host_ed25519_key.pub'
        if ($LASTEXITCODE -ne 0 -or $hostKey -notmatch '^(ssh-ed25519 [a-zA-Z0-9+/=]+) ') { throw 'Expected the dedicated SSH host public key' }
        $env:WEBDAVMOUNT_SFTP_TEST_HOST_KEY = $Matches[1]
        & go -C $project test ./desktop/windows -run '^TestProtectedSFTPMountWinFsp$' -count=1 -v -timeout=80s
        if ($LASTEXITCODE -ne 0) { throw "Protected SFTP WinFsp test failed: $run" }
    }
    Write-Output "Candidate checked with a source overlay: $run"
} finally {
    foreach ($key in $envNames) { [Environment]::SetEnvironmentVariable($key, $previous[$key], 'Process') }
    if ($id -is [string] -and $id -match '^[a-f0-9]{64}$') { & docker stop $id | Out-Null }
}
