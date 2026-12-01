# Repositories

A repository belongs to a project and is of a type, set when it is made:

| Type     | What it serves                                                              | At                              |
| -------- | --------------------------------------------------------------------------- | ------------------------------- |
| `system` | apt, rpm, pacman and apk packages, each format under its own path           | `/r/<project>/<repo>/<format>/` |
|          | or a mirror of a distribution's repository, see [OS mirrors](os-mirrors.md) |                                 |
| `npm`    | an npm registry, see [npm](npm.md)                                          | `/r/<project>/<repo>/`          |
| `gem`    | a RubyGems mirror, or a private gem source, see [Gems](gems.md)             | `/r/<project>/<repo>/`          |
| `pypi`   | a Python package index, see [Python](pypi.md)                               | `/r/<project>/<repo>/`          |
| `oci`    | container images and OCI artifacts, see [Containers](oci.md)                | `/v2/<project>/<repo>/<image>`  |

```sh
pkgyard repo create stable                                     # system, the default
pkgyard repo create js --type npm --upstream https://registry.npmjs.org --private-name @acme
pkgyard repo create rubygems --type gem --upstream https://rubygems.org
pkgyard repo create py --type pypi --upstream https://pypi.org/simple
pkgyard repo create containers --type oci
```

The rest of this page is a system repository's. It holds packages of every OS format, so one name, one key, one
token and one page carry what a project ships for Debian, Fedora, Arch and Alpine. Each format is served under its
own directory, the key at the root, public to anyone or private to the project's tokens and members:

```
<public_url>/r/<project>/<repository>/key.asc
<public_url>/r/<project>/<repository>/apt/dists/bookworm/InRelease
<public_url>/r/<project>/<repository>/rpm/el9/x86_64/repodata/repomd.xml
<public_url>/r/<project>/<repository>/arch/x86_64/<repository>.db
<public_url>/r/<project>/<repository>/apk/v3.20/main/x86_64/APKINDEX.tar.gz
```

An upload's format is told from the file, `pkgyard push --format` names it. pacman takes no dist and passes over
`--dist`, so `pkgyard push app --dist el9 dist/*.rpm dist/*.pkg.tar.zst` places both. apk signs its index with the
key's RSA half: a repository whose key is Ed25519 refuses an apk upload, and one holding apk packages keeps an RSA
key.

## Formats

| Format | Clients          | Dist              | Component                    | Signed                                    |
| ------ | ---------------- | ----------------- | ---------------------------- | ----------------------------------------- |
| apt    | apt              | suite, `bookworm` | component, `main` (default)  | InRelease, Release.gpg                    |
| rpm    | dnf, yum, zypper | release, `el9`    | none                         | repomd.xml.asc, and each package (option) |
| arch   | pacman           | none              | none                         | the databases and each package, `.sig`    |
| apk    | apk              | branch, `v3.20`   | repository, `main` (default) | APKINDEX, with the key's RSA half         |

A package of every architecture, apt's `all`, rpm's `noarch`, pacman's `any`, apk's `noarch`, is stored once and
listed in every architecture's index.

## Publishing

An upload or a delete asks for its dist's index to be built again. A publisher in every server builds it once
nothing has come or gone for `publish.debounce`, signs it, and serves it in place of the old one at once. The
repository page shows a dist waiting and why its last build failed. `pkgyard push --wait` returns once it is
published, `pkgyard repo publish` and the console's Publish again build every index again.

After a rebuild the files the old index named stay served for ten minutes, so a client that read the old
`repomd.xml` still finds what it names. An apt suite says `Acquire-By-Hash: yes` and serves every Packages file by
its digest too, `by-hash/SHA256/<digest>` and `by-hash/SHA512/<digest>`, which apt reads instead of the name: a
client never mixes a Packages of the new index with the Release of the old one.

## Signing keys

Every repository signs with an OpenPGP key of its project, the project's `default` key when none is chosen, made on
first need with `signing.algorithm`. Keys are made on the server or imported unprotected (`pkgyard key create
--import`). The secret half never leaves the server, it is sealed with `crypto.encryption_key`.

- RSA 4096 is read by every client and is the one an apk repository can use: apk signs with the key's RSA half,
  served as `pkgyard-<last 16 of the fingerprint>.rsa.pub`.
