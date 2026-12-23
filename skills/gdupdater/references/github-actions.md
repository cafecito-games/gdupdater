# Ship from GitHub Actions

These templates release a game from GitHub-hosted runners. Signing keys come
from environment secrets and the feed lives in an S3-compatible bucket
behind the public HTTPS URL. Copy the files, change the marked values and
leave the logic alone. The scripts were tested against a real publish, a
renewal and a competing writer.

## Contents

- [Files to copy](#files-to-copy)
- [Values to change](#values-to-change)
- [What the developer sets up](#what-the-developer-sets-up)
- [How a release runs](#how-a-release-runs)
- [Traps](#traps)
- [When a run fails](#when-a-run-fails)
- [Beyond the templates](#beyond-the-templates)

## Files to copy

| From this skill | To the game repository | Purpose |
| --- | --- | --- |
| [assets/workflows/release.yml](../assets/workflows/release.yml) | `.github/workflows/release.yml` | Export, prepare, package, sign, deploy and verify one build |
| [assets/workflows/renew-feed.yml](../assets/workflows/renew-feed.yml) | `.github/workflows/renew-feed.yml` | Re-sign the feed every 6 hours |
| [assets/release/install-tools.sh](../assets/release/install-tools.sh) | `release/install-tools.sh` | Pinned Godot 4.7.2, export templates and GPM |
| [assets/release/load-signing-keys.sh](../assets/release/load-signing-keys.sh) | `release/load-signing-keys.sh` | Write the online keys from secrets with the modes the CLI requires |
| [assets/release/feed.sh](../assets/release/feed.sh) | `release/feed.sh` | Fetch the live feed and upload new objects in a safe order |

Mark the three scripts executable with `chmod +x` and commit that mode. The
`release/` directory needs the `.gdignore` from
[project setup](project-setup.md#release-configuration).

## Values to change

In both workflows:

| Value | Change to |
| --- | --- |
| `RELEASE_CONFIG: release/mygame.toml` | The release TOML path |
| `CHANNEL` and `TRUSTED_ROOT` | Another channel name and root, if not `stable`. The feed URL is read from `[channels.<CHANNEL>]`. |
| `environment: feed-stable` and `group: feed-stable` | Keep them equal in both workflows. Rename only for another channel. |

In `release.yml` only:

| Value | Change to |
| --- | --- |
| `EXPORTS` | One `target\|preset\|entry point` line per direct-download preset. Never list a store preset. |

In `install-tools.sh`, the template list covers Linux and Windows release
exports. Add template names for other export options the presets use.

Run `actionlint` on the workflows and `shellcheck` on the scripts after
editing. If a tool is not installed, report that the check was skipped.

## What the developer sets up

Agents cannot do these. List them in the final report with the commands.

1. **Create the feed and keys** as described in
   [trust root](project-setup.md#trust-root), and commit
   `release/stable/root.json`.
2. **Create the GitHub environment `feed-stable`.** Limit it to the default
   branch under deployment branches. Add no required reviewers and no wait
   timer. See [traps](#traps).

   | Kind | Name | Value |
   | --- | --- | --- |
   | Secret | `GDUPDATER_TARGETS_KEY` | Output of `base64 -w0 private/targets.key` |
   | Secret | `GDUPDATER_SNAPSHOT_KEY` | Output of `base64 -w0 private/snapshot.key` |
   | Secret | `GDUPDATER_TIMESTAMP_KEY` | Output of `base64 -w0 private/timestamp.key` |
   | Secret | `FEED_S3_ACCESS_KEY_ID` | Credential that can list, read and write the prefix. No delete permission. |
   | Secret | `FEED_S3_SECRET_ACCESS_KEY` | Its secret |
   | Variable | `FEED_S3_BUCKET` | Bucket name |
   | Variable | `FEED_S3_PREFIX` | Key prefix served at the feed URL, without slashes at either end |
   | Variable | `FEED_S3_ENDPOINT_URL` | Endpoint of a non-AWS provider. Unset for AWS S3. |
   | Variable | `FEED_S3_REGION` | Bucket region. Defaults to `us-east-1`. |

   On macOS use `base64 -i <file>` in place of `base64 -w0 <file>`.

   The prefix is the bucket path that the feed URL maps to. If the CDN
   serves the bucket root at `https://downloads.example.com/`, the feed
   `https://downloads.example.com/mygame/stable/` has the prefix
   `mygame/stable`. If the CDN maps the feed URL to the bucket root, leave
   the prefix unset. Ask the developer how the domain is mapped.
3. **Upload the empty feed once** with the same variables exported locally.

   ```sh
   FEED_S3_BUCKET=<bucket> FEED_S3_PREFIX=<prefix> \
     release/feed.sh create ~/mygame-feed/repository
   ```

   `create` refuses a prefix that already holds a feed. The workflows never
   create one, so a wrong bucket name fails instead of starting a second feed.
4. **Serve the prefix at the feed URL** without redirects or directory
   listings. The CDN must honor the uploaded `Cache-Control`, revalidate
   `metadata/timestamp.json` on every request and never cache a 404. It
   should pass HTTP Range requests through, which lets an interrupted
   player download resume. S3-compatible storage answers them itself.
5. **Confirm conditional writes.** The provider must support `If-None-Match`
   and `If-Match` on `PutObject`. AWS S3 does. Check the documentation of
   any other provider before the first release.

## How a release runs

Start **Actions → Release** with a build number and, for the first run,
`dry_run` ticked. Leave `minimum_build` empty to keep the minimum already
published for each target. The publisher refuses a lower minimum unless
`allow_lower_minimum` is ticked, because lowering it makes a required
update optional again.

1. `build` has no secrets. It exports each preset to a fresh directory,
   checks for the export stamp, then runs `prepare` and `package`. The
   packages become a workflow artifact.
2. `publish` is the only job with secrets. It fetches the live feed, writes
   the keys to a private directory, runs `publish --dry-run`, publishes,
   verifies locally and deletes the keys.
3. `feed.sh push` uploads payloads and numbered metadata create-only, with
   each `N.targets.json` ahead of its `N.snapshot.json`, reads
   each new object back through the public URL, then replaces
   `metadata/timestamp.json` last, only if it still has the ETag seen at
   fetch. Players see either the old release or the complete new one.
4. `verify` downloads the release through the public URL as a player would.

New players need the first-install archive, `initial.tar.gz` or
`initial.zip`, from the run's artifact. Artifacts expire, so the developer
should move each archive to permanent hosting outside the feed prefix and
publish its SHA-256 from the run summary beside the download link.

## Traps

- **Required reviewers stall renewal.** A scheduled job waits for approval
  like any other, and the feed expires after 24 hours. Keep reviewers and
  wait timers off `feed-stable`. To gate releases, create a second
  environment with reviewers and no secrets, and set it on the `build` job.
- **GitHub disables idle schedules.** In a public repository a scheduled
  workflow stops after 60 days without repository activity. Tell the
  developer to watch for failed or missing renewal runs. An hourly
  `gdupdater verify` against the public URL from another system catches both.
- **One writer at a time.** Both workflows share one concurrency group with
  `cancel-in-progress: false`. A run cancelled mid-upload leaves the live
  release untouched, and a new run publishes under the next metadata
  version. Two concurrent writers waste a run.
- **No bucket mirroring.** Never replace `feed.sh` with `aws s3 sync`. It
  can overwrite immutable objects, and with `--delete` it removes metadata
  that installed games still need.
- **Secrets stay in one step.** The key secrets are mapped into the single
  step that writes them to files, and the CLI reads the files. Do not move
  them to job-level `env`, pass them as arguments or echo them.
- **Pinned actions.** The templates pin actions by commit. Keep the pins
  when adding steps.
- **Build numbers are inputs.** Do not derive them from
  `github.run_number`, which restarts if the workflow file is renamed.
  The developer picks the next number.

## When a run fails

| Symptom | Cause and fix |
| --- | --- |
| `Preset … did not produce gdupdater-export.json` | The preset lacks `gdupdater_direct`, or the plugin is not listed in `editor_plugins/enabled`. |
| `expected a direct … export with addon …` | The addon and CLI come from different releases. Run `gpm install` from the committed lock. |
| `remove developer file … from the export` | The preset's `exclude_filter` is missing the GDUpdater patterns. |
| `The … signing key secret must be the base64 of a 32-byte seed` | A key secret decodes to the wrong length. Encode the 32-byte key file itself, without a trailing newline inside the encoded data. |
| `base64: invalid input` in **Load the online signing keys** | A key secret is not base64. Store the output of `base64 -w0 <role>.key`. |
| `The … signing key secret is not set in this environment` | The secret is missing from the `feed-stable` environment, or the job runs in another environment. |
| `Expected exactly one feed = "…" line under [channels.…]` | The release TOML has no `feed` under that channel's table, or `CHANNEL` names another channel. |
| `publish` refuses to lower the minimum build | `minimum_build` is below the published minimum. Leave it empty, or tick `allow_lower_minimum` if that is intended. |
| `metadata/timestamp.json does not exist` | The feed was never uploaded, or the bucket and prefix variables are wrong. |
| `already exists in the bucket with different bytes` | Another run advanced the feed. Start a new run. It rebuilds from the current state. |
| `the live timestamp changed during this job` | Same cause. Nothing was switched. Start a new run. |
| `does not serve the uploaded bytes` | The public URL does not map to the prefix, or a cache answered. The live release is unchanged. |
| `still serves an older timestamp` | The CDN caches the timestamp. Fix its cache rule and rerun. Never restore the old file. |
| Players report `expired` | Renewal stopped. Run **Renew update feed** by hand and find out why the schedule did not. |

Rerunning a failed release with the same build number is safe. Payloads
already uploaded are compared byte for byte and reused. Metadata from the
failed attempt stays in the bucket unreferenced, and the new run signs the
next version.

## Beyond the templates

- **Windows code signing** goes between `prepare` and `package`, where the
  template has a comment. Sign the launcher, the game executable and
  `gdupdater-agent.exe` in the prepared tree. Signing needs a Windows runner
  or a remote signing service.
- **macOS** needs an Apple Silicon macOS runner for signing, notarization
  and `package`. Follow the
  [macOS section](https://github.com/cafecito-games/gdupdater/blob/main/docs/publishing.md#macos)
  and add a second build job that uploads its own package artifact.
- **A preview channel** is a second TOML channel with its own feed URL,
  root, keys, environment and concurrency group.
- **AWS with OIDC** can replace the static bucket credentials. Use
  `aws-actions/configure-aws-credentials` in the `publish` and `renew` jobs
  and drop the two `FEED_S3_*` secrets.
- **A self-hosted feed server** uses `gdupdater-deploy` in place of
  `feed.sh`. See
  [hosting](https://github.com/cafecito-games/gdupdater/blob/main/docs/hosting.md).
