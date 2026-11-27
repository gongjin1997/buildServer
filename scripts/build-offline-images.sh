#!/bin/sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT"
VERSION=${1:-4.0.0-dev.1}
ARCH=${2:-arm64}
case "$ARCH" in amd64|arm64) ;; *) exit 2;; esac
case "$VERSION" in *[!A-Za-z0-9._-]*|'') exit 2;; esac
mkdir -p "artifacts/offline-$VERSION-$ARCH/images"
docker build --platform "linux/$ARCH" --provenance=false --build-arg "RELEASE_ID=$VERSION" -t "swr-v4-runtime:$VERSION-$ARCH" .
docker build --platform "linux/$ARCH" --provenance=false -f deploy/builder.Dockerfile -t "swr-v4-builder:$VERSION-$ARCH" .
docker save -o "artifacts/offline-$VERSION-$ARCH/images/runtime.tar" "swr-v4-runtime:$VERSION-$ARCH"
docker save -o "artifacts/offline-$VERSION-$ARCH/images/builder.tar" "swr-v4-builder:$VERSION-$ARCH"
(cd "artifacts/offline-$VERSION-$ARCH" && sha256sum images/*.tar > images.sha256)
printf '%s\n' '镜像已导出；离线现场先 docker load，再使用运行镜像或构建工具镜像。'
