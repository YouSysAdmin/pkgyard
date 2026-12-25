# OS mirrors

A system repository can mirror one format of a distribution's repository instead of holding uploads: Debian or
Ubuntu for apt, Fedora or Rocky for dnf, Arch Linux for pacman, Alpine for apk. Machines in a closed network then
read their distribution from pkgyard alone, and every package crosses the internet once.

```sh
pkgyard repo create debian --upstream https://deb.debian.org/debian --upstream-format apt --public
pkgyard repo create debian-security --upstream https://deb.debian.org/debian-security --upstream-format apt --public
pkgyard repo create alpine --upstream https://dl-cdn.alpinelinux.org/alpine --upstream-format apk --public
pkgyard repo create rocky --upstream https://dl.rockylinux.org/pub/rocky --upstream-format rpm --public
pkgyard repo create arch --upstream https://geo.mirror.pkgbuild.com --upstream-format arch --public
```

The upstream is the address machines name in their sources. A mirror is served under its format's path,
`/r/<project>/debian/apt/`, the paths below it those of the upstream, and it takes no uploads: a repository holding
the projects' packages is a repository of its own. Each upstream is a repository with its own proxy of
`outbound.proxies`, so one mirror reaches its upstream through a proxy and another directly.

## Pointing a machine at it

The indexes are served as the distribution signed them. Machines keep trusting the distribution's key, as they do
without the mirror, and nothing is signed again. The step `pkgyard repo setup` and the console give rewrites the
upstream's address in the sources the machine has to the mirror's, and nothing else:

```sh
sudo sed -i 's#https\?://deb\.debian\.org/debian\([[:space:]/]\|$\)#https://pkgs.example.com/r/acme/debian/apt\1#g' \
  /etc/apt/sources.list.d/*.sources /etc/apt/sources.list.d/*.list /etc/apt/sources.list
```

`debian-security` is another address, a mirror of its own, the rewrite of `debian` leaves it alone. dnf's repository
files have their mirrorlist and metalink commented out and their baseurl pointed at the mirror, pacman's mirrorlist
names the mirror in the usual layout, `$repo/os/$arch`, and Alpine's repositories file has the address replaced. A
private mirror is read with an access token, as a repository holding packages is.

An upstream the machine does not name yet, a vendor's repository or another pkgyard's, is added as a repository of
its own instead: the Add as a repository choice of the console, `--mode add` of the CLI. The steps trust the key the
upstream signs its indexes with, from the address it publishes it at, and name the mirror with the dist and
components of the targets it keeps fresh, unless others are given:

```sh
pkgyard repo setup vendor --mode add --key-url https://pkgs.vendor.example/r/acme/kit/key.gpg --dist trixie
```

## What is kept, and for how long

Packages, and the indexes named by their digest (apt's `by-hash`, rpm's `repodata/<digest>-*`), never change: they are
kept for good, fetched once however many machines ask, read from the bucket by a presigned URL with
`storage.s3.redirect`. The indexes that name them, `InRelease` and `Release`, `repomd.xml`, a pacman database,
`APKINDEX.tar.gz`, are asked for again after five minutes with their ETag. apt and dnf read the rest by digest, so an
update upstream between two requests never mixes indexes of two versions. While the upstream does not answer, what
is kept is served. An index by its hash that is not what its name says is answered with a 502 and never kept: apt
would refuse it from every machine for as long as it was. A redirect of the upstream, to https or to a CDN, is followed.

## Signing again

A mirror of a repository the machines cannot reach, another pkgyard across a network boundary say, signs the
upstream's indexes again with a key of its own. What the upstream signed is checked against the keys it signs with
first, and what they did not sign is answered with a 502 and never signed, so a machine keeps the indexes it had.
Machines then trust the mirror's key, at its root as for any repository, are set up with the steps of a repository
of its own, and need no way to the upstream nor its key.

| Format | Signed again                                                               | Upstream key |
| ------ | -------------------------------------------------------------------------- | ------------ |
| apt    | `InRelease`, `Release.gpg`, the rest named by digest in the Release        | OpenPGP      |
| rpm    | `repomd.xml.asc`, the rest named by digest, packages keep their signature  | OpenPGP      |
| pacman | the database, without the packages' signatures, its `.sig`, each package's | OpenPGP      |
| apk    | the `APKINDEX` signature, packages named by digest in it                   | RSA, PEM     |

The mirror's key signs apk indexes with its RSA half, so an apk mirror needs an RSA key. A pacman mirror serves the
database under its own name, `<arch>/<repo>.db`, the upstream's is the last segment of its address.

```sh
echo "$UPSTREAM_READ_TOKEN" | pkgyard repo create kit --upstream https://pkgs.acme.example/r/acme/kit/apt \
  --upstream-format apt --upstream-password-stdin --resign \
  --upstream-key-url https://pkgs.acme.example/r/acme/kit/key.gpg
pkgyard repo setup kit --dist trixie
```

The upstream's key is fetched by the server through the upstream's proxy, with its credentials when the address is
the upstream's own origin, or given as a file with `--upstream-key-file`. The mirror signs with `--key`, the
project's default when not given. Whoever chooses the upstream and the keys trusted there chooses what a key of the
project signs, so making a mirror that signs again, or changing its upstream, upstream key, proxy or key, takes
`keys:write` beside `repos:write`. A refresh of an apt mirror checks the InRelease it fetches too, a failure shown on the Refresh tab.
The steps add the mirror as a repository of its own, `--mode add`, the upstream's sources on a machine left alone.

## What the upstream offers

The Upstream tab lists what the upstream offers, read out of the indexes the mirror keeps (apt's Packages of each
dist, rpm's primary, pacman's databases, `APKINDEX`): each package's name, version and architecture, and whether the
mirror keeps it already. Nothing is fetched for it, a package is cached when a machine installs it through the
mirror. An index lands with the first update of a machine, or ahead of one by a refresh. The Cache tab lists the
files kept.

## Keeping the indexes fresh

An index is fetched when a machine asks for it. A machine that asks while the upstream does not answer gets the
index last kept, however old. Kept fresh, a mirror fetches the indexes of its targets on a schedule too, before any
machine asks: the signed index, and what a client reads of it, kept whatever eviction says. Machines without a way
out then read an index of today, with no machine having asked for it first.

```sh
pkgyard repo refresh debian --target bookworm/main/amd64,bookworm-updates/main/amd64,bookworm/main/arm64
pkgyard repo refresh rocky --target 9/BaseOS/x86_64/os,9/AppStream/x86_64/os --every 12h
pkgyard repo refresh arch --target core/x86_64,extra/x86_64
pkgyard repo refresh alpine --target v3.20/main/x86_64,v3.20/community/x86_64 --run
pkgyard repo refresh debian --off
```

A target is in the format's words: dist/component/architecture for apt, the directory above `repodata` for rpm,
repository/architecture for pacman, branch/repository/architecture for apk. A run fetches apt's `InRelease` again and
the target's Packages and English translations by their hash, rpm's `repomd.xml`, its signature and what dnf reads
but the file lists and changelogs (large, read on demand), pacman's database and its signature, Alpine's
`APKINDEX.tar.gz`. It runs at once when set, then every six hours unless `--every` says otherwise (a minute at least), on one server at a
time, and the indexes by hash a newer index no longer names are released to eviction. The Refresh tab shows the last
run, the files it fetched or why it failed. Packages are fetched as machines ask for them.

Settings shows what the mirror holds and clears it, `mirror.unused_after` and `mirror.max_cache_size` bound it, see
[Mirrors](mirrors.md).
