// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bundle

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/cafecito-games/gdupdater/internal/model"
	"github.com/pelletier/go-toml/v2"
)

// Options identifies one fresh export, its publisher-supplied trust anchor,
// configuration and destination. DryRun validates without creating output.
type Options struct {
	Config, Target, Channel, Version, Root, Input, Output string
	Build                                                 int
	DryRun                                                bool
}

const (
	nativeLibrary   = "gdupdater-native.so"
	nativeExtension = "gdupdater-native.gdextension"
)

// Keep the manifest out of the editor's addon scan. Only prepared games load it.
//
//go:embed gdupdater-native.gdextension
var nativeConfig []byte

type project struct {
	GameID   string `toml:"game_id"`
	Name     string `toml:"name"`
	Icon     string `toml:"icon"`
	Channels map[string]struct {
		Feed string `toml:"feed"`
	} `toml:"channels"`
	Targets map[string]struct {
		Entrypoint string `toml:"entrypoint"`
		Publisher  string `toml:"publisher"`
	} `toml:"targets"`
}

func config(o Options) (project, model.Release, error) {
	var p project
	data, err := readFile(o.Config, 64<<10)
	if err != nil {
		return project{}, model.Release{}, err
	}
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&p); err != nil {
		return project{}, model.Release{}, err
	}
	// A missing table would otherwise surface as an unrelated complaint
	// about the empty feed or entry point it leaves behind.
	if _, ok := p.Channels[o.Channel]; !ok {
		return project{}, model.Release{}, fmt.Errorf("no [channels.%s] table in %s", o.Channel, o.Config)
	}
	if _, ok := p.Targets[o.Target]; !ok {
		return project{}, model.Release{}, fmt.Errorf("no [targets.%s] table in %s", o.Target, o.Config)
	}
	if !validPath(p.Name) || strings.Contains(p.Name, "/") || p.Name == "game" || strings.HasPrefix(p.Name, ".") {
		return project{}, model.Release{}, errors.New("invalid public game name")
	}
	// Packaging recognises a macOS application by this suffix.
	if o.Target != model.MacOS && strings.HasSuffix(p.Name, ".app") {
		return project{}, model.Release{}, fmt.Errorf("game name %q must not end in .app for %s", p.Name, o.Target)
	}
	if o.Target == model.Windows && (!windowsPath(p.Name) || !windowsPath(binaryName(p.Name, o.Target)) || !windowsPath(p.Targets[o.Target].Entrypoint)) {
		return project{}, model.Release{}, errors.New("invalid Windows game or entry point name")
	}
	if p.Icon != "" && !filepath.IsAbs(p.Icon) {
		p.Icon = filepath.Join(filepath.Dir(o.Config), p.Icon)
	}
	release := model.Release{
		Schema: 1, BootstrapProtocol: 1, GameID: p.GameID,
		Channel: o.Channel, Target: o.Target, Version: o.Version, Build: o.Build,
		Entrypoint: p.Targets[o.Target].Entrypoint, Feed: p.Channels[o.Channel].Feed,
		Publisher: p.Targets[o.Target].Publisher,
	}
	if o.Target == model.MacOS && release.Entrypoint == "" {
		release.Entrypoint, err = macEntry(filepath.Join(o.Input, p.Name+".app"), release.GameID)
		if err != nil {
			return project{}, model.Release{}, err
		}
	}
	return p, release, release.Validate()
}

