// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package bundle constructs and inspects complete desktop game distributions.
package bundle

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	"github.com/cafecito-games/gdupdater/internal/model"
)

const (
	maxEntries  = 32768
	maxExpanded = 8 << 30
	maxFile     = 4 << 30
	maxPath     = 1024
)

type budget struct {
	entries int
	bytes   int64
}

func validPath(name string) bool {
	if !fs.ValidPath(name) || name == "." || len(name) > maxPath ||
		strings.ContainsAny(name, `\:`) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if len(part) > 255 {
			return false
		}
	}
	return true
}

func (b *budget) add(name string, size int64) error {
	if !validPath(name) {
		return fmt.Errorf("invalid package path %q", name)
	}
	b.entries++
	if b.entries > maxEntries || size < 0 || size > maxFile || size > maxExpanded-b.bytes {
		return errors.New("package exceeds entry or expansion limit")
	}
	b.bytes += size
	return nil
}

// walk visits regular files and directories in deterministic order. Both the
// publisher and extractor enforce the same limits on the game tree.
func walk(root *os.Root, visit func(string, fs.FileInfo) error) error {
	return walkFiles(root, false, visit)
}

func walkFiles(root *os.Root, allowLinks bool, visit func(string, fs.FileInfo) error) error {
	var limits budget
	return fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		link := allowLinks && info.Mode().Type() == fs.ModeSymlink
		if (!info.IsDir() && !info.Mode().IsRegular() && !link) || info.Mode()&(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky) != 0 {
			return fmt.Errorf("unsupported file type or mode for %q", name)
		}
		if err := checkLinks(root, name, info); err != nil {
			return err
		}
		var size int64
		if !info.IsDir() {
			size = info.Size()
		}
		if err := limits.add(name, size); err != nil {
			return err
		}
		return visit(name, info)
	})
}

// archive writes src as a package for release. An initial archive contains
// the whole first-install layout instead of a single version directory.
func archive(src, output string, release model.Release, initial bool) (string, int64, error) {
	root, err := os.OpenRoot(src)
	if err != nil {
		return "", 0, err
	}
	defer root.Close()
	file, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return "", 0, err
	}
	hash := sha256.New()
	out := io.MultiWriter(file, hash)
	if release.Target == model.Windows || release.Target == model.MacOS {
		err = writeZIP(root, out, release.Target == model.MacOS)
	} else {
		err = writeTar(root, out, release.Entrypoint, initial)
	}
	err = errors.Join(err, file.Sync(), file.Close())
	if err != nil {
		return "", 0, err
	}
	info, err := os.Stat(output)
	if err != nil {
		return "", 0, err
	}
	if info.Size() > model.MaxPackage {
		return "", 0, errors.New("compressed package too large")
	}
	return hex.EncodeToString(hash.Sum(nil)), info.Size(), nil
}

func writeTar(root *os.Root, out io.Writer, entrypoint string, initial bool) error {
	z, _ := gzip.NewWriterLevel(out, gzip.BestSpeed)
	t := tar.NewWriter(z)
	err := walk(root, func(name string, info fs.FileInfo) error {
		header := tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0644, Size: info.Size()}
		// Windows file modes cannot express the Unix execute bit. Recover
		// only the three known executable names on a cross-publisher.
		if info.Mode()&0111 != 0 || (runtime.GOOS == "windows" && linuxExecutable(name, entrypoint)) {
			header.Mode = 0755
		}
		if info.IsDir() {
			header.Typeflag, header.Size, header.Mode = tar.TypeDir, 0, 0755
			// Only the installation's own state directory is private. A game
			// may ship a content directory whose path ends the same way.
			if _, rest, _ := strings.Cut(name, "/"); initial && rest == "game/state" {
				header.Mode = 0700
			}
		}
		if err := t.WriteHeader(&header); err != nil || info.IsDir() {
			return err
		}
		in, err := root.Open(name)
		if err != nil {
			return err
		}
		defer in.Close()
		_, err = io.CopyN(t, in, header.Size)
		return err
	})
	return errors.Join(err, t.Close(), z.Close())
}

