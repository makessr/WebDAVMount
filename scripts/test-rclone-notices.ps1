#requires -Version 7.0
$ErrorActionPreference='Stop'
$project=Split-Path $PSScriptRoot -Parent
$activate=Join-Path $env:LOCALAPPDATA 'Programs/MultiPanDev/Activate.ps1';if(Test-Path $activate){. $activate}
. (Join-Path $PSScriptRoot engine-identity.ps1)
$source=(Get-EngineIdentity (Join-Path $project bin/rclone.exe)).Collection
$root=Join-Path $project ('testdata/notice-tests-'+[guid]::NewGuid().ToString('N'))
[IO.Directory]::CreateDirectory($root)|Out-Null
$results=[Collections.Generic.List[string]]::new()
$verify=Join-Path $project 'scripts/verify-rclone-notices.ps1'
$inventory=Get-Content (Join-Path $source collection.json) -Raw|ConvertFrom-Json
foreach($module in $inventory.records){if($module.folder -cnotmatch '^rclone_[0-9a-f]{16}$'){throw 'Notice folder exceeds the compact namespace policy'}}
$results.Add('compact hash directories preserve updater path budget')
function New-Fixture([string]$Name){
    $target=Join-Path $root $Name
    Copy-Item -LiteralPath $source -Destination $target -Recurse
    return $target
}
function Save-Report([string]$Target,[object]$Data){$Data|ConvertTo-Json -Depth 8|Set-Content -LiteralPath (Join-Path $Target 'collection.json')}
function Assert-Refused([string]$Name,[string]$Message,[string]$Target){
    try{& $verify -Collection $Target|Out-Null}catch{
        if($_.Exception.Message -notlike ('*'+$Message+'*')){throw}
        $results.Add($Name);return
    }
    throw ('Not refused: '+$Name)
}
$target=New-Fixture 'engine-mismatch';$r=Get-Content (Join-Path $target 'collection.json') -Raw|ConvertFrom-Json
$r.engineSha256='0'*64;Save-Report $target $r
Assert-Refused 'different engine' 'Engine hash mismatch' $target
$target=New-Fixture 'missing-module';$r=Get-Content (Join-Path $target 'collection.json') -Raw|ConvertFrom-Json
$r.records=@($r.records|Select-Object -Skip 1);Save-Report $target $r
Assert-Refused 'missing module' 'Module inventory is incomplete' $target
$target=New-Fixture 'unsafe-path';$r=Get-Content (Join-Path $target 'collection.json') -Raw|ConvertFrom-Json
$r.records[0].files[0].file='../outside';Save-Report $target $r
Assert-Refused 'path traversal' 'Invalid notice filename' $target
$target=New-Fixture 'tampered-file';$r=Get-Content (Join-Path $target 'collection.json') -Raw|ConvertFrom-Json
$first=Join-Path (Join-Path $target $r.records[0].folder) $r.records[0].files[0].file
[IO.File]::AppendAllText($first,'tamper')
Assert-Refused 'changed notice bytes' 'Notice hash/size mismatch' $target
[ordered]@{status='PASS';checks=$results.ToArray();count=$results.Count}|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $root 'results.json')
Write-Output ('Notice rejection checks passed: '+$root)
