#!/usr/bin/env bash
# Linux build entry point: compiles the agent from source for every supported
# architecture, then produces the .deb/.rpm packages. Mirrors the Windows
# build.ps1 and macOS build.sh so each OS has a self-contained builder in its
# own folder. The lower-level build-packages.sh only packages prebuilt binaries.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
RELEASE_DIR="${RELEASE_DIR:-$ROOT_DIR/release}"
VERSION="${VERSION:-$(tr -d '[:space:]' <"$ROOT_DIR/agent/VERSION" 2>/dev/null || echo "0.0.0")}"
VERSION="$(echo "$VERSION" | tr -d '[:space:]')"

if ! command -v go >/dev/null 2>&1; then
	echo "Go is required to build the Linux agents." >&2
	exit 1
fi

# build-packages.sh emits both amd64 and arm64 packages, so compile both here.
mkdir -p "$RELEASE_DIR"
for TARGET_ARCH in amd64 arm64; do
	OUT="$RELEASE_DIR/endoriumfort-agent-linux-$TARGET_ARCH"
	echo "Building Linux agent ($TARGET_ARCH, version $VERSION)..."
	(
		cd "$ROOT_DIR/agent"
		CGO_ENABLED=0 GOOS=linux GOARCH="$TARGET_ARCH" \
			go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "$OUT" .
	)
done

VERSION="$VERSION" RELEASE_DIR="$RELEASE_DIR" \
	bash "$ROOT_DIR/agent/packaging/linux/build-packages.sh"
