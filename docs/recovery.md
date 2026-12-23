# Recover an installation offline

If the game still works, let it finish saving and quit normally. Give the
supervisor time to restore the previous build. Never run a second copy while
an update is still being applied. Before manual recovery, close every game
and helper for this installation and keep a separate copy of its entire
folder, the updater state and player saves. Do not delete a folder to
resolve a lock. An OS lock goes away when its owners exit.

## Linux and Windows

Open the original game-named launcher. It reads `game/current.json` without
a network request and selects a complete directory in `game/versions/`.
Only a confirmed trial changes this selection. On a failed trial the
supervisor tries the old build once. If the restored build also fails, it
stops. The event and reason are recorded in `game/state/transaction.json`.

A confirmed update keeps two directories in `game/versions/`, the current
build and the one it replaced. Older builds are removed at that point.
After a failed trial the supervisor restores the previous build and then
removes the failed candidate's directory. Do not expect to find a build
older than the previous one during manual recovery.

If the selector itself was lost, inspect `game/previous.json` and the
retained version's `release.json`. Check schema, game ID, channel, target,
build and entry point against a trusted copy. Verify the *entire* retained
directory against a previously authenticated release. Do not infer trust
from a local version number. With all processes closed, a publisher or
support technician can copy the verified previous selector to a new
temporary file beside `current.json`, flush it and atomically rename it to
`current.json`. Reopen the outer launcher. Leave the journal and trusted
metadata in place. An ambiguous transaction may still require a new install.

## Apple Silicon

A power loss can leave the new app installed with no running supervisor.
When a game cannot boot, its own helper cannot perform a repair. Close
the app, including any unresponsive instance, before moving files.

1. Find the channel under
   `~/Library/Application Support/GDUpdater/<bundle-id>/<channel>/`.
   Select the directory named by the lowercase SHA-256 of the original
   canonical absolute app path in UTF-8, without a trailing slash or newline.
   For an app at `$HOME/Applications/Orchard.app`, use
   `printf %s "$HOME/Applications/Orchard.app" | shasum -a 256`
   after verifying that path contains no aliases or symbolic links.
2. Inspect `transaction.json`. Look under
   `attempts/<transaction-id>/previous/` for the retained app. Check the
   actual bundle at each path. Before an exchange, or when a restore was
   interrupted, the folder called `previous` can contain the failed
   candidate. A completed restore removes the failed candidate, and a
   confirmed update removes every attempt older than the current one, so
   only the build before the current one is retained. Never repeat an
   exchange solely because the journal said it was in progress.
3. Compare `Contents/Resources/gdupdater/release.json` and the app identity
   to a trusted record for the journal's previous build. Verify the bundle
   identifier, Developer ID team, seal and ticket before moving it. Preserve
   quarantine. If macOS cannot validate the app offline, stop here until
   verification is available.
4. In Finder move the failed app to a separate empty folder on the same
   volume. Move the verified previous app to its exact original name and
   location. Keep both bundles intact. Launch normally and confirm that
   the previous build opens. Preserve the state directory for diagnostics.

For a trusted app path in `APP`, the following Mac tools inspect the bundle.
Compare the displayed identity to the publisher's trusted values.

```sh
/usr/bin/codesign --verify --deep --strict --all-architectures "$APP"
/usr/bin/codesign --display --verbose=4 "$APP"
/usr/bin/xcrun stapler validate "$APP"
/usr/sbin/spctl --assess --type execute --verbose=4 "$APP"
```

## When recovery is uncertain

If any check fails, leave the files intact and reinstall a verified current
download in a fresh location. Never disable platform protections, delete
trust history to authorize a downgrade, or copy pending state between
installations. A restored game may still be below the service's minimum
build. The publisher can ship a fixed release with a **higher** build
number. Delay incompatible save migrations until acceptance. Rollback
never rewinds player data.
