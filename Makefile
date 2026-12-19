GO_DIR := $(CURDIR)/go

BINARY      := sloppator
PKG         := github.com/skodak/sloppator/go/cmd/sloppator
INSTALL_DIR := $(HOME)/.local/bin

# Version stamped into the binary (`sloppator --version`). `git describe` reads
# the nearest tag: an exact tag gives "v0.1.0", commits past it give
# "v0.1.0-3-gabc1234", uncommitted changes append "-dirty". Outside a git
# checkout it falls back to "dev".
VERSION := $(shell git -C $(CURDIR) describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)

# The `go` directive in go.mod picks the compiler: the go command fetches
# that toolchain itself when the installed go is older.
export GOTOOLCHAIN = auto

.PHONY: build install uninstall build-static test vet fmt fmt-check tidy clean

# Apply canonical Go formatting.
fmt:
	gofmt -w .

# Fail if anything is not gofmt-clean (for CI / pre-commit).
fmt-check:
	@unformatted=$$(gofmt -l .); \
	if [ -n "$$unformatted" ]; then \
		echo "not gofmt-clean:"; echo "$$unformatted"; exit 1; \
	fi

# Local developer build (native). Output lands in the repo-root bin/ (gitignored);
# the go build itself runs from $(GO_DIR).
build:
	cd $(GO_DIR) && go build -ldflags "$(LDFLAGS)" -o $(CURDIR)/bin/$(BINARY) $(PKG)

# Symlink the built binary onto PATH (~/.local/bin). The link points at the repo's
# bin/$(BINARY), so a later `make build` updates it in place — no reinstall needed.
install: build
	mkdir -p $(INSTALL_DIR)
	ln -sf $(CURDIR)/bin/$(BINARY) $(INSTALL_DIR)/$(BINARY)
	@# The program was called migwebui: an old one would start an empty ~/.migwebui.
	@rm -f $(INSTALL_DIR)/migwebui $(CURDIR)/bin/migwebui
	@echo "linked $(INSTALL_DIR)/$(BINARY) -> $(CURDIR)/bin/$(BINARY)"

uninstall:
	rm -f $(INSTALL_DIR)/$(BINARY)

# Self-contained static binaries for Linux and macOS (pure-Go SQLite, no cgo).
# No version in the file names: the README downloads them from
# releases/latest/download/<name>, which needs the same names every time.
build-static:
	rm -rf $(CURDIR)/dist
	cd $(GO_DIR) && CGO_ENABLED=0 GOOS=linux  GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(CURDIR)/dist/$(BINARY)-linux-amd64 $(PKG)
	cd $(GO_DIR) && CGO_ENABLED=0 GOOS=linux  GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(CURDIR)/dist/$(BINARY)-linux-arm64 $(PKG)
	cd $(GO_DIR) && CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o $(CURDIR)/dist/$(BINARY)-darwin-arm64 $(PKG)
	cp LICENSE NOTICE $(CURDIR)/dist/

test:
	cd $(GO_DIR) && go test ./...

vet:
	cd $(GO_DIR) && go vet ./...

tidy:
	cd $(GO_DIR) && go mod tidy

clean:
	rm -rf bin dist
