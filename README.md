# imagegate

An image server for presets with a cache. It embeds [imgproxy](https://github.com/imgproxy/imgproxy)
v4 (libvips) as a library. On the first request it renders a variant from the original, then
serves the stored copy.

```
GET storage.xapp.com/large/image1.png      (host bound to pipeline "xapp")
GET localhost:8080/xapp/large/image1.png   (any host: /<pipeline>/<preset>/<key>)
```

1. Pick the pipeline: by `Host` if it's in some pipeline's `hosts`, otherwise by the first path segment.
2. The preset must be in that pipeline's `presets`. The key rejects `.`/`..`/empty segments and NUL (400).
3. If the pipeline has a `destination`, look up `<preset>/<key>` there. Found → `X-Cache: HIT`.
4. Otherwise imgproxy renders `src://<source>/<key>` with the preset's options. A 200 is written to the
   destination (`X-Cache: MISS`). Without a destination, nothing is stored (`X-Cache: BYPASS`).
   Concurrent misses for the same variant share one render. A failed write is logged, and the
   image is still served. Errors from imgproxy (e.g. a 404 for a missing original) pass through
   and are never stored.

`/healthz` answers `ok` on any host.

## Install

Homebrew (macOS/Linux; builds from source against Homebrew's libvips):

```
brew tap remreren/imagegate-go https://github.com/remreren/imagegate-go
brew install imagegate-go
imagegate serve -config config.yaml
imagegate render -options rs:fit:320:320/f:webp photo.jpg
```

Docker (linux/amd64): `ghcr.io/remreren/imagegate-go:latest` or `:X.Y.Z`. It runs `imagegate serve`
with the config at `/etc/imagegate/config.yaml`:

```
docker run -p 8080:8080 -v ./config.yaml:/etc/imagegate/config.yaml:ro ghcr.io/remreren/imagegate-go:latest
```

Releases: every push to main tags `vX.Y.Z` from the commit messages since the last tag (`feat:` minor,
`fix:`/others patch, `!` major). It then pushes the image, creates a GitHub release and commits
`Formula/imagegate-go.rb`. To choose a version yourself, run the release workflow by hand with
`version` set, e.g. `gh workflow run release.yml -f version=v1.0.0`. A version with a suffix (`v1.1.0-rc1`)
is a prerelease: no `latest` tag and no formula update.

## Config

See [config.example.yaml](config.example.yaml). `${VAR}` is expanded from the environment. Path:
`-config` flag or `IMAGEGATE_CONFIG` (default `config.yaml`).

- `storages`: `type: fs` (`root`) or `type: s3` (`bucket`, `prefix`, `region`, `endpoint`,
  `access_key`, `secret_key`, `path_style`). Each storage has its own credentials. Without keys, the
  default AWS credential chain is used.
- `presets`: name → imgproxy processing options, e.g. `rs:fit:320:320/q:75/f:webp`. Any option from
  <https://docs.imgproxy.net/usage/processing> works.
- `pipelines`: `source` (required), `destination` (optional = no caching), `presets` (optional =
  all), `hosts` (optional), `cache_control` (default `public, max-age=31536000, immutable`).
  Pipelines can't share a destination storage; use two storages on one bucket with different
  `prefix`es instead.
- `imgproxy_listen`: optional second listener with imgproxy's own URL API (uncached). It can read
  our storages as `src://<storage>/<key>`. Set `IMGPROXY_KEY`/`IMGPROXY_SALT` to require signed URLs there.

All `IMGPROXY_*` environment variables work as in imgproxy (limits, watermark, signing, …).
Logs are JSON. imgproxy's are too, unless `IMGPROXY_LOG_FORMAT` says otherwise.

### Behaviour to know

- Variants are stored at the readable path `<preset>/<key>`, keeping the original's file name even
  when the preset changes the format. The real content type is kept alongside: S3 object metadata,
  or a `<file>.meta` sidecar on fs.
- Output doesn't depend on the client's `Accept` header (no auto-WebP/AVIF), so one preset is one
  file. Set the format in the preset.
- Changing a preset doesn't touch stored variants. Delete `<preset>/` in the destination, or use a new
  preset name.
- A configured imgproxy fallback image (`IMGPROXY_FALLBACK_IMAGE_*`) is always served with the
  real error status (e.g. 404), so it's never cached. `IMGPROXY_FALLBACK_IMAGE_HTTP_CODE` is ignored.
- Destination reads time out after 3 s (treated as a miss) and writes after 30 s (logged), so a
  stuck S3 slows a request down but never blocks it.
- v1 storages: fs and S3. Azure Blob would be another `Store` implementation.

## Development

imgproxy v4 can't be fetched as a Go module (its testdata has file names Go refuses), so it's a git
submodule pinned to `v4.0.26` under `third_party/imgproxy`, wired in with a `replace`. It is not modified.

```sh
git submodule update --init
brew install vips
export PKG_CONFIG_PATH="$(brew --prefix libarchive)/lib/pkgconfig"   # vips.pc needs keg-only libarchive
go test ./...
go run . -config config.local.yaml
```

Go fetches the toolchain imgproxy needs (1.27.4) on its own.

End-to-end with Docker (SeaweedFS as S3, both pipeline directions, needs the `vips` CLI):

```sh
scripts/smoke.sh && docker compose down -v
```
