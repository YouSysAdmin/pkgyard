#!/usr/bin/env bash
# apk end to end: a public and a private apk repository holding the test package and a noarch one, and an Alpine
# container that trusts the repository's RSA key and installs, apk checking the signed APKINDEX, refused without a
# token. See e2e-lib.sh.
set -euo pipefail

image=${PKGYARD_E2E_IMAGE:-alpine:3.20}
# Alpine has no bash.
export E2E_SHELL=sh
# shellcheck source=scripts/e2e-lib.sh
. "$(dirname "$0")/e2e-lib.sh"

say "repositories and packages"
"$cli" repo create alpine --public >/dev/null
"$cli" repo create secret >/dev/null
for repo in alpine secret; do
  "$cli" push "$repo" --dist v3.20 internal/pkgformat/testdata/hello.apk internal/pkgformat/testdata/hello-doc.apk
done

say "wait for the indexes"
wait_for alpine apk/v3.20/main/x86_64/APKINDEX.tar.gz
wait_for secret apk/v3.20/main/x86_64/APKINDEX.tar.gz
say "install from the public repository in $image, set up as repo setup says"
in_container "$image" "
  echo 'http://$host:$port/r/demo/alpine/apk/v3.20/main' >/etc/apk/repositories
  if apk update >/tmp/out 2>&1; then cat /tmp/out; echo 'the index was taken without its key'; exit 1; fi
  grep -q UNTRUSTED /tmp/out || { cat /tmp/out; echo 'refused for another reason'; exit 1; }
  : >/etc/apk/repositories
  $(setup_steps alpine --dist v3.20)
  apk update
  apk add hello-pkgyard hello-pkgyard-doc
  test \"\$(cat /usr/share/hello/README)\" = hello
  apk info -e hello-pkgyard-doc >/dev/null
  echo installed from the public repository, the index signed
"

say "the private repository installs with its token and refuses apk without one"
in_container "$image" "
  : >/etc/apk/repositories
  $(setup_steps secret --dist v3.20)
  apk update
  apk add hello-pkgyard
  test -f /usr/share/hello/README
  echo installed from the private repository
  sed -i 's#//token:[^@]*@#//#' /etc/apk/repositories
  if apk update 2>/tmp/out; then echo 'updated without a token'; exit 1; fi
"

say "ok"
