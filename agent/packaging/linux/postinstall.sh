#!/usr/bin/env bash
set -e
if command -v update-desktop-database >/dev/null 2>&1; then
	update-desktop-database /usr/share/applications >/dev/null 2>&1 || true
fi
if command -v xdg-mime >/dev/null 2>&1; then
	xdg-mime default endoriumfort-agent.desktop x-scheme-handler/endoriumfort >/dev/null 2>&1 || true
fi
