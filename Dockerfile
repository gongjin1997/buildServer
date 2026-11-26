FROM node:24.20.0-bookworm-slim AS frontend
WORKDIR /src/web
COPY web/ ./
RUN npm ci && npm run build

FROM golang:1.27.4-bookworm AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
RUN CGO_ENABLED=0 go build -trimpath -o /out/swr-builder ./cmd/swr-builder && CGO_ENABLED=0 go build -trimpath -o /out/swrctl ./cmd/swrctl

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates docker.io postgresql-client && rm -rf /var/lib/apt/lists/*
COPY --from=backend /out/ /usr/local/bin/
COPY --from=frontend /src/web/dist/ /opt/swr-v4/web/dist/
ENV BUILDER_DATA_DIR=/var/lib/swr-v4 BUILDER_WEB_DIR=/opt/swr-v4/web/dist BUILDER_CONFIG=/etc/swr-v4/config.yaml
WORKDIR /opt/swr-v4
EXPOSE 12821
ENTRYPOINT ["swr-builder"]
CMD ["--host","0.0.0.0","--port","12821"]
