BIN_DIR := bin
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  := $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE    := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

GO      ?= go
LDFLAGS := -s -w \
	-X github.com/gswxy/frp.hk/internal/version.Version=$(VERSION) \
	-X github.com/gswxy/frp.hk/internal/version.Commit=$(COMMIT) \
	-X github.com/gswxy/frp.hk/internal/version.Date=$(DATE)

PLATFORMS := \
	linux/amd64 linux/386 linux/arm linux/arm64 linux/armv6 \
	linux/riscv64 linux/loong64 linux/mips linux/mipsle \
	linux/mips64 linux/mips64le \
	windows/amd64 windows/386 windows/arm64 \
	darwin/amd64 darwin/arm64 \
	freebsd/amd64 freebsd/386 freebsd/arm freebsd/arm64 \
	openbsd/amd64 openbsd/386 openbsd/arm openbsd/arm64 \
	android/arm64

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

# Cross-compile all release targets into bin/release/.
release: clean
	mkdir -p $(BIN_DIR)/release
	set -e; for pa in $(PLATFORMS); do \
		os=$${pa%/*}; arch=$${pa#*/}; \
		ext=""; [ "$$os" = "windows" ] && ext=".exe"; \
		echo "==> $$os/$$arch"; \
		GOOS=$$os GOARCH=$$arch GOARM=$$( [ "$$arch" = "armv6" ] && echo 6 || echo 7 ) \
		$(GO) build -trimpath -ldflags "$(LDFLAGS)" \
			-o $(BIN_DIR)/release/frphk-$${os}-$${arch}$$ext ./cmd/frphk-server; \
		GOOS=$$os GOARCH=$$arch GOARM=$$( [ "$$arch" = "armv6" ] && echo 6 || echo 7 ) \
		$(GO) build -trimpath -ldflags "$(LDFLAGS)" \
			-o $(BIN_DIR)/release/frphk-$${os}-$${arch}$$ext ./cmd/frphk-client; \
	done
