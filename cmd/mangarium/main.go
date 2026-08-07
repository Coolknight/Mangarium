// Command mangarium runs the Mangarium server: the REST API, background
// organize workers, and the embedded web UI, all in one process/container.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/Coolknight/Mangarium/internal/providers"
	"github.com/Coolknight/Mangarium/internal/server"
	"github.com/Coolknight/Mangarium/internal/store"
	"github.com/Coolknight/Mangarium/internal/task"
)

// version identifies the exact build running - the short git commit sha in
// published images, set at build time via -ldflags "-X main.version=...".
// Left at "dev" for local `go run`/`go build` so it's obvious those aren't
// a tracked release. Exposed via GET /api/health and shown in the web UI
// specifically so "did my fix actually get deployed" never has to be
// answered by guessing from symptoms.
var version = "dev"

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel()})))

	cfg := loadConfig()
	slog.Info("mangarium starting", "version", version, "libraryRoot", cfg.libraryRoot, "dataDir", cfg.dataDir, "port", cfg.port, "workers", cfg.workers)

	if err := os.MkdirAll(cfg.dataDir, 0o755); err != nil {
		slog.Error("create data dir", "dir", cfg.dataDir, "err", err)
		os.Exit(1)
	}
	if _, err := os.Stat(cfg.libraryRoot); err != nil {
		slog.Error("library root is not accessible - check your volume mount", "path", cfg.libraryRoot, "err", err)
		os.Exit(1)
	}

	st, err := store.Open(filepath.Join(cfg.dataDir, "mangarium.db"))
	if err != nil {
		slog.Error("open store", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	registry := providers.NewRegistry(&http.Client{Timeout: 20 * time.Second})
	manager := task.NewManager(st, registry, cfg.workers)
	manager.Start()
	defer manager.Stop()

	handler, err := server.New(manager, registry, cfg.libraryRoot, version)
	if err != nil {
		slog.Error("build server", "err", err)
		os.Exit(1)
	}

	httpServer := &http.Server{
		Addr:         ":" + cfg.port,
		Handler:      handler,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	serveErr := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", httpServer.Addr)
		serveErr <- httpServer.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("http server", "err", err)
		}
	case <-ctx.Done():
		slog.Info("shutting down: waiting for in-flight archives to finish (this can take a moment)")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			slog.Error("http shutdown", "err", err)
		}
		// manager.Stop() (deferred above) blocks until every worker
		// finishes the file it's currently on before returning.
	}
}

type config struct {
	libraryRoot string
	dataDir     string
	port        string
	workers     int
}

func loadConfig() config {
	return config{
		libraryRoot: envOr("MANGARIUM_LIBRARY_ROOT", "/library"),
		dataDir:     envOr("MANGARIUM_DATA_DIR", "/data"),
		port:        envOr("MANGARIUM_PORT", "8080"),
		workers:     envIntOr("MANGARIUM_WORKERS", 2),
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envIntOr(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func logLevel() slog.Level {
	switch envOr("MANGARIUM_LOG_LEVEL", "info") {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
