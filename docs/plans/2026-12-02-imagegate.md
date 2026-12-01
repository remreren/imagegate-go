# imagegate Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A Go image server that answers `/<pipeline>/<preset>/<key>` (or `/<preset>/<key>` on
a host bound to a pipeline). It reads the original from the pipeline's source storage,
transforms it with imgproxy's full feature set on libvips, and (if the pipeline has a
destination) writes the variant there at a readable path. On the next request, it serves the
stored variant.

**Architecture:** One binary that embeds imgproxy v4 as a library (`imgproxy.New` +
`BuildRouter`). Presets are imgproxy processing-option strings, so every imgproxy feature is
available. A custom `src://<storage>/<key>` scheme is registered on imgproxy's fetcher, so
imgproxy reads originals through our own storage layer, with separate credentials per storage.
Our HTTP handler picks the pipeline (by `Host` or the first path segment), checks the
destination, calls imgproxy in-process on a miss, and writes the result back.

**Tech Stack:** Go (toolchain from imgproxy's go.mod, currently 1.27.4, fetched automatically
via `GOTOOLCHAIN=auto`), `github.com/imgproxy/imgproxy/v4` v4.0.26, libvips (brew 8.18.8 locally;
`ghcr.io/imgproxy/imgproxy-base:v4.1.15` in Docker), `aws-sdk-go-v2` + `service/s3` (same
versions imgproxy pins), `golang.org/x/sync/singleflight`, `gopkg.in/yaml.v3`, `log/slog` JSON.

**Spec:** the "Design" section below (agreed in conversation 2026-12-02; research in
`../../../image-transform-services-report.md`).

## Design

**Pipelines** are named source → (optional) destination + presets. They are addressed two ways:

| Request | Pipeline from | Path shape |
|---|---|---|
| `storage.xapp.com/large/image1.png` | `Host` is in a pipeline's `hosts` | `/<preset>/<key>` |
| `localhost:8080/xapp/large/image1.png` (any other host) | first path segment | `/<pipeline>/<preset>/<key>` |

The mode is decided by the host alone, so pipeline and preset names never clash. No network
rewrite is needed. Ingress can pass the public host through, or rewrite to the path form.

**Request flow** (`GET`/`HEAD`):

```
 1. pipeline = by host (lowercased, port stripped) or by first segment      → 404 if none
 2. preset   = next segment, must be in the pipeline's presets              → 404 if not
 3. key      = the rest ("..", ".", empty, leading "/", NUL → 400)
 4. destination set?  dest.Get("<preset>/<key>") → hit: 200, X-Cache: HIT
 5. miss (singleflight on "<pipeline>|<preset>/<key>"):
      engine.Render(preset options, SourceURL(pipeline.source, key))
      status 200 and destination set → dest.Put("<preset>/<key>", body, contentType)
      (a failed Put is logged, the response is still 200)
    response: X-Cache: MISS (or BYPASS when the pipeline has no destination)
 6. engine non-200 → the same status passed through, nothing stored
```

- **Destination layout** is readable: `<preset>/<key>` under the destination storage's own
  `prefix`. Two pipelines can't share the same destination storage; config validation rejects
  it. Use two storages on one bucket with different prefixes instead.
- **Deterministic output:** the internal imgproxy request is built fresh, without client headers
  (no `Accept`, no client hints). One preset therefore always gives one format; presets set
  `f:webp` etc. explicitly.
- **Changing a preset** doesn't invalidate old variants. Delete `<preset>/` in the cache or rename
  the preset (documented in the README, no code).
- `/healthz` is answered for any host; `healthz` is reserved as a pipeline and preset name.
- **Optional full imgproxy API:** with `imgproxy_listen` set, imgproxy's own router serves on a
  second port. It is uncached, and it can read our storages via `src://`. It's signed when
  `IMGPROXY_KEY`/`IMGPROXY_SALT` are set; all other `IMGPROXY_*` env vars work as in imgproxy.

**Config** (`config.yaml`; `${VAR}` is expanded from the environment before parsing):

