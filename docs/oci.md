# Containers

An oci repository is a container registry: images and other OCI artifacts pushed with docker, podman, buildah, crane,
oras or helm, and pulled by them and by containerd. The registry is at the server's root, `/v2/`, as every client
expects, and an image is named by its full name:

```
pkgs.example.com/acme/containers/backend/api:1.4
                 ^^^^ ^^^^^^^^^^ ^^^^^^^^^^^
               project repository  image, any path inside it
```

The repository is what access is set on: public or private, its tokens, its settings. Images inside it are any
paths, made by pushing them, nothing to create first. A repository of its own is worth it when something differs:
public images beside private ones, another team with other tokens.

```sh
pkgyard repo create containers --type oci
pkgyard repo setup containers --token "$TOKEN"
```

## Signing in

An access token is the password, the user name is anything. A write token pushes, a read token pulls:

```sh
echo "$TOKEN" | docker login pkgs.example.com -u token --password-stdin
docker tag app pkgs.example.com/acme/containers/backend/api:1.4
docker push pkgs.example.com/acme/containers/backend/api:1.4
```

A public repository is pulled without signing in. The registry follows the token flow Docker Hub does: a client is
sent to `/v2/token`, which answers the access token it signed in with, or an anonymous one that reads public
repositories alone.

A Kubernetes cluster pulls a private repository's images with a pull secret of a read token:

```sh
kubectl create secret docker-registry pkgyard --docker-server=pkgs.example.com \
  --docker-username=token --docker-password=pkgyard_at_...
```

docker talks to a registry over https, plain http is taken for `localhost` alone, or for a host named in the
daemon's `insecure-registries`.

## What it holds

Layers and configs are kept once, by their digest, whatever repositories and images share them: a layer pushed to
one repository and then to another is mounted, not sent again, when the token reads both. Multi-architecture images
(an index or a Docker manifest list) are kept with the image of each platform. A manifest that refers to another, a
signature or an SBOM pushed by cosign or oras, is listed by the referrers API.

The console's Images tab lists each image with its tags, what each points at, the platforms of a multi-architecture
one and what pulling it fetches. A tag is removed alone, the image staying, pulled by its digest, or the image is
deleted with every tag on it. Through the registry API a delete takes a token with the delete permission, a write
token pushes alone. A layer no image names any more is unlinked a day later and its bytes collected.

Pushing a manifest and removing one or a tag are in the audit trail, and are `package.uploaded` and
`package.deleted` events for webhooks, the image's full name as the package's name.

## Mirrors

An oci repository with an upstream mirrors another registry: Docker Hub, ghcr.io, quay.io, registry.k8s.io or one of
the network. Each upstream is a repository of its own, with its own proxy of `outbound.proxies`, so one mirror goes
out through a proxy and another straight to a registry nearby. It holds nothing pushed to it, a repository that holds
pushed images is not turned into a mirror.

```sh
pkgyard repo create hub --type oci --upstream https://registry-1.docker.io --public
echo "$GHCR_TOKEN" | pkgyard repo create ghcr --type oci --upstream https://ghcr.io \
  --upstream-user acme-bot --upstream-password-stdin --proxy eu
```

`docker.io` and `hub.docker.com` are taken for `https://registry-1.docker.io`, the host of Docker Hub's API. The user
and password are optional: Docker Hub limits pulls without them, a private image needs them. The password, or a
token, is kept sealed with `crypto.encryption_key` and never answered.

Images are pulled by their full name, the upstream's name after the repository's:

```sh
docker pull pkgs.example.com/acme/hub/library/nginx:1.27
docker pull pkgs.example.com/acme/hub/nginx:1.27           # Docker Hub's own, library/ is added
docker pull pkgs.example.com/acme/ghcr/acme/tool:2.0
```

The mirror signs in the way the registry asks, its realm's token for the image kept while it lasts, and follows a
blob to where the registry keeps it, a CDN on another host. A tag is kept ten minutes, then asked for again, a
manifest by its digest and every blob for good, each checked to be its digest. While the upstream does not answer,
what is kept is served. A layer is downloaded in `mirror.download_timeout` (30 minutes), the rest in
`mirror.upstream_timeout`. See [Mirrors](mirrors.md) for the cache and its limits.

The Images tab lists what a mirror has cached: each image, its tags with when they were fetched and last pulled, the
platforms of a multi-architecture one and the bytes kept. Forget tag makes the next pull ask the upstream for the tag
again, the layers staying, Remove from cache drops an image, and Clear cache in Settings drops everything.

## Sync ahead

A sync rule makes a mirror fetch an image ahead of any pull, and again on its schedule, for a network whose machines
have no way out while pkgyard has one. A rule names the upstream's image, a tag or a glob of tags with how many of
the newest matching it are fetched (by a version sort, 1.10 after 1.9), and the platforms of a multi-architecture
image, `linux/amd64` and `linux/arm64` when none, `all` for every one:

```sh
pkgyard repo sync add hub --image library/nginx --tags '1.27.*' --keep 3
pkgyard repo sync add hub --image library/alpine --tags 3.20 --platform all --every 24h
pkgyard repo sync list hub
pkgyard repo sync set hub library/nginx:1.27.* --keep 5 --platform all
pkgyard repo sync run hub library/nginx:1.27.*
```

A rule changed, on the Sync tab or with `repo sync set`, runs at once with what it names now, what it fetched before
no longer pinned. What a rule fetches is pinned: eviction (`mirror.unused_after`, `mirror.max_cache_size`) never drops it until the rule
is removed. A rule runs at once when added, then every six hours unless `--every` says otherwise, on one server at a
time. Its last run, the tags it fetched or why it failed, is on the mirror's Sync tab and in `repo sync list`, and
the tags it keeps are marked synced on the Images tab.

## Retention

A repository that holds pushed images keeps every tag unless told otherwise. `--keep` is the tags kept per image,
the newest pushed, and `--protect` the tags never dropped whatever the count, `latest` when not given:

```sh
pkgyard repo set containers --keep 10 --protect latest,'release-*'
```

The sweep drops the tags past the count, then, a day after they were pushed, the manifests nothing names any more:
not a tag, not an image a kept multi-architecture index names, not a signature of a kept image. A manifest pushed by
its digest alone is kept while retention is off. Their layers go once nothing names them.

containerd's `hosts.toml` and podman's `registries.conf` can send a registry's pulls to a path like this one,
`https://pkgs.example.com/v2/acme/hub` with `override_path = true` for containerd. docker's `registry-mirrors` cannot
take a path, with docker an image is named in full.
