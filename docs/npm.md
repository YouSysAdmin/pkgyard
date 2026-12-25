# npm

An npm repository is a registry at its own address: packages published to it with `npm publish`, and with an upstream,
every other package from that upstream through the [mirror](mirrors.md). One source then serves a project's own
packages and everything they depend on, with one token.

```sh
pkgyard repo create js --type npm --upstream https://registry.npmjs.org --private-name @acme
pkgyard repo setup js --token "$TOKEN"
```

npm, yarn and pnpm read the same `.npmrc`. With an upstream every package comes through the repository:

```sh
npm config set registry https://pkgs.example.com/r/acme/js/
npm config set //pkgs.example.com/r/acme/js/:_authToken pkgyard_at_...
# A private repository, for yarn classic, which sends the token for a scoped package alone otherwise:
echo '//pkgs.example.com/r/acme/js/:always-auth=true' >> ~/.npmrc
```

Without an upstream only the repository's scopes are pointed at it, `npm config set @acme:registry ...`, the rest
still comes from npmjs. The token is an access token: a read one installs from a private repository, a write one
publishes and sets dist-tags, a delete one removes dist-tags and unpublishes too. `npm whoami` says whose it is.

## Publishing

`npm publish` puts a version in the repository, its tarball checked against the integrity npm sent. A version once
published stays as it is, publishing it again is refused. `npm dist-tag add`, `rm` and `ls` set the tags, `latest`
is the version published last unless a tag says otherwise. `npm unpublish` removes a version, or a whole package, as the console and `pkgyard package delete` do.

`npm search` finds the packages held, then the upstream's, the private names left out. `npm audit` goes to the
upstream through its proxy, the names held and the private ones taken out of the request first: the projects' own
packages are never named to npmjs. Without an upstream there is no audit, npm says so and goes on.

## Your names and the upstream's

A name the repository holds is never asked of the upstream: its versions are those published here, whatever the
upstream has under it. A name under a private scope, `--private-name @acme`, is never asked of it either, held or
not, so a package somebody publishes on npmjs under the projects' scope never reaches them. Set the scopes the
projects publish under as private before they publish there.

## What comes from the upstream

The package's document, whole or the abbreviated one npm install asks for, is kept five minutes and asked for again
with its ETag. Its tarball URLs are pointed at the repository, so every tarball comes through it, kept for good,
fetched once however many machines ask. A tarball is checked against the integrity the document gives it, its shasum
when it has none, and one that is another is answered with a 502 and never kept. While the upstream does not answer, what is kept is served. See
[Mirrors](mirrors.md) for the cache, its limits and its metrics.
