// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build linux || darwin

package deploy

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"strings"

	"github.com/cafecito-games/gdupdater/internal/model"
)

func checkObject(root *os.Root, obj object, out io.Writer) error {
	st, err := root.Lstat(obj.name)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() != obj.length {
		return errors.New("invalid object type or length")
	}
	f, err := root.Open(obj.name)
	if err != nil {
		return err
	}
	defer f.Close()
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(sum, out), io.LimitReader(f, obj.length+1))
	if err != nil {
		return err
	}
	if n != obj.length || hex.EncodeToString(sum.Sum(nil)) != obj.hash {
		return errors.New("object digest mismatch")
	}
	return nil
}

func ensureParents(dst *os.Root, dir string) error {
	current := "."
	for component := range strings.SplitSeq(dir, "/") {
		next := path.Join(current, component)
		st, err := dst.Lstat(next)
		if errors.Is(err, os.ErrNotExist) {
			if err := dst.Mkdir(next, 0755); err != nil {
				return err
			}
			if err := model.SyncDir(path.Join(dst.Name(), current)); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else if !st.IsDir() {
			return errors.New("linked or invalid directory at destination")
		}
		current = next
	}
	return nil
}

func put(src, dst *os.Root, obj object, base string) (bool, error) {
	dir := path.Dir(obj.name)
	if err := ensureParents(dst, dir); err != nil {
		return false, err
	}
	if obj.name != timestamp {
		err := checkObject(dst, obj, io.Discard)
		if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	tmp := path.Join(dir, ".gdupdater-"+rand.Text())
	f, err := dst.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return false, err
	}
	defer dst.Remove(tmp)
	if err := errors.Join(checkObject(src, obj, f), f.Sync(), f.Close()); err != nil {
		return false, err
	}
	if obj.name == timestamp {
		// Every writer must take the same directory lease. Check again
		// immediately before the only replaceable object is switched.
		now, err := current(dst)
		if err != nil {
			return false, err
		}
		if now != base {
			return false, errors.New("concurrent timestamp change")
		}
		err = dst.Rename(tmp, obj.name)
	} else {
		// Hard-link creation atomically publishes a completed local file
		// only if the immutable object name does not already exist.
		err = dst.Link(tmp, obj.name)
	}
	if err != nil {
		return false, err
	}
	return true, model.SyncDir(path.Join(dst.Name(), dir))
}
