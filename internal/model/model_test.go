// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

// A reader polling a journal must never observe a missing or partial file
// while another process replaces it.
func TestConcurrentReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.json")
	type document struct {
		Value int `json:"value"`
	}
	if err := Write(path, document{}); err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	group.Go(func() {
		for value := range 400 {
			if err := Write(path, document{value}); err != nil {
				t.Error(err)
				return
			}
		}
	})
	for range 4000 {
		var got document
		if err := Read(path, &got); err != nil {
			t.Fatal(err)
		}
	}
	group.Wait()
}

func TestVerifyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "artifact")
	if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	const digest = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	var copied strings.Builder
	if err := VerifyFile(path, 3, digest, &copied); err != nil || copied.String() != "abc" {
		t.Fatalf("rejected valid artifact: %v", err)
	}
	for name, check := range map[string]func() error{
		"length": func() error { return VerifyFile(path, 4, digest, io.Discard) },
		"digest": func() error { return VerifyFile(path, 3, strings.Repeat("0", 64), io.Discard) },
		"empty":  func() error { return VerifyFile(path, 0, digest, io.Discard) },
		"link": func() error {
			link := path + ".link"
			if err := os.Symlink(path, link); err != nil {
				t.Skip(err)
			}
			return VerifyFile(link, 3, digest, io.Discard)
		},
	} {
		if check() == nil {
			t.Errorf("accepted wrong %s", name)
		}
	}
}
