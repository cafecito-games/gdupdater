// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build linux && amd64

package bundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cafecito-games/gdupdater/internal/model"
)

// realTemp returns a temporary directory with every link resolved, so a
// test can add the only links on its paths.
func realTemp(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	return dir
}

func TestExtractionBelowLinkedAncestor(t *testing.T) {
	dir := realTemp(t)
	archive := filepath.Join(dir, "input")
	must(t, os.WriteFile(archive, compressed(t, tar.Header{Name: "partial"}), 0600))
	real := filepath.Join(dir, "real")
	must(t, os.MkdirAll(filepath.Join(real, "state"), 0755))
	link := filepath.Join(dir, "link")
	must(t, os.Symlink(real, link))

	// The package is incomplete, so reaching its validation shows that the
	// linked ancestor was accepted and the tree was written.
	err := Extract(archive, filepath.Join(link, "state", "staged"), release())
	if model.Code(err) != "invalid_package" {
		t.Fatalf("linked ancestor: %v", err)
	}

	outside := filepath.Join(dir, "outside")
	must(t, os.Mkdir(outside, 0755))
	must(t, os.Remove(filepath.Join(real, "state")))
	must(t, os.Symlink(outside, filepath.Join(real, "state")))
	for _, parent := range []string{filepath.Join(real, "state"), filepath.Join(link, "state")} {
		err := Extract(archive, filepath.Join(parent, "staged"), release())
		if err == nil || model.Code(err) == "invalid_package" || !strings.Contains(err.Error(), "not a link") {
			t.Fatalf("linked parent %q: %v", parent, err)
		}
	}
	must(t, os.Symlink(filepath.Join(outside, "missing"), filepath.Join(real, "staged")))
	if err := Extract(archive, filepath.Join(real, "staged"), release()); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("linked destination: %v", err)
	}
	entries, err := os.ReadDir(outside)
	must(t, err)
	if len(entries) != 0 {
		t.Fatalf("wrote through a link: %v", entries)
	}
}

func TestRealParents(t *testing.T) {
	dir := realTemp(t)
	real := filepath.Join(dir, "real")
	must(t, os.MkdirAll(filepath.Join(real, "inner"), 0755))
	must(t, os.Symlink(real, filepath.Join(dir, "link")))
	must(t, os.Symlink(filepath.Join(dir, "missing"), filepath.Join(dir, "dangling")))
	must(t, os.WriteFile(filepath.Join(dir, "file"), []byte("file"), 0644))
	inner, err := os.Stat(filepath.Join(real, "inner"))
	must(t, err)
	source, err := os.Stat(real)
	must(t, err)
	for _, tc := range []struct {
		name, start string
		source      os.FileInfo
		ok          bool
	}{
		{"existing", filepath.Join(real, "inner"), nil, true},
		{"missing descendants", filepath.Join(real, "inner", "a", "b", "c"), nil, true},
		{"unrelated input", filepath.Join(dir, "elsewhere"), source, true},
		{"link", filepath.Join(dir, "link"), nil, false},
		{"linked ancestor", filepath.Join(dir, "link", "inner"), nil, false},
		{"missing below link", filepath.Join(dir, "link", "a", "b"), nil, false},
		{"dangling link", filepath.Join(dir, "dangling", "a"), nil, false},
		{"file ancestor", filepath.Join(dir, "file", "a"), nil, false},
		{"input itself", real, source, false},
		{"inside input", filepath.Join(real, "inner", "a"), source, false},
		{"missing below input", filepath.Join(real, "a", "b"), source, false},
		{"sibling of nested input", filepath.Join(real, "other"), inner, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := realParents(tc.start, tc.source); (err == nil) != tc.ok {
				t.Fatalf("realParents(%q): %v", tc.start, err)
			}
		})
	}
}

func TestDestinationThroughLinks(t *testing.T) {
	dir := realTemp(t)
	input := filepath.Join(dir, "export")
	must(t, os.MkdirAll(filepath.Join(input, "nested"), 0755))
	elsewhere := filepath.Join(dir, "elsewhere")
	must(t, os.Mkdir(elsewhere, 0755))
	must(t, os.Symlink(elsewhere, filepath.Join(dir, "safe")))
	must(t, os.Symlink(filepath.Join(input, "nested"), filepath.Join(dir, "loop")))
	must(t, os.Symlink(filepath.Join(dir, "missing"), filepath.Join(dir, "dangling")))
	must(t, checkDestination(input, filepath.Join(dir, "safe", "new", "output")))
	for _, output := range []string{
		filepath.Join(dir, "loop", "output"),
		filepath.Join(dir, "loop", "new", "output"),
		filepath.Join(dir, "dangling", "output"),
		filepath.Join(dir, "safe"),
	} {
		if err := checkDestination(input, output); err == nil {
			t.Fatalf("accepted output %q", output)
		}
	}
}

func TestStagedOutputIsReadableByOthers(t *testing.T) {
	output := filepath.Join(t.TempDir(), "new", "output")
	must(t, stage(output, func(tmp string) error {
		return os.WriteFile(filepath.Join(tmp, "file"), []byte("content"), 0644)
	}))
	info, err := os.Stat(output)
	must(t, err)
	if info.Mode().Perm() != 0755 {
		t.Fatalf("output mode %v", info.Mode().Perm())
	}
}

