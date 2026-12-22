.POSIX:

PROJECT = gollm
BINARY = $(PROJECT)

# The Go toolchain. On hansolo (FreeBSD) pkg installs it as go125; on a Mac
# there is only a plain `go`. GOCMD picks whichever is there at recipe time, as
# a backticked shell command because POSIX make has no portable conditional.
# `make GO=<name>` forces a particular toolchain.
GO = go125
GOCMD = `command -v $(GO) >/dev/null 2>&1 && echo $(GO) || echo go`

# Default target:
# Always hand off to `go build`; its build cache skips work when nothing
# (sources, go.mod/go.sum, version stamp) has changed.
$(BINARY): FORCE
	$(GOCMD) build -ldflags "-X main.version=$$(git describe --tags --always --dirty)" -o $(BINARY) .

help:
	@echo "make        - Build (if needed) and run gollm"
	@echo "make build  - Build gollm"
	@echo "make test   - Run tests"
	@echo "make fmt    - Format code"
	@echo "make update - Update dependencies"
	@echo "make release - Bump tag and push release tag"

build: $(BINARY)

update:
	$(GOCMD) get -u github.com/openai/openai-go
	$(GOCMD) get -u github.com/google/generative-ai-go/genai
	$(GOCMD) get -u "github.com/anthropics/anthropic-sdk-go"

code:
	code .

test-verbose:
	$(GOCMD) test -v

test:
	$(GOCMD) test

fmt:
	$(GOCMD) fmt ./...

release:
	./scripts/release.sh

build-all-platforms: build-linux build-macos build-windows

build-linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GOCMD) build -o ./bin/$(PROJECT)-linux-amd64 *.go

build-macos: build-macos-arm64 build-macos-amd64

build-macos-arm64:
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 $(GOCMD) build -o ./bin/$(PROJECT)-darwin-arm64 *.go

build-macos-amd64:
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 $(GOCMD) build -o ./bin/$(PROJECT)-darwin-amd64 *.go

build-windows:
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 $(GOCMD) build -o ./bin/$(PROJECT)-windows-amd64.exe *.go

FORCE:
