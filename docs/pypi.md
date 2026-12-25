# Python

A pypi repository is a Python package index at its own address: files uploaded to it with `twine upload`, and with an
upstream, every other project from that upstream through the [mirror](mirrors.md). One index then serves a project's
own packages and everything they depend on, with one token.

```sh
pkgyard repo create py --type pypi --upstream https://pypi.org/simple --private-name 'acme-*'
pkgyard repo setup py --token "$TOKEN"
```

The upstream is an index's root, the address pip would take as `--index-url`: `https://pypi.org/simple`, or a mirror
of it.

## Installing

pip and uv read the simple index at `<repository>/simple/`, as HTML (PEP 503) or JSON (PEP 691), each asking for the
one it prefers. With an upstream every project comes through the repository:

```sh
pip config set global.index-url https://token:pkgyard_at_...@pkgs.example.com/r/acme/py/simple/
export UV_DEFAULT_INDEX=https://token:pkgyard_at_...@pkgs.example.com/r/acme/py/simple/
pip install acme-billing
```

A private repository is read with a read token as the password in the address, pip and uv send it on to the files.
A public one needs no token. A server reached over plain http is a host pip has to be told to trust, the steps add
`pip config set global.trusted-host` for one.

A wheel's core metadata (PEP 658) is served beside it, so pip and uv resolve without downloading every wheel they
consider. A project's files are listed with their SHA-256, which both check.

Without an upstream the index holds its own projects alone, and their dependencies have to be there too. Pointing pip
at it with `--extra-index-url` beside pypi.org lets a project of the same name on pypi.org win, which is what
dependency confusion is: give the repository an upstream instead.

## Uploading

`twine upload` with a write token as the password, to the repository's `legacy/` address:

```sh
twine upload --repository-url https://pkgs.example.com/r/acme/py/legacy/ -u __token__ -p pkgyard_at_... dist/*
```

The name, version and Python a file is for are read from the file itself, a wheel's `METADATA` or an sdist's
`PKG-INFO`, and must be those its name says. A file once uploaded stays as it is: the same file name again is
refused with `File already exists`. twine's `--skip-existing` works against PyPI alone, a CI job that uploads twice
ignores that refusal itself. The console and `pkgyard package delete` remove a file.

## Your names and the upstream's

A project the repository holds is never asked of the upstream: its files are those uploaded here, whatever the
upstream has under the name. A private name, `--private-name acme-billing`, or every name it begins,
`--private-name 'acme-*'`, is never asked of it either, held or not, so a project somebody uploads to pypi.org under
the projects' names never reaches them. Names are compared as PEP 503 normalizes them, `Acme_Billing` is
`acme-billing`.

## What comes from the upstream

A project's page is kept five minutes and asked for again with its ETag. Its files are pointed at the repository, so
every file comes through it, kept for good, fetched once however many machines ask. pypi.org keeps its files on
another host, files.pythonhosted.org: a file is fetched from the address the upstream's page gives for it, and from
nowhere else. It is checked against the SHA-256 the page gives it, its core metadata too, and one that is another is
answered with a 502 and never kept. While the upstream does not answer, what is kept is served. See [Mirrors](mirrors.md) for the cache,
its limits and its metrics.
