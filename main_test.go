package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestOperatorTools(t *testing.T) {
	status := "failed"
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error(r.Method)
		}
		switch r.URL.Path {
		case "/healthz/live", "/healthz/ready":
			if r.Header.Get("Authorization") != "" {
				t.Error("token sent to public probe")
			}
		case "/api/romimail/deployment/health":
			if r.Header.Get("Authorization") != "Bearer test" {
				t.Error("missing credential")
			}
			if status == "forbidden" {
				w.WriteHeader(403)
				return
			}
			json.NewEncoder(w).Encode(object{"health": object{"status": status}})
		case "/api/romimax/delivery-status":
			if r.URL.Query().Get("queueId") != "18446744073709551615" {
				t.Error("queue ID changed")
			}
			json.NewEncoder(w).Encode(object{"state": "unknown", "truncated": true})
		default:
			w.WriteHeader(403)
		}
	}))
	defer upstream.Close()
	ctx := context.Background()
	a, b := mcp.NewInMemoryTransports()
	ss, err := server(api{upstream.URL, "test", upstream.Client(), nil}).Connect(ctx, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	list, err := cs.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 5 {
		t.Fatal(list, err)
	}
	call := func(name string, args object, wantError bool) object {
		r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || r.IsError != wantError {
			t.Fatal(r, err)
		}
		if wantError {
			return nil
		}
		var out object
		if err := json.Unmarshal([]byte(r.Content[0].(*mcp.TextContent).Text), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, value := range []string{"failed", "timeout", "forbidden"} {
		status = value
		out := call("check_health", object{}, false)
		if out["ready"].(object)["ok"] != true {
			t.Fatal(out)
		}
		primary := out["primary"].(object)
		if value == "forbidden" {
			if primary["error"] != "RomiMail HTTP 403" {
				t.Fatal(out)
			}
		} else if primary["status"] != value {
			t.Fatal(out)
		}
	}
	out := call("get_delivery_status", object{"queue_id": "18446744073709551615"}, false)
	if out["state"] != "unknown" || out["truncated"] != true {
		t.Fatal(out)
	}
	call("get_alert_status", object{}, true)
	call("get_metrics", object{"start_ms": 0, "end_ms": 86400001}, true)
}
