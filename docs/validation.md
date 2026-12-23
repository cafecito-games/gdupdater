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

## Native probes

The [Windows probe](../tests/windows/README.md) separately exercises GUI
process handles, Unicode paths, a held DLL, bounded selector replacement and
restoration. It does not contact a feed.

On Apple Silicon running macOS 26.5.2 with Go 1.26.2, all three
`go test -v -count=1 ./internal/macbundle` tests passed. Two populated test
directories on local APFS exchanged paths and exchanged back. The trust
checks rejected unsigned apps. This leaves the Developer ID, notarization,
quarantine and Gatekeeper tests open. See [the Mac procedure](../tests/macos/README.md).

## Release gates

A development preview must not be represented as a supported v1 release.
The full acceptance matrix includes real native launchers, vendor-signed
bundles, platform identity continuity, the editor workflow, encrypted custom
engine exports, native extensions, interruption and recovery tests, independent
consumer validation and verified distribution artifacts. A successful probe
covers only the operations it exercises.
