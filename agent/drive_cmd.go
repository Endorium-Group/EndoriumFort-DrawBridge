package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

type driveOptions struct {
	server     string
	token      string
	resourceID int
	localPort  int
	letter     string
	noMount    bool
	insecure   bool
}

func cmdDrive(args []string) {
	fs := flag.NewFlagSet("drive", flag.ExitOnError)
	server := fs.String("server", "", "Backend URL")
	token := fs.String("token", "", "Token d'authentification (prefer EF_TOKEN env var)")
	resourceID := fs.Int("resource", 0, "ID de la ressource lecteur (fileshare)")
	localPort := fs.Int("local-port", 0, "Port local du lecteur (0 = automatique)")
	letter := fs.String("letter", "", "Lettre de lecteur Windows (vide = première libre)")
	noMount := fs.Bool("no-mount", false, "Ne pas monter : afficher seulement l'adresse WebDAV locale")
	insecure := fs.Bool("insecure", false, "Ignorer la validation TLS (certificat auto-signé)")
	allowHTTP := fs.Bool("allow-http", false, "Autoriser HTTP non chiffré (lab seulement)")
	fs.Parse(args)

	resolvedToken, err := resolveCLIToken(*server, *token)
	if err != nil {
		log.Fatalf("Token indisponible : %v", err)
	}
	if *server == "" || resolvedToken == "" || *resourceID <= 0 {
		fmt.Fprintln(os.Stderr, "Erreur: --server, --token et --resource sont requis")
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
	if err := runDrive(driveOptions{
		server: strings.TrimRight(*server, "/"), token: resolvedToken, resourceID: *resourceID,
		localPort: *localPort, letter: *letter, noMount: *noMount, insecure: *insecure,
	}); err != nil {
		log.Fatalf("Lecteur : %v", err)
	}
}

// runDrive mounts a drive and keeps it until interrupted or until the
// bastion ends the session.
func runDrive(opts driveOptions) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	resources, err := apiListResourcesContext(ctx, opts.server, opts.token, opts.insecure)
	if err != nil {
		return fmt.Errorf("liste des ressources : %w", err)
	}
	var resource *Resource
	for i := range resources {
		if resources[i].ID == opts.resourceID {
			resource = &resources[i]
		}
	}
	if resource == nil {
		return fmt.Errorf("ressource %d introuvable ou non attribuée", opts.resourceID)
	}

	client := &driveClient{server: opts.server, token: opts.token, insecure: opts.insecure, resource: *resource}
	if err := client.open(ctx); err != nil {
		return err
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		client.close(closeCtx)
	}()

	listener, err := loopbackListener(opts.localPort)
	if err != nil {
		return fmt.Errorf("port local : %w", err)
	}
	addr := listener.Addr().String()
	handler, err := client.proxy(addr)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(listener) }()
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	localURL := client.localURL(addr)
	fmt.Printf("✓ Lecteur « %s » servi sur %s\n", resource.Name, localURL)
	if !opts.noMount {
		unmount, location, err := mountDrive(localURL, resource.Name, opts.letter)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Montage automatique impossible : %v\n", err)
		} else {
			defer unmount()
			fmt.Printf("✓ Monté : %s\n", location)
		}
	}
	fmt.Println("  Ctrl+C pour déconnecter le lecteur.")

	err = client.keepAlive(ctx, func(format string, args ...any) { log.Printf(format, args...) })
	if errors.Is(err, errDriveEnded) {
		fmt.Fprintf(os.Stderr, "Le lecteur est déconnecté : %v\n", err)
		return nil
	}
	fmt.Println("Déconnexion du lecteur…")
	return err
}