func checkExport(dir string, release model.Release) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	names := windowsNames{}
	err = walk(root, func(name string, info fs.FileInfo) error {
		if release.Target == model.Windows {
			if err := names.add(name); err != nil {
				return err
			}
		}
		if name == stamp {
			return nil
		}
		switch strings.ToLower(name) {
		case "root.json", "release.json", agent, agent + ".exe", nativeLibrary, nativeExtension,
			"gdupdater-lease.so", "gdupdater-lease.gdextension":
			return fmt.Errorf("reserved export name %q", name)
		}
		if !info.IsDir() && developerFile(name) {
			return fmt.Errorf("remove developer file %q from the export", name)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := checkStamp(dir, release.Target); err != nil {
		return err
	}
	return executable(filepath.Join(dir, release.Entrypoint), release.Target, "")
}

func checkStamp(dir, target string) error {
	var s struct{ Version, Target, Preset string }
	if err := readJSON(filepath.Join(dir, stamp), &s); err != nil {
		return fmt.Errorf("read direct export stamp: %w", err)
	}
	if s.Version != model.Version || s.Target != target || s.Preset == "" {
		return fmt.Errorf("expected a direct %s export with addon %s", target, model.Version)
	}
	return nil
}

// Check only the publisher's installed tools. Files in a game, archive or
// download must never be run for this purpose.
func companion(name, target string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(self)
	if target != model.Target {
		dir = filepath.Join(dir, "..", target)
	}
	path := filepath.Join(dir, binaryName(name, target))
	if err := executable(path, target, ""); err != nil {
		return "", err
	}
	var report struct{ Version, Target string }
	if target != model.Target {
		if err := readJSON(filepath.Join(dir, "runtime.json"), &report); err != nil || report.Version != model.Version || report.Target != target {
			return "", fmt.Errorf("reinstall the %s runtime for GDUpdater %s", target, model.Version)
		}
		return path, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version", "--json").Output()
	if err != nil || json.Unmarshal(out, &report) != nil || report.Version != model.Version || report.Target != model.Target {
		return "", fmt.Errorf("reinstall %s %s for %s alongside the CLI", name, model.Version, model.Target)
	}
	return path, nil
}

// Prepare copies an opted-in export into a fresh first-install tree. It
// leaves the original export unchanged and treats the PCK as an opaque file.
func Prepare(o Options) (model.Release, error) {
	p, release, err := config(o)
	if err != nil {
		return release, err
	}
	if err := checkDestination(o.Input, o.Output); err != nil {
		return release, err
	}
	if release.Target == model.MacOS {
		return release, prepareMac(o, p.Name, release)
	}
	icon, err := loadIcon(p.Icon)
	if err != nil {
		return release, fmt.Errorf("invalid launcher icon: %w", err)
	}
	if err := checkExport(o.Input, release); err != nil {
		return release, err
	}
	root, err := readRoot(o.Root)
	if err != nil {
		return release, err
	}
	launcher, err := companion(boot, release.Target)
	if err != nil {
		return release, err
	}
	helper, err := companion(agent, release.Target)
	if err != nil {
		return release, err
	}
	var library string
	if release.Target == model.Linux {
		library = filepath.Join(filepath.Dir(helper), nativeLibrary)
		if err := checkNativeLibrary(library); err != nil {
			return release, err
		}
	}
	if o.DryRun {
		if icon != nil && release.Target == model.Windows {
			return release, writeWindowsLauncher(io.Discard, launcher, icon)
		}
		return release, nil
	}
	return release, stage(o.Output, func(tmp string) error {
		dir := filepath.Join(tmp, p.Name)
		game := filepath.Join(dir, "game")
		build := filepath.Join(game, "versions", strconv.Itoa(release.Build))
		if err := os.MkdirAll(build, 0755); err != nil {
			return err
		}
		if err := os.Mkdir(filepath.Join(game, "state"), 0700); err != nil {
			return err
		}
		if err := installLauncher(launcher, dir, p.Name, release.Target, icon); err != nil {
			return err
		}
		if err := copyFile(helper, filepath.Join(build, binaryName(agent, release.Target)), 0755); err != nil {
			return err
		}
		if release.Target == model.Linux {
			if err := copyFile(library, filepath.Join(build, nativeLibrary), 0644); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(build, nativeExtension), nativeConfig, 0644); err != nil {
				return err
			}
		}
		if err := os.WriteFile(filepath.Join(build, "root.json"), root, 0644); err != nil {
			return err
		}
		if err := model.Write(filepath.Join(build, "release.json"), release); err != nil {
			return err
		}
		if err := model.Write(filepath.Join(game, "current.json"), release.Selector()); err != nil {
			return err
		}
		src, err := os.OpenRoot(o.Input)
		if err != nil {
			return err
		}
		defer src.Close()
		return walk(src, func(path string, info fs.FileInfo) error {
			if path == stamp {
				return nil
			}
			dest := filepath.Join(build, path)
			if info.IsDir() {
				return os.Mkdir(dest, 0755)
			}
			return copyVisited(src, path, info, dest)
		})
	})
}

func copyFile(src, dest string, mode fs.FileMode) error {
	input, err := os.Open(src)
	if err != nil {
		return err
	}
	defer input.Close()
	return createFile(dest, mode, func(w io.Writer) error {
		_, err := io.Copy(w, input)
		return err
	})
}

// copyVisited copies a file that a walk of root has just validated. Opening
// it through the root, and comparing it with what the walk saw, keeps a file
// swapped for a link in the meantime from being read outside the export.
func copyVisited(root *os.Root, name string, visited fs.FileInfo, dest string) error {
	input, err := root.Open(name)
	if err != nil {
		return err
	}
	defer input.Close()
	opened, err := input.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(visited, opened) {
		return fmt.Errorf("%q changed while it was being copied", name)
	}
	return createFile(dest, visited.Mode().Perm(), func(w io.Writer) error {
		_, err := io.Copy(w, input)
		return err
	})
}

// linkOrCopy makes dest a second name for src where the file system allows
// it, which avoids duplicating a multi-gigabyte archive, and copies otherwise.
func linkOrCopy(src, dest string, mode fs.FileMode) error {
	if os.Link(src, dest) == nil {
		return nil
	}
	return copyFile(src, dest, mode)
}

func createFile(dest string, mode fs.FileMode, write func(io.Writer) error) error {
	output, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	return errors.Join(write(output), output.Close())
}

// Check all existing output ancestors before creating anything. Links are
// resolved first, so that an output reaching into the export through a
// symlink is recognised and staging never copies itself recursively.
func checkDestination(input, output string) error {
	if err := checkDir(input); err != nil {
		return err
	}
	src, err := os.Stat(input)
	if err != nil {
		return err
	}
	dest, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(dest); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("output must be a new directory: %q", dest)
	}
	parent, err := canonicalDirectory(filepath.Dir(dest))
	if err != nil {
		return err
	}
	return realParents(parent, src)
}

// canonicalDirectory resolves the links in the deepest existing ancestor of
// dir and appends the components that do not exist yet.
func canonicalDirectory(dir string) (string, error) {
	for existing := dir; ; existing = filepath.Dir(existing) {
		_, err := os.Lstat(existing)
		// A missing volume reports its own root as absent.
		if errors.Is(err, fs.ErrNotExist) && filepath.Dir(existing) != existing {
			continue
		}
		if err != nil {
			return "", err
		}
		resolved, err := filepath.EvalSymlinks(existing)
		if err != nil {
			return "", err
		}
		missing, err := filepath.Rel(existing, dir)
		if err != nil {
			return "", err
		}
		return filepath.Join(resolved, missing), nil
	}
}

// macOS supplies its temporary directories below /var or /tmp, which are
// links into /private on every installation.
func systemTemporaryLink(dir string, info os.FileInfo) bool {
	if runtime.GOOS != "darwin" || (dir != "/tmp" && dir != "/var") || !reparse(info) {
		return false
	}
	resolved, err := filepath.EvalSymlinks(dir)
	return err == nil && resolved == "/private"+dir
}

// realParents requires every existing directory from start up to the volume
// root to be a real directory, and none of them to be src.
func realParents(start string, src os.FileInfo) error {
	for dir := start; ; dir = filepath.Dir(dir) {
		root := filepath.Dir(dir) == dir
		info, err := os.Lstat(dir)
		// A missing drive or unreachable share reports its own root as
		// absent, and has no parent left to try.
		if errors.Is(err, fs.ErrNotExist) && !root {
			continue
		}
		if err != nil {
			return err
		}
		if systemTemporaryLink(dir, info) {
			continue
		}
		if src != nil && os.SameFile(info, src) {
			return errors.New("output must be outside the input")
		}
		if !info.IsDir() || reparse(info) {
			return fmt.Errorf("%q is a link or not a directory", dir)
		}
		if root {
			return nil
		}
	}
}

// stage builds the output in a sibling directory and renames it into place,
// so an interrupted run never leaves a partial output behind.
func stage(output string, write func(string) error) error {
	parent := filepath.Dir(filepath.Clean(output))
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".gdupdater-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := write(tmp); err != nil {
		return err
	}
	// Temporary directories are private to their creator. Whoever publishes
	// or deploys the result may be a different account.
	if err := os.Chmod(tmp, 0755); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Clean(output))
}
