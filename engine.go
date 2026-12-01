package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"

	imgproxy "github.com/imgproxy/imgproxy/v4"
)

// Result is one rendered response from imgproxy.
type Result struct {
	Status      int
	ContentType string
	Body        []byte
}

// Renderer turns imgproxy processing options + a source URL into an image.
type Renderer interface {
	Render(ctx context.Context, options, srcURL string) (*Result, error)
}

// Engine is imgproxy embedded in-process.
type Engine struct {
	instance   *imgproxy.Imgproxy
	router     http.Handler
	key, salt  []byte
	sigSize    int
	pathPrefix string
}

// NewEngine initialises vips and imgproxy (configured from IMGPROXY_* env vars)
// and registers the src:// scheme backed by the given stores.
func NewEngine(ctx context.Context, stores map[string]Store) (*Engine, error) {
	if err := imgproxy.Init(ctx); err != nil {
		return nil, err
	}
	cfg, err := imgproxy.LoadConfigFromEnv(nil)
	if err != nil {
		imgproxy.Shutdown()
		return nil, err
	}
	// A fallback image must keep the real error status (e.g. 404): with a 200 it
	// would be cached as the variant forever. 0 = use the original status.
	cfg.Handlers.Processing.FallbackImageHTTPCode = 0

	instance, err := imgproxy.New(ctx, cfg)
	if err != nil {
		imgproxy.Shutdown()
		return nil, err
	}
	instance.Fetcher().RegisterProtocol(SourceScheme, &SourceTransport{Stores: stores})

	router, err := instance.BuildRouter()
	if err != nil {
		instance.Close(ctx)
		imgproxy.Shutdown()
		return nil, err
	}

	e := &Engine{
		instance:   instance,
		router:     router,
		sigSize:    cfg.Security.SignatureSize,
		pathPrefix: cfg.Server.PathPrefix,
	}
	if len(cfg.Security.Keys) > 0 && len(cfg.Security.Salts) > 0 {
		e.key, e.salt = cfg.Security.Keys[0], cfg.Security.Salts[0]
	}
	return e, nil
}

// Handler is imgproxy's own router (its full URL API).
func (e *Engine) Handler() http.Handler { return e.router }

// Close stops imgproxy and shuts down vips.
func (e *Engine) Close(ctx context.Context) {
	e.instance.Close(ctx)
	imgproxy.Shutdown()
}

// Render runs one imgproxy request in-process. The request carries no client
// headers, so output never depends on Accept or client hints.
func (e *Engine) Render(ctx context.Context, options, srcURL string) (*Result, error) {
	p := "/" + options + "/" + base64.RawURLEncoding.EncodeToString([]byte(srcURL))
	p = e.pathPrefix + "/" + e.sign(p) + p

	req := httptest.NewRequestWithContext(ctx, http.MethodGet, p, nil)
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)

	return &Result{
		Status:      rec.Code,
		ContentType: rec.Header().Get("Content-Type"),
		Body:        rec.Body.Bytes(),
	}, nil
}

func (e *Engine) sign(path string) string {
	if e.key == nil {
		return "insecure"
	}
	mac := hmac.New(sha256.New, e.key)
	mac.Write(e.salt)
	mac.Write([]byte(path))
	sum := mac.Sum(nil)
	if e.sigSize > 0 && e.sigSize < len(sum) {
		sum = sum[:e.sigSize]
	}
	return base64.RawURLEncoding.EncodeToString(sum)
}
