#!/usr/bin/env bash
# apt end to end: a public and a private repository holding the test package, and a Debian container that adds
# both, checks the signatures and installs, refused without a token. The public one holds an rpm and a pacman
# package beside it, served under their own directories. See e2e-lib.sh.
set -euo pipefail

image=${PKGYARD_E2E_IMAGE:-debian:12-slim}
# shellcheck source=scripts/e2e-lib.sh
. "$(dirname "$0")/e2e-lib.sh"

say "repositories and packages"
"$cli" repo create stable --public >/dev/null
"$cli" repo create secret >/dev/null
for repo in stable secret; do
  "$cli" push "$repo" --dist bookworm internal/pkgformat/testdata/hello.deb
done

say "a CI push again: refused with 3, skipped with --skip-existing, --wait until published"
ci=$("$cli" token create ci --permission write --repo stable 2>/dev/null)
set +e
PKGYARD_TOKEN=$ci PKGYARD_PROJECT='' "$cli" push stable --dist bookworm internal/pkgformat/testdata/hello.deb 2>/dev/null
code=$?
set -e
[ "$code" = 3 ] || { echo "a second push exited $code, not 3" >&2; exit 1; }
PKGYARD_TOKEN=$ci PKGYARD_PROJECT='' "$cli" push stable --dist bookworm --skip-existing --wait \
  internal/pkgformat/testdata/hello.deb internal/pkgformat/testdata/hello-doc.deb

say "the same repository takes an rpm and a pacman package in one push, pacman passing over the dist"
PKGYARD_TOKEN=$ci PKGYARD_PROJECT='' "$cli" push stable --dist el9 --wait \
  internal/pkgformat/testdata/hello.rpm internal/pkgformat/testdata/hello.pkg.tar.zst
curl -sf -o /dev/null "$api/r/demo/stable/rpm/el9/x86_64/repodata/repomd.xml"
curl -sf -o /dev/null "$api/r/demo/stable/arch/x86_64/stable.db"
shown=$("$cli" repo show stable)
grep -q 'apt, arch, rpm' <<<"$shown" || { echo "the repository does not list its formats" >&2; exit 1; }

say "wait for the indexes"
wait_for stable apt/dists/bookworm/InRelease
wait_for secret apt/dists/bookworm/InRelease

say "browsing: off by default, a listing once on, the private one still asks for a token"
code=$(curl -s -o /dev/null -w '%{http_code}' "$api/r/demo/stable/")
[ "$code" = 404 ] || { echo "a listing without browse answered $code" >&2; exit 1; }
"$cli" repo set stable --browse >/dev/null
"$cli" repo set secret --browse >/dev/null
curl -sf "$api/r/demo/stable/apt/dists/bookworm/" | grep -q 'href="InRelease"' ||
  { echo "the listing lacks InRelease" >&2; exit 1; }
code=$(curl -s -o /dev/null -w '%{http_code}' "$api/r/demo/stable/apt")
[ "$code" = 301 ] || { echo "a directory without its slash answered $code" >&2; exit 1; }
code=$(curl -s -o /dev/null -w '%{http_code}' "$api/r/demo/secret/")
[ "$code" = 401 ] || { echo "the private listing answered $code without a token" >&2; exit 1; }
curl -sf -u "t:$reader" "$api/r/demo/secret/apt/pool/" | grep -q 'href="main/"' ||
  { echo "the private listing refused its token" >&2; exit 1; }

say "install from the public repository in $image, set up as repo setup says"
in_container "$image" "
  apt-get update -q >/dev/null && apt-get install -y -q curl ca-certificates >/dev/null
  rm -f /etc/apt/sources.list /etc/apt/sources.list.d/*
  $(setup_steps stable --format apt --dist bookworm)
  apt-get -o Debug::Acquire::http=true update -q >/tmp/update 2>&1 || { cat /tmp/update; exit 1; }
  grep -q 'GET /r/demo/stable/apt/dists/bookworm/main/binary-amd64/by-hash/SHA512/' /tmp/update ||
    { grep '^GET' /tmp/update; echo 'apt did not read the index by its hash'; exit 1; }
  apt-get install -y -q hello-pkgyard
  test \"\$(cat /usr/share/hello/README)\" = hello
  dpkg-query -W -f='\${Version}\n' hello-pkgyard | grep -qx '1:1.2.3~rc1-2'
  echo installed from the public repository
"

say "the private repository installs with its token and refuses apt without one"
in_container "$image" "
  apt-get update -q >/dev/null && apt-get install -y -q curl ca-certificates >/dev/null
  rm -f /etc/apt/sources.list /etc/apt/sources.list.d/*
  $(setup_steps secret --dist bookworm)
  apt-get update -q
  apt-get install -y -q hello-pkgyard
  test -f /usr/share/hello/README
  echo installed from the private repository
  rm -f /etc/apt/auth.conf.d/* && rm -rf /var/lib/apt/lists/*
  apt-get update -q 2>&1 | tee /tmp/out || true
  grep -q 401 /tmp/out || { echo 'no 401 without a token'; exit 1; }
  if ls /var/lib/apt/lists/ | grep -q _Packages; then echo 'a package list came without a token'; exit 1; fi
"

say "a snapshot keeps machines on what it froze, a newer version goes to the live dist alone, replace rolls back"
"$cli" repo snapshot create stable --format apt --dist bookworm --name bookworm-snap >/dev/null
wait_for stable apt/dists/bookworm-snap/InRelease
"$cli" push stable --dist bookworm --wait internal/pkgformat/testdata/hello-new.deb
set +e
"$cli" push stable --dist bookworm-snap internal/pkgformat/testdata/hello-new.deb 2>/dev/null
code=$?
set -e
[ "$code" = 3 ] || { echo "a push into a snapshot exited $code, not 3" >&2; exit 1; }
in_container "$image" "
  apt-get update -q >/dev/null && apt-get install -y -q curl ca-certificates >/dev/null
  rm -f /etc/apt/sources.list /etc/apt/sources.list.d/*
  $(setup_steps stable --format apt --dist bookworm-snap)
  apt-get update -q >/dev/null
  apt-get install -y -q hello-pkgyard >/dev/null
  dpkg-query -W -f='\${Version}\n' hello-pkgyard | grep -qx '1:1.2.3~rc1-2'
  echo the snapshot installs the version it froze
"
"$cli" repo promote stable --format apt --from bookworm-snap --to bookworm --replace >/dev/null
for i in $(seq 1 50); do
  curl -sf "$api/r/demo/stable/apt/dists/bookworm/main/binary-amd64/Packages" | grep -q '1:1.2.4' || break
  [ "$i" = 50 ] && { echo "bookworm was not published again after the rollback" >&2; exit 1; }
  sleep 0.2
done
in_container "$image" "
  apt-get update -q >/dev/null && apt-get install -y -q curl ca-certificates >/dev/null
  rm -f /etc/apt/sources.list /etc/apt/sources.list.d/*
  $(setup_steps stable --format apt --dist bookworm)
  apt-get update -q >/dev/null
  apt-cache madison hello-pkgyard | grep -q '1.2.4' && { echo 'the rollback kept the newer version'; exit 1; }
  apt-get install -y -q hello-pkgyard >/dev/null
  dpkg-query -W -f='\${Version}\n' hello-pkgyard | grep -qx '1:1.2.3~rc1-2'
  echo the rolled back dist installs the version of the snapshot
"

say "ok"
