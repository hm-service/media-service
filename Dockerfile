FROM golang:1.27.5 AS build

ARG VERSION=dev

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -tags nodynamic -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/media ./cmd/media

FROM debian:trixie-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates ffmpeg \
    && rm -rf /var/lib/apt/lists/*

COPY --from=build /out/media /usr/local/bin/media

EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/media"]
