// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Command gdupdater-agent supervises one directly distributed game instance.
package main

import (
	"fmt"
	"github.com/cafecito-games/gdupdater/internal/agent"
	"github.com/cafecito-games/gdupdater/internal/model"
	"os"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == "version" && os.Args[2] == "--json" {
		fmt.Printf(`{"version":%q,"target":%q}`+"\n", model.Version, model.Target)
		return
	}
	if len(os.Args) != 1 {
		os.Exit(2)
	}
	if err := agent.Serve(); err != nil {
		fmt.Fprintln(os.Stderr, "gdupdater-agent:", model.Code(err))
		os.Exit(1)
	}
}
