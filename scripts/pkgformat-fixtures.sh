#!/usr/bin/env bash
# Builds the small packages the pkgformat tests parse, one per format, with nfpm from PATH.
# Run from the repository root after changing what the tests expect.
set -euo pipefail

# The same bytes on every run, so the digests the tests name stay.
export SOURCE_DATE_EPOCH=1767225600

out=internal/pkgformat/testdata
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

mkdir -p "$work/root/usr/share/hello"
echo "hello" >"$work/root/usr/share/hello/README"

cat >"$work/nfpm.yaml" <<YAML
name: hello-pkgyard
arch: amd64
platform: linux
version: 1.2.3~rc1
release: 2
epoch: 1
maintainer: Pkgyard Tests <tests@example.com>
description: |
  A package for the pkgyard tests.
  Second line of the description.
vendor: Pkgyard
homepage: https://example.com/hello
license: MIT
mtime: "2026-01-01T00:00:00Z"
overrides:
  deb:
    depends: ["libc6 (>= 2.31)"]
  rpm:
    depends: ["glibc >= 2.31"]
  archlinux:
    depends: ["glibc>=2.31"]
  apk:
    depends: ["musl>=1.2"]
provides:
  - hello
contents:
  - src: $work/root/usr/share/hello/README
    dst: /usr/share/hello/README
  - dst: /usr/share/hello/empty
    type: dir
YAML

for packager in deb rpm archlinux apk; do
  nfpm package -f "$work/nfpm.yaml" -p "$packager" -t "$work/" >/dev/null
done

# A package of every architecture, deb all, rpm noarch, pacman any, apk noarch.
mkdir -p "$work/any"
sed -e 's/^name: hello-pkgyard$/name: hello-pkgyard-doc/' -e 's/^arch: amd64$/arch: all/' \
  -e 's#dst: /usr/share/hello/#dst: /usr/share/hello-doc/#' "$work/nfpm.yaml" >"$work/any.yaml"
for packager in deb rpm archlinux apk; do
  nfpm package -f "$work/any.yaml" -p "$packager" -t "$work/any/" >/dev/null
done

# A newer version of the same package, for retention.
mkdir -p "$work/new"
sed -e 's/^version: 1.2.3~rc1$/version: 1.2.4/' "$work/nfpm.yaml" >"$work/new.yaml"
nfpm package -f "$work/new.yaml" -p deb -t "$work/new/" >/dev/null

# A package of arm64 alone, for a repository that holds no amd64 package.
mkdir -p "$work/arm"
sed -e 's/^name: hello-pkgyard$/name: hello-pkgyard-arm/' -e 's/^arch: amd64$/arch: arm64/' \
  -e 's#dst: /usr/share/hello/#dst: /usr/share/hello-arm/#' "$work/nfpm.yaml" >"$work/arm.yaml"
for packager in deb rpm archlinux apk; do
  nfpm package -f "$work/arm.yaml" -p "$packager" -t "$work/arm/" >/dev/null
done

# A signed apk too, its signature segment comes before the control one.
openssl genrsa -out "$work/tests@example.com.rsa" 2048 2>/dev/null
mkdir -p "$work/signed"
sed "s#^license: MIT#license: MIT\napk:\n  signature:\n    key_file: $work/tests@example.com.rsa#" "$work/nfpm.yaml" >"$work/signed.yaml"
nfpm package -f "$work/signed.yaml" -p apk -t "$work/signed/" >/dev/null

rm -f "$out"/*
mv "$work"/*.deb "$out/hello.deb"
mv "$work"/*.rpm "$out/hello.rpm"
mv "$work"/*.pkg.tar.zst "$out/hello.pkg.tar.zst"
mv "$work"/*.apk "$out/hello.apk"
mv "$work"/signed/*.apk "$out/hello-signed.apk"
mv "$work"/any/*.deb "$out/hello-doc.deb"
mv "$work"/new/*.deb "$out/hello-new.deb"
mv "$work"/any/*.rpm "$out/hello-doc.rpm"
mv "$work"/any/*.pkg.tar.zst "$out/hello-doc.pkg.tar.zst"
mv "$work"/any/*.apk "$out/hello-doc.apk"
mv "$work"/arm/*.deb "$out/hello-arm.deb"
mv "$work"/arm/*.rpm "$out/hello-arm.rpm"
mv "$work"/arm/*.pkg.tar.zst "$out/hello-arm.pkg.tar.zst"
mv "$work"/arm/*.apk "$out/hello-arm.apk"
ls -l "$out"
