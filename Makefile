PREFIX ?= $(HOME)/.local
BINDIR = $(DESTDIR)$(PREFIX)/bin
RUNTIME = $(DESTDIR)$(PREFIX)/libexec/agenux
PROGRAMS = agenux agenux-exec agenux-install agenux-state-check

VERSION_FLAGS = -ldflags "-X main.version=dev"
ifneq ($(RELEASE_VERSION),)
ifeq ($(strip $(RELEASE_DATE)),)
$(error RELEASE_DATE is required for release builds)
endif
VERSION_FLAGS = -ldflags "-X main.version=$(RELEASE_VERSION) -X main.versionDate=$(RELEASE_DATE)"
endif

.PHONY: build install test
build:
	mkdir -p build
	go build $(VERSION_FLAGS) -trimpath -o build/ $(addprefix ./cmd/,$(PROGRAMS))

install: VERSION_FLAGS =
install: build
	install -d "$(BINDIR)" "$(RUNTIME)"
	install -m 0755 $(addprefix build/,$(PROGRAMS)) "$(BINDIR)"
	install -m 0644 bridge.ts requirements.txt "$(RUNTIME)"

test:
	go test ./cmd/... ./internal/...
