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

# --- Mac app (macos/) -------------------------------------------------------
# Signed with your own Apple Distribution identity when there is one, so macOS keeps the
# Accessibility and Screen Recording grants across rebuilds. Ad hoc ("-") otherwise.
SIGN_IDENTITY ?= $(shell security find-identity -v -p codesigning 2>/dev/null | sed -n 's/.*"\(Apple Distribution: [^"]*\)".*/\1/p' | head -1)
ifeq ($(strip $(SIGN_IDENTITY)),)
SIGN_IDENTITY := -
endif
APP_BUILD := macos/build
APP       := $(APP_BUILD)/Build/Products/Debug/Just Share.app

.PHONY: js-universal app app-run app-test app-install

js-universal:
	mkdir -p $(APP_BUILD)
	GOOS=darwin GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o $(APP_BUILD)/js-arm64 ./cmd/js
	GOOS=darwin GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(APP_BUILD)/js-amd64 ./cmd/js
	lipo -create -output $(APP_BUILD)/js $(APP_BUILD)/js-arm64 $(APP_BUILD)/js-amd64

app-test:
	cd macos/JustShareCore && swift test

app: js-universal
	cd macos/JustShare && xcodegen generate --quiet
	xcodebuild -project macos/JustShare/JustShare.xcodeproj -scheme JustShare -configuration Debug \
		-derivedDataPath $(APP_BUILD) -quiet build
	codesign --force --sign "$(SIGN_IDENTITY)" --identifier pw.btv.justshare.js "$(APP)/Contents/MacOS/js"
	codesign --force --sign "$(SIGN_IDENTITY)" "$(APP)"
	@echo "built $(APP)"

# Quits a running copy, then opens the fresh build.
app-run: app
	-osascript -e 'tell application id "pw.btv.justshare" to quit' 2>/dev/null
	open "$(APP)"

# Installs the app in /Applications and puts its bundled (signed) js on the PATH, so the CLI and
# the app share one binary and one Keychain grant.
JS_LINK ?= $(HOME)/.local/bin/js
app-install: app
	-osascript -e 'tell application id "pw.btv.justshare" to quit' 2>/dev/null
	rm -rf "/Applications/Just Share.app"
	ditto "$(APP)" "/Applications/Just Share.app"
	mkdir -p $(dir $(JS_LINK))
	ln -sf "/Applications/Just Share.app/Contents/MacOS/js" "$(JS_LINK)"
	open "/Applications/Just Share.app"
	@echo "installed /Applications/Just Share.app and $(JS_LINK)"

# Install the Claude Code skill that teaches agents to use js (copied, so it survives branch switches).
SKILLS_DIR ?= $(HOME)/.claude/skills
.PHONY: skill-install
skill-install:
	mkdir -p "$(SKILLS_DIR)/just-share"
	cp skills/just-share/SKILL.md "$(SKILLS_DIR)/just-share/SKILL.md"
	@echo "installed $(SKILLS_DIR)/just-share/SKILL.md"
