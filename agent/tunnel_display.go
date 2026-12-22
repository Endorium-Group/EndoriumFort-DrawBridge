package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

func renderStatsTable(items []tunnelSnapshot) {
	fmt.Print("\033[2J\033[H")
	fmt.Println("EndoriumFort Agent - Tunnels")
	fmt.Println("resource  local          state     conns  tx(bytes)   rx(bytes)   last_error")
	fmt.Println("--------  -------------  --------  -----  ----------  ----------  ----------")
	if len(items) == 0 {
		fmt.Println("(aucun tunnel actif)")
		return
	}
	for _, it := range items {
		errText := truncStr(it.LastError, 40)
		fmt.Printf("%-8d  127.0.0.1:%-6d %-8s  %-5d  %-10d  %-10d  %s\n",
			it.ResourceID, it.LocalPort, it.State, it.ActiveConns, it.TxBytes, it.RxBytes, errText)
	}
}

func runTUI(manager *TunnelManager, quit <-chan struct{}) {
	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			renderStatsTable(manager.StatsSnapshot())
			fmt.Println()
			fmt.Println("Ctrl+C pour arrêter")
		case <-quit:
			return
		}
	}
}

func runManageLoop(manager *TunnelManager, input io.Reader, requestStop context.CancelFunc) {
	defer requestStop()
	reader := bufio.NewReader(input)
	fmt.Println("Mode manage actif: add <resource:port> | remove <port> | list | stats | quit")
	for {
		fmt.Print("agent> ")
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		switch strings.ToLower(fields[0]) {
		case "add":
			if len(fields) != 2 {
				fmt.Println("usage: add <resource_id>:<local_port>")
				continue
			}
			specs, err := parseTunnelSpecs([]string{fields[1]})
			if err != nil || len(specs) != 1 {
				fmt.Printf("erreur: %v\n", err)
				continue
			}
			binding := TunnelBinding{
				Resource:  Resource{ID: specs[0].ResourceID, Name: fmt.Sprintf("resource-%d", specs[0].ResourceID)},
				LocalPort: specs[0].LocalPort,
			}
			if err := manager.Start(binding); err != nil {
				fmt.Printf("erreur: %v\n", err)
				continue
			}
			fmt.Printf("ok: tunnel ajouté resource=%d port=%d\n", specs[0].ResourceID, specs[0].LocalPort)
		case "remove", "rm":
			if len(fields) != 2 {
				fmt.Println("usage: remove <local_port>")
				continue
			}
			port, err := strconv.Atoi(fields[1])
			if err != nil || port < 1 || port > 65535 {
				fmt.Println("erreur: port invalide")
				continue
			}
			if err := manager.Stop(port); err != nil {
				fmt.Printf("erreur: %v\n", err)
				continue
			}
			fmt.Printf("ok: tunnel arrêté port=%d\n", port)
		case "list", "ls", "stats":
			items := manager.StatsSnapshot()
			if len(items) == 0 {
				fmt.Println("aucun tunnel actif")
				continue
			}
			fmt.Println("tunnels actifs:")
			for _, it := range items {
				fmt.Printf("- resource=%d local=127.0.0.1:%d state=%s conns=%d tx=%d rx=%d\n",
					it.ResourceID, it.LocalPort, it.State, it.ActiveConns, it.TxBytes, it.RxBytes)
			}
		case "quit", "exit":
			return
		case "help":
			fmt.Println("commandes: add <resource:port> | remove <port> | list | stats | quit")
		default:
			fmt.Println("commande inconnue. tapez 'help'.")
		}
	}
}

func truncStr(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max-3] + "..."
}
