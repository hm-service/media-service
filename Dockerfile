# ==========================================
# Stage 1: build the Go binary
# ==========================================
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS builder

ARG TARGETOS
ARG TARGETARCH
# Version injected at build time, visible in the image's startup log and root metadata; defaults to dev
ARG VERSION=dev

# CGO_ENABLED=0: fully static linking, no libc needed at runtime
ENV CGO_ENABLED=0

# Go module proxy: uses a China mirror by default (builds abroad can override with --build-arg GOPROXY=https://proxy.golang.org,direct)
ARG GOPROXY=https://goproxy.cn,direct
ENV GOPROXY=${GOPROXY}

WORKDIR /build

COPY go.* ./
RUN go mod download

COPY . .

# -ldflags="-w -s": strips debug information and the symbol table, noticeably shrinking the binary
# -trimpath removes all local filesystem paths from the compiled executable for reproducible builds
RUN GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -tags nodynamic -ldflags="-w -s -X main.version=${VERSION}" -trimpath -o app.bin ./cmd/media

# ==========================================
# Stage 2: run
# ==========================================
# The runtime identity (uid/gid) is decided uniformly by the orchestration layer.
FROM debian:trixie-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates ffmpeg \
    && rm -rf /var/lib/apt/lists/*

COPY --from=builder /build/app.bin /app.bin

EXPOSE 8080
ENTRYPOINT ["/app.bin"]
