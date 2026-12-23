// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bundle

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cafecito-games/gdupdater/internal/model"
	"github.com/tc-hib/winres"
)

func iconPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{14, 95, 71, 255}), image.Point{}, draw.Src)
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestLauncherIcon(t *testing.T) {
	dir := t.TempDir()
	o := Options{
		Config: filepath.Join(dir, "game.toml"), Target: model.Linux, Channel: "stable",
		Build: 41, Version: "0.6.0", Input: t.TempDir(), Output: filepath.Join(dir, "prepared"), DryRun: true,
	}
	if err := os.WriteFile(o.Config, []byte(`game_id = "org.example.orchard"
name = "Orchard"
icon = "game art.png"
[channels.stable]
feed = "https://example.org/"
[targets.linux-x86_64]
entrypoint = "orchard.x86_64"
`), 0600); err != nil {
		t.Fatal(err)
	}
	p, _, err := config(o)
	if err != nil || p.Icon != filepath.Join(dir, "game art.png") {
		t.Fatalf("relative icon path: %q, %v", p.Icon, err)
	}
	for _, input := range [][]byte{
		[]byte("not a PNG"), iconPNG(t, 16, 32), iconPNG(t, 1025, 1025),
		append(iconPNG(t, 64, 64), 1),
	} {
		if err := os.WriteFile(p.Icon, input, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Prepare(o); err == nil || !strings.Contains(err.Error(), "invalid launcher icon") {
			t.Fatalf("invalid icon in preview: %v", err)
		}
	}
	if _, err := os.Stat(o.Output); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview wrote output: %v", err)
	}
	if err := os.WriteFile(p.Icon, iconPNG(t, 64, 64), 0600); err != nil {
		t.Fatal(err)
	}
	img, err := loadIcon(p.Icon)
	if err != nil {
		t.Fatal(err)
	}
	// The only visible launch target is the original ELF, renamed.
	outer := t.TempDir()
	if err := os.Mkdir(filepath.Join(outer, "game"), 0755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "boot")
	if err := os.WriteFile(src, []byte("unchanged launcher"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := installLauncher(src, outer, p.Name, model.Linux, img); err != nil {
		t.Fatal(err)
	}
	if err := launcherContents(outer, model.Linux); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(outer, p.Name)); err != nil || string(got) != "unchanged launcher" {
		t.Fatal("Linux launcher changed")
	}
	if got, err := os.ReadFile(filepath.Join(outer, dirIcon)); err != nil || !bytes.Equal(got, iconPNG(t, 64, 64)) {
		t.Fatal("directory icon missing or changed")
	}
	if err := launcherContents(outer, model.Windows); err == nil {
		t.Fatal("accepted unexpected Linux icon in Windows layout")
	}
	if err := os.WriteFile(filepath.Join(outer, dirIcon), []byte("invalid"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := launcherContents(outer, model.Linux); err == nil {
		t.Fatal("packaging accepted an invalid .DirIcon")
	}
}

func TestWindowsLauncherIcon(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "boot.exe")
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w -H=windowsgui", "-o", src, "../../cmd/gdupdater-boot")
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build GUI launcher: %v\n%s", err, out)
	}
	original, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(iconPNG(t, 64, 64)))
	if err != nil {
		t.Fatal(err)
	}
	// Exercise both a fresh PE and one containing an unrelated resource.
	var old winres.ResourceSet
	data := []byte("original resource")
	if err := old.Set(winres.RT_RCDATA, winres.ID(9), 0, data); err != nil {
		t.Fatal(err)
	}
	var prior bytes.Buffer
	if err := old.WriteToEXE(&prior, bytes.NewReader(original)); err != nil {
		t.Fatal(err)
	}
	for _, input := range [][]byte{original, prior.Bytes()} {
		if err := os.WriteFile(src, input, 0755); err != nil {
			t.Fatal(err)
		}
		dest := t.TempDir()
		if err := installLauncher(src, dest, "Orchard", model.Windows, img); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(src); err != nil || !bytes.Equal(input, got) {
			t.Fatal("modified source launcher")
		}
		output := filepath.Join(dest, "Orchard.exe")
		out, err := os.ReadFile(output)
		if err != nil || !guiPE(bytes.NewReader(out)) {
			t.Fatal("missing or invalid GUI launcher")
		}
		res, err := winres.LoadFromEXE(bytes.NewReader(out))
		if err != nil {
			t.Fatal(err)
		}
		if len(input) == prior.Len() && !bytes.Equal(res.Get(winres.RT_RCDATA, winres.ID(9), 0), data) {
			t.Fatal("unrelated resources lost")
		}
		if _, err := res.GetIcon(winres.ID(1)); err != nil {
			t.Fatal(err)
		}
		large, err := png.Decode(bytes.NewReader(res.Get(winres.RT_ICON, winres.ID(1), 0)))
		if err != nil || large.Bounds().Dx() != 256 || color.RGBAModel.Convert(large.At(100, 100)) != img.At(0, 0) {
			t.Fatalf("wrong embedded icon: %v", err)
		}
		if err := writeWindowsLauncher(io.Discard, output, img); err == nil {
			t.Fatal("would overwrite an existing launcher icon")
		}
	}
	// A nonempty PE certificate table must stop branding before any write.
	modified := bytes.Clone(original)
	security := binary.LittleEndian.Uint32(modified[60:]) + 4 + 20 + 112 + pe.IMAGE_DIRECTORY_ENTRY_SECURITY*8
	binary.LittleEndian.PutUint32(modified[security:], uint32(len(modified)))
	if err := os.WriteFile(src, modified, 0755); err != nil {
		t.Fatal(err)
	}
	if err := writeWindowsLauncher(io.Discard, src, img); !errors.Is(err, winres.ErrSignedPE) {
		t.Fatalf("certificate table not respected: %v", err)
	}
	if err := os.WriteFile(src, append(original, 1), 0755); err != nil {
		t.Fatal(err)
	}
	if err := writeWindowsLauncher(io.Discard, src, img); err == nil {
		t.Fatal("would discard an overlay")
	}
}
