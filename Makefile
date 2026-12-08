PREFIX ?= $(HOME)/.local
BINDIR = $(DESTDIR)$(PREFIX)/bin
RUNTIME = $(DESTDIR)$(PREFIX)/libexec/agenux
PROGRAMS = agenux agenux-exec agenux-install agenux-state-check

.PHONY: build install test
build:
	mkdir -p build
	go build -trimpath -o build/ $(addprefix ./cmd/,$(PROGRAMS))

install: build
	install -d "$(BINDIR)" "$(RUNTIME)"
	install -m 0755 $(addprefix build/,$(PROGRAMS)) "$(BINDIR)"
	install -m 0644 bridge.ts requirements.txt "$(RUNTIME)"

test:
	go test ./cmd/... ./internal/...
