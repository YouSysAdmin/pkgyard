#!/usr/bin/env bash
# Several architectures end to end: one repository holding, in every format, a package built for arm64 alone and
# one for every architecture. An amd64 machine installs the second, an arm64 one both, each index built for the
# repository's architectures whether a package of them is there or not. pacman has no arm64 image, it runs on amd64
# alone. Then another architecture is added to the repository and its indexes appear. See e2e-lib.sh.
set -euo pipefail

# shellcheck source=scripts/e2e-lib.sh
. "$(dirname "$0")/e2e-lib.sh"

fixtures=internal/pkgformat/testdata

say "repositories and packages, arm64 and every architecture"
"$cli" repo create multi --public >/dev/null
"$cli" push multi --dist bookworm "$fixtures/hello-arm.deb" "$fixtures/hello-doc.deb" >/dev/null
"$cli" push multi --dist el9 "$fixtures/hello-arm.rpm" "$fixtures/hello-doc.rpm" >/dev/null
"$cli" push multi "$fixtures/hello-arm.pkg.tar.zst" "$fixtures/hello-doc.pkg.tar.zst" >/dev/null
"$cli" push multi --dist v3.20 "$fixtures/hello-arm.apk" "$fixtures/hello-doc.apk" >/dev/null

say "wait for the amd64 indexes, no amd64 package among them"
wait_for multi apt/dists/bookworm/main/binary-amd64/Packages
wait_for multi rpm/el9/x86_64/repodata/repomd.xml
wait_for multi arch/x86_64/multi.db
wait_for multi apk/v3.20/main/x86_64/APKINDEX.tar.gz

apt_prepare="apt-get update -q >/dev/null && apt-get install -y -q curl ca-certificates >/dev/null
  rm -f /etc/apt/sources.list.d/*"
pacman_prepare="pacman-key --init >/dev/null 2>&1
  printf '[options]\\nArchitecture = auto\\nSigLevel = Required DatabaseRequired\\n' >/etc/pacman.conf"

for platform in linux/amd64 linux/arm64; do
  export E2E_PLATFORM=$platform
  arm=""
  [ "$platform" = linux/arm64 ] && arm=hello-pkgyard-arm

  say "$platform: apt"
  in_container debian:12-slim "
    $apt_prepare
    $(setup_steps multi --format apt --dist bookworm)
    apt-get update -q >/dev/null
    apt-get install -y -q hello-pkgyard-doc $arm >/dev/null
    test -f /usr/share/hello-doc/README
    echo installed on \$(dpkg --print-architecture)
  "

  say "$platform: dnf"
  in_container rockylinux/rockylinux:9 "
    $(setup_steps multi --format rpm --dist el9)
    dnf -y -q --disablerepo='*' --enablerepo=demo-multi install hello-pkgyard-doc $arm
    test -f /usr/share/hello-doc/README
    echo installed on \$(uname -m)
  "

  say "$platform: apk"
  E2E_SHELL=sh in_container alpine:3.20 "
    : >/etc/apk/repositories
    $(setup_steps multi --format apk --dist v3.20)
    apk update >/dev/null
    apk add hello-pkgyard-doc $arm >/dev/null
    test -f /usr/share/hello-doc/README
    echo installed on \$(apk --print-arch)
  "

  if [ "$platform" = linux/amd64 ]; then
    say "$platform: pacman"
    in_container archlinux:base "
      $pacman_prepare
      $(setup_steps multi --format arch)
      pacman -Sy --noconfirm hello-pkgyard-doc >/dev/null
      test -f /usr/share/hello-doc/README
      echo installed on \$(uname -m)
    "
  fi
done

say "another architecture for the repository, named once, in each format's words"
"$cli" repo set multi --arch amd64,arm64,ppc64el >/dev/null
wait_for multi apt/dists/bookworm/main/binary-ppc64el/Packages
wait_for multi rpm/el9/ppc64le/repodata/repomd.xml
wait_for multi arch/powerpc64le/multi.db
wait_for multi apk/v3.20/main/ppc64le/APKINDEX.tar.gz
curl -sf "$api/r/demo/multi/apt/dists/bookworm/main/binary-ppc64el/Packages" | grep -q '^Package: hello-pkgyard-doc$' ||
  { echo "the ppc64el index does not list the package of every architecture" >&2; exit 1; }

say "ok"
