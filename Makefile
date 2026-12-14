BIN      := wsl-docker-viewer
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS  := -s -w -X main.version=$(VERSION)
GOFLAGS  := -trimpath
export CGO_ENABLED := 0

.PHONY: build dist run vet clean

build:
	go build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o $(BIN) .

# Release binaries for linux/amd64 and linux/arm64 in dist/
dist:
	mkdir -p dist
	GOOS=linux GOARCH=amd64 go build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o dist/$(BIN)-linux-amd64 .
	GOOS=linux GOARCH=arm64 go build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o dist/$(BIN)-linux-arm64 .
	cd dist && sha256sum $(BIN)-linux-* > SHA256SUMS

run: build
	./$(BIN)

vet:
	go vet ./...

clean:
	rm -rf $(BIN) dist
