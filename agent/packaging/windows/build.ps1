param(
  [string]$Version = "",
  [ValidateSet("amd64", "arm64")]
  [string]$Arch = "amd64",
  [string]$OutputDir = "",
  [string]$BannerPath = "",
  [switch]$SkipMsi
)

$ErrorActionPreference = "Stop"

$root = Resolve-Path (Join-Path $PSScriptRoot "..\..\..")
$agentDir = Join-Path $root "agent"

if (-not $Version) {
  $versionFile = Join-Path $agentDir "VERSION"
  if (Test-Path $versionFile) {
    $Version = (Get-Content $versionFile -Raw).Trim()
  }
}
if (-not $Version) {
  throw "Version is required (use -Version 1.2.3)"
}

$go = Get-Command go -ErrorAction SilentlyContinue
if (-not $go) {
  throw "Go toolchain not found. Install Go and ensure 'go' is on PATH."
}

$releaseDir = Join-Path $root "release"
New-Item -ItemType Directory -Path $releaseDir -Force | Out-Null
$binaryPath = Join-Path $releaseDir "endoriumfort-agent-windows-$Arch.exe"

# The .exe icon and version metadata come from the committed resource files
# agent/resource_windows_<arch>.syso, which `go build` links automatically.
# To refresh them after bumping agent/VERSION, update agent/versioninfo.json and
# regenerate with goversioninfo (see agent/versioninfo.json for the values):
#   go install github.com/josephspurrier/goversioninfo/cmd/goversioninfo@latest
#   goversioninfo -64 -arm=false -icon ..\..\..\assets\logo-icon.ico -o ..\..\resource_windows_amd64.syso ..\..\versioninfo.json
#   goversioninfo -64 -arm       -icon ..\..\..\assets\logo-icon.ico -o ..\..\resource_windows_arm64.syso ..\..\versioninfo.json
Write-Host "Building Windows agent ($Arch, version $Version)..."
Push-Location $agentDir
try {
  $env:CGO_ENABLED = "0"
  $env:GOOS = "windows"
  $env:GOARCH = $Arch
  & go build -trimpath -ldflags "-s -w -X main.version=$Version" -o $binaryPath .
  if ($LASTEXITCODE -ne 0) {
    throw "go build failed with exit code $LASTEXITCODE"
  }
}
finally {
  Pop-Location
}
Write-Host "Binary created: $binaryPath"

if ($SkipMsi) {
  return
}

# Chain into the MSI packaging step with the freshly built binary.
$msiScript = Join-Path $PSScriptRoot "build-msi.ps1"
$msiArgs = @{
  Version    = $Version
  Arch       = $Arch
  BinaryPath = $binaryPath
}
if ($OutputDir) { $msiArgs.OutputDir = $OutputDir }
if ($BannerPath) { $msiArgs.BannerPath = $BannerPath }

& $msiScript @msiArgs
