#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
RELEASE_DIR="${RELEASE_DIR:-$ROOT_DIR/release}"
OUT_DIR="${OUT_DIR:-$RELEASE_DIR/packages/macos}"
VERSION="${VERSION:-}"
BINARY="${BINARY:-}"
ARCH="${ARCH:-}"
ICON_SOURCE="${ICON_SOURCE:-}"
LAUNCHER_SOURCE="${LAUNCHER_SOURCE:-$ROOT_DIR/agent/packaging/macos/EndoriumFortAgentLauncher.swift}"

if [[ -z "$VERSION" ]]; then
	if [[ -f "$ROOT_DIR/agent/VERSION" ]]; then
		VERSION="$(tr -d '[:space:]' <"$ROOT_DIR/agent/VERSION")"
	else
		echo "VERSION is required (env VERSION=1.2.3)" >&2
		exit 1
	fi
fi

if [[ -z "$BINARY" ]]; then
	echo "BINARY is required (path to darwin agent binary)" >&2
	exit 1
fi

if [[ ! -x "$BINARY" ]]; then
	echo "BINARY is not executable: $BINARY" >&2
	exit 1
fi

if ! command -v pkgbuild >/dev/null 2>&1; then
	echo "pkgbuild is required (run on macOS with Xcode command line tools)." >&2
	exit 1
fi

if ! command -v xcrun >/dev/null 2>&1; then
	echo "xcrun is required (run on macOS with Xcode command line tools)." >&2
	exit 1
fi

# Derive the target from the Mach-O payload, not the build host or filename.
BINARY_ARCH="$(xcrun lipo -archs "$BINARY")"
if [[ -z "$ARCH" ]]; then
	case "$BINARY_ARCH" in
	x86_64) ARCH="amd64" ;;
	arm64) ARCH="arm64" ;;
	*)
		echo "Unsupported agent architecture: $BINARY_ARCH (expected x86_64 or arm64)" >&2
		exit 1
		;;
	esac
fi
case "$ARCH" in
amd64) MACH_ARCH="x86_64" ;;
arm64) MACH_ARCH="arm64" ;;
*)
	echo "Unsupported ARCH='$ARCH' (use amd64 or arm64)" >&2
	exit 1
	;;
esac
if [[ "$BINARY_ARCH" != "$MACH_ARCH" ]]; then
	echo "Agent architecture '$BINARY_ARCH' does not match ARCH='$ARCH' ($MACH_ARCH)." >&2
	exit 1
fi

# Go 1.25 requires macOS 12 or later; keep the launcher aligned with the agent.
MACOS_MIN_VERSION="12.0"

if ! command -v iconutil >/dev/null 2>&1; then
	echo "iconutil is required (run on macOS with Xcode command line tools)." >&2
	exit 1
fi

if ! command -v sips >/dev/null 2>&1; then
	echo "sips is required on macOS." >&2
	exit 1
fi

if [[ -z "$ICON_SOURCE" ]]; then
	for candidate in \
		"$ROOT_DIR/assets/logo-icon-dark.png" \
		"$ROOT_DIR/assets/logo-full-blue.png"; do
		if [[ -f "$candidate" ]]; then
			ICON_SOURCE="$candidate"
			break
		fi
	done
fi

if [[ -z "$ICON_SOURCE" || ! -f "$ICON_SOURCE" ]]; then
	echo "ICON_SOURCE is required (set ICON_SOURCE=/path/to/icon.png or provide assets/logo-icon-dark.png)." >&2
	exit 1
fi

if [[ ! -f "$LAUNCHER_SOURCE" ]]; then
	echo "Launcher source not found: $LAUNCHER_SOURCE" >&2
	exit 1
fi

mkdir -p "$OUT_DIR"
WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT

PAYLOAD_ROOT="$WORK_DIR/payload"
APP_DIR="$PAYLOAD_ROOT/Applications/EndoriumFortAgent.app"
CONTENTS_DIR="$APP_DIR/Contents"
MACOS_DIR="$CONTENTS_DIR/MacOS"
RESOURCES_DIR="$CONTENTS_DIR/Resources"

