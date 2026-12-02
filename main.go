package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// version is set at build time: -ldflags "-X main.version=v1.2.3".
var version = "dev"

const usage = `imagegate: image server with presets and a variant cache (imgproxy + libvips)

Usage:
  imagegate serve    [-config file] [-listen addr]   run the HTTP server
  imagegate render   [-config file] (-preset name | -options opts) [-o out] <image>
                                                     transform one local image
  imagegate validate [-config file]                  check a config file
  imagegate version                                  print the version

The config file defaults to $IMAGEGATE_CONFIG, then ./config.yaml.
Run "imagegate <command> -h" for a command's flags.
`

func main() {
	os.Exit(runCLI(os.Args[1:], os.Stdout, os.Stderr))
}

// runCLI dispatches a subcommand and returns the process exit code.
func runCLI(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	var err error
	switch cmd, rest := args[0], args[1:]; cmd {
	case "serve":
		err = cmdServe(rest, stderr)
	case "render":
		err = cmdRender(rest, stdout, stderr)
	case "validate":
		err = cmdValidate(rest, stdout, stderr)
	case "version", "-version", "--version":
		fmt.Fprintln(stdout, "imagegate", version)
	case "help", "-h", "-help", "--help":
		fmt.Fprint(stdout, usage)
	default:
		fmt.Fprintf(stderr, "imagegate: unknown command %q\n\n%s", cmd, usage)
		return 2
	}
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, errUsage):
		return 2
	default:
		fmt.Fprintln(stderr, "imagegate:", err)
		return 1
	}
}

// errUsage marks a bad invocation whose message was already printed.
var errUsage = errors.New("usage")

func defaultConfigPath() string {
	if env := os.Getenv("IMAGEGATE_CONFIG"); env != "" {
		return env
	}
	return "config.yaml"
}

func newFlagSet(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("imagegate "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

// parseArgs parses flags placed before or after positional arguments
// ("render pic.png -o out.webp") and returns the positionals.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return positional, nil
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}

func cmdServe(args []string, stderr io.Writer) error {
	fs := newFlagSet("serve", stderr)
	configPath := fs.String("config", defaultConfigPath(), "config file")
	listen := fs.String("listen", "", "listen address, overrides the config's listen")
	rest, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		fmt.Fprintf(stderr, "imagegate serve: unexpected argument %q\n", rest[0])
		return errUsage
	}

	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	// imgproxy.Init installs its own default logger; default it to JSON too.
	if os.Getenv("IMGPROXY_LOG_FORMAT") == "" {
		os.Setenv("IMGPROXY_LOG_FORMAT", "json")
	}

	cfg, err := LoadConfig(*configPath)
	if err != nil {
		return err
	}
	if *listen != "" {
		cfg.Listen = *listen
	}
	return serve(cfg)
}

func serve(cfg *Config) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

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
		slog.Info("listening", "addr", s.Addr, "version", version)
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
