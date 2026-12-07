package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

func TestDeviceConsentAndRefresh(t *testing.T) {
	keyring.MockInit()
	t.Setenv("LocalAppData", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	var challenges, refreshes atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("client_id") != clientID {
			t.Error("client id")
		}
		switch r.URL.Path {
		case "/auth/device":
			challenges.Add(1)
			if !strings.Contains(r.FormValue("scope"), "romimail.delivery") {
				t.Error("missing scope")
			}
			json.NewEncoder(w).Encode(oauthReply{Device: "private-device-code", Code: "ABCD-1234", Expires: 60, Interval: 1})
		case "/auth/token":
			access := "rmcp.first"
			if r.FormValue("grant_type") == "refresh_token" {
				if r.FormValue("refresh_token") != "refresh" {
					t.Error("refresh credential")
				}
				refreshes.Add(1)
				access = "rmcp.second"
			} else if r.FormValue("device_code") != "private-device-code" {
				t.Error("device credential")
			}
			json.NewEncoder(w).Encode(oauthReply{Access: access, Refresh: "refresh", Scope: "romimail.delivery", Expires: 60})
		default:
			t.Fatal("unexpected route")
		}
	}))
	defer upstream.Close()
	ctx := context.Background()
	opens := 0
	launch := func(link string) error {
		opens++
		if link != upstream.URL+"/device/?code=ABCD-1234" {
			t.Fatal("unexpected browser URL")
		}
		return nil
	}
	l := login{origin: upstream.URL, client: upstream.Client(), openBrowser: launch}
	path := "/api/romimax/delivery-status"
	result := make(chan string, 2)
	for range 2 {
		go func() {
			token, err := l.token(ctx, path)
			if err != nil {
				result <- err.Error()
			} else {
				result <- token
			}
		}()
	}
	for range 2 {
		select {
		case token := <-result:
			if token != "rmcp.first" {
				t.Fatal(token)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("original tool did not resume")
		}
	}
	if err := l.withStore(ctx, func(s *session) error { s.Expires = 1; return nil }); err != nil {
		t.Fatal(err)
	}
	if opens != 1 {
		t.Fatalf("opened browser %d times during one challenge", opens)
	}
	restarted := login{origin: upstream.URL, client: upstream.Client(), openBrowser: launch}
	token, err := restarted.token(ctx, path)
	if err != nil || token != "rmcp.second" || refreshes.Load() != 1 || opens != 1 {
		t.Fatal("refresh after restart", err)
	}
	if _, err := restarted.token(ctx, "/api/romimail/alerts/status"); err == nil || challenges.Load() != 2 || opens != 2 {
		t.Fatal("missing incremental authorization")
	}
}
