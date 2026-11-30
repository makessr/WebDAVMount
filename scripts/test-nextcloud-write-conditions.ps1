#requires -Version 7.0
param([string]$Engine, [switch]$FileWrite, [switch]$MutationProbe)
$ErrorActionPreference = 'Stop'
$project = Split-Path $PSScriptRoot -Parent
$image = 'nextcloud@sha256:d379e08c5e74f2209675bec4e274eba3ba586a0f3c0c200ac078c81b396bf6a9'
$names = @('NEXTCLOUD_ADMIN_USER', 'NEXTCLOUD_ADMIN_PASSWORD', 'SQLITE_DATABASE', 'NEXTCLOUD_TRUSTED_DOMAINS',
    'WEBDAVMOUNT_NEXTCLOUD_FIXTURE_URL', 'WEBDAVMOUNT_NEXTCLOUD_FIXTURE_PASSWORD', 'WEBDAVMOUNT_COLLECTION_ENGINE',
    'WEBDAVMOUNT_NEXTCLOUD_FILE_WRITE_TEST', 'WEBDAVMOUNT_NEXTCLOUD_MUTATION_PROBE')
$previous = @{}
foreach ($name in $names) { $previous[$name] = [Environment]::GetEnvironmentVariable($name, 'Process') }
$container = $null
try {
    if ($FileWrite -and !$Engine) { throw 'Specify -Engine to test dedicated Nextcloud writeback' }
    $env:WEBDAVMOUNT_COLLECTION_ENGINE = if ($Engine) { (Resolve-Path -LiteralPath $Engine).Path } else { $null }
    $env:WEBDAVMOUNT_NEXTCLOUD_FILE_WRITE_TEST = if ($FileWrite) { '1' } else { $null }
    $env:WEBDAVMOUNT_NEXTCLOUD_MUTATION_PROBE = if ($MutationProbe) { '1' } else { $null }
    $env:NEXTCLOUD_ADMIN_USER = 'fixture'
    $env:NEXTCLOUD_ADMIN_PASSWORD = [guid]::NewGuid().ToString('N')
    $env:SQLITE_DATABASE = 'fixture'
    $env:NEXTCLOUD_TRUSTED_DOMAINS = '127.0.0.1'
    $container = & docker run --rm -d --publish '127.0.0.1::80' --env NEXTCLOUD_ADMIN_USER --env NEXTCLOUD_ADMIN_PASSWORD --env SQLITE_DATABASE --env NEXTCLOUD_TRUSTED_DOMAINS $image
    if ($LASTEXITCODE -ne 0 -or $container -notmatch '^[a-f0-9]{64}$') { throw 'Could not start the disposable Nextcloud fixture' }
    $binding = & docker port $container '80/tcp'
    if ($LASTEXITCODE -ne 0 -or $binding -notmatch '^127\.0\.0\.1:\d+$') { throw 'Nextcloud fixture was not bound to loopback' }
    $endpoint = 'http://' + $binding
    $ready = $false
    $deadline = [DateTime]::UtcNow.AddMinutes(3)
    while ([DateTime]::UtcNow -lt $deadline) {
        try {
            $status = Invoke-RestMethod -Uri ($endpoint + '/status.php') -TimeoutSec 2
            if ($status.installed -and !$status.maintenance) { $ready = $true; break }
        } catch {
            # Apache starts after Nextcloud initialization.
        }
        Start-Sleep -Milliseconds 500
    }
    if (!$ready) { throw 'Disposable Nextcloud did not become ready' }
    Write-Output "Checking Nextcloud $($status.versionstring) ($image)"
    $env:WEBDAVMOUNT_NEXTCLOUD_FIXTURE_URL = $endpoint + '/remote.php/dav/files/fixture/'
    $env:WEBDAVMOUNT_NEXTCLOUD_FIXTURE_PASSWORD = $env:NEXTCLOUD_ADMIN_PASSWORD
    & go -C $project test ./desktop/windows -run '^TestNextcloudWriteConditions$' -count=1 -v
    if ($LASTEXITCODE -ne 0) { throw 'Nextcloud write conditions failed' }
} finally {
    if ($container -match '^[a-f0-9]{64}$') {
        & docker stop $container | Out-Null
        if ($LASTEXITCODE -ne 0) { Write-Warning 'Docker could not confirm Nextcloud fixture shutdown' }
    }
    foreach ($name in $names) { [Environment]::SetEnvironmentVariable($name, $previous[$name], 'Process') }
}
