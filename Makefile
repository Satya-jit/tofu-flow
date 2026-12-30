.PHONY: build test vet fmt lint fuzz dist

build:
	go build -o tofuflow ./cmd/tofuflow

test:
	go test ./... -count=1 -race -cover

vet:
	go vet ./...
	GOOS=windows GOARCH=amd64 go vet ./...

fmt:
	gofmt -w .

# Strict lint set in .golangci.yml (errcheck, gosec, revive, ...).
lint:
	golangci-lint run ./...

# Short fuzz runs for the two untrusted-input parsers.
fuzz:
	go test ./internal/policy/ -run x -fuzz FuzzParse -fuzztime 30s
	go test ./internal/plan/ -run x -fuzz FuzzSummarize -fuzztime 30s

VERSION ?= dev
LDFLAGS := -s -w -X main.version=$(VERSION)

# Release binaries for every supported platform. Built with the
# toolchain pinned in go.mod (latest patched Go).
dist:
	mkdir -p dist
	GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/tofuflow-darwin-arm64        ./cmd/tofuflow
	GOOS=darwin  GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/tofuflow-darwin-amd64        ./cmd/tofuflow
	GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/tofuflow-linux-amd64         ./cmd/tofuflow
	GOOS=linux   GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/tofuflow-linux-arm64         ./cmd/tofuflow
	GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/tofuflow-windows-amd64.exe   ./cmd/tofuflow
	GOOS=windows GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/tofuflow-windows-arm64.exe   ./cmd/tofuflow
	cd dist && sha256sum tofuflow-* > checksums.txt
