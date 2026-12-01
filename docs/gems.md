# Gems

A gem repository is a RubyGems source at its own address, of one of two kinds, set by its upstream:

- with an upstream, a mirror of it for Bundler, see [Mirrors](mirrors.md);
- without one, a private source of the gems pushed to it, described here.

The two stay apart: a mirror serves rubygems.org's index byte for byte, a private source its own.

```sh
pkgyard repo create acme-gems --type gem
pkgyard repo setup acme-gems --token "$TOKEN"
```

## Pushing

`gem push` takes an access token with the write permission as the API key:

```sh
GEM_HOST_API_KEY=pkgyard_at_... gem push --host https://pkgs.example.com/r/acme/acme-gems acme-billing-1.4.0.gem
```

`--host` is the repository's address without its last slash, gem push adds one of its own. A version once pushed
stays as it is, pushing it again is refused. `gem yank` removes one, with a token of the delete permission. The gems show on the console's
Packages tab, deleted there or with `pkgyard package delete` as well.

## Installing with Bundler

The Gemfile names the source for the gems it holds, the rest still comes from rubygems.org or its mirror:

```ruby
source "https://rubygems.org"

source "https://pkgs.example.com/r/acme/acme-gems/" do
  gem "acme-billing"
end
```

A private repository is read with a read token, given to Bundler once:

```sh
bundle config set --global https://pkgs.example.com/r/acme/acme-gems/ token:pkgyard_at_...
```

The `source ... do` block also keeps a gem of the same name somebody pushes to rubygems.org from ever being picked
for it.

The source serves the compact index Bundler reads, `versions`, `info/<gem>` and `names`, built from the gems held,
with their ETag and Repr-Digest so Bundler appends to its copy and checks it.

## Installing with gem

`gem install --source` adds the source to rubygems.org, the gem coming from it and its dependencies from either. gem
keeps no credentials of its own, so a private source carries a read token as the password in its address:

```sh
gem install acme-billing --source https://token:pkgyard_at_...@pkgs.example.com/r/acme/acme-gems/
```

Past the compact index gem asks for each version's specification in Ruby's Marshal format,
`quick/Marshal.4.8/<gem>-<version>.gemspec.rz`, which the server writes from the gemspec read at push.