```yaml
listen: ":8080"
imgproxy_listen: ""                 # e.g. ":8081" to expose imgproxy's own API
storages:
  x-originals: {type: s3, bucket: bucket1, region: eu-central-1, endpoint: "http://localhost:8333",
                access_key: "${X_S3_KEY}", secret_key: "${X_S3_SECRET}", path_style: true}
  x-variants:  {type: fs, root: ./data/x-variants}
  y-originals: {type: fs, root: ./data/y-originals}
  y-variants:  {type: s3, bucket: variants, prefix: yapp, region: eu-central-1, endpoint: "http://localhost:8333",
                access_key: "${X_S3_KEY}", secret_key: "${X_S3_SECRET}", path_style: true}
presets:
  large: "rs:fit:1600:1600/q:80"
  small: "rs:fit:320:320/q:75/f:webp"
pipelines:
  xapp:
    source: x-originals
    destination: x-variants          # optional; omitted = no caching
    presets: [large, small]          # optional; omitted = all presets
    hosts: [storage.xapp.com]        # optional; enables /<preset>/<key> on these hosts
    cache_control: "public, max-age=31536000, immutable"   # optional, this is the default
  yapp:
    source: y-originals
    destination: y-variants
    hosts: [storage.yapp.com]
  ypreview:                          # same originals, no caching, path form only
    source: y-originals
    presets: [small]
```

Storage types in v1: `fs`, `s3` (Azure later, via the same `Store` interface).

## Global Constraints

- New, separate git repo at `/Users/eeren/repos/homelab-iac/imagegate`, module path `imagegate`.
- Nothing in `k3s/` or `platform/` is touched. Testing is local only (`go test`, `go run`,
  Docker Compose).
- Unmodified upstream imgproxy, used as a dependency only. No fork, no vendored patches.
- Logs: `slog` JSON to stdout.
- Commits use explicit paths (`git add <files>`); the user pushes.
- Response header `X-Cache` takes exactly `HIT`, `MISS` or `BYPASS`.

## Review Focus

1. Path traversal: `/large/../../etc/passwd`, `/large/%2e%2e/x` and absolute keys → 400. The fs
   store also refuses keys that resolve outside its root (Task 2, Task 5 tests).
2. Missing original → 404 from imgproxy is passed through, and nothing is written to the cache
   (Task 5 test).
3. Keys with spaces, `+`, `#`-safe unicode (`photos/my café.png`) reach the source unchanged and
   land at the same readable cache path (Task 3, Task 5 tests).
4. Cache write fails (fs root read-only, S3 down) → still 200 with the image, error logged
   (Task 5 test).
5. Ten concurrent first requests for one variant → one `Render` call (Task 5 test).

---

### Task 1: Scaffold + config

**Files:**
- Create: `go.mod`, `.gitignore` (`/data/`, `/imagegate`), `config.go`, `config_test.go`,
  `config.example.yaml` (the YAML in Design)

**Interfaces:**
- Produces:
  - `type StorageConfig struct { Type, Root, Bucket, Prefix, Region, Endpoint, AccessKey, SecretKey string; PathStyle bool }` (yaml tags snake_case)
  - `type PipelineConfig struct { Source, Destination string; Presets, Hosts []string; CacheControl string }`
  - `type Config struct { Listen, ImgproxyListen string; Storages map[string]StorageConfig; Presets map[string]string; Pipelines map[string]PipelineConfig }`
  - `func LoadConfig(path string) (*Config, error)`: read, `os.ExpandEnv`, strict YAML decode
    (`KnownFields(true)`), apply defaults (`Listen=":8080"`, `CacheControl="public, max-age=31536000, immutable"`, pipeline `Presets` empty → all names, sorted), `Validate()`
  - `func (c *Config) Validate() error`

- [ ] **Step 1:** `git init`, `go mod init imagegate`.
- [ ] **Step 2: Write failing tests** in `config_test.go`:
  - `TestLoadConfigExample`: loads `config.example.yaml` with `X_S3_KEY=k X_S3_SECRET=s` set;
    `Storages["x-originals"].AccessKey == "k"`, `Pipelines["yapp"].Presets == []string{"large","small"}`,
    `Pipelines["xapp"].CacheControl == "public, max-age=31536000, immutable"`,
    `Pipelines["ypreview"].Destination == ""`.
  - `TestValidateErrors` (table): each case must return an error containing the quoted text:
    unknown source storage → `unknown storage`; unknown destination storage → `unknown storage`;
    pipeline preset not in presets → `unknown preset`; preset or pipeline name `Big!` →
    `invalid name` (allowed: `^[a-z0-9][a-z0-9_-]*$`); preset or pipeline named `healthz` →
    `reserved`; empty preset value → `empty preset`; same host on two pipelines
    (case-insensitive) → `duplicate host`; two pipelines with the same destination →
    `shared destination`; storage type `azure` → `unsupported storage type`; fs without `root` /
    s3 without `bucket` → `missing`; pipeline without `source` → `missing`; unknown YAML field → error.
