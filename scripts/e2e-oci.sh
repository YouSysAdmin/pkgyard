#!/usr/bin/env bash
# OCI end to end with the docker CLI of this machine, its daemon reaching the server at localhost, plain http there.
# docker signs in as repo setup says with a write token and pushes images built from scratch, nothing pulled from
# the internet: two architectures and a manifest list of both, under a path inside a private repository. After a
# logout nothing is pulled, signed in with a read token both architectures are, and the files in them are the ones
# built. A public repository is pulled without signing in, a blob mounted into it from the private one. docker's
# credentials stay in a directory of the run. Last, a public mirror of Docker Hub serves hello-world, a few KB, pulled
# twice and fetched once, and a sync rule fetches it ahead of any pull, pinned. Needs the internet for that. See
# e2e-lib.sh.
set -euo pipefail

E2E_HOST=localhost
# shellcheck source=scripts/e2e-lib.sh
. "$(dirname "$0")/e2e-lib.sh"

export DOCKER_CONFIG="$work/docker"
mkdir -p "$DOCKER_CONFIG"
# Credentials in this file alone: without a config Docker Desktop keeps them in the keychain.
echo '{"auths":{}}' >"$DOCKER_CONFIG/config.json"
# The CLI's plugins, compose and buildx, stay found.
[ -d "$HOME/.docker/cli-plugins" ] && ln -s "$HOME/.docker/cli-plugins" "$DOCKER_CONFIG/cli-plugins"
registry="localhost:$port"
"$cli" repo create images --type oci >/dev/null
"$cli" repo create pub --type oci --public >/dev/null
writer=$("$cli" token create ci --permission write 2>/dev/null)
login() { "$cli" repo setup images --token "$1" | grep '^echo .* | docker login'; }
image="$registry/demo/images/team/app"

say "build two images from scratch, one per architecture"
for arch in amd64 arm64; do
  mkdir -p "$work/ctx-$arch" && echo "hello from $arch" >"$work/ctx-$arch/hello.txt"
  printf 'FROM scratch\nCOPY hello.txt /hello.txt\n' >"$work/ctx-$arch/Dockerfile"
  docker build --quiet --platform "linux/$arch" -t "$image:$arch" "$work/ctx-$arch" >/dev/null
done

say "push them signed in with a write token, as repo setup says, and a manifest list of both"
eval "$(login "$writer")"
docker push --quiet "$image:amd64"
docker push --quiet "$image:arm64"
docker manifest create --insecure "$image:1.0" "$image:amd64" "$image:arm64" >/dev/null
docker manifest push --insecure "$image:1.0" >/dev/null
docker manifest inspect --insecure "$image:1.0" | grep -q '"architecture": "arm64"' ||
  { echo "the manifest list lacks arm64" >&2; exit 1; }

say "signed out nothing is pulled, signed in with a read token both architectures are"
docker logout "$registry" >/dev/null
docker rmi --force "$image:amd64" "$image:arm64" >/dev/null
if docker pull --quiet "$image:1.0" >/dev/null 2>&1; then echo "a private image was pulled signed out" >&2; exit 1; fi
eval "$(login "$reader")"
for arch in amd64 arm64; do
  docker pull --quiet --platform "linux/$arch" "$image:1.0" >/dev/null
  id=$(docker create --platform "linux/$arch" "$image:1.0" /hello.txt)
  got=$(docker cp "$id:/hello.txt" - | tar -xO)
  docker rm "$id" >/dev/null
  [ "$got" = "hello from $arch" ] || { echo "the $arch image holds '$got'" >&2; exit 1; }
  docker rmi --force "$image:1.0" >/dev/null
done
if docker push --quiet "$image:1.0" >/dev/null 2>&1; then echo "a read token pushed" >&2; exit 1; fi

say "a public repository: pushed to, a layer mounted from the private one, pulled signed out"
eval "$(login "$writer")"
docker pull --quiet --platform linux/amd64 "$image:1.0" >/dev/null
docker tag "$image:1.0" "$registry/demo/pub/app:1.0"
docker push "$registry/demo/pub/app:1.0" | tee "$work/push.log" >/dev/null
grep -q 'Mounted from demo/images/team/app' "$work/push.log" || { cat "$work/push.log"; echo "no layer was mounted" >&2; exit 1; }
docker logout "$registry" >/dev/null
docker rmi --force "$registry/demo/pub/app:1.0" "$image:1.0" >/dev/null
docker pull --quiet "$registry/demo/pub/app:1.0" >/dev/null
docker rmi --force "$registry/demo/pub/app:1.0" >/dev/null

