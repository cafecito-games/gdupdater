// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build (linux || windows) && amd64

// Package launch resolves installed releases without any network or update logic.
package launch

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"

	"github.com/cafecito-games/gdupdater/internal/model"
)

// LeaseEnv indicates the descriptor inherited from the stable launcher.
const LeaseEnv = "GDUPDATER_LEASE"

// Directory returns a real directory, refusing links even to another installation.
func Directory(path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.IsDir() || linked(st) {
		return errors.New("invalid installation directory")
	}
	return nil
}

// BuildDir locates a single version under game.
func BuildDir(game string, build int) string {
	return filepath.Join(game, "versions", strconv.Itoa(build))
}

// Resolve checks all path components before returning an executable path.
func Resolve(game string, selector model.Selector) (model.Release, string, error) {
	var r model.Release
	if err := selector.Validate(); err != nil {
		return r, "", err
	}
	if selector.Target != model.Target {
		return r, "", errors.New("wrong target for this launcher")
	}
	dir := BuildDir(game, selector.Build)
	for _, d := range []string{game, filepath.Dir(dir), dir} {
		if err := Directory(d); err != nil {
			return r, "", err
		}
	}
	if err := readLocal(filepath.Join(dir, "release.json"), &r); err != nil {
		return r, "", err
	}
	if r.Validate() != nil || r.Selector() != selector {
		return r, "", errors.New("release disagrees with installation")
	}
	exe := filepath.Join(dir, r.Entrypoint)
	st, err := os.Lstat(exe)
	if err != nil || !st.Mode().IsRegular() || linked(st) || !executable(exe, st) {
		return r, "", errors.New("invalid game executable")
	}
	return r, exe, nil
}

func readLocal(path string, dest any) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || linked(info) {
		return errors.New("linked or invalid installation metadata")
	}
	return model.Read(path, dest)
}

// Start takes the installation lease and launches only the confirmed build.
func Start(game string, args []string) error {
	lease, err := Acquire(game)
	if err != nil {
		return err
	}
	defer lease.Close()
	var s model.Selector
	if err := readLocal(filepath.Join(game, "current.json"), &s); err != nil {
		return err
	}
	_, exe, err := Resolve(game, s)
	if err != nil {
		return err
	}
	return initial(exe, args, lease)
}
