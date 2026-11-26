#!/bin/sh
set -eu
# 在 builder 镜像内运行，拒绝网络依赖恢复；源码必须已具备锁定文件。
cd /workspace/web
npm ci --offline --cache /opt/npm-cache
npm run build
cd /workspace
mkdir -p bin
GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off CGO_ENABLED=0 go build -mod=readonly -trimpath -o bin/swr-builder ./cmd/swr-builder
GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off CGO_ENABLED=0 go build -mod=readonly -trimpath -o bin/swrctl ./cmd/swrctl
