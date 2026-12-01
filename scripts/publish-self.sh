#!/usr/bin/env bash
# Publishes the packages goreleaser made, in dist/ or the directory given, to a pkgyard: one public repository,
# PKGYARD_REPO (pkgyard by default), made when missing, holding every format, the packages pushed into the channel
# PKGYARD_CHANNEL (stable by default) and published before it returns. PKGYARD_SERVER and PKGYARD_TOKEN name the
# server, the CLI is pkgyard from PATH or PKGYARD_CLI.
set -euo pipefail

dir=${1:-dist}
cli=${PKGYARD_CLI:-pkgyard}
repo=${PKGYARD_REPO:-pkgyard}
channel=${PKGYARD_CHANNEL:-stable}

"$cli" repo show "$repo" >/dev/null 2>&1 || "$cli" repo create "$repo" --public >/dev/null

push() {
  local pattern=$1
  shift
  # The pattern is a glob on purpose, it names the files of a format.
  # shellcheck disable=SC2206
  local files=("$dir"/$pattern)
  [ -e "${files[0]}" ] || return 0
  "$cli" push "$repo" "$@" --skip-existing --wait "${files[@]}"
}

push '*.deb' --dist "$channel"
push '*.rpm' --dist "$channel"
