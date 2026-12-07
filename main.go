package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type api struct {
	base, token string
	client      *http.Client
	login       *login
}
type empty struct{}
type delivery struct {
	Queue string `json:"queue_id"`
	Limit *int   `json:"limit,omitempty"`
}
type window struct {
	Start int64 `json:"start_ms"`
	End   int64 `json:"end_ms"`
}
type object = map[string]any

var version = "0.1.0"

func (a api) get(ctx context.Context, path string, q url.Values, public bool) (object, error) {
	target := a.base + path
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, "GET", target, nil)
	if err != nil {
		return nil, err
	}
	if !public {
		token := a.token
		if a.login != nil {
			token, err = a.login.token(ctx, path)
			if err != nil {
				return nil, err
			}
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, errors.New("RomiMail connection failed")
	}
	defer resp.Body.Close()
	if public {
		return object{"httpStatus": resp.StatusCode, "ok": resp.StatusCode == 200}, nil
	}
	if resp.StatusCode == http.StatusUnauthorized && a.login != nil {
		// A revoked or expired access token must not survive until its cached TTL.
		presented := req.Header.Get("Authorization")
		if err := a.login.withStore(ctx, func(s *session) error {
			if presented == "Bearer "+s.Access {
				s.Expires = 0
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("RomiMail HTTP %d", resp.StatusCode)
	}
	var data object
	dec := json.NewDecoder(io.LimitReader(resp.Body, 8<<20))
	dec.UseNumber()
	if err := dec.Decode(&data); err != nil || data == nil {
		return nil, errors.New("invalid RomiMail response")
	}
	return data, nil
}

func add[T any](s *mcp.Server, name, desc string, f func(context.Context, T) (object, error)) {
	mcp.AddTool(s, &mcp.Tool{Name: name, Description: desc, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, _ *mcp.CallToolRequest, in T) (*mcp.CallToolResult, object, error) {
		out, err := f(ctx, in)
		return nil, out, err
	})
}
func server(a api) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "romimail-ops", Version: version}, nil)
	add(s, "get_capabilities", "Read authenticated operator capabilities.", func(ctx context.Context, _ empty) (object, error) {
		return a.get(ctx, "/api/romimail/capabilities", nil, false)
	})
	add(s, "get_alert_status", "Read global alert worker status.", func(ctx context.Context, _ empty) (object, error) {
		return a.get(ctx, "/api/romimail/alerts/status", nil, false)
	})
	add(s, "check_health", "Check liveness, readiness and primary read independently.", func(ctx context.Context, _ empty) (object, error) {
		result := object{}
		for _, key := range []string{"live", "ready", "primary"} {
			path := "/healthz/" + key
			if key == "primary" {
				path = "/api/romimail/deployment/health"
			}
			data, err := a.get(ctx, path, nil, key != "primary")
			switch {
			case err != nil:
				result[key] = object{"error": err.Error()}
			case key == "primary":
				result[key] = data["health"]
			default:
				result[key] = data
			}
		}
		return result, nil
	})
	add(s, "get_delivery_status", "Read recipient delivery evidence by decimal queue ID.", func(ctx context.Context, in delivery) (object, error) {
		id, err := strconv.ParseUint(in.Queue, 10, 64)
		if err != nil || strconv.FormatUint(id, 10) != in.Queue {
			return nil, errors.New("invalid queue_id")
		}
		limit := 200
		if in.Limit != nil {
			limit = *in.Limit
		}
		if limit < 1 || limit > 2000 {
			return nil, errors.New("limit must be 1..2000")
		}
		return a.get(ctx, "/api/romimax/delivery-status", url.Values{"queueId": {in.Queue}, "limit": {strconv.Itoa(limit)}}, false)
	})
	add(s, "get_metrics", "Read historical metrics for up to 24 hours, in UTC epoch milliseconds.", func(ctx context.Context, in window) (object, error) {
		if in.Start < 0 || in.End <= in.Start || in.End-in.Start > 86400000 || in.End > time.Now().UnixMilli() {
			return nil, errors.New("invalid metrics window")
		}
		return a.get(ctx, "/api/romimax/metrics", url.Values{"start": {strconv.FormatInt(in.Start, 10)}, "end": {strconv.FormatInt(in.End, 10)}}, false)
	})
	return s
}
func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("romimail-ops " + version)
		return
	}
	u, err := url.Parse(os.Getenv("ROMIMAIL_BASE_URL"))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		fmt.Fprintln(os.Stderr, "ROMIMAIL_BASE_URL must be an HTTPS origin")
		os.Exit(2)
	}
	a := api{"https://" + u.Host, "", &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil}
	a.login = &login{origin: a.base, client: a.client, openBrowser: openBrowser}
	if err := server(a).Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
