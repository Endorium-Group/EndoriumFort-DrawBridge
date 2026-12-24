package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type tunnelTicket struct {
	Ticket            string `json:"ticket"`
	Proof             string `json:"proof"`
	Challenge         string `json:"challenge"`
	SigningKeyID      string `json:"signingKeyId"`
	ServerAttestation string `json:"serverAttestation"`
	SourceIP          string `json:"sourceIp"`
	ExpiresAt         string `json:"expiresAt"`
}

// tunnelCredentialResult is a long-lived, resource-scoped credential the agent
// swaps its short-lived bootstrap token for. Deep-link tokens expire in minutes
// while a tunnel needs a fresh ticket per TCP connection, so without this the
// tunnel would stop accepting connections as soon as the bootstrap token died.
type tunnelCredentialResult struct {
	Credential string `json:"credential"`
	ResourceID int    `json:"resourceId"`
	ExpiresAt  string `json:"expiresAt"`
	TTLSeconds int    `json:"ttlSeconds"`
}

func apiExchangeTunnelCredentialContext(ctx context.Context, serverURL, token string, resourceID int, insecureTLS bool) (tunnelCredentialResult, error) {
	body, _ := json.Marshal(map[string]int{"resourceId": resourceID})
	var result tunnelCredentialResult
	if requestErr := requestAPIJSON(ctx, http.MethodPost, serverURL+"/api/tunnel/credential", token, body, insecureTLS, apiResponseLimit, &result); requestErr != nil {
		return tunnelCredentialResult{}, requestErr
	}
	if strings.TrimSpace(result.Credential) == "" {
		return tunnelCredentialResult{}, fmt.Errorf("credential tunnel manquant")
	}
	return result, nil
}

func apiIssueTunnelTicketContext(ctx context.Context, serverURL, token string, resourceID int, insecureTLS bool) (tunnelTicket, error) {
	return issueTunnelTicket(ctx, serverURL, token, "", resourceID, insecureTLS)
}

// apiIssueTunnelTicketWithCredentialContext mints a ticket using the scoped
// tunnel credential instead of a session token.
func apiIssueTunnelTicketWithCredentialContext(ctx context.Context, serverURL, credential string, resourceID int, insecureTLS bool) (tunnelTicket, error) {
	return issueTunnelTicket(ctx, serverURL, "", credential, resourceID, insecureTLS)
}

func issueTunnelTicket(ctx context.Context, serverURL, token, credential string, resourceID int, insecureTLS bool) (tunnelTicket, error) {
	body, _ := json.Marshal(map[string]int{"resourceId": resourceID})
	var result tunnelTicket
	if requestErr := requestAPIJSONAuth(ctx, http.MethodPost, serverURL+"/api/tunnel/ticket", token, credential, body, insecureTLS, apiResponseLimit, &result); requestErr != nil {
		return tunnelTicket{}, requestErr
	}
	if strings.TrimSpace(result.Ticket) == "" {
		return tunnelTicket{}, fmt.Errorf("ticket tunnel manquant")
	}
	if strings.TrimSpace(result.Proof) == "" {
		return tunnelTicket{}, fmt.Errorf("preuve tunnel manquante")
	}
	if strings.TrimSpace(result.Challenge) == "" {
		return tunnelTicket{}, fmt.Errorf("challenge tunnel manquant")
	}
	if strings.TrimSpace(result.SigningKeyID) == "" {
		return tunnelTicket{}, fmt.Errorf("signingKeyId tunnel manquant")
	}
	if strings.TrimSpace(result.ServerAttestation) == "" {
		return tunnelTicket{}, fmt.Errorf("serverAttestation tunnel manquant")
	}
	if strings.TrimSpace(result.SourceIP) == "" {
		return tunnelTicket{}, fmt.Errorf("sourceIp tunnel manquant")
	}

	return result, nil
}

func cryptoRandomHex(size int) (string, error) {
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func buildTunnelSignature(proof, ticket string, resourceID int, sourceIP, userAgent, challenge, signingKeyID, serverAttestation, timestamp, nonce string) string {
	payload := fmt.Sprintf("ws_tunnel_v1|%s|%d|%s|%s|%s|%s|%s|%s|%s",
		ticket, resourceID, sourceIP, userAgent, challenge, signingKeyID, serverAttestation, timestamp, nonce)
	mac := hmac.New(sha256.New, []byte(proof))
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}
