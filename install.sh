#!/bin/sh
# Installs ProDashboard as a systemd service:
#   wget -nv -O- https://github.com/proilyxa/prodashboard/releases/latest/download/install.sh | sudo sh
# Flags after "sh -s --" go to "prodashboard install", for example:
#   ... | sudo sh -s -- --no-autostart --addr :3012
set -eu

BASE=${PRODASHBOARD_BASE:-https://github.com/proilyxa/prodashboard/releases}
VERSION=${VERSION:-latest}

fail() { echo "prodashboard: $*" >&2; exit 1; }

main() {
	[ "$(uname -s)" = Linux ] || fail "Linux only"
	[ "$(id -u)" = 0 ] || fail "run it as root, for example with sudo"
	case $(uname -m) in
		x86_64 | amd64) arch=amd64 ;;
		aarch64 | arm64) arch=arm64 ;;
		*) fail "unsupported CPU: $(uname -m)" ;;
	esac
	case $VERSION in
		latest) url=$BASE/latest/download ;;
		*) url=$BASE/download/$VERSION ;;
	esac

	if command -v curl >/dev/null; then
		get() { curl -fsSL --retry 3 -o "$2" "$1"; }
	elif command -v wget >/dev/null; then
		get() { wget -qO "$2" "$1"; }
	else
		fail "curl or wget is required"
	fi

	file=prodashboard-linux-$arch
	# Not /tmp: it is often mounted noexec.
	mkdir -p /opt
	dir=$(mktemp -d /opt/.prodashboard-XXXXXX)
	trap 'rm -rf "$dir"' EXIT
	trap 'exit 1' HUP INT TERM

	echo "Downloading ProDashboard ($VERSION, $arch)"
	get "$url/$file" "$dir/$file" || fail "cannot download $url/$file"
	get "$url/checksums.txt" "$dir/checksums.txt" || fail "cannot download the checksums"
	(cd "$dir" && grep " $file\$" checksums.txt | sha256sum -c - >/dev/null) || fail "checksum mismatch, nothing was installed"
	chmod 755 "$dir/$file"
	"$dir/$file" install "$@"
}

main "$@"
