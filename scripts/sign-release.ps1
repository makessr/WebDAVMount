#requires -Version 7.0
param([Parameter(Mandatory)][string[]]$InputFiles,
 [Parameter(Mandatory)][string]$OutputDirectory,
 [Parameter(Mandatory)][string]$CertificateThumbprint,
 [Parameter(Mandatory)][uri]$TimestampServer)
$ErrorActionPreference='Stop'
function Assert-NoSigningReparse([string]$Path){
 $current=[IO.Path]::GetFullPath($Path)
 while($current){
  if(Test-Path -LiteralPath $current){$entry=Get-Item -LiteralPath $current -Force;if($entry.Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'Signing paths cannot traverse reparse points'}}
  $parent=[IO.Path]::GetDirectoryName($current);if($parent -eq $current){break};$current=$parent
 }
}
if($CertificateThumbprint -notmatch '^[0-9A-Fa-f]{40}$'){throw 'A real certificate thumbprint is required'}
if(!$TimestampServer.IsAbsoluteUri -or $TimestampServer.Scheme -ne 'https' -or $TimestampServer.UserInfo -or $TimestampServer.Fragment){throw 'HTTPS timestamp URL required'}
if(Test-Path -LiteralPath $OutputDirectory){throw 'Output directory exists; original artifacts are never signed in place'}
Assert-NoSigningReparse $OutputDirectory
$cert=Get-Item -LiteralPath ('Cert:\CurrentUser\My\'+$CertificateThumbprint) -ErrorAction SilentlyContinue
if(!$cert -or !$cert.HasPrivateKey -or $cert.NotBefore -gt (Get-Date) -or $cert.NotAfter -le (Get-Date)){throw 'Usable existing code signing certificate not found'}
if('1.3.6.1.5.5.7.3.3' -notin @($cert.EnhancedKeyUsageList|ForEach-Object {$_.ObjectId.Value})){throw 'Certificate does not permit code signing'}
$chain=[Security.Cryptography.X509Certificates.X509Chain]::new()
try{if(!$chain.Build($cert)){throw 'Certificate chain is not trusted on this machine'}}finally{$chain.Dispose()}
$inputs=@();$names=@{}
foreach($path in $InputFiles){Assert-NoSigningReparse $path;$f=Get-Item -LiteralPath $path;if($f.PSIsContainer -or $f.Extension -ne '.exe' -or $f.Attributes -band [IO.FileAttributes]::ReparsePoint){throw 'Only regular EXE inputs supported'};if($names.ContainsKey($f.Name)){throw 'Duplicate output filename'};$names[$f.Name]=$true;$inputs+=@{path=$f.FullName;name=$f.Name;sha256=(Get-FileHash -LiteralPath $f.FullName).Hash}}
if(!$inputs.Count){throw 'No inputs'}
[IO.Directory]::CreateDirectory([IO.Path]::GetFullPath($OutputDirectory))|Out-Null
$results=@()
foreach($source in $inputs){
 $dest=Join-Path $OutputDirectory $source.name
 [IO.File]::Copy($source.path,[IO.Path]::GetFullPath($dest),$false)
 $result=Set-AuthenticodeSignature -LiteralPath $dest -Certificate $cert -HashAlgorithm SHA256 -TimestampServer $TimestampServer.AbsoluteUri
 $verified=Get-AuthenticodeSignature -LiteralPath $dest
 if($result.Status -ne 'Valid' -or $verified.Status -ne 'Valid' -or $verified.SignerCertificate.Thumbprint -ne $cert.Thumbprint -or !$verified.TimeStamperCertificate){throw 'Signature/timestamp verification failed; partial output retained without success report'}
 if((Get-FileHash -LiteralPath $source.path).Hash -ne $source.sha256){throw 'Original artifact changed'}
 $results+=@{name=$source.name;originalSha256=$source.sha256;signedSha256=(Get-FileHash -LiteralPath $dest).Hash;status='Valid';timestamped=$true}
}
@{status='PASS';certificateThumbprint=$cert.Thumbprint;files=$results;scope='Separate signed EXEs only; repackage and regenerate manifests/checksums before release'}|ConvertTo-Json -Depth 5|Set-Content -LiteralPath (Join-Path $OutputDirectory 'SIGNING.json') -Encoding utf8
