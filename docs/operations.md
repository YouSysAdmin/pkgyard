# Operations

## Storage

Package files and published indexes are stored by their sha256, in `storage.fs_path` or an S3 compatible bucket,
as `<first two of the hash>/<hash>` (under `storage.s3.prefix` in a bucket). A file is stored once whatever names it,
two repositories holding the same package, a promote, a layer several images share.
`pkgyard-server storage migrate --to s3` (or `fs`) copies every blob into the other backend, checked by its hash,
and may run again while the server serves. Then set `storage.backend` and restart.

With S3, `storage.s3.redirect` sends a client reading a package to a presigned URL of the bucket for
`storage.s3.redirect_ttl`, so the files do not stream through the server. The clients must reach the bucket.
Indexes always come through the server.

### Finding what is stored

The database says what a blob is, these commands read it:

- `pkgyard-server storage which <hash>` takes a hash, a prefix of 8 characters or more, or a key from the bucket (an
  `s3://` URL, a file path), and prints where the blob is stored and every package, index file, cached file or image
  that names it. A blob nothing names is collected once older than `retention.blob_grace`.
- `pkgyard-server storage ls [<project>[/<repo>]] [--format rpm]` lists those rows with their hashes.
- `pkgyard-server storage du [<project>[/<repo>]]` sums the blobs and bytes per repository, and once over all.
- `pkgyard-server storage check` compares the store with the database: blobs named but not stored, stored with
  another size, and stored but named by nothing. It reads the store's listing once, as the hourly collection does,
  and the database once, both in hash order, so it holds neither in memory. It changes nothing, may run while the
  server serves, and exits 1 when a blob is missing or damaged.

### S3 credentials

The keys in `storage.s3.access_key_id` and `secret_access_key` (with `session_token`) come first. Without them the
server looks where the AWS SDKs do, in this order:

1. `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and `AWS_SESSION_TOKEN`.
2. A web identity token, `AWS_WEB_IDENTITY_TOKEN_FILE` with `AWS_ROLE_ARN` (EKS IAM roles for service accounts).
3. The container endpoint, `AWS_CONTAINER_CREDENTIALS_RELATIVE_URI` or `_FULL_URI` with
   `AWS_CONTAINER_AUTHORIZATION_TOKEN` or `_TOKEN_FILE` (an ECS task role, EKS Pod Identity).
4. The EC2 instance metadata service, the instance profile's role.

The metadata service is asked with IMDSv2 alone, a session token first, so an instance may require IMDSv2. The
tokenless IMDSv1 is never used. `AWS_EC2_METADATA_SERVICE_ENDPOINT` names another address,
`AWS_EC2_METADATA_SERVICE_ENDPOINT_MODE=IPv6` takes `[fd00:ec2::254]`, and `AWS_EC2_METADATA_DISABLED=true` keeps it
from being asked. A server in a container on EC2 (Docker's bridge network) is one hop further than the instance, so
the instance's metadata options need `HttpPutResponseHopLimit` 2, or the token request goes unanswered. The metadata
addresses are always reached directly, never through `HTTPS_PROXY`.

Temporary credentials are renewed five minutes before they expire, and still used until they expire when renewing
fails. Profiles in `~/.aws/config` and `~/.aws/credentials`, and SSO, are not read.

## Several servers

Any number of servers run against one database and one bucket (or a shared volume). Exactly one starts with
`--init`, which applies migrations. Each runs a publisher, a dist's build is taken by one of them. The console's
live updates show what its own server saw.

## The sweep

Every server, every ten minutes: ended sessions and an old audit trail by `retention`, index files superseded more
than ten minutes ago, and at start and then every `retention.blob_collect` (an hour) the stored files nothing names
any more, no package, index, cached file or image, once they are older than `retention.blob_grace` (an hour, an upload
stores its file before its row). A deleted package's file goes that way. An administrator collects them at once with
Collect garbage now on the System page, the grace kept.

## Backups

Back up the database and the blob store, and keep `crypto.encryption_key` apart from both: the signing keys are
sealed with it. A blob store restored behind the database only misses files, `pkgyard-server repo rebuild --all`
builds every index again from what the database lists.

## Metrics

With `metrics.token` set, `/metrics` answers a scraper sending it as a bearer token, in the Prometheus format:

| Metric                            | What                                                 |
| --------------------------------- | ---------------------------------------------------- |
| `pkgyard_repositories{type}`      | repositories, by type                                |
| `pkgyard_packages{format}`        | packages                                             |
| `pkgyard_package_bytes{format}`   | bytes of package files                               |
| `pkgyard_publish_backlog{state}`  | dists waiting to be published, and failing           |
| `pkgyard_packages_uploaded_total` | uploads, by format                                   |
| `pkgyard_mirror_requests_total`   | mirror answers: hit, miss, revalidated, stale, error |
| `pkgyard_indexes_published_total` | index builds, by outcome                             |

Alert on `pkgyard_publish_backlog{state="failing"} > 0`.

## Upgrades

Install the new package, the unit restarts the server. A release that changes how indexes are written says so,
then `pkgyard-server repo rebuild --all` has them built again.
