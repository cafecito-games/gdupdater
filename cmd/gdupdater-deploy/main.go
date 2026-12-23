// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build linux || darwin

// Command gdupdater-deploy publishes signed releases to a Unix static webroot.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/cafecito-games/gdupdater/internal/deploy"
)

func main() {
	var options deploy.Options
	flag.StringVar(&options.Repository, "repository", "", "signed source directory")
	flag.StringVar(&options.Webroot, "webroot", "", "existing static server directory")
	flag.StringVar(&options.Root, "root", "", "original trusted version 1 root")
	flag.StringVar(&options.Origin, "origin", "", "public HTTPS feed URL")
	flag.StringVar(&options.Expected, "expected", "", "previous timestamp SHA-256 or empty")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := deploy.Run(ctx, options); err != nil {
		fmt.Fprintln(os.Stderr, "gdupdater-deploy:", err)
		os.Exit(1)
	}
	fmt.Println("Verified the published feed at", options.Origin)
}
