package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/term"
)

// Config holds user-tunable agent settings persisted to a JSON file. Missing
// fields fall back to defaults, so an old or partial file keeps working.
type Config struct {
	AutoCloseEnabled                bool   `json:"autoclose_enabled"`
	AutoCloseGraceSeconds           int    `json:"autoclose_grace_seconds"`
	AutoCloseIdleTimeoutSeconds     int    `json:"autoclose_idle_timeout_seconds"`
	AutoCloseReconnectWindowSeconds int    `json:"autoclose_reconnect_window_seconds"`
	ConnectionRetryAttempts         int    `json:"connection_retry_attempts"`
	RDPCertPolicy                   string `json:"rdp_cert_policy"`
	RDPClipboard                    bool   `json:"rdp_clipboard"`
	RDPDynamicResolution            bool   `json:"rdp_dynamic_resolution"`
	RDPDrives                       string `json:"rdp_drives"`
	DeepLinkConfirm                 bool   `json:"deeplink_confirm"`
	// Servers accepted from a link once (normalized URLs, END-179).
	DeepLinkTrustedServers []string `json:"deeplink_trusted_servers,omitempty"`
	ServerTLSPin           string   `json:"server_tls_pin"`
}

var (
	rdpCertPolicies = []string{"ignore", "tofu", "strict"}
	// No "always": sharing the files of this computer takes a yes each time.
	rdpDrivesChoices = []string{"ask", "never"}
)

func defaultConfig() Config {
	return Config{
		AutoCloseEnabled:                true,
		AutoCloseGraceSeconds:           3,
		AutoCloseIdleTimeoutSeconds:     30,
		AutoCloseReconnectWindowSeconds: 60,
		ConnectionRetryAttempts:         4,
		RDPCertPolicy:                   "ignore",
		RDPClipboard:                    true,
		RDPDynamicResolution:            true,
		RDPDrives:                       "ask",
		DeepLinkConfirm:                 true,
	}
}

// configFilePath returns the config file location (override with EF_CONFIG).
func configFilePath() string {
	if p := strings.TrimSpace(os.Getenv("EF_CONFIG")); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".endoriumfort_config.json")
}

// clamp fixes out-of-range values (e.g. from a hand-edited file) to safe ones.
func (c *Config) clamp() {
	d := defaultConfig()
	if c.AutoCloseGraceSeconds < 0 {
		c.AutoCloseGraceSeconds = d.AutoCloseGraceSeconds
	}
	if c.AutoCloseIdleTimeoutSeconds < 1 {
		c.AutoCloseIdleTimeoutSeconds = d.AutoCloseIdleTimeoutSeconds
	}
	if c.AutoCloseReconnectWindowSeconds < 0 {
		c.AutoCloseReconnectWindowSeconds = d.AutoCloseReconnectWindowSeconds
	}
	if c.ConnectionRetryAttempts < 1 || c.ConnectionRetryAttempts > 10 {
		c.ConnectionRetryAttempts = d.ConnectionRetryAttempts
	}
	if !containsString(rdpCertPolicies, c.RDPCertPolicy) {
		c.RDPCertPolicy = d.RDPCertPolicy
	}
	if !containsString(rdpDrivesChoices, c.RDPDrives) {
		c.RDPDrives = d.RDPDrives
	}
	c.DeepLinkTrustedServers = normalizeServerList(c.DeepLinkTrustedServers)
	// Drop an unparseable pin rather than break every connection.
	if c.ServerTLSPin != "" && validateTLSPins(c.ServerTLSPin) != nil {
		c.ServerTLSPin = ""
	}
}

// validateTLSPins checks a comma-separated list of base64 SHA-256 SPKI pins.
func validateTLSPins(v string) error {
	pins := parsePins(v)
	if len(pins) == 0 {
		return fmt.Errorf("aucun pin fourni")
	}
	for _, p := range pins {
		b, err := base64.StdEncoding.DecodeString(p)
		if err != nil || len(b) != sha256.Size {
			return fmt.Errorf("pin invalide '%s' (base64 d'un SHA-256 sur 32 octets attendu)", p)
		}
	}
	return nil
}

// normalizeServerList normalizes server URLs, dropping invalid ones and duplicates.
func normalizeServerList(list []string) []string {
	var out []string
	for _, s := range list {
		if n, err := normalizeServerURL(s); err == nil && !containsString(out, n) {
			out = append(out, n)
		}
	}
	return out
}

