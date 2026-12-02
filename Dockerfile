# Builder: Go + libvips from apt, compile imagegate (imgproxy is compiled in as a Go library).
FROM golang:1.27.4-trixie AS build

RUN apt-get update \
  && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends libvips-dev \
  && rm -rf /var/lib/apt/lists/*

ENV CGO_ENABLED=1
WORKDIR /src
COPY go.mod go.sum ./
COPY third_party/imgproxy/go.mod third_party/imgproxy/go.sum third_party/imgproxy/
RUN go mod download
COPY . .
ARG VERSION=dev
RUN go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/imagegate .

# Runtime: same Debian release, libvips runtime from apt, the binary and a startup script.
FROM debian:trixie-slim

RUN apt-get update \
  && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    libvips42t64 \
    # Debian ships libheif's codecs as plugins: AVIF encode/decode, HEIC encode/decode
    libheif-plugin-aomenc \
    libheif-plugin-dav1d \
    libheif-plugin-x265 \
    libheif-plugin-libde265 \
    ca-certificates \
    fonts-dejavu-core \
    media-types \
  && rm -rf /var/lib/apt/lists/*

COPY --from=build /out/imagegate /usr/local/bin/imagegate
COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh

RUN useradd -r -u 999 -U imagegate
USER 999

ENV IMAGEGATE_CONFIG=/etc/imagegate/config.yaml
EXPOSE 8080
ENTRYPOINT ["docker-entrypoint.sh"]
