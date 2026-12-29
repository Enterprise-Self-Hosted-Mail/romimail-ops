package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"

	"strings"
	"sync"
	"time"

	"github.com/gofrs/flock"
	"github.com/zalando/go-keyring"
)

const clientID = "romimail-ops"

type oauthReply struct {
	Access   string `json:"access_token"`
	Refresh  string `json:"refresh_token"`
	Scope    string `json:"scope"`
	Device   string `json:"device_code"`
	Code     string `json:"user_code"`
	Expires  int64  `json:"expires_in"`
	Interval int64  `json:"interval"`
	Error    string `json:"error"`
}

type session struct {
	Access, Refresh, Scope string
	Expires                int64
}

type login struct {
	openBrowser func(string) error
	origin      string
	client      *http.Client
	mu          sync.Mutex
	starting    chan struct{}
	pending     *deviceLogin
}

type deviceLogin struct {
	done    chan struct{}
	session session
	err     error
}

func permits(scopes, group string) bool {
	for _, item := range strings.Fields(scopes) {
		if item == group || strings.HasPrefix(item, group+".") {
			return true
		}
	}
	return false
}

func (l *login) post(ctx context.Context, path string, form url.Values) (oauthReply, error) {
	form.Set("client_id", clientID)
	req, err := http.NewRequestWithContext(ctx, "POST", l.origin+path, strings.NewReader(form.Encode()))
	if err != nil {
		return oauthReply{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r, err := l.client.Do(req)
	if err != nil {
		return oauthReply{}, connectionError(ctx, err, "authorization")
	}
	defer r.Body.Close()
	var result oauthReply
	if err := decodeJSON(r, 32768, &result); err != nil {
		return result, fmt.Errorf("invalid authorization response (HTTP %d)", r.StatusCode)
	}
	if r.StatusCode != 200 && result.Error == "" {
		return result, fmt.Errorf("authorization HTTP %d", r.StatusCode)
	}
	return result, nil
}

// All origins share one in-process keyring provider. Protect provider calls
// separately from the per-origin file lock, without holding this mutex over HTTP.
var keyringMu sync.Mutex

func (l *login) readCredential() (string, error) {
	keyringMu.Lock()
	defer keyringMu.Unlock()
	return keyring.Get(clientID, l.origin)
}

func (l *login) writeCredential(data string) error {
	keyringMu.Lock()
	defer keyringMu.Unlock()
	return keyring.Set(clientID, l.origin, data)
}

// Serialize refresh rotation across Codex processes sharing the same OS credential.
func (l *login) withStore(ctx context.Context, fn func(*session) error) error {
	dir, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	dir = filepath.Join(dir, clientID)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(dir, fmt.Sprintf("%x.lock", sha256.Sum256([]byte(l.origin)))))
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ok, err := lock.TryLockContext(wait, 100*time.Millisecond)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("credential store busy")
	}
	defer lock.Unlock()
	raw, err := l.readCredential()
	var s session
	if err == nil {
		if err = json.Unmarshal([]byte(raw), &s); err != nil {
			return errors.New("invalid saved RomiMail credential")
		}
	} else if !errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("system credential store: %w", err)
	}
	before := s
	if err := fn(&s); err != nil {
		return err
	}
	if before != s {
		data, _ := json.Marshal(s)
		return l.writeCredential(string(data))
	}
	return nil
}

func credential(r oauthReply) (session, error) {
	if !strings.HasPrefix(r.Access, "rmcp.") || r.Refresh == "" || r.Scope == "" || r.Expires <= 0 {
		return session{}, errors.New("server did not issue a scoped RomiMail MCP credential")
	}
	return session{r.Access, r.Refresh, r.Scope, time.Now().Unix() + r.Expires}, nil
}

