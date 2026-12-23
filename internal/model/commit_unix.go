// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build !windows

package model

import (
	"os"
	"path/filepath"
)

// Replace atomically moves a flushed temporary file to its final path.
func Replace(tmp, dest string) error {
	if err := os.Rename(tmp, dest); err != nil {
		return err
	}
	return SyncDir(filepath.Dir(dest))
}

// SyncDir persists completed changes to directory entries.
func SyncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func openForRead(path string) (*os.File, error) { return os.Open(path) }

// volumeFull reports platform errors not already expressed as ENOSPC.
func volumeFull(error) bool { return false }
