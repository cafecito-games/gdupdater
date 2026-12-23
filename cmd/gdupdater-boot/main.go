// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build (linux || windows) && amd64

// Command gdupdater-boot is the offline, stable game entry point.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/cafecito-games/gdupdater/internal/launch"
	"github.com/cafecito-games/gdupdater/internal/model"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == "version" && os.Args[2] == "--json" {
		fmt.Printf(`{"version":%q,"target":%q}`+"\n", model.Version, model.Target)
		return
	}
	path, err := os.Executable()
	if err == nil {
		err = launch.Start(filepath.Join(filepath.Dir(path), "game"), os.Args[1:])
	}
	if err == nil {
		return
	}
	if exited, ok := errors.AsType[*exec.ExitError](err); ok {
		os.Exit(exited.ExitCode())
	}
	if model.Code(err) == "busy" {
		fmt.Fprintln(os.Stderr, "The game is already running or restarting.")
	} else {
		fmt.Fprintln(os.Stderr, "Unable to start the confirmed game. Restore your backup or reinstall.")
	}
	os.Exit(1)
}
