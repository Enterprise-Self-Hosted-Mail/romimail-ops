package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"reflect"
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
	result := make(chan *mcp.CallToolResult, 1)
	callErr := make(chan error, 1)
	go func() {
		r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "get_delivery_status", Arguments: object{"queue_id": "0"}})
		if err != nil {
			callErr <- err
			return
		}
		result <- r
	}()
	var code string
	select {
	case link := <-links:
		u, err := url.Parse(link)
		if err != nil {
			t.Fatal(err)
		}
		code = u.Query().Get("code")
		if code == "" {
			t.Fatal("missing device code")
		}
	case err := <-callErr:
		t.Fatal(err)
	case <-result:
		t.Fatal("tool finished before authorization")
	case <-ctx.Done():
		t.Fatal("no authorization link")
	}
	postAuth := func(input object, want string) object {
		t.Helper()
		body, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, proxy.URL+"/api/v1/auth", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		response, err := httpClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var reply apiResponse
		if err := json.NewDecoder(response.Body).Decode(&reply); err != nil || response.StatusCode != http.StatusOK || !reply.succeeded(response.StatusCode) || reply.Data.Result["type"] != want {
			t.Fatalf("fixture expected %s (HTTP %d)", want, response.StatusCode)
		}
		return reply.Data.Result
	}
	const scope = "romimail.delivery.summary"
	challenge := postAuth(object{
		"type": "authDevice", "code": code,
		"accountName": os.Getenv("ROMIMAIL_MCP_TEST_USER"), "accountSecret": os.Getenv("ROMIMAIL_MCP_TEST_SECRET"),
	}, "consentRequired")
	proof, ok := challenge["token"].(string)
	if !ok || proof == "" {
		t.Fatal("missing consent token")
	}
	postAuth(object{
		"type": "authDeviceConsent", "token": proof, "code": code,
		"consent": true, "selectedScopes": []string{scope},
	}, "verified")
	select {
	case err := <-callErr:
		t.Fatal(err)
	case r := <-result:
		if r == nil || r.IsError || len(r.Content) != 1 {
			t.Fatal("original MCP request failed after approval")
		}
		text, ok := r.Content[0].(*mcp.TextContent)
		// Normalize the SDK's json.Number values before comparing the two encodings.
		data, err := json.Marshal(r.StructuredContent)
		var summary, structured object
		if !ok || err != nil || json.Unmarshal([]byte(text.Text), &summary) != nil ||
			json.Unmarshal(data, &structured) != nil || !reflect.DeepEqual(summary, structured) {
			t.Fatal("delivery text and structured content must match")
		}
		// The summary grant adds only state and eventsScanned to the common fields.
		state, hasState := summary["state"].(string)
		scanned, hasCount := summary["eventsScanned"].(float64)
		_, hasTruncated := summary["truncated"].(bool)
		_, hasLimitations := summary["limitations"].([]any)
		if len(summary) != 5 || summary["queueId"] != "0" || !hasState || state == "" ||
			!hasCount || scanned < 0 || scanned != float64(int(scanned)) || !hasTruncated || !hasLimitations {
			t.Fatal("unexpected delivery summary projection")
		}
	case <-ctx.Done():
		t.Fatal("original request timed out")
	}
	err = l.withStore(ctx, func(s *session) error {
		if s.Scope != scope {
			t.Fatal("persisted scope differs from selection")
		}
		req, _ := http.NewRequestWithContext(ctx, "GET", proxy.URL+"/api/v1/mcp/alerts", nil)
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
