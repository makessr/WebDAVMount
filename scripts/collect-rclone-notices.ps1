#requires -Version 7.0
param([string]$Engine,[string]$OutputDirectory,[ValidateRange(1,8)][int]$Parallelism=4,[string]$EngineManifest)
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
$project=Split-Path $PSScriptRoot -Parent
if(!$Engine){$Engine=Join-Path $project 'bin/rclone.exe'}
if(!$OutputDirectory){$OutputDirectory=Join-Path $project ('testdata/rclone-notices-'+[guid]::NewGuid().ToString('N'))}
$activation=Join-Path $env:LOCALAPPDATA 'Programs/MultiPanDev/Activate.ps1'
if(Test-Path -LiteralPath $activation){. $activation}
$go=(Get-Command go -CommandType Application).Source
. (Join-Path $PSScriptRoot 'engine-identity.ps1')
$identity=Get-EngineIdentity $Engine $EngineManifest
$binaryHash=(Get-FileHash -LiteralPath $Engine -Algorithm SHA256).Hash.ToLowerInvariant()
$info=@(& $go version -m $Engine)
if($LASTEXITCODE -ne 0){throw 'Cannot inspect engine build information'}
$modules=@();$mainVersion=$null
foreach($line in $info){
    if($line -match '^\s*=>\s'){throw 'Replaced modules require a separate source review'}
    if($line -match '^\s*mod\s+github.com/rclone/rclone\s+(v\S+)'){$mainVersion=$Matches[1]}
    if($line -match '^\s*dep\s+(\S+)\s+(\S+)\s+(h1:\S+)'){
        $modules+=[pscustomobject]@{name=$Matches[1];version=$Matches[2];expectedSum=$Matches[3];kind='dependency'}
    }
}
$mainVersion=$identity.Version
if(!$modules.Count){throw 'Expected rclone dependency build information'}
$modules+=[pscustomobject]@{name='github.com/rclone/rclone';version=$mainVersion;expectedSum=$identity.MainSum;kind='engine-source'}
if(Test-Path -LiteralPath $OutputDirectory){throw 'Collection output already exists'}
[IO.Directory]::CreateDirectory($OutputDirectory)|Out-Null
$OutputDirectory=[IO.Path]::GetFullPath($OutputDirectory)
$context=Join-Path $OutputDirectory '.download-context'
[IO.Directory]::CreateDirectory($context)|Out-Null
[IO.File]::WriteAllText((Join-Path $context 'go.mod'),"module webdavmount.notice.collector`n`ngo 1.26.0`n",[Text.UTF8Encoding]::new($false))
$records=@($modules | ForEach-Object -ThrottleLimit $Parallelism -Parallel {
    $ErrorActionPreference='Stop'
    $m=$_;$destinationRoot=$using:OutputDirectory;$goExe=$using:go;$working=$using:context
    $sha=[Security.Cryptography.SHA256]::Create()
    try{$id=([BitConverter]::ToString($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($m.name+'@'+$m.version)))).Replace('-','').Substring(0,16).ToLowerInvariant()}finally{$sha.Dispose()}
    # Keep updater staging/backup paths within Windows PowerShell 5.1 limits.
    # The exact module identity remains in collection.json, not the directory name.
    $folder='rclone_'+$id
    $target=Join-Path $destinationRoot $folder
    $r=[ordered]@{name=$m.name;version=$m.version;kind=$m.kind;expectedSum=$m.expectedSum;downloadSum=$null;status='failed';folder=$folder;files=@();error=$null}
    try {
        $json=(& $goExe -C $working mod download -json ($m.name+'@'+$m.version) 2>$null) -join "`n"
        $exit=$LASTEXITCODE
        $download=$json|ConvertFrom-Json
        if($exit -ne 0 -or $download.PSObject.Properties['Error']){throw 'Exact module download failed; retry this module before publication'}
        if($download.Path -cne $m.name -or $download.Version -cne $m.version){throw 'Downloaded module identity mismatch'}
        $r.downloadSum=$download.Sum
        if($m.expectedSum -and $download.Sum -cne $m.expectedSum){throw 'Downloaded module checksum differs from embedded binary build information'}
        $source=[IO.Path]::GetFullPath($download.Dir)
        if(([IO.File]::GetAttributes($source) -band [IO.FileAttributes]::ReparsePoint) -ne 0){throw 'Reparse module directory refused'}
        # Go module cache is read-only input. Preserve original bytes; do not
        # infer that every notice relates to linked code or satisfies all terms.
        $candidates=@(Get-ChildItem -LiteralPath $source -Recurse -File -Force | Where-Object Name -Match '^(LICENSE|LICENCE|COPYING|NOTICE|PATENTS)([._-].*)?$')
        if(!$candidates.Count){throw 'No matching notice files in exact module archive'}
        [IO.Directory]::CreateDirectory($target)|Out-Null
        foreach($file in $candidates){
            if(($file.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0){throw 'Reparse notice file refused'}
            $relative=[IO.Path]::GetRelativePath($source,$file.FullName).Replace('\','/')
            $fileName=$file.Name
            if($relative.Contains('/') -or $fileName -cnotmatch '^(LICENSE|LICENCE|COPYING|NOTICE|PATENTS)([._-][A-Za-z0-9_.-]+)?$'){
                $hasher=[Security.Cryptography.SHA256]::Create()
                try{$suffix=([BitConverter]::ToString($hasher.ComputeHash([Text.Encoding]::UTF8.GetBytes($relative)))).Replace('-','').ToLowerInvariant()}finally{$hasher.Dispose()}
                $fileName='NOTICE.'+$suffix.Substring(0,16)
            }
            $to=Join-Path $target $fileName
            [IO.File]::Copy($file.FullName,$to,$false)
            [IO.File]::SetAttributes($to,[IO.FileAttributes]::Normal)
            $hash=(Get-FileHash -LiteralPath $file.FullName -Algorithm SHA256).Hash.ToLowerInvariant()
            if((Get-FileHash -LiteralPath $to -Algorithm SHA256).Hash.ToLowerInvariant() -ne $hash){throw 'Copied notice hash mismatch'}
            $r.files+= [ordered]@{source=$relative;file=$fileName;sha256=$hash;bytes=$file.Length}
        }
        $r.status='collected'
    }catch{$r.error=$_.Exception.Message}
    [pscustomobject]$r
}|Sort-Object name)
$failed=@($records|Where-Object status -ne 'collected')
$report=[ordered]@{engineVersion=$mainVersion;engineSha256=$binaryHash;utc=[DateTime]::UtcNow.ToString('o');dependencies=$modules.Count-1;collected=@($records|Where-Object status -eq 'collected').Count;failed=$failed.Count;records=$records;scope='Exact module checksums compared with embedded dependency sums; root and nested notice files copied verbatim. Legal terms and attribution completeness are not automatically reviewed.'}
[IO.File]::WriteAllText((Join-Path $OutputDirectory 'collection.json'),($report|ConvertTo-Json -Depth 8),[Text.UTF8Encoding]::new($false))
Write-Output ("rclone {0}: collected {1}/{2}; unresolved {3}; {4}" -f $mainVersion,$report.collected,$modules.Count,$failed.Count,$OutputDirectory)
if($failed.Count){$failed|Select-Object name,version,error|Format-Table -AutoSize;exit 2}
