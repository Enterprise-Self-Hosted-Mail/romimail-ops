package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/zalando/go-keyring"
)

// Run only against a disposable local RomiMail instance with a fixture operator.
func TestLocalRomiMailConsent(t *testing.T) {
	address := os.Getenv("ROMIMAIL_MCP_TEST_URL")
	if address == "" {
		t.Skip("requires a local RomiMail fixture")
	}
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" || !net.ParseIP(u.Hostname()).IsLoopback() {
		t.Fatal("expected loopback fixture")
	}
	proxy := httptest.NewTLSServer(httputil.NewSingleHostReverseProxy(u))
	defer proxy.Close()
	keyring.MockInit()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("LocalAppData", t.TempDir())
	httpClient := proxy.Client()
	links := make(chan string, 1)
	l := login{origin: proxy.URL, client: httpClient, openBrowser: func(link string) error { links <- link; return nil }}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	a, b := mcp.NewInMemoryTransports()
	ss, err := server(api{base: proxy.URL, client: httpClient, login: &l}).Connect(ctx, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	call := func() *mcp.CallToolResult {
		r, e := cs.CallTool(ctx, &mcp.CallToolParams{Name: "get_delivery_status", Arguments: object{"queue_id": "0"}})
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	result := make(chan *mcp.CallToolResult, 1)
	go func() { result <- call() }()
	var code string
	select {
	case link := <-links:
		u, err := url.Parse(link)
		if err != nil {
			t.Fatal(err)
		}
		code = u.Query().Get("code")
	case <-ctx.Done():
		t.Fatal("no authorization link")
	}
	body, _ := json.Marshal(object{"type": "authDevice", "code": code, "selectedScopes": []string{"romimail.delivery.summary"}, "consent": true, "accountName": os.Getenv("ROMIMAIL_MCP_TEST_USER"), "accountSecret": os.Getenv("ROMIMAIL_MCP_TEST_SECRET")})
	response, err := httpClient.Post(proxy.URL+"/api/auth", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	var approved struct{ Type string }
	err = json.NewDecoder(response.Body).Decode(&approved)
	response.Body.Close()
	if err != nil || approved.Type != "verified" {
		t.Fatal("fixture login failed")
	}
	select {
	case r := <-result:
		if r.IsError {
			t.Fatal("original MCP request failed after approval")
		}
		payload := r.Content[0].(*mcp.TextContent).Text
		if strings.Contains(payload, "recipients") || !strings.Contains(payload, "eventsScanned") {
			t.Fatal("unexpected delivery projection")
		}
	case <-ctx.Done():
		t.Fatal("original request timed out")
	}
	err = l.withStore(ctx, func(s *session) error {
		if s.Scope != "romimail.delivery.summary" {
			t.Fatal("persisted scope differs from selection")
		}
		req, _ := http.NewRequestWithContext(ctx, "GET", proxy.URL+"/api/romimail/alerts/status", nil)
		req.Header.Set("Authorization", "Bearer "+s.Access)
		resp, err := httpClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 403 {
			t.Fatalf("alert query returned %d", resp.StatusCode)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
