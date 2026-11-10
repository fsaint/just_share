DEV_DATA ?= $(HOME)/justshare/dev-data
VERSION  ?= $(shell git describe --always --dirty 2>/dev/null || echo dev)
LDFLAGS  := -s -w

.PHONY: test build build-linux run-dev token-dev clean

test:
	go vet ./...
	go test -race ./...

build:
	go build -ldflags "$(LDFLAGS)" -o dist/js ./cmd/js
	go build -ldflags "$(LDFLAGS)" -o dist/jsd ./cmd/jsd

# For the home Linux box (set GOARCH=arm64 for ARM NAS boxes).
build-linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=$${GOARCH:-amd64} go build -ldflags "$(LDFLAGS)" -o dist/jsd-linux ./cmd/jsd
	CGO_ENABLED=0 GOOS=linux GOARCH=$${GOARCH:-amd64} go build -ldflags "$(LDFLAGS)" -o dist/js-linux ./cmd/js

# Main host localhost:8790, content host 127.0.0.1:8790 (different hosts → real isolation locally).
run-dev: build
	./dist/jsd --data $(DEV_DATA) serve --addr 127.0.0.1:8790 --base http://localhost:8790 --content-base http://127.0.0.1:8790

token-dev: build
	./dist/jsd --data $(DEV_DATA) token create --name dev

clean:
	rm -rf dist
