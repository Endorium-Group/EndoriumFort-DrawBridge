param(
  [string]$Version = "",
  [string]$BinaryPath = "",
  [string]$OutputDir = "",
  [string]$BannerPath = "",
  [ValidateSet("amd64", "arm64")]
  [string]$Arch = "amd64"
)

$ErrorActionPreference = "Stop"

$root = Resolve-Path (Join-Path $PSScriptRoot "..\..\..")
if (-not $Version) {
  $versionFile = Join-Path $root "agent\VERSION"
  if (Test-Path $versionFile) {
    $Version = (Get-Content $versionFile -Raw).Trim()
  }
}
if (-not $Version) {
  throw "Version is required (use -Version 1.2.3)"
}

if (-not $BinaryPath) {
  $BinaryPath = Join-Path $root "release\endoriumfort-agent-windows-$Arch.exe"
}
if (-not (Test-Path $BinaryPath)) {
  throw "Binary not found: $BinaryPath"
}

# Go calls x64 "amd64"; WiX expects "x64" for the same platform.
$wixArch = if ($Arch -eq "amd64") { "x64" } else { "arm64" }

# Reject mismatched payloads before producing a mislabeled installer.
$expectedMachine = if ($Arch -eq "amd64") { 0x8664 } else { 0xAA64 }
$binaryStream = [System.IO.File]::OpenRead((Resolve-Path $BinaryPath).Path)
$reader = [System.IO.BinaryReader]::new($binaryStream)
try {
  if ($reader.ReadUInt16() -ne 0x5A4D) { throw "Not a Windows executable: $BinaryPath" }
  $binaryStream.Position = 0x3C
  $peOffset = $reader.ReadUInt32()
  $binaryStream.Position = $peOffset
  if ($reader.ReadUInt32() -ne 0x00004550) { throw "Invalid PE signature: $BinaryPath" }
  $machine = $reader.ReadUInt16()
  if ($machine -ne $expectedMachine) {
    throw ("Binary architecture does not match -Arch {0}: PE machine 0x{1:X4}" -f $Arch, $machine)
  }
}
finally {
  $reader.Dispose()
}

if (-not $OutputDir) {
  $OutputDir = Join-Path $root "release\packages\windows"
}
New-Item -ItemType Directory -Path $OutputDir -Force | Out-Null

if (-not $BannerPath) {
  $bannerCandidates = @(
    (Join-Path $root "assets\installer-banner.png"),
    (Join-Path $root "assets\installer-banner.jpg"),
    (Join-Path $root "assets\installer-banner.jpeg")
  )
  foreach ($candidate in $bannerCandidates) {
    if (Test-Path $candidate) {
      $BannerPath = $candidate
      break
    }
  }
}

# WiX asks companies for a maintenance fee from version 6 on.
$wixVersion = "5.0.2"
if (-not (Get-Command wix -ErrorAction SilentlyContinue) -or (& wix --version).Split("+")[0] -ne $wixVersion) {
  throw "WiX $wixVersion is required. Install it with: dotnet tool install --global wix --version $wixVersion"
}