- Ed25519 is smaller and read by recent apt, dnf and pacman.

Another key for a repository signs every index again, machines have to trust the new one.

### Package signatures

`sign_packages` decides whether an upload is signed with the repository's key: `all` (the default for rpm and
pacman), `unsigned` (rpm only: keep the signature a package came with) or `off`. An rpm is signed in its file, so
the stored file is not the uploaded one and `rpm -K` and dnf `gpgcheck=1` check it. A pacman package is signed
beside its file, served as `<file>.sig`. apt and apk check the signed index and the digests it lists.

## Architectures

Every dist has an index for each of the repository's `architectures` and for each one a package in it is built for.
A package of every architecture (`all`, `noarch`, `any`) is listed in all of them, so a machine finds it whatever
the repository holds for its own architecture. They are named once, in Debian's words, and each format says them its
own way:

| Named   | apt     | rpm         | pacman      | apk         |
| ------- | ------- | ----------- | ----------- | ----------- |
| amd64   | amd64   | x86_64      | x86_64      | x86_64      |
| arm64   | arm64   | aarch64     | aarch64     | aarch64     |
| armhf   | armhf   | armv7hl     | armv7h      | armv7       |
| armel   | armel   | armv5tel    | arm         | armhf       |
| i386    | i386    | i686        | i686        | x86         |
| ppc64el | ppc64el | ppc64le     | powerpc64le | ppc64le     |
| riscv64 | riscv64 | riscv64     | riscv64     | riscv64     |
| s390x   | s390x   | s390x       | s390x       | s390x       |
| loong64 | loong64 | loongarch64 | loong64     | loongarch64 |

Left empty, they are amd64 and arm64. Name others for machines of other architectures:

```sh
pkgyard repo set stable --arch amd64,arm64,armhf
```

Changing them builds every index again.

## Browsing

With `browse` on, a repository's address and every directory under it answer a browser with a listing of what is
there: the indexes, the packages, the keys, each a link. It is off by default, a package manager never needs it.

```sh
pkgyard repo set stable --browse
```

A private repository asks the browser for credentials, a token as the password, or reads a signed-in console session.

## Retention

`keep_versions` keeps that many versions of each package, per dist, component and architecture, the newest by the
format's own order (dpkg's, rpm's, pacman's, apk's), and deletes the older ones when the dist is next published.
0 keeps all. A pacman database lists the newest version of a name alone whatever is kept.

## Promote and snapshots

Promote copies packages of a format from one dist to another, every package or those named (`name` for every version
of it, `name@version` for one), the files shared, nothing uploaded again. The target is published once the copies are
in. With `--replace` the target holds what was promoted alone afterwards, the rest removed.

```sh
pkgyard repo promote acme --format apt --from testing --to bookworm --package hello
```

A snapshot freezes a dist as a new dist under its own name, which machines can name in their sources to stay on it.
Nothing writes to a snapshot: an upload, a delete and a promote into it are refused, retention leaves it alone. To
roll a dist back, promote the snapshot into it with replace. Deleting a snapshot removes its packages and its index.

```sh
pkgyard repo snapshot create acme --format apt --dist bookworm --name bookworm-2026.11
pkgyard repo promote acme --format apt --from bookworm-2026.11 --to bookworm --replace
pkgyard repo snapshot delete acme bookworm-2026.11 --format apt
```

The console does the same on a repository's Dists tab. pacman has no dists, so neither works for it.

## Access tokens

A token reads a project's repositories, or one of them. The write permission uploads to them too, the delete
permission deletes from them as well: `npm unpublish`, `gem yank`, an image or a tag deleted from the registry, a
package deleted through the API, a promote with `replace`. A machine
gives it as the password of the repository's URL (apt's `auth.conf.d`, dnf's `username`/`password`, the URL of
pacman and apk), CI as `PKGYARD_TOKEN`. It reaches nothing else: no other project, no members, no keys, no more
tokens. Refused tokens from one address are limited by `ratelimit.token_failures_per_minute`.

A token holds no more than whoever made it holds now. A maker removed from the project, given a narrower role,
disabled or deleted takes the tokens they made with them: they are refused until the maker holds their permission
again. A token CI keeps for long is best made by a service account.
