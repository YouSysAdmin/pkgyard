#!/usr/bin/env bash
# OS mirrors end to end: system repositories mirroring Alpine and Debian's security repository, machines pointed at
# them by the step repo setup gives, the distributions' own keys checking what the mirror serves as it was signed.
# Alpine installs tini through the mirror. Debian keeps the security sources alone, so its large main index is never
# fetched, checks the InRelease, and downloads the smallest package. Each package is kept for good, the indexes of
# both kept fresh ahead of the machines. Needs the internet, a few MB. See e2e-lib.sh.
set -euo pipefail

# shellcheck source=scripts/e2e-lib.sh
. "$(dirname "$0")/e2e-lib.sh"

"$cli" repo create alpine --upstream https://dl-cdn.alpinelinux.org/alpine --upstream-format apk --public >/dev/null
"$cli" repo create debian-security --upstream https://deb.debian.org/debian-security --upstream-format apt \
  --public >/dev/null

say "the indexes kept fresh ahead of any machine, pinned"
"$cli" repo refresh alpine --target v3.20/main/x86_64 >/dev/null
"$cli" repo refresh debian-security --target bookworm-security/main/amd64 >/dev/null
for repo in alpine debian-security; do
  for i in $(seq 1 100); do
    run=$("$cli" repo refresh "$repo")
    grep -q '^last run' <<<"$run" && break
    [ "$i" = 100 ] && { echo "$repo was never refreshed" >&2; exit 1; }
    sleep 0.3
  done
  grep -q 'failed' <<<"$run" && { echo "$run" >&2; exit 1; }
done
pinned() {
  docker compose exec -T postgres psql -U pkgyard -d "$db" -tAc \
    "SELECT count(*) FROM upstream_cache c JOIN repos r ON r.id = c.repo_id
     WHERE r.name = '$1' AND c.pinned AND c.path LIKE '$2'"
}
[ "$(pinned alpine 'v3.20/main/x86_64/APKINDEX.tar.gz')" = 1 ] || { echo "APKINDEX was not kept fresh" >&2; exit 1; }
[ "$(pinned debian-security 'dists/bookworm-security/main/binary-amd64/by-hash/SHA256/%')" = 1 ] ||
  { echo "the Packages by hash were not kept fresh" >&2; exit 1; }

say "Alpine through the mirror, as repo setup says"
E2E_SHELL=sh in_container alpine:3.20 "
  $(setup_steps alpine | grep -v '^sudo()')
  grep -q '/r/demo/alpine/apk/' /etc/apk/repositories || { cat /etc/apk/repositories; exit 1; }
  apk update -q
  apk add -q tini
  tini --version
  echo installed tini through the mirror
"

say "Debian's security repository through the mirror, as repo setup says, its InRelease checked with Debian's key"
in_container debian:12-slim "
  $(setup_steps debian-security)
  grep -q 'URIs: http://$host:$port/r/demo/debian-security/apt\$' /etc/apt/sources.list.d/debian.sources ||
    { cat /etc/apt/sources.list.d/debian.sources; exit 1; }
  grep -q 'URIs: http://deb.debian.org/debian\$' /etc/apt/sources.list.d/debian.sources ||
    { echo 'the main sources were rewritten too'; exit 1; }
  # The security sources alone, the main index is large.
  awk 'BEGIN { RS = \"\"; ORS = \"\\n\\n\" } /debian-security/' /etc/apt/sources.list.d/debian.sources >/tmp/security.sources
  mv /tmp/security.sources /etc/apt/sources.list.d/debian.sources
  apt-get update -q
  smallest=\$(apt-cache dumpavail | awk '/^Package:/ { p = \$2 } /^Size:/ { print \$2, p }' | sort -n | head -1 | cut -d' ' -f2)
  cd /tmp && apt-get download -q \"\$smallest\"
  ls /tmp/*.deb
  echo downloaded \$smallest through the mirror
"

kept() {
  docker compose exec -T postgres psql -U pkgyard -d "$db" -tAc \
    "SELECT count(*) FROM upstream_cache c JOIN repos r ON r.id = c.repo_id
     WHERE r.name = '$1' AND c.immutable AND c.status = 200 AND c.path LIKE '$2'"
}
[ "$(kept alpine '%/tini-%.apk')" -ge 1 ] || { echo "tini was not kept" >&2; exit 1; }
[ "$(kept debian-security 'pool/%.deb')" -ge 1 ] || { echo "the package was not kept" >&2; exit 1; }

say "ok"
