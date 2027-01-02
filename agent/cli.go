package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
)

type tunnelFlag []string

func (t *tunnelFlag) String() string {
	return strings.Join(*t, ",")
}

func (t *tunnelFlag) Set(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return fmt.Errorf("tunnel spec vide")
	}
	*t = append(*t, value)
	return nil
}

func usage() {
	fmt.Println(`EndoriumFortAgent - Agent tunnel pour EndoriumFort PAM

Usage:
  endoriumfort-agent                  Mode interactif (recommandé)
  endoriumfort-agent <commande> [opts] Mode CLI

Commandes:
  (aucune)  Lancer le mode interactif guidé
  login     S'authentifier et obtenir un token (stocké dans le trousseau natif)
  logout    Supprimer le token stocké pour un serveur
  list      Lister les ressources disponibles
  connect   Ouvrir un tunnel vers une ressource
  drive     Monter un lecteur (ressource fileshare) comme lecteur natif (Enterprise)
	open-link Ouvrir un lien protocole endoriumfort://
  settings  Afficher/modifier la configuration locale
  pin       Afficher l'empreinte TLS (SPKI) d'un serveur pour l'épingler
  version   Afficher la version
  help      Afficher cette aide

Exemples CLI:
  endoriumfort-agent login   --server http://bastion:8080 --user admin --password secret
  endoriumfort-agent list    --server http://bastion:8080 --token eft_xxxx
	endoriumfort-agent connect --server http://bastion:8080 --token eft_xxxx --resource 3 --local-port 8888
	endoriumfort-agent connect --server http://bastion:8080 --token eft_xxxx --tunnel 3:8888 --tunnel 7:8890
	endoriumfort-agent connect --server http://bastion:8080 --token eft_xxxx --tunnel 3:8888 --manage
	endoriumfort-agent connect --server http://bastion:8080 --token eft_xxxx --tunnel 3:8888 --tui --log-json
	endoriumfort-agent drive   --server https://bastion --resource 5 [--letter Z] [--no-mount]
	endoriumfort-agent open-link "endoriumfort://connect?server=https%3A%2F%2Fbastion&resource=3&local-port=8888"
	endoriumfort-agent open-link "endoriumfort://connect?server=https%3A%2F%2Fbastion&resource=3&protocol=ssh&ssh-user=root"

Second facteur:
	login et le mode interactif demandent le code de l'application
	d'authentification quand le compte en a une.
	EF_TOTP_CODE=<code>  Donne ce code sans question, pour un script

Sessions SSH:
	Pour une ressource de protocole agent qui transporte ssh, l'agent ouvre
	automatiquement un terminal natif (Windows/macOS/Linux) branché sur le
	tunnel local. Une ressource de protocole ssh s'ouvre dans la console.
	Deep-link: ajouter &protocol=ssh et éventuellement &ssh-user=<login>.

Options TLS:
	--insecure   Ignore la validation TLS (certificat auto-signé, lab uniquement)
	--allow-http Autorise HTTP non chiffré (lab uniquement)
	EF_INSECURE_TLS=1  Active aussi le mode insecure en interactif
	EF_ALLOW_INSECURE_HTTP=1  Autorise HTTP non chiffré en interactif/lab

Options multi-tunnel (commande connect):
	--tunnel <resource_id>:<local_port>   Répéter l'option pour plusieurs tunnels
	--manage                              Mode gestion à chaud (add/remove/list/quit)
	--tui                                 Tableau live state/TX/RX
	--log-json                            Logs structurés JSON`)
}

func parseTunnelSpecs(rawSpecs []string) ([]TunnelSpec, error) {
	if len(rawSpecs) == 0 {
		return nil, nil
	}

	seen := make(map[int]struct{})
	var specs []TunnelSpec
	for _, item := range rawSpecs {
		parts := strings.Split(strings.TrimSpace(item), ":")
		if len(parts) != 2 {
			return nil, fmt.Errorf("format tunnel invalide '%s' (attendu: resource_id:local_port)", item)
		}

		resourceID, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil || resourceID <= 0 {
			return nil, fmt.Errorf("resource_id invalide dans '%s'", item)
		}
		localPort, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil || localPort < 1 || localPort > 65535 {
			return nil, fmt.Errorf("local_port invalide dans '%s'", item)
		}
		if _, exists := seen[localPort]; exists {
			return nil, fmt.Errorf("port local dupliqué: %d", localPort)
		}
		seen[localPort] = struct{}{}
		specs = append(specs, TunnelSpec{ResourceID: resourceID, LocalPort: localPort})
	}
	return specs, nil
}

