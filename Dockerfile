# Mirrors imgproxy's docker/Dockerfile (v4.0.26): build on imgproxy-base (libvips + Go),
# run on the same slim Ubuntu with only the runtime libs.
ARG BASE_IMAGE_VERSION="v4.1.15"

FROM ghcr.io/imgproxy/imgproxy-base:${BASE_IMAGE_VERSION} AS build

ENV CGO_ENABLED=1
WORKDIR /src
COPY go.mod go.sum ./
COPY third_party/imgproxy/go.mod third_party/imgproxy/go.sum third_party/imgproxy/
RUN bash -c "go mod download"
COPY . .
# imgproxy-base exports PKG_CONFIG_PATH etc. via BASH_ENV, so build through bash
RUN bash -c 'go build -v -ldflags "-s -w" -o /opt/imgproxy/bin/imagegate .'

FROM public.ecr.aws/ubuntu/ubuntu:26.04

RUN apt-get update \
  && apt-get upgrade -y \
  && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
  ca-certificates \
  libstdc++6 \
  fontconfig-config \
  fonts-dejavu-core \
  media-types \
  && rm -rf /var/lib/apt/lists/* \
  && rm -rf /usr/bin/pebble /var/lib/pebble

COPY --from=build /opt/imgproxy/bin/imagegate /opt/imgproxy/bin/
COPY --from=build /opt/imgproxy/lib /opt/imgproxy/lib
RUN ln -s /opt/imgproxy/bin/imagegate /usr/local/bin/imagegate
COPY third_party/imgproxy/NOTICE /opt/imgproxy/share/doc/

ENV VIPS_WARNING=0
ENV MALLOC_ARENA_MAX=2
ENV FONTCONFIG_PATH="/etc/fonts"
ENV IMAGEGATE_CONFIG=/etc/imagegate/config.yaml

RUN groupadd -r imagegate \
  && useradd -r -u 999 -g imagegate imagegate \
  && mkdir -p /var/cache/fontconfig \
  && chmod 777 /var/cache/fontconfig
USER 999

ENTRYPOINT ["imagegate"]
EXPOSE 8080
