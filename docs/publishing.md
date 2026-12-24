# Publishing a desktop game

Use a fresh working directory outside the repository for publisher inputs.
The examples use the local CLI from `task build`. It expects the matching
`gdupdater-boot` and `gdupdater-agent` beside it for prepare. For Linux, keep
`gdupdater-native.so` alongside the helper. Prepare adds the library and its
GDExtension manifest to the version directory so existing launchers can
receive the fix through a normal game update. Package, publish,
renew and verify can run on a machine with just the matching CLI and their
inputs. No command deploys files or inspects the contents of a game PCK.

## Disposable starter

From the repository root, use the toolchain in the [README](../README.md).
For a real feed, first make a separate copy of orchard.toml and set its feed
to your final HTTPS base ending in a slash. The placeholder here is suitable
for local package validation. The [automated example](../tests/orchard_test.go)
adds its own isolated HTTPS server and renders all three builds.

```sh
task build
cli="$PWD/out/bin/gdupdater"
work=$(mktemp -d)
"$cli" version --json
"$cli" init --repository "$work/repository" --keys "$work/private"

"$GODOT" --headless --path examples/game --import
for build in 41 42; do
  # With your project, export the intended game revision for this build.
  mkdir "$work/export-$build"
  "$GODOT" --headless --path examples/game --export-release Linux \
    "$work/export-$build/orchard.x86_64"
  "$cli" prepare --config orchard.toml --target linux-x86_64 --channel stable \
    --root "$work/private/root.json" --version 0.6.0 --build "$build" \
    --input "$work/export-$build" --output "$work/prepared-$build"
  "$cli" package --input "$work/prepared-$build" --output "$work/packages-$build"
  "$cli" publish --input "$work/packages-$build" --minimum-build 40 \
    --repository "$work/repository" --keys "$work/private" --dry-run
  "$cli" publish --input "$work/packages-$build" --minimum-build 40 \
    --repository "$work/repository" --keys "$work/private"
  "$cli" verify --repository "$work/repository" --root "$work/private/root.json"
done
```

Remove the disposable directory after inspection. Never distribute the
private directory. Use `initial.tar.gz` on Linux or `initial.zip` on Windows
for a first installation. Supply its SHA-256 from `record.json` through an
independently authenticated channel.
Players must verify the first download before extraction. The root inside
that download anchors subsequent verification.

## Windows exports

Use the same signing repository and channel when publishing both targets.
Change the export preset to `Windows`, the export filename to `orchard.exe`,
and the CLI target to `windows-x86_64`. From a Windows PowerShell session,
after a normal Godot export, prepare a new build with the matching tools.

```powershell
$cli = ".\out\bin\gdupdater.exe"
& $cli prepare --config orchard.toml --target windows-x86_64 --channel stable `
  --root .\private\root.json --version 0.6.0 --build 42 `
  --input .\export-42 --output .\prepared-42
```

For Authenticode, sign the prepared copies of `Orchard\Orchard.exe`,
`Orchard\game\versions\42\orchard.exe` and the adjacent `gdupdater-agent.exe`
before packaging. The packager and extractor preserve the EXE bytes. Keep
the EXE, external PCK when present, and DLLs together. All three EXEs must
be x86-64 GUI applications. The outer launcher remains stable across updates.

```powershell
& $cli package --input .\prepared-42 --output .\packages-42
& $cli publish --repository .\repository --keys .\private `
  --input .\packages-42 --minimum-build 40 --dry-run
& $cli publish --repository .\repository --keys .\private `
  --input .\packages-42 --minimum-build 40
& $cli verify --repository .\repository --root .\private\root.json
```

To require publisher continuity, add `publisher` to the Windows target in
the TOML before preparing the first release. Set it to the 64 lowercase
hexadecimal digits of the SHA-256 digest of the leaf signing certificate
in DER format. For example, hash a DER certificate with
`(Get-FileHash .\publisher.cer -Algorithm SHA256).Hash.ToLowerInvariant()`.
An ordinary certificate renewal changes the digest and requires a new
installer for pinned clients. Omit the setting to use TUF without a publisher
pin. Pinning requires Windows for package, publish and verify operations
that inspect the pinned target. The helper checks the Windows trust decision
and compares the actual signer certificate before activation. Revocation
checks may require access to the certificate authority.

Windows packages use NFC UTF-8 names. Avoid device names such as `NUL`
and `COM1`, alternate streams, short-name aliases, trailing spaces or dots,
and paths distinguished only by case. Junctions, links and other reparse
points are unsupported. Keep the generated ZIPs intact, including the
directory entries and the empty initial `game/state/` directory.

## Preparing for a different platform

Use the CLI for the publishing machine. For a native prepare, place the
matching launcher and helper beside the CLI. For a cross-export, keep a
target directory next to the host directory. A Linux publisher preparing
for Windows uses this layout.

```text
bin/
  linux-x86_64/
    gdupdater
  windows-x86_64/
    gdupdater-boot.exe
    gdupdater-agent.exe
    runtime.json
```

