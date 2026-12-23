// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// These cases prepare and extract a package for the host target with a
// Linux fixture, so they apply to the Linux build only.

//go:build linux && amd64

package bundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cafecito-games/gdupdater/internal/model"
	"github.com/cafecito-games/gdupdater/internal/testkit"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func compressed(t *testing.T, entries ...tar.Header) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for _, entry := range entries {
		must(t, w.WriteHeader(&entry))
	}
	must(t, w.Close())
	must(t, z.Close())
	return b.Bytes()
}

func TestArchiveRejectsInvalidEntries(t *testing.T) {
	dir := t.TempDir()
	sentinel := filepath.Join(dir, "safe")
	must(t, os.WriteFile(sentinel, []byte("untouched"), 0600))
	file := tar.Header{Name: "first", Typeflag: tar.TypeReg, Mode: 0644}
	for label, h := range map[string]tar.Header{
		"duplicate": file,
		"traversal": {Name: "../safe"},
		"absolute":  {Name: sentinel},
		"device":    {Name: "block", Typeflag: tar.TypeBlock},
		"symlink":   {Name: "link", Typeflag: tar.TypeSymlink, Linkname: "../safe"},
		"hardlink":  {Name: "alias", Typeflag: tar.TypeLink, Linkname: "first"},
		"modifiers": {Name: "setuid", Mode: 04755},
		"dir-alias": {Name: "a/../first"},
		"unc":       {Name: `\\share\file`},
		"drive":     {Name: "C:/file"},
		"stream":    {Name: "file:stream"},
		"overlong":  {Name: strings.Repeat("x", 256)},
	} {
		t.Run(label, func(t *testing.T) {
			dest, err := os.MkdirTemp(dir, "extract")
			must(t, err)
			data := compressed(t, file, h)
			if err := unpack(bytes.NewReader(data), dest, "orchard"); err == nil {
				t.Fatal("invalid archive entry accepted")
			}
			value, err := os.ReadFile(sentinel)
			must(t, err)
			if string(value) != "untouched" {
				t.Fatal("modified sentinel")
			}
		})
	}
}

func TestArchiveRequiresCompleteSingleStream(t *testing.T) {
	archive := compressed(t, tar.Header{Name: "resource"})
	must(t, unpack(bytes.NewReader(archive), t.TempDir(), "orchard"))
	corrupt := bytes.Clone(archive)
	corrupt[len(corrupt)-8] ^= 1
	for _, bad := range [][]byte{corrupt, archive[:len(archive)-2], append(bytes.Clone(archive), archive...)} {
		if err := unpack(bytes.NewReader(bad), t.TempDir(), "orchard"); err == nil {
			t.Fatal("corrupt or trailing data accepted")
		}
	}
}

func TestExpansionLimits(t *testing.T) {
	var b budget
	must(t, b.add("one", maxFile))
	must(t, b.add("two", maxFile))
	if b.add("more", 1) == nil {
		t.Fatal("total expansion limit")
	}
	b = budget{}
	if b.add("oversize", maxFile+1) == nil {
		t.Fatal("entry expansion limit")
	}
	b = budget{entries: maxEntries}
	if b.add("extra", 0) == nil {
		t.Fatal("entry count limit")
	}
}

func release() model.Release {
	return model.Release{
		Schema: 1, GameID: "org.example.orchard", Channel: "stable", Target: model.Target,
		Build: 42, Version: "0.6.0", Feed: "https://example.org/", Entrypoint: "orchard", BootstrapProtocol: 1,
	}
}

func TestExtractionOwnsOnlyFreshOutput(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "input")
	must(t, os.WriteFile(archive, compressed(t, tar.Header{Name: "partial"}), 0600))
	dest := filepath.Join(dir, "build")
	if err := Extract(archive, dest, release()); err == nil {
		t.Fatal("accepted incomplete tree")
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("left partial directory")
	}
	must(t, os.Mkdir(dest, 0700))
	if err := Extract(archive, dest, release()); !errors.Is(err, os.ErrExist) {
		t.Fatalf("did not reject existing directory: %v", err)
	}
	link := filepath.Join(dir, "link")
	must(t, os.Symlink(dest, link))
	if err := Extract(archive, filepath.Join(link, "subdir"), release()); err == nil {
		t.Fatal("accepted linked output parent")
	}
	entries, err := os.ReadDir(dest)
	must(t, err)
	if len(entries) != 0 {
		t.Fatal("changed existing directory")
	}
}

func TestRevalidateBeforeExtraction(t *testing.T) {
	dir := t.TempDir()
	filename, dest := filepath.Join(dir, "candidate"), filepath.Join(dir, "staged")
	body := compressed(t, tar.Header{Name: "incomplete"})
	sum := sha256.Sum256(body)
	digest := hex.EncodeToString(sum[:])
	size := int64(len(body))
	for _, tc := range []struct {
		name         string
		body         []byte
		size         int64
		digest, want string
	}{
		{"truncated", body[:len(body)-1], size, digest, "untrusted"},
		{"wrong size", body, size - 1, digest, "untrusted"},
		{"changed target", body, size, strings.Repeat("0", 64), "untrusted"},
		{"signed but missing identity", body, size, digest, "invalid_package"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			must(t, os.WriteFile(filename, tc.body, 0600))
			err := ExtractVerified(t.Context(), filename, dest, release(), tc.size, tc.digest)
			if model.Code(err) != tc.want {
				t.Fatalf("got %v, want %s", err, tc.want)
			}
			if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("rejected package left staged output")
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := ExtractVerified(ctx, filename, dest, release(), size, digest); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestPrepareRejectsDirtyExportAndInvalidOptions(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, stamp)
	must(t, model.Write(p, map[string]string{"target": model.Target, "preset": "Linux", "version": "old"}))
	must(t, os.WriteFile(filepath.Join(dir, "orchard"), testkit.LinuxExecutable(), 0755))
	if err := checkExport(dir, release()); err == nil {
		t.Fatal("accepted outdated addon")
	}
	must(t, model.Write(p, map[string]string{"target": model.Target, "preset": "Linux", "version": model.Version}))
	must(t, checkExport(dir, release()))
	for _, path := range []string{"release.json", agent, "root.json", "gdupdater"} {
		file := filepath.Join(dir, path)
		must(t, os.WriteFile(file, []byte("conflict"), 0644))
		if err := checkExport(dir, release()); err == nil {
			t.Fatalf("accepted reserved export member %q", path)
		}
		must(t, os.Remove(file))
	}
	must(t, os.Link(p, filepath.Join(dir, "hardlink")))
	if err := checkExport(dir, release()); err == nil {
		t.Fatal("accepted linked export file")
	}
	for _, output := range []string{dir, filepath.Join(dir, "out", "new"), t.TempDir()} {
		if err := checkDestination(dir, output); err == nil {
			t.Fatalf("accepted output %q", output)
		}
	}
}
