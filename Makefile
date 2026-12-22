# TokenDot build entry points. `make help` lists them.

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: help
help:
	@grep -E '^[a-z-]+:.*##' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-14s %s\n", $$1, $$2}'

.PHONY: web
web: ## build the web interface and copy it to where the Go binary embeds it
	cd web && pnpm install --frozen-lockfile && pnpm build
	find internal/webui/dist -mindepth 1 ! -name .gitkeep -delete
	cp -R web/dist/. internal/webui/dist/

.PHONY: core
core: ## build the core binary into bin/ (run `make web` first to include the interface)
	go build -trimpath -ldflags '$(LDFLAGS)' -o bin/tokendot ./cmd/tokendot

.PHONY: build
build: web core ## build the interface and the core

.PHONY: desktop
desktop: web ## build the desktop app for this machine
	cd desktop && pnpm install --frozen-lockfile && pnpm build

.PHONY: dmg
# With TAG, an image labelled with the tag's version must hold the tagged code:
# once the tag exists locally, HEAD has to be the commit it points at.
dmg: ## build a signed and notarized universal macOS disk image (TAG=v1.2.3 for a release)
	+@if [ -n "$(TAG)" ]; then v="$$(bash desktop/scripts/release-version.sh '$(TAG)')" || exit 1; export TOKENDOT_VERSION="$$v"; \
	    if tagged="$$(git rev-parse -q --verify 'refs/tags/$(TAG)^{commit}')" && [ "$$(git rev-parse HEAD)" != "$$tagged" ]; then \
	      echo "make dmg: HEAD is not the commit tag $(TAG) points at. Run git switch --detach $(TAG) first." >&2; exit 1; \
	    fi; \
	  fi; \
	  bash desktop/scripts/release-macos.sh

.PHONY: dmg-upload
dmg-upload: ## add the image from `make dmg TAG=...` to the draft GitHub release for TAG
	@bash desktop/scripts/upload-dmg.sh '$(TAG)'

.PHONY: test
test: ## run the Go and web tests
	go vet ./...
	go test ./...
	node --test desktop/scripts/release-notes.test.mjs
	cd web && pnpm typecheck && pnpm test

.PHONY: fixtures
fixtures: ## recompute testdata/expected.json from the fixtures
	python3 tools/fixtures/expected.py testdata > testdata/expected.json

.PHONY: notices
notices: ## regenerate THIRD_PARTY_NOTICES from the Go, Rust and npm dependencies
	python3 tools/licenses/notices.py

.PHONY: clean
clean: ## remove build output
	rm -rf bin web/dist desktop/src-tauri/target
	find internal/webui/dist -mindepth 1 ! -name .gitkeep -delete
