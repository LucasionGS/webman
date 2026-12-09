#!/bin/bash
##################################################
# webman test runner with a Pebble ACME server
##################################################
# Usage: docker/pebble.sh [--root] "<shell command>"
# Like docker/run.sh, but also starts the Pebble test CA (ghcr.io/letsencrypt/pebble)
# on a private docker network and makes the test container trust it, so certbot can
# really issue certificates:
#   certbot ... --server https://pebble:14000/dir
#   webman cert issue SITE --server https://pebble:14000/dir
# Pebble runs with PEBBLE_VA_ALWAYS_VALID=1, so no real DNS or inbound traffic is needed.
#
# certbot runs through webman's privileged helper, which gives it a clean
# environment, so REQUESTS_CA_BUNDLE can't reach it. Pebble's CA goes into the
# container's system trust store instead (Debian's certifi uses that store).
set -e
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
IMAGE="webman-test-debian"
PEBBLE_IMAGE="ghcr.io/letsencrypt/pebble:latest"
AS_ROOT=0
if [[ "$1" == "--root" ]]; then
  AS_ROOT=1
  shift
fi

if ! docker image inspect "$IMAGE" > /dev/null 2>&1; then
  echo "Building $IMAGE..." >&2
  docker build -q -t "$IMAGE" -f "$ROOT/docker/Dockerfile.debian" "$ROOT/docker" > /dev/null
fi
if ! docker image inspect "$PEBBLE_IMAGE" > /dev/null 2>&1; then
  echo "Pulling $PEBBLE_IMAGE..." >&2
  docker pull -q "$PEBBLE_IMAGE" > /dev/null
fi

make -s -C "$ROOT" build-x64 > /dev/null

SUFFIX="$$"
NET="webman-pebble-$SUFFIX"
PEBBLE="webman-pebble-ca-$SUFFIX"
WORK="$(mktemp -d)"
cleanup() {
  docker rm -f "$PEBBLE" > /dev/null 2>&1 || true
  docker network rm "$NET" > /dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

docker network create "$NET" > /dev/null
# The ACME server's TLS certificate is signed by Pebble's test minica; its root ships in the image.
docker create --name "$PEBBLE" --network "$NET" --network-alias pebble \
  -e PEBBLE_VA_ALWAYS_VALID=1 -e PEBBLE_VA_NOSLEEP=1 -e PEBBLE_WFE_NONCEREJECT=0 \
  "$PEBBLE_IMAGE" > /dev/null
docker cp "$PEBBLE:/test/certs/pebble.minica.pem" "$WORK/pebble.minica.crt"
docker start "$PEBBLE" > /dev/null

PRELUDE='update-ca-certificates > /dev/null 2>&1
for i in $(seq 1 30); do curl -sf -o /dev/null https://pebble:14000/dir && break; sleep 1; done
curl -sf -o /dev/null https://pebble:14000/dir || { echo "Pebble did not come up" >&2; exit 1; }
exec /entrypoint.sh "$@"'

docker run --rm --network "$NET" -e "WEBMAN_AS_ROOT=$AS_ROOT" \
  -v "$ROOT/dist/linux_x64/bin:/opt/webman/bin:ro" \
  -v "$WORK/pebble.minica.crt:/usr/local/share/ca-certificates/pebble-minica.crt:ro" \
  --entrypoint bash "$IMAGE" -c "$PRELUDE" _ "$*"
