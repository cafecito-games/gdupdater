# Validation record

## Signed Linux game

On 23 December 2026, stock Godot 4.7.2.stable.official.ed1daf0bf
ran real x86-64 release exports under Xvfb on Ubuntu 24.04. The local
Go version was 1.26.9. [The clean checkout on GitHub](https://github.com/cafecito-games/gdupdater/actions/runs/51377233091)
also passed. Repeat with `task test:e2e:linux`.

| Observation | Result |
| --- | --- |
| Initial install | Extracted and moved the initial tarball to a path containing spaces. The public launcher exec'd 41 and the scene read apple. |
| Consent | 41 remained running in READY and after handoff was armed. The selector stayed at 41, no 42 directory was activated and a second launch was refused. |
| Transfer | CHECKING → AVAILABLE → DOWNLOADING → VERIFYING → READY → VERIFYING → HANDOFF. The signed length drove progress. Both builds used label 0.6.0. |
| First trial | 41 exited 0. Build 42 read pear, rendered and confirmed using helper 0.1.0-dev. The selector advanced to 42. |
| Offline | Reopened 42 with no requests at startup. An explicit check failed with offline. |
| Rejection | Metadata from a foreign TUF repository, an altered payload of the same length and an altered on-disk archive all failed with untrusted. A hanging download was cancelled. An extra staged file disappeared on re-extraction. |
| Recovery | The authentic 43 exited 23 before confirmation. The old supervisor reported exit_23_before_confirmation and launched 42 once. A new check suppressed 43. The launcher digest and save sentinel stayed intact. |

The Linux build uses CGO_ENABLED=0. The agent uses pidfds and a directory
flock. A game may have additional libc, graphics or extension dependencies.
The development baseline is Ubuntu 24.04. Older distributions have not been
qualified. Local leases cover one active launch per installation. Use the
public launcher for every start.

The [native extension run](https://github.com/cafecito-games/gdupdater/actions/runs/51381652168)
also observed a GDExtension reporting the build number for each startup.
The test deliberately alternates an embedded PCK in 41 and 43 with a sibling
PCK in 42. Branding uses a PNG directory icon for file managers that support
`.DirIcon`. Linux launchers are static Go executables. Ubuntu 24.04 is the
tested baseline for the stock game and the small C library.

At commit `48c3086`, the [Linux](https://github.com/cafecito-games/gdupdater/actions/runs/51388818575)
and [Windows](https://github.com/cafecito-games/gdupdater/actions/runs/51388818180)
GUI trials also compared the installed agents byte for byte. Build 42 ran
a replacement helper. The retired native library was absent from 42 and
still present in the retained 41. Both machines observed
41 → 42 → 42 offline → 43 (exit 23) → 42.

## Signed Windows game

The [Windows CI run](https://github.com/cafecito-games/gdupdater/actions/runs/51385045225)
passed the same signed game scenario and recovery through the stable GUI
entry point, including the real DLL and sibling PCK. It also passed
`TestAuthenticodePublisher` with a native signed tool and rejected a
different publisher pin. The Orchard builds themselves were signed via TUF.
They did not use a commercial Authenticode certificate. Run
`task test:e2e:windows` with the [Windows setup](../tests/windows/README.md),
PowerShell 7, a signed host tool and a MinGW x64 C compiler on PATH.

The [Windows probe](../tests/windows/README.md) separately exercises GUI
process handles, Unicode paths, a held DLL, bounded selector replacement and
restoration. It does not contact a feed.

## Signed macOS game

On Apple Silicon running macOS 26.5.2 with Go 1.26.2, all three
`go test -v -count=1 ./internal/macbundle` tests passed. Two populated test
directories on local APFS exchanged paths and exchanged back. The trust
checks rejected unsigned apps. See [the Mac procedure](../tests/macos/README.md).

The [protected signing run](https://github.com/cafecito-games/gdupdater/actions/runs/51389223948)
signed five Orchard test applications using Developer ID. Apple accepted
the notarization submission. The job stapled and validated each ticket,
assessed the applications and independently verified the three signed
publisher snapshots. The [subsequent Mac CI run](https://github.com/cafecito-games/gdupdater/actions/runs/51392106591)
tested the new command-line importer with a temporary identity.

The initial app and both exchange probes were served from a temporary
loopback origin on the Mac and downloaded in a browser. Archive Utility
preserved quarantine. All three passed signature, stapling and system
execution policy checks. The exchange test rendered **41 → 42 → 41** at
the same path, including termination of the child immediately after
the exchange. The full game opened and rendered 41 from a translocated
path after a scripted move. The helper returned `not_writable` and left
the installation unchanged. The installer must tell players to drag the app
itself in Finder to a writable folder, such as `~/Applications`.

On 23 December 2026, after that Finder move, `task test:e2e:macos` passed
on the physical Apple Silicon Mac in 36.57 seconds. Gatekeeper was enabled.
The test used the signed exports from `48c3086` and the installation and
recovery checks in `f4b2eac`. The helper and game used a local HTTPS test
origin. The harness compared application files and links to each signed
payload and verified the ticket and publisher before launch.

| Stage | Observed result |
| --- | --- |
| Initial download | Quarantined 41 rendered apple, loaded extension 41, completed the helper handshake and confirmed. |
| In-game update | 41 reached READY, authorized handoff and quit. Launch Services started 42 at the same path. It rendered pear with extension 42 and confirmed while the origin was unavailable. |
| Failed trial | 43 loaded its own native library and exited 23 before confirmation. The supervisor restored the previous signed app. Build 42 reported recovery once, confirmed and suppressed 43 on the next check. |
| Offline repair | With the supervisor gone, the harness put the sealed 43 back at the installed path and supplied an invalid display driver. Godot aborted before autoloads. The harness moved 43 aside and restored verified 42 from the retained backup. It opened, rendered and confirmed without a feed request. |
| Final checks | Every game event retained the original save marker. The restored app reported build 42 and passed deep code signature verification, ticket validation and system execution assessment again. |

The early engine failure uses a startup error to test the lack of a running
addon without embedding a native crash in a signed download. If the
supervisor and the game are both unavailable, follow the [external recovery
procedure](recovery.md). A running supervisor is necessary for automatic
restoration.

The [Apple Silicon job](https://github.com/cafecito-games/gdupdater/actions/runs/51385045153)
runs Go checks with no signing credentials. A separate desktop probe on a
Mac passed LaunchServices delivery of the trial marker, process exit and
lease handoff. The stock editor exported builds 41, 42 and 43 on that Mac,
each with a different compiled native library. The CLI prepared all three
unsealed applications using an isolated stock template and a placeholder
team ID. These applications were never submitted to Apple.

## Publisher, editor and reuse

[Linux CI](https://github.com/cafecito-games/gdupdater/actions/runs/51385045034)
passed the release panel, standalone publisher, clean consumer and GPM
checks, then attested the commit-specific preview downloads.

For the [`f4b2eac` preview](https://github.com/cafecito-games/gdupdater/actions/runs/51393749064/artifacts/17687189047),
an independent download on Apple Silicon matched all nine entries in
`SHA256SUMS`. GitHub CLI verified the [provenance](https://github.com/cafecito-games/gdupdater/attestations/85938627)
for that manifest against the repository and full source commit. The
attestation lists all ten files. GitHub Actions downloads expire.

- `task test:editor` passed locally with the same release inputs as the CLI.
  The prepared trees, archives and release records compared byte for byte.
  A conflicting global executable was ignored. Missing local tools left
  project setup available with repair instructions.
- `task test:dist` installed the manual archive and GPM slices. The separate
  Beacon project ran a required 8 → 15 update on a preview feed with an
  unchanged version label. Publication ran after removing the source tree,
  with the standalone tool and an empty PATH. Managed and unprepared
  exports remained inactive.
- The Go suite exercises an expired timestamp, key rotation followed by
  another release, replay, independent target updates and renewal. Process
  tests exercise interrupted recovery, stale and late receipts, repeated
  crashes and lease reclamation. The [hosting tests](hosting.md) use a
  temporary HTTPS server and cut off deployment after each write.

## Scope and implementation decisions

This evidence applies to a development preview. The latest code checks for
the preview above ran on [Linux](https://github.com/cafecito-games/gdupdater/actions/runs/51393749064),
[Windows](https://github.com/cafecito-games/gdupdater/actions/runs/51393749132)
and [Apple Silicon](https://github.com/cafecito-games/gdupdater/actions/runs/51393749404).
The interactive Mac test is separate from ordinary CI.

- The offline selector pins game, channel and target. The signed release
  also binds the feed and entry point. Signed payload metadata binds the
  initial download to prevent substituting a different installer. The agent
  streams payloads into bounded temporary files to limit memory use.
- Linux requires the game and helper to be siblings. An inherited lock
  permits one launch per installation through handoff. Windows embeds
  launcher branding before signing. The hosted Windows GUI used ANGLE
  because the runner could not initialize the native OpenGL renderer.
- The stock Godot 4.7.2 macOS template is universal. The full game test
  selects its arm64 slice **before** signing. It exercises a writable local
  APFS installation on the same volume as Application Support. The helper
  rejects read-only mounts, Downloads and known translocation paths.
- A fixture-only build option lets Mac and Windows tests trust a temporary
  loopback certificate without changing system trust. Production tools omit
  that option. Bóveda is used only for the protected Mac test workflow.
- The reference publisher has one key per TUF role. Game publishers
  provide their own signing policy, initial download authentication,
  platform signing and renewal schedule. See [publishing](publishing.md)
  and [hosting](hosting.md).