- [ ] **Step 3:** run `go test ./...`. Expected: FAIL (undefined).
- [ ] **Step 4:** implement `config.go`. Hosts are stored lowercased.
- [ ] **Step 5:** `go test ./...`. Expected: PASS.
- [ ] **Step 6:** commit `go.mod .gitignore config.go config_test.go config.example.yaml docs/plans/2026-12-02-imagegate.md`, message `feat: config loading and validation`.

### Task 2: Stores (fs, s3)

**Files:**
- Create: `store.go`, `store_fs.go`, `store_s3.go`, `store_fs_test.go`

**Interfaces:**
- Consumes: `StorageConfig` (Task 1)
- Produces:
  - `var ErrNotFound = errors.New("not found")`
  - `type Object struct { Body io.ReadCloser; Size int64; ContentType string }`
  - `type Store interface { Get(ctx context.Context, key string) (*Object, error); Put(ctx context.Context, key string, data []byte, contentType string) error }`
  - `func NewStore(ctx context.Context, cfg StorageConfig) (Store, error)`
  - `func NewStores(ctx context.Context, cfgs map[string]StorageConfig) (map[string]Store, error)`

- [ ] **Step 1: Write failing tests** in `store_fs_test.go` (with `t.TempDir()` as the root):
  - `TestFSPutGet`: `Put("large/a b/café.png", []byte("x"), "image/png")`, then `Get` returns
    body `x`, `ContentType == "image/png"`, `Size == 1`; the file exists at
    `<root>/large/a b/café.png`.
  - `TestFSGetMissing`: `errors.Is(err, ErrNotFound)`.
  - `TestFSRejectsEscape`: `Get("../x")` and `Put("../../x", …)` return an error and create
    nothing outside root.
  - `TestFSContentTypeFallback`: a file placed by hand without a sidecar → `ContentType` from
    `mime.TypeByExtension`, else `application/octet-stream`.
- [ ] **Step 2:** `go test ./...`. Expected: FAIL.
- [ ] **Step 3:** implement:
  - fs: the path is `filepath.Join(root, filepath.FromSlash(key))` and must stay under `root`
    (`filepath.Rel` check). `Put` writes `<file>.tmp-<rand>` then renames (atomic), and writes the
    content type to the sidecar `<file>.meta` (plain text). `Get` reads the sidecar if present.
  - s3: an `aws-sdk-go-v2` client from cfg (static credentials when keys are set, otherwise the
    default chain; `BaseEndpoint` when `Endpoint` is set; `UsePathStyle`). The key is
    `path.Join(prefix, key)`. `NoSuchKey`/404 → `ErrNotFound`. `Put` sets `ContentType`.
- [ ] **Step 4:** `go test ./...`. Expected: PASS. (S3 is covered by the Task 7 smoke test.)
- [ ] **Step 5:** commit `store.go store_fs.go store_s3.go store_fs_test.go go.mod go.sum`, message `feat: fs and s3 stores`.

### Task 3: `src://` round tripper

**Files:**
- Create: `source.go`, `source_test.go`

**Interfaces:**
- Consumes: `Store`, `ErrNotFound` (Task 2)
- Produces:
  - `const SourceScheme = "src"`
  - `func SourceURL(storage, key string) string`: returns `src://<storage>/<key>`, with key
    segments escaped via `url.PathEscape`
  - `type SourceTransport struct { Stores map[string]Store }` implementing `http.RoundTripper`

- [ ] **Step 1: Write failing tests** `source_test.go` (fs store in a temp dir, with
  `photos/my café.png` = `"img"`):
  - `TestRoundTripOK`: build `http.NewRequest("GET", SourceURL("s", "photos/my café.png"), nil)`,
    `RoundTrip` → 200, body `img`, `Content-Length` 3, `Content-Type` set.
  - `TestRoundTripNotFound` → 404 response (not a Go error).
  - `TestRoundTripUnknownStorage` → 404.
  - `TestRoundTripStoreError` (fake store returning a plain error) → 502.
