package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "probe the running server and exit 0 if it is healthy")
	addr := flag.String("addr", envOr("DASH_ADDR", ":8888"), "listen address (env DASH_ADDR)")
	configPath := flag.String("config", envOr("DASH_CONFIG", "data/config.yaml"), "path to config.yaml (env DASH_CONFIG)")
	flag.Parse()

	if *healthcheck {
		os.Exit(runHealthcheck(*addr))
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	slog.SetDefault(logger)

	app, err := NewApp(*configPath, logger)
	if err != nil {
		logger.Error("could not load initial config (ensure config.yaml is mounted in data/)", "err", err)
		os.Exit(1)
	}

	// The root context: cancelled on SIGINT/SIGTERM. Every background loop and every request derives from it.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var wg sync.WaitGroup
	app.Start(ctx, &wg)

	srv := &http.Server{
		Addr:              *addr,
		Handler:           app.Router(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// Request contexts inherit ctx, so on a signal every SSE handler's r.Context() is cancelled, the streams
		// return, and Shutdown completes at once instead of waiting out its deadline on connections that never idle.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}

	srvErr := make(chan error, 1)
	go func() {
		logger.Info("server starting", "addr", *addr, "version", versionStr)
		srvErr <- srv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
	case err := <-srvErr:
		if !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server error", "err", err)
			stop()
			wg.Wait()
			os.Exit(1)
		}
	}

	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("graceful shutdown incomplete", "err", err)
	}
	wg.Wait()
	logger.Info("stopped")
}

// runHealthcheck probes /healthz on the local server. It is what the Docker HEALTHCHECK runs.
func runHealthcheck(addr string) int {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 1
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
