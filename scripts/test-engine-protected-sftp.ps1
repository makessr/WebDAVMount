#requires -Version 7.0
param([Parameter(Mandatory)][string]$EngineRoot, [switch]$WinFsp, [switch]$EngineOnly)

$ErrorActionPreference = 'Stop'
$project = Split-Path -Parent $PSScriptRoot
$EngineRoot = (Resolve-Path -LiteralPath $EngineRoot).Path
$source = Join-Path $EngineRoot 'source'
$run = Join-Path (Join-Path $project 'testdata') ('protected-sftp-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $run | Out-Null
& node (Join-Path $project 'build/engine-nosmb/candidate-sftp/apply-mounted-sftp.cjs') $source $EngineRoot $run
if ($LASTEXITCODE -ne 0) { throw 'Protected SFTP patch failed' }
$overlayFile = Join-Path $run 'overlay.json'
if ($EngineOnly) {
    $env:GOWORK = 'off'
    $binary = Join-Path $run 'rclone.exe'
    & go -C $source build -mod=readonly -buildvcs=false -trimpath -tags cmount -ldflags '-X github.com/rclone/rclone/fs.VersionSuffix=webdavmount-sftp-create-candidate' -overlay $overlayFile -o $binary .
    if ($LASTEXITCODE -ne 0) { throw "Failed to build the SFTP candidate engine: $run" }
    & go -C $source test -mod=readonly -overlay $overlayFile ./backend/sftp -run '^(TestSFTPCreateScopeGateUnit|TestReclaimSFTPCreateUnit|TestSFTPUpdateVersionTagTracksSizeAndTime|TestPublishSFTPUpdateReplacesUnchangedFile|TestPublishSFTPUpdateRejectsChangedFile|TestPublishSFTPRemoveChecksVersion|TestPublishSFTPRenameKeepsTargetNames|TestProtectedSFTPCreateOpenSSH)$' -count=1 -v -timeout=120s
    if ($LASTEXITCODE -ne 0) { throw "SFTP candidate unit tests failed: $run" }
    Write-Output "SFTP candidate engine built: $binary"
    return
}
$envNames = @('WEBDAVMOUNT_SFTP_TEST_CONTAINER','WEBDAVMOUNT_SFTP_ENGINE','WEBDAVMOUNT_SFTP_TEST_PORT','WEBDAVMOUNT_SFTP_TEST_HOST_KEY','WEBDAVMOUNT_SFTP_TEST_PASSWORD','GOWORK')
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
