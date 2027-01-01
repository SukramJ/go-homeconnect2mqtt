# SPDX-License-Identifier: MIT
# Copyright (C) 2026 The go-homeconnect2mqtt Authors.
# Multi-stage build: cgo + OpenSSL + -tags tlspsk, like the add-on image, so
# the standalone image supports BOTH AES (ws://host:80) and TLS-PSK
# (wss://host:443, older appliances) — see docs/01-protocol.md §4. The
# runtime is Alpine (musl + the OpenSSL libraries the binary links), running
# as uid 65532 like the distroless image it replaces.
# mapping.yaml and the two templates lie beside the binary in /app, not
# embedded in it, so they can be changed without a rebuild. config.yaml and
# devices.yaml of the installation belong into the volume /config.

# ---------- Stage 1: build ----------
FROM golang:1.27.5-alpine AS builder
WORKDIR /src
# TLS-PSK needs cgo + OpenSSL (Go's crypto/tls has no external-PSK ciphers).
RUN apk add --no-cache build-base openssl-dev pkgconf
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_DATE=unknown
ENV CGO_ENABLED=1
RUN go build -trimpath -tags tlspsk \
      -ldflags="-s -w \
        -X github.com/SukramJ/go-homeconnect2mqtt/internal/version.Version=${VERSION} \
        -X github.com/SukramJ/go-homeconnect2mqtt/internal/version.Commit=${COMMIT} \
        -X github.com/SukramJ/go-homeconnect2mqtt/internal/version.BuildDate=${BUILD_DATE}" \
      -o /out/homeconnect2mqtt ./cmd/homeconnect2mqtt && \
    go build -trimpath -tags tlspsk \
      -ldflags="-s -w \
        -X github.com/SukramJ/go-homeconnect2mqtt/internal/version.Version=${VERSION} \
        -X github.com/SukramJ/go-homeconnect2mqtt/internal/version.Commit=${COMMIT} \
        -X github.com/SukramJ/go-homeconnect2mqtt/internal/version.BuildDate=${BUILD_DATE}" \
      -o /out/hc-util ./cmd/hc-util && \
    mkdir /out/data

# ---------- Stage 2: runtime ----------
FROM alpine:3.25
# OpenSSL runtime libs for the TLS-PSK transport; CA certificates for the
# broker's TLS; the nonroot user (65532) of the former distroless image.
RUN apk add --no-cache libssl3 libcrypto3 ca-certificates && \
    addgroup -S -g 65532 nonroot && \
    adduser -S -D -H -u 65532 -G nonroot -h /home/nonroot nonroot
WORKDIR /app
COPY --from=builder /out/homeconnect2mqtt /out/hc-util /app/
COPY --from=builder /src/config-template.yaml /src/devices-template.yaml /src/mapping.yaml /src/LICENSE /src/NOTICE.md /app/
COPY --from=builder /src/licenses /app/licenses
# /data is for what the daemon writes, the diagnostic reports. It belongs to the
# user the daemon runs as, and a new named volume takes that over.
COPY --from=builder --chown=nonroot:nonroot /out/data /data
VOLUME ["/config", "/data"]
ENV XDG_CONFIG_HOME=/config \
    HC2M_DATA_DIR=/data
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/app/homeconnect2mqtt"]
