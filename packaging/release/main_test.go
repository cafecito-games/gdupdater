// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNext(t *testing.T) {
	const tags = "v2.9.9\nv2.10.15\nrelease\nv9.0.0-rc.1\n9.0.0\nv3.0.0+test\nv2.10.9"
	for _, tc := range []struct{ input, part, want string }{
		{"", "patch", "0.0.1\n"},
		{"v0.9.0-beta\n", "minor", "0.1.0\n"},
		{tags, "patch", "2.10.16\n"},
		{tags, "minor", "2.11.0\n"},
		{tags, "major", "3.0.0\n"},
		{"v9.9.9\r\nv10.0.0\r\n", "patch", "10.0.1\n"},
	} {
		var out strings.Builder
		err := run([]string{"next", tc.part}, strings.NewReader(tc.input), &out)
		if err != nil || out.String() != tc.want {
			t.Errorf("next %s for %q = %q, %v, want %q", tc.part, tc.input, out.String(), err, tc.want)
		}
	}
}

func TestNextRefusesAmbiguousInputs(t *testing.T) {
	for _, tag := range []string{"v01.2.3", "v1.2", "v1..0", "v1.2.18446744073709551615", "v18446744073709551616.2.3"} {
		var out strings.Builder
		err := run([]string{"next", "patch"}, strings.NewReader("v1.2.3\n"+tag), &out)
		if err == nil || out.Len() != 0 {
			t.Errorf("unsafe result for %q: %q, %v", tag, out.String(), err)
		}
	}
	for _, args := range [][]string{nil, {"next"}, {"next", "build"}, {"stamp", "1.0.0", "/tmp"}} {
		if err := run(args, strings.NewReader(""), io.Discard); err == nil {
			t.Errorf("unexpectedly accepted %v", args)
		}
	}
}

func sources() map[string]string {
	return map[string]string{
		"internal/model/model.go":          "const (\n\tVersion = \"0.1.0-dev\"\n)\n",
		"addons/gdupdater/game_updater.gd": "const _VERSION: String = \"0.1.0-dev\"\r\n",
		"addons/gdupdater/plugin.cfg":      "[plugin]\nversion=\"0.1.0-dev\"\n",
		"packaging/gpm-package.toml":       "[package]\nversion = \"0.1.0-dev\"\n# 0.1.0-dev\n",
	}
}

func stage(t *testing.T, files map[string]string) {
	t.Helper()
	t.Chdir(t.TempDir())
	for path, data := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func check(t *testing.T, files map[string]string, version string) {
	t.Helper()
	for path, data := range files {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != strings.Replace(data, "0.1.0-dev", version, 1) {
			t.Errorf("unexpected %s contents: %q, %v", path, got, err)
		}
		if _, err := os.Stat(path + ".stamp"); !os.IsNotExist(err) {
			t.Errorf("left temporary file for %s", path)
		}
	}
}

func TestStamp(t *testing.T) {
	files := sources()
	stage(t, files)
	for _, target := range []string{"0.1.0", "2.15.10"} {
		if err := run([]string{"stamp", target}, nil, io.Discard); err != nil {
			t.Fatal(err)
		}
		check(t, files, target)
	}
}

func TestStampPreflight(t *testing.T) {
	for _, target := range []string{"v1.2.3", "1.2", "1.2.03", "1.2.3-rc.1", "1.2.3+build", "1.2.3\n"} {
		t.Run(target, func(t *testing.T) {
			files := sources()
			stage(t, files)
			if err := stamp(target); err == nil {
				t.Fatalf("accepted invalid destination %q", target)
			}
			check(t, files, "0.1.0-dev")
		})
	}
	for _, original := range []string{"", "[package]", "version = bad", "version = \"0.2.0\"", "version = \"0.1.0-dev\"\nversion = \"0.1.0-dev\""} {
		t.Run(original, func(t *testing.T) {
			files := sources()
			const manifest = "packaging/gpm-package.toml"
			if original == "" {
				delete(files, manifest)
			} else {
				files[manifest] = original
			}
			stage(t, files)
			if err := stamp("0.1.0"); err == nil {
				t.Fatalf("accepted malformed original %q", original)
			}
			check(t, files, "0.1.0-dev")
		})
	}
}
