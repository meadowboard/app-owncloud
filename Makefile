GO ?= go

.PHONY: all specs test uitest vet lint build

all: vet test

## specs: download specs/ at the ref pinned in SPECS_VERSION into .specs/
specs:
	./scripts/fetch-specs.sh

## test: run every test; the contract tests need `make specs` first
test:
	$(GO) test -race ./...

## uitest: test the file picker in a browser; run `npm ci` in uitest/ first
uitest:
	cd uitest && npm test

vet:
	$(GO) vet ./...

## lint: run golangci-lint, which also checks formatting
lint:
	golangci-lint run

build:
	$(GO) build -trimpath -o meadowboard-owncloud ./cmd/meadowboard-owncloud
