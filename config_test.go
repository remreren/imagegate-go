package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLoadConfigExample(t *testing.T) {
	t.Setenv("X_S3_KEY", "k")
	t.Setenv("X_S3_SECRET", "s")

	cfg, err := LoadConfig("config.example.yaml")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.Storages["x-originals"].AccessKey; got != "k" {
		t.Errorf("AccessKey = %q, want k", got)
	}
	if got := cfg.Pipelines["yapp"].Presets; !reflect.DeepEqual(got, []string{"large", "small"}) {
		t.Errorf("yapp presets = %v", got)
	}
	if got := cfg.Pipelines["xapp"].CacheControl; got != "public, max-age=31536000, immutable" {
		t.Errorf("CacheControl = %q", got)
	}
	if got := cfg.Pipelines["ypreview"].Destination; got != "" {
		t.Errorf("ypreview destination = %q, want empty", got)
	}
	if cfg.Listen != ":8080" {
		t.Errorf("Listen = %q", cfg.Listen)
	}
}

func validConfig() *Config {
	return &Config{
		Listen: ":8080",
		Storages: map[string]StorageConfig{
			"src":  {Type: "fs", Root: "/tmp/src"},
			"dst":  {Type: "s3", Bucket: "b"},
			"dst2": {Type: "fs", Root: "/tmp/dst2"},
		},
		Presets: map[string]string{"large": "rs:fit:1600:1600"},
		Pipelines: map[string]PipelineConfig{
			"xapp": {Source: "src", Destination: "dst", Presets: []string{"large"}, Hosts: []string{"a.example.com"}},
		},
	}
}

func TestValidateOK(t *testing.T) {
	if err := validConfig().Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestValidateErrors(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(c *Config)
		want   string
	}{
		{"unknown source", func(c *Config) { p := c.Pipelines["xapp"]; p.Source = "nope"; c.Pipelines["xapp"] = p }, "unknown storage"},
		{"unknown destination", func(c *Config) { p := c.Pipelines["xapp"]; p.Destination = "nope"; c.Pipelines["xapp"] = p }, "unknown storage"},
		{"unknown preset", func(c *Config) { p := c.Pipelines["xapp"]; p.Presets = []string{"huge"}; c.Pipelines["xapp"] = p }, "unknown preset"},
		{"bad preset name", func(c *Config) { c.Presets["Big!"] = "x" }, "invalid name"},
		{"bad pipeline name", func(c *Config) { c.Pipelines["Big!"] = PipelineConfig{Source: "src"} }, "invalid name"},
		{"reserved preset", func(c *Config) { c.Presets["healthz"] = "x" }, "reserved"},
		{"reserved pipeline", func(c *Config) { c.Pipelines["healthz"] = PipelineConfig{Source: "src"} }, "reserved"},
		{"empty preset", func(c *Config) { c.Presets["empty"] = "" }, "empty preset"},
		{"duplicate host", func(c *Config) {
			c.Pipelines["other"] = PipelineConfig{Source: "src", Hosts: []string{"A.Example.com"}}
		}, "duplicate host"},
		{"shared destination", func(c *Config) {
			c.Pipelines["other"] = PipelineConfig{Source: "src", Destination: "dst"}
		}, "shared destination"},
		{"unsupported type", func(c *Config) { c.Storages["az"] = StorageConfig{Type: "azure"} }, "unsupported storage type"},
		{"fs without root", func(c *Config) { c.Storages["f"] = StorageConfig{Type: "fs"} }, "missing"},
		{"s3 without bucket", func(c *Config) { c.Storages["s"] = StorageConfig{Type: "s3"} }, "missing"},
		{"pipeline without source", func(c *Config) { c.Pipelines["other"] = PipelineConfig{} }, "missing"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := validConfig()
			tc.mutate(c)
			err := c.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() = %v, want error containing %q", err, tc.want)
			}
		})
	}
}

func TestLoadConfigUnknownField(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("listen: \":1\"\nbogus: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(p); err == nil {
		t.Fatal("expected error for unknown field")
	}
}
