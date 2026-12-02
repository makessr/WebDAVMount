#requires -Version 5.1
param([string]$EvidenceDirectory)
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
$project=Split-Path $PSScriptRoot -Parent
$updater=Join-Path $project 'build\portable\Update-WebDAVMount.ps1'
$updaterBytes=[IO.File]::ReadAllBytes($updater)
if($updaterBytes.Length -lt 3 -or [BitConverter]::ToString($updaterBytes,0,3) -cne 'EF-BB-BF'){
    throw 'The updater must use UTF-8 with BOM for Windows PowerShell 5.1 and non-ASCII package paths.'
}
. $updater
if(!$EvidenceDirectory){$EvidenceDirectory=Join-Path $project ('testdata\upgrade-'+[guid]::NewGuid().ToString('N'))}
[IO.Directory]::CreateDirectory($EvidenceDirectory)|Out-Null
$results=[Collections.Generic.List[object]]::new()
$engineFiles=@('ENGINE.json','SPEC.json','MODULES.json','BACKEND-ALL.txt','MOUNT-RC.txt','apply-writeback.cjs','WEBDAV-WRITEBACK.txt','apply-mounted-move.cjs','WEBDAV-MOVE.txt','VFS-MOVE.txt','CACHE-MOVE.txt','apply-mounted-delete.cjs','CACHE-CASE-RENAME.txt','CACHE-COLLECTION-JOURNAL.txt','CACHE-COLLECTION.txt','VFS-COLLECTION.txt','VFS-DELETE.txt','WEBDAV-COLLECTION-CHANGE.txt','WEBDAV-COLLECTION.txt','WEBDAV-DELETE.txt','apply-mounted-replace.cjs','WEBDAV-REPLACE.txt','WEBDAV-REPLACE-TEST.txt','VFS-REPLACE-BODY.txt','CACHE-REPLACE-BODY.txt','REPLACE-SAVE.txt','BUILD-INFO.txt','README.txt','REBUILD.ps1')
function Assert-UpdateTest([bool]$Condition,[string]$Message){if(!$Condition){throw $Message}}
function New-TestPackage([string]$Name,[string]$Content,[bool]$IncludeUpdater){
    $root=Join-Path $EvidenceDirectory $Name
    [IO.Directory]::CreateDirectory((Join-Path $root 'licenses\fixture'))|Out-Null
    $names=@('WebDAVMount.exe','rclone.exe','使用说明.txt','THIRD_PARTY_NOTICES.txt','RCLONE-README.txt','licenses/fixture/LICENSE')
    if($IncludeUpdater){
        $names+='Update-WebDAVMount.ps1'
        $names+='licenses/fixture/THIRD-PARTY-LICENSE'
        [IO.Directory]::CreateDirectory((Join-Path $root 'engine-build'))|Out-Null
        foreach($file in $engineFiles){$names+='engine-build/'+$file}
    }else{
        [IO.Directory]::CreateDirectory((Join-Path $root 'licenses/retired'))|Out-Null
        $names+='licenses/retired/LICENSE'
    }
    $lines=@()
    foreach($name in $names){
        $path=Join-Path $root $name.Replace('/','\')
        if($name -eq 'Update-WebDAVMount.ps1'){
            [IO.File]::Copy((Join-Path $project 'build/portable/Update-WebDAVMount.ps1'),$path)
        }else{[IO.File]::WriteAllText($path,($Content+':'+$name),[Text.UTF8Encoding]::new($false))}
        $lines+=(Get-UpgradeHash $path)+'  '+$name
    }
    [IO.File]::WriteAllLines((Join-Path $root 'SHA256SUMS.txt'),$lines,[Text.UTF8Encoding]::new($false))
    if($IncludeUpdater){[IO.File]::SetAttributes((Join-Path $root 'licenses/fixture/LICENSE'),[IO.FileAttributes]::ReadOnly)}
    return $root
}
function Test-Rejected([string]$Name,[scriptblock]$Action){
    $rejected=$false
    try{& $Action|Out-Null}catch{$rejected=$true}
    Assert-UpdateTest $rejected ($Name+' was not rejected')
    $results.Add([ordered]@{name=$Name;result='PASS'})
}

$source=New-TestPackage 'source' 'new' $true
foreach($name in $engineFiles){Assert-UpdateTest (Test-UpgradeOwnedName ('engine-build/'+$name)) 'Required provenance filename refused'}
foreach($name in @('engine-build/unknown.json','engine-build/../ENGINE.json','engine-build/sub/ENGINE.json','engine-build/ENGINE.json.','engine-build/ENGINE.json ','engine-build/engine.json')){Assert-UpdateTest (!(Test-UpgradeOwnedName $name)) ('Unexpected provenance path accepted: '+$name)}
$results.Add([ordered]@{name='fixed engine provenance paths accepted';result='PASS'})
$target=New-TestPackage 'target' 'old' $false
[IO.File]::WriteAllText((Join-Path $target 'profiles.enc'),'user-config')
[IO.Directory]::CreateDirectory((Join-Path $target 'cache'))|Out-Null
[IO.File]::WriteAllText((Join-Path $target 'cache\keep'),'user-cache')
$before=Get-UpgradeHash (Join-Path $target 'WebDAVMount.exe')
$preview=Invoke-WebDAVMountUpdate -Source $source -Target $target -ValidateOnly
Assert-UpdateTest ($preview.Status -eq 'validated' -and (Get-UpgradeHash (Join-Path $target 'WebDAVMount.exe')) -eq $before) 'CheckOnly changed a file'
Assert-UpdateTest (@(Get-ChildItem -LiteralPath $target -Directory -Filter '*upgrade*').Count -eq 0) 'CheckOnly created a backup'
$results.Add([ordered]@{name='check only has no mutation';result='PASS'})
$hostExe=Join-Path $PSHOME 'powershell.exe'
if(!(Test-Path -LiteralPath $hostExe)){$hostExe=Join-Path $PSHOME 'pwsh.exe'}
& $hostExe -NoProfile -ExecutionPolicy Bypass -File (Join-Path $source 'Update-WebDAVMount.ps1') -TargetDirectory $target -CheckOnly | Out-Null
Assert-UpdateTest ($LASTEXITCODE -eq 0) 'Standalone CLI CheckOnly failed'
$results.Add([ordered]@{name='standalone CLI resolves its source folder';result='PASS'})
$updated=Invoke-WebDAVMountUpdate -Source $source -Target $target
Assert-UpdateTest ($updated.Status -eq 'updated') 'Update failed'
Assert-UpdateTest ((Get-UpgradeHash (Join-Path $target 'WebDAVMount.exe')) -eq (Get-UpgradeHash (Join-Path $source 'WebDAVMount.exe'))) 'New main hash mismatch'
Assert-UpdateTest ((Get-UpgradeHash (Join-Path $updated.Backup 'WebDAVMount.exe')) -eq $before) 'Backup did not preserve main'
Assert-UpdateTest ((Get-UpgradeHash (Join-Path $updated.Backup 'licenses/retired/LICENSE')) -eq (Get-UpgradeHash (Join-Path $target 'licenses/retired/LICENSE'))) 'Backup omitted retired owned file'
$results.Add([ordered]@{name='obsolete owned files fully backed up and retained at target';result='PASS'})
Assert-UpdateTest (([IO.File]::ReadAllText((Join-Path $target 'profiles.enc'))) -eq 'user-config') 'Config changed'
Assert-UpdateTest (([IO.File]::ReadAllText((Join-Path $target 'cache\keep'))) -eq 'user-cache') 'Cache changed'
Assert-UpdateTest (@(Get-ChildItem -LiteralPath $target -Directory -Filter '.webdavmount-update-stage-*').Count -eq 0) 'Completed stage not cleaned'
$results.Add([ordered]@{name='upgrade backup hashes and user files preserved';result='PASS'})

$rollbackTarget=New-TestPackage 'rollback' 'old' $false
$oldManifest=Read-UpgradeManifest $rollbackTarget $false
$hook={param($Name) if($Name -eq 'rclone.exe'){throw 'injected commit failure'}}
Test-Rejected 'partial failure invokes rollback' {Invoke-WebDAVMountUpdate -Source $source -Target $rollbackTarget -AfterInstall $hook}
foreach($name in $oldManifest.Files.Keys){Assert-UpdateTest ((Get-UpgradeHash (Join-Path $rollbackTarget $name.Replace('/','\'))) -eq $oldManifest.Files[$name]) ('Rollback hash mismatch: '+$name)}
Assert-UpdateTest (!(Test-Path -LiteralPath (Join-Path $rollbackTarget 'Update-WebDAVMount.ps1'))) 'New file survived rollback'
Assert-UpdateTest (!(Test-Path -LiteralPath (Join-Path $rollbackTarget 'engine-build/ENGINE.json'))) 'New engine provenance survived rollback'
$backup=@(Get-ChildItem -LiteralPath $rollbackTarget -Directory -Filter 'WebDAVMount-upgrade-backup-*')[0]
$record=Get-Content -LiteralPath (Join-Path $backup.FullName 'UpgradeRecord.json') -Raw|ConvertFrom-Json
Assert-UpdateTest ($record.status -eq 'rolled_back') 'Rollback journal incorrect'
$results.Add([ordered]@{name='all old files restored after partial write';result='PASS'})

foreach($trigger in @('WebDAVMount.exe','SHA256SUMS.txt')){
    $late=New-TestPackage ('rollback-'+$trigger.Replace('.','-')) 'old' $false
    $previous=Read-UpgradeManifest $late $false
    $hook={param($Name) if($Name -eq $trigger){throw 'injected late commit failure'}}
    Test-Rejected ('rollback after '+$trigger) {Invoke-WebDAVMountUpdate -Source $source -Target $late -AfterInstall $hook}
    $restored=Read-UpgradeManifest $late $false
    Assert-UpdateTest ($restored.ManifestHash -eq $previous.ManifestHash) 'Old manifest was not restored'
}

$tampered=New-TestPackage 'tampered' 'new' $true
[IO.File]::AppendAllText((Join-Path $tampered 'rclone.exe'),'corruption')
Test-Rejected 'tampered source' {Invoke-WebDAVMountUpdate -Source $tampered -Target $rollbackTarget}
$traversal=New-TestPackage 'traversal' 'new' $true
[IO.File]::AppendAllText((Join-Path $traversal 'SHA256SUMS.txt'),(('0'*64)+'  ../outside.txt'))
Test-Rejected 'manifest traversal' {Invoke-WebDAVMountUpdate -Source $traversal -Target $rollbackTarget}
$duplicate=New-TestPackage 'duplicate' 'new' $true
$line=@(Get-Content -LiteralPath (Join-Path $duplicate 'SHA256SUMS.txt') -Encoding UTF8)[0]
[IO.File]::AppendAllText((Join-Path $duplicate 'SHA256SUMS.txt'),$line)
Test-Rejected 'duplicate manifest item' {Invoke-WebDAVMountUpdate -Source $duplicate -Target $rollbackTarget}
$unknown=New-TestPackage 'unknown-file' 'old' $false
[IO.File]::WriteAllText((Join-Path $unknown 'Update-WebDAVMount.ps1'),'user-created')
Test-Rejected 'unowned destination collision' {Invoke-WebDAVMountUpdate -Source $source -Target $unknown}
Assert-UpdateTest (([IO.File]::ReadAllText((Join-Path $unknown 'Update-WebDAVMount.ps1'))) -eq 'user-created') 'Collision file changed'
$engineCollision=New-TestPackage 'unowned-engine-provenance' 'old' $false
[IO.Directory]::CreateDirectory((Join-Path $engineCollision 'engine-build'))|Out-Null
[IO.File]::WriteAllText((Join-Path $engineCollision 'engine-build/ENGINE.json'),'user-created')
Test-Rejected 'unowned engine provenance collision' {Invoke-WebDAVMountUpdate -Source $source -Target $engineCollision}
Assert-UpdateTest ([IO.File]::ReadAllText((Join-Path $engineCollision 'engine-build/ENGINE.json')) -eq 'user-created') 'User engine metadata was overwritten'
Test-Rejected 'same source and target' {Invoke-WebDAVMountUpdate -Source $source -Target $source}
Test-Rejected 'nested source and target' {Invoke-WebDAVMountUpdate -Source $source -Target (Join-Path $source 'licenses')}
$locked=New-TestPackage 'locked' 'old' $false
$lock=[IO.File]::Open((Join-Path $locked 'rclone.exe'),[IO.FileMode]::Open,[IO.FileAccess]::Read,[IO.FileShare]::None)
try{Test-Rejected 'locked target file' {Invoke-WebDAVMountUpdate -Source $source -Target $locked}}finally{$lock.Dispose()}

$installed=New-TestPackage 'installed' 'old' $false
$installerSource=New-TestPackage 'installer-source' 'new' $true
$extraNames=@('WebDAVMount.install','uninstall.exe','安装与卸载.txt','licenses/NSIS/COPYING')
foreach($root in @($installed,$installerSource)){
    [IO.Directory]::CreateDirectory((Join-Path $root 'licenses/NSIS'))|Out-Null
    foreach($name in $extraNames){
        $value=if($name -eq 'WebDAVMount.install'){'WebDAVMount-8AC56D6F-43A6-4E37-A0D0-36DF969B1648'}else{$root+':'+$name}
        [IO.File]::WriteAllText((Join-Path $root $name),$value,[Text.UTF8Encoding]::new($false))
    }
}
$oldExtra=@{};foreach($name in $extraNames){$oldExtra[$name]=Get-UpgradeHash (Join-Path $installed $name)}
$oldEntry=Get-UpgradeHash (Join-Path $installed 'WebDAVMount.exe')
Test-Rejected 'portable updater refuses installed application' {Invoke-WebDAVMountUpdate -Source $installerSource -Target $installed}
Test-Rejected 'installer commit failure rolls back all program and installer files' {
    Invoke-WebDAVMountUpdate -Source $installerSource -Target $installed -InstalledPackage -BeforeComplete {throw 'injected registration failure'}
}
foreach($name in $extraNames){Assert-UpdateTest ((Get-UpgradeHash (Join-Path $installed $name)) -eq $oldExtra[$name]) ('Installer rollback mismatch: '+$name)}
Assert-UpdateTest ((Get-UpgradeHash (Join-Path $installed 'WebDAVMount.exe')) -eq $oldEntry) 'Installer rollback did not restore entry point'
$updated=Invoke-WebDAVMountUpdate -Source $installerSource -Target $installed -InstalledPackage
foreach($name in $extraNames){Assert-UpdateTest ((Get-UpgradeHash (Join-Path $installed $name)) -eq (Get-UpgradeHash (Join-Path $installerSource $name))) ('Installer update mismatch: '+$name)}
$results.Add([ordered]@{name='installer payload upgraded with verified old backups';result='PASS'})
$armPe=[byte[]]::new(70)
$armPe[0]=0x4D;$armPe[1]=0x5A;$armPe[60]=64;$armPe[64]=0x50;$armPe[65]=0x45
$armPe[68]=0x64;$armPe[69]=0xAA
foreach($root in @($installed,$installerSource)){
    $exe=Join-Path $root 'WebDAVMount.exe'
    [IO.File]::WriteAllBytes($exe,$armPe)
    $manifest=Join-Path $root 'SHA256SUMS.txt'
    $lines=(Get-Content -LiteralPath $manifest -Encoding UTF8) -creplace '^[a-f0-9]{64}  WebDAVMount\.exe$',((Get-UpgradeHash $exe)+'  WebDAVMount.exe')
    [IO.File]::WriteAllLines($manifest,$lines,[Text.UTF8Encoding]::new($false))
    [IO.File]::WriteAllText((Join-Path $root 'WebDAVMount.install'),'WebDAVMount-ARM64-8AC56D6F-43A6-4E37-A0D0-36DF969B1648')
}
$validated=Invoke-WebDAVMountUpdate -Source $installerSource -Target $installed -InstalledPackage -ValidateOnly
Assert-UpdateTest ($validated.Status -eq 'validated') 'ARM64 installed marker was refused'
$results.Add([ordered]@{name='ARM64 installed marker accepted for an ARM64 payload';result='PASS'})
[IO.File]::WriteAllText((Join-Path $installed 'WebDAVMount.install'),'WebDAVMount-8AC56D6F-43A6-4E37-A0D0-36DF969B1648')
Test-Rejected 'x64 installation marker refused for an ARM64 payload' {
    Invoke-WebDAVMountUpdate -Source $installerSource -Target $installed -InstalledPackage -ValidateOnly
}
$longSource=New-TestPackage 'long-notice-source' 'new' $true
$longTarget=New-TestPackage ('long-target-'+('x'*35)) 'old' $false
$longName='licenses/fixture/NOTICE.'+('a'*64)
[IO.File]::WriteAllText((Join-Path $longSource $longName),'test notice')
[IO.File]::AppendAllText((Join-Path $longSource 'SHA256SUMS.txt'),((Get-UpgradeHash (Join-Path $longSource $longName))+'  '+$longName+"`n"))
Test-Rejected 'long working paths fail before any stage is created' {Invoke-WebDAVMountUpdate -Source $longSource -Target $longTarget}
Assert-UpdateTest (@(Get-ChildItem -LiteralPath $longTarget -Directory -Filter '.webdavmount-update-stage-*').Count -eq 0) 'Long path rejection left a stage'
Assert-UpdateTest ((Read-UpgradeManifest $longTarget $false).Files.Count -gt 0) 'Long path rejection changed old program'
$oldLong=New-TestPackage ('long-retired-'+('x'*35)) 'old' $false
$retiredName='licenses/retired/NOTICE.'+('b'*64)
[IO.File]::WriteAllText((Join-Path $oldLong $retiredName),'old long notice')
[IO.File]::AppendAllText((Join-Path $oldLong 'SHA256SUMS.txt'),((Get-UpgradeHash (Join-Path $oldLong $retiredName))+'  '+$retiredName+"`n"))
$oldLongManifest=(Read-UpgradeManifest $oldLong $false).ManifestHash
Test-Rejected 'retired-file backup path limit rejects before staging' {Invoke-WebDAVMountUpdate -Source $source -Target $oldLong}
Assert-UpdateTest (@(Get-ChildItem -LiteralPath $oldLong -Directory -Filter '.webdavmount-update-stage-*').Count -eq 0) 'Retired path rejection left stage'
Assert-UpdateTest ((Read-UpgradeManifest $oldLong $false).ManifestHash -eq $oldLongManifest) 'Retired path rejection changed installation'
$report=[ordered]@{powershell=$PSVersionTable.PSVersion.ToString();results=@($results.ToArray());count=$results.Count}
$report|ConvertTo-Json -Depth 5|Set-Content -LiteralPath (Join-Path $EvidenceDirectory 'results.json') -Encoding UTF8
Write-Output ($results.Count.ToString()+' upgrade checks passed; '+$EvidenceDirectory)
