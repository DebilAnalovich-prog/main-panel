BINARY := bin/main-panel
GO ?= go
NPM ?= npm

.PHONY: build web web-test test vet fmt run clean

# The SPA must be built before the Go binary embeds web/dist.
build: web
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "-s -w" -o $(BINARY) .

web:
	cd web && $(NPM) ci && $(NPM) run build

web-test:
	cd web && $(NPM) test

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

fmt:
	gofmt -w .

run:
	$(GO) run .

clean:
	rm -rf bin
