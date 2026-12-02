#!/bin/sh
# MizbanCloud CLI installer for Linux and macOS.
#
#   curl -fsSL https://raw.githubusercontent.com/mizbancloud/cli/main/install.sh | sh
#
# Downloads the release binary for this OS/architecture from
# https://github.com/mizbancloud/cli/releases, verifies it against the
# release's SHA256SUMS and installs it as "mizban".
#
# Environment variables:
#   MIZBAN_VERSION       release tag to install, e.g. v1.2.0 (default: latest)
#   MIZBAN_INSTALL_DIR   target directory (default: /usr/local/bin when run
#                        as root, otherwise ~/.local/bin)
#   MIZBAN_DOWNLOAD_URL  base URL serving the release files (mirrors, tests)

set -eu

REPO="mizbancloud/cli"

info() { printf 'mizban install: %s\n' "$*" >&2; }
fail() {
	printf 'mizban install: ERROR: %s\n' "$*" >&2
	exit 1
}

detect_os() {
	case "$(uname -s)" in
	Linux) echo linux ;;
	Darwin) echo darwin ;;
	*) fail "unsupported operating system: $(uname -s) (on Windows use install.ps1)" ;;
	esac
}

detect_arch() {
	case "$(uname -m)" in
	x86_64 | amd64) echo amd64 ;;
	aarch64 | arm64) echo arm64 ;;
	*) fail "unsupported architecture: $(uname -m)" ;;
	esac
}

download() {
	# download URL DEST
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 3 -o "$2" "$1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$1"
	else
		fail "curl or wget is required"
	fi
}

sha256_of() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | awk '{print $1}'
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | awk '{print $1}'
	elif command -v openssl >/dev/null 2>&1; then
		openssl dgst -sha256 "$1" | awk '{print $NF}'
	else
		fail "sha256sum, shasum or openssl is required to verify the download"
	fi
}

main() {
	os=$(detect_os)
	arch=$(detect_arch)
	name="mizban-${os}-${arch}"

	if [ -n "${MIZBAN_DOWNLOAD_URL:-}" ]; then
		base="${MIZBAN_DOWNLOAD_URL%/}"
	elif [ -n "${MIZBAN_VERSION:-}" ]; then
		base="https://github.com/${REPO}/releases/download/${MIZBAN_VERSION}"
	else
		base="https://github.com/${REPO}/releases/latest/download"
	fi

	tmp=$(mktemp -d "${TMPDIR:-/tmp}/mizban.XXXXXX") || fail "cannot create a temporary directory"
	trap 'rm -rf "$tmp"' EXIT
	trap 'exit 1' HUP INT TERM

	info "downloading ${name} from ${base}"
	download "${base}/${name}" "${tmp}/${name}" || fail "download failed: ${base}/${name}"
	download "${base}/SHA256SUMS" "${tmp}/SHA256SUMS" || fail "download failed: ${base}/SHA256SUMS"

	# Lines look like "<sha256>  <file>" (or "<sha256> *<file>").
	expected=$(awk -v f="$name" '{ n = $2; sub(/^\*/, "", n); if (n == f) { print tolower($1); exit } }' "${tmp}/SHA256SUMS")
	[ -n "$expected" ] || fail "no checksum for ${name} in SHA256SUMS"
	actual=$(sha256_of "${tmp}/${name}")
	if [ "$expected" != "$actual" ]; then
		fail "CHECKSUM MISMATCH for ${name}: expected ${expected}, got ${actual}. The download is corrupt or was tampered with; nothing was installed."
	fi
	info "checksum verified (${actual})"

	if [ -n "${MIZBAN_INSTALL_DIR:-}" ]; then
		dir="$MIZBAN_INSTALL_DIR"
	elif [ "$(id -u)" -eq 0 ]; then
		dir=/usr/local/bin
	else
		dir="${HOME}/.local/bin"
	fi
	mkdir -p "$dir" || fail "cannot create ${dir}"
	chmod 0755 "${tmp}/${name}"
	mv -f "${tmp}/${name}" "${dir}/mizban" || fail "cannot write ${dir}/mizban"
	info "installed ${dir}/mizban"

	case ":${PATH}:" in
	*":${dir}:"*) ;;
	*) info "note: ${dir} is not in your PATH; add it with: export PATH=\"${dir}:\$PATH\"" ;;
	esac

	"${dir}/mizban" --version
}

main "$@"
