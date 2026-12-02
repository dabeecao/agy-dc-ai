BINARY := agy-dc-ai
DIST_DIR := dist
VERSION ?= $(shell sed -n 's/.*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' plugin/plugin.json | head -n 1)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: all build test clean cross install-local setup sync-plugin

all: test build

test: sync-plugin
	go test -v -race ./...

setup:
	bash ./install.sh

# Keep the embedded plugin copy (used by release binaries) in sync with plugin/.
sync-plugin:
	rm -rf internal/plugin/dist
	mkdir -p internal/plugin/dist
	cp -r plugin/. internal/plugin/dist/

build: sync-plugin
	go build -trimpath -ldflags="$(LDFLAGS)" -o $(BINARY) ./cmd/agy-dc-ai

install-local: build
	mkdir -p ~/.local/bin
	install -m 755 $(BINARY) ~/.local/bin/$(BINARY)
	@echo "Installed to ~/.local/bin/$(BINARY)"

cross: sync-plugin
	mkdir -p $(DIST_DIR)
	rm -f $(DIST_DIR)/$(BINARY)-* $(DIST_DIR)/SHA256SUMS.txt
	CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o $(DIST_DIR)/$(BINARY)-linux-amd64       ./cmd/agy-dc-ai
	CGO_ENABLED=0 GOOS=linux   GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o $(DIST_DIR)/$(BINARY)-linux-arm64       ./cmd/agy-dc-ai
	CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o $(DIST_DIR)/$(BINARY)-darwin-arm64      ./cmd/agy-dc-ai
	CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o $(DIST_DIR)/$(BINARY)-darwin-amd64      ./cmd/agy-dc-ai
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o $(DIST_DIR)/$(BINARY)-windows-amd64.exe ./cmd/agy-dc-ai
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o $(DIST_DIR)/$(BINARY)-windows-arm64.exe ./cmd/agy-dc-ai
	cd $(DIST_DIR) && (command -v sha256sum >/dev/null 2>&1 && LC_ALL=C sha256sum $(BINARY)-* || LC_ALL=C shasum -a 256 $(BINARY)-*) > SHA256SUMS.txt
	@ls -lh $(DIST_DIR)

clean:
	rm -rf $(BINARY) $(DIST_DIR)
