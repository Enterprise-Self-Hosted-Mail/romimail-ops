package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestOperatorTools(t *testing.T) {
	var healthStatus atomic.Value
	var deliveries, metrics, alerts atomic.Int32
	const queueID = "18446744073709551615"
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error(r.Method)
		}
		switch r.URL.Path {
		case "/healthz/live", "/healthz/ready":
			if r.Header.Get("Authorization") != "" {
				t.Error("token sent to public probe")
			}
		case "/api/v1/mcp/health":
			status := healthStatus.Load()
			if r.Header.Get("Authorization") != "Bearer rmcp.test" {
				t.Error("missing credential")
			}
			if status == "forbidden" {
				w.WriteHeader(403)
				return
			}
			json.NewEncoder(w).Encode(object{"code": 200, "timestamp": int64(1700000000000), "message": "OK", "data": object{"code": nil, "result": object{"health": object{"status": status}}}, "requestId": "health"})
		case "/api/v1/mcp/delivery-status":
			deliveries.Add(1)
			if r.URL.Query().Get("queueId") != queueID {
				t.Error("queue ID changed")
			}
			json.NewEncoder(w).Encode(object{"code": 200, "timestamp": int64(1700000000000), "message": "OK", "data": object{"code": nil, "result": object{"state": "unknown", "truncated": true, "limit": r.URL.Query().Get("limit")}}, "requestId": "delivery"})
		case "/api/v1/mcp/alerts":
			alerts.Add(1)
			w.WriteHeader(403)
		case "/api/v1/mcp/metrics":
			metrics.Add(1)
			q := r.URL.Query()
			if q.Get("start") != "0" || q.Get("end") != "86400000" || len(q) != 2 {
				t.Errorf("unexpected metrics query: %v", q)
			}
			json.NewEncoder(w).Encode(object{"code": 200, "timestamp": int64(1700000000000), "data": object{"code": nil, "result": object{"complete": true}}, "requestId": "metrics"})
		default:
			t.Errorf("unexpected upstream route: %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer upstream.Close()
	ctx := context.Background()
	a, b := mcp.NewInMemoryTransports()
	ss, err := server(authenticatedAPI(t, upstream.URL, upstream.Client())).Connect(ctx, a, nil)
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
	var properties object
	for _, tool := range list.Tools {
		if tool.Name == "get_delivery_status" {
			properties = tool.InputSchema.(object)["properties"].(object)
		}
	}
	if properties == nil {
		t.Fatal("missing delivery tool schema")
	}
	queue := properties["queue_id"].(object)
	if desc, _ := queue["description"].(string); queue["type"] != "string" || !strings.Contains(desc, "64-bit") || !strings.Contains(desc, "no leading zeros") {
		t.Fatalf("missing queue ID format: %v", queue)
	}
	if desc, _ := properties["limit"].(object)["description"].(string); !strings.Contains(desc, "1 to 2000") || !strings.Contains(desc, "default 200") {
		t.Fatalf("missing limit bounds or default: %v", properties["limit"])
	}
	call := func(name string, args object, wantError string) object {
		t.Helper()
		r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || r.IsError != (wantError != "") {
			t.Fatal(r, err)
		}
		if wantError != "" {
			if got := r.Content[0].(*mcp.TextContent).Text; got != wantError {
				t.Fatalf("%s: got %q, want %q", name, got, wantError)
			}
			return nil
		}
		var out object
		if err := json.Unmarshal([]byte(r.Content[0].(*mcp.TextContent).Text), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, value := range []string{"failed", "timeout", "forbidden"} {
		healthStatus.Store(value)
		out := call("check_health", object{}, "")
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
	out := call("get_delivery_status", object{"queue_id": queueID}, "")
	if out["state"] != "unknown" || out["truncated"] != true || out["limit"] != "200" {
		t.Fatal(out)
	}
	for limit, want := range map[int]string{1: "1", 2000: "2000"} {
		if got := call("get_delivery_status", object{"queue_id": queueID, "limit": limit}, ""); got["limit"] != want {
			t.Fatalf("limit %d: %v", limit, got)
		}
	}
	call("get_delivery_status", object{"queue_id": "01"}, "invalid queue_id")
	for _, limit := range []int{0, 2001} {
		call("get_delivery_status", object{"queue_id": queueID, "limit": limit}, "limit must be 1..2000")
	}
	if deliveries.Load() != 3 {
		t.Fatalf("unexpected delivery calls: %d", deliveries.Load())
	}
	call("get_alert_status", object{}, "RomiMail HTTP 403")
	if alerts.Load() != 1 {
		t.Fatalf("unexpected alert calls: %d", alerts.Load())
	}
	if got := call("get_metrics", object{"start_ms": 0, "end_ms": 86400000}, ""); got["complete"] != true || metrics.Load() != 1 {
		t.Fatalf("24-hour window: %v, calls: %d", got, metrics.Load())
	}
	call("get_metrics", object{"start_ms": 0, "end_ms": 86400001}, "invalid metrics window")
	if metrics.Load() != 1 {
		t.Fatalf("invalid window reached upstream, calls: %d", metrics.Load())
	}
}
