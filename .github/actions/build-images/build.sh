#!/usr/bin/env bash
# Builds the server and web images compose.yaml runs into Docker, from their
# Dockerfiles, as a release does.
#
# Usage: build.sh [GO_CACHE_DIR]   (from the repository root)
#
# The server's Dockerfile keeps Go's module and build caches in cache mounts,
# which live in the builder and so start empty on every runner. With
# GO_CACHE_DIR, build.sh first unpacks GO_CACHE_DIR/go-cache.tar into them, if
# it's there, and otherwise packs what they hold after the build into it, for
# actions/cache to keep. Only compiler output and downloaded modules are in
# them, each found by the hash of what it was made from, and Go checks
# modules against go.sum.
set -euo pipefail

go_cache_dir="${1:-}"
# One plain image per target, which `docker save` and `docker load` handle.
export BUILDX_NO_DEFAULT_ATTESTATIONS=1

log() { printf '==> %s\n' "$*"; }

# The image the server is built in, so the cache steps pull nothing else. Its
# pin stays in one place, the Dockerfile.
golang="$(sed -nE 's/^FROM --platform=[^ ]+ (golang:[^ ]+) AS build$/\1/p' server/Dockerfile)"
if [[ -z "$golang" ]]; then
  echo "::error::Couldn't read the golang image from server/Dockerfile's 'FROM --platform=... golang:... AS build' line. Update the pattern in .github/actions/build-images/build.sh to match it." >&2
  exit 1
fi

# The cache mounts must be the ones server/Dockerfile names: a mount's ID is
# its target.
for mount in /go/pkg/mod /root/.cache/go-build; do
  if ! grep -qF -- "--mount=type=cache,target=$mount" server/Dockerfile; then
    echo "::error::server/Dockerfile no longer has a cache mount at $mount. Change the mounts in .github/actions/build-images/build.sh with it." >&2
    exit 1
  fi
done

# The cache steps run on every call, even when their inputs haven't changed:
# STAMP differs each time. (--no-cache would do that too, but it also starts
# every cache mount afresh.)
cache_args=(--progress plain --build-arg "GOLANG=$golang" --build-arg "STAMP=$(date +%s)-$$")

seed_go_cache() {
  log "Unpacking the Go caches"
  docker buildx build "${cache_args[@]}" \
    --output type=cacheonly --file - "$go_cache_dir" <<'DOCKERFILE'
ARG GOLANG
FROM ${GOLANG}
ARG STAMP
RUN --mount=type=bind,target=/seed \
    --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    tar -xf /seed/go-cache.tar -C /
DOCKERFILE
}

save_go_cache() {
  log "Packing the Go caches"
  mkdir -p "$go_cache_dir"
  local empty
  empty="$(mktemp -d)"
  docker buildx build "${cache_args[@]}" \
    --output type=local,dest="$go_cache_dir" --file - "$empty" <<'DOCKERFILE'
ARG GOLANG
FROM ${GOLANG} AS pack
ARG STAMP
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    mkdir /out && tar -cf /out/go-cache.tar -C / go/pkg/mod root/.cache/go-build
FROM scratch
COPY --from=pack /out/ /
DOCKERFILE
  rmdir "$empty"
}

# api and worker run the same image as migrate, so building migrate builds
# all three.
build() {
  docker buildx bake --progress plain --load --file compose.yaml "$1"
}

build_server() {
  if [[ -n "$go_cache_dir" && -f "$go_cache_dir/go-cache.tar" ]]; then seed_go_cache; fi
  build migrate
}

log "Building the images"
build web &
web_pid=$!
build_server
wait "$web_pid"

if [[ -n "$go_cache_dir" && "${SAVE_GO_CACHE:-false}" == "true" ]]; then save_go_cache; fi
