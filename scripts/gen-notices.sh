#!/usr/bin/env bash
# Writes THIRD-PARTY-NOTICES.md: the licence text of every third-party module
# the agent and the GUI are built from. Needs go-licenses
# (go install github.com/google/go-licenses/v2@latest) and the Go toolchain.
#
# Usage: scripts/gen-notices.sh [output]   (default THIRD-PARTY-NOTICES.md)
set -euo pipefail

cd "$(dirname "$0")/.."
root="$PWD"
out="${1:-$root/THIRD-PARTY-NOTICES.md}"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

self='github.com/Endorium-Group/EndoriumFort-DrawBridge'

{
	echo '# Third-party notices'
	echo
	echo 'EndoriumFort DrawBridge includes the open source components below. Their'
	echo 'licences are reproduced as the authors published them. This file is generated'
	echo 'by `scripts/gen-notices.sh`: do not edit it by hand.'
} >"$out"

for module in agent agent/gui; do
	dir="$work/$(echo "$module" | tr / _)"
	(cd "$module" && GOFLAGS=-mod=readonly go-licenses save ./... --ignore "$self" --save_path "$dir" --force 2>/dev/null) || true
	[ -d "$dir" ] || continue
	echo >>"$out"
	echo "## Module \`$module\`" >>"$out"
	(cd "$dir" && find . -type f | LC_ALL=C sort) | while read -r f; do
		pkg="${f#./}"
		printf '\n### %s\n\n```text\n' "$(dirname "$pkg")" >>"$out"
		cat "$dir/$pkg" >>"$out"
		printf '\n```\n' >>"$out"
	done
done
