package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Identity headers let the server inventory the connected agent (OS, CPU
// architecture and version). They are sent on every API request and on the
// tunnel handshake. They are informational and never part of the signed
// material, so extending them cannot break tunnel signature verification.
const (
	headerAgentOS      = "X-EndoriumFort-Agent-OS"
	headerAgentArch    = "X-EndoriumFort-Agent-Arch"
	headerAgentVersion = "X-EndoriumFort-Agent-Version"
)

const headerTunnelCredential = "X-EndoriumFort-Tunnel-Credential"

func setAgentIdentityHeaders(h http.Header) {
	h.Set(headerAgentOS, runtime.GOOS)
	h.Set(headerAgentArch, runtime.GOARCH)
	h.Set(headerAgentVersion, version)
}

const (
	apiRequestTimeout       = 30 * time.Second
	apiResponseLimit  int64 = 64 << 10
	apiResourcesLimit int64 = 8 << 20
	apiErrorLimit     int64 = 4 << 10
)

// Reuse transports so requests share connection pools, including lab TLS mode.
var apiTransport = newAPITransport(false)
var apiInsecureTransport = newAPITransport(true)

func newAPITransport(insecure bool) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = 10 * time.Second
	transport.ResponseHeaderTimeout = 10 * time.Second
	transport.MaxResponseHeaderBytes = 64 << 10
	transport.TLSClientConfig = pinnedTLSConfig(insecure)
	return transport
}

func httpClient(insecureTLS bool) *http.Client {
	client := *http.DefaultClient
	client.Timeout = apiRequestTimeout
	// Preserve an explicitly supplied transport (e.g. a private CA); otherwise
	// use the shared transport with bounded connection and header waits.
	if insecureTLS {
		client.Transport = apiInsecureTransport
	} else if client.Transport == nil {
		client.Transport = apiTransport
	}
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	return &client
}

func readAPIResponse(body io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("lecture de la réponse : %w", err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("réponse trop volumineuse (limite : %d octets)", limit)
	}
	return data, nil
}

func requestAPIJSON(ctx context.Context, method, endpoint, token string, body []byte, insecureTLS bool, limit int64, result interface{}) error {
	return requestAPIJSONAuth(ctx, method, endpoint, token, "", body, insecureTLS, limit, result)
}

// requestAPIJSONAuth authenticates either with a bearer token or with a
// resource-scoped tunnel credential. The credential is sent in its own header
// because it is not a session token: the backend accepts it only on the
// tunnel-ticket route, for the single resource it was issued for.
func requestAPIJSONAuth(ctx context.Context, method, endpoint, token, credential string, body []byte, insecureTLS bool, limit int64, result interface{}) error {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("requête invalide : %w", err)
	}
	if credential != "" {
		req.Header.Set(headerTunnelCredential, credential)
	} else if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", agentUserAgent())
	setAgentIdentityHeaders(req.Header)
	resp, err := httpClient(insecureTLS).Do(req)
	if err != nil {
		return fmt.Errorf("connexion impossible : %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, err := readAPIResponse(resp.Body, apiErrorLimit)
		if err != nil {
			return fmt.Errorf("HTTP %d : %w", resp.StatusCode, err)
		}
		var failure struct {
			Error string `json:"error"`
		}
		message := strings.TrimSpace(string(data))
		if json.Unmarshal(data, &failure) == nil && failure.Error != "" {
			message = failure.Error
		}
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, message)
	}
	data, err := readAPIResponse(resp.Body, limit)
	if err != nil {
		return cancelledOr(ctx, err)
	}
	// Unmarshal validates the entire bounded body, including trailing data.
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return cancelledOr(ctx, fmt.Errorf("réponse JSON nulle"))
	}
	if err := json.Unmarshal(data, result); err != nil {
		return cancelledOr(ctx, fmt.Errorf("réponse invalide : %w", err))
	}
	return nil
}

// cancelledOr reports the cancellation when the context ended mid-response.
// A server that sees the client go away may still finish its reply, so the
// body can end cleanly but truncated: that is a cancelled request, not an
// invalid answer.
func cancelledOr(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("requête interrompue : %w", ctxErr)
	}
	return err
}

func apiHealth(ctx context.Context, serverURL string, insecureTLS bool) (string, error) {
	var result struct {
		Version string `json:"version"`
	}
	err := requestAPIJSON(ctx, http.MethodGet, serverURL+"/api/health", "", nil, insecureTLS, apiResponseLimit, &result)
	return result.Version, err
}

// apiLogin signs in with the password and, when code is not empty, the code of
// the authenticator app. It returns errCodeWanted when one is missing.
func apiLogin(serverURL, user, password, code string, insecureTLS bool) (string, string, error) {
	return apiLoginContext(context.Background(), serverURL, user, password, code, insecureTLS)
}

func apiLoginContext(ctx context.Context, serverURL, user, password, code string, insecureTLS bool) (string, string, error) {
	fields := map[string]string{"user": user, "password": password}
	if code != "" {
		fields["totpCode"] = code
	}
	body, _ := json.Marshal(fields)
	var result struct {
		Token      string   `json:"token"`
		Role       string   `json:"role"`
		Status     string   `json:"status"`
		MFAMethods []string `json:"mfaMethods"`
		Bootstrap  struct {
			Required bool `json:"required"`
		} `json:"bootstrap"`
	}
	if err := requestAPIJSON(ctx, http.MethodPost, serverURL+"/api/auth/login", "", body, insecureTLS, apiResponseLimit, &result); err != nil {
		// At an IP address or a short name, a server answers this for an account
		// that has a passkey. Some versions do even when a code would be enough.
		if strings.Contains(err.Error(), "WebAuthn requires a valid domain") {
			if code == "" {
				return "", "", errCodeWanted
			}
			return "", "", errCodeOrPasskey
		}
		return "", "", err
	}
	if result.Status == "mfa_required" {
		if slices.Contains(result.MFAMethods, "totp") {
			return "", "", errCodeWanted
		}
		return "", "", errPasskeyOnly
	}
	// Until the account is complete, the token opens nothing else.
	if result.Bootstrap.Required {
		return "", "", errSetupWanted
	}
	if strings.TrimSpace(result.Token) == "" {
		return "", "", fmt.Errorf("token de connexion manquant")
	}
	return result.Token, result.Role, nil
}

func apiListResources(serverURL, token string, insecureTLS bool) ([]Resource, error) {
	return apiListResourcesContext(context.Background(), serverURL, token, insecureTLS)
}

func apiListResourcesContext(ctx context.Context, serverURL, token string, insecureTLS bool) ([]Resource, error) {
	var result struct {
		Items []Resource `json:"items"`
	}
	err := requestAPIJSON(ctx, http.MethodGet, serverURL+"/api/resources", token, nil, insecureTLS, apiResourcesLimit, &result)
	return result.Items, err
}
