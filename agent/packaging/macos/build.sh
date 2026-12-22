#!/usr/bin/env bash
# macOS build entry point: compiles the agent from source for the requested
# architecture(s), then produces the .pkg installer(s). Mirrors the Windows
# build.ps1 and Linux build.sh so each OS has a self-contained builder in its
# own folder. The lower-level build-pkg.sh only packages a prebuilt binary.
#
# Env:
#   VERSION  override the version (defaults to agent/VERSION)
#   ARCH     amd64|arm64 to build a single arch (defaults to both)
#   BINARY   package an existing executable instead of compiling
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
RELEASE_DIR="${RELEASE_DIR:-$ROOT_DIR/release}"
VERSION="${VERSION:-$(tr -d '[:space:]' <"$ROOT_DIR/agent/VERSION" 2>/dev/null || echo "0.0.0")}"
VERSION="$(echo "$VERSION" | tr -d '[:space:]')"

# Package a caller-provided binary without compiling.
if [[ -n "${BINARY:-}" ]]; then
	VERSION="$VERSION" RELEASE_DIR="$RELEASE_DIR" BINARY="$BINARY" ARCH="${ARCH:-}" \
		bash "$ROOT_DIR/agent/packaging/macos/build-pkg.sh"
	exit 0
fi

case "${ARCH:-}" in
"") ARCHES=(amd64 arm64) ;;
amd64 | arm64) ARCHES=("$ARCH") ;;
*)
	echo "Unsupported ARCH='$ARCH' (use amd64 or arm64)" >&2
	exit 1
	;;
esac

if ! command -v go >/dev/null 2>&1; then
	echo "Go is required to build the macOS agents (or provide BINARY=/path/to/agent)." >&2
	exit 1
fi

WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT

# Build every requested architecture before packaging. Keep intermediate
# executables temporary; only installers land in RELEASE_DIR.
BINARIES=()
for TARGET_ARCH in "${ARCHES[@]}"; do
	CANDIDATE="$WORK_DIR/endoriumfort-agent-darwin-$TARGET_ARCH"
	echo "Building macOS agent ($TARGET_ARCH, version $VERSION)..."
	(
		cd "$ROOT_DIR/agent"
		CGO_ENABLED=0 GOOS=darwin GOARCH="$TARGET_ARCH" \
			go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "$CANDIDATE" .
	)
	BINARIES+=("$CANDIDATE")
done

for INDEX in "${!ARCHES[@]}"; do
	VERSION="$VERSION" RELEASE_DIR="$RELEASE_DIR" \
		BINARY="${BINARIES[$INDEX]}" ARCH="${ARCHES[$INDEX]}" \
		bash "$ROOT_DIR/agent/packaging/macos/build-pkg.sh"
done
