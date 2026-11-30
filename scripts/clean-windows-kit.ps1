#requires -Version 5.1
param([string]$Version='0.23.1',[Parameter(Mandatory=$true)][string]$OutputDirectory)
$ErrorActionPreference='Stop'
if($Version -notmatch '^\d+\.\d+\.\d+$'){throw 'Invalid version'}
$project=Split-Path $PSScriptRoot -Parent
$OutputDirectory=[IO.Path]::GetFullPath($OutputDirectory)
if(Test-Path -LiteralPath $OutputDirectory){throw 'Kit destination already exists'}
$sources=@{ 'portable.zip'=(Join-Path $project ('dist/WebDAVMount-'+$Version+'-windows-amd64.zip'));'setup.exe'=(Join-Path $project ('dist/WebDAVMount-'+$Version+'-setup.exe')) }
foreach($file in $sources.Values){if(!(Test-Path -LiteralPath $file)){throw 'Release artifact missing'};$expected=([IO.File]::ReadAllText($file+'.sha256') -split '\s+')[0];if((Get-FileHash -LiteralPath $file).Hash -ne $expected){throw 'Release sidecar mismatch'}}
[void][IO.Directory]::CreateDirectory($OutputDirectory)
$files=@();foreach($name in $sources.Keys){Copy-Item -LiteralPath $sources[$name] -Destination (Join-Path $OutputDirectory $name);$files+=@{name=$name;sha256=(Get-FileHash -LiteralPath $sources[$name]).Hash}}
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'clean-windows-run.ps1') -Destination $OutputDirectory
Copy-Item -LiteralPath (Join-Path $project 'docs/干净Windows验收.md') -Destination (Join-Path $OutputDirectory 'README.md')
@{version=$Version;files=$files;scope='Payload integrity and staged guest checks; no independent proof of clean guest identity'}|ConvertTo-Json -Depth 4|Set-Content (Join-Path $OutputDirectory 'KIT.json') -Encoding UTF8
Write-Output ('Prepared kit: '+$OutputDirectory)