func cmdLogin(args []string) {
	fs := flag.NewFlagSet("login", flag.ExitOnError)
	server := fs.String("server", "", "Backend URL (ex: http://bastion:8080)")
	user := fs.String("user", "", "Nom d'utilisateur")
	password := fs.String("password", "", "Mot de passe (prefer EF_PASSWORD env var)")
	insecure := fs.Bool("insecure", false, "Ignorer la validation TLS (certificat auto-signé)")
	allowHTTP := fs.Bool("allow-http", false, "Autoriser HTTP non chiffré (lab seulement)")
	fs.Parse(args)

	// Allow password from env var for security (avoids ps aux leak)
	if *password == "" {
		*password = os.Getenv("EF_PASSWORD")
	}

	if *server == "" || *user == "" || *password == "" {
		fmt.Fprintln(os.Stderr, "Erreur: --server, --user et --password sont requis")
		fmt.Fprintln(os.Stderr, "Astuce: vous pouvez passer le mot de passe via EF_PASSWORD")
		fs.Usage()
		os.Exit(1)
	}
	allowInsecureHTTP := *allowHTTP || envBool("EF_ALLOW_INSECURE_HTTP")
	if err := enforceTransportSecurity(strings.TrimRight(*server, "/"), *insecure, allowInsecureHTTP); err != nil {
		log.Fatalf("Échec politique transport: %v", err)
	}

	warnIfInsecure(*server)
	if *insecure {
		warnTLSBypass()
	}

	stdin := bufio.NewReader(os.Stdin)
	token, role, err := signIn(strings.TrimRight(*server, "/"), *user, *password, *insecure, func(refused bool) (string, error) {
		if refused {
			fmt.Println("  Code refusé : attendez le suivant.")
		}
		fmt.Printf("  %s: ", codeLabel)
		return stdin.ReadString('\n')
	})
	if errors.Is(err, errNoCode) {
		err = fmt.Errorf("%w. Pour un script, donnez le code dans EF_TOTP_CODE", err)
	}
	if err != nil {
		log.Fatalf("Échec de connexion: %v", err)
	}

	maskedToken := token
	if len(token) > 12 {
		maskedToken = token[:12] + "..."
	}

	fmt.Println("✓ Connexion réussie")
	fmt.Printf("  Utilisateur: %s\n", *user)
	fmt.Printf("  Rôle:        %s\n", role)
	fmt.Printf("  Token:       %s\n", maskedToken)
	if *password != "" && os.Getenv("EF_PASSWORD") == "" {
		fmt.Println("  Note sécurité: éviter --password en clair, préférez EF_PASSWORD ou saisie interactive.")
	}

	if location, err := saveTokenSecure(*server, token); err == nil {
		fmt.Printf("  Token sauvegardé : %s\n", location)
	} else {
		fmt.Printf("  Warning: impossible de sauvegarder le token localement: %v\n", err)
	}
}

func cmdLogout(args []string) {
	fs := flag.NewFlagSet("logout", flag.ExitOnError)
	server := fs.String("server", "", "Backend URL dont le token doit être supprimé")
	fs.Parse(args)
	if strings.TrimSpace(*server) == "" {
		fmt.Fprintln(os.Stderr, "Erreur: --server est requis")
		fs.Usage()
		os.Exit(1)
	}
	if err := deleteStoredToken(*server); err != nil {
		log.Fatalf("Échec de la suppression du token : %v", err)
	}
	fmt.Printf("✓ Token supprimé pour %s\n", strings.TrimRight(*server, "/"))
}

func cmdList(args []string) {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	server := fs.String("server", "", "Backend URL")
	token := fs.String("token", "", "Token d'authentification (prefer EF_TOKEN env var)")
	insecure := fs.Bool("insecure", false, "Ignorer la validation TLS (certificat auto-signé)")
	allowHTTP := fs.Bool("allow-http", false, "Autoriser HTTP non chiffré (lab seulement)")
	fs.Parse(args)

	resolvedToken, tokenErr := resolveCLIToken(*server, *token)
	if tokenErr != nil {
		log.Fatalf("Token indisponible : %v", tokenErr)
	}
	*token = resolvedToken

	if *server == "" || *token == "" {
		fmt.Fprintln(os.Stderr, "Erreur: --server et --token sont requis")
		fmt.Fprintln(os.Stderr, "Astuce: EF_TOKEN env var ou ~/.endoriumfort_token")
		fs.Usage()
		os.Exit(1)
	}
	allowInsecureHTTP := *allowHTTP || envBool("EF_ALLOW_INSECURE_HTTP")
	if err := enforceTransportSecurity(strings.TrimRight(*server, "/"), *insecure, allowInsecureHTTP); err != nil {
		log.Fatalf("Échec politique transport: %v", err)
	}

	if *insecure {
		warnTLSBypass()
	}

	resources, err := apiListResources(strings.TrimRight(*server, "/"), *token, *insecure)
	if err != nil {
		log.Fatalf("Échec: %v", err)
	}

	fmt.Printf("Ressources disponibles (%d):\n\n", len(resources))
	fmt.Printf("  %-4s %-25s %-10s %-25s %s\n", "ID", "Nom", "Protocole", "Cible", "Port")
	fmt.Printf("  %-4s %-25s %-10s %-25s %s\n", "──", "─────────────────────────", "──────────", "─────────────────────────", "────")
	for _, r := range resources {
		fmt.Printf("  %-4d %-25s %-10s %-25s %d\n", r.ID, r.Name, r.Protocol, r.Target, r.Port)
	}
}

