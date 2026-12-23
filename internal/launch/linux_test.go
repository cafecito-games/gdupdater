// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build linux && amd64

package launch

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/cafecito-games/gdupdater/internal/model"
)

func TestLeaseAndResolution(t *testing.T) {
	game := t.TempDir()
	l, err := Acquire(game)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, err = Acquire(game); model.Code(err) != "busy" {
		t.Fatal("concurrent lease accepted")
	}
	r := model.Release{Schema: 1, GameID: "org.example.game", Channel: "stable", Target: model.Target, Build: 42, Version: "1", Feed: "https://example.org/", Entrypoint: "sample", BootstrapProtocol: 1}
	dir := BuildDir(game, r.Build)
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err = model.Write(filepath.Join(dir, "release.json"), r); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, r.Entrypoint)
	if err = os.WriteFile(exe, []byte("sample"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, path, err := Resolve(game, r.Selector()); err != nil || path != exe {
		t.Fatal("did not resolve local game", err)
	}
	foreign := r.Selector()
	foreign.Channel = "other"
	if _, _, err := Resolve(game, foreign); err == nil {
		t.Fatal("accepted wrong selector")
	}
	if err = os.Remove(exe); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink("/bin/true", exe); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Resolve(game, r.Selector()); err == nil {
		t.Fatal("followed symlink")
	}
}
