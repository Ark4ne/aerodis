package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

type fakePinger struct {
	calls atomic.Int32
	err   error
}

func (f *fakePinger) Ping(_ context.Context) error {
	f.calls.Add(1)
	return f.err
}

// startServer démarre le httpapi sur 127.0.0.1:0 et renvoie l'URL + cancel.
func startServer(t *testing.T, p *fakePinger, opts ...func(*Server)) (string, *Server, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	reg := prometheus.NewRegistry()
	srv := &Server{
		Addr:           addr,
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		Registry:       reg,
		Health:         p,
		HealthCacheTTL: 50 * time.Millisecond,
		HealthTimeout:  500 * time.Millisecond,
	}
	for _, o := range opts {
		o(srv)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = srv.Run(ctx, time.Second)
		close(done)
	}()
	// attendre que le port accepte
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c, err := net.Dial("tcp", addr)
		if err == nil {
			_ = c.Close()
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	return "http://" + addr, srv, func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("Run n'a pas terminé")
		}
	}
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url) //nolint:gosec
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestHealthz_OK(t *testing.T) {
	url, _, stop := startServer(t, &fakePinger{})
	defer stop()
	code, body := get(t, url+"/healthz")
	if code != 200 {
		t.Errorf("code=%d, want 200", code)
	}
	if body != "ok" {
		t.Errorf("body=%q", body)
	}
}

func TestHealthz_AeroDown(t *testing.T) {
	url, _, stop := startServer(t, &fakePinger{err: errors.New("connection refused")})
	defer stop()
	code, body := get(t, url+"/healthz")
	if code != 503 {
		t.Errorf("code=%d, want 503", code)
	}
	if !strings.Contains(body, "aerospike unreachable") {
		t.Errorf("body=%q", body)
	}
}

func TestHealthz_Cache(t *testing.T) {
	p := &fakePinger{}
	url, _, stop := startServer(t, p)
	defer stop()
	for i := 0; i < 5; i++ {
		_, _ = get(t, url+"/healthz")
	}
	// HealthCacheTTL=50ms, donc 5 GET en rafale = 1 seul Ping
	if got := p.calls.Load(); got != 1 {
		t.Errorf("Ping calls=%d, want 1 (cache TTL 50ms)", got)
	}
	time.Sleep(80 * time.Millisecond)
	_, _ = get(t, url+"/healthz")
	if got := p.calls.Load(); got != 2 {
		t.Errorf("après TTL expirée, calls=%d, want 2", got)
	}
}

func TestHealthz_Live_AlwaysOK(t *testing.T) {
	url, _, stop := startServer(t, &fakePinger{err: errors.New("aero down")})
	defer stop()
	code, body := get(t, url+"/healthz/live")
	if code != 200 || body != "ok" {
		t.Errorf("liveness ne devrait pas dépendre d'Aerospike: code=%d body=%q", code, body)
	}
}

func TestPprof_DisabledByDefault(t *testing.T) {
	url, _, stop := startServer(t, &fakePinger{})
	defer stop()
	code, _ := get(t, url+"/debug/pprof/heap")
	if code != 404 {
		t.Errorf("pprof désactivé devrait renvoyer 404, got %d", code)
	}
}

func TestPprof_Enabled(t *testing.T) {
	url, _, stop := startServer(t, &fakePinger{}, func(s *Server) { s.EnablePprof = true })
	defer stop()
	code, body := get(t, url+"/debug/pprof/heap?debug=1")
	if code != 200 {
		t.Fatalf("code=%d body=%q", code, body)
	}
	if !strings.Contains(body, "heap profile") && !strings.Contains(body, "# runtime.MemStats") {
		t.Errorf("contenu pprof inattendu: %q", body[:min(200, len(body))])
	}
}

func TestMetrics_Endpoint(t *testing.T) {
	p := &fakePinger{}
	url, srv, stop := startServer(t, p)
	defer stop()

	// enregistre un compteur custom
	cnt := prometheus.NewCounter(prometheus.CounterOpts{Name: "test_counter"})
	srv.Registry.(*prometheus.Registry).MustRegister(cnt)
	cnt.Inc()
	cnt.Inc()

	code, body := get(t, url+"/metrics")
	if code != 200 {
		t.Fatalf("code=%d", code)
	}
	if !strings.Contains(body, "test_counter 2") {
		t.Errorf("metric absente: %q", body)
	}
}
