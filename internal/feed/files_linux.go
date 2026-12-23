// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package feed

import (
	"io"
	"os"
	"path/filepath"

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

func writeAtomic(name string, data []byte) error {
	return replaceFile(name, func(w io.Writer) error { _, err := w.Write(data); return err })
}

func replaceFile(name string, write func(io.Writer) error) error {
	dir := filepath.Dir(name)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".pending-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = write(f)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), name); err != nil {
		return err
	}
	return model.SyncDir(dir)
}