Use a complete toolset from one trusted release. The target's `runtime.json`
contains its CLI-compatible `version` and `target`, for example
`{"version":"0.1.0-dev","target":"windows-x86_64"}`. The CLI checks this
stamp and the executable headers without running foreign binaries. The stamp
is a compatibility check. Authenticate the entire toolset separately.
When creating a Linux archive on Windows, the packager restores executable
bits for the launcher, helper and game. Package on Linux when additional
files require custom executable permissions.

## macOS

The [native checks](validation.md#signed-macos-game) cover Developer ID
signing, notarization, packaging, in-game update and rollback on Apple
Silicon. Have players drag the expanded application
in Finder to a writable local installation, such as `~/Applications`.
macOS can [translocate a downloaded app](https://developer.apple.com/documentation/fileprovider/nsfileprovidererror/providertranslocated)
to a read-only location. In that case, offer to move or reinstall it.

Export a fresh, unsealed `Orchard.app` beside the export stamp. Keep the
bundle identifier equal to `game_id`, and keep the name equal to the TOML
`name` plus `.app`. Configure the Apple Developer Team ID in the target.
Replace the example value with the actual ten-character ID.

```toml
[targets.macos-arm64]
publisher = "A123456789"
```

The CLI reads `CFBundleExecutable` from the XML or binary Info.plist. If you
specify `entrypoint`, it must match. The executable may be arm64 or universal
with an arm64 slice. Use a Mac or Linux host for prepare. When cross-exporting,
install the matching `macos-arm64/gdupdater-agent` and `runtime.json` as in
the layout above. The native app keeps its own icon and executable.

```sh
"$cli" prepare --config orchard.toml --target macos-arm64 --channel stable \
  --root "$work/private/root.json" --version 0.6.0 --build 42 \
  --input "$work/export-42" --output "$work/prepared-42"
```

Prepare adds `Contents/Helpers/gdupdater-agent` and the public release
metadata in `Contents/Resources/gdupdater/`. On an Apple Silicon Mac, sign
nested code first, including the helper and frameworks. Sign the complete
prepared app with the expected Developer ID Application identity and
entitlements, notarize it and staple the ticket. Follow [Apple's notarization
workflow](https://developer.apple.com/documentation/security/customizing-the-notarization-workflow/).
Never remove quarantine or change the sealed app after signing.

Run `package` on Apple Silicon macOS. The CLI verifies the application and
its nested signatures, Developer ID, Team ID and host security assessment
before archiving. It checks the extracted copy again before emitting
identical `initial.zip` and `payload.zip` files. The ZIP contains one app
with its executable bits and contents intact. Only relative framework links
under `Contents/Frameworks/` are supported. They must stay inside the framework,
have no parent traversal and resolve without cycles. Resource forks and
Finder metadata are outside the format. Apple also
[disallows these on signed bundles](https://developer.apple.com/library/archive/qa/qa1940/_index.html).

On a non-Apple publisher, `publish` and `verify` can inspect the package,
release identity and TUF integrity. They cannot enforce Developer ID,
notarization or Gatekeeper. `macos_trust` reports
`not_assessed_on_this_host` for those verifications. A Windows publisher may
also lack the ability to recreate POSIX framework links. Use a Mac to
verify Apple platform trust before promoting a release.

## Command reference

All commands accept `--json` for one machine-readable object on stdout on
success or stderr on failure. Exit codes are 0 for success, 1 for operation
failure and 2 for usage errors. Failure objects include command, code and
message. Run `gdupdater --help` for the complete flags.

For `publish` and `renew`, use `--keys DIR` or set the environment variable
`GDUPDATER_KEYS_DIR` to the signing directory before starting the CLI or
the Godot editor. An explicit flag takes precedence. Use an absolute path
so editor and CI invocations resolve the same directory. Keep private key
contents out of the environment, project settings, game and repository.
`init` always requires an explicit `--keys DIR`.

| Command | Contract |
| --- | --- |
| version | Report the CLI version, host and runtime platform. |
| init | Create an empty TUF repository and **disposable** Ed25519 keys in separate, empty directories. --root-days sets the life of the root from 30 to 1095 days and defaults to 365. |
| prepare | Validate TOML, release inputs, export stamp, executables and root. Copy the export into a new destination. Use --dry-run to validate without writing. |
| package | Inspect the prepared tree and create initial.tar.gz and payload.tar.gz for Linux or initial.zip and payload.zip for Windows or macOS. Write record.json with lengths and SHA-256 alongside the archives. Optional --notes is plain text up to 8 KiB. |
| publish | Check the current signatures, package identity and both artifact digests under a writer lock. Repeat --input for distinct targets. --dry-run checks signers without committing. --minimum-build defaults to the minimum already published for that target, or 0 for a new target. A lower minimum is refused without --allow-lower-minimum. Warns when the root expires within 60 days. |
| renew | Re-sign online roles without a new game build. Accepts --dry-run. Warns when the root expires within 60 days. |
| rotate-root | Sign the next root version with the existing root key, valid for another 365 days, or --root-days from 30 to 1095, with the same role keys. Needs --repository and a --keys directory that contains `root.key`. Writes `metadata/N.root.json`, replaces `root.json` in the keys directory and re-signs the online roles. Accepts --dry-run. |
| verify | Use a fresh client, supplied root and either a local repository or an HTTPS base. Verify the current target bytes and extracted identities without launching code. |

Each channel has its own repository and trusted root. A release uses a positive
build number through 2147483647. Never recycle a number within a game,
channel and target. A skipped number is fine. A display version may repeat.
A higher minimum than the installed build marks the candidate as required.
The minimum may not exceed the candidate. Omit `--minimum-build` to keep the
minimum already published for each target. Lowering it makes a required
update optional again, so `publish` refuses a lower value unless
`--allow-lower-minimum` is also given. A rollout fix must use a higher
number even if it brings back the contents of an earlier release. To promote
a preview, approve the tested export and prepare it for the stable identity
using the stable root and separate signing authorization.

The Linux entry point must be a regular executable directly in the export
directory. Retain relative library paths and executable bits. The archive
limits are 4 GiB compressed, 8 GiB expanded, 4 GiB per file, 32,768 entries,
1,024 bytes per path and 255 bytes per component. Apart from macOS framework
links, no links, devices, special modes or path aliases are allowed.
Allow space for the installed game, the one retained previous build, a
complete additional extracted version and the compressed download. An
installation removes builds older than the previous one after each
confirmed update. The feed itself is never pruned.

## Hosting and trust

Serve the contents of the repository at the configured HTTPS base. Keep
`metadata/` and `targets/` separate from the website and initial downloads.
The native client needs no browser CORS configuration. It follows at most
three HTTPS redirects within the same origin. Keep intermediate roots,
versioned metadata and referenced payloads. Never prune on a failed upload.

Serialize all writers to each local and remote repository. Fetch and verify
the current state. Remember the remote timestamp's generation or ETag.
Upload immutable target objects first, then all numbered metadata with each
`N.targets.json` ahead of its `N.snapshot.json`, and check their bytes. The
publisher skips a version whose targets metadata already exists, so an
upload interrupted in that order can be repeated from the latest state. Publish `metadata/timestamp.json` last using a conditional
write against the original generation. If a concurrent publisher won,
discard the proposed timestamp and rebuild from the latest state. Use long
immutable cache lifetimes for numbered and content-addressed objects and
revalidate the timestamp on every request. Serve HTTP Range requests on
targets so an interrupted player download can resume. Verify through the
public URL before changing website links. Keep the previous known-good
release available.

```sh
"$cli" renew --repository "$work/repository" --keys "$work/private"
"$cli" verify --repository https://downloads.example.org/orchard/stable/ \
  --root "$work/private/root.json"
```

The disposable signer uses separate owner-only 32-byte seed files for
root, targets, snapshot and timestamp. The root lasts 365 days unless `--root-days` says otherwise. Online
roles expire in 30 days, 7 days and 24 hours respectively. Schedule renewal
well before timestamp expiry even without a release, and alert on failed
public verification. Keep the root signing key offline. Publishing and
renewal need only the trusted public root and the three online role keys.
The local signer currently supports one Ed25519 key per role.

### Root renewal

`publish`, `renew` and `rotate-root` report `root_expires` and warn once the
root expires within 60 days.
Renew it before then in an offline ceremony, on the system that holds
`root.key`, with a verified copy of the live repository.

```sh
"$cli" rotate-root --repository "$work/repository" --keys "$work/private" --dry-run
"$cli" rotate-root --repository "$work/repository" --keys "$work/private"
"$cli" verify --repository "$work/repository" --root "$work/private/root.json"
```

`rotate-root` signs the next root version with the existing root key. The
new root expires 365 days later, or after `--root-days`, and names the same
role keys. A longer life means fewer ceremonies and a longer window in
which a stolen root key stays trusted. The command
publishes it as `metadata/N.root.json`, replaces `root.json` in the keys
directory and re-signs the online roles. Deploy the repository like any
other publication. Installed games follow the numbered roots from the one
they shipped with, so keep every `metadata/N.root.json` public permanently.
Give the new `root.json` to every publisher and CI checkout that kept a
copy of the old one, and use it to prepare later builds. Verify the
deployed feed once with the previous `root.json` to prove that an older
client still reaches the new root.

`rotate-root` extends the life of the existing keys. It cannot introduce
new keys, change thresholds or sign with a hardware token. Replacing a
lost or exposed online key, or moving to different root keys, needs
sequential, consecutively numbered roots that satisfy both the previous
and the new thresholds, which the CLI does not produce. For production use
an independently reviewed TUF provisioning process with offline backups,
split authority and audited signer access. Protect each channel
independently. Loss of the offline root threshold requires a new trusted
first installation. Never bootstrap trust from an unknown feed.
