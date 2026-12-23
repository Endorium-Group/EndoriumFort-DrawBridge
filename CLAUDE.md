# CLAUDE.md

Guidance for Claude Code when working in this repository.

## What this is

DrawBridge holds the client-side agents of EndoriumFort (PAM bastion): the agent
CLI `agent/`, the agent GUI `agent/gui/` (Fyne, separate Go module) and the
release pipeline (`release-agent.yml`, `release.toml`). This repository is
public: no internal host name, no secret, no code from a private repository.
The relay is not here and must not come back.

The packaging scripts compute `ROOT_DIR` as the repository root and use
`$ROOT_DIR/agent/...` and `$ROOT_DIR/assets/...`.

## Commands

Toolchain via [mise](https://mise.jdx.dev/) (`mise.toml`, `mise.lock`):

```bash
mise install --locked
mise run agent:test      # go test ./... in agent/
mise run agent:vet
mise run agent:build     # host binary with -X main.version=$(cat agent/VERSION)
mise run ci              # vet + tests
```

`mise.lock` must list every CI platform (`mise lock --platform linux-x64,linux-arm64,macos-arm64,windows-x64`).

## Agent

Go `main` package split by responsibility (see `agent/README.md`). Module path
`github.com/Endorium-Group/EndoriumFort-DrawBridge/agent`. Built binaries are
gitignored and must never be committed. The agent speaks the bastion's API
(`/api/tunnel/*`, ticket/proof signing in `tunnel_ticket.go`, RDP profile from
`GET /api/tunnel/rdp-profile/<id>`, drive tickets): a change to that contract
needs the matching change in the bastion.

Local surfaces (END-180): logs `700`/`600` with `redactURL` (`logging.go`;
the Swift launcher has its own `LauncherLog.redact`) on any logged URL; macOS
keychain through `security -i` on stdin (`securitySave` in `keychain.go`, no
`-A`, read back to check, since `security -i` exits 0 on failure); RDP user
through `clean()` and `.rdp` files removed after `rdpFileGrace` / swept by
`sweepRDPFiles`; tunnel WebSocket (`tunnel_connection.go`) with
`http.ProxyFromEnvironment`, the server's path prefix kept and `wsReadLimit`
(32 MiB, twice the bastion's database proxy inbox).

## GUI

`agent/gui` (module `github.com/Endorium-Group/EndoriumFort-DrawBridge/agent/gui`)
wraps the CLI in a PTY (`pty_unix.go` with creack/pty, `pty_windows.go` with
ConPTY) inside a Fyne terminal widget. CGO + OpenGL are required (Linux CI
installs `libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev`); it has no
tests, so CI runs gofmt, vet and a build on the three platforms when
`agent/gui/` changes. `go test ./...` in `agent/` does not enter it (nested module).

## Releases

`LICENSE` and `THIRD-PARTY-NOTICES.md` ship with every installer (`/usr/share/doc/endoriumfort-agent`, the macOS app's Resources) and with the release. Regenerate the notices with `mise run notices` (go-licenses) whenever a Go dependency changes.

Tags are `v<agent/VERSION>` (agent's own version, not the bastion's); the first
job of `release-agent.yml` refuses a tag that does not match. Bump
`agent/VERSION` in the PR that prepares a release. Tag runs never restore a
cache (`cache: false`). Signing steps are skipped when their secrets are absent
(see README). Runners: every job runs on GitHub-hosted runners; never add a
self-hosted runner, since a pull request from a fork could run code on it. `ci.yml` runs on Linux, macOS
and Windows for every PR that touches the agent or the GUI; only the release jobs (`release-agent.yml`) wait for a `v*` tag.

## Working on this repo

- Linear (team END) is the source of truth: issue first (`END-n`), one PR per issue targeting `main` (the only long-lived branch; delete the PR branch once merged), branch `<name>/end-n-…`, squash merge, Conventional Commits titles quoting the issue (`chore(agent): … (END-n)`), PR body `Fixes END-n`. Dependabot PRs auto-merge when CI is green.
- CI pins every action to a full commit SHA (`@<sha> # vX.Y.Z`) and passes inputs to scripts through `env:`.
- Keep this file, `README.md` and `CHANGELOG.md` up to date when you change code.