func linuxExecutable(name, entrypoint string) bool {
	top, rest, _ := strings.Cut(name, "/")
	return top == rest || path.Base(name) == entrypoint || path.Base(name) == agent
}

// Extract expands a previously authenticated update into a new directory.
// It never overwrites a directory and removes its own incomplete output.
// Callers must verify the signed length and digest before calling Extract.
func Extract(archive, dest string, expected model.Release) error {
	in, err := openArchive(archive)
	if err != nil {
		return err
	}
	defer in.Close()
	return extract(context.Background(), in, dest, expected, "")
}

func openArchive(archive string) (*os.File, error) {
	info, err := os.Lstat(archive)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || reparse(info) || info.Size() <= 0 || info.Size() > model.MaxPackage {
		return nil, errors.New("invalid compressed package")
	}
	return os.Open(archive)
}

type cancellable struct {
	ctx context.Context
	r   io.Reader
}

func (c cancellable) Read(dst []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(dst)
}

// ExtractVerified rechecks a cached package against freshly authenticated TUF
// length and SHA-256 before unpacking. It reads twice from the same descriptor
// and checks the digest of the actual extracted stream as well.
func ExtractVerified(ctx context.Context, archive, dest string, expected model.Release, size int64, digest string) error {
	in, err := openVerified(ctx, archive, size, digest)
	if err != nil {
		return err
	}
	defer in.Close()
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return model.Error("untrusted", err)
	}
	return extract(ctx, in, dest, expected, digest)
}

// VerifyArchive rechecks a cached package against freshly authenticated TUF
// length and SHA-256 without unpacking it.
func VerifyArchive(ctx context.Context, archive string, size int64, digest string) error {
	in, err := openVerified(ctx, archive, size, digest)
	if err != nil {
		return err
	}
	return in.Close()
}

func openVerified(ctx context.Context, archive string, size int64, digest string) (*os.File, error) {
	if size <= 0 || size > model.MaxPackage || len(digest) != sha256.Size*2 {
		return nil, model.Error("untrusted", errors.New("invalid target size or digest"))
	}
	in, err := openArchive(archive)
	if err != nil {
		return nil, model.Error("untrusted", err)
	}
	hash := sha256.New()
	n, err := io.Copy(hash, cancellable{ctx, io.LimitReader(in, size+1)})
	if err == nil && (n != size || hex.EncodeToString(hash.Sum(nil)) != digest) {
		err = errors.New("archive length or digest mismatch")
	}
	if err != nil {
		in.Close()
		return nil, model.Error("untrusted", err)
	}
	return in, nil
}

func extract(ctx context.Context, in *os.File, dest string, expected model.Release, digest string) error {
	if err := expected.Validate(); err != nil {
		return model.Error("invalid_package", err)
	}
	dest, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	parent, err := extractionParent(filepath.Dir(dest))
	if err != nil {
		return err
	}
	dest = filepath.Join(parent, filepath.Base(dest))
	if err := os.Mkdir(dest, 0700); err != nil {
		return err
	}
	hash := sha256.New()
	stream := cancellable{ctx, io.LimitReader(in, model.MaxPackage+1)}
	if expected.Target == model.Windows || expected.Target == model.MacOS {
		// ZIP requires random access. Rehash the same descriptor after use.
		err = unpackZIP(ctx, in, dest, expected.Target == model.MacOS)
		if err == nil && digest != "" {
			if _, err = in.Seek(0, io.SeekStart); err == nil {
				_, err = io.Copy(hash, stream)
			}
		}
	} else if digest != "" {
		err = unpack(io.TeeReader(stream, hash), dest, expected.Entrypoint)
	} else {
		err = unpack(stream, dest, expected.Entrypoint)
	}
	if err != nil {
		return model.Error("invalid_package", errors.Join(err, os.RemoveAll(dest)))
	}
	if digest != "" && hex.EncodeToString(hash.Sum(nil)) != digest {
		return model.Error("untrusted", errors.Join(errors.New("archive changed during extraction"), os.RemoveAll(dest)))
	}
	err = model.Error("invalid_package", CheckTree(dest, expected))
	if err == nil {
		err = model.SyncDir(filepath.Dir(dest))
	}
	if err != nil {
		return errors.Join(err, os.RemoveAll(dest))
	}
	return nil
}

