#!/usr/bin/env bash
# Cross-platform convenience dispatcher: runs the per-OS build entry point that
# lives in each platform folder (linux/build.sh, macos/build.sh, windows/build.ps1).
# Each of those compiles the agent from source and produces the native installers.
#
# Env VERSION, RELEASE_DIR, ARCH, BINARY are inherited by the delegated script.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

case "$(uname -s | tr '[:upper:]' '[:lower:]')" in
linux)
	exec bash "$ROOT_DIR/agent/packaging/linux/build.sh" "$@"
	;;
darwin)
	exec bash "$ROOT_DIR/agent/packaging/macos/build.sh" "$@"
	;;
*)
	echo "Unsupported OS for this helper." >&2
	printf "On Windows, run: agent\\packaging\\windows\\build.ps1" >&2
	exit 1
	;;
esac
