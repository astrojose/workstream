#!/bin/sh
# Install the Workstream CLI from GitHub releases.
#
#   curl -fsSL https://workstream.astrojose.xyz/install.sh | sh
#
# Environment:
#   WORKSTREAM_VERSION      Release tag to install, such as v0.2.0 (default: latest)
#   WORKSTREAM_INSTALL_DIR  Directory for the binary (default: ~/.local/bin)
set -eu

REPO_URL="${WORKSTREAM_RELEASES_URL:-https://github.com/astrojose/workstream/releases}"

say() { printf '%s\n' "$*"; }
fail() {
  printf 'workstream install: %s\n' "$*" >&2
  exit 1
}
need() { command -v "$1" >/dev/null 2>&1 || fail "$1 is required"; }
# -q ignores ~/.curlrc so user curl defaults cannot change downloads or output.
fetch() { curl -q -fsSL "$@"; }

detect_os() {
  case "$(uname -s)" in
    Darwin) echo darwin ;;
    Linux) echo linux ;;
    *) fail "unsupported operating system: $(uname -s)" ;;
  esac
}

detect_arch() {
  arch="$(uname -m)"
  # A shell running under Rosetta reports x86_64 on Apple silicon.
  if [ "$arch" = x86_64 ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null)" = 1 ]; then
    arch=arm64
  fi
  case "$arch" in
    x86_64 | amd64) echo amd64 ;;
    arm64 | aarch64) echo arm64 ;;
    *) fail "unsupported architecture: $arch" ;;
  esac
}

latest_version() {
  # The latest-release page redirects to /tag/<version>, which avoids the API rate limit.
  url="$(fetch -I -o /dev/null -w '%{url_effective}' "$REPO_URL/latest")" ||
    fail "could not find the latest release at $REPO_URL"
  tag="${url##*/}"
  case "$tag" in
    v*) echo "$tag" ;;
    *) fail "could not determine the latest release" ;;
  esac
}

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d ' ' -f 1
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | cut -d ' ' -f 1
  else
    fail "sha256sum or shasum is required"
  fi
}

main() {
  need curl
  need tar
  os="$(detect_os)"
  arch="$(detect_arch)"
  version="${WORKSTREAM_VERSION:-$(latest_version)}"
  case "$version" in v*) ;; *) version="v$version" ;; esac
  install_dir="${WORKSTREAM_INSTALL_DIR:-$HOME/.local/bin}"
  archive="workstream_${version#v}_${os}_${arch}.tar.gz"
  base="$REPO_URL/download/$version"

  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT INT TERM

  say "Downloading Workstream $version for $os/$arch"
  fetch -o "$tmp/$archive" "$base/$archive" || fail "could not download $base/$archive"
  fetch -o "$tmp/checksums.txt" "$base/checksums.txt" || fail "could not download checksums"

  expected="$(awk -v f="$archive" '$2 == f { print $1 }' "$tmp/checksums.txt")"
  [ -n "$expected" ] || fail "no checksum listed for $archive"
  [ "$(sha256 "$tmp/$archive")" = "$expected" ] || fail "checksum mismatch for $archive"

  tar -xzf "$tmp/$archive" -C "$tmp" workstream
  mkdir -p "$install_dir"
  # Replace through a rename so a running binary is never overwritten in place.
  cp "$tmp/workstream" "$install_dir/.workstream.new"
  chmod 755 "$install_dir/.workstream.new"
  mv -f "$install_dir/.workstream.new" "$install_dir/workstream"

  say "Installed $("$install_dir/workstream" version) to $install_dir/workstream"
  case ":$PATH:" in
    *":$install_dir:"*) ;;
    *)
      say ""
      say "$install_dir is not on your PATH. Add it with:"
      case "${SHELL:-}" in
        */fish) say "  fish_add_path $install_dir" ;;
        */zsh) say "  echo 'export PATH=\"$install_dir:\$PATH\"' >> ~/.zshrc" ;;
        *) say "  echo 'export PATH=\"$install_dir:\$PATH\"' >> ~/.bashrc" ;;
      esac
      ;;
  esac
  say ""
  say "Next: run 'workstream init'"
}

# Everything runs from here, so a partially downloaded script does nothing.
main "$@"
