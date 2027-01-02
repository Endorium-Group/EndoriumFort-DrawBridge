# CLAUDE.md

Guidance for Claude Code when working in this repository.

## What this is

DrawBridge holds the client-side agents of EndoriumFort (PAM bastion): the agent
CLI `agent/`, the agent GUI `agent/gui/` (Fyne, separate Go module) and the
release pipeline (`release-agent.yml`). This repository is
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

An RDP client gets the files of the computer only with the user's yes
(`askBeforeSharing` in `rdp_profile.go`, before the tunnel starts): without it
`rdpRedirections` shares nothing. A new way to open one asks too.

## GUI

`agent/gui` (module `github.com/Endorium-Group/EndoriumFort-DrawBridge/agent/gui`)
wraps the CLI in a PTY (`pty_unix.go` with creack/pty, `pty_windows.go` with
ConPTY) inside a Fyne terminal widget. CGO + OpenGL are required (Linux CI
installs `libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev`); it has no
tests, so CI runs gofmt, vet and a build on the three platforms when
`agent/gui/` changes. `go test ./...` in `agent/` does not enter it (nested module).

## Releases

`LICENSE` and `THIRD-PARTY-NOTICES.md` ship with every installer (`/usr/share/doc/endoriumfort-agent`, the macOS app's Resources, the install folder on Windows) and with the release. Regenerate the notices with `mise run notices` (go-licenses) whenever a Go dependency changes.

Tags are `v<agent/VERSION>` (agent's own version, not the bastion's); the first
job of `release-agent.yml` refuses a tag that does not match. Bump
`agent/VERSION` in the PR that prepares a release. Tag runs never restore a
cache (`cache: false`). A job that builds gets no secret and no write right: a
secret goes in the environment `release`, for a job that only signs (see README).
Every published file must be in a `checksums-sha256*.txt` list that the job also
writes in its log (`release-list` lines): the maintainer who signs compares them.
Runners: every job runs on GitHub-hosted runners; never add a
self-hosted runner, since a pull request from a fork could run code on it. `ci.yml` runs on Linux, macOS
and Windows for every PR that touches the agent or the GUI; only the release jobs (`release-agent.yml`) wait for a `v*` tag.
`ci-retry.yml` starts again the CI jobs that got no runner; it has a write token, so it never checks out code.

## Working on this repo

- Linear (team END) is the source of truth: issue first (`END-n`), one PR per issue targeting `main` (the only long-lived branch; delete the PR branch once merged), branch `<name>/end-n-…`, squash merge, Conventional Commits titles quoting the issue (`chore(agent): … (END-n)`), PR body `Fixes END-n`. Dependabot PRs auto-merge when CI is green.
- CI pins every action to a full commit SHA (`@<sha> # vX.Y.Z`) and passes inputs to scripts through `env:`.
- Keep this file, `README.md` and `CHANGELOG.md` up to date when you change code.

## Code Comments
- Default to no comment. Code shows *how*; comment only to carry *why* — a non-obvious constraint, deliberate deviation, gotcha, or workaround.
- Never narrate the code ("loop over users", "parse the body"), restate names/types/signatures, or mark block ends.
- Never narrate the change ("fixed X", "updated to Y", "as requested"). A comment must read correctly to someone seeing the file fresh who never saw the diff; change context belongs in the commit message.
- Delete by default. A comment that just restates a decision the code already reflects — "1 vCPU is deliberate", "right-sized from prod" — is dead weight even when it points to a doc: the doc is where anyone questioning it looks anyway. Keep inline only what a reader needs *at that line* and can't get from the code — a non-obvious invariant/constraint ("timeout must stay < interval — ALB rule") or a cross-file sync obligation ("keep in sync with the router's TGs").
- Comments must stand on their own with any link removed — encode the substance, never a pointer as a substitute for it. Banned: specs, section numbers, design docs — point-in-time artifacts that get superseded and rot ("spec §7" is the canonical case). Fine: a maintained doc/README at a stable path — and when the *why* is a system-level narrative ("why it's built this way"), extract it there as a *pure* extraction: not an inline block, and not a comment that merely points to the doc. What stays inline are the non-obvious local details, which reference the doc only when a reader genuinely needs it *at that line* — a pointer-only comment generally shouldn't exist at all. Tickets, Confluence, RFCs, permalinks stay fine as trailing breadcrumbs.
- Occam's razor on every comment you *keep*, not just the ones you delete. "Carries a real *why*" and "is worded minimally" are independent judgments — a genuine *why* can still be 3x too long, and "it's a real why" is not license to keep the wording verbatim. Keep only the one non-obvious fact a reader needs *at that line*, in the fewest words; cut the mechanism the code already shows, where a value is consumed downstream, the consequence-of-the-consequence, and justification-of-the-justification. A 5-line block almost never survives intact — suspect it on sight; the razored answer is sometimes zero.
- A one-line summary on a public function/endpoint is fine; inline restatement of a single clear line never is.
- TODOs are fine and don't need issue IDs — but a TODO is a marker, not a substitute for doing the work in scope.
