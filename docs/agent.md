---
layout: default
title: Agent tunnel
---

# Agent tunnel and deep-link protocol

> **Enterprise Edition.** The agent tunnel routes are absent from Community
> Edition builds and return `404`.

---

## Agent Tunnel

For transparent TCP access through the bastion. The agent reaches the resources that open with it:

- protocol `agent`, which carries SSH, RDP, VNC, HTTP(S) or another TCP protocol;
- protocol `postgres`;
- protocol `rdp`, unless its profile opens it in the browser.

The other resources open in the console, and the bastion refuses them to the agent.

```bash
# Authenticate
./agent/endoriumfort-agent login \
  --server http://bastion:8080 \
  --user admin --password Admin123

# List available resources
./agent/endoriumfort-agent list \
  --server http://bastion:8080 --token <your-token>

# Open tunnel to resource #3 on local port 8888
./agent/endoriumfort-agent connect \
  --server http://bastion:8080 --token <your-token> \
  --resource 3 --local-port 8888

# Open multiple tunnels with one single agent instance
./agent/endoriumfort-agent connect \
  --server http://bastion:8080 --token <your-token> \
  --tunnel 3:8888 --tunnel 7:8890 --tunnel 10:8892

# Open multi-tunnel agent in live management mode
./agent/endoriumfort-agent connect \
  --server http://bastion:8080 --token <your-token> \
  --tunnel 3:8888 --manage
# then use: add 7:8890 | remove 8888 | list | stats | quit

# Live TUI monitoring (health + TX/RX)
./agent/endoriumfort-agent connect \
  --server http://bastion:8080 --token <your-token> \
  --tunnel 3:8888 --tunnel 7:8890 --tui

# Structured JSON logs
./agent/endoriumfort-agent connect \
  --server http://bastion:8080 --token <your-token> \
  --tunnel 3:8888 --log-json

# Browse http://127.0.0.1:8888 — traffic tunneled through bastion
```

Quick protocol tests with the same tunnel primitive:

```bash
# SSH over agent tunnel (local 2222 -> remote 22): a resource of protocol agent that carries ssh
./agent/endoriumfort-agent connect \
  --server http://bastion:8080 --token <your-token> \
  --resource <agent-resource-id> --local-port 2222
ssh user@127.0.0.1 -p 2222

# RDP over agent tunnel (local 3390 -> remote 3389)
./agent/endoriumfort-agent connect \
  --server http://bastion:8080 --token <your-token> \
  --resource <rdp-resource-id> --local-port 3390
# Then open your native RDP client to 127.0.0.1:3390
```

Security note (agent tunnel hardening):

