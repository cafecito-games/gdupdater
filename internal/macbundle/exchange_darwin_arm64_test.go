// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package macbundle

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func temporaryRoot(t *testing.T) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	return base
}

func app(t *testing.T, base, label string) location {
	t.Helper()
	path := filepath.Join(base, label, "Orchard.app")
	must(t, os.MkdirAll(filepath.Join(path, "Contents", "Resources"), 0700))
	must(t, os.WriteFile(filepath.Join(path, "Contents", "Resources", label), []byte(label), 0600))
	l, err := inspect(path)
	must(t, err)
	return l
}

func verifyContents(t *testing.T, path, label string) location {
	t.Helper()
	l, err := inspect(path)
	must(t, err)
	dir := filepath.Join(path, "Contents", "Resources")
	files, err := os.ReadDir(dir)
	must(t, err)
	if len(files) != 1 || files[0].Name() != label {
		t.Fatal("mixed or incomplete bundle")
	}
	data, err := os.ReadFile(filepath.Join(dir, label))
	must(t, err)
	if string(data) != label {
		t.Fatal("resource changed")
	}
	return l
}

func TestNativeExchangeAndRestore(t *testing.T) {
	// Deliberately exercise only the private filesystem primitive with two
	// disposable directories. No trust check is bypassed in the public API.
	base := temporaryRoot(t)
	installed := app(t, base, "Installed Games")
	staged := app(t, base, "Staging 🐝")
	must(t, swap(installed, staged))
	trial := verifyContents(t, installed.path, "Staging 🐝")
	previous := verifyContents(t, staged.path, "Installed Games")
	if trial.info.Ino != staged.info.Ino || previous.info.Ino != installed.info.Ino {
		t.Fatal("original bundle directories were not exchanged")
	}
	must(t, swap(trial, previous))
	verifyContents(t, installed.path, "Installed Games")
	verifyContents(t, staged.path, "Staging 🐝")
}

func TestRefuseUnsafeLocations(t *testing.T) {
	base := temporaryRoot(t)
	installed := app(t, base, "installed")
	staged := app(t, base, "staged")
	for _, label := range []string{"AppTranslocation", "Downloads"} {
		path := filepath.Join(base, label, "Orchard.app")
		must(t, os.MkdirAll(path, 0700))
		if CheckLocation(path) == nil {
			t.Fatalf("accepted %s", label)
		}
	}
	alias := filepath.Join(base, "alias.app")
	must(t, os.Symlink(installed.path, alias))
	if CheckLocation(alias) == nil || swap(installed, installed) == nil {
		t.Fatal("accepted linked or identical locations")
	}
	otherVolume := staged
	otherVolume.info.Dev++
	if !errors.Is(swap(installed, otherVolume), unix.EXDEV) {
		t.Fatal("accepted a different volume")
	}
	retained := filepath.Join(base, "retained.app")
	must(t, os.Rename(staged.path, retained))
	must(t, os.Mkdir(staged.path, 0700))
	if swap(installed, staged) == nil {
		t.Fatal("accepted replacement after inspection")
	}
	verifyContents(t, installed.path, "installed")
	verifyContents(t, retained, "staged")
}

func TestRequireSignedPublisher(t *testing.T) {
	id := Identity{BundleID: "org.example.orchard", TeamID: "0123456789"}
	for _, invalid := range []Identity{{}, {"test.app", `" or true`}, {`test.app" or true`, id.TeamID}} {
		if _, err := invalid.requirement(); err == nil {
			t.Fatal("accepted invalid identity")
		}
	}
	base := temporaryRoot(t)
	installed, staged := app(t, base, "installed"), app(t, base, "staged")
	const plist = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>org.example.orchard</string>
<key>CFBundleExecutable</key><string>Orchard</string>
<key>CFBundlePackageType</key><string>APPL</string>
</dict></plist>`
	for _, l := range []location{installed, staged} {
		contents := filepath.Join(l.path, "Contents")
		must(t, os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(plist), 0600))
		must(t, os.Mkdir(filepath.Join(contents, "MacOS"), 0700))
		must(t, os.WriteFile(filepath.Join(contents, "MacOS", "Orchard"), []byte("unsigned"), 0700))
		must(t, checkInfo(t.Context(), l.path, id.BundleID))
		if checkInfo(t.Context(), l.path, "org.example.other") == nil || Validate(l.path, id) == nil {
			t.Fatal("accepted wrong identity or unsigned app")
		}
	}
	if Exchange(installed.path, staged.path, id) == nil || Restore(installed.path, staged.path, id) == nil {
		t.Fatal("unsigned app replaced the installed bundle")
	}
	verifyContents(t, installed.path, "installed")
	verifyContents(t, staged.path, "staged")
}
