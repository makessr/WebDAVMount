#requires -Version 7.0
param([string]$Version='0.25.0')
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
$project=Split-Path $PSScriptRoot -Parent
$verify=Join-Path $PSScriptRoot verify-source-companion.ps1
$root=Join-Path $project ('testdata/source-rejections-'+[guid]::NewGuid().ToString('N'))
[IO.Directory]::CreateDirectory($root)|Out-Null
$checks=[Collections.Generic.List[string]]::new()
function Refused([string]$Name,[string]$Expected,[scriptblock]$Action){try{& $Action|Out-Null}catch{if($_.Exception.Message -notlike ('*'+$Expected+'*')){throw};$checks.Add($Name);return};throw ('Not refused: '+$Name)}
Refused 'invalid version' 'Invalid source companion version' {& $verify -Version '../outside'}
$existing=Join-Path $root existing.json;[IO.File]::WriteAllText($existing,'preserve')
Refused 'existing report preserved' 'Source audit report already exists' {& $verify -Version $Version -Report $existing}
if([IO.File]::ReadAllText($existing) -ne 'preserve'){throw 'Existing report changed'}
$name='WebDAVMount-'+$Version+'-reviewed-dependency-sources.zip'
$bad=Join-Path $root $name
[IO.File]::WriteAllText($bad,'not an archive')
[IO.File]::WriteAllText(($bad+'.sha256'),(('0'*64)+'  '+$name))
Refused 'wrong outer checksum' 'Source archive checksum mismatch' {& $verify -Version $Version -ArtifactDirectory $root -Report (Join-Path $root bad.json)}
$nested=Join-Path $root nested;[IO.Directory]::CreateDirectory($nested)|Out-Null
$destination=Join-Path $nested $name
$inputZip=[IO.Compression.ZipFile]::OpenRead((Join-Path $project ('dist/'+$name)))
$output=[IO.Compression.ZipFile]::Open($destination,[IO.Compression.ZipArchiveMode]::Create)
try{foreach($entry in $inputZip.Entries){
 $target=$output.CreateEntry($entry.FullName)
 $to=$target.Open()
 try{
  if($entry.FullName -eq 'reviewed-dependency-sources/SOURCE_INDEX.json'){
   $reader=[IO.StreamReader]::new($entry.Open());try{$data=$reader.ReadToEnd()|ConvertFrom-Json}finally{$reader.Dispose()}
   $data.records[0].moduleSum='h1:tampered'
   $bytes=[Text.UTF8Encoding]::new($false).GetBytes(($data|ConvertTo-Json -Depth 6));$to.Write($bytes,0,$bytes.Length)
  }else{$from=$entry.Open();try{$from.CopyTo($to)}finally{$from.Dispose()}}
 }finally{$to.Dispose()}
}}finally{$output.Dispose();$inputZip.Dispose()}
$sha=(Get-FileHash $destination).Hash.ToLowerInvariant();[IO.File]::WriteAllText(($destination+'.sha256'),($sha+'  '+$name))
Refused 'tampered module identity even with refreshed outer checksum' 'Reviewed source identity mismatch' {& $verify -Version $Version -ArtifactDirectory $nested -Report (Join-Path $root nested-bad.json)}
if((Test-Path (Join-Path $root bad.json)) -or (Test-Path (Join-Path $root nested-bad.json))){throw 'Rejected source archive produced a success report'}
[ordered]@{status='PASS';checks=$checks.ToArray();count=$checks.Count}|ConvertTo-Json|Set-Content (Join-Path $root results.json)
Write-Output ('Source companion rejection checks passed: '+$root)
