package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func yamlUnmarshal(s string, v any) error { return yaml.Unmarshal([]byte(s), v) }

// newTestApp writes yaml to a temp config.yaml and builds an App around it. GitHub is replaced by a local stub.
func newTestApp(t *testing.T, yaml string) *App {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := NewApp(path, quietLogger())
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`[]`)) }))
	t.Cleanup(gh.Close)
	a.releasesURL = gh.URL
	return a
}

// startApp starts the App's loops and stops them when the test ends.
func startApp(t *testing.T, a *App) context.CancelFunc {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	a.Start(ctx, &wg)
	t.Cleanup(func() {
		cancel()
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("background loops did not stop within 5s of cancellation")
		}
	})
	return cancel
}

func writeConfig(t *testing.T, a *App, yaml string) {
	t.Helper()
	if err := os.WriteFile(a.configPath, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
}

// eventually polls cond until it holds or the deadline passes.
func eventually(t *testing.T, within time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out after %v waiting for %s", within, what)
}

// buildWidget builds a widget through its registered factory, as the App does.
func buildWidget(t *testing.T, cfg StandaloneWidgetConfig, client *http.Client) Widget {
	t.Helper()
	f := factories[cfg.Type]
	if f == nil {
		t.Fatalf("no factory for %q", cfg.Type)
	}
	w, err := f(cfg, Deps{Client: client, Log: quietLogger(), Sys: newSysCollector()})
	if err != nil {
		t.Fatalf("factory %q: %v", cfg.Type, err)
	}
	return w
}

func jsonServer(t *testing.T, routes map[string]string) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := routes[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)
	return ts
}
