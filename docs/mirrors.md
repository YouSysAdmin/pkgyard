# Mirrors

A repository can mirror a format from an upstream: a client asks the mirror, a file it does not have yet is fetched
from the upstream, kept, and served from then on. Machines then build while the upstream is slow or down, and fetch
each file across the internet once. gem, a RubyGems source as rubygems.org, npm, a registry as registry.npmjs.org
beside the packages published to the repository (see [npm](npm.md)), pypi, an index as pypi.org beside the files
uploaded to it (see [Python](pypi.md)), and oci, a container registry as Docker Hub (see [Containers](oci.md)), are
mirrored today.

```sh
pkgyard repo create rubygems --type gem --upstream https://rubygems.org
pkgyard repo setup rubygems --token "$READ_TOKEN"
```

A gem repository is a mirror served at its own address, its upstream a setting, Settings on the console. Another
address drops what was cached, it was another's. It holds no packages of its own: private gems, when they come, go in
a repository of their own, named in the Gemfile beside rubygems.org.

## Pointing Bundler at it

The Gemfile keeps `source "https://rubygems.org"`. Bundler is told to ask the mirror in its place, and to go to
rubygems.org itself when the mirror cannot be reached within three seconds:

```sh
bundle config set --global mirror.https://rubygems.org https://pkgs.example.com/r/acme/rubygems/
bundle config set --global mirror.https://rubygems.org.fallback_timeout 3
# A private repository, a read token:
bundle config set --global https://pkgs.example.com/r/acme/rubygems/ token:pkgyard_at_...
```

The Set up a machine tab and `pkgyard repo setup` give these with the repository's address.

The Cache tab of a mirror lists the files it keeps, searched by their path, packages or indexes, a package by the name
and version its file name gives, with when each was fetched and last asked for, and drops one, fetched again when next
asked for. The repository list counts a mirror's cached packages, each version once, and the size of everything it keeps. Settings shows what a mirror has
cached, and Clear cache drops all of it, every file fetched again when next asked
for, `DELETE /api/v1/repos/<repo>/cache` through the API. An oci mirror lists its cached images on its Images tab.

## An upstream that signs in

A paid or private source, Sidekiq Pro's gems or a company's npm registry on GitHub, or a registry that limits who does
not sign in, takes credentials. The repository keeps them sealed on the server and signs in for every machine, which
uses a token of the repository instead: the real credentials are never handed to a developer, and a token is revoked
without asking the vendor for new ones.

A user and its password are sent as basic auth, a token alone as a bearer, as npm sends its `_authToken`. They are
sent to the upstream's own address only, never to a file it lists on another host. An address carrying them, as a
Gemfile source does, gives them up: they are taken out of it, never stored in it or shown.

```sh
echo "$SIDEKIQ_PASSWORD" | pkgyard repo create sidekiq --type gem --upstream https://gems.contribsys.com \
    --upstream-user 1c --upstream-password-stdin
echo "$GITHUB_TOKEN" | pkgyard repo create acme-npm --type npm --upstream https://npm.pkg.github.com \
    --upstream-password-stdin
```

A gem source that signs in is a private one the Gemfile names by its own address, so Bundler's mirror is set for that
address, `source "https://gems.contribsys.com"` in the Gemfile without credentials. One that does not is taken for
rubygems.org or a mirror of it.

The cache is served to whoever reads the repository: a public repository of a paid source serves it to anyone.

## What is kept, and for how long

| Path                                                                  | Kept                                               |
| --------------------------------------------------------------------- | -------------------------------------------------- |
| `gems/*.gem`, `quick/Marshal.4.8/*`                                   | for good, a pushed version never changes           |
| `versions`, `names`, `info/*`, `specs.4.8.gz` and the other full ones | five minutes, then asked for again with their ETag |
| a path the upstream does not have                                     | a minute                                           |

Nothing else of the upstream is reached: the mirror is no open proxy to its API.

The client gets the upstream's bytes and headers (`ETag`, `Repr-Digest`), so Bundler appends to its copy of the
index with a `Range` and checks it as it would against rubygems.org. A file asked for by many clients at once is
fetched once. When the upstream fails or does not answer within `mirror.upstream_timeout`, what is cached is served
as it is, stale or not, and a file never fetched answers 502.

Gems are read through the server, or from the bucket by a presigned URL with `storage.s3.redirect`, as packages are.
The cache is cut down by the sweep: `mirror.unused_after` drops what nobody asked for that long (90 days),
`mirror.max_cache_size` caps every repository's cache together, the least recently asked for going first.
`pkgyard repo show` and the Settings tab say how much is cached.

## Through a proxy

Inside a private network the way out is often a proxy, and not the same one for every upstream: rubygems.org through
an exit in Europe, a mirror in the same country directly. The server's configuration names the proxies, each
repository and each webhook picks one of them, or none, the default:

```yaml
outbound:
    proxies:
        - eu=socks5h://user:secret@exit-eu.corp:1080
        - cn=http://proxy-cn.corp:3128
```

```sh
pkgyard repo create rubygems --type gem --upstream https://rubygems.org --proxy eu
pkgyard repo create gems-cn --type gem --upstream https://mirrors.example.cn/rubygems
pkgyard webhook create deploy --url https://ci.example.com/hooks --proxy eu
```

A proxy is `http://`, `https://`, `socks5://`, or `socks5h://` for one that resolves the names itself, with
`user:password@` when it asks for them. The addresses and credentials stay in the configuration: the console and the
API show the names alone, a project member picks among them and cannot aim the server at an address of their own. A
proxy the configuration no longer names fails the repository's requests until another is picked, they never go out
directly instead.

The proxy itself may be on a private address. What it is asked for is checked as a direct request would be: an
address that is not public, or a name that resolves here to one, is refused before the proxy sees it. A name that
does not resolve here is the proxy's to resolve.

An upstream is reached at public addresses only, as a webhook is: a project member cannot aim one at the server's own
network. `mirror.allow_private` lets it be a private address, a mirror of an internal source.

`pkgyard_mirror_requests_total{result}` counts what the mirrors answered with: `hit`, `miss`, `revalidated`, `stale`,
`error`.