func setTrustedServers(c *Config, v string) error {
	var list []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		n, err := normalizeServerURL(s)
		if err != nil {
			return fmt.Errorf("%s : %w", s, err)
		}
		list = append(list, n)
	}
	c.DeepLinkTrustedServers = normalizeServerList(list)
	return nil
}

func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// loadConfig merges the config file over the defaults. A missing file yields the
// defaults with no error; a present-but-invalid file returns the defaults plus
// the error so callers can surface it.
func loadConfig() (Config, error) {
	cfg := defaultConfig()
	path := configFilePath()
	if path == "" {
		return cfg, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return defaultConfig(), fmt.Errorf("lecture de la config : %w", err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return defaultConfig(), fmt.Errorf("config invalide (%s) : %w", path, err)
	}
	cfg.clamp()
	return cfg, nil
}

// loadRuntimeConfig returns the effective config for tunnel launches, falling
// back to defaults (and logging) if the file is unreadable.
func loadRuntimeConfig() Config {
	cfg, err := loadConfig()
	if err != nil {
		logEvent("warn", "config.load.failed", map[string]interface{}{"error": err.Error()})
		return defaultConfig()
	}
	return cfg
}

func saveConfig(cfg Config) error {
	path := configFilePath()
	if path == "" {
		return fmt.Errorf("impossible de déterminer le dossier personnel")
	}
	cfg.clamp()
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(path), ".endoriumfort-config-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

type settingKey struct {
	name string
	desc string
	get  func(Config) string
	set  func(*Config, string) error
}

func parseBoolSetting(dst *bool, v string) error {
	b, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		return fmt.Errorf("valeur booléenne invalide '%s' (true/false)", v)
	}
	*dst = b
	return nil
}

func parseIntSetting(dst *int, v string, min, max int) error {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return fmt.Errorf("valeur entière invalide '%s'", v)
	}
	if n < min || n > max {
		return fmt.Errorf("valeur %d hors bornes [%d, %d]", n, min, max)
	}
	*dst = n
	return nil
}

func parseEnumSetting(dst *string, v string, allowed []string) error {
	val := strings.ToLower(strings.TrimSpace(v))
	if !containsString(allowed, val) {
		return fmt.Errorf("valeur '%s' invalide (attendu: %s)", v, strings.Join(allowed, ", "))
	}
	*dst = val
	return nil
}

