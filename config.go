package main

import (
	"bytes"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

const defaultCacheControl = "public, max-age=31536000, immutable"

// StorageConfig describes one storage backend (fs or s3).
type StorageConfig struct {
	Type      string `yaml:"type"`
	Root      string `yaml:"root"`
	Bucket    string `yaml:"bucket"`
	Prefix    string `yaml:"prefix"`
	Region    string `yaml:"region"`
	Endpoint  string `yaml:"endpoint"`
	AccessKey string `yaml:"access_key"`
	SecretKey string `yaml:"secret_key"`
	PathStyle bool   `yaml:"path_style"`
}

// PipelineConfig maps a source storage to an optional destination with a preset allowlist.
type PipelineConfig struct {
	Source       string   `yaml:"source"`
	Destination  string   `yaml:"destination"`
	Presets      []string `yaml:"presets"`
	Hosts        []string `yaml:"hosts"`
	CacheControl string   `yaml:"cache_control"`
}

// Config is the whole imagegate configuration.
type Config struct {
	Listen         string                    `yaml:"listen"`
	ImgproxyListen string                    `yaml:"imgproxy_listen"`
	Storages       map[string]StorageConfig  `yaml:"storages"`
	Presets        map[string]string         `yaml:"presets"`
	Pipelines      map[string]PipelineConfig `yaml:"pipelines"`
}

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

const reservedName = "healthz"

// LoadConfig reads the YAML file, expands ${VAR}s, applies defaults and validates.
func LoadConfig(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader([]byte(os.ExpandEnv(string(raw)))))
	dec.KnownFields(true)

	var cfg Config
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}

	if cfg.Listen == "" {
		cfg.Listen = ":8080"
	}
	allPresets := make([]string, 0, len(cfg.Presets))
	for name := range cfg.Presets {
		allPresets = append(allPresets, name)
	}
	sort.Strings(allPresets)
	for name, p := range cfg.Pipelines {
		if p.CacheControl == "" {
			p.CacheControl = defaultCacheControl
		}
		if len(p.Presets) == 0 {
			p.Presets = append([]string(nil), allPresets...)
		}
		for i, h := range p.Hosts {
			p.Hosts[i] = strings.ToLower(h)
		}
		cfg.Pipelines[name] = p
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// Validate checks names, references and uniqueness rules.
func (c *Config) Validate() error {
	for name, s := range c.Storages {
		switch s.Type {
		case "fs":
			if s.Root == "" {
				return fmt.Errorf("storage %q: missing root", name)
			}
		case "s3":
			if s.Bucket == "" {
				return fmt.Errorf("storage %q: missing bucket", name)
			}
		default:
			return fmt.Errorf("storage %q: unsupported storage type %q", name, s.Type)
		}
	}

	for name, opts := range c.Presets {
		if err := checkName("preset", name); err != nil {
			return err
		}
		if strings.TrimSpace(opts) == "" {
			return fmt.Errorf("preset %q: empty preset", name)
		}
	}

	hosts := map[string]string{}
	destinations := map[string]string{}
	for name, p := range c.Pipelines {
		if err := checkName("pipeline", name); err != nil {
			return err
		}
		if p.Source == "" {
			return fmt.Errorf("pipeline %q: missing source", name)
		}
		if _, ok := c.Storages[p.Source]; !ok {
			return fmt.Errorf("pipeline %q: unknown storage %q", name, p.Source)
		}
		if p.Destination != "" {
			if _, ok := c.Storages[p.Destination]; !ok {
				return fmt.Errorf("pipeline %q: unknown storage %q", name, p.Destination)
			}
			if other, ok := destinations[p.Destination]; ok {
				return fmt.Errorf("pipelines %q and %q: shared destination %q", other, name, p.Destination)
			}
			destinations[p.Destination] = name
		}
		for _, preset := range p.Presets {
			if _, ok := c.Presets[preset]; !ok {
				return fmt.Errorf("pipeline %q: unknown preset %q", name, preset)
			}
		}
		for _, h := range p.Hosts {
			h = strings.ToLower(h)
			if other, ok := hosts[h]; ok {
				return fmt.Errorf("pipelines %q and %q: duplicate host %q", other, name, h)
			}
			hosts[h] = name
		}
	}
	return nil
}

func checkName(kind, name string) error {
	if name == reservedName {
		return fmt.Errorf("%s %q: name is reserved", kind, name)
	}
	if !nameRe.MatchString(name) {
		return fmt.Errorf("%s %q: invalid name (allowed: %s)", kind, name, nameRe)
	}
	return nil
}
