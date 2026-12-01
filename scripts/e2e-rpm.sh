#!/usr/bin/env bash
# rpm end to end: a public and a private rpm repository holding the test package and a noarch one, both signed by
# the server on upload, and a Rocky container that adds both with gpgcheck and repo_gpgcheck, so dnf checks every
# package and the signed repomd.xml, and installs, refused without a token. See e2e-lib.sh.
set -euo pipefail

image=${PKGYARD_E2E_IMAGE:-rockylinux/rockylinux:9}
# shellcheck source=scripts/e2e-lib.sh
. "$(dirname "$0")/e2e-lib.sh"

say "repositories and packages"
"$cli" repo create tools --public >/dev/null
"$cli" repo create secret >/dev/null
for repo in tools secret; do
  "$cli" push "$repo" --dist el9 internal/pkgformat/testdata/hello.rpm internal/pkgformat/testdata/hello-doc.rpm
done

say "wait for the repodata"
wait_for tools rpm/el9/x86_64/repodata/repomd.xml
wait_for secret rpm/el9/x86_64/repodata/repomd.xml

say "install from the public repository in $image, set up as repo setup says"
in_container "$image" "
  $(setup_steps tools --dist el9)
  dnf -y -q --disablerepo='*' --enablerepo=demo-tools install hello-pkgyard hello-pkgyard-doc
  test \"\$(cat /usr/share/hello/README)\" = hello
  rpm -q --qf '%{EPOCH}:%{VERSION}-%{RELEASE}.%{ARCH}\n' hello-pkgyard | grep -qx '1:1.2.3~rc1-2.x86_64'
  rpm -q --qf '%{ARCH}\n' hello-pkgyard-doc | grep -qx noarch
  curl -sf -o /tmp/hello.rpm 'http://$host:$port/r/demo/tools/rpm/el9/x86_64/Packages/h/hello-pkgyard-1.2.3~rc1-2.x86_64.rpm'
  rpm -K /tmp/hello.rpm | grep -q 'digests signatures OK'
  echo installed from the public repository, every package signed
"

say "the private repository installs with its token and refuses dnf without one"
in_container "$image" "
  $(setup_steps secret --dist el9)
  dnf -y -q --disablerepo='*' --enablerepo=demo-secret install hello-pkgyard
  test -f /usr/share/hello/README
  echo installed from the private repository
  sed -i '/^username=/d; /^password=/d' /etc/yum.repos.d/demo-secret.repo
  dnf clean all >/dev/null
  if dnf -y -q --disablerepo='*' --enablerepo=demo-secret makecache 2>/tmp/out; then
    echo 'the private repository answered without a token'; exit 1
  fi
  grep -q 'Cannot download repomd.xml' /tmp/out || { cat /tmp/out; echo 'refused for another reason'; exit 1; }
"

say "ok"
