# The binary with the web client embedded. `go build ./cmd/orla` alone builds it without.
.PHONY: all web web-dev test clean

# Only the release workflow sets it: a build without a version is never offered an update.
VERSION ?=

all: web
	go build -tags webui -ldflags "-X github.com/byjuliocesa/orla/internal/update.Version=$(VERSION)" -o orla ./cmd/orla

# The client is built by Vite, then copied where go:embed can reach it.
web:
	cd web && npm ci --no-audit --no-fund && npm run build
	rm -rf internal/webui/dist
	cp -r web/out internal/webui/dist

web-dev:
	cd web && npm run dev

test:
	go test -race ./...
	cd web && npm test

clean:
	rm -rf orla web/out internal/webui/dist
