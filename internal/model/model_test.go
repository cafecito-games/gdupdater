// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIdentity(t *testing.T) {
	r := Release{Schema: 1, GameID: "org.example.sample", Channel: "stable", Target: Linux, Build: 1, Version: "v", Feed: "https://example.org/", Entrypoint: "game", BootstrapProtocol: 1}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"../escape", "a/b", "/absolute", `C:\drive`, ".", "..", "a\x00b", ""} {
		bad := r
		bad.Entrypoint = value
		if bad.Validate() == nil {
			t.Errorf("accepted %q", value)
		}
	}
	for _, value := range []string{"http://site/", "https://a@site/", "https:///", "https://site/?query/", "https://site/#/"} {
		bad := r
		bad.Feed = value
		if bad.Validate() == nil {
			t.Errorf("accepted %q", value)
		}
	}
	for _, build := range []int{-1, 0, 2147483648} {
		bad := r
		bad.Build = build
		if bad.Validate() == nil {
			t.Errorf("accepted %d", build)
		}
	}
}

func TestReadBuildRejectsNonIntegers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "release.json")
	for _, value := range []string{`"41"`, "41.0", "4.1e1", "false"} {
		if err := os.WriteFile(path, []byte(`{"build":`+value+"}"), 0600); err != nil {
			t.Fatal(err)
		}
		if Read(path, new(Release)) == nil {
			t.Errorf("accepted %s", value)
		}
	}
}

func TestMacIdentity(t *testing.T) {
	r := Release{Schema: 1, GameID: "org.example.orchard", Channel: "stable", Target: MacOS, Build: 1, Version: "0.1", Feed: "https://example.org/", Entrypoint: "Orchard", Publisher: "ABCDEFGHI1", BootstrapProtocol: 1}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	if r.Package() != "builds/macos-arm64/1/payload.zip" {
		t.Fatal(r.Package())
	}
	for _, team := range []string{"", "123", "123456789a", "ABCDEFGHIJ1"} {
		other := r
		other.Publisher = team
		if other.Validate() == nil || other.SameInstall(r) {
			t.Fatalf("accepted %q", team)
		}
	}
}
