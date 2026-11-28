VERSION ?= $(shell git describe --tags --exact-match 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse HEAD 2>/dev/null || echo unknown)
LDFLAGS := -X main.buildVersion=$(VERSION) -X main.buildCommit=$(COMMIT)

.PHONY: build install
build:
	go -C src build -ldflags '$(LDFLAGS)' -o ../asm .

install:
	go -C src install -ldflags '$(LDFLAGS)' .
