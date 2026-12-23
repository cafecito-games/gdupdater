// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build linux || darwin

package deploy

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/cafecito-games/gdupdater/internal/bundle"
	"github.com/cafecito-games/gdupdater/internal/model"
)

const temporaryPrefix = ".gdupdater-"

func checkEntry(root *os.Root, obj object) error {
	st, err := root.Lstat(obj.name)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() != obj.length {
		return errors.New("invalid object type or length")
	}
	return nil
}

func checkObject(ctx context.Context, root *os.Root, obj object, out io.Writer) error {
	if err := checkEntry(root, obj); err != nil {
		return err
	}
	f, err := root.Open(obj.name)
	if err != nil {
		return err
	}
	defer f.Close()
	sum := sha256.New()
	// A payload can be gigabytes long. Stop between reads when interrupted.
	n, err := io.Copy(io.MultiWriter(sum, out), bundle.ContextReader(ctx, io.LimitReader(f, obj.length+1)))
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
			// The web server reads as another account, whatever umask the
			// deploying job happens to run under.
			if err := dst.Chmod(next, 0755); err != nil {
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

// sweep removes temporary files that an interrupted deployment left in dir.
// The caller holds the webroot lock, so none of them belongs to a live writer.
func sweep(dst *os.Root, dir string) error {
	info, err := dst.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) || (err == nil && !info.IsDir()) {
		return nil
	}
	if err != nil {
		return err
	}
	entries, err := fs.ReadDir(dst.FS(), dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasPrefix(entry.Name(), temporaryPrefix) {
			continue
		}
		if err := dst.Remove(path.Join(dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// put installs one object unless it is already present. deployed lists the
// objects of the release that the webroot currently serves.
func put(ctx context.Context, src, dst *os.Root, obj object, base string, deployed map[string]object) (bool, error) {
	dir := path.Dir(obj.name)
	if err := ensureParents(dst, dir); err != nil {
		return false, err
	}
	if obj.name != timestamp {
		var err error
		if deployed[obj.name] == obj {
			// The deployment that committed the live timestamp hashed this
			// object, or accepted it the same way, before it switched. Hashing
			// every retained payload again on each renewal would only detect
			// later damage to the webroot, which players reject by themselves
			// using the signed digest. A missing file is still restored and a
			// wrong length still refused.
			err = checkEntry(dst, obj)
		} else {
			err = checkObject(ctx, dst, obj, io.Discard)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	tmp := path.Join(dir, temporaryPrefix+rand.Text())
	f, err := dst.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return false, err
	}
	defer dst.Remove(tmp)
	// Publish with fixed permissions instead of whatever the umask left.
	if err := errors.Join(f.Chmod(0644), checkObject(ctx, src, obj, f), f.Sync(), f.Close()); err != nil {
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
