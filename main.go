package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type api struct {
	base   string
	client *http.Client
	login  *login
}
type empty struct{}
type delivery struct {
	Queue string `json:"queue_id" jsonschema:"Unsigned 64-bit queue ID as a decimal string, with no leading zeros except for 0."`
	Limit *int   `json:"limit,omitempty" jsonschema:"Maximum events to scan, from 1 to 2000 inclusive (default 200)."`
}
type window struct {
	Start int64 `json:"start_ms"`
	End   int64 `json:"end_ms"`
}
type object = map[string]any

var version = "0.1.2"

func add[T any](s *mcp.Server, name, desc string, f func(context.Context, T) (object, error)) {
	mcp.AddTool(s, &mcp.Tool{Name: name, Description: desc, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, _ *mcp.CallToolRequest, in T) (*mcp.CallToolResult, object, error) {
		out, err := f(ctx, in)
		return nil, out, err
	})
}
func server(a api) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "romimail-ops", Version: version}, nil)
	add(s, "get_capabilities", "Read authenticated operator capabilities.", func(ctx context.Context, _ empty) (object, error) {
		return a.get(ctx, identityPath, nil, false)
	})
	add(s, "get_alert_status", "Read global alert worker status.", func(ctx context.Context, _ empty) (object, error) {
		return a.get(ctx, alertsPath, nil, false)
	})
	add(s, "check_health", "Check liveness, readiness and primary read independently.", func(ctx context.Context, _ empty) (object, error) {
		return a.health(ctx), nil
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
		return a.get(ctx, deliveryPath, url.Values{"queueId": {in.Queue}, "limit": {strconv.Itoa(limit)}}, false)
	})
	add(s, "get_metrics", "Read historical metrics for up to 24 hours, in UTC epoch milliseconds.", func(ctx context.Context, in window) (object, error) {
		if in.Start < 0 || in.End <= in.Start || in.End-in.Start > 86400000 || in.End > time.Now().UnixMilli() {
			return nil, errors.New("invalid metrics window")
		}
		return a.get(ctx, metricsPath, url.Values{"start": {strconv.FormatInt(in.Start, 10)}, "end": {strconv.FormatInt(in.End, 10)}}, false)
	})
	return s
}

func operatorClient(transport http.RoundTripper) *http.Client {
	// HTTP/1 needs one connection per simultaneous probe. Keep the batch
	// idle between checks without changing the process-wide transport.
	if base, ok := transport.(*http.Transport); ok && base.MaxIdleConnsPerHost == 0 {
		pool := base.Clone()
		pool.MaxIdleConnsPerHost = max(http.DefaultMaxIdleConnsPerHost, len(healthProbes))
		transport = pool
	}
	return &http.Client{
		Transport:     transport,
		Timeout:       8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("romimail-ops " + version)
		return
	}
	u, err := url.Parse(os.Getenv("ROMIMAIL_BASE_URL"))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		fmt.Fprintln(os.Stderr, "ROMIMAIL_BASE_URL must be an HTTPS origin")
		os.Exit(2)
	}
	a := api{base: "https://" + u.Host, client: operatorClient(http.DefaultTransport)}
	a.login = &login{origin: a.base, client: a.client, openBrowser: openBrowser}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	defer a.client.CloseIdleConnections()
	if err := server(a).Run(ctx, &mcp.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
