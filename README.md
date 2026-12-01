# PkgYard

Self-hosted package repositories for Linux distributions: apt, rpm, pacman and apk.

- A system repository holds every OS format, each under its own path, with one key, one token and one page.
- Public and private repositories, private ones read with an access token.
- Packages stored on local disk or in any S3 compatible store.
- Repository indexes generated and signed by the server, no distribution tools needed.
- A web console to manage repositories, packages, signing keys, tokens and members.
- Projects with roles, so several teams share one server.
- Webhooks, signed, retried, for CI, chats and deploys.
- A caching mirror of rubygems.org for Bundler, and private gem sources.
- An npm registry for the projects' packages, npmjs mirrored beside them, private scopes kept from it.
- A Python package index for pip and uv, twine uploading to it, pypi.org mirrored beside it.
- A container registry for docker, podman, containerd, crane, oras and helm, images under any path.
- Mirrors of Debian, Ubuntu, Fedora, Rocky, Arch and Alpine for machines in a closed network.

## Development

```sh
task dev-up         # Postgres in Docker on 5532
task set-password   # admin@example.com / 0123456789012
task run            # server on http://localhost:3000/app/
task check          # vet, lint, tests, console type-check and format
```

## Publishing from CI

Make an access token with the write permission, limited to the repository it publishes to, and give it to the job
as `PKGYARD_TOKEN` beside `PKGYARD_SERVER`:

```sh
pkgyard token create github --permission write --repo stable --expires 365
```

```sh
pkgyard push stable --dist bookworm --skip-existing --wait dist/*.deb
pkgyard push stable --dist el9 --skip-existing --wait dist/*.rpm dist/*.pkg.tar.zst
```

`--skip-existing` passes over a version already published, so a pipeline run again passes, and `--wait` returns
once the index holding the files is published. See `examples/github-actions.yml`.

The CLI also comes as an image, `ghcr.io/yousysadmin/pkgyard` (linux amd64 and arm64), with no entrypoint so it
runs as a job container as it is:

```yaml
# The packages come from a build job that uploaded them as the artifact packages.
publish:
    needs: build
    runs-on: ubuntu-latest
    container: ghcr.io/yousysadmin/pkgyard:latest
    env:
        PKGYARD_SERVER: https://pkgs.example.com
        PKGYARD_TOKEN: ${{ secrets.PKGYARD_TOKEN }}
    steps:
        - uses: actions/download-artifact@v4
          with: { name: packages, path: dist }
        # The first argument is the repository. A token of the project, not limited to one repository, pushes
        # to any of them.
        - run: |
              pkgyard push app --dist bookworm --skip-existing --wait dist/*.deb
              pkgyard push app-rpm --dist el9 --skip-existing --wait dist/*.rpm
```

```sh
docker run --rm -e PKGYARD_SERVER -e PKGYARD_TOKEN -v "$PWD/dist:/dist" ghcr.io/yousysadmin/pkgyard \
  sh -c 'pkgyard push app --dist bookworm --skip-existing --wait /dist/*.deb'
```

| Exit status | Meaning                                                     |
| ----------- | ----------------------------------------------------------- |
| 0           | done                                                        |
| 1           | failed                                                      |
| 2           | a usage error: a flag, an argument                          |
| 3           | already there: the version is published, the name is taken  |
| 4           | not allowed: the token is wrong, expired or may not do this |
| 5           | not published: the index failed or `--wait` timed out       |

## Pointing a machine at a repository

```sh
pkgyard repo setup stable --format apt --dist bookworm --token "$READ_TOKEN"
```

prints the commands for apt, dnf, pacman or apk, the same the console shows on a repository's Set up a machine tab.