func cmdConnect(args []string) {
	fs := flag.NewFlagSet("connect", flag.ExitOnError)
	server := fs.String("server", "", "Backend URL")
	token := fs.String("token", "", "Token d'authentification (prefer EF_TOKEN env var)")
	resourceID := fs.Int("resource", 0, "ID de la ressource")
	localPort := fs.Int("local-port", 0, "Port local d'écoute")
	var rawTunnels tunnelFlag
	fs.Var(&rawTunnels, "tunnel", "Tunnel multi-instance au format resource_id:local_port (option répétable)")
	manage := fs.Bool("manage", false, "Activer la gestion à chaud des tunnels (add/remove/list/quit)")
	tui := fs.Bool("tui", false, "Afficher un tableau live des tunnels (state/TX/RX)")
	jsonLogs := fs.Bool("log-json", false, "Activer les logs structurés JSON")
	insecure := fs.Bool("insecure", false, "Ignorer la validation TLS (certificat auto-signé)")
	allowHTTP := fs.Bool("allow-http", false, "Autoriser HTTP non chiffré (lab seulement)")
	fs.Parse(args)

	resolvedToken, tokenErr := resolveCLIToken(*server, *token)
	if tokenErr != nil {
		log.Fatalf("Token indisponible : %v", tokenErr)
	}
	*token = resolvedToken

	tunnelSpecs, specErr := parseTunnelSpecs(rawTunnels)
	if specErr != nil {
		log.Fatalf("Erreur --tunnel: %v", specErr)
	}

	if *server == "" || *token == "" || (len(tunnelSpecs) == 0 && (*resourceID == 0 || *localPort == 0)) {
		fmt.Fprintln(os.Stderr, "Erreur: --server, --token et (--resource+--local-port ou --tunnel) sont requis")
		fmt.Fprintln(os.Stderr, "Astuce: EF_TOKEN env var ou ~/.endoriumfort_token")
		fs.Usage()
		os.Exit(1)
	}
	allowInsecureHTTP := *allowHTTP || envBool("EF_ALLOW_INSECURE_HTTP")
	if err := enforceTransportSecurity(strings.TrimRight(*server, "/"), *insecure, allowInsecureHTTP); err != nil {
		log.Fatalf("Échec politique transport: %v", err)
	}

	var bindings []TunnelBinding
	if len(tunnelSpecs) > 0 {
		bindings = make([]TunnelBinding, 0, len(tunnelSpecs))
		for _, spec := range tunnelSpecs {
			bindings = append(bindings, TunnelBinding{
				Resource: Resource{
					ID:   spec.ResourceID,
					Name: fmt.Sprintf("resource-%d", spec.ResourceID),
				},
				LocalPort: spec.LocalPort,
			})
		}
	} else {
		bindings = []TunnelBinding{{
			Resource: Resource{
				ID:   *resourceID,
				Name: fmt.Sprintf("resource-%d", *resourceID),
			},
			LocalPort: *localPort,
		}}
	}

	if *insecure {
		warnTLSBypass()
	}
	useJSONLogs = *jsonLogs
	startTunnels(strings.TrimRight(*server, "/"), *token, bindings, *insecure, *manage, *tui, false)
}

func cmdOpenLink(args []string) {
	if len(args) == 0 {
		log.Fatal("usage: endoriumfort-agent open-link \"endoriumfort://connect?...\"")
	}

	rawURL := strings.TrimSpace(args[0])
	if !isDeepLinkArg(rawURL) {
		log.Fatalf("URL deep-link invalide: %s", redactURL(rawURL))
	}

	cfg, err := parseDeepLink(rawURL)
	if err != nil {
		log.Fatalf("Erreur deep-link: %v", err)
	}
	runDeepLink(cfg)
}
