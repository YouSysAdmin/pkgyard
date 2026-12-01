#!/usr/bin/env bash
# pypi end to end: a private pypi repository mirroring pypi.org, acme-* kept from it. A Python container set up as repo
# setup says installs twine through the mirror, every file from here though pypi.org keeps its files on another host,
# and uploads hello-pkgyard, a wheel and an sdist, with a write token. Clean machines install it with pip and with uv,
# its dependency six coming through the mirror. A name under acme- the repository does not hold is not found, though
# the upstream is asked nothing. Needs the internet. See e2e-lib.sh.
set -euo pipefail

image=${PKGYARD_E2E_IMAGE:-python:3.12-slim}
# shellcheck source=scripts/e2e-lib.sh
. "$(dirname "$0")/e2e-lib.sh"

"$cli" repo create py --type pypi --upstream https://pypi.org/simple --private-name 'acme-*' >/dev/null
writer=$("$cli" token create ci --permission write --repo py 2>/dev/null)
steps() { "$cli" repo setup py --token "$1" | awk '/^# [0-9]+\. Install/ {exit} {print}'; }
fixtures="$PWD/internal/domain/pypi/testdata"

say "install twine through the mirror and upload with it, as repo setup says with a write token"
in_container "$image" "
  $(steps "$writer" | grep -v '^twine')
  pip install --quiet --disable-pip-version-check twine
  $(steps "$writer" | grep '^twine' | sed 's#dist/\*#/fixtures/*#')
  if $(steps "$writer" | grep '^twine' | sed 's#dist/\*#/fixtures/*#') >/tmp/again 2>&1; then
    echo 'the same files were taken again'; exit 1
  fi
  grep -q 'File already exists' /tmp/again || { cat /tmp/again; exit 1; }
  echo installed twine through the mirror, uploaded, refused the same files again
" -v "$fixtures:/fixtures:ro"

say "install it with pip on a clean machine, six through the mirror"
in_container "$image" "
  $(steps "$reader" | grep -v "^twine")
  pip install --disable-pip-version-check hello-pkgyard
  python -c 'import hello_pkgyard, six; print(hello_pkgyard.hi())' | grep -qx 'hello from a private wheel'
  pip download --quiet --disable-pip-version-check --no-deps --no-binary :all: -d /tmp/src hello-pkgyard==1.0.0
  ls /tmp/src | grep -qx hello_pkgyard-1.0.0.tar.gz
  if pip download --quiet --no-deps -d /tmp/x acme-nothing 2>/dev/null; then echo 'a private name was found'; exit 1; fi
  echo installed with pip, the sdist downloaded too
"

say "install it with uv on a clean machine"
in_container "$image" "
  $(steps "$reader" | grep -v "^twine")
  pip install --quiet --disable-pip-version-check uv
  uv venv --quiet /venv
  VIRTUAL_ENV=/venv uv pip install hello-pkgyard
  /venv/bin/python -c 'import hello_pkgyard; print(hello_pkgyard.hi())' | grep -qx 'hello from a private wheel'
  echo installed with uv
"

grep -q 'request.path=/r/demo/py/files/hello-pkgyard/hello_pkgyard-1.0.0-py3-none-any.whl.metadata .*response.status=200' \
  "$work/server.log" || { echo "no client read the wheel's core metadata" >&2; exit 1; }
# A file is streamed, which the request log leaves out: the cache says what came through the mirror.
six=$(docker compose exec -T postgres psql -U pkgyard -d "$db" -tAc \
  "SELECT count(*) FROM upstream_cache WHERE path LIKE 'files/six/six-%.whl' AND status = 200")
[ "$six" -ge 1 ] || { echo "six was not served through the mirror" >&2; exit 1; }
cached=$(docker compose exec -T postgres psql -U pkgyard -d "$db" -tAc \
  "SELECT count(*) FROM upstream_cache WHERE path LIKE 'simple/acme-%' OR path LIKE 'simple/hello-pkgyard%'")
[ "$cached" = 0 ] || { echo "a held or private name was asked of the upstream" >&2; exit 1; }

say "ok"
