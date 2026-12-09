BINARY := bin/main-panel
GO ?= go

.PHONY: build test vet fmt run clean

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "-s -w" -o $(BINARY) .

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
