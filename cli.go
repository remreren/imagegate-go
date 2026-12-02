package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func cmdValidate(args []string, stdout, stderr io.Writer) error {
	fs := newFlagSet("validate", stderr)
	configPath := fs.String("config", defaultConfigPath(), "config file")
	if _, err := parseArgs(fs, args); err != nil {
		return err
	}
	cfg, err := LoadConfig(*configPath)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s: ok\n", *configPath)
	fmt.Fprintf(stdout, "  storages:  %s\n", joinKeys(cfg.Storages))
	fmt.Fprintf(stdout, "  presets:   %s\n", joinKeys(cfg.Presets))
	fmt.Fprintf(stdout, "  pipelines: %s\n", joinKeys(cfg.Pipelines))
	return nil
}

func joinKeys[V any](m map[string]V) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return "(none)"
	}
	return strings.Join(keys, ", ")
}

// renderArgs is a parsed "imagegate render" invocation.
type renderArgs struct {
	options string // imgproxy processing options
	input   string
	output  string // "-" = stdout
}

func parseRenderArgs(args []string, stderr io.Writer) (*renderArgs, error) {
	fs := newFlagSet("render", stderr)
	configPath := fs.String("config", defaultConfigPath(), "config file to read -preset from")
	preset := fs.String("preset", "", "preset name from the config")
	options := fs.String("options", "", `imgproxy processing options, e.g. "rs:fit:320:320/f:webp"`)
	output := fs.String("o", "", `output file ("-" for stdout; default: <name>-rendered.<ext> next to the input)`)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: imagegate render [-config file] (-preset name | -options opts) [-o out] <image>")
		fs.PrintDefaults()
	}
	rest, err := parseArgs(fs, args)
	if err != nil {
		return nil, err
	}
	if len(rest) != 1 || (*preset == "") == (*options == "") {
		fs.Usage()
		return nil, errUsage
	}

	ra := &renderArgs{options: *options, input: rest[0], output: *output}
	if *preset != "" {
		cfg, err := LoadConfig(*configPath)
		if err != nil {
			return nil, err
		}
		opts, ok := cfg.Presets[*preset]
		if !ok {
			return nil, fmt.Errorf("preset %q not in %s (have: %s)", *preset, *configPath, joinKeys(cfg.Presets))
		}
		ra.options = opts
	}
	return ra, nil
}

func cmdRender(args []string, stdout, stderr io.Writer) error {
	ra, err := parseRenderArgs(args, stderr)
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(ra.input)
	if err != nil {
		return err
	}
	if _, err := os.Stat(abs); err != nil {
		return err
	}

	// Keep a one-shot command quiet: only imgproxy errors reach stderr.
	slog.SetDefault(slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	if os.Getenv("IMGPROXY_LOG_LEVEL") == "" {
		os.Setenv("IMGPROXY_LOG_LEVEL", "error")
	}

	ctx := context.Background()
	store, err := NewStore(ctx, StorageConfig{Type: "fs", Root: filepath.Dir(abs)})
	if err != nil {
		return err
	}
	engine, err := NewEngine(ctx, map[string]Store{"local": store})
	if err != nil {
		return err
	}
	defer engine.Close(ctx)

	res, err := engine.Render(ctx, ra.options, SourceURL("local", filepath.Base(abs)))
	if err != nil {
		return err
	}
	if res.Status != 200 {
		return fmt.Errorf("render failed (%d): %s", res.Status, strings.TrimSpace(string(res.Body)))
	}

	out := ra.output
	if out == "" {
		out = defaultRenderOutput(abs, ra.options, res.ContentType)
	}
	if out == "-" {
		_, err = stdout.Write(res.Body)
		return err
	}
	if err := os.WriteFile(out, res.Body, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(stderr, "wrote %s (%s, %d bytes)\n", out, res.ContentType, len(res.Body))
	return nil
}

// defaultRenderOutput names the result next to the input: photo.jpg -> photo-rendered.webp.
func defaultRenderOutput(input, options, contentType string) string {
	ext := filepath.Ext(input)
	if exts, _ := mime.ExtensionsByType(contentType); len(exts) > 0 {
		ext = preferredExt(contentType, exts)
	}
	return strings.TrimSuffix(input, filepath.Ext(input)) + "-rendered" + ext
}

func preferredExt(contentType string, exts []string) string {
	switch contentType {
	case "image/jpeg":
		return ".jpg"
	case "image/tiff":
		return ".tiff"
	}
	return exts[0]
}
