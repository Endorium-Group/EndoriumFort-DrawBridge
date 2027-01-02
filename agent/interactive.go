package main

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"
)

const closeLabel = "Entrée pour fermer"

func interactiveMode() {
	reader := bufio.NewReader(os.Stdin)
	insecureTLS := envBool("EF_INSECURE_TLS")
	allowInsecureHTTP := envBool("EF_ALLOW_INSECURE_HTTP")

	printBanner()

	serverURL := promptWithDefault(reader, "Adresse du serveur EndoriumFort", "http://localhost:8080")
	serverURL = strings.TrimRight(serverURL, "/")
	if err := enforceTransportSecurity(serverURL, insecureTLS, allowInsecureHTTP); err != nil {
		stop(reader, "  %v", err)
	}

	fmt.Printf("\n  Vérification du serveur... ")
	ver, err := apiHealth(context.Background(), serverURL, insecureTLS)
	if err != nil {
		fmt.Printf("✗\n")
		stop(reader, "  Impossible de contacter le serveur: %v", err)
	}
	fmt.Printf("✓ (v%s)\n\n", ver)

	username := prompt(reader, "Nom d'utilisateur")
	passwordBytes := promptPasswordBytes(reader, "Mot de passe")
	password := string(passwordBytes)
	defer zeroBytes(passwordBytes)
	if insecureTLS {
		warnTLSBypass()
	}

	fmt.Printf("\n  Authentification... ")
	token, role, err := signIn(serverURL, username, password, insecureTLS, func(refused bool) (string, error) {
		if refused {
			fmt.Print("✗ (code refusé : attendez le suivant)")
		}
		fmt.Printf("\n  %s: ", codeLabel)
		code, err := reader.ReadString('\n')
		fmt.Printf("  Vérification... ")
		return code, err
	})
	if err != nil {
		fmt.Printf("✗\n")
		stop(reader, "  Échec: %v", err)
	}
	fmt.Printf("✓\n")
	fmt.Printf("  Connecté en tant que %s (rôle: %s)\n\n", username, role)

	fmt.Printf("  Chargement des ressources... ")
	resources, err := apiListResources(serverURL, token, insecureTLS)
	if err != nil {
		fmt.Printf("✗\n")
		stop(reader, "  Échec: %v", err)
	}
	fmt.Printf("✓\n\n")

	if len(resources) == 0 {
		fmt.Println("  Aucune ressource disponible.")
		fmt.Println("  Contactez votre administrateur pour obtenir des accès.")
		prompt(reader, closeLabel)
		return
	}

	fmt.Println("  Ressources disponibles:")
	fmt.Println()
	fmt.Printf("    %-4s %-25s %-10s %-25s %s\n", "N°", "Nom", "Protocole", "Cible", "Port")
	fmt.Printf("    %-4s %-25s %-10s %-25s %s\n", "──", "─────────────────────────", "──────────", "─────────────────────────", "────")
	for i, r := range resources {
		fmt.Printf("    %-4d %-25s %-10s %-25s %d\n", i+1, truncStr(r.Name, 25), r.Protocol, truncStr(r.Target, 25), r.Port)
	}
	fmt.Println()

	var selected Resource
	if len(resources) == 1 {
		selected = resources[0]
		fmt.Printf("  → Ressource unique sélectionnée: %s\n", selected.Name)
	} else {
		for {
			choiceStr := prompt(reader, fmt.Sprintf("Choisir une ressource (1-%d)", len(resources)))
			choice, err := strconv.Atoi(choiceStr)
			if err != nil || choice < 1 || choice > len(resources) {
				fmt.Printf("  ⚠ Choix invalide. Entrez un nombre entre 1 et %d.\n", len(resources))
				continue
			}
			selected = resources[choice-1]
			break
		}
	}

	defaultPort := suggestLocalPort(selected.Port)
	portStr := promptWithDefault(reader, "Port local", strconv.Itoa(defaultPort))
	localPort, err := strconv.Atoi(portStr)
	if err != nil || localPort < 1 || localPort > 65535 {
		stop(reader, "  Port invalide: %s", portStr)
	}

	fmt.Println()
	fmt.Printf("  ┌─────────────────────────────────────────────────┐\n")
	fmt.Printf("  │  Ressource: %-36s │\n", selected.Name)
	fmt.Printf("  │  Cible:     %-36s │\n", fmt.Sprintf("%s:%d", selected.Target, selected.Port))
	fmt.Printf("  │  Tunnel:    %-36s │\n", fmt.Sprintf("127.0.0.1:%d → %s:%d", localPort, selected.Target, selected.Port))
	fmt.Printf("  └─────────────────────────────────────────────────┘\n")
	fmt.Println()

	confirm := promptWithDefault(reader, "Lancer le tunnel ? (O/n)", "O")
	if strings.ToLower(strings.TrimSpace(confirm)) == "n" {
		fmt.Println("  Annulé.")
		return
	}

	sshUser := ""
	if isSSHProtocol(selected.carried()) {
		sshUser = promptWithDefault(reader, "Utilisateur SSH", username)
	}
	rdpUser := ""
	if isRDPProtocol(selected.carried()) {
		rdpUser = promptWithDefault(reader, "Utilisateur RDP", username)
	}

	fmt.Println()
	binding := TunnelBinding{
		Resource: Resource{
			ID:       selected.ID,
			Name:     selected.Name,
			Protocol: selected.Protocol,
			Target:   selected.Target,
			Port:     selected.Port,
		},
		LocalPort: localPort,
	}

	// SSH resources open a native terminal on the tunnel once it is ready; the
	// tunnel keeps running in the background until Ctrl+C.
	if isSSHProtocol(selected.carried()) {
		done := make(chan struct{})
		go func() {
			startTunnels(serverURL, token, []TunnelBinding{binding}, insecureTLS, false, false, false)
			close(done)
		}()

		sshAlias := sshHostKeyAlias(serverURL, selected.ID)
		if waitTunnelReady(localPort, 10*time.Second) {
			if err := openSSHTerminal(localPort, sshUser, sshAlias); err != nil {
				fmt.Printf("  ⚠ Impossible d'ouvrir un terminal SSH: %v\n", err)
				fmt.Printf("  Connectez-vous manuellement: %s\n", strings.Join(sshCommandArgs(localPort, sshUser, sshAlias), " "))
			} else {
				fmt.Printf("  ✓ Terminal SSH ouvert sur 127.0.0.1:%d\n", localPort)
			}
		} else {
			fmt.Println("  ⚠ Tunnel non prêt : terminal SSH non ouvert.")
		}

		fmt.Println("  Ctrl+C pour fermer le tunnel.")
		<-done
		return
	}

	// RDP resources launch the native RDP client on the tunnel once ready; the
	// tunnel keeps running in the background until Ctrl+C.
	if isRDPProtocol(selected.carried()) {
		profile, perr := fetchRDPProfile(serverURL, token, selected.ID, insecureTLS)
		if perr != nil {
			fmt.Printf("  ⚠ Profil RDP indisponible (%v) : réglages locaux utilisés\n", perr)
		}
		if profile != nil && profile.RemoteApp != nil {
			fmt.Printf("  Application publiée : %s\n", profile.RemoteApp.Name)
		}
		askBeforeSharing(profile, serverURL, selected)

		done := make(chan struct{})
		go func() {
			startTunnels(serverURL, token, []TunnelBinding{binding}, insecureTLS, false, false, false)
			close(done)
		}()

		if waitTunnelReady(localPort, 10*time.Second) {
			if err := openRDPClient(localPort, rdpUser, profile); err != nil {
				fmt.Printf("  ⚠ Impossible d'ouvrir un client RDP: %v\n", err)
				fmt.Printf("  Connectez-vous manuellement sur 127.0.0.1:%d\n", localPort)
			} else {
				fmt.Printf("  ✓ Client RDP ouvert sur 127.0.0.1:%d\n", localPort)
			}
		} else {
			fmt.Println("  ⚠ Tunnel non prêt : client RDP non ouvert.")
		}

		fmt.Println("  Ctrl+C pour fermer le tunnel.")
		<-done
		return
	}

	startTunnels(serverURL, token, []TunnelBinding{binding}, insecureTLS, false, false, false)
}