mkdir -p "$MACOS_DIR"
mkdir -p "$RESOURCES_DIR"
cp "$BINARY" "$MACOS_DIR/endoriumfort-agent-bin"
chmod +x "$MACOS_DIR/endoriumfort-agent-bin"
cp "$ROOT_DIR/LICENSE" "$ROOT_DIR/THIRD-PARTY-NOTICES.md" "$RESOURCES_DIR/"
xcrun --sdk macosx swiftc "$LAUNCHER_SOURCE" \
	-target "${MACH_ARCH}-apple-macosx${MACOS_MIN_VERSION}" \
	-sdk "$(xcrun --sdk macosx --show-sdk-path)" \
	-module-cache-path "$WORK_DIR/swift-module-cache" \
	-o "$MACOS_DIR/EndoriumFortAgentLauncher"
chmod +x "$MACOS_DIR/EndoriumFortAgentLauncher"
if [[ "$(xcrun lipo -archs "$MACOS_DIR/EndoriumFortAgentLauncher")" != "$MACH_ARCH" ]]; then
	echo "Launcher architecture does not match ARCH='$ARCH'." >&2
	exit 1
fi

ICONSET_DIR="$WORK_DIR/EndoriumFortAgent.iconset"
mkdir -p "$ICONSET_DIR"
sips -z 16 16 "$ICON_SOURCE" --out "$ICONSET_DIR/icon_16x16.png" >/dev/null
sips -z 32 32 "$ICON_SOURCE" --out "$ICONSET_DIR/icon_16x16@2x.png" >/dev/null
sips -z 32 32 "$ICON_SOURCE" --out "$ICONSET_DIR/icon_32x32.png" >/dev/null
sips -z 64 64 "$ICON_SOURCE" --out "$ICONSET_DIR/icon_32x32@2x.png" >/dev/null
sips -z 128 128 "$ICON_SOURCE" --out "$ICONSET_DIR/icon_128x128.png" >/dev/null
sips -z 256 256 "$ICON_SOURCE" --out "$ICONSET_DIR/icon_128x128@2x.png" >/dev/null
sips -z 256 256 "$ICON_SOURCE" --out "$ICONSET_DIR/icon_256x256.png" >/dev/null
sips -z 512 512 "$ICON_SOURCE" --out "$ICONSET_DIR/icon_256x256@2x.png" >/dev/null
sips -z 512 512 "$ICON_SOURCE" --out "$ICONSET_DIR/icon_512x512.png" >/dev/null
sips -z 1024 1024 "$ICON_SOURCE" --out "$ICONSET_DIR/icon_512x512@2x.png" >/dev/null

iconutil -c icns "$ICONSET_DIR" -o "$RESOURCES_DIR/EndoriumFortAgent.icns"

cat >"$CONTENTS_DIR/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key>
  <string>EndoriumFortAgent</string>
  <key>CFBundleDisplayName</key>
  <string>EndoriumFort Agent</string>
  <key>CFBundleIdentifier</key>
  <string>space.endorium.agent</string>
  <key>CFBundleVersion</key>
  <string>${VERSION}</string>
  <key>CFBundleShortVersionString</key>
  <string>${VERSION}</string>
  <key>LSMinimumSystemVersion</key>
  <string>${MACOS_MIN_VERSION}</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>CFBundleExecutable</key>
  <string>EndoriumFortAgentLauncher</string>
  <key>CFBundleIconFile</key>
  <string>EndoriumFortAgent.icns</string>
  <key>CFBundleURLTypes</key>
  <array>
    <dict>
      <key>CFBundleURLName</key>
      <string>EndoriumFort Link</string>
      <key>CFBundleURLSchemes</key>
      <array>
        <string>endoriumfort</string>
      </array>
    </dict>
  </array>
</dict>
</plist>
EOF

