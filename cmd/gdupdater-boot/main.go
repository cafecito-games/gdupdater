// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Command gdupdater-boot is the offline, stable game entry point.
package main

import (
	"fmt"
	"os"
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
	if model.Code(err) == "busy" {
		fmt.Fprintln(os.Stderr, "The game is already running or restarting.")
	} else {
		fmt.Fprintln(os.Stderr, "Unable to start the confirmed game. Restore your backup or reinstall.")
	}
	os.Exit(1)
}
