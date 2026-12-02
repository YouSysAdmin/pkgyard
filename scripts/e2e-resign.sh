#!/usr/bin/env bash
# OS mirrors signing again, end to end: a private repository holding apt, rpm, pacman and apk packages is the
# upstream, and a private mirror of each format reads it with a token of the upstream, fetches the keys it signs
# with and signs its indexes again with a key of its own. A Debian, a Rocky, an Arch and an Alpine container are each
# set up as repo setup says, as for a repository of its own, trust the mirror's key alone and install. See
# e2e-lib.sh.
set -euo pipefail

# The upstream is this very server.
export PKGYARD_MIRROR_ALLOW_PRIVATE=true
# shellcheck source=scripts/e2e-lib.sh
. "$(dirname "$0")/e2e-lib.sh"

say "the upstream: a private repository of every format"
"$cli" repo create kit >/dev/null
"$cli" push kit --dist trixie --wait internal/pkgformat/testdata/hello.deb
"$cli" push kit --dist el9 --wait internal/pkgformat/testdata/hello.rpm internal/pkgformat/testdata/hello-doc.rpm
"$cli" push kit --wait internal/pkgformat/testdata/hello.pkg.tar.zst
"$cli" push kit --dist v3.20 --wait internal/pkgformat/testdata/hello.apk
wait_for kit apt/dists/trixie/InRelease
wait_for kit rpm/el9/x86_64/repodata/repomd.xml.asc
wait_for kit arch/x86_64/kit.db.sig
wait_for kit apk/v3.20/main/x86_64/APKINDEX.tar.gz

say "the mirrors: a key of their own, the upstream read and its keys fetched with a token of the upstream"
"$cli" key create mirror >/dev/null
upstream_token=$("$cli" token create mirrors-read-kit --repo kit 2>/dev/null)
mirror() {
  local format=$1 key=$2 target=$3
  printf '%s\n' "$upstream_token" | "$cli" repo create "kit-$format" --upstream "$api/r/demo/kit/$format" \
    --upstream-format "$format" --upstream-password-stdin --resign --key mirror \
    --upstream-key-url "$api/r/demo/kit/$key" >/dev/null
  "$cli" repo refresh "kit-$format" --target "$target" --run >/dev/null
  "$cli" repo show "kit-$format" | grep -q 'signed again with mirror' ||
    { echo "kit-$format does not sign again" >&2; exit 1; }
}
mirror apt key.gpg trixie/main/amd64
mirror rpm key.gpg el9/x86_64
mirror arch key.gpg kit/x86_64
mirror apk key.rsa.pub v3.20/main/x86_64

fpr() { curl -sf -u "t:$token" "$api/r/demo/$1/key.asc" | gpg --with-colons --show-keys 2>/dev/null |
  awk -F: '/^fpr/ {print $10; exit}'; }
upstream_fpr=$(fpr kit)
mirror_fpr=$(fpr kit-apt)
[ -n "$mirror_fpr" ] && [ "$mirror_fpr" != "$upstream_fpr" ] ||
  { echo "the mirror's key $mirror_fpr is not its own, the upstream's is $upstream_fpr" >&2; exit 1; }

say "apt: a Debian machine trusting the mirror's key alone installs through it"
in_container "${PKGYARD_E2E_DEBIAN:-debian:12-slim}" "
  apt-get update -q >/dev/null && apt-get install -y -q curl ca-certificates gpg >/dev/null
  rm -f /etc/apt/sources.list /etc/apt/sources.list.d/*
  $(setup_steps kit-apt)
  grep -q '/r/demo/kit-apt/apt/ trixie main' /etc/apt/sources.list.d/demo-kit-apt.list ||
    { cat /etc/apt/sources.list.d/*; exit 1; }
  test \"\$(gpg --with-colons --show-keys /etc/apt/keyrings/demo-kit-apt.gpg | awk -F: '/^fpr/ {print \$10; exit}')\" = $mirror_fpr
  apt-get update -q
  apt-get install -y -q hello-pkgyard
  test -f /usr/share/hello/README
  echo installed through the apt mirror
"

say "rpm: a Rocky machine checks the repomd.xml the mirror signed and installs through it"
in_container "${PKGYARD_E2E_ROCKY:-rockylinux/rockylinux:9}" "
  $(setup_steps kit-rpm)
  grep -q '^baseurl=http://$host:$port/r/demo/kit-rpm/rpm/el9/\$basearch\$' /etc/yum.repos.d/demo-kit-rpm.repo ||
    { cat /etc/yum.repos.d/demo-kit-rpm.repo; exit 1; }
  dnf -y -q --disablerepo='*' --enablerepo=demo-kit-rpm install hello-pkgyard hello-pkgyard-doc
  test -f /usr/share/hello/README
  rpm -q --qf '%{ARCH}\n' hello-pkgyard-doc | grep -qx noarch
  echo installed through the rpm mirror
"

say "pacman: an Arch machine checks the database and the package the mirror signed"
in_container "${PKGYARD_E2E_ARCH:-archlinux:base}" "
  pacman-key --init >/dev/null 2>&1
  printf '[options]\\nArchitecture = auto\\nSigLevel = Required DatabaseRequired\\n' >/etc/pacman.conf
  $(setup_steps kit-arch)
  grep -q '^\\[kit-arch\\]' /etc/pacman.conf || { cat /etc/pacman.conf; exit 1; }
  pacman -Sy --noconfirm hello-pkgyard
  test -f /usr/share/hello/README
  echo installed through the pacman mirror
"

say "apk: an Alpine machine checks the APKINDEX the mirror signed and installs through it"
E2E_SHELL=sh in_container "${PKGYARD_E2E_ALPINE:-alpine:3.20}" "
  : >/etc/apk/repositories
  $(setup_steps kit-apk | grep -v '^sudo()')
  ls /etc/apk/keys/pkgyard-*.rsa.pub
  apk update
  apk add hello-pkgyard
  test -f /usr/share/hello/README
  echo installed through the apk mirror
"

say "ok"