func TestOnlyInstallationStateIsPrivate(t *testing.T) {
	modes := func(initial bool, directories ...string) map[string]int64 {
		dir := t.TempDir()
		for _, name := range directories {
			must(t, os.MkdirAll(filepath.Join(dir, name), 0755))
		}
		root, err := os.OpenRoot(dir)
		must(t, err)
		defer root.Close()
		var data bytes.Buffer
		must(t, writeTar(root, &data, "orchard", initial))
		z, err := gzip.NewReader(&data)
		must(t, err)
		found := map[string]int64{}
		for r := tar.NewReader(z); ; {
			header, err := r.Next()
			if err == io.EOF {
				return found
			}
			must(t, err)
			found[header.Name] = header.Mode
		}
	}
	content := "Orchard/game/versions/41/assets/game/state"
	initial := modes(true, "Orchard/game/state", content)
	if initial["Orchard/game/state"] != 0700 || initial[content] != 0755 {
		t.Fatalf("initial archive modes: %v", initial)
	}
	payload := modes(false, "assets/game/state", "game/state")
	if payload["assets/game/state"] != 0755 || payload["game/state"] != 0755 {
		t.Fatalf("payload archive modes: %v", payload)
	}
}

func TestCopyRefusesFileSwappedForLink(t *testing.T) {
	dir := t.TempDir()
	export := filepath.Join(dir, "export")
	must(t, os.Mkdir(export, 0755))
	secret := filepath.Join(dir, "secret")
	must(t, os.WriteFile(secret, []byte("outside the export"), 0644))
	must(t, os.WriteFile(filepath.Join(export, "asset"), []byte("asset"), 0644))
	must(t, os.WriteFile(filepath.Join(export, "other"), []byte("other"), 0644))
	root, err := os.OpenRoot(export)
	must(t, err)
	defer root.Close()
	visited, err := root.Lstat("asset")
	must(t, err)
	must(t, copyVisited(root, "asset", visited, filepath.Join(dir, "copied")))
	if data, err := os.ReadFile(filepath.Join(dir, "copied")); err != nil || string(data) != "asset" {
		t.Fatalf("copy: %q, %v", data, err)
	}
	for label, target := range map[string]string{"outside": secret, "inside": "other"} {
		must(t, os.Remove(filepath.Join(export, "asset")))
		must(t, os.Symlink(target, filepath.Join(export, "asset")))
		dest := filepath.Join(dir, label)
		if err := copyVisited(root, "asset", visited, dest); err == nil {
			t.Fatalf("followed a link pointing %s", label)
		}
		if _, err := os.Lstat(dest); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("created output for a link pointing %s", label)
		}
	}
}

func TestLinkOrCopy(t *testing.T) {
	dir := t.TempDir()
	src, dest := filepath.Join(dir, "payload"), filepath.Join(dir, "initial")
	must(t, os.WriteFile(src, []byte("archive"), 0644))
	must(t, linkOrCopy(src, dest, 0644))
	first, err := os.Stat(src)
	must(t, err)
	second, err := os.Stat(dest)
	must(t, err)
	if !os.SameFile(first, second) {
		t.Fatal("copied where a link was possible")
	}
	if err := linkOrCopy(src, dest, 0644); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("replaced an existing file: %v", err)
	}
}

func TestConfigurationErrorsNameTheirCause(t *testing.T) {
	file := filepath.Join(t.TempDir(), "game.toml")
	write := func(name string) {
		must(t, os.WriteFile(file, []byte(`game_id = "org.example.orchard"
name = "`+name+`"
[channels.stable]
feed = "https://example.org/"
[targets.linux-x86_64]
entrypoint = "orchard.x86_64"
[targets.windows-x86_64]
entrypoint = "orchard.exe"
`), 0600))
	}
	o := Options{Config: file, Target: model.Linux, Channel: "stable", Build: 41, Version: "0.6.0"}
	write("Orchard")
	_, _, err := config(o)
	must(t, err)
	for _, tc := range []struct {
		name, channel, target, want string
	}{
		{"Orchard", "stabel", model.Linux, "no [channels.stabel] table in " + file},
		{"Orchard", "stable", model.MacOS, "no [targets.macos-arm64] table in " + file},
		{"Orchard.app", "stable", model.Linux, `"Orchard.app" must not end in .app for linux-x86_64`},
		{"Orchard.app", "stable", model.Windows, `"Orchard.app" must not end in .app for windows-x86_64`},
	} {
		write(tc.name)
		o.Channel, o.Target = tc.channel, tc.target
		if _, _, err := config(o); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("got %v, want %q", err, tc.want)
		}
	}
}

func TestBoundedRead(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	must(t, os.WriteFile(file, []byte("12345"), 0644))
	if data, err := readFile(file, 5); err != nil || string(data) != "12345" {
		t.Fatalf("read at the limit: %q, %v", data, err)
	}
	if _, err := readFile(file, 4); err == nil {
		t.Fatal("read beyond the limit")
	}
	link := filepath.Join(dir, "link")
	must(t, os.Symlink(file, link))
	if _, err := readFile(link, 5); err == nil {
		t.Fatal("followed a link")
	}
	must(t, os.WriteFile(file, nil, 0644))
	if _, err := readFile(file, 5); err == nil {
		t.Fatal("accepted an empty file")
	}
}
