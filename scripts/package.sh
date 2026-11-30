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
COMMIT=$(git rev-parse --short=12 HEAD 2>/dev/null || echo unknown)
if ! git diff --quiet HEAD -- 2>/dev/null; then COMMIT="$COMMIT-dirty"; fi
LDFLAGS="-s -w -X swr.local/swr-builder/internal/version.Release=$VERSION -X swr.local/swr-builder/internal/version.BuildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ) -X swr.local/swr-builder/internal/version.Commit=$COMMIT"
GOOS=linux GOARCH="$ARCH" CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o "$STAGE/bin/swr-builder" ./cmd/swr-builder
GOOS=linux GOARCH="$ARCH" CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o "$STAGE/bin/swrctl" ./cmd/swrctl
cp -R web/dist/. "$STAGE/web/dist/"
cp config.example.yaml "$STAGE/"
cp README.md DESIGN.md "$STAGE/"
cp -R deploy docs "$STAGE/"
# The runtime contract names what the host must provide (architecture, systemd layout); it changes only when
# that does, so dependency upgrades do not make swrctl upgrade refuse the package (OLD-OPS-14).
CONTRACT="linux-$ARCH-swr-v4-systemd-v1"
go run ./cmd/swrctl pack --source "$STAGE" --out "artifacts/swr-$VERSION-$ARCH.tgz" --version "$VERSION" --arch "$ARCH" --contract "$CONTRACT"
