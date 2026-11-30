$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
$project=Split-Path $PSScriptRoot -Parent
. (Join-Path $project 'build/portable/Update-WebDAVMount.ps1')
$root=Join-Path $project ('testdata/upgrade-registration-'+[guid]::NewGuid().ToString('N'))
function New-RegistryPackage($Name,$Text){
 $folder=Join-Path $root $Name;[IO.Directory]::CreateDirectory($folder)|Out-Null;$lines=@()
 foreach($name in @('WebDAVMount.exe','rclone.exe','使用说明.txt','THIRD_PARTY_NOTICES.txt','RCLONE-README.txt','Update-WebDAVMount.ps1')){
  $file=Join-Path $folder $name;[IO.File]::WriteAllText($file,$Text+':'+$name);$lines+=(Get-UpgradeHash $file)+'  '+$name
 }
 [IO.File]::WriteAllLines((Join-Path $folder 'SHA256SUMS.txt'),$lines,[Text.UTF8Encoding]::new($false));return $folder
}
$source=New-RegistryPackage 'new' 'new';$target=New-RegistryPackage 'old' 'old';$before=Read-UpgradeManifest $target $false
$keyName='Software\WebDAVMount\Tests\Installer-'+[guid]::NewGuid().ToString('N')
$base=[Microsoft.Win32.RegistryKey]::OpenBaseKey([Microsoft.Win32.RegistryHive]::CurrentUser,[Microsoft.Win32.RegistryView]::Registry64)
try{
 $key=$base.CreateSubKey($keyName);$key.SetValue('InstallLocation',$target);$key.SetValue('DisplayVersion','1.0.0');$key.Flush()
 try{
  $failed=$false
  try{Invoke-WebDAVMountUpdate -Source $source -Target $target -Registration @{key=$keyName;oldVersion='1.0.0';newVersion='2.0.0'} -BeforeComplete {$key.SetValue('DisplayVersion','2.0.0');$key.Flush();throw 'injected failure after registration'}|Out-Null}catch{$failed=$true}
  if(!$failed -or $key.GetValue('DisplayVersion') -ne '1.0.0' -or (Read-UpgradeManifest $target $false).ManifestHash -ne $before.ManifestHash){throw 'Program and registration rollback diverged'}
 }finally{$key.Dispose()}
 [ordered]@{status='PASS';version= '0.34.0';checks=@('ordinary failure after registry commit restores both old files and old version');realRegistrationChanged=$false}|ConvertTo-Json -Depth 4|Set-Content -LiteralPath (Join-Path $root 'results.json') -Encoding UTF8
 Write-Output ('Registry commit rollback passed: '+$root)
}finally{$base.DeleteSubKeyTree($keyName,$false);$base.Dispose()}