$work = Join-Path $env:TEMP ("endoriumfort-msi-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $work -Force | Out-Null

function Convert-ImageToBmp {
  param(
    [Parameter(Mandatory = $true)][string]$SourcePath,
    [Parameter(Mandatory = $true)][string]$DestinationPath,
    [Parameter(Mandatory = $true)][int]$Width,
    [Parameter(Mandatory = $true)][int]$Height,
    [int]$ArtX = 0,
    [int]$ArtWidth = $Width
  )

  Add-Type -AssemblyName System.Drawing

  $src = [System.Drawing.Image]::FromFile($SourcePath)
  try {
    $bmp = New-Object System.Drawing.Bitmap($Width, $Height)
    try {
      $graphics = [System.Drawing.Graphics]::FromImage($bmp)
      try {
        $graphics.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
        $graphics.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::HighQuality
        $graphics.PixelOffsetMode = [System.Drawing.Drawing2D.PixelOffsetMode]::HighQuality
        $graphics.Clear([System.Drawing.Color]::White)

        $scaleX = [double]$ArtWidth / [double]$src.Width
        $scaleY = [double]$Height / [double]$src.Height
        $scale = [Math]::Min($scaleX, $scaleY)

        $drawWidth = [int][Math]::Round($src.Width * $scale)
        $drawHeight = [int][Math]::Round($src.Height * $scale)
        $offsetX = $ArtX + [int][Math]::Floor(($ArtWidth - $drawWidth) / 2)
        $offsetY = [int][Math]::Floor(($Height - $drawHeight) / 2)

        $graphics.DrawImage($src, $offsetX, $offsetY, $drawWidth, $drawHeight)
      }
      finally {
        $graphics.Dispose()
      }
      $bmp.Save($DestinationPath, [System.Drawing.Imaging.ImageFormat]::Bmp)
    }
    finally {
      $bmp.Dispose()
    }
  }
  finally {
    $src.Dispose()
  }
}

try {
  Copy-Item $BinaryPath (Join-Path $work "endoriumfort-agent.exe") -Force
  $logoIconPng = Join-Path $root "assets\logo-icon-dark.png"
  $logoFullPng = Join-Path $root "assets\logo-full-blue.png"
  $logoIco = Join-Path $root "assets\logo-icon.ico"
  if (-not (Test-Path $logoIconPng)) {
    throw "Logo not found: $logoIconPng"
  }
  if (-not (Test-Path $logoFullPng)) {
    throw "Logo not found: $logoFullPng"
  }
  Copy-Item $logoIconPng (Join-Path $work "logo-icon-dark.png") -Force
  Copy-Item $logoFullPng (Join-Path $work "logo-full-blue.png") -Force
  if (Test-Path $logoIco) {
    Copy-Item $logoIco (Join-Path $work "logo-icon.ico") -Force
  }
  Copy-Item (Join-Path $root "LICENSE") (Join-Path $work "LICENSE.txt") -Force
  Copy-Item (Join-Path $root "THIRD-PARTY-NOTICES.md") (Join-Path $work "THIRD-PARTY-NOTICES.txt") -Force

  # The Start Menu shortcut launches the CLI (interactive mode); the endoriumfort://
  # handler runs it with open-link. Both open a console window with the agent output.
  $shortcutTargetFile = "AgentExeFile"
  $protocolValue = "&quot;[#AgentExeFile]&quot; open-link &quot;%1&quot;"

  # Branded Start Menu icon.
  $shortcutIconBlock = ""
  $shortcutIconAttr = ""
  if (Test-Path (Join-Path $work "logo-icon.ico")) {
    $shortcutIconBlock = "    <Icon Id=`"AppIcon`" SourceFile=`"$($work.Replace('\','\\'))\\logo-icon.ico`" />"
    $shortcutIconAttr = "Icon=`"AppIcon`""
  }

  $uiBlock = ""
  $wixBuildExtArgs = @()
  if ($BannerPath) {
    if (-not (Test-Path $BannerPath)) {
      throw "Banner not found: $BannerPath"
    }

    $bannerBmp = Join-Path $work "installer-banner.bmp"
    $dialogBmp = Join-Path $work "installer-dialog.bmp"
    # WixUI writes its text over the rest of each picture.
    Convert-ImageToBmp -SourcePath $BannerPath -DestinationPath $bannerBmp -Width 493 -Height 58 -ArtX 269 -ArtWidth 224
    Convert-ImageToBmp -SourcePath $logoIconPng -DestinationPath $dialogBmp -Width 493 -Height 312 -ArtWidth 164

    # Without WixUILicenseRtf, WixUI asks to accept a placeholder text. The lines of a
    # paragraph are joined, since its box is narrower than the file.
    $licenseRtf = Join-Path $work "license.rtf"
    $license = [System.IO.File]::ReadAllText((Join-Path $work "LICENSE.txt")) -replace '\r', '' `
      -replace '(?m)(?<!\n|^\d+\. .*)\n *(?=[^\s"\d])', ' ' `
      -replace '[\\{}]', '\$0' `
      -replace '\n *', "\par`n"
    $license = [regex]::Replace($license, '[^\x00-\x7F]', { "\u$([int][char]$args[0].Value)?" })
    Set-Content -Path $licenseRtf -Value "{\rtf1\ansi{\fonttbl{\f0 Segoe UI;}}\f0\fs16 $license}" -Encoding Ascii

    & wix extension add --global "WixToolset.UI.wixext/$wixVersion"
    if ($LASTEXITCODE -ne 0) {
      throw "WixToolset.UI.wixext $wixVersion could not be added"
    }
    $uiBlock = @"
    <ui:WixUI Id="WixUI_Minimal" />
    <WixVariable Id="WixUILicenseRtf" Value="$licenseRtf" />
    <WixVariable Id="WixUIBannerBmp" Value="$($bannerBmp.Replace('\\','\\\\'))" />
    <WixVariable Id="WixUIDialogBmp" Value="$($dialogBmp.Replace('\\','\\\\'))" />
"@
    $wixBuildExtArgs = @("-ext", "WixToolset.UI.wixext/$wixVersion")
  }

  $wxsPath = Join-Path $work "EndoriumFortAgent.wxs"
  @"
<Wix xmlns="http://wixtoolset.org/schemas/v4/wxs" xmlns:ui="http://wixtoolset.org/schemas/v4/wxs/ui">
  <Package Name="EndoriumFort Agent"
           Manufacturer="EndoriumFort"
           Version="$Version"
           UpgradeCode="A6D3D8AC-5E00-4A58-A704-208A4E572901"
           Language="1033"
           Scope="perMachine">

    <MediaTemplate EmbedCab="yes" />
${uiBlock}

    <StandardDirectory Id="ProgramFiles6432Folder">
      <Directory Id="INSTALLFOLDER" Name="EndoriumFort Agent" />
    </StandardDirectory>

    <StandardDirectory Id="ProgramMenuFolder">
      <Directory Id="ProgramMenuDir" Name="EndoriumFort Agent" />
    </StandardDirectory>

    <Feature Id="MainFeature" Title="EndoriumFort Agent" Level="1">
      <ComponentRef Id="AgentExe" />
      <ComponentRef Id="BrandLogoIcon" />
      <ComponentRef Id="BrandLogoFull" />
      <ComponentRef Id="License" />
      <ComponentRef Id="ThirdPartyNotices" />
      <ComponentRef Id="ProtocolRegistry" />
      <ComponentRef Id="StartMenuShortcut" />
    </Feature>

${shortcutIconBlock}

    <Component Id="AgentExe" Directory="INSTALLFOLDER" Guid="*">
      <File Id="AgentExeFile" Source="$($work.Replace('\','\\'))\\endoriumfort-agent.exe" KeyPath="yes" />
      <!-- Put the CLI on the machine PATH so 'endoriumfort-agent' is callable from
           any terminal, matching /usr/local/bin on macOS and Linux. System="yes"
           targets the machine-wide PATH, consistent with the perMachine scope.
           Permanent="no" removes the entry on uninstall. -->
      <Environment Id="AgentPath" Name="PATH" Value="[INSTALLFOLDER]" Part="last" Action="set" Permanent="no" System="yes" />
    </Component>

    <Component Id="BrandLogoIcon" Directory="INSTALLFOLDER" Guid="*">
      <File Id="LogoIconPng" Source="$($work.Replace('\\','\\\\'))\\logo-icon-dark.png" />
    </Component>

    <Component Id="BrandLogoFull" Directory="INSTALLFOLDER" Guid="*">
      <File Id="LogoFullPng" Source="$($work.Replace('\\','\\\\'))\\logo-full-blue.png" />
    </Component>

    <Component Id="License" Directory="INSTALLFOLDER" Guid="*">
      <File Id="LicenseTxt" Source="$work\LICENSE.txt" />
    </Component>

    <Component Id="ThirdPartyNotices" Directory="INSTALLFOLDER" Guid="*">
      <File Id="ThirdPartyNoticesTxt" Source="$work\THIRD-PARTY-NOTICES.txt" />
    </Component>

    <Component Id="ProtocolRegistry" Directory="INSTALLFOLDER" Guid="*">
      <RegistryKey Root="HKLM" Key="Software\\Classes\\endoriumfort">
        <RegistryValue Type="string" Value="URL:EndoriumFort Agent Protocol" KeyPath="yes" />
        <RegistryValue Name="URL Protocol" Type="string" Value="" />
      </RegistryKey>
      <RegistryKey Root="HKLM" Key="Software\\Classes\\endoriumfort\\DefaultIcon">
        <RegistryValue Type="string" Value="[#AgentExeFile],0" />
      </RegistryKey>
      <RegistryKey Root="HKLM" Key="Software\\Classes\\endoriumfort\\shell\\open\\command">
        <RegistryValue Type="string" Value="${protocolValue}" />
      </RegistryKey>
    </Component>

    <Component Id="StartMenuShortcut" Directory="ProgramMenuDir" Guid="*">
      <Shortcut Id="StartMenuAgentShortcut"
                Name="EndoriumFort Agent"
                Target="[#${shortcutTargetFile}]"
                ${shortcutIconAttr}
                WorkingDirectory="INSTALLFOLDER"
                Description="EndoriumFort local agent" />
      <RemoveFolder Id="ProgramMenuDirCleanup" On="uninstall" />
      <RegistryValue Root="HKLM" Key="Software\\EndoriumFort\\Agent" Name="StartMenuShortcut" Type="integer" Value="1" KeyPath="yes" />
    </Component>
  </Package>
</Wix>
"@ | Set-Content -Path $wxsPath -Encoding UTF8

  $msiOut = Join-Path $OutputDir "EndoriumFortAgent-$Version-windows-$Arch.msi"
  if (Test-Path $msiOut) {
    Remove-Item -Path $msiOut -Force
  }
  & wix build $wxsPath -arch $wixArch -o $msiOut -pdbtype none @wixBuildExtArgs
  if ($LASTEXITCODE -ne 0) {
    throw "wix build failed with exit code $LASTEXITCODE"
  }
  if (-not (Test-Path $msiOut)) {
    throw "wix build completed without generating MSI: $msiOut"
  }
  Write-Host "MSI created: $msiOut"
}
finally {
  Remove-Item -Path $work -Recurse -Force -ErrorAction SilentlyContinue
}
