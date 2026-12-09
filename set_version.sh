#!/bin/bash
#####################################
# webman tool developed by Lucasion #
#####################################
# Sets the version in internal/buildinfo/buildinfo.go, the one place it is stored.
# Usage: ./set_version.sh 1.2.3

VERSION="$1"
if [[ -z "$VERSION" ]]; then
  echo "Usage: ./set_version.sh <version>"
  exit 2
fi
if [[ ! "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  echo "Invalid version: $VERSION. Must match x.y.z or x.y.z-prerelease."
  exit 2
fi

DIR="$(cd "$(dirname "$0")" && pwd)"

sed -i "s/^var Version = \".*\"/var Version = \"$VERSION\"/" "$DIR/internal/buildinfo/buildinfo.go"

echo "Done! Set the version to $VERSION"
