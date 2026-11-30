#requires -Version 7.0
$ErrorActionPreference='Stop'
$project=Split-Path $PSScriptRoot -Parent
$root=Join-Path $project ('testdata/release-audit-negative-'+[guid]::NewGuid().ToString('N'))
[IO.Directory]::CreateDirectory($root)|Out-Null
$checks=[Collections.Generic.List[string]]::new()
function Assert-Refused([string]$Name,[string]$Expected,[scriptblock]$Action){
    try{& $Action|Out-Null}catch{
        if($_.Exception.Message -notlike ('*'+$Expected+'*')){throw}
        $checks.Add($Name);return
    }
    throw ('Not refused: '+$Name)
}
$audit=Join-Path $project 'scripts/audit-release.ps1'
Assert-Refused 'invalid version' 'Invalid release version' {& $audit -Version '../outside'}
$report=Join-Path $root 'existing.json';[IO.File]::WriteAllText($report,'preserve')
Assert-Refused 'existing report is never overwritten' 'Audit report already exists' {& $audit -Report $report}
if([IO.File]::ReadAllText($report) -ne 'preserve'){throw 'Existing report changed'}
$name='WebDAVMount-0.20.0-windows-amd64.zip'
Copy-Item -LiteralPath (Join-Path $project ('dist/'+$name)) -Destination (Join-Path $root $name)
[IO.File]::WriteAllText((Join-Path $root ($name+'.sha256')),(('0'*64)+'  '+$name))
Assert-Refused 'tampered release checksum' 'Artifact checksum mismatch' {& $audit -ArtifactDirectory $root -Report (Join-Path $root 'must-not-exist.json')}
if(Test-Path -LiteralPath (Join-Path $root 'must-not-exist.json')){throw 'Failed audit wrote a success report'}
[ordered]@{status='PASS';checks=$checks.ToArray();count=$checks.Count}|ConvertTo-Json|Set-Content -LiteralPath (Join-Path $root 'results.json')
Write-Output ('Release audit negative checks passed: '+$root)
