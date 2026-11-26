#!/bin/sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT"
VERSION=${1:-4.0.0-dev.1}
ARCH=${2:-arm64}
case "$ARCH" in amd64|arm64) ;; *) echo '架构必须为 amd64 或 arm64' >&2; exit 2;; esac
case "$VERSION" in *[!A-Za-z0-9._-]*|'') echo '版本号格式无效' >&2; exit 2;; esac
STAGE="artifacts/stage-$VERSION-$ARCH"
test -f web/dist/index.html || { echo '请先完成前端生产构建' >&2; exit 2; }
if test -e "$STAGE"; then mv "$STAGE" "$STAGE.previous-$(date +%s)"; fi
mkdir -p "$STAGE/bin" "$STAGE/web/dist"
GOOS=linux GOARCH="$ARCH" CGO_ENABLED=0 go build -trimpath -o "$STAGE/bin/swr-builder" ./cmd/swr-builder
GOOS=linux GOARCH="$ARCH" CGO_ENABLED=0 go build -trimpath -o "$STAGE/bin/swrctl" ./cmd/swrctl
cp -R web/dist/. "$STAGE/web/dist/"
cp config.example.yaml "$STAGE/"
cp README.md DESIGN.md "$STAGE/"
cp -R deploy docs "$STAGE/"
CONTRACT=$(cat go.sum web/package-lock.json | sha256sum | cut -d ' ' -f 1)
go run ./cmd/swrctl pack --source "$STAGE" --out "artifacts/swr-$VERSION-$ARCH.tgz" --version "$VERSION" --arch "$ARCH" --contract "$CONTRACT"