// extractionParent returns the canonical location of the directory that will
// hold a new extraction. An installation may live below a linked directory,
// such as a relocated home or temporary directory, so links in the ancestors
// are resolved once. The parent itself must be a real directory: a link
// planted in its place would redirect the new tree somewhere else.
func extractionParent(parent string) (string, error) {
	info, err := os.Lstat(parent)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || (reparse(info) && !systemTemporaryLink(parent, info)) {
		return "", fmt.Errorf("cannot extract below %q: expected a directory, not a link", parent)
	}
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", err
	}
	if err := realParents(resolved, nil); err != nil {
		return "", fmt.Errorf("cannot extract below %q: %w", parent, err)
	}
	return resolved, nil
}

func unpack(in io.Reader, dest, entrypoint string) error {
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	buf := bufio.NewReader(in)
	z, err := gzip.NewReader(buf)
	if err != nil {
		return err
	}
	defer z.Close()
	z.Multistream(false)
	// Also bound invisible tar metadata such as extended path headers.
	stream := &io.LimitedReader{R: z, N: maxExpanded + 128<<20}
	t := tar.NewReader(stream)
	var limits budget
	for {
		h, err := t.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if err := limits.add(h.Name, h.Size); err != nil {
			return err
		}
		if h.Linkname != "" || h.Mode & ^0777 != 0 {
			return errors.New("invalid package link or special mode")
		}
		for key := range h.PAXRecords {
			if key != "path" && key != "size" {
				return errors.New("unsupported tar metadata")
			}
		}
		// Directory entries precede their children. Exclusive creation
		// rejects duplicate names and aliases, including file/dir conflicts.
		switch h.Typeflag {
		case tar.TypeDir:
			if h.Size != 0 {
				return errors.New("unexpected data in directory")
			}
			if err := root.Mkdir(h.Name, 0755); err != nil {
				return err
			}
		case tar.TypeReg:
			if (h.Name == entrypoint || h.Name == agent) && h.Mode&0100 == 0 {
				return errors.New("non-executable Linux entry point or helper")
			}
			if err := writeEntry(root, h.Name, h.Size, h.Mode&0111 != 0, t); err != nil {
				return err
			}
		default:
			return errors.New("unsupported tar entry")
		}
	}
	// tar.Reader stops at the tar terminator, before gzip verifies its
	// checksum. Require the end of exactly one complete gzip stream.
	if _, err := io.ReadFull(z, make([]byte, 1)); err != io.EOF || stream.N == 0 {
		return errors.New("corrupt gzip stream or trailing tar data")
	}
	if _, err := buf.Peek(1); err != io.EOF {
		return errors.New("trailing compressed data")
	}
	return syncTree(dest)
}

func syncTree(dest string) error {
	return filepath.WalkDir(dest, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			return model.SyncDir(path)
		}
		return err
	})
}

func writeEntry(root *os.Root, name string, size int64, executable bool, in io.Reader) error {
	if err := CheckSpace(root.Name(), size); err != nil {
		return err
	}
	mode := fs.FileMode(0644)
	if executable {
		mode = 0755
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	// Read through EOF to force CRC verification in archive/zip.
	n, err := io.Copy(f, io.LimitReader(in, size+1))
	if err == nil && n != size {
		err = errors.New("package member size mismatch")
	}
	return errors.Join(err, f.Sync(), f.Close())
}
