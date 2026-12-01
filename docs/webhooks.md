# Webhooks

A webhook posts a project's events to a URL as JSON: a CI job told a package arrived, a chat told an index failed to
publish, a deploy started once a release is published. Webhooks are a project's, managed by holders of the
`webhooks` permission on the console's Webhooks page or with `pkgyard webhook`.

```sh
pkgyard webhook create deploy --url https://ci.example.com/hooks/pkgyard --event repo.published --repo stable
pkgyard webhook ping deploy
pkgyard webhook show deploy
```

## Events

| Event                 | When                                                                             |
| --------------------- | -------------------------------------------------------------------------------- |
| `package.uploaded`    | a package is uploaded                                                            |
| `package.deleted`     | a package is deleted, by hand or by `keep_versions`                              |
| `repo.published`      | the index of a dist is published                                                 |
| `repo.publish_failed` | building the index of a dist failed, sent on every failed try                    |
| `repo.created`        | a repository is created                                                          |
| `repo.changed`        | a repository's settings change                                                   |
| `repo.deleted`        | a repository is deleted                                                          |
| `ping`                | a test, sent by Send a test or `pkgyard webhook ping` whatever the webhook takes |

A webhook takes every event unless it names some, and every repository of the project unless it names one.

## The request

```http
POST /hooks/pkgyard HTTP/1.1
Content-Type: application/json
User-Agent: pkgyard-webhook
X-Pkgyard-Event: package.uploaded
X-Pkgyard-Delivery: 019a5c3e-7b1d-7e5f-9b1a-2c4d6e8f0a1b
X-Pkgyard-Signature-256: sha256=<hex HMAC-SHA256 of the body>

{
  "id": "019a5c3e-7a90-7c1e-8a2b-3c4d5e6f7a8b",
  "event": "package.uploaded",
  "at": "2026-11-23T12:00:00Z",
  "project": { "id": "...", "name": "acme" },
  "repo": { "id": "...", "name": "stable" },
  "data": {
    "id": "...",
    "name": "hello",
    "version": "1.2.3-1",
    "arch": "amd64",
    "format": "apt",
    "dist": "bookworm",
    "component": "main",
    "path": "pool/main/h/hello/hello_1.2.3-1_amd64.deb",
    "sha256": "...",
    "size": 1234
  }
}
```

`id` is the event's and stays the same when a delivery is sent again, `X-Pkgyard-Delivery` is new each time: a
receiver that must act once keeps the event ids it has seen. `data` is the event's own: the package for a package
event, `format`, `dist` and `packages` for `repo.published`, `format`, `dist`, `error` and `attempts` for
`repo.publish_failed`.

## Checking the signature

The secret is shown once, when the webhook is made or its secret made again. A URL carrying a user or a password
is refused, everyone who reads the webhook would see it, the signature is what the receiver checks. `X-Pkgyard-Signature-256` is `sha256=`
and the hex HMAC-SHA256 of the body with it, as GitHub signs its webhooks. Compare it in constant time, over the
body as it came:

```python
import hmac, hashlib

def valid(secret: bytes, body: bytes, header: str) -> bool:
    expected = "sha256=" + hmac.new(secret, body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(expected, header)
```

```go
mac := hmac.New(sha256.New, secret)
mac.Write(body)
ok := hmac.Equal([]byte("sha256="+hex.EncodeToString(mac.Sum(nil))), []byte(r.Header.Get("X-Pkgyard-Signature-256")))
```

## Delivery

A 2xx answer delivers it. Anything else, no answer within `webhooks.timeout` (10 seconds) or a redirect, which is not
followed, is tried again after 30 seconds, then a minute, two, four, doubling up to an hour, eight tries in all over
about an hour, then the delivery is failed. Every server delivers, each delivery is taken by one of them.

The webhook's page lists its last 50 deliveries with their state, tries and the last answer, shows the body of each
and sends one again. Finished deliveries are kept `retention.webhook_deliveries` (30 days).

A webhook reaches public addresses only: an address that resolves to a loopback, private or link-local one is refused
when the delivery connects, so a project member cannot aim a webhook at the server's own network. Set
`webhooks.allow_private` when the endpoints are inside it. A webhook picks a proxy of `outbound.proxies` to go
out through, or none, see [Mirrors](mirrors.md#through-a-proxy).