func (l *login) token(ctx context.Context, path string) (string, error) {
	needed := scopesByPath[path]
	if needed == "" {
		return "", errors.New("unknown MCP operation")
	}
	var access string
	err := l.withStore(ctx, func(s *session) error {
		if !permits(s.Scope, needed) {
			return nil
		}
		if s.Expires > time.Now().Unix()+15 && strings.HasPrefix(s.Access, "rmcp.") {
			access = s.Access
			return nil
		}
		r, err := l.post(ctx, "/auth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {s.Refresh}})
		if err != nil {
			return err
		}
		if r.Error == "invalid_grant" {
			*s = session{}
			return nil
		}
		if r.Error != "" {
			return errors.New("RomiMail authorization refresh was rejected")
		}
		next, err := credential(r)
		if err != nil {
			return err
		}
		*s = next
		if permits(next.Scope, needed) {
			access = next.Access
		}
		return nil
	})
	if err != nil || access != "" {
		return access, err
	}
	flow, launchErr := l.device(ctx)
	if launchErr != nil {
		return "", launchErr
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-flow.done:
		if flow.err != nil {
			return "", flow.err
		}
		if !permits(flow.session.Scope, needed) {
			return "", fmt.Errorf("Authorization completed without access to %s", needed)
		}
		return flow.session.Access, nil
	}
}

// Waiters can cancel while a single caller requests the device challenge.
// A failed start leaves the next live caller free to try with its own context.
func (l *login) device(ctx context.Context) (*deviceLogin, error) {
	for {
		l.mu.Lock()
		if flow := l.pending; flow != nil {
			l.mu.Unlock()
			return flow, nil
		}
		if l.starting == nil {
			l.starting = make(chan struct{})
			l.mu.Unlock()
			break
		}
		starting := l.starting
		l.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-starting:
		}
	}
	r, err := l.post(ctx, "/auth/device", url.Values{"scope": {"romimail.identity.tenant romimail.identity.actions romimail.health.status romimail.health.timing romimail.delivery.summary romimail.delivery.recipients romimail.delivery.evidence romimail.metrics.counts romimail.metrics.latency romimail.metrics.quality romimail.alerts.worker romimail.alerts.counts romimail.alerts.transport"}})
	if err == nil && (r.Error != "" || r.Code == "" || r.Device == "" || r.Expires <= 0) {
		err = errors.New("RomiMail device login unavailable")
	}
	l.mu.Lock()
	close(l.starting)
	l.starting = nil
	if err != nil {
		l.mu.Unlock()
		return nil, err
	}
	flow := &deviceLogin{done: make(chan struct{})}
	l.pending = flow
	l.mu.Unlock()
	go l.poll(r, flow)
	link := l.origin + "/device/?code=" + url.QueryEscape(r.Code)
	if l.openBrowser == nil || l.openBrowser(link) != nil {
		return flow, fmt.Errorf("Open %s to authorize RomiMail MCP", link)
	}
	return flow, nil
}

func (l *login) poll(device oauthReply, flow *deviceLogin) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(min(device.Expires, 3600))*time.Second)
	defer cancel()
	// Bound seconds before converting to nanoseconds to avoid overflow.
	interval := time.Duration(min(max(device.Interval, 1), 3600)) * time.Second
	var failure error
	defer func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.pending = nil
		flow.err = failure
		close(flow.done)
	}()
	for {
		select {
		case <-ctx.Done():
			failure = errors.New("device authorization expired")
			return
		case <-time.After(interval):
		}
		r, err := l.post(ctx, "/auth/token", url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": {device.Device}})
		if err != nil {
			failure = err
			return
		}
		switch r.Error {
		case "authorization_pending":
			continue
		case "slow_down":
			interval += 5 * time.Second
			continue
		case "":
			s, err := credential(r)
			if err != nil {
				failure = err
				return
			}
			failure = l.withStore(ctx, func(old *session) error { *old = s; return nil })
			flow.session = s
			return
		default:
			failure = errors.New("RomiMail device authorization denied or expired")
			return
		}
	}
}
