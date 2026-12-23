# macOS acceptance signing

[The signing workflow](../.github/workflows/macos-signing.yml) is for
disposable Orchard tests only. It does not sign a customer game, upload a
release, or give the updater access to Bóveda. Ordinary builds, pull requests
and native CI need no signing identity.

The App Store Connect key authenticates `notarytool` to
[Apple’s automated notarization service](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution).
Apple receives a ZIP containing the five test applications and issues a
ticket for Gatekeeper on acceptance. The workflow has no App Store upload,
App Review, TestFlight or store listing step. The resulting test downloads
are short-lived GitHub Actions artifacts in this public repository.

## Provisioning prompt

> Provision the GitHub Actions OIDC identity `gdupdater-ci-macos` for
> `cafecito-games/gdupdater`. Protect the `macos-signing` GitHub environment
> with main-only deployment and a required reviewer. Set the environment
> variables `BOVEDA_URL` to the HTTPS workload listener without a trailing
> slash and `APPLE_TEAM_ID` to the expected team.
>
> Trust GitHub's OIDC issuer and the normalized workload URL as audience.
> Bind the exact environment subject emitted for this repository, including
> immutable owner and repository IDs where enabled. Require the repository,
> environment, `refs/heads/main`, `workflow_dispatch` and the exact
> `workflow_ref` for `.github/workflows/macos-signing.yml` on main. Permit
> the hosted macOS runner and cap the token lifetime at 15 minutes.
>
> Allow only individual reads for the five names below in project
> `gdupdater`, environment `prod`, folder `/signing/macos`. Use the authorized
> Developer ID Application certificate and App Store Connect key. Exclude
> folder listing, other paths, writes and TUF keys. Test the permitted reads
> and rejection of pushes, pull requests, other workflows, branches, repos,
> environments, unrelated secrets, listing and writes. Report only the
> policy results and missing inputs. Keep values out of chat, files in the
> checkout and command output. Leave dispatch and Apple submission to the
> release operator.

| Secret name | Input |
| --- | --- |
| `developer_id_p12_base64` | Base64 of one Developer ID Application PKCS#12 identity |
| `developer_id_p12_password` | Exact passphrase without a trailing newline |
| `appstore_connect_key_id` | App Store Connect team key identifier |
| `appstore_connect_issuer_id` | Team issuer UUID |
| `appstore_connect_private_key_base64` | Base64 of the matching private P8 file |

## Run and review

Select **Sign Orchard acceptance fixtures** on main. Read the authorization
checkbox and inspect the commit before approving the environment. The job
prepares two exchange probes and three update builds, then uses Bóveda's
pinned action with five individual reads. The action writes private inputs
under the runner's temporary directory. No token or secret goes into the
job environment. The importer uses the macOS system OpenSSL command to read
the passphrase file and send the unwrapped identity directly through a pipe
to `security import`. The destination is a disposable file keychain. The key
is marked non-extractable and the importer grants access to `/usr/bin/codesign`.
The Developer ID passphrase stays out of the command line.

Run `task test:identity:macos` on Apple Silicon to exercise the importer
with a temporary self-signed identity. The test checks password rejection,
successful import and identity discovery without asking for any Bóveda
inputs or changing system trust. Both Mac workflows run it before export.

The script signs the extension and helper first, seals the apps and submits
one archive of five test apps to Apple. It waits for acceptance, staples
each app and checks local execution policy. It deletes the keychain and
signing files before packaging. On a denial, share only the run URL and
sanitized error with the identity administrator. Do not broaden the policy
or paste a token into a rerun.

The workflow uploads an allowlist of public test downloads and TUF files
for three days. Use the [desktop procedure](../tests/macos/README.md)
promptly, before signed metadata expires. A successful signing job alone
cannot demonstrate the downloaded game's Gatekeeper behavior or rollback.
Keep all test bundles out of the public game release channel.
