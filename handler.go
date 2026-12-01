package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"
)

type pipeline struct {
	name         string
	source       string
	dest         Store // nil = no caching
	presets      map[string]string
	cacheControl string
}

type handler struct {
	byName  map[string]*pipeline
	byHost  map[string]*pipeline
	render  Renderer
	log     *slog.Logger
	flights singleflight.Group

	// Bounds on destination calls, so a stuck store can't hold requests hostage.
	getTimeout, putTimeout time.Duration
}

// NewHandler serves /<pipeline>/<preset>/<key>, or /<preset>/<key> on a host
// bound to a pipeline, caching variants in the pipeline's destination.
func NewHandler(cfg *Config, stores map[string]Store, r Renderer, log *slog.Logger) http.Handler {
	h := &handler{byName: map[string]*pipeline{}, byHost: map[string]*pipeline{}, render: r, log: log,
		getTimeout: 3 * time.Second, putTimeout: 30 * time.Second}
	for name, pc := range cfg.Pipelines {
		p := &pipeline{name: name, source: pc.Source, presets: map[string]string{}, cacheControl: pc.CacheControl}
		if pc.CacheControl == "" {
			p.cacheControl = defaultCacheControl
		}
		if pc.Destination != "" {
			p.dest = stores[pc.Destination]
		}
		for _, preset := range pc.Presets {
			p.presets[preset] = cfg.Presets[preset]
		}
		h.byName[name] = p
		for _, host := range pc.Hosts {
			h.byHost[strings.ToLower(host)] = p
		}
	}
	return h
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/healthz" {
		io.WriteString(w, "ok")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	start := time.Now()
	rest := strings.TrimPrefix(r.URL.Path, "/")

	p, ok := h.byHost[hostOnly(r.Host)]
	if !ok {
		var name string
		name, rest, _ = strings.Cut(rest, "/")
		if p, ok = h.byName[name]; !ok {
			http.NotFound(w, r)
			return
		}
	}
	presetName, key, _ := strings.Cut(rest, "/")
	options, ok := p.presets[presetName]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !validKey(key) {
		http.Error(w, "bad key", http.StatusBadRequest)
		return
	}

	res, xcache, err := h.get(r, p, options, presetName+"/"+key, key)
	status := http.StatusBadGateway
	if err == nil {
		status = res.Status
	}
	h.log.Info("request", "pipeline", p.name, "preset", presetName, "key", key,
		"status", status, "x_cache", xcache, "duration_ms", time.Since(start).Milliseconds())

	if err != nil {
		http.Error(w, "upstream error", http.StatusBadGateway)
		return
	}
	if res.Status != http.StatusOK {
		w.Header().Set("Content-Type", res.ContentType)
		w.WriteHeader(res.Status)
		if r.Method == http.MethodGet {
			w.Write(res.Body)
		}
		return
	}
	w.Header().Set("Content-Type", res.ContentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(res.Body)))
	w.Header().Set("Cache-Control", p.cacheControl)
	w.Header().Set("X-Cache", xcache)
	if r.Method == http.MethodGet {
		w.Write(res.Body)
	}
}

// get returns the variant from the destination, or renders (once per key across
// concurrent requests) and stores it.
func (h *handler) get(r *http.Request, p *pipeline, options, cacheKey, key string) (*Result, string, error) {
	ctx := r.Context()
	if p.dest == nil {
		res, err := h.render.Render(ctx, options, SourceURL(p.source, key))
		return res, "BYPASS", err
	}

	gctx, cancel := context.WithTimeout(ctx, h.getTimeout)
	defer cancel()
	obj, err := p.dest.Get(gctx, cacheKey)
	if err == nil {
		body, rerr := io.ReadAll(obj.Body)
		obj.Body.Close()
		if rerr == nil {
			return &Result{Status: http.StatusOK, ContentType: obj.ContentType, Body: body}, "HIT", nil
		}
		h.log.Warn("cache read failed", "pipeline", p.name, "key", cacheKey, "error", rerr)
	} else if !errors.Is(err, ErrNotFound) {
		h.log.Warn("cache lookup failed", "pipeline", p.name, "key", cacheKey, "error", err)
	}

	v, err, _ := h.flights.Do(p.name+"|"+cacheKey, func() (any, error) {
		// Detached from the first caller's context so its cancellation doesn't fail the others.
		fctx := context.WithoutCancel(ctx)
		res, err := h.render.Render(fctx, options, SourceURL(p.source, key))
		if err != nil {
			return nil, err
		}
		if res.Status == http.StatusOK {
			pctx, cancel := context.WithTimeout(fctx, h.putTimeout)
			defer cancel()
			if perr := p.dest.Put(pctx, cacheKey, res.Body, res.ContentType); perr != nil {
				h.log.Error("cache write failed", "pipeline", p.name, "key", cacheKey, "error", perr)
			}
		}
		return res, nil
	})
	if err != nil {
		return nil, "MISS", err
	}
	return v.(*Result), "MISS", nil
}

func hostOnly(hostport string) string {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	return strings.ToLower(host)
}

// validKey rejects empty keys, absolute keys, dot segments and NUL bytes.
func validKey(key string) bool {
	if key == "" || strings.HasPrefix(key, "/") || strings.ContainsRune(key, 0) {
		return false
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}
