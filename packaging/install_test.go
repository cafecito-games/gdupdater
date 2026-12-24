// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build linux && amd64 && distribution

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cafecito-games/gdupdater/internal/model"
	"github.com/pelletier/go-toml/v2"
)

// TestReleaseIndex also checks slices not selected by the local GPM host.
func TestReleaseIndex(t *testing.T) {
	dist := filepath.Join("..", "dist", model.Version)
	var index struct {
		Format        int
		Name, Version string
		Slices        map[string]struct {
			File, SHA256 string
			Size         int
		}
	}
	data, err := os.ReadFile(filepath.Join(dist, "gpm-index.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := toml.Unmarshal(data, &index); err != nil {
		t.Fatal(err)
	}
	platforms := []string{"core", "linux.x86_64", "windows.x86_64", "macos.arm64"}
	if index.Format != 1 || index.Name != "gdupdater" || index.Version != model.Version || len(index.Slices) != len(platforms) {
		t.Fatalf("unexpected GPM index for %s: %+v", model.Version, index)
	}
	for _, platform := range platforms {
		slice := index.Slices[platform]
		if slice.File != prefix+platform+".zip" {
			t.Fatalf("wrong %s slice name %q", platform, slice.File)
		}
		archive, err := os.ReadFile(filepath.Join(dist, slice.File))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(archive)
		if slice.Size != len(archive) || slice.SHA256 != hex.EncodeToString(sum[:]) {
			t.Fatalf("wrong size or digest for %s", slice.File)
		}
	}
}

func TestDistribution(t *testing.T) {
	dist, err := filepath.Abs(filepath.Join("..", "dist", model.Version))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, content string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("gdupdater", "#!/bin/sh\nexit 99\n", 0755)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	run := func(work, exe string, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), exe, args...)
		cmd.Dir = work
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s failed: %v %s", exe, err, out)
		}
		return out
	}
	run(dist, "sha256sum", "-c", "SHA256SUMS")
	tool := func(base string) string { return filepath.Join(base, addon, "gdupdater") }
	verify := func(exe string) {
		t.Helper()
		var v struct{ Host, Version string }
		if err := json.Unmarshal(run(dir, exe, "version", "--json"), &v); err != nil || v.Host != model.Linux || v.Version != model.Version {
			t.Fatalf("wrong tool: %+v %v", v, err)
		}
	}
	manual := filepath.Join(dir, "manual installation")
	run(dir, "unzip", "-q", filepath.Join(dist, prefix+"manual.zip"), "-d", manual)
	verify(tool(manual))
	verify(filepath.Join(dist, prefix+model.Linux))
	for _, id := range []string{model.Linux, model.Windows, model.MacOS} {
		ext := ""
		if id == model.Windows {
			ext = ".exe"
		}
		bin := filepath.Join(manual, addon, "bin", id)
		bundled, e := os.ReadFile(filepath.Join(bin, "gdupdater"+ext))
		standalone, err := os.ReadFile(filepath.Join(dist, prefix+id+ext))
		if err != nil || e != nil || !bytes.Equal(bundled, standalone) {
			t.Fatalf("CLI differs for %s", id)
		}
		var meta struct{ Version, Target string }
		if model.Read(filepath.Join(bin, "runtime.json"), &meta) != nil || meta.Version != model.Version || meta.Target != id {
			t.Fatal("wrong runtime", id)
		}
		if id == model.Linux {
			for _, name := range []string{"gdupdater-native.so", "godot-cpp-LICENSE.md"} {
				if _, err := os.Stat(filepath.Join(bin, name)); err != nil {
					t.Fatal(err)
				}
			}
		}
		for _, name := range []string{"gdupdater-agent", "gdupdater-boot"} {
			_, err := os.Stat(filepath.Join(bin, name+ext))
			if id == model.MacOS && name == "gdupdater-boot" {
				if !os.IsNotExist(err) {
					t.Fatal("Mac launcher unexpected")
				}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	server := httptest.NewServer(http.FileServer(http.Dir(dist)))
	defer server.Close()
	write("project.godot", "config_version=5\n", 0644)
	write("addons.toml", fmt.Sprintf(`[project]
platforms = ["windows.x86_64"]
[addons.gdupdater]
source = "archive"
url = "%s/%smanual.zip"
index = "%s/gpm-index.toml"
`, server.URL, prefix, server.URL), 0644)
	run(dir, "gpm", "--json", "install")
	verify(tool(dir))
	readLock := func() []byte {
		data, err := os.ReadFile(filepath.Join(dir, "addons.lock"))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	lock := readLock()
	run(dir, "gpm", "--json", "install")
	if !bytes.Equal(lock, readLock()) {
		t.Fatal("install changed the lock")
	}
	dirs, err := os.ReadDir(filepath.Join(dir, addon, "bin"))
	if err != nil || len(dirs) != 2 || dirs[0].Name() != model.Linux || dirs[1].Name() != model.Windows {
		t.Fatalf("expected implicit Linux host and Windows runtime only: %v %v", dirs, err)
	}
	if _, err := os.Stat(filepath.Join(dir, addon, "bin", model.Linux, "gdupdater-native.so")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, addon, "bin"), filepath.Join(dir, "unavailable")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), tool(dir), "version")
	if b, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(b), "Reinstall") {
		t.Fatalf("missing local CLI did not produce repair instructions: %s", b)
	}
}
