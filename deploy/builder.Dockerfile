FROM golang:1.27.4-bookworm AS go-cache
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

FROM node:24.20.0-bookworm-slim
COPY --from=go-cache /usr/local/go/ /usr/local/go/
COPY --from=go-cache /go/pkg/mod/ /go/pkg/mod/
ENV PATH=/usr/local/go/bin:$PATH GOPATH=/go GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off
WORKDIR /opt/frontend-cache
COPY web/package-lock.json web/package.json ./
RUN npm ci --cache /opt/npm-cache --no-audit --no-fund && rm -rf /opt/frontend-cache/node_modules
WORKDIR /workspace
CMD ["sh"]
