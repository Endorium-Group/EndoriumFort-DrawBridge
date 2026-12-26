#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
RELEASE_DIR="$(cd "${RELEASE_DIR:-$ROOT_DIR/release}" && pwd)"
OUT_DIR="${OUT_DIR:-$RELEASE_DIR/packages/linux}"
VERSION="${VERSION:-$(tr -d '[:space:]' <"$ROOT_DIR/agent/VERSION")}"
export RELEASE_DIR VERSION

if ! command -v nfpm >/dev/null 2>&1; then
	echo "nfpm is required (mise install)" >&2
	exit 1
fi

mkdir -p "$OUT_DIR"
OUT_DIR="$(cd "$OUT_DIR" && pwd)"
cd "$ROOT_DIR"
for GOARCH in amd64 arm64; do
	export GOARCH
	for format in deb rpm; do
		nfpm package --config agent/packaging/linux/nfpm.yaml --packager "$format" --target "$OUT_DIR/"
	done
done

echo "Linux packages created in: $OUT_DIR"
