# Go agent

Build and test from this directory using the entire package:

```sh
go build -o endoriumfort-agent .
go test -race ./...
go vet ./...
```

Release builds continue to inject the version with `-ldflags "-X main.version=1.2.3"`.
Do not build `main.go` on its own: implementations are split across files in the same
`main` package, preserving the existing commands and platform builds.

## Source layout

| File                    | Responsibility                                                         |
| ----------------------- | ---------------------------------------------------------------------- |
| `main.go`               | Entry point, command dispatch and build version                        |
| `cli.go`                | Command flags, help and scripted login/list/connect/open-link commands |
| `interactive.go`        | Interactive setup and terminal input                                   |
| `deeplink.go`           | Deep-link parsing (known protocols only), confirmation, known servers, redirects and browser launch |
| `deeplink_prompt_*.go`  | Native yes/no dialog (AppleScript, zenity/kdialog, message box)        |
| `launch_guard.go`       | User name and argument checks, shell/AppleScript quoting for launchers |
| `terminal*.go`          | SSH terminal and RDP client launchers                                  |
| `rdp_profile.go`        | RDP profile of a resource, and the question before the files of this computer are shared (`rdp.drives`) |
| `models.go`             | Resources and tunnel specifications shared across commands             |
| `logging.go`            | Log files and structured events                                        |
| `http.go`               | Bounded API requests and health/login/resource endpoints               |
| `login.go`              | Sign-in with a second factor, shared by `login` and the interactive mode |
| `credentials*.go`       | Server-bound credentials and platform-specific storage                 |
| `transport_security.go` | Transport policy, lab overrides and memory clearing                    |
| `tunnel_manager.go`     | Listener lifecycle, connection tracking, shutdown and statistics       |
| `tunnel_display.go`     | Live management commands and status display                            |
| `tunnel_connection.go`  | WebSocket setup and bidirectional TCP forwarding                       |
| `tunnel_ticket.go`      | Ticket API and tunnel proof/signature generation                       |

Tests remain beside the implementation. Platform-specific credential files use
build constraints or OS filename suffixes. Packaging and protocol registration
stay in `packaging/` and `installers/`. The GUI
is a separate Go module in `gui/`.
