package main

import (
	"fmt"
	"log"
	"os"
)

// version is set at build time via: go build -ldflags "-X main.version=x.y.z"
// Keep this fallback in sync with agent/VERSION for un-flagged builds (go run).
var version = "1.2.3"

func agentUserAgent() string {
	return "EndoriumFortAgent/" + version
}

func main() {
	log.SetFlags(log.Ltime | log.Lmicroseconds)
	setupFileLogging()
	if len(os.Args) >= 2 && isDeepLinkArg(os.Args[1]) {
		cmdOpenLink([]string{os.Args[1]})
		return
	}

	// No args or "start" → interactive mode
	if len(os.Args) < 2 || os.Args[1] == "start" {
		interactiveMode()
		return
	}

	switch os.Args[1] {
	case "login":
		cmdLogin(os.Args[2:])
	case "logout":
		cmdLogout(os.Args[2:])
	case "list":
		cmdList(os.Args[2:])
	case "connect":
		cmdConnect(os.Args[2:])
	case "settings", "config":
		cmdSettings(os.Args[2:])
	case "pin":
		cmdPin(os.Args[2:])
	case "drive":
		cmdDrive(os.Args[2:])
	case "open-link":
		cmdOpenLink(os.Args[2:])
	case "version", "--version", "-v":
		fmt.Printf("EndoriumFortAgent v%s\n", version)
	case "help", "--help", "-h":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "Commande inconnue: %s\n\n", os.Args[1])
		usage()
		os.Exit(1)
	}
}
