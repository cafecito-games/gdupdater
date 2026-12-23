// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/cafecito-games/gdupdater/internal/bundle"
	"github.com/cafecito-games/gdupdater/internal/model"
	"github.com/cafecito-games/gdupdater/internal/testkit"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func cli(t *testing.T, want int, args ...string) map[string]any {
	t.Helper()
	var stdout, stderr bytes.Buffer
	status := run(append(args, "--json"), &stdout, &stderr)
	if status != want {
		t.Fatalf("%q: exit %d, want %d. stdout %q, stderr %q", args, status, want, &stdout, &stderr)
	}
	var result map[string]any
	if want == 0 {
		if stderr.Len() != 0 {
			t.Fatalf("unexpected stderr: %s", &stderr)
		}
		must(t, json.Unmarshal(stdout.Bytes(), &result))
	} else {
		if stdout.Len() != 0 {
			t.Fatalf("unexpected stdout: %s", &stdout)
		}
		must(t, json.Unmarshal(stderr.Bytes(), &result))
		if result["code"] == nil || result["message"] == nil {
			t.Fatalf("missing diagnostics: %v", result)
		}
	}
	return result
}

func TestCommandDiagnostics(t *testing.T) {
	v := cli(t, 0, "version")
	if v["host"] != model.Target || v["version"] != model.Version {
		t.Fatalf("unexpected version result: %v", v)
	}
	cli(t, 2, "unknown")
	cli(t, 2, "publish", "--keys", "keys", "--repository", "repository")
	cli(t, 2, "verify", "--root", "root", "--repository", "repository", "--dry-run")
	cli(t, 2, "prepare", "--build", "42.1")
	cli(t, 1, "package", "--input", filepath.Join(t.TempDir(), "missing"), "--output", "packages")
}

func TestSigningDirectory(t *testing.T) {
	base := t.TempDir()
	keys, repo := filepath.Join(base, "private keys"), filepath.Join(base, "repo")
	t.Setenv("GDUPDATER_KEYS_DIR", keys)
	cli(t, 2, "init", "--repository", repo)
	cli(t, 0, "init", "--repository", repo, "--keys", keys)
	cli(t, 0, "renew", "--repository", repo, "--dry-run")
	cli(t, 1, "renew", "--repository", repo, "--keys", filepath.Join(base, "missing"), "--dry-run")
	if renewed := cli(t, 0, "renew", "--repository", repo); renewed["root_expires"] == nil || renewed["root_warning"] != nil {
		t.Fatalf("root expiry report: %v", renewed)
	}
	cli(t, 1, "rotate-root", "--repository", repo, "--keys", keys, "--root-days", "5000")
	cli(t, 0, "rotate-root", "--repository", repo, "--keys", keys, "--dry-run")
	rotated := cli(t, 0, "rotate-root", "--repository", repo, "--keys", keys, "--root-days", "730")
	expires, err := time.Parse(time.RFC3339, rotated["root_expires"].(string))
	must(t, err)
	if life := time.Until(expires); life < 729*24*time.Hour || life > 731*24*time.Hour {
		t.Fatalf("root lifetime %v", life)
	}
	if _, err := os.Stat(filepath.Join(repo, "metadata", "2.root.json")); err != nil {
		t.Fatal(err)
	}
	cli(t, 0, "renew", "--repository", repo)
	t.Setenv("GDUPDATER_KEYS_DIR", "")
	cli(t, 2, "rotate-root", "--repository", repo)
	cli(t, 2, "renew", "--repository", repo)
	cli(t, 2, "publish", "--repository", repo, "--input", base)
}

func read(t *testing.T, file string) []byte {
	t.Helper()
	data, err := os.ReadFile(file)
	must(t, err)
	return data
}

func TestStandaloneRelease(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux ELF fixture")
	}
	base := t.TempDir()
	repo, keys := filepath.Join(base, "repository"), filepath.Join(base, "keys")
	root := filepath.Join(keys, "root.json")
	cli(t, 0, "init", "--repository", repo, "--keys", keys)
	release := model.Release{
		Schema: 1, GameID: "org.example.orchard", Target: model.Target, Channel: "stable",
		Feed: "https://example.org/", Build: 42, Version: "0.6.0", BootstrapProtocol: 1, Entrypoint: "orchard",
	}
	prepared := filepath.Join(base, "prepared game")
	game := filepath.Join(prepared, "Orchard", "game")
	build := filepath.Join(game, "versions", "42")
	must(t, os.MkdirAll(filepath.Join(build, "data"), 0755))
	must(t, os.Mkdir(filepath.Join(game, "state"), 0700))
	must(t, model.Write(filepath.Join(game, "current.json"), release.Selector()))
	must(t, model.Write(filepath.Join(build, "release.json"), release))
	must(t, os.WriteFile(filepath.Join(build, "root.json"), read(t, root), 0644))
	for _, path := range []string{"Orchard", "game/versions/42/gdupdater-agent", "game/versions/42/orchard"} {
		must(t, os.WriteFile(filepath.Join(prepared, "Orchard", path), testkit.LinuxExecutable(), 0755))
	}
	pack := []byte{0, 4, 5, 0xff}
	must(t, os.WriteFile(filepath.Join(build, "data", "orchard.pck"), pack, 0644))
	output := filepath.Join(base, "packages")
	cli(t, 0, "package", "--input", prepared, "--output", output)
	cli(t, 1, "package", "--input", prepared, "--output", output)
	cli(t, 0, "package", "--input", prepared, "--output", output+"2")
	if !bytes.Equal(read(t, filepath.Join(output, "record.json")), read(t, filepath.Join(output+"2", "record.json"))) {
		t.Fatal("identical inputs produced different release records")
	}
	must(t, os.WriteFile(filepath.Join(game, "state", "transaction"), []byte("private"), 0600))
	cli(t, 1, "package", "--input", prepared, "--output", output+"3")
	must(t, os.RemoveAll(prepared))
	r, err := bundle.ReadRecord(output)
	must(t, err)
	dest := filepath.Join(base, "extracted")
	must(t, bundle.ExtractVerified(t.Context(), r.Payload, dest, release, r.Size, r.SHA256))
	if !bytes.Equal(pack, read(t, filepath.Join(dest, "data", "orchard.pck"))) {
		t.Fatal("opaque resource changed")
	}
	release.Build++
	if err := bundle.Extract(r.Payload, dest+"2", release); err == nil {
		t.Fatal("mismatched signed and packaged builds")
	}
	stamp := filepath.Join(repo, "metadata", "timestamp.json")
	initial := read(t, stamp)
	publish := []string{"publish", "--repository", repo, "--keys", keys, "--input", output}
	cli(t, 0, append(publish, "--dry-run")...)
	t.Setenv("GDUPDATER_KEYS_DIR", keys)
	cli(t, 0, "publish", "--repository", repo, "--input", output, "--dry-run")
	if !bytes.Equal(initial, read(t, stamp)) {
		t.Fatal("preview changed timestamp")
	}
	cli(t, 0, publish...)
	verification := cli(t, 0, "verify", "--repository", repo, "--root", root)
	if verification["macos_trust"] != "not_assessed_on_this_host" {
		t.Fatal("missing cross-host verification scope")
	}
	published := read(t, stamp)
	cli(t, 0, "renew", "--repository", repo, "--keys", keys)
	if bytes.Equal(published, read(t, stamp)) {
		t.Fatal("renewal did not advance metadata")
	}
	cli(t, 0, "verify", "--repository", repo, "--root", root)
}
