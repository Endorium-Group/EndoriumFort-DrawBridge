package main

import (
	"encoding/json"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var useJSONLogs bool

func defaultLogDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Logs", "EndoriumFortAgent")
	case "windows":
		appData := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
		if appData != "" {
			return filepath.Join(appData, "EndoriumFortAgent", "Logs")
		}
	}
	return filepath.Join(home, ".endoriumfort", "logs")
}

func setupFileLogging() {
	logDir := defaultLogDir()
	if logDir == "" {
		return
	}
	// The logs name servers, resources and local ports: only this user reads
	// them (also for a folder or file created by an older version).
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		log.Printf("warning: impossible de creer le dossier de logs %s: %v", logDir, err)
		return
	}
	logPath := filepath.Join(logDir, "agent.log")
	_ = os.Chmod(logDir, 0o700)
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		log.Printf("warning: impossible d'ouvrir le fichier de log %s: %v", logPath, err)
		return
	}
	_ = logFile.Chmod(0o600)
	log.SetOutput(io.MultiWriter(os.Stderr, logFile))
	log.Printf("logging.initialized path=%s version=%s", logPath, version)
}

func logEvent(level, event string, fields map[string]interface{}) {
	if fields == nil {
		fields = map[string]interface{}{}
	}
	fields["level"] = level
	fields["event"] = event
	fields["ts"] = time.Now().UTC().Format(time.RFC3339)
	if useJSONLogs {
		b, _ := json.Marshal(fields)
		log.Println(string(b))
		return
	}
	log.Printf("[%s] %s %+v", strings.ToUpper(level), event, fields)
}

// sensitiveParams are the query parameters never written to a log: deep
// links carry the API token, tunnel URLs their ticket.
var sensitiveParams = map[string]bool{"token": true, "ticket": true, "code": true, "password": true, "secret": true, "credential": true}

// redactURL masks the values of sensitiveParams in a URL or deep link, and
// any user:password in it. Something that does not parse is masked whole.
func redactURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "[URL illisible masquée]"
	}
	if u.User != nil {
		u.User = url.User("***")
	}
	q := u.Query()
	changed := false
	for k := range q {
		if sensitiveParams[strings.ToLower(k)] {
			q.Set(k, "***")
			changed = true
		}
	}
	if changed {
		u.RawQuery = q.Encode()
	}
	return u.String()
}
