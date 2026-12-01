#!/usr/bin/env bash
# pacman end to end: a public and a private pacman repository holding the test package and an any one, the
# packages signed by the server on upload, and an Arch container that trusts the key and installs with pacman
# requiring the signatures of the database and of every package, refused without a token. See e2e-lib.sh.
set -euo pipefail

image=${PKGYARD_E2E_IMAGE:-archlinux:base}
# shellcheck source=scripts/e2e-lib.sh
. "$(dirname "$0")/e2e-lib.sh"

say "repositories and packages"
"$cli" repo create tools --public >/dev/null
"$cli" repo create secret >/dev/null
for repo in tools secret; do
  "$cli" push "$repo" internal/pkgformat/testdata/hello.pkg.tar.zst internal/pkgformat/testdata/hello-doc.pkg.tar.zst
done

say "wait for the databases"
wait_for tools arch/x86_64/tools.db
wait_for secret arch/x86_64/secret.db

# The container's pacman knows our repository alone, so nothing is fetched from the Arch mirrors, and its keyring
# is made, as on a machine that ran once.
prepare="pacman-key --init >/dev/null 2>&1
  printf '[options]\\nArchitecture = auto\\nSigLevel = Required DatabaseRequired\\n' >/etc/pacman.conf"

say "install from the public repository in $image, set up as repo setup says"
in_container "$image" "
  $prepare
  $(setup_steps tools)
  pacman -Sy --noconfirm hello-pkgyard hello-pkgyard-doc
  test \"\$(cat /usr/share/hello/README)\" = hello
  pacman -Q hello-pkgyard | grep -qx 'hello-pkgyard 1:1.2.3~rc1-2'
  echo installed from the public repository, database and packages signed
"

say "the private repository installs with its token and refuses pacman without one"
in_container "$image" "
  $prepare
  $(setup_steps secret)
  pacman -Sy --noconfirm hello-pkgyard
  test -f /usr/share/hello/README
  echo installed from the private repository
  sed -i 's#//token:[^@]*@#//#' /etc/pacman.conf
  if pacman -Sy --noconfirm 2>/tmp/out; then echo 'synced without a token'; exit 1; fi
  grep -q 401 /tmp/out || { cat /tmp/out; echo 'no 401 without a token'; exit 1; }
"

say "ok"
