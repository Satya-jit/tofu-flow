.PHONY: build test vet fmt dist

build:
	go build -o tofuflow ./cmd/tofuflow

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

# Release binaries for every supported platform.
dist:
	mkdir -p dist
	GOOS=darwin  GOARCH=arm64 go build -o dist/tofuflow-darwin-arm64        ./cmd/tofuflow
	GOOS=darwin  GOARCH=amd64 go build -o dist/tofuflow-darwin-amd64        ./cmd/tofuflow
	GOOS=linux   GOARCH=amd64 go build -o dist/tofuflow-linux-amd64         ./cmd/tofuflow
	GOOS=linux   GOARCH=arm64 go build -o dist/tofuflow-linux-arm64         ./cmd/tofuflow
	GOOS=windows GOARCH=amd64 go build -o dist/tofuflow-windows-amd64.exe   ./cmd/tofuflow
	GOOS=windows GOARCH=arm64 go build -o dist/tofuflow-windows-arm64.exe   ./cmd/tofuflow
	cd dist && sha256sum tofuflow-* > checksums.txt
