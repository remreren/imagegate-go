package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeRenderer struct {
	calls   atomic.Int32
	status  int
	err     error
	gate    chan struct{} // if set, Render waits on it
	mu      sync.Mutex
	options string
	srcURL  string
}

func (f *fakeRenderer) Render(_ context.Context, options, srcURL string) (*Result, error) {
	f.calls.Add(1)
	f.mu.Lock()
	f.options, f.srcURL = options, srcURL
	f.mu.Unlock()
	if f.gate != nil {
		<-f.gate
	}
	if f.err != nil {
		return nil, f.err
	}
	status := f.status
	if status == 0 {
		status = 200
	}
	return &Result{Status: status, ContentType: "image/webp", Body: []byte("v")}, nil
}

type failPutStore struct{ Store }

func (failPutStore) Put(context.Context, string, []byte, string) error {
	return errors.New("disk full")
}

type handlerEnv struct {
	h         http.Handler
	r         *fakeRenderer
	cacheRoot string
}

func newHandlerEnv(t *testing.T, cache Store) *handlerEnv {
	t.Helper()
	src, _ := newTestFS(t)
	var cacheRoot string
	if cache == nil {
		cache, cacheRoot = newTestFS(t)
	}
	cfg := &Config{
		Presets: map[string]string{"large": "rs:fit:1600:1600/q:80", "small": "rs:fit:320:320/f:webp"},
		Pipelines: map[string]PipelineConfig{
			"xapp":    {Source: "src", Destination: "cache", Presets: []string{"large", "small"}, Hosts: []string{"storage.xapp.com"}, CacheControl: defaultCacheControl},
			"nocache": {Source: "src", Presets: []string{"small"}, CacheControl: defaultCacheControl},
		},
	}
	r := &fakeRenderer{}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := NewHandler(cfg, map[string]Store{"src": src, "cache": cache}, r, log)
	return &handlerEnv{h: h, r: r, cacheRoot: cacheRoot}
}

