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
	go test -run xxx -fuzz '^FuzzConfig$$' -fuzztime $(FUZZTIME) -fuzzminimizetime 5x ./internal/config
	go test -run xxx -fuzz '^FuzzRouter$$' -fuzztime $(FUZZTIME) -fuzzminimizetime 5x ./internal/sbi
	go test -run xxx -fuzz '^FuzzService$$' -fuzztime $(FUZZTIME) -fuzzminimizetime 5x ./internal/nfm
	go test -run xxx -fuzz '^FuzzPointer$$' -fuzztime $(FUZZTIME) -fuzzminimizetime 5x ./internal/jsondoc
	go test -run xxx -fuzz '^FuzzPatch$$' -fuzztime $(FUZZTIME) -fuzzminimizetime 5x ./internal/jsondoc
	go test -run xxx -fuzz '^FuzzProfile$$' -fuzztime $(FUZZTIME) -fuzzminimizetime 5x ./internal/profile
	go test -run xxx -fuzz '^FuzzProfilePatch$$' -fuzztime $(FUZZTIME) -fuzzminimizetime 5x ./internal/profile
	go test -run xxx -fuzz '^FuzzSubscription$$' -fuzztime $(FUZZTIME) -fuzzminimizetime 5x ./internal/profile
	go test -run xxx -fuzz '^FuzzSearch$$' -fuzztime $(FUZZTIME) -fuzzminimizetime 5x ./internal/profile
	go test -run xxx -fuzz '^FuzzPeer$$' -fuzztime $(FUZZTIME) -fuzzminimizetime 5x ./internal/sbi
	go test -run xxx -fuzz '^FuzzToken$$' -fuzztime $(FUZZTIME) -fuzzminimizetime 5x ./internal/token
	go test -run xxx -fuzz '^FuzzVerify$$' -fuzztime $(FUZZTIME) -fuzzminimizetime 5x ./internal/token

clean:
	rm -rf bin
