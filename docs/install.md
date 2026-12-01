# Installing the server

pkgyard is one server binary, `pkgyard-server`, with the console inside, and a CLI, `pkgyard`. The server needs
Postgres and a place for package files: a directory, or an S3 compatible bucket.

## From a package

The releases carry deb and rpm packages of `pkgyard-server`. It installs a systemd unit, a `pkgyard`
account, `/etc/pkgyard/pkgyard.yaml` and `/etc/pkgyard/server.env`, and does not start:

1. Put the database and the two secrets in `/etc/pkgyard/server.env`:

    ```sh
    PKGYARD_DATABASE_DSN=postgres://pkgyard:password@localhost:5432/pkgyard?sslmode=disable
    PKGYARD_AUTH_JWT_SECRET=$(openssl rand -hex 32)
    PKGYARD_CRYPTO_ENCRYPTION_KEY=$(openssl rand -hex 32)
    PKGYARD_AUTH_BOOTSTRAP_EMAIL=admin@example.com
    PKGYARD_AUTH_BOOTSTRAP_PASSWORD=a-long-password
    ```

2. Set `server.public_url` in `/etc/pkgyard/pkgyard.yaml` to the address clients reach the server at. It is what
   the console and `pkgyard repo setup` write into a machine's configuration.
3. `systemctl enable --now pkgyard-server`, then sign in at `<public_url>/app/` and remove the two bootstrap lines.

Keep `PKGYARD_CRYPTO_ENCRYPTION_KEY` apart from the database backups: the repositories' signing keys are sealed with
it, without it they are lost and every client has to trust new ones.

## From the container image

```sh
docker run -d -p 3000:3000 -v pkgyard:/data \
  -e PKGYARD_DATABASE_DSN=postgres://... \
  -e PKGYARD_AUTH_JWT_SECRET=... -e PKGYARD_CRYPTO_ENCRYPTION_KEY=... \
  -e PKGYARD_SERVER_PUBLIC_URL=https://pkgs.example.com \
  ghcr.io/yousysadmin/pkgyard-server serve --init
```

Package files go to `/data/data/blobs` unless `storage` says otherwise.

## TLS

Either a proxy in front ends TLS (list it in `server.trusted_proxies` so rate limits see the client), or the server
does: `server.tls.mode` manual with a certificate and key, or acme for Let's Encrypt.

## The first steps

1. Make a project (Admin, Projects) and add its members.
2. In the project make a repository, it takes every format the project ships.
3. Push packages from CI with a write token, see [Publishing from CI](../README.md#publishing-from-ci).
4. Point machines at it from the repository's Set up a machine tab, with a read token for a private repository.
