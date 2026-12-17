# vhwb — build, verify and package. `make check` is the pre-commit gate.

PKG      := github.com/vhqtvn/vh-workbench
VERSION  ?= $(shell \
  exact=$$(git describe --tags --exact-match 2>/dev/null); \
  if [ -n "$$exact" ]; then echo "$$exact" | sed 's/^v//'; \
  else latest=$$(git describe --tags --abbrev=0 2>/dev/null | sed 's/^v//'); \
    if [ -n "$$latest" ]; then echo "$$latest+dev"; else echo "0.0.0+dev"; fi; fi)
COMMIT   ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)$(shell test -z "$$(git status --porcelain 2>/dev/null)" || echo -dirty)
DATE     ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS  := -s -w -X $(PKG)/internal/buildinfo.Version=$(VERSION) -X $(PKG)/internal/buildinfo.Commit=$(COMMIT) -X $(PKG)/internal/buildinfo.Date=$(DATE)
TARGETS  := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64
GORELEASER ?= go run github.com/goreleaser/goreleaser/v2@latest

.PHONY: help build install test race e2e vet fmt fmt-check cross check snapshot release-check demo

help: ## list targets
	@grep -E '^[a-z0-9-]+:.*##' $(MAKEFILE_LIST) | sed -E 's/:.*## /\t/' | expand -t 16

build: ## build bin/vhwb (static, no cgo)
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/vhwb ./cmd/vhwb

install: ## install vhwb into GOBIN (default ~/go/bin)
	CGO_ENABLED=0 go install -trimpath -ldflags "$(LDFLAGS)" ./cmd/vhwb

test: ## unit, in-process integration and real-binary tests
	go test ./... -count=1

race: ## the same under the race detector (needs cgo)
	CGO_ENABLED=1 go test -race ./... -count=1

e2e: ## only the tests that drive a freshly built binary as separate processes
	go test ./tests/e2e -count=1 -v

vet: ## go vet
	go vet ./...

fmt: ## format the source
	gofmt -w cmd internal tests examples

fmt-check: ## fail if anything is unformatted
	@out=$$(gofmt -l cmd internal tests examples); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

cross: ## compile every release target without cgo
	@for t in $(TARGETS); do \
	  echo "build $$t"; \
	  CGO_ENABLED=0 GOOS=$${t%/*} GOARCH=$${t#*/} go build -trimpath -ldflags "$(LDFLAGS)" -o /dev/null ./cmd/vhwb || exit 1; \
	done

check: fmt-check vet test cross ## everything CI gates on, minus the race run

# GoReleaser is fetched with `go run` unless GORELEASER points at a binary.
release-check: ## validate .goreleaser.yml
	$(GORELEASER) check

snapshot: ## build release archives + checksums into dist/ without publishing
	$(GORELEASER) release --snapshot --clean --skip=publish

demo: build ## replay the worked example in a throwaway home and repo
	VHWB=$(CURDIR)/bin/vhwb examples/reader/demo.sh
