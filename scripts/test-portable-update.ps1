param([Parameter(Mandatory=$true)][string]$SourceDirectory,
      [string]$OldArchive)
$ErrorActionPreference='Stop'
$project=Split-Path $PSScriptRoot -Parent
if(!$OldArchive){$OldArchive=Join-Path $project 'dist/WebDAVMount-0.11.0-windows-amd64.zip'}
$evidence=Join-Path $env:TEMP ('wdu-'+[guid]::NewGuid().ToString('N').Substring(0,8))
[IO.Directory]::CreateDirectory($evidence)|Out-Null
Expand-Archive -LiteralPath $OldArchive -DestinationPath $evidence
$target=Join-Path $evidence 'WebDAVMount-0.11.0-windows-amd64'
. (Join-Path $SourceDirectory 'Update-WebDAVMount.ps1')
$original=Get-UpgradeHash (Join-Path $target 'WebDAVMount.exe')
$extra=Join-Path $target 'keep-user-file.txt'
[IO.File]::WriteAllText($extra,'must remain unchanged')
$validated=Invoke-WebDAVMountUpdate -Source $SourceDirectory -Target $target -ValidateOnly
if($validated.Status -ne 'validated'){throw 'Validation failed'}
# A harmless process inside the target exercises running-process rejection.
# This is our own ping process; no user application or mount is stopped.
$probe=Join-Path $target 'running-check.exe'
Copy-Item -LiteralPath "$env:WINDIR\System32\PING.EXE" -Destination $probe
$process=Start-Process -FilePath $probe -ArgumentList @('-t','127.0.0.1') -WindowStyle Hidden -PassThru
try{
    $rejected=$false
    try{Invoke-WebDAVMountUpdate -Source $SourceDirectory -Target $target -ValidateOnly|Out-Null}catch{
        if($_.Exception.Message -notmatch 'running'){throw};$rejected=$true
    }
    if(!$rejected){throw 'Running process was not rejected'}
}finally{
    if(!$process.HasExited){$process.Kill();$process.WaitForExit()}
}
$updated=Invoke-WebDAVMountUpdate -Source $SourceDirectory -Target $target
if($updated.Status -ne 'updated'){throw 'Upgrade failed'}
if((Get-UpgradeHash (Join-Path $updated.Backup 'WebDAVMount.exe')) -ne $original){throw 'Old executable backup mismatch'}
Read-UpgradeManifest $target $true|Out-Null
if(@(Get-ChildItem -LiteralPath $target -Directory -Filter '.webdavmount-update-stage-*').Count -ne 0){throw 'Completed stage not cleaned'}
if([IO.File]::ReadAllText($extra) -ne 'must remain unchanged'){throw 'Extra user file was changed'}
$report=Join-Path $evidence 'dependency-report.json'
$check=Start-Process -FilePath (Join-Path $target 'WebDAVMount.exe') -ArgumentList @('-check-dependencies','-report',$report) -Wait -PassThru -WindowStyle Hidden
if($check.ExitCode -ne 0){throw 'Updated executable dependency check failed'}
$dependency=Get-Content -LiteralPath $report -Raw -Encoding UTF8|ConvertFrom-Json
$record=[ordered]@{status='PASS';source=$SourceDirectory;target=$target;backup=$updated.Backup;files=$updated.Files;runningProcessRejected=$true;extraFilePreserved=$true;oldExecutableHash=$original;newExecutableHash=(Get-UpgradeHash (Join-Path $target 'WebDAVMount.exe'));dependencyExitCode=$check.ExitCode;dependencyReport=$dependency}
$record|ConvertTo-Json -Depth 8|Set-Content -LiteralPath (Join-Path $evidence 'results.json') -Encoding UTF8
Write-Output ('Portable upgrade integration passed: '+$evidence)