# Optionally bundle a FreeRDP client (Apache-2.0) into the app so RDP works with
# no separate install. Requires dylibbundler + a FreeRDP binary, and the target
# arch must match the build host (brew binaries are host-arch; other arches come
# from CI). Ad-hoc signing (free, no Apple account) lets the bundled binaries run
# on Apple Silicon; the app stays unsigned, so first launch uses
# System Settings > Privacy & Security > "Open Anyway".
BUNDLE_FREERDP="${BUNDLE_FREERDP:-auto}"
if [[ "$BUNDLE_FREERDP" != "off" ]]; then
	host_mach="$(uname -m)"
	freerdp_src=""
	for name in sdl-freerdp xfreerdp3 xfreerdp; do
		if p="$(command -v "$name" 2>/dev/null)"; then
			freerdp_src="$p"
			break
		fi
	done
	if [[ "$host_mach" != "$MACH_ARCH" ]]; then
		echo "FreeRDP bundling skipped: host $host_mach != target $MACH_ARCH (build the matching arch, e.g. on CI)." >&2
	elif [[ -z "$freerdp_src" ]]; then
		echo "FreeRDP bundling skipped: no FreeRDP binary found (brew install freerdp)." >&2
	elif ! command -v dylibbundler >/dev/null 2>&1; then
		echo "FreeRDP bundling skipped: dylibbundler not found (brew install dylibbundler)." >&2
	else
		freerdp_dir="$RESOURCES_DIR/freerdp"
		mkdir -p "$freerdp_dir/lib"
		cp "$freerdp_src" "$freerdp_dir/$(basename "$freerdp_src")"
		echo "Bundling FreeRDP ($(basename "$freerdp_src")) from $freerdp_src ..."
		dylibbundler -of -b \
			-x "$freerdp_dir/$(basename "$freerdp_src")" \
			-d "$freerdp_dir/lib" \
			-p "@executable_path/lib" </dev/null
		# Ad-hoc sign every bundled Mach-O (required to execute on Apple Silicon).
		find "$freerdp_dir/lib" -type f -name '*.dylib' -exec codesign --force -s - {} +
		codesign --force -s - "$freerdp_dir/$(basename "$freerdp_src")"
		if [[ "$(xcrun lipo -archs "$freerdp_dir/$(basename "$freerdp_src")")" != "$MACH_ARCH" ]]; then
			echo "Bundled FreeRDP architecture does not match ARCH='$ARCH'." >&2
			exit 1
		fi
		echo "FreeRDP bundled into app Resources/freerdp."
	fi
fi

# Install the CLI through the package payload so it is tracked by the receipt.
mkdir -p "$PAYLOAD_ROOT/usr/local/bin" "$PAYLOAD_ROOT/etc/paths.d"
ln -s /Applications/EndoriumFortAgent.app/Contents/MacOS/endoriumfort-agent-bin \
	"$PAYLOAD_ROOT/usr/local/bin/endoriumfort-agent"
printf '%s\n' /usr/local/bin >"$PAYLOAD_ROOT/etc/paths.d/endoriumfort-agent"

# The CLI link must keep pointing to the system-wide application, even if an
# older user-installed copy exists elsewhere on the target machine.
COMPONENT_PLIST="$WORK_DIR/components.plist"
cat >"$COMPONENT_PLIST" <<'COMPONENTS'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<array>
  <dict>
    <key>RootRelativeBundlePath</key>
    <string>Applications/EndoriumFortAgent.app</string>
    <key>BundleIsRelocatable</key>
    <false/>
  </dict>
</array>
</plist>
COMPONENTS

PKG_OUT="$OUT_DIR/EndoriumFortAgent-${VERSION}-darwin-${ARCH}.pkg"
pkgbuild \
	--root "$PAYLOAD_ROOT" \
	--component-plist "$COMPONENT_PLIST" \
	--identifier "space.endorium.agent" \
	--version "$VERSION" \
	--install-location "/" \
	"$PKG_OUT"

echo "macOS package created: $PKG_OUT"
