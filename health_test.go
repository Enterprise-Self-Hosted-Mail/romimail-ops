package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func checkProbeResult(t testing.TB, result object) {
	if result["live"].(object)["ok"] != true || result["ready"].(object)["ok"] != true || result["primary"].(object)["status"] != "ok" {
		t.Fatalf("unexpected health response: %v", result)
	}
}

func TestHealthReusesAllThreeConnections(t *testing.T) {
	// Hold each batch until all three requests have arrived. A fast sequential
	// response must not hide an HTTP/1 idle pool too small for the next batch.
	var requests atomic.Int32
	batches := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		batch := batches[(n-1)/3]
		if n%3 == 0 {
			close(batch)
		}
		select {
		case <-batch:
		case <-r.Context().Done():
			return
		}
		if r.URL.Path == healthPath {
			fmt.Fprint(w, `{"code":200,"timestamp":1700000000000,"data":{"code":null,"result":{"health":{"status":"ok"}}},"requestId":"health"}`)
		} else {
			fmt.Fprint(w, `{"status":200}`)
		}
	}))
	defer upstream.Close()
	client := operatorClient(upstream.Client().Transport)
	defer client.CloseIdleConnections()
	a := api{base: upstream.URL, client: client, token: "test"}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	checkProbeResult(t, a.health(ctx))
	var reused atomic.Int32
	second := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) {
			if info.Reused {
				reused.Add(1)
			}
		},
	})
	checkProbeResult(t, a.health(second))
	if got := reused.Load(); got != 3 {
		t.Fatalf("second probe batch reused %d of 3 connections", got)
	}
}

func TestHealthProbesStartIndependently(t *testing.T) {
	t.Run("complete", func(t *testing.T) { checkConcurrentProbes(t, false) })
	t.Run("cancel", func(t *testing.T) { checkConcurrentProbes(t, true) })
}

func checkConcurrentProbes(t *testing.T, cancelAfterStart bool) {
	started := make(chan string, 3)
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- r.URL.Path
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		if r.URL.Path == "/api/v1/mcp/health" {
			fmt.Fprint(w, `{"code":200,"timestamp":1700000000000,"message":"OK","data":{"code":null,"result":{"health":{"status":"healthy"}}},"requestId":"health"}`)
		}
	}))
	defer upstream.Close()
	defer unblock()
	deadline, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	ctx, cancel := context.WithCancel(deadline)
	defer cancel()
	result := make(chan object, 1)
	go func() { result <- (api{base: upstream.URL, client: upstream.Client()}).health(ctx) }()
	paths := map[string]bool{}
	for range 3 {
		select {
		case path := <-started:
			paths[path] = true
		case <-ctx.Done():
			t.Fatal("probes waited for another response before starting")
		}
	}
	if len(paths) != 3 {
		t.Fatalf("expected three distinct probes, got %v", paths)
	}
	if cancelAfterStart {
		cancel()
	} else {
		unblock()
	}
	select {
	case got := <-result:
		if cancelAfterStart {
			for _, key := range []string{"live", "ready", "primary"} {
				if got[key].(object)["error"] == nil {
					t.Fatalf("expected canceled %s probe, got %v", key, got)
				}
			}
			return
		}
		if got["live"].(object)["ok"] != true || got["primary"].(object)["status"] != "healthy" {
			t.Fatalf("unexpected health result: %v", got)
		}
	case <-deadline.Done():
		t.Fatal("health did not finish")
	}
}

func TestPublicProbeConnectionReuse(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz/ready" {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		fmt.Fprint(w, `{"status":"probe"}`)
	}))
	defer upstream.Close()
	a := api{base: upstream.URL, client: upstream.Client()}
	for i, status := range []int{200, 503, 200} {
		path := "/healthz/live"
		if status == 503 {
			path = "/healthz/ready"
		}
		ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
			GotConn: func(info httptrace.GotConnInfo) {
				if i > 0 && !info.Reused {
					t.Errorf("probe %d opened a new HTTP/1 connection", i)
				}
			},
		})
		got, err := a.get(ctx, path, nil, true)
		if err != nil || got["httpStatus"] != status || got["ok"] != (status == 200) {
			t.Fatalf("probe %d: %v, %v", i, got, err)
		}
	}
}

func TestPublicProbeSkipsLargeAndUnknownBodies(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/large" {
			w.Header().Set("Content-Length", "1048576")
		}
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer upstream.Close()
	a := api{base: upstream.URL, client: upstream.Client()}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, path := range []string{"/large", "/stream"} {
		got, err := a.get(ctx, path, nil, true)
		if err != nil || ctx.Err() != nil || got["ok"] != true {
			t.Fatalf("probe %s waited for the body: %v, %v, %v", path, got, err, ctx.Err())
		}
	}
}

func TestPublicProbeBoundsDrainAndHonorsCancellation(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer upstream.Close()
	a := api{base: upstream.URL, client: upstream.Client()}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	got, err := a.get(ctx, "/healthz/live", nil, true)
	if err != nil || ctx.Err() != nil || got["ok"] != true {
		t.Fatalf("drain consumed the probe timeout: %v, %v", got, err)
	}
	short, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer stop()
	if _, err := a.get(short, "/healthz/live", nil, true); err == nil {
		t.Fatal("canceled probe reported success")
	}
}
