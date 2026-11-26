.PHONY: test build web contract clean
test:
	go test ./...
	go vet ./...
	cd web && npm test && npm run typecheck
web:
	cd web && npm ci && npm run build
build: web
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -o bin/swr-builder ./cmd/swr-builder
	CGO_ENABLED=0 go build -trimpath -o bin/swrctl ./cmd/swrctl
contract:
	go run ./cmd/swr-builder -openapi api/openapi.json
	node scripts/generate-contracts.mjs
clean:
	rm -rf bin artifacts