- The agent no longer sends long-lived auth tokens in WebSocket URL query parameters.
- Before opening each tunnel WebSocket, the agent requests a short-lived one-time ticket from `POST /api/tunnel/ticket`.
- The backend consumes this ticket on first use for replay resistance and tighter tunnel traceability.
- Tunnel tickets are IP-bound server-side (issued source IP must match WebSocket source IP).
- Tunnel auth now uses split credentials: one-time `ticket` plus one-time `proof` sent in WebSocket headers.
- Tunnel tickets are also bound to agent `User-Agent` to reduce cross-client replay opportunities.
- Tunnel handshake now requires a cryptographic HMAC-SHA256 proof-of-possession signature with `timestamp` + `nonce` headers.
- Ticket issuance now includes a server challenge that must be echoed in `X-EndoriumFort-Tunnel-Challenge` and included in the handshake signature payload.
- Ticket issuance now includes a rotating cryptographic key identifier (`signingKeyId`) that must be echoed in `X-EndoriumFort-Tunnel-Key-Id` and signed.
- Ticket issuance also includes a server HMAC attestation (`serverAttestation`) that must be echoed in `X-EndoriumFort-Tunnel-Attestation`.
- Backend rotates real in-memory signing secrets and verifies the attestation against current/previous secret windows.
- Backend enforces signature freshness window (`max skew`) to block delayed/replayed handshake frames.
- Backend accepts only active key IDs (current plus short grace window) to support safe key rotation without breaking active clients.
- Tunnel ticket issuance is rate-limited per user to reduce abuse/bruteforce pressure.
- Agent transport policy is strict by default: HTTPS/WSS required. CLI and interactive commands retain explicit lab overrides; browser deep-links always require HTTPS with certificate validation.
- A single running agent process can now host multiple concurrent local tunnels via repeated `--tunnel resource_id:local_port` options.
- With `--manage`, tunnels can be added/removed at runtime from the same process (`add`, `remove`, `list`, `quit`) without restarting the agent. `quit`, `exit`, end-of-input, and termination signals use the same idempotent shutdown path.
- Removing or stopping a tunnel cancels pending ticket requests, WebSocket handshakes and retry waits, closes active connections, and waits for connection workers to finish before releasing the tunnel entry. An occupied local port is reported immediately when starting a tunnel.
- Agent API requests (health, login, resources and tunnel tickets) have a 30-second total timeout, including response body reads, and 10-second connection/TLS/header deadlines. Responses are capped at 64 KiB (8 MiB for resource lists, 4 KiB for error bodies); oversized or malformed JSON responses are rejected. These request deadlines do not limit the lifetime of established tunnels.
- Agent tracks per-tunnel health and traffic counters (`TX` / `RX` bytes), visible in `list`/`stats` manage commands and in `--tui` mode.
- Agent retries WebSocket establishment with exponential backoff + jitter for better resilience during transient network/backend failures. It does not try again a connection that the bastion refuses (403) or limits (429): the log says why.
- Agent can refresh a token on auth failures only when its saved server binding, or `EF_TOKEN_SERVER` for `EF_TOKEN`, matches the tunnel server.
- Token storage uses current-user Windows DPAPI encryption on Windows, and strict file permissions (mode `600`) on Linux and macOS.
- macOS keychain: the token is handed to `security` on its standard input (`security -i`), never on its command line where `ps` would show it. The item's access list holds only `/usr/bin/security`, so another application gets an access prompt instead of reading it silently; an item saved by an older version (open access list, `-A`) is replaced at the next login. Binding the item to the agent's own binary needs a signed, stable binary (not done yet).
- Optional `--log-json` enables structured logs for easier SIEM/observability pipelines.
- Logs (`agent.log`, and `launcher.log` of the macOS launcher) are readable by their user only (folder `700`, file `600`). The token, tunnel ticket and codes of a deep link or URL are masked (`token=***`) before anything is written.
- The tunnel WebSocket honours `HTTP(S)_PROXY` / `NO_PROXY`, like the API calls, keeps the bastion's path prefix (`https://host/bastion` → `/bastion/ws/tunnel`) and refuses a message over 32 MiB.
- RDP: the user name is reduced to one line before it reaches the `.rdp` file or the FreeRDP command line. The `.rdp` file given to `mstsc` is removed a minute after the client starts; files left by an agent that stopped earlier are removed at the next RDP launch.

### Shared machines (RDS, Citrix, jump servers)

A tunnel, and the `drive` proxy, listen on `127.0.0.1` without local authentication. On a machine where several people are logged in at once, **another local user can connect to your open tunnel** for as long as it is open, and so can a web page in a browser on that machine for a tunnel to a web resource (the `drive` proxy refuses web pages and foreign `Host` headers). What protects you: the tunnel lives only as long as the agent, the local port is random for deep links, and the bastion journals each connection under your name (the connection, not its content).

On a shared machine, close tunnels as soon as you are done, and prefer the bastion's browser access (web SSH, isolated browser, browser RDP). An authenticated local transport (Unix socket / named pipe, or a per-tunnel secret) is tracked as a follow-up.

Or simply **click a resource tile** with the agent protocol:

- the frontend generates an `endoriumfort://connect?...` deep-link (random local port)
- your browser proposes opening EndoriumFort Agent
- the agent starts the tunnel and redirects to the local URL automatically
- the modal still provides a fallback CLI command if protocol handler is not installed

