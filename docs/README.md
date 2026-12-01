# PkgYard documentation

- [Installing the server](install.md): packages, the container image, configuration, the first administrator.
- [Repositories](repositories.md): formats, dists and components, signing, retention, tokens.
- [npm](npm.md): a registry of the projects' packages, npmjs mirrored beside them, private scopes.
- [Gems](gems.md): a private gem source for Bundler, gem push and gem yank.
- [Mirrors](mirrors.md): a gem mirror of rubygems.org for Bundler, what is cached and for how long.
- [Webhooks](webhooks.md): events, the payload, checking the signature, retries.
- [Operations](operations.md): storage, several servers, the sweep, backups, metrics, upgrades.
- [Publishing from CI](../README.md#publishing-from-ci) and [pointing a machine at a repository](../README.md#pointing-a-machine-at-a-repository).

Every setting, with its default and its environment variable, is in [examples/pkgyard.yaml](../examples/pkgyard.yaml).
