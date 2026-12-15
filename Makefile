BIN_DIR := bin
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  := $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE    := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

GO      ?= go
LDFLAGS := -s -w \
	-X github.com/gswxy/frp.hk/internal/version.Version=$(VERSION) \
	-X github.com/gswxy/frp.hk/internal/version.Commit=$(COMMIT) \
	-X github.com/gswxy/frp.hk/internal/version.Date=$(DATE)

.PHONY: build build-server build-client test test-race lint fmt console clean release

build: build-server build-client

build-server:
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/frphk-server ./cmd/frphk-server

build-client:
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/frphk-client ./cmd/frphk-client

test:
	$(GO) test ./... -count=1

test-race:
	$(GO) test -race ./... -count=1

lint:
	$(GO) vet ./...
	$(GO) fmt ./...

fmt:
	$(GO) fmt ./...

console:
	cd server/web && npm ci --no-audit --no-fund && npm run build

clean:
	rm -rf $(BIN_DIR)

# Each archive contains both binaries and the licensing files.
release:
	VERSION="$(VERSION)" COMMIT="$(COMMIT)" DATE="$(DATE)" GO="$(GO)" ./scripts/build-release.sh
