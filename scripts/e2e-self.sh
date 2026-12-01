#!/usr/bin/env bash
# pkgyard published by pkgyard: the packages of a goreleaser snapshot, in the directory given (dist/ of
# `goreleaser release --snapshot --clean --skip=publish,docker`), pushed by publish-self.sh, then installed in Debian
# and Rocky from the one repository as repo setup says, and run. See e2e-lib.sh.
set -euo pipefail

snapshot=$(cd "${1:-dist}" && pwd)
# shellcheck source=scripts/e2e-lib.sh
. "$(dirname "$0")/e2e-lib.sh"

say "publish the snapshot"
PKGYARD_CLI=$cli bash "$(dirname "$0")/publish-self.sh" "$snapshot"

say "pkgyard-server from apt in debian"
in_container debian:12-slim "
  apt-get update -q >/dev/null && apt-get install -y -q curl ca-certificates >/dev/null
  rm -f /etc/apt/sources.list /etc/apt/sources.list.d/*
  $(setup_steps pkgyard --format apt --dist stable)
  apt-get update -q
  apt-get install -y -q pkgyard-server pkgyard
  pkgyard-server version && pkgyard version
  test -f /usr/lib/systemd/system/pkgyard-server.service && test -f /etc/pkgyard/pkgyard.yaml
  id pkgyard
"

say "pkgyard from dnf in rocky"
in_container rockylinux/rockylinux:9 "
  $(setup_steps pkgyard --format rpm --dist stable)
  dnf -y -q --disablerepo='*' --enablerepo=demo-pkgyard install pkgyard
  pkgyard version
"

say "ok"
