#!/bin/sh
# Install Kitten Meta from a checkout. Default is a user-level install.
set -eu

mode=user
for arg in "$@"; do
	case "$arg" in
		--user) mode=user ;;
		--system) mode=system ;;
		-h|--help)
			echo "usage: $0 [--user|--system]"
			exit 0
			;;
		*) echo "unknown option: $arg" >&2; exit 1 ;;
	esac
done

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"

if [ ! -x bin/kitten-meta ] || [ ! -x bin/kitten-meta-daemon ] || [ ! -x bin/kitten-meta-tray ]; then
	make build
fi

if [ "$mode" = system ]; then
	[ "$(id -u)" = 0 ] || { echo "system install requires root" >&2; exit 1; }
	prefix=/usr/local
	icon_dir=/usr/share/icons/hicolor/scalable/apps
	desktop_dir=/usr/share/applications
else
	prefix="${HOME}/.local"
	icon_dir="${prefix}/share/icons/hicolor/scalable/apps"
	desktop_dir="${prefix}/share/applications"
fi

install -Dm755 bin/kitten-meta "$prefix/bin/kitten-meta"
install -Dm755 bin/kitten-meta-daemon "$prefix/bin/kitten-meta-daemon"
install -Dm755 bin/kitten-meta-tray "$prefix/bin/kitten-meta-tray"
install -Dm644 assets/kitten-meta.svg "$icon_dir/kitten-meta.svg"
install -d "$desktop_dir"
if [ "$mode" = user ]; then
	sed "s|^Exec=kitten-meta|Exec=$prefix/bin/kitten-meta|" packaging/kitten-meta.desktop > "$desktop_dir/kitten-meta.desktop"
	chmod 644 "$desktop_dir/kitten-meta.desktop"
else
	install -Dm644 packaging/kitten-meta.desktop "$desktop_dir/kitten-meta.desktop"
fi

if command -v gtk-update-icon-cache >/dev/null 2>&1; then
	gtk-update-icon-cache -f -t "$(dirname "$(dirname "$icon_dir")")" >/dev/null 2>&1 || true
fi
if command -v update-desktop-database >/dev/null 2>&1; then
	update-desktop-database "$desktop_dir" >/dev/null 2>&1 || true
fi

if [ "$mode" = user ]; then
	desktop_user=$(xdg-user-dir DESKTOP 2>/dev/null || echo "$HOME/Desktop")
	if [ -n "$desktop_user" ] && [ -d "$desktop_user" ] && [ "$desktop_user" != "$HOME" ]; then
		install -m755 "$desktop_dir/kitten-meta.desktop" "$desktop_user/kitten-meta.desktop"
		if command -v gio >/dev/null 2>&1; then
			gio set "$desktop_user/kitten-meta.desktop" metadata::trusted true >/dev/null 2>&1 || true
		fi
		echo "Desktop shortcut: $desktop_user/kitten-meta.desktop"
	fi
fi

if command -v desktop-file-validate >/dev/null 2>&1; then
	desktop-file-validate "$desktop_dir/kitten-meta.desktop" || true
fi

echo "Kitten Meta installed to $prefix"
if [ "$mode" = user ]; then
	echo "Start menu entry and desktop shortcut are installed."
fi
echo "Run: kitten-meta"
echo "The daemon and tray companion are launched automatically; pass --no-tray to start without a tray."