say "a mirror of Docker Hub, hello-world pulled through it as repo setup says, by its library name and its short one"
"$cli" repo create hub --type oci --upstream https://docker.io --public >/dev/null
docker logout "$registry" >/dev/null 2>&1 || true
pull=$("$cli" repo setup hub | grep '^docker pull')
$pull >/dev/null
docker run --rm "$registry/demo/hub/library/hello-world:latest" | grep -q 'Hello from Docker!' ||
  { echo "the mirrored hello-world did not run" >&2; exit 1; }
docker pull --quiet "$registry/demo/hub/hello-world:latest" >/dev/null
# docker skips the layers its daemon has, so the blobs are read here: the index, the amd64 manifest, its config and
# layer, each checked against its digest, twice, the second time from the cache.
fetch_blobs() {
  python3 -I - "http://127.0.0.1:$port/v2/demo/hub/library/hello-world" <<'PY'
import hashlib, json, sys, urllib.request
base = sys.argv[1]
accept = "application/vnd.oci.image.index.v1+json, application/vnd.oci.image.manifest.v1+json"
def get(path, accept="*/*"):
    with urllib.request.urlopen(urllib.request.Request(base + path, headers={"Accept": accept})) as r:
        return r.read()
index = json.loads(get("/manifests/latest", accept))
child = next(m["digest"] for m in index["manifests"] if m["platform"]["architecture"] == "amd64")
manifest = json.loads(get("/manifests/" + child, accept))
for d in [manifest["config"]["digest"]] + [l["digest"] for l in manifest["layers"]]:
    body = get("/blobs/" + d)
    assert "sha256:" + hashlib.sha256(body).hexdigest() == d, d
print(len(manifest["layers"]) + 1)
PY
}
cached() {
  docker compose exec -T postgres psql -U pkgyard -d "$db" -tAc \
    "SELECT count(*) FROM upstream_cache WHERE path LIKE 'blobs/library/hello-world/%' AND status = 200"
}
# docker may have fetched the layers of this machine's platform through the mirror too, so the count is at least
# those read here, and a second read adds none.
blobs=$(fetch_blobs)
kept=$(cached)
[ "$kept" -ge "$blobs" ] || { echo "the mirror kept $kept blobs of hello-world, fewer than $blobs" >&2; exit 1; }
fetch_blobs >/dev/null
[ "$(cached)" = "$kept" ] || { echo "a second read fetched blobs again" >&2; exit 1; }
docker rmi --force "$registry/demo/hub/library/hello-world:latest" >/dev/null
if docker push --quiet "$registry/demo/hub/library/hello-world:latest" >/dev/null 2>&1; then
  echo "an image was pushed to a mirror" >&2
  exit 1
fi

say "a sync rule fetches hello-world ahead of any pull, pinned, and machines pull it from there"
"$cli" repo create hub-sync --type oci --upstream https://docker.io --public >/dev/null
"$cli" repo sync add hub-sync --image hello-world --tags latest --platform linux/amd64,linux/arm64 >/dev/null
for i in $(seq 1 100); do
  ran=$("$cli" repo sync list hub-sync --json | python3 -I -c 'import json,sys; r=json.load(sys.stdin)[0]; print(r["last_run_at"] is not None, r["last_error"])')
  [ "${ran%% *}" = True ] && break
  [ "$i" = 100 ] && { echo "the sync rule never ran" >&2; exit 1; }
  sleep 0.3
done
[ "$ran" = "True " ] || { echo "the sync rule failed: ${ran#* }" >&2; exit 1; }
pinned=$(docker compose exec -T postgres psql -U pkgyard -d "$db" -tAc \
  "SELECT count(*) FROM upstream_cache c JOIN repos r ON r.id = c.repo_id
   WHERE r.name = 'hub-sync' AND c.pinned AND c.path LIKE 'blobs/library/hello-world/%'")
[ "$pinned" -ge 4 ] || { echo "the rule pinned $pinned blobs, not the two of each platform" >&2; exit 1; }
docker pull --quiet "$registry/demo/hub-sync/hello-world:latest" >/dev/null
docker rmi --force "$registry/demo/hub-sync/hello-world:latest" >/dev/null

say "ok"
