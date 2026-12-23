# Publish a signed feed to a static HTTPS server

Use [the publishing guide](publishing.md) to sign and verify a local
repository. Each channel has a separate repository, original public root,
deployment directory and HTTPS URL. Keep the signing keys off the web server.
This reference deployment command needs only the signed repository and a
trusted copy of the **original version 1 public root**.

## Set up the server

Map `https://downloads.example.org/orchard/stable/` to a dedicated directory,
for example `/srv/www/orchard/stable`. Use the exact HTTPS URL embedded in
every release, including the trailing slash. Serve files at their original
relative paths without redirects or transformations. Disable directory
listings and access to dotfiles. Return HTTP 404 for missing objects.
Answer HTTP Range requests on `targets/` with 206 partial content, so that
an interrupted download continues where it stopped. A host that ignores
the range and returns the whole object still works. The player then
downloads the package again from the start.
Native players need no CORS headers. If a browser application also fetches
these public files, allow reads from its origin without credentials.

| Response | Suggested Cache-Control |
| --- | --- |
| `metadata/timestamp.json` | `no-cache, max-age=0, must-revalidate` |
| Numbered metadata and hash-prefixed targets | `public, max-age=31536000, immutable` |
| Missing objects, including future numbered roots | `no-store` |

Disable negative caching and stale responses for these mutable paths at
every CDN layer. Make writes visible to all serving replicas before exposing
the timestamp. The command assumes one coherent local filesystem with
directory locks, hard links, atomic rename and directory sync. Grant the
deployment account write access to the webroot. Give the web server read
access only. Keep the signed source outside the webroot.

## Deploy

Build on Linux or macOS with Go 1.26. Pre-create the destination directory.
In this example the host reads a previously approved, signed repository from
`/srv/releases/orchard/stable`.

```sh
task build:deploy
export REPOSITORY=/srv/releases/orchard/stable
export WEBROOT=/srv/www/orchard/stable
export TRUST_ROOT=/etc/orchard/stable/1.root.json
export FEED_URL=https://downloads.example.org/orchard/stable/
export EXPECTED=empty
out/bin/gdupdater-deploy --repository "$REPOSITORY" --webroot "$WEBROOT" \
  --root "$TRUST_ROOT" --origin "$FEED_URL" --expected "$EXPECTED"
```

Use the literal `empty` only for first publication. Record the SHA-256 of
the approved `metadata/timestamp.json` with each successful deployment.
On the next job pass that previous digest in lowercase hex as `EXPECTED`.
Choose it **before** preparing the next release. For example, on Linux take
the digest from the last verified, archived repository with
`sha256sum "$LAST_GOOD/metadata/timestamp.json"`. Never automatically refresh
this value to bypass a conflict.

The [example GitHub Actions job](../examples/hosting/deploy.yml) runs on a
dedicated Linux runner where the operator has installed the binary at
`/usr/local/bin/gdupdater-deploy`. Define the three paths and the URL
shown above in the protected `orchard-stable` environment and supply
`expected` at dispatch. Restrict the runner and environment to trusted
release jobs. Keep an approved source snapshot fixed for the job. Use
the same per-repository concurrency group for publishing, renewal and
deployment. Allow only cooperating writers on the server.

## What happens during deployment

1. The command locks the source and destination directories, checks the
   expected timestamp, verifies the proposed feed with a fresh client and
   checks the signatures and history of the deployed feed. An expired
   previous timestamp can still be replaced by a valid renewal.
2. Only signed objects are eligible. The command checks that every prior
   platform is present, builds never decrease, and previous archive digests
   and sizes remain unchanged. Use the complete previous repository as
   input to a single-platform publish.
3. Targets go first, followed by numbered targets and snapshot metadata
   and the root chain. Existing immutable objects must match byte for byte.
   New ones are checked and synced before their final names appear. The
   command rechecks the deployed timestamp immediately before atomically
   replacing it last.
4. The public HTTPS timestamp must match the proposed digest. A fresh
   verification through that URL then downloads and validates the current
   packages. Only after success should a separate job change website
   links or optional legacy notification manifests. It can reuse the
   approved initial archive or payload from the same package directory.
   Neither website metadata nor legacy notifications authorize updates.

An interruption before the switch leaves the previous release live. Retry
the identical approved repository and expected digest, even if the switch
may have completed. If another writer advanced the feed, stop and reconcile
against that signed state before re-publishing. Never overwrite a conflicting
numbered object. After a public verification failure, keep website links
unchanged, investigate routing and caches, then retry. Never restore an older
timestamp. Ship a corrective release with a higher build if necessary.

## Retention, expiry and promotion

The example never prunes. Retain all intermediate roots permanently, all
targets and metadata needed by unexpired snapshots, and the last good
release with its initial download and signing records. Keep backups outside
the deployment directory. Roots can be discovered before a new timestamp,
so each new root must also validate the live online roles during deployment.
Use a planned overlapping trust transition. The example rejects an abrupt
key change that would invalidate the live feed.

For the example signer, schedule `gdupdater renew` and deployment every
12 hours, even without builds. Check the public feed independently each
hour with `gdupdater verify --repository "$FEED_URL" --root "$TRUST_ROOT"`.
Alert on failed checks or missed renewals. Monitor signed UTC expiry times
for all roles, leaving time to repair a failed job before the 24-hour
timestamp expires. `gdupdater publish`, `renew` and `verify` print a warning
once the root expires within 60 days. Schedule the offline
[`gdupdater rotate-root`](publishing.md#root-renewal) ceremony well in
advance of root expiry, then deploy the repository so the new numbered root
is public before the old one lapses.

Promote the approved game export from preview to stable by preparing it
with the stable channel, root, HTTPS URL and a higher stable build. Repeat
native signing where required, package, approve, publish and deploy under
stable authority. Keep preview and stable download links independent.

## Adapting to object storage

For S3 or Cloudflare R2, replace the filesystem operations with the
provider's equivalent conditional writes. Serialize jobs with a shared
repository lock. Read and verify the current signed state and save the
timestamp object's generation or ETag. Create immutable objects only when
absent and verify their lengths and SHA-256, including any that already
exist. Check readability through the serving path. Commit the timestamp
with an atomic generation match, or a create-only condition on first use.
Treat a failed condition as a stale job. If those guarantees are unavailable,
use a single serialized writer with an atomic commit mechanism. Keep the
same final public validation and retention rules. Avoid bucket mirroring
with deletion enabled.

Run `go test -count=1 ./internal/deploy` on Linux x86-64 to exercise
interruption at each object write, retries, conflicts, stale caches, renewal
and single-platform updates using an isolated HTTPS server.
