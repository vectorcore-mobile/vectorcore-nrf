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
	go test -run xxx -fuzz '^FuzzService$$' -fuzztime $(FUZZTIME) ./internal/nfm
	go test -run xxx -fuzz '^FuzzPointer$$' -fuzztime $(FUZZTIME) ./internal/jsondoc
	go test -run xxx -fuzz '^FuzzPatch$$' -fuzztime $(FUZZTIME) ./internal/jsondoc
	go test -run xxx -fuzz '^FuzzProfile$$' -fuzztime $(FUZZTIME) ./internal/profile
	go test -run xxx -fuzz '^FuzzProfilePatch$$' -fuzztime $(FUZZTIME) ./internal/profile
	go test -run xxx -fuzz '^FuzzSubscription$$' -fuzztime $(FUZZTIME) ./internal/profile
	go test -run xxx -fuzz '^FuzzSearch$$' -fuzztime $(FUZZTIME) ./internal/profile
	go test -run xxx -fuzz '^FuzzPeer$$' -fuzztime $(FUZZTIME) ./internal/sbi
	go test -run xxx -fuzz '^FuzzToken$$' -fuzztime $(FUZZTIME) ./internal/token
	go test -run xxx -fuzz '^FuzzVerify$$' -fuzztime $(FUZZTIME) ./internal/token

clean:
	rm -rf bin
