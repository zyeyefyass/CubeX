# syntax=docker/dockerfile:1
# ═════════════════════════════════════════════════════════════════════════════
# CubeX High-Performance Dual-Engine Gateway Dockerfile
# Multi-Arch Support: linux/amd64, linux/arm64, linux/arm/v7 (Beta)
# ═════════════════════════════════════════════════════════════════════════════

# Stage 1: Build Web Frontend
FROM --platform=$BUILDPLATFORM node:22-alpine AS web-builder
WORKDIR /build/web
COPY web/package*.json ./
RUN npm install --no-audit --no-fund
COPY web/ ./
RUN npm run build

# Stage 2: Build Multi-Arch Gateway Daemon (cubexd)
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS server-builder
ENV GOTOOLCHAIN=auto
ARG TARGETOS
ARG TARGETARCH
ARG TARGETVARIANT
WORKDIR /build/gateway
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web-builder /build/cmd/cubexd/dist ./cmd/cubexd/dist
RUN GOARM_VAL="" && \
    if [ "${TARGETARCH}" = "arm" ] && [ "${TARGETVARIANT}" = "v7" ]; then GOARM_VAL="7"; fi && \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} GOARM=${GOARM_VAL} \
    go build -trimpath \
      -gcflags="./...=-l" \
      -gcflags="golang.org/x/...=-l" \
      -gcflags="gopkg.in/...=-l" \
      -gcflags="archive/...=-l" \
      -gcflags="crypto/tls/...=-l" \
      -gcflags="crypto/x509/...=-l" \
      -gcflags="crypto/internal/fips140/...=-l" \
      -gcflags="net/http/...=-l" \
      -ldflags="-s -w -buildid=" -o /out/cubexd ./cmd/cubexd

# Stage 2.5: Select Single-Arch Pre-Compiled Cores (prevents leaking all-arch binaries into runtime layers)
FROM --platform=$BUILDPLATFORM alpine:3.21 AS core-selector
ARG TARGETARCH
ARG TARGETVARIANT
COPY bin/ /tmp/cubex-bin/
RUN CORE_ARCH="${TARGETARCH}" && \
    if [ "${TARGETARCH}" = "arm" ] && [ "${TARGETVARIANT}" = "v7" ]; then CORE_ARCH="armv7"; fi && \
    mkdir -p /out && \
    cp "/tmp/cubex-bin/${CORE_ARCH}/mihomo" /out/mihomo && \
    cp "/tmp/cubex-bin/${CORE_ARCH}/sing-box" /out/sing-box && \
    chmod +x /out/mihomo /out/sing-box

# Stage 3: Minimal Runtime Container
FROM --platform=$TARGETPLATFORM alpine:3.21 AS runtime
ARG CUBEX_VERSION=""

# Install essential network tools for transparent proxy, TUN, and routing (both cores are pure static ELFs)
RUN apk add --no-cache \
    iptables \
    ip6tables \
    nftables \
    iproute2 \
    curl \
    ca-certificates \
    tzdata \
    procps \
    && rm -rf /var/cache/apk/*

ENV TZ=Asia/Shanghai

# OCI Image Brand Annotations & Standard Metadata
LABEL org.opencontainers.image.title="CubeX" \
      org.opencontainers.image.description="CubeX ${CUBEX_VERSION} · 双引擎宿主共生零感网关 · 多架构通用兼容" \
      org.opencontainers.image.vendor="CubeX Lab" \
      org.opencontainers.image.version="${CUBEX_VERSION}" \
      org.opencontainers.image.url="https://hub.docker.com/r/fyasshole/cubex" \
      org.opencontainers.image.source="https://github.com/zyeyefyass/CubeX" \
      org.opencontainers.image.icon="https://raw.githubusercontent.com/zyeyefyass/CubeX/main/assets/logo.png"

WORKDIR /app

# Create necessary directories (v10.0 unified /app/store + legacy /app/data & /app/etc compatibility)
RUN mkdir -p /app/bin /app/store /app/etc /app/data /app/defaults/etc /app/defaults/data

# Copy built Gateway Daemon & single-arch pre-compiled Cores (mihomo & sing-box)
COPY --from=server-builder /out/cubexd /app/bin/cubexd
COPY --from=core-selector /out/mihomo /app/bin/mihomo
COPY --from=core-selector /out/sing-box /app/bin/sing-box
COPY meta.json /app/meta.json

# Copy default configurations, rulesets (MRS / SRS) and geodata
COPY etc/GeoIP.dat etc/geosite.dat /app/defaults/etc/
COPY etc/rules/ /app/defaults/etc/rules/
COPY packaging/defaults/data/ /app/defaults/data/

# Copy Entrypoint
COPY scripts/docker/entrypoint.sh /app/entrypoint.sh

RUN chmod +x /app/bin/cubexd /app/entrypoint.sh

# Web UI & TProxy / Mixed / REST API ports
EXPOSE 2026 7890 7891 7892 7893 7894 7895 9090 1053/udp 1053/tcp

# Single-directory store volume (v10.0+). Legacy -v host:/app/data -v host:/app/etc bind mounts
# remain 100% supported; omitting /app/data & /app/etc from VOLUME prevents anonymous-mount EBUSY
# when entrypoint.sh symlinks /app/data -> /app/store/data and /app/etc -> /app/store/etc.
VOLUME ["/app/store"]

ENTRYPOINT ["/app/entrypoint.sh"]
