// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Command packaging builds the versioned development or release artifacts.
package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/cafecito-games/gdupdater/internal/model"
)

const addon = "addons/gdupdater"
const toolsLock = "tests/tools.lock"

var prefix = "gdupdater-" + model.Version + "-"

func main() {
	if err := build(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func build() error {
	if err := checkPackager(); err != nil {
		return err
	}
	if err := os.MkdirAll("dist", 0755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("dist", ".assembly-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	tree := filepath.Join(tmp, "manual")
	out, err := filepath.Abs(filepath.Join(tmp, "output"))
	if err != nil {
		return err
	}
	if err := os.Mkdir(out, 0755); err != nil {
		return err
	}
	// Stage only tracked file types, ignoring local installations in bin/.
	for _, pattern := range []string{"*.gd", "*.gd.uid", "editor/*.gd", "editor/*.gd.uid", "plugin.cfg", "gdupdater", "gdupdater.cmd"} {
		items, err := filepath.Glob(filepath.Join(addon, pattern))
		if err != nil || len(items) == 0 {
			return fmt.Errorf("missing addon files for %s", pattern)
		}
		for _, item := range items {
			if err := copyFile(item, filepath.Join(tree, item)); err != nil {
				return err
			}
		}
	}
	if err := copyFile("LICENSE", filepath.Join(tree, addon, "LICENSE")); err != nil {
		return err
	}
	config, err := os.ReadFile(filepath.Join(tree, addon, "plugin.cfg"))
	if err != nil || !strings.Contains(string(config), `version="`+model.Version+`"`) {
		return fmt.Errorf("plugin version must match %s", model.Version)
	}
	for _, target := range []struct{ id, system, arch, ext string }{
		{model.Linux, "linux", "amd64", ""}, {model.Windows, "windows", "amd64", ".exe"}, {model.MacOS, "darwin", "arm64", ""},
	} {
		dir := filepath.Join(tree, addon, "bin", target.id)
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		if target.id == model.Linux {
			const lib = "gdupdater-native.so"
			if err := copyFile(filepath.Join("out", "bin", lib), filepath.Join(dir, lib)); err != nil {
				return err
			}
			if err := copyFile("godot-cpp/LICENSE.md", filepath.Join(dir, "godot-cpp-LICENSE.md")); err != nil {
				return err
			}
		}
		for _, name := range []string{"gdupdater", "gdupdater-agent", "gdupdater-boot"} {
			if target.id == model.MacOS && name == "gdupdater-boot" {
				continue
			}
			flags := "-s -w"
			if target.id == model.Windows && name != "gdupdater" {
				flags += " -H=windowsgui"
			}
			path := filepath.Join(dir, name+target.ext)
			cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags="+flags, "-o", path, "./cmd/"+name)
			cmd.Env = append(os.Environ(), "GOOS="+target.system, "GOARCH="+target.arch, "CGO_ENABLED=0")
			cmd.Stderr = os.Stderr
			if err := cmd.Run(); err != nil {
				return err
			}
			if name == "gdupdater" {
				if err := copyFile(path, filepath.Join(out, prefix+target.id+target.ext)); err != nil {
					return err
				}
			}
		}
		data := fmt.Sprintf("{\"target\":%q,\"version\":%q}\n", target.id, model.Version)
		if err := os.WriteFile(filepath.Join(dir, "runtime.json"), []byte(data), 0644); err != nil {
			return err
		}
	}
	if err := manualZip(tree, filepath.Join(out, prefix+"manual.zip")); err != nil {
		return err
	}
	if err := copyFile("packaging/gpm-package.toml", filepath.Join(tree, "gpm-package.toml")); err != nil {
		return err
	}
	cmd := exec.Command("gpm", "package", "--dir", tree, "--out", out, "--version", model.Version)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	for _, name := range []string{"gpm-index.toml", prefix + "core.zip", prefix + "linux.x86_64.zip", prefix + "windows.x86_64.zip", prefix + "macos.arm64.zip"} {
		if info, err := os.Stat(filepath.Join(out, name)); err != nil || info.Size() == 0 {
			return fmt.Errorf("missing gpm output %s", name)
		}
	}
	if err := checksums(out); err != nil {
		return err
	}
	// Never mix a new build with old assets in the destination.
	dest := filepath.Join("dist", model.Version)
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		return fmt.Errorf("move the existing %s out of the way first", dest)
	}
	return os.Rename(out, dest)
}

// checkPackager rejects any gpm on PATH other than the pinned release, whose
// slice layout and index format the distribution tests expect.
func checkPackager() error {
	lock, err := os.ReadFile(toolsLock)
	if err != nil {
		return err
	}
	pinned := pinnedVersion(string(lock), "GPM_VERSION")
	if pinned == "" {
		return fmt.Errorf("%s does not pin GPM_VERSION", toolsLock)
	}
	output, err := exec.Command("gpm", "--version").Output()
	if err != nil {
		return fmt.Errorf("cannot run gpm --version, install gpm %s: %w", pinned, err)
	}
	if found := strings.TrimSpace(string(output)); found != "gpm version "+pinned {
		return fmt.Errorf("packaging requires gpm %s, but gpm --version reports %q", pinned, found)
	}
	return nil
}

// pinnedVersion returns the value of a KEY=VALUE line in the tool lock file.
func pinnedVersion(lock, key string) string {
	for line := range strings.Lines(lock) {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), key+"="); ok {
			return value
		}
	}
	return ""
}

func copyFile(src, dest string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("expected a regular file at %s", src)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}
	// A freshly written working copy may use LF until Git applies the
	// checkout rules. Always ship the same Windows wrapper bytes.
	if filepath.Ext(src) == ".cmd" {
		data = bytes.ReplaceAll(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))
	}
	return os.WriteFile(dest, data, info.Mode().Perm())
}

// manualZip writes sorted entries with fixed timestamps and portable permissions.
func manualZip(dir, dest string) error {
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	w := zip.NewWriter(f)
	err = fs.WalkDir(os.DirFS(dir), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		h := zip.FileHeader{Name: name, Method: zip.Deflate}
		if info.Mode()&0111 != 0 {
			h.SetMode(0755)
		} else {
			h.SetMode(0644)
		}
		entry, err := w.CreateHeader(&h)
		if err != nil {
			return err
		}
		source, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		defer source.Close()
		_, err = io.Copy(entry, source)
		return err
	})
	if err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return f.Sync()
}

func checksums(dir string) error {
	names, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var sums strings.Builder
	for _, d := range names {
		data, err := os.ReadFile(filepath.Join(dir, d.Name()))
		if err != nil {
			return err
		}
		fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(data), d.Name())
	}
	return os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(sums.String()), 0644)
}
