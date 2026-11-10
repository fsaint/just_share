DEV_DATA ?= $(HOME)/justshare/dev-data
VERSION  ?= $(shell git describe --always --dirty 2>/dev/null || echo dev)
LDFLAGS  := -s -w

GOARCH   ?= amd64
HOST     ?=

.PHONY: test build build-linux run-dev token-dev deploy install clean

test:
	go vet ./...
	go test -race ./...

build:
	go build -ldflags "$(LDFLAGS)" -o dist/js ./cmd/js
	go build -ldflags "$(LDFLAGS)" -o dist/jsd ./cmd/jsd

# For the home Linux box (GOARCH=arm64 for ARM NAS boxes).
build-linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=$(GOARCH) go build -ldflags "$(LDFLAGS)" -o dist/jsd-linux ./cmd/jsd
	CGO_ENABLED=0 GOOS=linux GOARCH=$(GOARCH) go build -ldflags "$(LDFLAGS)" -o dist/js-linux ./cmd/js

# Upgrade the running server: make deploy HOST=user@box [GOARCH=arm64]
deploy: build-linux
	@test -n "$(HOST)" || { echo "usage: make deploy HOST=user@box [GOARCH=arm64]"; exit 1; }
	scp dist/jsd-linux $(HOST):/tmp/jsd
	ssh $(HOST) 'sudo install -m755 /tmp/jsd /usr/local/bin/jsd && sudo systemctl restart jsd && sleep 1 && curl -fsS 127.0.0.1:8790/healthz && echo " jsd healthy"'

# First-time setup (idempotent): make install HOST=user@box [GOARCH=arm64]. See deploy/README.md.
install: build-linux
	@test -n "$(HOST)" || { echo "usage: make install HOST=user@box [GOARCH=arm64]"; exit 1; }
	ssh $(HOST) 'mkdir -p /tmp/justshare-deploy'
	scp deploy/*.service deploy/*.timer deploy/*.yml deploy/install.sh $(HOST):/tmp/justshare-deploy/
	scp dist/jsd-linux $(HOST):/tmp/justshare-deploy/jsd
	ssh -t $(HOST) 'sudo bash /tmp/justshare-deploy/install.sh'

# Main host localhost:8790, content host 127.0.0.1:8790 (different hosts → real isolation locally).
run-dev: build
	./dist/jsd --data $(DEV_DATA) serve --addr 127.0.0.1:8790 --base http://localhost:8790 --content-base http://127.0.0.1:8790

token-dev: build
	./dist/jsd --data $(DEV_DATA) token create --name dev

clean:
	rm -rf dist
