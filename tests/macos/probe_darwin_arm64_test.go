// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build e2e || macsigned

package macos_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/cafecito-games/gdupdater/internal/macbundle"
)

const probeID = "org.example.gdupdater.OrchardTrial"

func require(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func run(t *testing.T, command string, args ...string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, command, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", command, err, out)
	}
	return out
}

func verify(t *testing.T, path, build string, id macbundle.Identity) {
	t.Helper()
	require(t, macbundle.Validate(path, id))
	v := run(t, "/usr/bin/plutil", "-extract", "CFBundleVersion", "raw", "-n", "-o", "-", filepath.Join(path, "Contents/Info.plist"))
	if string(v) != build {
		t.Fatalf("expected %s, got %q", build, v)
	}
}

func render(t *testing.T, path, build string) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "stdout")
	run(t, "/usr/bin/open", "-W", "-n", "--stdout", out, path)
	data, err := os.ReadFile(out)
	require(t, err)
	if !bytes.Contains(data, []byte("GDUPDATER_PROBE_"+build+"\n")) {
		t.Fatalf("missing rendered marker for build %s", build)
	}
	t.Logf("rendered %s at stable path", build)
}

// TestSignedExchange works on its own copies of two already downloaded,
// quarantined, stapled probes. It does not obtain credentials or submit code.
func TestSignedExchange(t *testing.T) {
	id := macbundle.Identity{BundleID: probeID, TeamID: os.Getenv("GDUPDATER_TEAM_ID")}
	if os.Getenv("GDUPDATER_EXCHANGE_CHILD") == "1" {
		require(t, macbundle.Exchange(os.Getenv("GDUPDATER_LEFT"), os.Getenv("GDUPDATER_RIGHT"), id))
		// Model abrupt supervisor loss immediately after the atomic operation.
		os.Exit(29)
	}
	src := os.Getenv("GDUPDATER_MAC_FIXTURES")
	if src == "" || id.TeamID == "" {
		t.Fatal("set GDUPDATER_MAC_FIXTURES and GDUPDATER_TEAM_ID for the signed trial")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require(t, err)
	app := func(build string) string {
		original := filepath.Join(src, build, "Orchard.app")
		dest := filepath.Join(dir, "Local Games "+build, "Orchard.app")
		require(t, os.Mkdir(filepath.Dir(dest), 0700))
		run(t, "/usr/bin/ditto", original, dest)
		run(t, "/usr/bin/xattr", "-p", "com.apple.quarantine", dest)
		run(t, "/usr/bin/xcrun", "stapler", "validate", dest)
		verify(t, dest, build, id)
		return dest
	}
	installed, spare := app("41"), app("42")
	render(t, installed, "41")
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSignedExchange$")
	child.Env = append(os.Environ(), "GDUPDATER_EXCHANGE_CHILD=1", "GDUPDATER_LEFT="+installed, "GDUPDATER_RIGHT="+spare)
	out, err := child.CombinedOutput()
	if exit, ok := errors.AsType[*exec.ExitError](err); !ok || exit.ExitCode() != 29 {
		t.Fatalf("missing interrupted exchange: %v %s", err, out)
	}
	verify(t, installed, "42", id)
	verify(t, spare, "41", id)
	render(t, installed, "42")
	require(t, macbundle.Restore(installed, spare, id))
	verify(t, installed, "41", id)
	verify(t, spare, "42", id)
	render(t, installed, "41")
}
