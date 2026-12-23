# Apple Silicon exchange probe

Use a Mac with a desktop session, Go 1.26, Task and Xcode. The exchange
primitive requires canonical paths on writable local APFS. It refuses
read-only volumes, Downloads, known AppTranslocation locations and symlinks.
These heuristics cannot positively identify every translocation.

Run `go test -v ./internal/macbundle` for disposable directory exchanges,
invalid locations and unsigned app rejection. This needs no signing identity.

## Signed test handoff

1. Produce the two fixtures with `sh tests/macos/export.sh "$PWD/out/mac"`
   using the stock 4.7.2 editor and matching macOS template. The unsigned
   fixtures can also be exported on Linux. Transfer both complete .app
   directories preserving executable bits and the bundle structure. Stock
   templates supply a universal executable with an arm64 slice. For a thin
   build, run `lipo -thin arm64` on a fresh copy of each game executable,
   replacing the unsigned executable before any signing step.
2. On an authorized signing Mac, sign any nested code first, then sign each
   Orchard.app with a Developer ID Application identity, hardened runtime
   and a secure timestamp. Verify the identity and bundle seal. Archive each
   with `ditto -c -k --keepParent`. Submit each archive with
   `xcrun notarytool submit` using an existing Keychain profile and wait for
   acceptance. Staple each app and validate with `xcrun stapler validate`.
   Recreate the final ZIPs with the stapled apps. Never commit credentials.
3. Download both ZIPs through the actual distribution path with a browser,
   expand them in Finder and move the downloaded apps into separate folders
   named 41 and 42 under a disposable test folder. Retain quarantine.
   Inspect the signatures and confirm the expected team and bundle ID
   `org.example.gdupdater.OrchardTrial`. Do not disable system policy.
4. Set `GDUPDATER_MAC_FIXTURES` to that test folder and
   `GDUPDATER_TEAM_ID` to the expected publisher's team. Run
   `task test:trial:macos`. Observe normal Gatekeeper prompts. The test uses
   its own copies, validates sealed code and stapling and uses Launch Services
   to render 41. It interrupts a child immediately after exchanging bundles,
   validates both sides, runs broken 42, restores the old app and renders 41.
5. Record the macOS version, CPU, launch results, Gatekeeper observations,
   original app location and any recovery needed. Redact local identities.

The signed probe has no network update path. It cannot substitute for a full
signed game upgrade, crash before addon initialization, and an offline repair
test with a retained signed backup. A failed exchange with ErrExchanged
requires checking both paths before deciding which app is active. Never
blindly repeat a swap after a sync failure.
