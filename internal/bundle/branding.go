// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bundle

import (
	"bytes"
	"debug/pe"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/cafecito-games/gdupdater/internal/model"
	"github.com/tc-hib/winres"
)

// ELF executables have no portable icon resource. File managers that support
// the ROX directory icon convention can discover this PNG after a move.
const dirIcon = ".DirIcon"

func loadIcon(path string) (image.Image, error) {
	if path == "" {
		return nil, nil
	}
	if err := checkFile(path, 16<<20); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	// Bound pixel allocation before inflating an otherwise tiny input.
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != cfg.Height || cfg.Width > 1024 {
		return nil, errors.New("expected a square PNG at most 1024 pixels per side")
	}
	reader := bytes.NewReader(data)
	icon, err := png.Decode(reader)
	if err != nil {
		return nil, err
	}
	if reader.Len() != 0 {
		return nil, errors.New("unexpected data after icon PNG")
	}
	return icon, nil
}

func installLauncher(src, dir, name, target string, icon image.Image) error {
	dest := filepath.Join(dir, binaryName(name, target))
	if icon == nil {
		return copyFile(src, dest, 0755)
	}
	if target == model.Windows {
		return createFile(dest, 0755, func(w io.Writer) error {
			return writeWindowsLauncher(w, src, icon)
		})
	}
	if err := createFile(filepath.Join(dir, dirIcon), 0644, func(w io.Writer) error {
		return png.Encode(w, icon)
	}); err != nil {
		return err
	}
	return copyFile(src, dest, 0755)
}

// Only the toolchain's unsigned boot stub may receive new PE resources.
// Never rewrite game binaries, previously signed launchers or appended data.
func writeWindowsLauncher(w io.Writer, launcher string, img image.Image) error {
	f, err := os.Open(launcher)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	exe, err := pe.NewFile(f)
	if err != nil {
		return err
	}
	header, ok := exe.OptionalHeader.(*pe.OptionalHeader64)
	if !ok || header.SectionAlignment == 0 || header.FileAlignment == 0 {
		return errors.New("invalid Windows launcher headers")
	}
	if header.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_SECURITY] != (pe.DataDirectory{}) {
		return fmt.Errorf("sign the branded launcher after prepare: %w", winres.ErrSignedPE)
	}
	var end int64
	for _, section := range exe.Sections {
		end = max(end, int64(section.Offset)+int64(section.Size))
	}
	if end != info.Size() {
		return errors.New("cannot brand a launcher containing appended data")
	}
	resources, err := winres.LoadFromEXE(f)
	if err != nil && !errors.Is(err, winres.ErrNoResources) {
		return err
	}
	var branded bool
	resources.Walk(func(kind, _ winres.Identifier, _ uint16, _ []byte) bool {
		branded = kind == winres.RT_ICON || kind == winres.RT_GROUP_ICON
		return !branded
	})
	if branded {
		return errors.New("use an unbranded GDUpdater launcher to add an icon")
	}
	icon, err := winres.NewIconFromResizedImage(img, nil)
	if err != nil {
		return err
	}
	if err := resources.SetIcon(winres.ID(1), icon); err != nil {
		return err
	}
	return resources.WriteToEXE(w, f)
}

func launcherContents(dir, target string) error {
	count := 2 // launcher and game/
	if target == model.Linux {
		path := filepath.Join(dir, dirIcon)
		if _, err := os.Lstat(path); err == nil {
			if _, err := loadIcon(path); err != nil {
				return fmt.Errorf("invalid %s: %w", dirIcon, err)
			}
			count++
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return contents(dir, count)
}
