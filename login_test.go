package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

func TestConcurrentCredentialStoresKeepOriginsSeparate(t *testing.T) {
	keyring.MockInit()
	t.Setenv("LocalAppData", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := make(chan struct{})
	var workers sync.WaitGroup
	for _, origin := range []string{"https://one.invalid", "https://two.invalid"} {
		workers.Go(func() {
			l := login{origin: origin}
			<-start
			for i := range int64(10) {
				err := l.withStore(ctx, func(s *session) error {
					if s.Expires != i || (i > 0 && s.Scope != origin) {
						return errors.New("unexpected state for origin")
					}
					s.Scope = origin
					s.Expires++
					return nil
				})
				if err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	close(start)
	workers.Wait()
}

func TestDeviceWaiterCancelsDuringChallenge(t *testing.T) {
	keyring.MockInit()
	t.Setenv("LocalAppData", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	started := make(chan struct{})
	release := make(chan struct{}, 1)
	var challenges atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/device":
			if challenges.Add(1) == 1 {
				close(started)
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			json.NewEncoder(w).Encode(oauthReply{Device: "fixture", Code: "ABCD-1234", Expires: 60, Interval: 1})
		case "/auth/token":
			json.NewEncoder(w).Encode(oauthReply{Access: "rmcp.first", Refresh: "refresh", Scope: "romimail.delivery", Expires: 60})
		default:
			t.Error("unexpected route")
		}
	}))
	defer upstream.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	l := login{origin: upstream.URL, client: upstream.Client(), openBrowser: func(string) error { return nil }}
	first := make(chan error, 1)
	go func() {
		_, err := l.token(ctx, deliveryPath)
		first <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("device request did not start")
	}
	waitCtx, stop := context.WithTimeout(ctx, 250*time.Millisecond)
	defer stop()
	waiter := make(chan error, 1)
	go func() {
		_, err := l.token(waitCtx, deliveryPath)
		waiter <- err
	}()
	select {
	case err := <-waiter:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("waiting tool returned %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("waiting tool blocked on the first device request")
	}
	release <- struct{}{}
	select {
	case err := <-first:
		if err != nil || challenges.Load() != 1 {
			t.Fatalf("first tool failed or challenge repeated: %v, count=%d", err, challenges.Load())
		}
	case <-ctx.Done():
		t.Fatal("first tool did not finish")
	}
}

func TestManualConsentAfterBrowserFailureKeepsPartialHealthScope(t *testing.T) {
	keyring.MockInit()
	t.Setenv("LocalAppData", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	var opens atomic.Int32
	approved := make(chan struct{})
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/device":
			json.NewEncoder(w).Encode(oauthReply{Device: "test-device", Code: "TEST", Expires: 15, Interval: 1})
		case "/auth/token":
			select {
			case <-r.Context().Done():
				return
			case <-approved:
				json.NewEncoder(w).Encode(oauthReply{Access: "rmcp.test", Refresh: "test", Scope: "romimail.health.timing", Expires: 60})
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	l := login{origin: upstream.URL, client: upstream.Client(), openBrowser: func(string) error {
		opens.Add(1)
		return errors.New("no browser")
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first, err := l.token(ctx, healthPath)
	close(approved)
	if first != "" || err == nil || !strings.Contains(err.Error(), "Open "+upstream.URL+"/device/") {
		t.Fatal("original call must return manual authorization instructions")
	}
	if retry, err := l.token(ctx, healthPath); err != nil || retry != "rmcp.test" || opens.Load() != 1 {
		t.Fatal("retry did not reuse the pending authorization", err)
	}
	if _, err := l.token(ctx, healthPath); err != nil || opens.Load() != 1 {
		t.Fatal("partial health scope should not reopen the browser", err)
	}
}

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
	path := "/api/v1/mcp/delivery-status"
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
	if _, err := restarted.token(ctx, "/api/v1/mcp/alerts"); err == nil || challenges.Load() != 2 || opens != 2 {
		t.Fatal("missing incremental authorization")
	}
}

func authenticatedAPI(t testing.TB, origin string, client *http.Client) api {
	t.Helper()
	keyring.MockInit()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	l := &login{origin: origin, client: client}
	if err := l.withStore(t.Context(), func(s *session) error {
		s.Access = "rmcp.test"
		s.Expires = time.Now().Add(time.Hour).Unix()
		for _, scope := range scopesByPath {
			s.Scope += " " + scope
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return api{base: origin, client: client, login: l}
}