## Published RDP applications (Enterprise)

An RDP resource can open **one application of the server as a local window** instead of the whole remote desktop (RemoteApp), and decide which device redirections the agent asks for. Administration › Resources › *Published application* (RDP resources, or agent resources with the RDP protocol):

- **Application**: a RemoteApp alias published on the server (`||compta`) or the program's path on the server (`C:\Program Files\Compta\compta.exe`). Empty: the full desktop.
- **Arguments** and **working directory** (optional).
- **Clipboard**, **printers**, **local drives** (every drive of the computer on Windows, the user's home folder on macOS and Linux): **off unless ticked**. The user is asked before local drives are shared.

The agent reads the profile (`GET /api/tunnel/rdp-profile/<id>`, license feature `rdp.remoteapp`, same access checks as a tunnel ticket) before it opens the tunnel, then opens:

- on Windows, `mstsc` with a generated `.rdp` file in RemoteApp mode (`remoteapplicationmode:i:1`, `remoteapplicationprogram`, `alternate shell:s:rdpinit.exe`) and the redirections (`redirectclipboard`, `redirectprinters`, `drivestoredirect`);
- on macOS and Linux, FreeRDP with `/app:program:…,name:…,cmd:…,workdir:…` (FreeRDP 3) or `/app:… /app-name:… /app-cmd:…` (FreeRDP 2, detected with `--version`), `/clipboard`, `/printer`, `/drive:home,<home>`. Remmina is not used for published applications.

**Local drives take the user's agreement, each time.** When the profile asks for them, the agent first asks *Partager ces fichiers ?*, on the terminal, else in the same native dialog as for a link. The question names the bastion, the resource and what would be shared. The default is no.

- Yes: the desktop or the application opens with the drives.
- No, or a dialog that is closed: it opens without them.
- Nobody to ask (neither a terminal nor a dialog): it opens without them, and the agent says so and logs it (`rdp.drives.ask.unavailable`).

The answer is not remembered. `endoriumfort-agent settings set rdp.drives never` refuses in advance and removes the question (`ask` brings it back); no setting agrees in advance. Remmina gets no drive in any case.

A resource never given a profile, a bastion without the license, or an older bastion: the agent keeps its local settings (`rdp_clipboard`, …), as before, and shares no drive.

Server side: the redirections are what the client **asks for**; the RDP server's policy (GPO, RemoteApp allow-list) still decides. A program path (rather than an alias) needs the server to allow unlisted programs (*Allow remote start of unlisted programs*, or `fDisabledAllowList=1` in `HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Terminal Server\TSAppAllowList`).

A Workspace tile of such a resource launches the application in one click, through the agent deep link.

## Native drives (Enterprise)

`endoriumfort-agent drive` mounts a file share drive (a `fileshare` resource, local or on an SMB file server) as a native drive:

```bash
endoriumfort-agent drive --server https://bastion.example --resource 5            # Windows: first free letter
endoriumfort-agent drive --server https://bastion.example --resource 5 --letter Z
endoriumfort-agent drive --server https://bastion.example --resource 5 --no-mount # print the local URL only
```

What it does:

1. Opens a session on the resource (`POST /api/sessions`), through the usual access rules, policies and audit.
2. Asks the bastion for a WebDAV ticket (`POST /api/fileshare-dav/sessions/<id>/ticket`, Enterprise) and trades it at the file share service for a short bearer token .
3. Serves the drive on a loopback port (`127.0.0.1`), adding the token to each request, since native WebDAV clients cannot. The local server refuses any request carrying an `Origin` header (a web page), any `Host` other than its own loopback address (DNS rebinding), and any path outside the drive.
4. Mounts it with the system's client: `net use` (Windows, WebClient service), `mount_webdav` into `~/EndoriumFort/<name>` (macOS), `gio mount dav://…` (Linux, GVfs). Without the tool it prints the local URL to mount by hand.
5. Renews the token before it expires. When the bastion ends the session (terminated by an admin, past its maximum duration, access withdrawn) renewal fails: the agent unmounts and stops. `Ctrl+C` unmounts and ends the bastion session.

No file server credential ever reaches the workstation: the file share service holds them.

Deep link: `endoriumfort://drive?server=<origin>&resource=<id>[&letter=Z]`, confirmed like any deep link.

## Agent Deep-Link Protocol (`endoriumfort://`)

The agent now supports browser deep-links to provide a one-click flow:

1. User clicks an `endoriumfort://connect?...` link in browser
2. OS opens `EndoriumFortAgent`
3. Agent starts the local tunnel
4. Agent opens/redirects browser to the target URL (typically local tunnel URL)

Deep-link format:

```text
endoriumfort://connect?server=https%3A%2F%2Fendorium.space&resource=2&local-port=35739&token=eft_xxx&redirect-url=http%3A%2F%2F127.0.0.1%3A%7B%7BLOCAL_PORT%7D%7D%2F
```

Supported query parameters:

- `server` (required). Its name is written as a browser writes its own address: `xn--` forms for letters other than `a` to `z`, and 100 characters at most with the port. A link with another form is rejected
- `resource` (required)
- `local-port` (optional, auto-allocated if omitted)
- `token` (optional when a token is saved for the same server, or when `EF_TOKEN` and a matching `EF_TOKEN_SERVER` are configured)
- `protocol` (optional): `ssh` opens a terminal and `rdp` the RDP client. `vnc`, `http`, `https`, `tcp`, `postgres`, and `agent` from older consoles, open the browser unless `no-browser=1`, as without the parameter. A link that names another protocol is rejected
- `redirect-url` (optional, defaults to `http://127.0.0.1:<local-port>`). Only `http(s)://127.0.0.1` or `localhost` at the local port, or the link's own bastion over HTTPS (same host and port), are accepted: any other URL, a file path or another scheme rejects the link
- `ssh-user` / `user`, `rdp-user` (optional): an SSH user must match `[A-Za-z0-9._@\-]{1,64}` and not start with `-`; an RDP user may hold spaces, letters of any script, digits and the usual signs, but no `«`, `»` or other symbol. A link with another value is rejected; the generic `user` of a non-SSH link is just ignored for SSH. Remmina gets the RDP user with its domain (`DOMAIN\user`). With another sign, such as `@`, it opens without the name, and the agent prints it
- `no-browser=1` (optional, skip automatic browser opening; useful for RDP/SSH/VNC client flows)
- `insecure=1` / `allow-http=1` and their aliases are rejected in links; lab usage requires direct CLI commands
- `manage` and `tui` are options of the `connect` command: a link that names them opens without them

The macOS launcher takes the characters that a console writes its links with: letters, digits and `-._~*:/?&=%+`. Percent-encode any other.

Confirmation and known servers:

- Every link is confirmed before anything starts: on the terminal the handler opens, else in a native dialog (AppleScript on macOS, `zenity` or `kdialog` on Linux, a message box on Windows). With neither, the link is refused. The default answer is no.
- The question gives all that the link opens: the server, the resource, the protocol, the user given to the client, the local port, the drive letter and the page, if one opens. The name of the server is always whole; a long user, path or page is cut, with `…`, and a page is shown without its query. It also says whose bastion account is used: that of the person who made the link, when it carries a token, else yours, saved on the computer.
- A server is *known* when a token was saved for it with `login`, or when it is listed in `deeplink.trusted-servers`. A link to a server never used on the machine is always confirmed, with a warning, even with `deeplink.confirm=false`; once accepted it is added to `deeplink.trusted-servers` (`endoriumfort-agent settings set deeplink.trusted-servers ""` clears the list).
- `deeplink.confirm=false` skips the question for known servers only.
- A link to an RDP resource that asks for local drives has a second question, whatever `deeplink.confirm` says: see [Published RDP applications](#published-rdp-applications-enterprise).
- SSH is launched without a shell where possible: Terminal.app gets each word shell-quoted, Windows starts `ssh.exe` in a console of its own (or Windows Terminal) without `cmd.exe`, and `--` ends ssh's options before the target.

Credential protection:

- On Windows, existing unencrypted token files are rejected: run `login --server` again to create the protected file. Do not copy it between user accounts.
- `login --server` now saves the token together with its server in `~/.endoriumfort_token` (JSON on Linux/macOS; the entire record is encrypted with current-user DPAPI on Windows). The scheme, host, port and base path must match when the token is reused; default ports and trailing slashes are normalized.
- **After upgrading, log in again.** Legacy plaintext token files have no trusted server binding and are rejected instead of being automatically assigned to a server chosen by a link.
- For links and automatic token refresh, an environment token requires `EF_TOKEN_SERVER=https://your-bastion` alongside `EF_TOKEN`. An unbound `EF_TOKEN` remains supported for direct `list`/`connect` CLI commands where the operator chooses `--server` explicitly. A configured binding is always checked.
- Links cannot enable HTTP or disable certificate validation, including through `EF_ALLOW_INSECURE_HTTP` or `EF_INSECURE_TLS`. CLI lab flags remain available.
- API requests do not follow HTTP redirects, so login passwords and bearer tokens cannot be forwarded to another endpoint. Configure the canonical backend URL directly.

Template placeholders in `redirect-url`:

- `{{LOCAL_PORT}}`
- `{{RESOURCE_ID}}`
- `{{SERVER_URL}}`

Example fallback CLI invocation:

```bash
./agent/endoriumfort-agent open-link "endoriumfort://connect?server=https%3A%2F%2Fendorium.space&resource=2&local-port=35739"
```

#### Register protocol handler per OS

Linux:

```bash
chmod +x agent/installers/linux/install-protocol.sh
./agent/installers/linux/install-protocol.sh ./agent/endoriumfort-agent
```

macOS:

```bash
chmod +x agent/installers/macos/install-protocol.sh
./agent/installers/macos/install-protocol.sh ./agent/endoriumfort-agent-darwin-arm64
```

Windows (PowerShell):

```powershell
./agent/installers/windows/install-protocol.ps1 -AgentPath .\agent\endoriumfort-agent.exe
```

Uninstall scripts are available in the same folders (`uninstall-protocol.*`).

#### Build native installer packages

Each OS folder has a self-contained **build entry point** that compiles the agent
from source and produces the native installer(s):

- Linux (`.deb` / `.rpm`): `agent/packaging/linux/build.sh`
- macOS (`.pkg`): `agent/packaging/macos/build.sh`
- Windows (`.msi`): `agent/packaging/windows/build.ps1`

Each entry point delegates to a lower-level **package-only** script that packages a
prebuilt binary (used by CI): `build-packages.sh`, `build-pkg.sh`, `build-msi.ps1`.

Every agent instance runs in the system terminal: interactive mode when launched with
no arguments, and `open-link` (tunnel with visible logs) on a deep link. macOS opens
Terminal.app, Windows opens a console window, and Linux uses the desktop environment's
terminal (`Terminal=true`).

Linux local build (compiles amd64 + arm64, then packages; requires `go` and `nfpm`, both installed by `mise install`):

```bash
VERSION=1.1.0 bash agent/packaging/linux/build.sh
```

Package-only (requires prebuilt Linux binaries in `release/`):

```bash
VERSION=1.1.0 bash agent/packaging/linux/build-packages.sh
```

macOS local build (compiles from source, then packages; requires `go` and `pkgbuild`):

```bash
# Both architectures:
VERSION=1.1.0 bash agent/packaging/macos/build.sh
# Single architecture:
VERSION=1.1.0 ARCH=arm64 bash agent/packaging/macos/build.sh
```

Package-only (requires a prebuilt Darwin binary):

```bash
VERSION=1.1.0 \
BINARY="$PWD/release/endoriumfort-agent-darwin-arm64" \
ARCH=arm64 \
bash agent/packaging/macos/build-pkg.sh
```

The `.pkg` also installs `/usr/local/bin/endoriumfort-agent`, linked to the agent
inside `/Applications/EndoriumFortAgent.app`, and registers `/usr/local/bin` in
`/etc/paths.d/endoriumfort-agent`. Open a new terminal after installation and run
`command -v endoriumfort-agent` or `endoriumfort-agent --version`. This applies to
the system-wide `.pkg` installer; the user-local protocol installer is separate.

For Intel, use `ARCH=amd64` with `endoriumfort-agent-darwin-amd64`.
Both packages contain a native Go agent and a Swift launcher compiled for the selected
architecture, targeting macOS 12 or later. The packaging script checks the executable
architectures and rejects mismatched payloads. If `ARCH` is omitted, it detects the
architecture from the agent binary.

`agent/packaging/build-installers.sh` is a convenience dispatcher: it detects the
host OS and runs the matching per-folder entry point (`linux/build.sh` on Linux,
`macos/build.sh` on macOS). Windows is not covered by this dispatcher — run
`windows/build.ps1` directly in PowerShell.

```bash
bash agent/packaging/build-installers.sh
# macOS, single architecture:
ARCH=arm64 bash agent/packaging/build-installers.sh
```

For the macOS/Linux entry points: `ARCH` selects a single architecture (macOS only;
Linux always builds both), `BINARY=/path/to/agent` packages an existing executable
without compiling (macOS), and packages are written under `release/` (or `RELEASE_DIR`).
`OUT_DIR` is passed through to the underlying packaging script.

Windows local build (compiles from source, then packages; requires `go` and WiX 5.0.2):

```powershell
dotnet tool install --global wix --version 5.0.2
.\agent\packaging\windows\build.ps1              # amd64 by default
.\agent\packaging\windows\build.ps1 -Arch arm64  # Windows on ARM
.\agent\packaging\windows\build.ps1 -SkipMsi     # compile the .exe only
```

Package-only (requires a prebuilt Windows binary):

```powershell
.\agent\packaging\windows\build-msi.ps1 -Version 1.1.0 -BinaryPath .\release\endoriumfort-agent-windows-amd64.exe
# Windows on ARM:
.\agent\packaging\windows\build-msi.ps1 -Version 1.1.0 -Arch arm64 -BinaryPath .\release\endoriumfort-agent-windows-arm64.exe
```

Automated release packaging is handled by the GitHub Actions workflow
`.github/workflows/release-agent.yml`, on a `v*` tag:

- the `.deb`, `.rpm` and `.msi` are published on the GitHub release, with the binaries;
  the `.pkg` for Apple silicon too when the repository variable `RELEASE_MACOS` is `true`;
- a signed APT repository is published to GitHub Pages under `/apt`, once its key is
  configured (see [Build and signing](../README.md#build-and-signing)).

The `.msi` and the `.pkg` carry no Microsoft or Apple signature yet: Windows and macOS
warn before they open them. Check the download first with
[Verify a release](../README.md#verify-a-release).

Install from the APT repository (amd64 only; on arm64, install the `.deb` of the release):

```bash
REPO_OWNER="endorium-group"
REPO_NAME="EndoriumFort-DrawBridge"

sudo install -d -m 0755 /etc/apt/keyrings
curl -fsSL "https://${REPO_OWNER}.github.io/${REPO_NAME}/apt/public.key" | \
  sudo tee /etc/apt/keyrings/endoriumfort-archive-keyring.asc >/dev/null

echo "deb [signed-by=/etc/apt/keyrings/endoriumfort-archive-keyring.asc] https://${REPO_OWNER}.github.io/${REPO_NAME}/apt stable main" | \
  sudo tee /etc/apt/sources.list.d/endoriumfort.list

sudo apt update
sudo apt install endoriumfort-agent
```

If GitHub Pages does not answer (`curl: (52) Empty reply from server`), use
`https://raw.githubusercontent.com/${REPO_OWNER}/${REPO_NAME}/gh-pages/apt` in place of
`https://${REPO_OWNER}.github.io/${REPO_NAME}/apt` in both commands. It serves the same
signed files.