- [ ] **Step 2:** `go test ./...`. Expected: FAIL.
- [ ] **Step 3:** implement. Storage = `req.URL.Host`, key = `strings.TrimPrefix(req.URL.Path, "/")`
  (already unescaped by `url.Parse`). The response carries `Request: req`, `Proto: "HTTP/1.1"`,
  `ProtoMajor: 1`, `ProtoMinor: 1`, and `Header` with `Content-Type`/`Content-Length`.
- [ ] **Step 4:** `go test ./...`. Expected: PASS.
- [ ] **Step 5:** commit `source.go source_test.go`, message `feat: src:// source transport`.

### Task 4: Engine (embedded imgproxy)

**Files:**
- Create: `engine.go`, `engine_test.go`, `testdata/` (generated in the test, not committed)

**Interfaces:**
- Consumes: `SourceTransport`, `SourceScheme`, `SourceURL` (Task 3)
- Produces:
  - `type Result struct { Status int; ContentType string; Body []byte }`
  - `type Renderer interface { Render(ctx context.Context, options, srcURL string) (*Result, error) }`
  - `type Engine struct { … }` implementing `Renderer`
  - `func NewEngine(ctx context.Context, stores map[string]Store) (*Engine, error)`: runs
    `imgproxy.Init(ctx)`, `cfg, err := imgproxy.LoadConfigFromEnv(nil)`, `imgproxy.New(ctx, cfg)`,
    `instance.Fetcher().RegisterProtocol(SourceScheme, &SourceTransport{Stores: stores})`,
    `instance.BuildRouter()`, and keeps the router
  - `func (e *Engine) Handler() http.Handler`: imgproxy's router (for `imgproxy_listen`)
  - `func (e *Engine) Close(ctx context.Context)`: `instance.Close(ctx)` then `imgproxy.Shutdown()`

- [ ] **Step 1: Write failing tests** in `engine_test.go`. `TestMain` creates one engine for the
  package (vips init is global). Fixture: a 400×300 PNG made with `image/png` into an fs store
  `orig` (key `a/pic one.png`).
  - `TestRenderResize`: `Render(ctx, "rs:fit:100:100/f:webp", SourceURL("orig","a/pic one.png"))`
    → Status 200, ContentType `image/webp`, and decoding the result (`golang.org/x/image/webp`)
    gives width 100, height 75.
  - `TestRenderMissing`: missing key → Status 404, no Go error.
  - `TestRenderSigned`: with `IMGPROXY_KEY`/`IMGPROXY_SALT` set (hex `"736563726574"` / `"68656c6c6f"`)
    before `NewEngine` in a subtest-specific engine, Render still returns 200. If a second
    engine in one process is impossible because of vips globals, test `signPath` against
    imgproxy's documented example vector instead.
- [ ] **Step 2:** `go test ./...`. Expected: FAIL.
- [ ] **Step 3:** implement `Render`. Path =
  `"/" + sig + "/" + options + "/" + base64.RawURLEncoding.EncodeToString([]byte(srcURL))`,
  where `sig` = `signPath(path-after-sig)` if `IMGPROXY_KEY` and `IMGPROXY_SALT` are set
  (HMAC-SHA256(key, salt+path), RawURL base64), else `"insecure"`. Prefix
  `IMGPROXY_PATH_PREFIX` if set. Build `httptest.NewRequestWithContext(ctx, GET, path, nil)` with
  no extra headers, serve it into `httptest.NewRecorder()`, and return status, `Content-Type`
  and body.
- [ ] **Step 4:** `go test ./...` (needs `brew install vips`; `pkg-config --modversion vips` →
  8.18.8). Expected: PASS.
- [ ] **Step 5:** commit `engine.go engine_test.go go.mod go.sum`, message `feat: embedded imgproxy engine`.

### Task 5: HTTP handler (routing, cache, singleflight)

**Files:**
- Create: `handler.go`, `handler_test.go`

**Interfaces:**
- Consumes: `Config`/`PipelineConfig` (Task 1), `Store`, `ErrNotFound` (Task 2), `SourceURL` (Task 3),
  `Renderer`, `Result` (Task 4)