func (e *handlerEnv) do(method, host, target string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Host = host
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func TestMissThenHit(t *testing.T) {
	e := newHandlerEnv(t, nil)
	rec := e.do("GET", "storage.xapp.com", "/large/image1.png")
	if rec.Code != 200 || rec.Body.String() != "v" {
		t.Fatalf("status=%d body=%q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Cache") != "MISS" || rec.Header().Get("Content-Type") != "image/webp" ||
		rec.Header().Get("Cache-Control") != defaultCacheControl {
		t.Errorf("headers = %v", rec.Header())
	}
	if _, err := os.Stat(filepath.Join(e.cacheRoot, "large", "image1.png")); err != nil {
		t.Errorf("variant not stored: %v", err)
	}
	rec = e.do("GET", "storage.xapp.com", "/large/image1.png")
	if rec.Code != 200 || rec.Header().Get("X-Cache") != "HIT" || rec.Body.String() != "v" {
		t.Errorf("2nd: status=%d x-cache=%q body=%q", rec.Code, rec.Header().Get("X-Cache"), rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "image/webp" {
		t.Errorf("2nd Content-Type = %q", rec.Header().Get("Content-Type"))
	}
	if n := e.r.calls.Load(); n != 1 {
		t.Errorf("renders = %d, want 1", n)
	}
}

func TestPathForm(t *testing.T) {
	e := newHandlerEnv(t, nil)
	if rec := e.do("GET", "storage.xapp.com", "/large/image1.png"); rec.Code != 200 {
		t.Fatalf("host form status %d", rec.Code)
	}
	rec := e.do("GET", "localhost:8080", "/xapp/large/image1.png")
	if rec.Code != 200 || rec.Header().Get("X-Cache") != "HIT" {
		t.Fatalf("path form: status=%d x-cache=%q", rec.Code, rec.Header().Get("X-Cache"))
	}
}

func TestRenderArgs(t *testing.T) {
	e := newHandlerEnv(t, nil)
	e.do("GET", "storage.xapp.com", "/large/image1.png")
	if e.r.options != "rs:fit:1600:1600/q:80" || e.r.srcURL != SourceURL("src", "image1.png") {
		t.Errorf("options=%q srcURL=%q", e.r.options, e.r.srcURL)
	}
}

func TestHostCaseAndPort(t *testing.T) {
	e := newHandlerEnv(t, nil)
	if rec := e.do("GET", "Storage.XApp.com:8080", "/large/image1.png"); rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestNoDestinationBypass(t *testing.T) {
	e := newHandlerEnv(t, nil)
	for i := 0; i < 2; i++ {
		rec := e.do("GET", "localhost", "/nocache/small/x.png")
		if rec.Code != 200 || rec.Header().Get("X-Cache") != "BYPASS" {
			t.Fatalf("status=%d x-cache=%q", rec.Code, rec.Header().Get("X-Cache"))
		}
	}
	if n := e.r.calls.Load(); n != 2 {
		t.Errorf("renders = %d, want 2", n)
	}
}

func TestNotFoundRoutes(t *testing.T) {
	e := newHandlerEnv(t, nil)
	for _, tc := range []struct{ host, path string }{
		{"localhost", "/nope/large/x.png"},    // unknown pipeline
		{"localhost", "/xapp/huge/x.png"},     // unknown preset
		{"localhost", "/nocache/large/x.png"}, // preset not allowed
		{"storage.xapp.com", "/huge/x.png"},   // unknown preset, host form
		{"localhost", "/xapp"},                // no preset
	} {
		if rec := e.do("GET", tc.host, tc.path); rec.Code != 404 {
			t.Errorf("%s%s: status = %d, want 404", tc.host, tc.path, rec.Code)
		}
	}
	if n := e.r.calls.Load(); n != 0 {
		t.Errorf("renders = %d, want 0", n)
	}
}

func TestBadKeys(t *testing.T) {
	e := newHandlerEnv(t, nil)
	for _, p := range []string{
		"/xapp/large/",
		"/xapp/large",
		"/xapp/large/../x",
		"/xapp/large/a/../../x",
		"/xapp/large/%2e%2e/x",
		"/xapp/large/..%2fx",
		"/xapp/large/./x",
		"/xapp/large//abs",
		"/xapp/large/a%00b.png",
	} {
		rec := e.do("GET", "localhost", p)
		if rec.Code != 400 && !(p == "/xapp/large" && rec.Code == 404) {
			t.Errorf("%s: status = %d, want 400", p, rec.Code)
		}
	}
	if n := e.r.calls.Load(); n != 0 {
		t.Errorf("renders = %d, want 0", n)
	}
}

func TestUnicodeKey(t *testing.T) {
	e := newHandlerEnv(t, nil)
	rec := e.do("GET", "localhost", "/xapp/large/photos/my%20caf%C3%A9.png")
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	if e.r.srcURL != SourceURL("src", "photos/my café.png") {
		t.Errorf("srcURL = %q", e.r.srcURL)
	}
	if _, err := os.Stat(filepath.Join(e.cacheRoot, "large", "photos", "my café.png")); err != nil {
		t.Errorf("variant not at readable path: %v", err)
	}
}

func TestRenderErrorPassthrough(t *testing.T) {
	e := newHandlerEnv(t, nil)
	e.r.status = 404
	if rec := e.do("GET", "localhost", "/xapp/large/missing.png"); rec.Code != 404 {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	if _, err := os.Stat(filepath.Join(e.cacheRoot, "large", "missing.png")); !os.IsNotExist(err) {
		t.Errorf("error response was cached")
	}
	e.r.status, e.r.err = 0, errors.New("boom")
	if rec := e.do("GET", "localhost", "/xapp/large/other.png"); rec.Code != 502 {
		t.Errorf("status = %d, want 502", rec.Code)
	}
}

func TestCacheWriteFailure(t *testing.T) {
	inner, _ := newTestFS(t)
	e := newHandlerEnv(t, failPutStore{inner})
	rec := e.do("GET", "localhost", "/xapp/large/x.png")
	if rec.Code != 200 || rec.Body.String() != "v" || rec.Header().Get("X-Cache") != "MISS" {
		t.Fatalf("status=%d body=%q x-cache=%q", rec.Code, rec.Body.String(), rec.Header().Get("X-Cache"))
	}
}

func TestSingleflight(t *testing.T) {
	e := newHandlerEnv(t, nil)
	e.r.gate = make(chan struct{})
	const n = 10
	var started, done sync.WaitGroup
	codes := make([]int, n)
	for i := 0; i < n; i++ {
		started.Add(1)
		done.Add(1)
		go func(i int) {
			defer done.Done()
			started.Done()
			codes[i] = e.do("GET", "localhost", "/xapp/large/same.png").Code
		}(i)
	}
	started.Wait()
	// Wait until the first render is in flight, then give the rest time to join it.
	for e.r.calls.Load() == 0 {
		runtime.Gosched()
	}
	time.Sleep(50 * time.Millisecond)
	close(e.r.gate)
	done.Wait()
	for i, c := range codes {
		if c != 200 {
			t.Errorf("request %d: status %d", i, c)
		}
	}
	if got := e.r.calls.Load(); got != 1 {
		t.Errorf("renders = %d, want 1", got)
	}
}

func TestHead(t *testing.T) {
	e := newHandlerEnv(t, nil)
	rec := e.do("HEAD", "localhost", "/xapp/large/x.png")
	if rec.Code != 200 || rec.Body.Len() != 0 || rec.Header().Get("Content-Type") != "image/webp" {
		t.Fatalf("status=%d len=%d ct=%q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Type"))
	}
}

func TestMethodNotAllowed(t *testing.T) {
	e := newHandlerEnv(t, nil)
	if rec := e.do("POST", "localhost", "/xapp/large/x.png"); rec.Code != 405 {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestHealthz(t *testing.T) {
	e := newHandlerEnv(t, nil)
	for _, host := range []string{"localhost", "storage.xapp.com"} {
		rec := e.do("GET", host, "/healthz")
		if rec.Code != 200 || rec.Body.String() != "ok" {
			t.Errorf("%s: status=%d body=%q", host, rec.Code, rec.Body.String())
		}
	}
}

// hangStore never answers until the caller's context ends (a stuck S3).
type hangStore struct{}

func (hangStore) Get(ctx context.Context, _ string) (*Object, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (hangStore) Put(ctx context.Context, _ string, _ []byte, _ string) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestHangingDestination(t *testing.T) {
	e := newHandlerEnv(t, hangStore{})
	h := e.h.(*handler)
	h.getTimeout, h.putTimeout = 100*time.Millisecond, 100*time.Millisecond

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- e.do("GET", "localhost", "/xapp/large/x.png") }()
	select {
	case rec := <-done:
		if rec.Code != 200 || rec.Body.String() != "v" || rec.Header().Get("X-Cache") != "MISS" {
			t.Fatalf("status=%d body=%q x-cache=%q", rec.Code, rec.Body.String(), rec.Header().Get("X-Cache"))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("request blocked on a hanging destination")
	}
}
