# syntax=docker/dockerfile:1

# Build GPUI and the Go tray on Debian for a portable glibc baseline.
ARG GO_VERSION=1.27.1

FROM rust:1-slim-bookworm AS build

ARG GO_VERSION

RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        ca-certificates \
        curl \
        build-essential \
        libxkbcommon-x11-dev \
        libxcb1-dev \
        libfontconfig1-dev \
        libfreetype6-dev \
        pkg-config \
        libgl1-mesa-dev \
        libwayland-dev \
        libxkbcommon-dev \
        libx11-dev \
        libxcursor-dev \
        libxi-dev \
        libxrandr-dev \
        libxinerama-dev \
        libxxf86vm-dev \
    && rm -rf /var/lib/apt/lists/*

# Install Go here rather than inheriting the much larger golang image.
RUN set -eux; \
    arch="$(dpkg --print-architecture)"; \
    case "$arch" in \
        amd64|arm64|s390x|riscv64) ;; \
        armhf) arch=armv6l ;; \
        i386) arch=386 ;; \
        ppc64el) arch=ppc64le ;; \
        *) echo "unsupported architecture: $arch" >&2; exit 1 ;; \
    esac; \
    curl -fsSL "https://go.dev/dl/go${GO_VERSION}.linux-${arch}.tar.gz" -o /tmp/go.tar.gz; \
    tar -C /usr/local -xzf /tmp/go.tar.gz; \
    rm /tmp/go.tar.gz

ENV PATH=/usr/local/go/bin:$PATH

WORKDIR /src

# Keep the module download in its own layer.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN ./build-linux.sh \
        -trimpath \
        -buildvcs=false \
        -o /out/proxy-router \
        .

# Export the binary with:
#   podman build --output type=local,dest="$HOME/.local/bin" .
FROM scratch AS artifact
COPY --from=build /out/proxy-router /proxy-router
