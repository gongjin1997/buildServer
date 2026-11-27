FROM node:24.20.0-bookworm-slim AS frontend
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.27.4-bookworm AS backend
ARG RELEASE_ID=""
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
RUN BUILD_TIME=$(date -u +%Y-%m-%dT%H:%M:%SZ) && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X swr.local/swr-builder/internal/version.Release=${RELEASE_ID} -X swr.local/swr-builder/internal/version.BuildTime=${BUILD_TIME}" -o /out/swr-builder ./cmd/swr-builder && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X swr.local/swr-builder/internal/version.Release=${RELEASE_ID} -X swr.local/swr-builder/internal/version.BuildTime=${BUILD_TIME}" -o /out/swrctl ./cmd/swrctl

FROM docker:28.5.2-cli AS docker-cli

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl postgresql-client tzdata && rm -rf /var/lib/apt/lists/*
COPY --from=docker-cli /usr/local/bin/docker /usr/local/bin/docker
COPY --from=docker-cli /usr/local/libexec/docker/cli-plugins/docker-buildx /usr/local/libexec/docker/cli-plugins/docker-buildx
COPY --from=backend /out/ /usr/local/bin/
COPY --from=frontend /src/web/dist/ /opt/swr-v4/web/dist/
ENV BUILDER_HOST=0.0.0.0 BUILDER_PORT=12821 BUILDER_DATA_DIR=/var/lib/swr-v4 BUILDER_WEB_DIR=/opt/swr-v4/web/dist BUILDER_CONFIG=/etc/swr-v4/config.yaml TZ=Asia/Shanghai
WORKDIR /opt/swr-v4
EXPOSE 12821
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 CMD curl -fsS "http://127.0.0.1:${BUILDER_PORT:-12821}/healthz" >/dev/null || exit 1
ENTRYPOINT ["swr-builder"]
CMD []
