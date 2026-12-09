#!/bin/bash
#####################################
# webman tool developed by Lucasion #
#####################################
# Installs the latest webman release (or WEBMAN_VERSION=x.y.z) to /usr/local/bin (or INSTALL_DIR).
# Usage: curl -fsSL https://raw.githubusercontent.com/LucasionGS/webman/release/install.sh | bash

REPO="LucasionGS/webman"
INSTALL_DIR="${INSTALL_DIR:-/usr/local/bin}"
WEBMAN_VERSION="${WEBMAN_VERSION:-}"

# Prints a message in green.
printf_green() {
  printf "\033[32m%s\033[0m\n" "$1"
}

# Prints a message in red to stderr.
printf_red() {
  printf "\033[31m%s\033[0m\n" "$1" >&2
}

# Prints the release platform string for this machine, e.g. linux_x64.
detect_platform() {
  if [[ "$(uname -s)" != "Linux" ]]; then
    printf_red "webman only runs on Linux. This machine reports: $(uname -s)"
    return 1
  fi
  case "$(uname -m)" in
    x86_64 | amd64) echo "linux_x64" ;;
    aarch64 | arm64) echo "linux_arm64" ;;
    *)
      printf_red "There is no webman build for this architecture: $(uname -m). Build it from source with \"make build\"."
      return 1
      ;;
  esac
}

# Downloads a URL to a file with curl or wget.
download() {
  local URL="$1"
  local OUT="$2"
  if command -v curl > /dev/null 2>&1; then
    curl -fsSL -o "$OUT" "$URL"
  elif command -v wget > /dev/null 2>&1; then
    wget -q -O "$OUT" "$URL"
  else
    printf_red "Install curl or wget first."
    return 1
  fi
}

# Prints the install dir, or its nearest existing parent when it doesn't exist yet.
existing_dir() {
  local DIR="$INSTALL_DIR"
  while [[ ! -d "$DIR" && "$DIR" != "/" ]]; do
    DIR="$(dirname "$DIR")"
  done
  echo "$DIR"
}

# Runs a command as root when the install dir (or the parent it will be created in) isn't writable.
as_installer() {
  if [[ -w "$(existing_dir)" ]]; then
    "$@"
  elif [[ "$(id -u)" -eq 0 ]]; then
    "$@"
  elif command -v sudo > /dev/null 2>&1; then
    sudo "$@"
  else
    printf_red "$INSTALL_DIR isn't writable and sudo isn't installed. Run this as root or set INSTALL_DIR."
    return 1
  fi
}

main() {
  local PLATFORM
  PLATFORM="$(detect_platform)" || exit 1

  local BASE="https://github.com/$REPO/releases/latest/download"
  local LABEL="the latest webman"
  if [[ -n "$WEBMAN_VERSION" ]]; then
    BASE="https://github.com/$REPO/releases/download/v${WEBMAN_VERSION#v}"
    LABEL="webman ${WEBMAN_VERSION#v}"
  fi

  local TMP
  TMP="$(mktemp -d)" || exit 1
  trap 'rm -rf "$TMP"' EXIT

  echo "Downloading $LABEL for $PLATFORM..."
  if ! download "$BASE/webman-$PLATFORM" "$TMP/webman-$PLATFORM" || ! download "$BASE/SHA256SUMS" "$TMP/SHA256SUMS"; then
    printf_red "Failed to download $LABEL from github.com/$REPO. Check that the release exists and that this machine can reach GitHub."
    exit 1
  fi

  echo "Verifying the checksum..."
  if ! (cd "$TMP" && grep " webman-$PLATFORM\$" SHA256SUMS | sha256sum -c --status -); then
    printf_red "The checksum of webman-$PLATFORM doesn't match SHA256SUMS. Nothing was installed."
    exit 1
  fi
  chmod 755 "$TMP/webman-$PLATFORM"

  local VERSION
  if ! VERSION="$("$TMP/webman-$PLATFORM" version 2> /dev/null | head -n 1)"; then
    printf_red "The downloaded binary doesn't run on this machine. Nothing was installed."
    exit 1
  fi

  echo "Installing to $INSTALL_DIR..."
  as_installer mkdir -p "$INSTALL_DIR" || exit 1
  as_installer install -m 755 "$TMP/webman-$PLATFORM" "$INSTALL_DIR/webman" || exit 1
  as_installer ln -sf webman "$INSTALL_DIR/wm" || exit 1

  printf_green "Done! Installed $VERSION to $INSTALL_DIR/webman (alias: wm)"
  if ! command -v webman > /dev/null 2>&1; then
    echo "$INSTALL_DIR isn't on your PATH yet. Add it, then run \"webman\" to get started."
  else
    echo "Run \"webman\" to get started. Update later with \"webman update\"."
  fi
}

main "$@"