- Produces:
  - `func NewHandler(cfg *Config, stores map[string]Store, r Renderer, log *slog.Logger) http.Handler`

- [ ] **Step 1: Write failing tests** in `handler_test.go`, using a fake `Renderer` (counts calls,
  returns `Result{200,"image/webp",[]byte("v")}`, or a configured status), fs stores in temp
  dirs, and config built in code (pipeline `xapp`: hosts `storage.xapp.com`, source `src`,
  destination `cache`, presets `large`, `small`; pipeline `nocache`: source `src`, no
  destination, presets `small`):
  - `TestMissThenHit`: 1st GET `Host: storage.xapp.com`, `/large/image1.png` → 200, body `v`,
    `X-Cache: MISS`, `Content-Type: image/webp`, `Cache-Control` = default; `<cacheRoot>/large/image1.png`
    exists. 2nd GET → `X-Cache: HIT`, renderer calls still 1.
  - `TestPathForm`: `Host: localhost:8080`, `/xapp/large/image1.png` → 200, and it shares the cache
    entry with the host form (a host-form request first, then a path-form one → `HIT`).
  - `TestRenderArgs`: the fake receives options = the preset string, srcURL = `SourceURL("src","image1.png")`.
  - `TestHostCaseAndPort`: `Host: Storage.XApp.com:8080` matches.
  - `TestNoDestinationBypass`: `/nocache/small/x.png` → `X-Cache: BYPASS`, two GETs → 2 renders.
  - `TestUnknownPipeline` (`localhost`, `/nope/large/x.png`) → 404; `TestUnknownPreset`
    (`/xapp/huge/x.png`) → 404; `TestPresetNotAllowed` (`/nocache/large/x.png`) → 404.
  - `TestBadKeys` (table) → 400: `/large/`, `/large/../x`, `/large/a/../../x`,
    `/large/%2e%2e/x`, `/large//abs`, a path containing `%00`.
  - `TestUnicodeKey`: `/large/photos/my%20caf%C3%A9.png` → srcURL = `SourceURL("src","photos/my café.png")`
    and the cache file is at `large/photos/my café.png`.
  - `TestRenderErrorPassthrough`: the fake returns 404 → response 404, nothing in the cache;
    the fake returns a Go error → 502.
  - `TestCacheWriteFailure`: cache store whose `Put` fails → 200, body `v`, `X-Cache: MISS`.
  - `TestSingleflight`: the fake blocks until 10 goroutines have issued the request → renderer calls == 1, all 10 get 200.
  - `TestHead`: HEAD → 200, headers set, empty body. `TestMethodNotAllowed`: POST → 405.
  - `TestHealthz`: `/healthz` with any Host → 200 `ok`.
- [ ] **Step 2:** `go test ./...`. Expected: FAIL.
- [ ] **Step 3:** implement. A host → pipeline map is built once in `NewHandler`. Key
  validation runs on `r.URL.Path` after splitting off pipeline/preset: reject empty, a leading
  `/`, any segment `.` or `..`, and NUL; otherwise the key is used as-is (no `path.Clean`
  rewriting). Cache key = `preset + "/" + key`. Singleflight group key =
  `pipeline + "|" + cacheKey`; the shared value is `*Result`, and the destination `Put` happens
  inside the flight (one write). `Content-Length` is set from the body. Log one line per
  request: pipeline, preset, key, status, x_cache, duration_ms.
- [ ] **Step 4:** `go test ./...`. Expected: PASS.
- [ ] **Step 5:** commit `handler.go handler_test.go`, message `feat: preset routing with cache`.

### Task 6: main wiring

**Files:**
- Create: `main.go`

**Interfaces:**
- Consumes: `LoadConfig`, `NewStores`, `NewEngine`, `Engine.Handler`, `Engine.Close`, `NewHandler`

- [ ] **Step 1:** implement `main`:
  - flag `-config` (default `config.yaml`, env `IMAGEGATE_CONFIG` overrides)
  - JSON `slog` default logger
  - `signal.NotifyContext` for SIGINT/SIGTERM
  - load config → stores → engine → handler
  - `http.Server` on `Listen`, plus a second server on `ImgproxyListen` when set (log a warning
    if `IMGPROXY_KEY` is unset)
  - on signal, `Shutdown` with a 10 s timeout, then `engine.Close`
  - exit code 1 on startup errors
