# Stage 1: Build the React + MUI frontend bundle
FROM --platform=$BUILDPLATFORM node:24-bookworm-slim AS frontend-builder

WORKDIR /src/frontend
COPY frontend/package*.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

# Stage 2: Build the static Go binary with embedded frontend assets
FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS backend-builder

ARG TARGETOS=linux
ARG TARGETARCH

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN find web/dist -mindepth 1 ! -name '.keep' -delete
COPY --from=frontend-builder /src/frontend/dist/ ./web/dist/
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/octopus ./cmd/octopus

# Stage 3: Minimal Debian runtime with Linux SCSI tape tooling
FROM debian:bookworm-slim AS runtime

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    curl \
    lsscsi \
    mt-st \
    mtx \
    sg3-utils \
    tini \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir -p /etc/octopus /var/lib/octopus/staging

COPY --from=backend-builder /out/octopus /usr/local/bin/octopus
COPY configs/octopus.example.toml /etc/octopus/octopus.toml

EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD ["curl", "-fsS", "http://127.0.0.1:8080/api/v1/healthz"]

ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/octopus"]
CMD ["-config", "/etc/octopus/octopus.toml"]
