// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build linux || darwin

package feed

import (
	"io"
	"os"

	"github.com/cafecito-games/gdupdater/internal/model"
	"golang.org/x/sys/unix"
)

func lockDirectory(dir string) (*os.File, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, model.Error("busy", err)
	}
	return f, nil
}

// Lock takes the exclusive single-writer lease on a repository or cache
// directory. A second holder fails immediately with the busy code.
func Lock(dir string) (io.Closer, error) { return lockDirectory(dir) }
