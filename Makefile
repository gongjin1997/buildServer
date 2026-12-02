VERSION ?= 4.0.0-dev.1
RELEASE ?=
BUILD_TIME := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
# 交付追溯（DESIGN §13.3）：二进制记录提交号，工作区不干净时追加 -dirty。
COMMIT ?= $(shell git rev-parse --short=12 HEAD 2>/dev/null)$(shell test -n "$$(git status --porcelain 2>/dev/null)" && echo -dirty)
LDFLAGS := -s -w -X swr.local/swr-builder/internal/version.Version=$(VERSION) -X swr.local/swr-builder/internal/version.Release=$(RELEASE) -X swr.local/swr-builder/internal/version.BuildTime=$(BUILD_TIME) -X swr.local/swr-builder/internal/version.Commit=$(COMMIT)

.PHONY: test build web web-build contract clean distclean verify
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
# verify: shell syntax, and generated contracts that still match the Go definitions (OLD-OPS-15/20).
verify:
	bash -n deploy/offline/*.sh
	bash deploy/offline/tests/recovery_test.sh >/dev/null
	bash deploy/offline/tests/reset_flow_test.sh >/dev/null
	sh -n scripts/package.sh
	for f in scripts/*.sh; do bash -n "$$f"; done
	go run ./cmd/swr-builder -openapi /tmp/swr-openapi-check.json
	cmp -s /tmp/swr-openapi-check.json api/openapi.json || { echo 'api/openapi.json 已过期，请执行 make contract' >&2; exit 1; }
	node scripts/generate-contracts.mjs --check
clean:
	rm -rf bin
distclean:
	rm -rf bin artifacts
