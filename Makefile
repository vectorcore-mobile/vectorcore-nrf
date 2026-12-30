VERSION ?= 0.1.0
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS = -X main.version=$(VERSION) -X main.buildDate=$(BUILD_DATE)
FUZZTIME ?= 30s

.PHONY: build test fuzz clean

build:
	go build -ldflags "$(LDFLAGS)" -o bin/nrf ./cmd/nrf

test:
	test -z "$$(gofmt -l cmd internal)"
	go vet ./...
	go test -race ./...

fuzz:
	go test -run xxx -fuzz '^FuzzConfig$$' -fuzztime $(FUZZTIME) ./internal/config
	go test -run xxx -fuzz '^FuzzRouter$$' -fuzztime $(FUZZTIME) ./internal/sbi

clean:
	rm -rf bin
