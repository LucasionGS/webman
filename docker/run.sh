#!/bin/bash
##################################################
# webman test runner (Debian container, disposable)
##################################################
# Usage: docker/run.sh [--root] "<shell command>"
# Builds dist/linux_x64/bin/webman, then runs the command in a fresh container
# as the sudo-capable "tester" user (or as root with --root). The container is
# removed afterwards, so every run starts from a clean nginx install.
set -e
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
IMAGE="webman-test-debian"
AS_ROOT=0
if [[ "$1" == "--root" ]]; then
  AS_ROOT=1
  shift
fi

if ! docker image inspect "$IMAGE" > /dev/null 2>&1; then
  echo "Building $IMAGE..." >&2
  docker build -q -t "$IMAGE" -f "$ROOT/docker/Dockerfile.debian" "$ROOT/docker" > /dev/null
fi

make -s -C "$ROOT" build-x64 > /dev/null
docker run --rm -e "WEBMAN_AS_ROOT=$AS_ROOT" -v "$ROOT/dist/linux_x64/bin:/opt/webman/bin:ro" "$IMAGE" "$*"
