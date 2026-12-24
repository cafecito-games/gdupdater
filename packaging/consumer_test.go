// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build linux && amd64 && distribution

package main

import (
	"bytes"
	"context"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cafecito-games/gdupdater/internal/model"
)

// TestConsumer uses only the distributed tools, public APIs and a separate
// project. The release job has no addon, source tree, editor or target tools.
func TestConsumer(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	run := func(exe string, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil || bytes.Contains(out, []byte("ERROR:")) {
			t.Fatalf("%s %v: %v\n%s", exe, args, err, out)
		}
		return string(out)
	}
	dist, err := filepath.Abs(filepath.Join("..", "dist", model.Version))
	must(err)
	godot := os.Getenv("GODOT")
	if godot == "" {
		godot = "godot"
	}
	editor, err := exec.LookPath(godot)
	must(err)
	editor, err = filepath.Abs(editor)
	must(err)
	t.Setenv("XDG_CONFIG_HOME", at("config"))
	t.Setenv("XDG_CACHE_HOME", at("cache"))
	var requests atomic.Int32
	public := http.FileServer(http.Dir(at("repo")))
	site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		public.ServeHTTP(w, r)
	}))
	defer site.Close()
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: site.Certificate().Raw})
	must(os.WriteFile(at("origin.pem"), cert, 0600))
	t.Setenv("SSL_CERT_FILE", at("origin.pem"))
	must(os.CopyFS(at("game"), os.DirFS("consumer")))
	run("unzip", "-q", filepath.Join(dist, prefix+"manual.zip"), "-d", "game")
	cli := at("game/addons/gdupdater/gdupdater")
	config := fmt.Sprintf("game_id = \"org.example.beacon\"\nname = \"Beacon\"\n[channels.preview]\nfeed = %q\n[targets.linux-x86_64]\nentrypoint = \"beacon.x86_64\"\n", site.URL+"/")
	must(os.WriteFile(at("beacon.toml"), []byte(config), 0600))
	run(cli, "init", "--repository", "repo", "--keys", "keys")
	run(editor, "--headless", "--path", "game", "--import")
	export := func(preset, dest string) {
		must(os.Mkdir(at(dest), 0700))
		run(editor, "--headless", "--path", "game", "--export-release", preset, at(dest+"/beacon.x86_64"))
	}
	export("Direct", "export")
	export("Managed", "managed")
	if _, err := os.Stat(at("managed/gdupdater-export.json")); !os.IsNotExist(err) {
		t.Fatal("externally managed export stamped")
	}
	t.Setenv("XDG_DATA_HOME", at("data"))
	inert := func(exe string, args ...string) {
		t.Helper()
		if out := run(exe, args...); !strings.Contains(out, "BEACON_INACTIVE") {
			t.Fatalf("updater enabled unexpectedly: %s", out)
		}
	}
	inert(editor, "--headless", "--path", "game")
	inert(at("export/beacon.x86_64"), "--headless")
	for _, build := range []string{"8", "15"} {
		run(cli, "prepare", "--config", "beacon.toml", "--target", model.Linux, "--channel", "preview", "--build", build, "--version", "1.0", "--root", "keys/root.json", "--input", "export", "--output", "ready"+build)
		run(cli, "package", "--input", "ready"+build, "--output", "archives"+build)
	}
	run("tar", "-xf", "archives8/initial.tar.gz")
	// Even with the native library and metadata, bypassing the launcher
	// must not let an unlocked game start an agent.
	buildDir := at("Beacon/game/versions/8")
	inert(filepath.Join(buildDir, "beacon.x86_64"), "--headless")
	// An externally managed build must also stay inert with every file present.
	for _, name := range []string{"release.json", "root.json", "gdupdater-agent", "gdupdater-native.so", "gdupdater-native.gdextension"} {
		must(copyFile(filepath.Join(buildDir, name), at("managed/"+name)))
	}
	inert(at("managed/beacon.x86_64"), "--headless")
	if requests.Load() != 0 {
		t.Fatal("disabled runtime made network requests")
	}
	states, err := os.ReadDir(at("Beacon/game/state"))
	must(err)
	if len(states) != 0 {
		t.Fatal("unexpected update state before first enabled launch")
	}
	must(copyFile(filepath.Join(dist, prefix+model.Linux), at("publish")))
	for _, name := range []string{"game", "export", "managed", "ready8", "ready15", "beacon.toml"} {
		must(os.RemoveAll(at(name)))
	}
	standalone := at("publish")
	t.Setenv("PATH", at("empty"))
	run(standalone, "publish", "--repository", "repo", "--keys", "keys", "--input", "archives15", "--minimum-build", "15", "--dry-run")
	run(standalone, "publish", "--repository", "repo", "--keys", "keys", "--input", "archives15", "--minimum-build", "15")
	run(standalone, "verify", "--repository", site.URL+"/", "--root", "keys/root.json")
	requests.Store(0)
	run(at("Beacon/Beacon"))
	for until := time.Now().Add(40 * time.Second); time.Now().Before(until); time.Sleep(50 * time.Millisecond) {
		var selector model.Selector
		if model.Read(at("Beacon/game/current.json"), &selector) != nil || selector.Build != 15 {
			continue
		}
		for _, n := range []string{"8", "15"} {
			if _, err := os.Stat(at("data/org.example.beacon/confirmed-" + n)); err != nil {
				continue
			}
			if n == "15" && requests.Load() > 0 {
				if _, err := os.Stat(at("data/org.example.beacon/confirmed-8")); err != nil {
					t.Fatal(err)
				}
				t.Log("Beacon, required 8 → 15 at display version 1.0, preview channel, standalone publication")
				return
			}
		}
	}
	t.Fatal("no confirmation of Beacon 15")
}
