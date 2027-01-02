package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type apiTestCall struct {
	name  string
	path  string
	valid string
	call  func(context.Context, string, bool) error
}

func apiTestCalls() []apiTestCall {
	return []apiTestCall{
		{"health", "/api/health", `{"version":"1"}`, func(ctx context.Context, url string, insecure bool) error {
			_, err := apiHealth(ctx, url, insecure)
			return err
		}},
		{"login", "/api/auth/login", `{"token":"fake-token","role":"user"}`, func(ctx context.Context, url string, insecure bool) error {
			_, _, err := apiLoginContext(ctx, url, "user", "fake-password", "", insecure)
			return err
		}},
		{"resources", "/api/resources", `{"items":[]}`, func(ctx context.Context, url string, insecure bool) error {
			_, err := apiListResourcesContext(ctx, url, "fake-token", insecure)
			return err
		}},
		{"ticket", "/api/tunnel/ticket", `{"ticket":"ticket","proof":"proof","challenge":"challenge","signingKeyId":"key","serverAttestation":"attestation","sourceIp":"127.0.0.1"}`, func(ctx context.Context, url string, insecure bool) error {
			_, err := apiIssueTunnelTicketContext(ctx, url, "fake-token", 1, insecure)
			return err
		}},
	}
}

func TestAPIResponseValidation(t *testing.T) {
	for _, api := range apiTestCalls() {
		for _, scenario := range []string{"valid", "invalid-json", "trailing-json", "null", "oversized", "http-error", "oversized-error"} {
			t.Run(api.name+"/"+scenario, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != api.path {
						t.Errorf("unexpected path: %s", r.URL.Path)
					}
					switch scenario {
					case "valid":
						fmt.Fprint(w, api.valid)
					case "invalid-json":
						fmt.Fprint(w, "{")
					case "trailing-json":
						fmt.Fprint(w, api.valid+`{}`)
					case "null":
						fmt.Fprint(w, "null")
					case "oversized":
						limit := apiResponseLimit
						if api.name == "resources" {
							limit = apiResourcesLimit
						}
						// A valid JSON prefix followed by excess whitespace must also be bounded.
						fmt.Fprint(w, api.valid+strings.Repeat(" ", int(limit)))
					case "http-error":
						w.WriteHeader(401)
						fmt.Fprint(w, `{"error":"expired"}`)
					case "oversized-error":
						w.WriteHeader(503)
						fmt.Fprint(w, strings.Repeat("x", int(apiErrorLimit+1)))
					}
				}))
				defer server.Close()
				err := api.call(context.Background(), server.URL, false)
				if scenario == "valid" {
					if err != nil {
						t.Fatal(err)
					}
					return
				}
				if err == nil {
					t.Fatal("invalid response accepted")
				}
				if strings.HasPrefix(scenario, "oversized") && !strings.Contains(err.Error(), "trop volumineuse") {
					t.Fatalf("missing size error: %v", err)
				}
				if scenario == "http-error" && !strings.Contains(err.Error(), "HTTP 401") {
					t.Fatalf("lost status: %v", err)
				}
			})
		}
	}
}

func TestAPICancellationDuringHeadersAndBody(t *testing.T) {
	for _, api := range apiTestCalls() {
		for _, insecure := range []bool{false, true} {
			for _, body := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/insecure=%v/body=%v", api.name, insecure, body), func(t *testing.T) {
					reached := make(chan struct{})
					release := make(chan struct{})
					server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						io.Copy(io.Discard, r.Body)
						r.Body.Close()
						if body {
							w.WriteHeader(200)
							fmt.Fprint(w, `{"`)
							w.(http.Flusher).Flush()
						}
						close(reached)
						select {
						case <-r.Context().Done():
						case <-release:
						}
					}))
					defer server.Close()
					defer close(release)
					original := http.DefaultClient
					http.DefaultClient = server.Client()
					defer func() { http.DefaultClient = original }()
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					finished := make(chan error, 1)
					go func() { finished <- api.call(ctx, server.URL, insecure) }()
					select {
					case <-reached:
					case <-time.After(3 * time.Second):
						t.Fatal("request never reached server")
					}
					cancel()
					select {
					case err := <-finished:
						if !errors.Is(err, context.Canceled) {
							t.Fatalf("cancellation lost: %v", err)
						}
					case <-time.After(time.Second):
						t.Fatal("request ignored cancellation")
					}
				})
			}
		}
	}
}

func TestAPIContextDeadline(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		fmt.Fprint(w, `{"version":`)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err := apiHealth(ctx, server.URL, false)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline lost: %v", err)
	}
}

func TestAPIClientsHaveBoundedTimeoutAndSharedTransport(t *testing.T) {
	for _, insecure := range []bool{false, true} {
		first, second := httpClient(insecure), httpClient(insecure)
		if first.Timeout <= 0 || first.Timeout > 30*time.Second {
			t.Fatal("unbounded request timeout")
		}
		if first.Transport != second.Transport {
			t.Fatal("transport not reused")
		}
	}
}

func TestAPIMalformedRequestURL(t *testing.T) {
	for _, api := range apiTestCalls() {
		if err := api.call(context.Background(), "://invalid", false); err == nil {
			t.Fatalf("%s accepted invalid URL", api.name)
		}
	}
}
