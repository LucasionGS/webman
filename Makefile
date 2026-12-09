BINARY  := webman
ALIAS   := wm
PKG     := github.com/LucasionGS/webman
VERSION ?= $(shell sed -n 's/^var Version = "\(.*\)"/\1/p' internal/buildinfo/buildinfo.go)
TEMPLATE_REPO ?= https://github.com/LucasionGS/webman-templates.git

LDFLAGS := -s -w \
	-X $(PKG)/internal/buildinfo.Version=$(VERSION) \
	-X $(PKG)/internal/buildinfo.DefaultTemplateRepo=$(TEMPLATE_REPO)
GOFLAGS := -trimpath

.PHONY: build build-x64 build-arm64 release-assets run test vet lint clean

build: build-x64 build-arm64

build-x64:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o dist/linux_x64/bin/$(BINARY) ./cmd/webman
	ln -sf $(BINARY) dist/linux_x64/bin/$(ALIAS)

build-arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o dist/linux_arm64/bin/$(BINARY) ./cmd/webman
	ln -sf $(BINARY) dist/linux_arm64/bin/$(ALIAS)

# Release assets as `webman update` and install.sh expect them: one raw binary
# per platform plus SHA256SUMS, in dist/release.
release-assets: build
	rm -rf dist/release && mkdir -p dist/release
	cp dist/linux_x64/bin/$(BINARY) dist/release/$(BINARY)-linux_x64
	cp dist/linux_arm64/bin/$(BINARY) dist/release/$(BINARY)-linux_arm64
	cd dist/release && sha256sum $(BINARY)-linux_x64 $(BINARY)-linux_arm64 > SHA256SUMS

# Usage: make run ARGS="site list"
run:
	go run -ldflags "$(LDFLAGS)" ./cmd/webman $(ARGS)

test:
	go test ./...

vet:
	go vet ./...

# gofmt check + vet, plus staticcheck when installed.
lint: vet
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "Not gofmt-formatted:"; echo "$$out"; exit 1; fi
	@if command -v staticcheck >/dev/null 2>&1; then staticcheck ./...; else echo "staticcheck not installed, skipping."; fi

clean:
	rm -rf dist
