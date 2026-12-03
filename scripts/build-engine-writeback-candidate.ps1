#requires -Version 7.0
param([string]$OutputDirectory,[switch]$WithProtectedMove,[switch]$WithProtectedCollections,
      [switch]$WithReplaceSave,[switch]$WithNextcloudCollections,[switch]$WithSFTPCreate,[ValidateSet('amd64','arm64')][string]$Architecture='amd64')
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
$project=Split-Path $PSScriptRoot -Parent
$activate=Join-Path $env:LOCALAPPDATA 'Programs/MultiPanDev/Activate.ps1'
if(Test-Path $activate){. $activate}
$policy=Join-Path $project 'build/engine-nosmb'
$spec=Get-Content (Join-Path $policy SPEC.json) -Raw|ConvertFrom-Json
if((go version) -cne $spec.goVersion){throw 'Pinned Go toolchain required'}
if((Get-FileHash (Join-Path $policy BACKEND-ALL.txt)).Hash -cne $spec.backendSHA256 -or (Get-FileHash (Join-Path $policy MODULES.json)).Hash -cne $spec.modulesSHA256){throw 'Engine policy files changed'}
if((Get-FileHash (Join-Path $policy MOUNT-RC.txt)).Hash -cne $spec.mountRCSHA256){throw 'Engine mount patch changed'}
$renameInputs=@('apply-mounted-move.cjs','WEBDAV-MOVE.txt','VFS-MOVE.txt','CACHE-MOVE.txt')
$movePolicy=Join-Path $policy 'candidate-move'
if(Test-Path -LiteralPath (Join-Path $policy 'apply-mounted-move.cjs')){$WithProtectedMove=$true;$movePolicy=$policy}
$collectionPolicy=Join-Path $policy 'candidate-delete'
$collectionInputs=@('apply-mounted-delete.cjs','CACHE-CASE-RENAME.txt','CACHE-COLLECTION-JOURNAL.txt','CACHE-COLLECTION.txt','VFS-COLLECTION.txt','VFS-DELETE.txt','WEBDAV-COLLECTION-CHANGE.txt','WEBDAV-COLLECTION.txt','WEBDAV-DELETE.txt')
if(Test-Path -LiteralPath (Join-Path $policy 'apply-mounted-delete.cjs')){$WithProtectedCollections=$true;$collectionPolicy=$policy}
$nextcloudCollectionPolicy=Join-Path $policy 'candidate-nextcloud-collection'
$nextcloudCollectionInputs=@('apply-mounted-nextcloud-collection.cjs','WEBDAV-COLLECTION-CHANGE.txt','WEBDAV-COLLECTION4-TEST.txt','WEBDAV-COLLECTION4-FLOW-TEST.txt')
if($WithNextcloudCollections -and !(Test-Path -LiteralPath (Join-Path $nextcloudCollectionPolicy 'apply-mounted-nextcloud-collection.cjs'))){throw 'Nextcloud collection candidate policy is missing'}
if($WithNextcloudCollections){$WithProtectedCollections=$true}
if($WithReplaceSave){
 $replacePolicy=Join-Path $policy 'candidate-replace'
 $replaceInputs=@('apply-mounted-replace.cjs','WEBDAV-REPLACE.txt','WEBDAV-REPLACE-TEST.txt','VFS-REPLACE-BODY.txt','CACHE-REPLACE-BODY.txt','REPLACE-SAVE.txt')
 if(!(Test-Path -LiteralPath (Join-Path $replacePolicy 'apply-mounted-replace.cjs'))){throw 'Replace-save candidate policy is missing'}
 $WithProtectedCollections=$true
}
$sftpPolicy=Join-Path $policy 'candidate-sftp'
$sftpInputs=@('apply-mounted-sftp.cjs','SFTP-CACHE.txt','SFTP-CREATE-UNIT-TEST.txt','SFTP-CREATE-TEST.txt','SFTP-CREATE.txt','SFTP-MOUNT.txt','SFTP-UPDATE-UNIT-TEST.txt','SFTP-UPDATE.txt')
if($WithSFTPCreate -and !(Test-Path -LiteralPath (Join-Path $sftpPolicy 'apply-mounted-sftp.cjs'))){throw 'SFTP create candidate policy is missing'}
if($WithProtectedCollections){$WithProtectedMove=$true}
if(!$OutputDirectory){
 $name=if($WithProtectedMove){'rclone-v1.76.0-nosmb-remount1-proxy2-writeback2-move1'}else{'rclone-nosmb-v1.76.0-remount1-proxy2-writeback2'}
 if($WithProtectedCollections){$name+='-collection3'}
 if($WithNextcloudCollections){$name=$name.Replace('-collection3','-collection4')}
 if($WithReplaceSave){$name+='-replace1'}
 if($WithSFTPCreate){$name+='-sftp1'}
 if($Architecture -eq 'arm64'){$name+='-arm64'}
 $OutputDirectory=Join-Path $project ('tools/'+$name)
}
$OutputDirectory=[IO.Path]::GetFullPath($OutputDirectory)
if(Test-Path -LiteralPath $OutputDirectory){throw 'Engine output already exists; choose a fresh directory'}
[IO.Directory]::CreateDirectory($OutputDirectory)|Out-Null
if(!$env:HTTPS_PROXY){$proxy=[Net.WebRequest]::GetSystemWebProxy().GetProxy([Uri]'https://proxy.golang.org');if($proxy.Host -eq '127.0.0.1' -and !$proxy.UserInfo){$env:HTTPS_PROXY=$proxy.AbsoluteUri;$env:HTTP_PROXY=$proxy.AbsoluteUri}}
$env:GOWORK='off';$env:CGO_ENABLED='0';$env:GOOS='windows';$env:GOARCH=$Architecture;$env:GOAMD64='v1';$env:GOARM64='v8.0';$env:GOFLAGS='';$env:GOEXPERIMENT='';$env:GOTOOLCHAIN='local'
$download=(& go -C $project mod download -json ($spec.sourceModule+'@'+$spec.sourceVersion)) -join "`n"
if($LASTEXITCODE -ne 0){throw 'Pinned source download failed'}
$source=$download|ConvertFrom-Json
if($source.Sum -cne $spec.sourceSum -or $source.Path -cne $spec.sourceModule -or $source.Version -cne $spec.sourceVersion -or (Get-FileHash $source.Zip).Hash -cne $spec.sourceZipSHA256){throw 'Pinned source checksum mismatch'}
$work=Join-Path $OutputDirectory source
Copy-Item -LiteralPath $source.Dir -Destination $work -Recurse
if((Get-FileHash (Join-Path $work 'backend/all/all.go')).Hash -cne $spec.originalBackendSHA256){throw 'Upstream registration source changed'}
if((Get-FileHash (Join-Path $work 'cmd/mountlib/rc.go')).Hash -cne $spec.originalMountRCSHA256){throw 'Upstream mount registry source changed'}
foreach($name in @('SPEC.json','MODULES.json','BACKEND-ALL.txt','MOUNT-RC.txt')){Copy-Item (Join-Path $policy $name) (Join-Path $OutputDirectory $name)}
$overlay=Join-Path $OutputDirectory overlay.json
function Replace-SourceText([string]$text,[string]$before,[string]$after) {
 $first=$text.IndexOf($before,[StringComparison]::Ordinal)
 if($first -lt 0 -or $text.IndexOf($before,$first+$before.Length,[StringComparison]::Ordinal) -ge 0){throw 'Engine patch anchor must match exactly once'}
 return $text.Replace($before,$after)
}
$httpPath=Join-Path $work 'fs/fshttp/http.go'
$httpText=[IO.File]::ReadAllText($httpPath).Replace("`r`n","`n")
$direct=@'
if ci.HTTPProxy == "direct" {
		t.Proxy = nil
	} else if ci.HTTPProxy != "" {
'@
$httpText=Replace-SourceText $httpText 'if ci.HTTPProxy != "" {' $direct
$exceptLocal=@'
t.Proxy = func(req *http.Request) (*url.URL, error) {
				host := req.URL.Hostname()
				if strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback() {
					return nil, nil
				}
				return proxyURL, nil
			}
'@
$httpText=Replace-SourceText $httpText 't.Proxy = http.ProxyURL(proxyURL)' $exceptLocal
$megaPath=Join-Path $work 'backend/mega/mega.go'
$megaText=[IO.File]::ReadAllText($megaPath).Replace("`r`n","`n")
$megaText=Replace-SourceText $megaText 'srv := megaCache[opt.User]' 'srv := megaCache[name]'
$megaText=Replace-SourceText $megaText 'megaCache[opt.User] = srv' 'megaCache[name] = srv'
$azurePath=Join-Path $work 'backend/azureblob/auth/auth.go'
$azureText=[IO.File]::ReadAllText($azurePath).Replace("`r`n","`n")
$azureText=Replace-SourceText $azureText 'RoundTripper: fshttp.NewTransport(ctx),' 'RoundTripper: fshttp.NewTransportCustom(ctx, nil),'
$azurePatch=Join-Path $OutputDirectory 'azure-auth-overlay.go'
[IO.File]::WriteAllText($azurePatch,$azureText)
$httpPatch=Join-Path $OutputDirectory 'http-overlay.go'
$megaPatch=Join-Path $OutputDirectory 'mega-overlay.go'
[IO.File]::WriteAllText($httpPatch,$httpText)
[IO.File]::WriteAllText($megaPatch,$megaText)
@{Replace=@{(Join-Path $work 'backend/all/all.go')=(Join-Path $OutputDirectory BACKEND-ALL.txt);(Join-Path $work 'cmd/mountlib/rc.go')=(Join-Path $OutputDirectory MOUNT-RC.txt);$httpPath=$httpPatch;$megaPath=$megaPatch;$azurePath=$azurePatch}}|ConvertTo-Json|Set-Content $overlay
$patchFiles=@('apply-writeback.cjs','WEBDAV-WRITEBACK.txt')
foreach($name in $patchFiles){Copy-Item -LiteralPath (Join-Path $policy $name) -Destination (Join-Path $OutputDirectory $name)}
& node (Join-Path $OutputDirectory apply-writeback.cjs) $work
if($LASTEXITCODE -ne 0){throw 'Protected writeback patch failed'}
$spec.versionSuffix += '-writeback2'
if($WithProtectedMove){
 foreach($name in $renameInputs){Copy-Item -LiteralPath (Join-Path $movePolicy $name) -Destination (Join-Path $OutputDirectory $name)}
 & node (Join-Path $OutputDirectory 'apply-mounted-move.cjs') $work $OutputDirectory $OutputDirectory
 if($LASTEXITCODE -ne 0){throw 'Protected rename patch failed'}
 $patchFiles += $renameInputs
 $spec.versionSuffix += '-move1'
}
if($WithProtectedCollections){
 foreach($name in $collectionInputs){Copy-Item -LiteralPath (Join-Path $collectionPolicy $name) -Destination (Join-Path $OutputDirectory $name)}
 & node (Join-Path $OutputDirectory 'apply-mounted-delete.cjs') $work $OutputDirectory $OutputDirectory --collection
 if($LASTEXITCODE -ne 0){throw 'Protected directory operation patch failed'}
 $patchFiles += $collectionInputs
 $spec.versionSuffix += '-collection3'
}
if($WithNextcloudCollections){
 foreach($name in $nextcloudCollectionInputs){Copy-Item -LiteralPath (Join-Path $nextcloudCollectionPolicy $name) -Destination (Join-Path $OutputDirectory $name)}
 & node (Join-Path $OutputDirectory 'apply-mounted-nextcloud-collection.cjs') $work $OutputDirectory $OutputDirectory
 if($LASTEXITCODE -ne 0){throw 'Nextcloud protected directory patch failed'}
 $patchFiles += @($nextcloudCollectionInputs | Where-Object { $patchFiles -notcontains $_ })
 $spec.versionSuffix=$spec.versionSuffix.Replace('-collection3','-collection4')
}
if($WithReplaceSave){
 foreach($name in $replaceInputs){Copy-Item -LiteralPath (Join-Path $replacePolicy $name) -Destination (Join-Path $OutputDirectory $name)}
 & node (Join-Path $OutputDirectory 'apply-mounted-replace.cjs') $work $OutputDirectory $OutputDirectory
 if($LASTEXITCODE -ne 0){throw 'Protected replace-save patch failed'}
 $patchFiles += $replaceInputs
 $spec.versionSuffix += '-replace1'
}
if($WithSFTPCreate){
 foreach($name in $sftpInputs){Copy-Item -LiteralPath (Join-Path $sftpPolicy $name) -Destination (Join-Path $OutputDirectory $name)}
 & node (Join-Path $OutputDirectory 'apply-mounted-sftp.cjs') $work $OutputDirectory $OutputDirectory
 if($LASTEXITCODE -ne 0){throw 'Protected SFTP create patch failed'}
 $patchFiles += $sftpInputs
 $spec.versionSuffix += '-sftp1'
}
$binary=Join-Path $OutputDirectory rclone.exe
$link='-X github.com/rclone/rclone/fs.VersionSuffix='+$spec.versionSuffix
& go -C $work build -mod=readonly -buildvcs=false -trimpath -tags cmount -ldflags $link -overlay $overlay -o $binary .
if($LASTEXITCODE -ne 0){throw 'Custom engine build failed'}
$info = @(go version -m $binary)
if($LASTEXITCODE -ne 0 -or !($info.Trim() -ccontains "build`tGOARCH=$Architecture")){throw 'Built engine architecture mismatch'}
$info|Set-Content (Join-Path $OutputDirectory BUILD-INFO.txt)
$runtimeVersion='rclone '+$spec.sourceVersion+'-'+$spec.versionSuffix
$runtimeVerified=$Architecture -eq 'amd64' -or [Runtime.InteropServices.RuntimeInformation]::OSArchitecture -eq 'Arm64'
if($runtimeVerified){
 $runtime=@(& $binary version --config=)
 if($LASTEXITCODE -ne 0 -or $runtime[0].Trim() -cne $runtimeVersion){throw 'Built engine runtime label mismatch'}
}
Copy-Item -LiteralPath $PSCommandPath -Destination (Join-Path $OutputDirectory REBUILD.ps1)
$readme=@'
WebDAVMount custom rclone engine (not an official rclone binary)
Source: github.com/rclone/rclone v1.76.0, https://github.com/rclone/rclone
Modifications: exclude SMB backend registration; prevent a delayed old mount
Wait callback from deleting a replacement mount's registry entry. REBUILD.ps1
applies a direct HTTP routing override, isolates MEGA sessions per remote,
and gives each Azure Blob client a transport built from its own configuration.
Runtime suffix: webdavmount-nosmb-remount1-proxy2-writeback2.
Conditional writeback is limited to writable WebDAV aliases. The candidate records its exact additional patch inputs.
Go main build metadata: (devel). ENGINE.json, SPEC.json, MODULES.json,
BACKEND-ALL.txt and MOUNT-RC.txt record the exact source and modifications.
Source ZIP and the four reviewed MPL source modules accompany the trial separately.
Hash checks verify local integrity, not publisher authentication or legal clearance.

'@
if($WithProtectedMove){$readme=$readme.Replace('writeback2.','writeback2-move1.')+"Protected same-folder file rename uses conditional MOVE and detects unsupported servers.`r`n"}
if($WithProtectedCollections){$readme=$readme.Replace('writeback2-move1.','writeback2-move1-collection3.')+"Guarded WebDAV directory operations and Nextcloud conditional file operations.`r`n"}
if($WithNextcloudCollections){$readme=$readme.Replace('writeback2-move1-collection3.','writeback2-move1-collection4.')+"Nextcloud directory operations are allowed after the mount verifies collection locks are enforced.`r`n"}
if($WithReplaceSave){$readme=$readme.Replace('writeback2-move1-collection3.','writeback2-move1-collection3-replace1.')+"Conditional replace-save: an occupied rename destination is replaced only in the version the mount last observed.`r`n"}
if($WithSFTPCreate){$readme=$readme.Replace('collection3-replace1.','collection3-replace1-sftp1.').Replace('collection4-replace1.','collection4-replace1-sftp1.')+"Protected SFTP writable mounts may create new files; existing files stay unchanged and the remote staging link is reclaimed after publication.`r`n"}
$readme+=[IO.File]::ReadAllText((Join-Path $source.Dir COPYING))
[IO.File]::WriteAllText((Join-Path $OutputDirectory README.txt),$readme,[Text.UTF8Encoding]::new($false))
$manifest=[ordered]@{kind='nosmb';sourceVersion=$spec.sourceVersion;sourceSum=$spec.sourceSum;sourceZipSHA256=$spec.sourceZipSHA256;goVersion=(go version);goExecutableSha256=(Get-FileHash (Get-Command go -CommandType Application).Source).Hash.ToLowerInvariant();engineSha256=(Get-FileHash $binary).Hash.ToLowerInvariant();linkerFlags=$link;runtimeVersion=$runtimeVersion;architecture=$Architecture;runtimeVerified=$runtimeVerified;files=@(foreach($name in (@('SPEC.json','MODULES.json','BACKEND-ALL.txt','MOUNT-RC.txt','BUILD-INFO.txt','README.txt','REBUILD.ps1')+$patchFiles)){@{name=$name;sha256=(Get-FileHash (Join-Path $OutputDirectory $name)).Hash.ToLowerInvariant()}})}
$manifest|ConvertTo-Json -Depth 6|Set-Content (Join-Path $OutputDirectory ENGINE.json)
Write-Output ('Protected engine candidate built: '+$manifest.runtimeVersion+'; '+$manifest.engineSha256+'; '+$OutputDirectory)
