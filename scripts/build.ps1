param([string]$ToolchainRoot=(Join-Path $env:LOCALAPPDATA 'Programs\MultiPanDev'),[string]$AppName='WebDAVMount-0.72.8')
$ErrorActionPreference='Stop'
if($AppName -notmatch '^[A-Za-z0-9.-]+$'){throw 'Invalid executable name'}
Set-Location (Split-Path $PSScriptRoot -Parent)
$receipt="bin\$AppName.exe.frontend.json"
if(Test-Path -LiteralPath "bin\$AppName.exe"){throw 'Executable already exists; preserve released builds and use a fresh executable name'}
if(Test-Path -LiteralPath $receipt){throw 'Frontend build receipt already exists; use a fresh executable name'}
$activate=Join-Path $ToolchainRoot 'Activate.ps1'
if(Test-Path $activate){. $activate}
go run ./cmd/icon
if($LASTEXITCODE -ne 0){throw 'Icon generation failed'}
wails3 generate syso -arch amd64 -icon build/windows/app.ico -info build/windows/info.json -manifest build/windows/app.manifest -out resource_windows_amd64.syso
if($LASTEXITCODE -ne 0){throw 'Windows resource generation failed'}
node frontend/build/guard-picomatch.mjs
if($LASTEXITCODE -ne 0){throw 'Build dependency mitigation failed'}
node --test frontend/tests/*.test.mjs
if($LASTEXITCODE -ne 0){throw 'Operation feedback tests failed'}
& (Join-Path $PSScriptRoot 'test-update.ps1')
Push-Location frontend
try {npm.cmd ci;if($LASTEXITCODE -ne 0){throw 'npm ci failed'};npm.cmd run build;if($LASTEXITCODE -ne 0){throw 'Frontend build failed'}}finally{Pop-Location}
# All client packages; avoid walking generated releases and third-party source trees.
go test . ./desktop/windows ./cmd/... ./internal/...
if($LASTEXITCODE -ne 0){throw 'Tests failed'}
go vet . ./desktop/windows ./cmd/... ./internal/...
if($LASTEXITCODE -ne 0){throw 'Vet failed'}
go build -trimpath -tags production -ldflags '-H windowsgui -s -w' -o "bin\$AppName.exe" .
if($LASTEXITCODE -ne 0){throw 'Desktop build failed'}
& node frontend/build/dependency-inventory.mjs record $PWD ([IO.Path]::GetFullPath("bin\$AppName.exe"))
if($LASTEXITCODE -ne 0){throw 'Frontend build receipt failed'}
go build -o bin\davmount.exe ./cmd/davmount
if($LASTEXITCODE -ne 0){throw 'CLI build failed'}
Get-FileHash "bin\$AppName.exe" -Algorithm SHA256