func settingKeys() []settingKey {
	return []settingKey{
		{
			name: "autoclose.enabled",
			desc: "Fermeture auto des deep-links quand la connexion est perdue (true/false)",
			get:  func(c Config) string { return strconv.FormatBool(c.AutoCloseEnabled) },
			set:  func(c *Config, v string) error { return parseBoolSetting(&c.AutoCloseEnabled, v) },
		},
		{
			name: "autoclose.grace-seconds",
			desc: "Délai avant fermeture après une sortie propre (secondes, >= 0)",
			get:  func(c Config) string { return strconv.Itoa(c.AutoCloseGraceSeconds) },
			set:  func(c *Config, v string) error { return parseIntSetting(&c.AutoCloseGraceSeconds, v, 0, 3600) },
		},
		{
			name: "autoclose.idle-timeout-seconds",
			desc: "Fermeture si aucune connexion n'est établie (secondes, >= 1)",
			get:  func(c Config) string { return strconv.Itoa(c.AutoCloseIdleTimeoutSeconds) },
			set:  func(c *Config, v string) error { return parseIntSetting(&c.AutoCloseIdleTimeoutSeconds, v, 1, 86400) },
		},
		{
			name: "autoclose.reconnect-window-seconds",
			desc: "Durée pendant laquelle le tunnel reste ouvert après une coupure backend (secondes, >= 0)",
			get:  func(c Config) string { return strconv.Itoa(c.AutoCloseReconnectWindowSeconds) },
			set: func(c *Config, v string) error {
				return parseIntSetting(&c.AutoCloseReconnectWindowSeconds, v, 0, 86400)
			},
		},
		{
			name: "connection.retry-attempts",
			desc: "Tentatives de connexion au backend par connexion (1 à 10)",
			get:  func(c Config) string { return strconv.Itoa(c.ConnectionRetryAttempts) },
			set:  func(c *Config, v string) error { return parseIntSetting(&c.ConnectionRetryAttempts, v, 1, 10) },
		},
		{
			name: "rdp.cert-policy",
			desc: "Vérification du certificat RDP sur le tunnel (ignore/tofu/strict)",
			get:  func(c Config) string { return c.RDPCertPolicy },
			set:  func(c *Config, v string) error { return parseEnumSetting(&c.RDPCertPolicy, v, rdpCertPolicies) },
		},
		{
			name: "rdp.clipboard",
			desc: "Redirection du presse-papier en RDP (true/false)",
			get:  func(c Config) string { return strconv.FormatBool(c.RDPClipboard) },
			set:  func(c *Config, v string) error { return parseBoolSetting(&c.RDPClipboard, v) },
		},
		{
			name: "rdp.dynamic-resolution",
			desc: "Résolution dynamique en RDP (true/false)",
			get:  func(c Config) string { return strconv.FormatBool(c.RDPDynamicResolution) },
			set:  func(c *Config, v string) error { return parseBoolSetting(&c.RDPDynamicResolution, v) },
		},
		{
			name: "rdp.drives",
			desc: "Partage des fichiers de ce poste demandé par une ressource RDP (ask/never)",
			get:  func(c Config) string { return c.RDPDrives },
			set:  func(c *Config, v string) error { return parseEnumSetting(&c.RDPDrives, v, rdpDrivesChoices) },
		},
		{
			name: "deeplink.confirm",
			desc: "Demander confirmation avant d'ouvrir un lien endoriumfort:// (true/false)",
			get:  func(c Config) string { return strconv.FormatBool(c.DeepLinkConfirm) },
			set:  func(c *Config, v string) error { return parseBoolSetting(&c.DeepLinkConfirm, v) },
		},
		{
			name: "deeplink.trusted-servers",
			desc: "Serveurs acceptés depuis un lien, séparés par des virgules (vide = aucun). Un serveur absent est toujours confirmé",
			get:  func(c Config) string { return strings.Join(c.DeepLinkTrustedServers, ",") },
			set:  setTrustedServers,
		},
		{
			name: "server.tls-pin",
			desc: "Épinglage du certificat serveur : pin(s) SPKI base64 SHA-256, séparés par des virgules (vide = désactivé). Voir 'pin <server>'",
			get:  func(c Config) string { return c.ServerTLSPin },
			set:  setTLSPin,
		},
	}
}

func setTLSPin(c *Config, v string) error {
	v = strings.TrimSpace(v)
	if v == "" {
		c.ServerTLSPin = ""
		return nil
	}
	if err := validateTLSPins(v); err != nil {
		return err
	}
	c.ServerTLSPin = v
	return nil
}

func findSettingKey(name string) (settingKey, bool) {
	for _, k := range settingKeys() {
		if k.name == name {
			return k, true
		}
	}
	return settingKey{}, false
}

func settingsUsage() {
	fmt.Println(`endoriumfort-agent settings - Gérer la configuration locale

Usage:
  settings                      Afficher toutes les variables et leur valeur
  settings get <clé>            Afficher une variable
  settings set <clé> <valeur>   Modifier une variable (ou: set <clé>=<valeur>)
  settings reset                Restaurer les valeurs par défaut
  settings path                 Afficher le chemin du fichier de config`)
}

func printAllSettings() {
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "  ⚠ %v (valeurs par défaut affichées)\n\n", err)
	}
	fmt.Printf("Fichier: %s\n\n", configFilePath())
	keys := settingKeys()
	sort.Slice(keys, func(i, j int) bool { return keys[i].name < keys[j].name })
	width := 0
	for _, k := range keys {
		if len(k.name) > width {
			width = len(k.name)
		}
	}
	for _, k := range keys {
		fmt.Printf("  %-*s = %-8s  %s\n", width, k.name, k.get(cfg), k.desc)
	}
}