- [ ] **Step 2:** run locally, with an fs-only config (`/tmp`-free: use `./data/`). Steps:
  `mkdir -p data/y-originals && cp <any png> data/y-originals/image1.png`, write `config.local.yaml`
  (pipeline `yapp`, source `y-originals` fs, destination `y-variants` fs `./data/y-variants`),
  `go run . -config config.local.yaml`.
  Then `curl -sD- -o /dev/null localhost:8080/yapp/small/image1.png` twice. Expected: `200`,
  `X-Cache: MISS`, then `X-Cache: HIT`; the file `data/y-variants/small/image1.png` exists.
- [ ] **Step 3:** commit `main.go`, message `feat: main wiring and graceful shutdown`
  (`config.local.yaml` stays untracked: add it to `.gitignore` in this commit).

### Task 7: Docker, Compose, smoke test, README

**Files:**
- Create: `Dockerfile`, `compose.yaml`, `scripts/smoke.sh`, `README.md`
- Modify: `config.example.yaml` only if the smoke setup shows a mistake in it

**Interfaces:**
- Consumes: the binary from Task 6, `config.example.yaml` (Task 1)

- [ ] **Step 1: Dockerfile:** mirror upstream `docker/Dockerfile` at the v4.0.26 tag. Build stage
  `ghcr.io/imgproxy/imgproxy-base:v4.1.15`, `CGO_ENABLED=1 go build -o /opt/imgproxy/bin/imagegate .`.
  Final stage = upstream's final stage (same base and packages, copy of `/opt/imgproxy`),
  `ENTRYPOINT ["imagegate"]`, `EXPOSE 8080`, non-root user as upstream.
- [ ] **Step 2: compose.yaml:**
  - `seaweedfs` = `chrislusf/seaweedfs:4.55` running `server -s3 -dir=/data`, with the S3 port
    `8333` published
  - `imagegate` built from `.`, port `8080`, `config.example.yaml` mounted as
    `/etc/imagegate/config.yaml`, `./data` mounted at `/data`
  - env `X_S3_KEY=any` and `X_S3_SECRET=any`
  - compose-specific endpoint `http://seaweedfs:8333` via a `config.compose.yaml` copy of the
    example (fs roots under `/data`)
- [ ] **Step 3: scripts/smoke.sh** (bash, `set -euo pipefail`). Uses `curl --aws-sigv4 "aws:amz:eu-central-1:s3" --user any:any`
  for S3 calls. It:
  1. starts compose and waits for `/healthz`
  2. creates buckets `bucket1` and `variants`
  3. uploads a generated PNG to `bucket1/image1.png` and copies one to `data/y-originals/image1.png`
  4. asserts, printing PASS/FAIL per line and exiting non-zero on any FAIL:
     - xapp (`Host: storage.xapp.com`, `/large/image1.png`) → MISS then HIT;
       `data/x-variants/large/image1.png` exists
     - yapp (path form `/yapp/small/image1.png`) → MISS then HIT; HEAD
       `variants/yapp/small/image1.png` on S3 → 200
     - `/xapp/small/image1.png` → `Content-Type: image/webp`
     - `/ypreview/small/image1.png` → `X-Cache: BYPASS`
     - `/nope/large/x.png` → 404; `/xapp/large/missing.png` → 404; `/xapp/large/..%2fx` → 400
- [ ] **Step 4:** run `scripts/smoke.sh`. Expected: all PASS. Then `docker compose down`.
- [ ] **Step 5: README.md:** what it is; pipelines and the two URL forms; the request flow; the config reference (the example
  YAML); presets = imgproxy options (link to docs.imgproxy.net/usage/processing); `IMGPROXY_*`
  env vars apply; the optional `imgproxy_listen`; running locally (brew vips, `go run`, smoke
  script); changing a preset = delete `<preset>/` in the cache or rename it; limits (no Azure
  yet, no auto-format by `Accept`).
- [ ] **Step 6:** commit `Dockerfile compose.yaml config.compose.yaml scripts/smoke.sh README.md`, message `feat: docker image, compose smoke test, readme`.
