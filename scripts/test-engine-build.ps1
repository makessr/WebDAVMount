#requires -Version 7.0
param([string]$Engine,[string]$EngineManifest)
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
$project=Split-Path $PSScriptRoot -Parent
$activate=Join-Path $env:LOCALAPPDATA 'Programs/MultiPanDev/Activate.ps1';if(Test-Path $activate){. $activate}
if(!$Engine){$Engine=Join-Path $project 'tools/rclone-nosmb-v1.76.0-remount1-proxy2/rclone.exe'}
if(!$EngineManifest){$EngineManifest=Join-Path $project 'tools/rclone-nosmb-v1.76.0-remount1-proxy2/ENGINE.json'}
. (Join-Path $PSScriptRoot engine-identity.ps1)
$good=Get-EngineIdentity $Engine $EngineManifest
if($good.Kind -ne 'nosmb'){throw 'Custom engine fixture required'}
$root=Join-Path $project ('testdata/engine-checks-'+[guid]::NewGuid().ToString('N'))
[IO.Directory]::CreateDirectory($root)|Out-Null
$checks=[Collections.Generic.List[string]]::new()
function Reset-Fixture {
 foreach($name in $good.ProvenanceFiles){Copy-Item -LiteralPath (Join-Path $good.Directory $name) -Destination (Join-Path $root $name) -Force}
}
function Save-Manifest($data){$data|ConvertTo-Json -Depth 6|Set-Content (Join-Path $root ENGINE.json)}
function Refused([string]$Name,[string]$Expected,[scriptblock]$Action){try{& $Action|Out-Null}catch{if($_.Exception.Message -notlike ('*'+$Expected+'*')){throw};$checks.Add($Name);return};throw ('Not refused: '+$Name)}
Refused 'missing provenance' 'Custom engine provenance required' {Get-EngineIdentity $Engine (Join-Path $root absent.json)}
Reset-Fixture;$m=Get-Content (Join-Path $root ENGINE.json) -Raw|ConvertFrom-Json;$m.engineSha256='0'*64;Save-Manifest $m
Refused 'engine hash mismatch' 'Custom engine hash/kind mismatch' {Get-EngineIdentity $Engine (Join-Path $root ENGINE.json)}
Reset-Fixture;$m=Get-Content (Join-Path $root ENGINE.json) -Raw|ConvertFrom-Json;$m.sourceSum='h1:invalid';Save-Manifest $m
Refused 'wrong source checksum' 'Custom source identity mismatch' {Get-EngineIdentity $Engine (Join-Path $root ENGINE.json)}
Reset-Fixture;[IO.File]::AppendAllText((Join-Path $root BACKEND-ALL.txt),'tamper')
Refused 'modified patch' 'Custom provenance file changed' {Get-EngineIdentity $Engine (Join-Path $root ENGINE.json)}
Reset-Fixture;[IO.File]::AppendAllText((Join-Path $root MOUNT-RC.txt),'tamper')
Refused 'modified mount registry patch' 'Custom provenance file changed' {Get-EngineIdentity $Engine (Join-Path $root ENGINE.json)}
Reset-Fixture;$m=Get-Content (Join-Path $root ENGINE.json) -Raw|ConvertFrom-Json;$m.files=@($m.files|Select-Object -Skip 1);Save-Manifest $m
Refused 'missing provenance file record' 'Incomplete custom provenance' {Get-EngineIdentity $Engine (Join-Path $root ENGINE.json)}
Reset-Fixture;$m=Get-Content (Join-Path $root ENGINE.json) -Raw|ConvertFrom-Json;$m.runtimeVersion='rclone v1.76.0';Save-Manifest $m
Refused 'unlabelled custom engine' 'Custom engine version label mismatch' {Get-EngineIdentity $Engine (Join-Path $root ENGINE.json)}
Reset-Fixture;$m=Get-Content (Join-Path $root ENGINE.json) -Raw|ConvertFrom-Json;$m.goVersion='go version unverified';Save-Manifest $m
Refused 'wrong toolchain record' 'Custom engine toolchain mismatch' {Get-EngineIdentity $Engine (Join-Path $root ENGINE.json)}
Reset-Fixture;[IO.File]::AppendAllText((Join-Path $root MODULES.json),' ')
$m=Get-Content (Join-Path $root ENGINE.json) -Raw|ConvertFrom-Json;foreach($file in $m.files){if($file.name -eq 'MODULES.json'){$file.sha256=(Get-FileHash (Join-Path $root MODULES.json)).Hash.ToLowerInvariant()}};Save-Manifest $m
Refused 'changed policy with refreshed local hash' 'Custom build policy mismatch' {Get-EngineIdentity $Engine (Join-Path $root ENGINE.json)}
$marker=Join-Path $root keep.txt;[IO.File]::WriteAllText($marker,'preserve')
Refused 'existing build output' 'Engine output already exists' {& (Join-Path $PSScriptRoot build-engine.ps1) -OutputDirectory $root}
if([IO.File]::ReadAllText($marker) -ne 'preserve'){throw 'Existing output changed'}
[ordered]@{status='PASS';checks=$checks.ToArray();count=$checks.Count}|ConvertTo-Json|Set-Content (Join-Path $root results.json)
Write-Output ('Engine identity rejection checks passed: '+$root)
