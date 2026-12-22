#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
RELEASE_DIR="${RELEASE_DIR:-$ROOT_DIR/release}"
OUT_DIR="${OUT_DIR:-$RELEASE_DIR/packages/linux}"
VERSION="${VERSION:-}"

if [[ -z "$VERSION" ]]; then
	if [[ -f "$ROOT_DIR/agent/VERSION" ]]; then
		VERSION="$(tr -d '[:space:]' <"$ROOT_DIR/agent/VERSION")"
	else
		echo "VERSION is required (env VERSION=1.2.3)" >&2
		exit 1
	fi
fi

if ! command -v fpm >/dev/null 2>&1; then
	echo "fpm is required (gem install --no-document fpm)" >&2
	exit 1
fi

mkdir -p "$OUT_DIR"
WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT

create_payload() {
	local src_bin="$1"
	local payload_root="$2"
	mkdir -p "$payload_root/usr/local/bin"
	mkdir -p "$payload_root/usr/share/applications"
	mkdir -p "$payload_root/usr/share/pixmaps"
	mkdir -p "$payload_root/opt/endoriumfort-agent/installers/linux"

	install -m 0755 "$src_bin" "$payload_root/usr/local/bin/endoriumfort-agent"
	mkdir -p "$payload_root/usr/share/doc/endoriumfort-agent"
	install -m 0644 "$ROOT_DIR/LICENSE" "$ROOT_DIR/THIRD-PARTY-NOTICES.md" "$payload_root/usr/share/doc/endoriumfort-agent/"
	install -m 0755 "$ROOT_DIR/agent/installers/linux/install-protocol.sh" "$payload_root/opt/endoriumfort-agent/installers/linux/install-protocol.sh"
	install -m 0755 "$ROOT_DIR/agent/installers/linux/uninstall-protocol.sh" "$payload_root/opt/endoriumfort-agent/installers/linux/uninstall-protocol.sh"

	# Ship the same brand icon as macOS (.icns) and Windows (.syso) so the deep-link
	# handler is recognizable in file managers and mime-type dialogs.
	local icon_source="$ROOT_DIR/assets/logo-icon-dark.png"
	if [[ ! -f "$icon_source" ]]; then
		echo "Missing icon: $icon_source" >&2
		exit 1
	fi
	install -m 0644 "$icon_source" "$payload_root/usr/share/pixmaps/endoriumfort-agent.png"

	# Hidden entry: the endoriumfort:// URL scheme handler (not shown in menus).
	# Terminal=true runs the CLI in a terminal so the tunnel logs stay visible,
	# matching the console window on Windows and Terminal.app on macOS.
	cat >"$payload_root/usr/share/applications/endoriumfort-agent.desktop" <<'EOF'
[Desktop Entry]
Type=Application
Name=EndoriumFort Agent
Comment=EndoriumFort deep-link handler
Exec=/usr/local/bin/endoriumfort-agent open-link %u
Icon=endoriumfort-agent
NoDisplay=true
Terminal=true
MimeType=x-scheme-handler/endoriumfort;
Categories=Network;
EOF

	# Visible launcher: opens the interactive console in a terminal, matching the
	# macOS app double-click and the Windows Start Menu shortcut.
	cat >"$payload_root/usr/share/applications/endoriumfort-agent-console.desktop" <<'EOF'
[Desktop Entry]
Type=Application
Name=EndoriumFort Agent
Comment=Open the EndoriumFort Agent interactive console
Exec=/usr/local/bin/endoriumfort-agent
Icon=endoriumfort-agent
Terminal=true
Categories=Network;
EOF
}

create_postinst() {
	local file="$1"
	cat >"$file" <<'EOF'
#!/usr/bin/env bash
set -e
if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database /usr/share/applications >/dev/null 2>&1 || true
fi
if command -v xdg-mime >/dev/null 2>&1; then
  xdg-mime default endoriumfort-agent.desktop x-scheme-handler/endoriumfort >/dev/null 2>&1 || true
fi
EOF
	chmod +x "$file"
}

build_for_arch() {
	local goarch="$1"
	local deb_arch="$2"
	local rpm_arch="$3"
	local input_bin="$RELEASE_DIR/endoriumfort-agent-linux-$goarch"

	if [[ ! -f "$input_bin" ]]; then
		echo "Missing binary: $input_bin" >&2
		exit 1
	fi

	local payload_root="$WORK_DIR/payload-$goarch"
	local postinst="$WORK_DIR/postinst-$goarch.sh"
	create_payload "$input_bin" "$payload_root"
	create_postinst "$postinst"

	# Pull in a FreeRDP client (Apache-2.0) so RDP resources work out of the box.
	# The deb name differs across releases, so accept either via an alternative.
	fpm -s dir -t deb \
		-n endoriumfort-agent \
		-v "$VERSION" \
		--architecture "$deb_arch" \
		--description "EndoriumFort Agent deep-link client" \
		--url "https://github.com/Endorium-Group/EndoriumFort-DrawBridge" \
		--license "EndoriumFort DrawBridge Source-Available License v1.1" \
		--maintainer "EndoriumFort" \
		--depends "freerdp3-x11 | freerdp2-x11" \
		--after-install "$postinst" \
		-C "$payload_root" \
		--package "$OUT_DIR/endoriumfort-agent_${VERSION}_${deb_arch}.deb" \
		.

	fpm -s dir -t rpm \
		-n endoriumfort-agent \
		-v "$VERSION" \
		--architecture "$rpm_arch" \
		--description "EndoriumFort Agent deep-link client" \
		--url "https://github.com/Endorium-Group/EndoriumFort-DrawBridge" \
		--license "EndoriumFort DrawBridge Source-Available License v1.1" \
		--maintainer "EndoriumFort" \
		--depends freerdp \
		--after-install "$postinst" \
		-C "$payload_root" \
		--package "$OUT_DIR/endoriumfort-agent-${VERSION}-1.${rpm_arch}.rpm" \
		.
}

build_for_arch "amd64" "amd64" "x86_64"
build_for_arch "arm64" "arm64" "aarch64"

echo "Linux packages created in: $OUT_DIR"
