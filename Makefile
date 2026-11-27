VERSION ?= 4.0.0-dev.1
RELEASE ?=
BUILD_TIME := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
# 交付追溯（DESIGN §13.3）：二进制记录提交号，工作区不干净时追加 -dirty。
COMMIT ?= $(shell git rev-parse --short=12 HEAD 2>/dev/null)$(shell test -n "$$(git status --porcelain 2>/dev/null)" && echo -dirty)
LDFLAGS := -s -w -X swr.local/swr-builder/internal/version.Version=$(VERSION) -X swr.local/swr-builder/internal/version.Release=$(RELEASE) -X swr.local/swr-builder/internal/version.BuildTime=$(BUILD_TIME) -X swr.local/swr-builder/internal/version.Commit=$(COMMIT)

.PHONY: test build web web-build contract clean distclean
test:
	go test -race ./...
	go vet ./...
	cd web && npm test && npm run typecheck
web:
	cd web && npm ci && npm run build
web-build:
	cd web && npm run build
build: web-build
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -ldflags='$(LDFLAGS)' -o bin/swr-builder ./cmd/swr-builder
	CGO_ENABLED=0 go build -trimpath -ldflags='$(LDFLAGS)' -o bin/swrctl ./cmd/swrctl
contract:
	go run ./cmd/swr-builder -openapi api/openapi.json
	node scripts/generate-contracts.mjs
clean:
	rm -rf bin
distclean:
	rm -rf bin artifacts
