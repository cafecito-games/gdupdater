// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bundle

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// appIndex describes the exact paths in one application. Check for aliases
// before using any name, including on case-sensitive publishing machines.
type appIndex struct {
	app       string
	canonical map[string]bool
	members   map[string]fs.FileMode
	links     map[string]string
}

func (idx *appIndex) add(name string, mode fs.FileMode, target string) error {
	if !validPath(name) || !mode.IsDir() && developerFile(name) {
		return fmt.Errorf("invalid application member %q", name)
	}
	if idx.app == "" {
		if !mode.IsDir() || !strings.HasSuffix(name, ".app") || name == ".app" || strings.Contains(name, "/") {
			return errors.New("expected one top-level .app directory")
		}
		idx.app = name
		idx.canonical = make(map[string]bool)
		idx.members = make(map[string]fs.FileMode)
		idx.links = make(map[string]string)
	} else if !idx.members[path.Dir(name)].IsDir() || (name != idx.app+"/Contents" && !strings.HasPrefix(name, idx.app+"/Contents/")) {
		return fmt.Errorf("missing or unsafe application parent for %q", name)
	}
	key := norm.NFD.String(cases.Fold().String(name))
	if idx.canonical[key] {
		return fmt.Errorf("duplicate macOS path %q", name)
	}
	idx.canonical[key] = true
	idx.members[name] = mode
	if mode.Type() == fs.ModeSymlink {
		// Versioned frameworks normally use Versions/Current -> A and
		// Resources -> Versions/Current/Resources. Neither needs "..".
		if !strings.HasPrefix(name, idx.app+"/Contents/Frameworks/") ||
			!strings.Contains(name, ".framework/") || !validPath(target) {
			return fmt.Errorf("invalid framework link at %q", name)
		}
		idx.links[name] = target
	}
	return nil
}

// Validate every component against the archive index. Do not follow a link
// on disk, or write a directory or file through one. Only create links
// after the complete regular tree has been written.
func (idx *appIndex) finish(dest *os.Root) error {
	if idx.app == "" {
		return errors.New("missing application bundle")
	}
	for name, target := range idx.links {
		dir := path.Dir(name)
		suffix := target
		hops := 0
		for suffix != "" {
			part, rest, _ := strings.Cut(suffix, "/")
			suffix = rest
			next := path.Join(dir, part)
			mode, ok := idx.members[next]
			if !ok || len(next) > maxPath {
				return fmt.Errorf("broken framework link at %q", name)
			}
			if mode.Type() == fs.ModeSymlink {
				hops++
				if hops > 40 {
					return fmt.Errorf("cyclic or excessive framework link at %q", name)
				}
				suffix = path.Join(idx.links[next], rest)
				continue
			}
			if rest != "" && !mode.IsDir() {
				return errors.New("framework link uses non-directory parent")
			}
			dir = next
		}
	}
	if dest != nil {
		for name, target := range idx.links {
			if err := dest.Symlink(target, name); err != nil {
				return err
			}
		}
	}
	return nil
}

func walkMac(root *os.Root, skipStamp bool, visit func(string, fs.FileInfo) error) (*appIndex, error) {
	idx := new(appIndex)
	err := walkFiles(root, true, func(name string, info fs.FileInfo) error {
		if skipStamp && name == stamp {
			return nil
		}
		if skipStamp || visit != nil {
			if err := checkMacSource(filepath.Join(root.Name(), name)); err != nil {
				return err
			}
		}
		var link string
		if info.Mode().Type() == fs.ModeSymlink {
			var err error
			link, err = root.Readlink(name)
			if err != nil {
				return err
			}
		}
		if err := idx.add(name, info.Mode(), link); err != nil {
			return err
		}
		if visit != nil {
			return visit(name, info)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return idx, idx.finish(nil)
}
