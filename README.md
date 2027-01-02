# EndoriumFort DrawBridge

The client-side agents of [EndoriumFort](https://github.com/Endorium-Group/EndoriumFort-CE),
the sovereign privileged access management bastion. DrawBridge is the bridge that
only lowers for authorized people: it opens local tunnels to the resources the
bastion lets you reach, and nothing else.

| Component | Path |
| --------- | ---- |
| **Agent CLI** `endoriumfort-agent` | `agent/` |
| **Agent GUI** `endoriumfort-agent-gui` | `agent/gui/` |
| **Release pipeline** (SBOM, APT, MSI, PKG) | `.github/workflows/release-agent.yml` |

## Agent CLI

`login`, `list`, `connect`, `open-link`, `drive`, and `endoriumfort://` deep
links. It talks to the bastion over HTTPS and WebSocket (`gorilla/websocket`)
and forwards local TCP ports to the resources a session allows.

```sh
mise install            # Go toolchain pinned in mise.toml / mise.lock
mise run agent:test     # go test ./...
mise run agent:build    # ./agent/endoriumfort-agent, version from agent/VERSION
mise run ci             # vet + tests, as CI does
```

See [`agent/README.md`](agent/README.md) for the source layout, and
`agent/installers/` for registering the `endoriumfort://` protocol on Linux,
macOS and Windows. Packaging scripts (`.deb`/`.rpm`, `.pkg`, `.msi`) live in
`agent/packaging/`.

## Agent GUI

`agent/gui` is a small Fyne window that runs the CLI in a pseudo-terminal
(ConPTY on Windows), so the interactive console and deep links work without a
terminal. It is its own Go module and needs CGO and OpenGL; on Linux install
`libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev` first.

```sh
mise run gui:vet
mise run gui:build      # ./agent/gui/endoriumfort-agent-gui
```

The GUI looks for `endoriumfort-agent` (or `endoriumfort-agent-bin` inside the
macOS bundle) next to its own binary, then on `PATH`. No installer packages it yet.

## Releases

Versions are the agent's own: a tag `v<agent/VERSION>` (e.g. `v1.2.4`), checked
by `release-agent.yml`, independent of the bastion's versions. A tag builds and
publishes:

- the agent binaries (Linux amd64/arm64, Windows amd64, macOS Intel/Apple Silicon) and a CycloneDX SBOM;
- `.deb`/`.rpm`, plus a signed APT repository on the `gh-pages` branch (`/apt`);
- `.msi` (Windows), and `.pkg` (macOS on Apple silicon, FreeRDP bundled) when the repository variable `RELEASE_MACOS` is `true`.

Every file is in a SHA-256 list: `checksums-sha256.txt`, or
`checksums-sha256-windows.txt` for the `.msi` and `checksums-sha256-macos.txt` for the
`.pkg`. The lists are signed on a maintainer's machine, not in CI.

### Verify a release

The SHA-256 lists are signed with the cosign key of Endorium Group, whose public
key is [`cosign.pub`](cosign.pub). With [cosign](https://github.com/sigstore/cosign) 3:

```bash
cosign verify-blob --key cosign.pub \
  --bundle checksums-sha256.txt.sigstore.json \
  --insecure-ignore-tlog=true checksums-sha256.txt
sha256sum --check --ignore-missing checksums-sha256.txt
```

The `.msi` and the `.pkg` have lists of their own: use them in place of
`checksums-sha256.txt`. macOS has `shasum -a 256` for `sha256sum`; on Windows, compare
the list with `Get-FileHash <file>`.

`--insecure-ignore-tlog=true` is expected: the signatures are not recorded in the
public Sigstore log. The signature is added shortly after the release is published.

### Build and signing

Pull requests are checked by `ci.yml` on GitHub-hosted runners; the installers are
built on `v*` tags, by `release-agent.yml`. Started by hand (Actions › Release Agent ›
Run workflow), it builds them without publishing anything.

When GitHub has no runner for a job of `ci.yml` (it happens on macOS), it cancels the
job after 15 minutes. `ci-retry.yml` then starts it again, up to four times. A job that
fails for another reason is not started again.

The jobs that build have no secret and cannot write to the repository. The APT
repository is signed in a job of its own, the only one that reads the secrets of the
environment `release` (Settings › Environments), which must accept the tags `v*` and
nothing else. Without them, it is not published:

| Secret | Used for |
| ------ | -------- |
| `APT_GPG_PRIVATE_KEY_BASE64` | the key that signs the APT repository (`gpg --armor --export-secret-keys <key> \| base64`) |
| `APT_GPG_PASSPHRASE` | its passphrase, if it has one |

To publish it later for the same release, add the secrets, then within 30 days start
only the job *Sign the APT repository* of that run again: *Re-run all jobs* would build
other files. GitHub Pages must serve the `gh-pages` branch, which the first signed
release creates. The `.msi` and the `.pkg` are not signed yet. User guide:
[`docs/agent.md`](docs/agent.md).

## License

Source-available, not open source: [LICENSE](LICENSE) (Endorium Group); third-party
components are listed in [THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md). The
agent may be run unmodified against an EndoriumFort server you are licensed to
use; commercial reuse of the code needs a separate license.
