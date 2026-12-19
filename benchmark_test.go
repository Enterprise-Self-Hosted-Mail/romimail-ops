package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Measure a warm SDK session and a local HTTP/1.1 TLS upstream. The fixture
// deliberately excludes login, the OS credential store and the real server.
func BenchmarkOperator(b *testing.B) {
	var connections atomic.Int64
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz/live", "/healthz/ready":
			io.WriteString(w, `{"status":200}`)
		case "/api/v1/mcp/health":
			io.WriteString(w, `{"code":200,"timestamp":1700000000000,"data":{"code":null,"result":{"health":{"status":"ok","primaryRead":true,"elapsedMs":1}}},"requestId":"health"}`)
		case "/api/v1/mcp/delivery-status":
			io.WriteString(w, `{"code":200,"timestamp":1700000000000,"data":{"code":null,"result":{"queueId":"42","state":"unknown","eventsScanned":0,"truncated":false}},"requestId":"delivery"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	upstream.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	upstream.StartTLS()
	defer upstream.Close()
	client := operatorClient(upstream.Client().Transport)
	defer client.CloseIdleConnections()
	a := api{base: upstream.URL, client: client, token: "test"}
	ctx := context.Background()
	left, right := mcp.NewInMemoryTransports()
	ss, err := server(a).Connect(ctx, left, nil)
	if err != nil {
		b.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "bench", Version: "1"}, nil).Connect(ctx, right, nil)
	if err != nil {
		b.Fatal(err)
	}
	defer cs.Close()
	b.Run("ListTools", func(b *testing.B) {
		for b.Loop() {
			list, err := cs.ListTools(ctx, nil)
			if err != nil || len(list.Tools) != 5 {
				b.Fatal(list, err)
			}
		}
	})
	for _, params := range []*mcp.CallToolParams{
		{Name: "get_delivery_status", Arguments: object{"queue_id": "42"}},
		{Name: "check_health", Arguments: object{}},
	} {
		b.Run(params.Name, func(b *testing.B) {
			start := connections.Load()
			for b.Loop() {
				result, err := cs.CallTool(ctx, params)
				if err != nil || result.IsError || result.StructuredContent == nil {
					b.Fatal(result, err)
				}
				if params.Name == "check_health" {
					checkProbeResult(b, result.StructuredContent.(object))
				}
			}
			b.ReportMetric(float64(connections.Load()-start)/float64(b.N), "conns/op")
		})
	}
	b.Run("DirectHealth", func(b *testing.B) {
		start := connections.Load()
		for b.Loop() {
			checkProbeResult(b, a.health(ctx))
		}
		b.ReportMetric(float64(connections.Load()-start)/float64(b.N), "conns/op")
	})
}
