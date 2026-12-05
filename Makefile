SHELL := /bin/sh
VERSION ?= 0.2.0
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w \
	-X github.com/sanweiya/kitten-meta/internal/version.Version=$(VERSION) \
	-X github.com/sanweiya/kitten-meta/internal/version.Commit=$(COMMIT) \
	-X github.com/sanweiya/kitten-meta/internal/version.BuildTime=$(BUILD_TIME)
PREFIX ?= $(HOME)/.local
DESKTOP_DIR ?= $(shell xdg-user-dir DESKTOP 2>/dev/null || echo $(HOME)/Desktop)

.PHONY: all build test vet race integration install-user install-system uninstall-user clean run tray

all: build

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/kitten-meta ./cmd/kitten-meta
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/kitten-meta-daemon ./cmd/kitten-meta-daemon
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/kitten-meta-tray ./cmd/kitten-meta-tray

tray:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/kitten-meta-tray ./cmd/kitten-meta-tray

daemon:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/kitten-meta-daemon ./cmd/kitten-meta-daemon

test:
	go test -count=1 ./...

vet:
	go vet ./...

race:
	go test -race -count=1 ./...

integration:
	@test -n "$(MIHOMO)" || (echo "usage: make integration MIHOMO=/path/to/mihomo" >&2; exit 1)
	KITTEN_META_TEST_MIHOMO="$(MIHOMO)" go test ./internal/core -run RealMihomo -v

run: build
	./bin/kitten-meta

install-user: build
	install -Dm755 bin/kitten-meta $(PREFIX)/bin/kitten-meta
	install -Dm755 bin/kitten-meta-daemon $(PREFIX)/bin/kitten-meta-daemon
	install -Dm755 bin/kitten-meta-tray $(PREFIX)/bin/kitten-meta-tray
	install -Dm644 assets/kitten-meta.svg $(PREFIX)/share/icons/hicolor/scalable/apps/kitten-meta.svg
	@install -d $(PREFIX)/share/applications
	@sed 's|^Exec=kitten-meta|Exec=$(PREFIX)/bin/kitten-meta|' packaging/kitten-meta.desktop > $(PREFIX)/share/applications/kitten-meta.desktop
	@chmod 644 $(PREFIX)/share/applications/kitten-meta.desktop
	@if command -v gtk-update-icon-cache >/dev/null 2>&1; then gtk-update-icon-cache -f -t $(PREFIX)/share/icons/hicolor >/dev/null 2>&1 || true; fi
	@if command -v update-desktop-database >/dev/null 2>&1; then update-desktop-database $(PREFIX)/share/applications >/dev/null 2>&1 || true; fi
	@if [ -d "$(DESKTOP_DIR)" ] && [ "$(DESKTOP_DIR)" != "$(HOME)" ]; then 		install -m755 $(PREFIX)/share/applications/kitten-meta.desktop "$(DESKTOP_DIR)/kitten-meta.desktop"; 		if command -v gio >/dev/null 2>&1; then gio set "$(DESKTOP_DIR)/kitten-meta.desktop" metadata::trusted true >/dev/null 2>&1 || true; fi; 		echo "desktop shortcut: $(DESKTOP_DIR)/kitten-meta.desktop"; 	fi
	@if command -v desktop-file-validate >/dev/null 2>&1; then desktop-file-validate $(PREFIX)/share/applications/kitten-meta.desktop || true; fi
	@echo "installed to $(PREFIX)/bin; run: kitten-meta"

install-system: build
	@test "$$(id -u)" = "0" || (echo "install-system requires root" >&2; exit 1)
	install -Dm755 bin/kitten-meta /usr/local/bin/kitten-meta
	install -Dm755 bin/kitten-meta-daemon /usr/local/bin/kitten-meta-daemon
	install -Dm755 bin/kitten-meta-tray /usr/local/bin/kitten-meta-tray
	install -Dm644 assets/kitten-meta.svg /usr/share/icons/hicolor/scalable/apps/kitten-meta.svg
	install -Dm644 packaging/kitten-meta.desktop /usr/share/applications/kitten-meta.desktop
	@if command -v gtk-update-icon-cache >/dev/null 2>&1; then gtk-update-icon-cache -f -t /usr/share/icons/hicolor >/dev/null 2>&1 || true; fi
	@if command -v update-desktop-database >/dev/null 2>&1; then update-desktop-database /usr/share/applications >/dev/null 2>&1 || true; fi

uninstall-user:
	rm -f $(PREFIX)/bin/kitten-meta $(PREFIX)/bin/kitten-meta-daemon $(PREFIX)/bin/kitten-meta-tray
	rm -f $(PREFIX)/share/icons/hicolor/scalable/apps/kitten-meta.svg
	rm -f $(PREFIX)/share/applications/kitten-meta.desktop
	rm -f "$${XDG_CONFIG_HOME:-$(HOME)/.config}/autostart/kitten-meta.desktop"
	@if [ -d "$(DESKTOP_DIR)" ] && [ "$(DESKTOP_DIR)" != "$(HOME)" ]; then rm -f "$(DESKTOP_DIR)/kitten-meta.desktop"; fi

clean:
	rm -rf bin dist