// runSettingsInteractive is a keyboard-driven editor shown when `settings` is
// run with no arguments on a terminal. It falls back to a plain listing when
// stdin is not a TTY (scripts, pipes).
func runSettingsInteractive() {
	if !term.IsTerminal(int(syscall.Stdin)) {
		printAllSettings()
		return
	}

	reader := bufio.NewReader(os.Stdin)
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "  ⚠ %v (démarrage sur les valeurs par défaut)\n", err)
		cfg = defaultConfig()
	}
	keys := settingKeys()
	sort.Slice(keys, func(i, j int) bool { return keys[i].name < keys[j].name })
	modified := false

	for {
		fmt.Print("\033[2J\033[H")
		fmt.Println("  EndoriumFort Agent — Configuration")
		fmt.Printf("  Fichier: %s\n\n", configFilePath())
		for i, k := range keys {
			fmt.Printf("   %d) %-34s = %s\n", i+1, k.name, k.get(cfg))
		}
		fmt.Println()
		status := ""
		if modified {
			status = "  ● modifications non enregistrées"
		}
		fmt.Printf("  [1-%d] modifier · s=enregistrer · r=défauts · q=quitter%s\n", len(keys), status)

		choice := strings.ToLower(prompt(reader, "Choix"))
		switch choice {
		case "q", "quit", "exit", "":
			if modified && strings.ToLower(promptWithDefault(reader, "Quitter sans enregistrer ? (o/N)", "N")) != "o" {
				continue
			}
			fmt.Println("  Annulé.")
			return
		case "s", "save":
			if err := saveConfig(cfg); err != nil {
				fmt.Printf("  ✗ Échec: %v\n", err)
				_ = prompt(reader, "Entrée pour continuer")
				continue
			}
			fmt.Println("  ✓ Configuration enregistrée.")
			return
		case "r", "reset":
			cfg = defaultConfig()
			modified = true
		default:
			n, convErr := strconv.Atoi(choice)
			if convErr != nil || n < 1 || n > len(keys) {
				continue
			}
			k := keys[n-1]
			fmt.Printf("\n  %s\n  %s\n", k.name, k.desc)
			newVal := promptWithDefault(reader, "Nouvelle valeur", k.get(cfg))
			if err := k.set(&cfg, newVal); err != nil {
				fmt.Printf("  ✗ %v\n", err)
				_ = prompt(reader, "Entrée pour continuer")
				continue
			}
			modified = true
		}
	}
}

func cmdSettings(args []string) {
	if len(args) == 0 {
		runSettingsInteractive()
		return
	}

	switch strings.ToLower(args[0]) {
	case "list":
		printAllSettings()
	case "path":
		fmt.Println(configFilePath())
	case "help", "-h", "--help":
		settingsUsage()
	case "reset":
		if err := saveConfig(defaultConfig()); err != nil {
			log.Fatalf("Échec de la réinitialisation : %v", err)
		}
		fmt.Println("✓ Configuration réinitialisée aux valeurs par défaut.")
	case "get":
		if len(args) != 2 {
			log.Fatal("usage: settings get <clé>")
		}
		key, ok := findSettingKey(args[1])
		if !ok {
			log.Fatalf("clé inconnue : %s", args[1])
		}
		cfg, _ := loadConfig()
		fmt.Println(key.get(cfg))
	case "set":
		name, value, err := parseSetArgs(args[1:])
		if err != nil {
			log.Fatalf("%v", err)
		}
		key, ok := findSettingKey(name)
		if !ok {
			log.Fatalf("clé inconnue : %s", name)
		}
		cfg, loadErr := loadConfig()
		if loadErr != nil {
			// Start from defaults rather than propagate a broken file.
			cfg = defaultConfig()
		}
		if err := key.set(&cfg, value); err != nil {
			log.Fatalf("valeur invalide pour %s : %v", name, err)
		}
		if err := saveConfig(cfg); err != nil {
			log.Fatalf("Échec de l'enregistrement : %v", err)
		}
		fmt.Printf("✓ %s = %s\n", name, key.get(cfg))
	default:
		fmt.Fprintf(os.Stderr, "Sous-commande settings inconnue : %s\n\n", args[0])
		settingsUsage()
		os.Exit(1)
	}
}

// parseSetArgs accepts either "<key> <value>" or "<key>=<value>".
func parseSetArgs(args []string) (string, string, error) {
	switch len(args) {
	case 1:
		parts := strings.SplitN(args[0], "=", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" {
			return "", "", fmt.Errorf("usage: settings set <clé> <valeur> (ou <clé>=<valeur>)")
		}
		return strings.TrimSpace(parts[0]), parts[1], nil
	case 2:
		return strings.TrimSpace(args[0]), args[1], nil
	default:
		return "", "", fmt.Errorf("usage: settings set <clé> <valeur>")
	}
}