// stop keeps the message on screen: the window opened by the Start menu or by
// the graphical agent closes with the process.
func stop(reader *bufio.Reader, format string, args ...any) {
	log.Printf(format, args...)
	prompt(reader, closeLabel)
	os.Exit(1)
}

func printBanner() {
	fmt.Println()
	fmt.Println("  ╔══════════════════════════════════════════════╗")
	fmt.Println("  ║       EndoriumFortAgent v" + version + "               ║")
	fmt.Println("  ║       Tunnel sécurisé vers vos ressources    ║")
	fmt.Println("  ╚══════════════════════════════════════════════╝")
	fmt.Println()
}

func prompt(reader *bufio.Reader, label string) string {
	fmt.Printf("  %s: ", label)
	line, _ := reader.ReadString('\n')
	return strings.TrimSpace(line)
}

func promptWithDefault(reader *bufio.Reader, label, defaultVal string) string {
	fmt.Printf("  %s [%s]: ", label, defaultVal)
	line, _ := reader.ReadString('\n')
	line = strings.TrimSpace(line)
	if line == "" {
		return defaultVal
	}
	return line
}

func promptPasswordBytes(reader *bufio.Reader, label string) []byte {
	fmt.Printf("  %s: ", label)
	if term.IsTerminal(int(syscall.Stdin)) {
		pwBytes, err := term.ReadPassword(int(syscall.Stdin))
		fmt.Println()
		if err != nil {
			stop(reader, "  Erreur de lecture du mot de passe: %v", err)
		}
		trimmed := strings.TrimSpace(string(pwBytes))
		zeroBytes(pwBytes)
		return []byte(trimmed)
	}
	// Fallback pour les entrées non-interactives (pipe, tests)
	line, _ := reader.ReadString('\n')
	return []byte(strings.TrimSpace(line))
}

func suggestLocalPort(targetPort int) int {
	if targetPort >= 1024 && targetPort <= 65535 {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", targetPort))
		if err == nil {
			ln.Close()
			return targetPort
		}
	}
	for _, port := range []int{8888, 9090, 8000, 8001, 3000} {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err == nil {
			ln.Close()
			return port
		}
	}
	return 8888
}
