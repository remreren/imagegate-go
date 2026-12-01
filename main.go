package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	// imgproxy.Init installs its own default logger; default it to JSON too.
	if os.Getenv("IMGPROXY_LOG_FORMAT") == "" {
		os.Setenv("IMGPROXY_LOG_FORMAT", "json")
	}
	if err := run(); err != nil {
		slog.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run() error {
	configPath := flag.String("config", "config.yaml", "path to the config file (env IMAGEGATE_CONFIG overrides)")
	flag.Parse()
	if env := os.Getenv("IMAGEGATE_CONFIG"); env != "" {
		*configPath = env
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	cfg, err := LoadConfig(*configPath)
	if err != nil {
		return err
	}
	stores, err := NewStores(ctx, cfg.Storages)
	if err != nil {
		return err
	}
	engine, err := NewEngine(ctx, stores)
	if err != nil {
		return err
	}
	defer engine.Close(context.Background())

	servers := []*http.Server{{
		Addr:              cfg.Listen,
		Handler:           NewHandler(cfg, stores, engine, slog.Default()),
		ReadHeaderTimeout: 10 * time.Second,
	}}
	if cfg.ImgproxyListen != "" {
		if os.Getenv("IMGPROXY_KEY") == "" {
			slog.Warn("imgproxy API is exposed without URL signing (IMGPROXY_KEY unset)", "addr", cfg.ImgproxyListen)
		}
		servers = append(servers, &http.Server{
			Addr:              cfg.ImgproxyListen,
			Handler:           engine.Handler(),
			ReadHeaderTimeout: 10 * time.Second,
		})
	}

	errc := make(chan error, len(servers))
	for _, s := range servers {
		slog.Info("listening", "addr", s.Addr)
		go func(s *http.Server) {
			if err := s.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}(s)
	}

	select {
	case <-ctx.Done():
		slog.Info("shutting down")
	case err = <-errc:
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, s := range servers {
		s.Shutdown(shutdownCtx)
	}
	return err
}
