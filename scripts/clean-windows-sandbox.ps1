#requires -Version 5.1
param([Parameter(Mandatory=$true)][string]$KitDirectory,[Parameter(Mandatory=$true)][string]$ResultsDirectory,[Parameter(Mandatory=$true)][string]$ConfigurationPath,[switch]$EnableNetworking)
$ErrorActionPreference='Stop'
$KitDirectory=[IO.Path]::GetFullPath($KitDirectory)
$ResultsDirectory=[IO.Path]::GetFullPath($ResultsDirectory)
$ConfigurationPath=[IO.Path]::GetFullPath($ConfigurationPath)
if(!(Test-Path -LiteralPath (Join-Path $KitDirectory 'KIT.json'))){throw 'Prepared kit required'}
if((Test-Path -LiteralPath $ResultsDirectory) -or (Test-Path -LiteralPath $ConfigurationPath)){throw 'New results directory and configuration path required'}
if([IO.Path]::GetExtension($ConfigurationPath) -ne '.wsb'){throw 'Configuration must have .wsb extension'}
if($ResultsDirectory.StartsWith($KitDirectory.TrimEnd('\')+'\',[StringComparison]::OrdinalIgnoreCase) -or $KitDirectory.StartsWith($ResultsDirectory.TrimEnd('\')+'\',[StringComparison]::OrdinalIgnoreCase) -or $KitDirectory -eq $ResultsDirectory){throw 'Input and output directories must be separate'}
[void][IO.Directory]::CreateDirectory($ResultsDirectory)
$inputXml=[Security.SecurityElement]::Escape($KitDirectory)
$outputXml=[Security.SecurityElement]::Escape($ResultsDirectory)
$network=if($EnableNetworking){'Enable'}else{'Disable'}
$command=[Security.SecurityElement]::Escape('powershell.exe -NoProfile -ExecutionPolicy Bypass -File "C:\WebDAVMountInput\clean-windows-run.ps1" -Stage Inspect -OutputRoot "C:\WebDAVMountResults\inspect"')
$xml=@"
<Configuration>
 <vGPU>Disable</vGPU><Networking>$network</Networking>
 <ClipboardRedirection>Disable</ClipboardRedirection><AudioInput>Disable</AudioInput><VideoInput>Disable</VideoInput><PrinterRedirection>Disable</PrinterRedirection>
 <MappedFolders>
  <MappedFolder><HostFolder>$inputXml</HostFolder><SandboxFolder>C:\WebDAVMountInput</SandboxFolder><ReadOnly>true</ReadOnly></MappedFolder>
  <MappedFolder><HostFolder>$outputXml</HostFolder><SandboxFolder>C:\WebDAVMountResults</SandboxFolder><ReadOnly>false</ReadOnly></MappedFolder>
 </MappedFolders>
 <LogonCommand><Command>$command</Command></LogonCommand>
</Configuration>
"@
[IO.File]::WriteAllText($ConfigurationPath,$xml,[Text.UTF8Encoding]::new($false))
Write-Output ('Prepared only, not launched: '+$ConfigurationPath)
