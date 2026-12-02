BINARY := agy-dc-ai
DIST_DIR := dist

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
	go build -trimpath -ldflags="-s -w" -o $(BINARY) ./cmd/agy-dc-ai

install-local: build
	mkdir -p ~/.local/bin
	install -m 755 $(BINARY) ~/.local/bin/$(BINARY)
	@echo "Installed to ~/.local/bin/$(BINARY)"

cross: sync-plugin
	mkdir -p $(DIST_DIR)
	GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o $(DIST_DIR)/$(BINARY)-linux-amd64   ./cmd/agy-dc-ai
	GOOS=linux   GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o $(DIST_DIR)/$(BINARY)-linux-arm64   ./cmd/agy-dc-ai
	GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o $(DIST_DIR)/$(BINARY)-darwin-arm64  ./cmd/agy-dc-ai
	GOOS=darwin  GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o $(DIST_DIR)/$(BINARY)-darwin-amd64  ./cmd/agy-dc-ai
	GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o $(DIST_DIR)/$(BINARY)-windows-amd64.exe ./cmd/agy-dc-ai
	cd $(DIST_DIR) && sha256sum $(BINARY)-* > SHA256SUMS.txt
	@ls -lh $(DIST_DIR)

clean:
	rm -rf $(BINARY) $(DIST_DIR)
