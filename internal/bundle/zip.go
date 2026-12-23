// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bundle

import (
	"archive/zip"
	"compress/flate"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// Enforce Windows names on the publishing host, including Linux. Reject
// generated 8.3 aliases as well as streams, devices and trailing dots/spaces.
var reservedWindows = regexp.MustCompile(`^(CON|PRN|AUX|NUL|CONIN\$|CONOUT\$|COM[0-9¹²³]|LPT[0-9¹²³])$`)
var shortAlias = regexp.MustCompile(`~[1-9][0-9]*(\.|$)`)

func windowsPath(name string) bool {
	if !validPath(name) || !norm.NFC.IsNormalString(name) || strings.ContainsAny(name, `<>"|?*`) {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		base, _, _ := strings.Cut(part, ".")
		if strings.TrimRight(part, ". ") != part || shortAlias.MatchString(part) || reservedWindows.MatchString(strings.ToUpper(strings.TrimRight(base, " "))) {
			return false
		}
	}
	return true
}

type windowsNames map[string]string

func (n windowsNames) add(name string) error {
	key := strings.ToUpper(name)
	if !windowsPath(name) || n[key] != "" {
		return fmt.Errorf("unsafe or duplicate Windows path %q", name)
	}
	if parent := path.Dir(name); parent != "." && n[strings.ToUpper(parent)] != parent {
		return fmt.Errorf("missing or inconsistent Windows parent %q", parent)
	}
	n[key] = name
	return nil
}

func writeZIP(root *os.Root, out io.Writer, mac bool) error {
	z := zip.NewWriter(out)
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestSpeed) })
	names := windowsNames{}
	write := func(name string, info fs.FileInfo) error {
		if !mac {
			if err := names.add(name); err != nil {
				return err
			}
		}
		header := zip.FileHeader{Name: name, Method: zip.Deflate, ModifiedDate: 33} // 1980-01-01
		header.SetMode(0644)
		if mac {
			header.SetMode(info.Mode())
		}
		if info.IsDir() {
			header.Name += "/"
			header.Method = zip.Store
			header.SetMode(fs.ModeDir | 0755)
		}
		member, err := z.CreateHeader(&header)
		if err != nil || info.IsDir() {
			return err
		}
		if info.Mode().Type() == fs.ModeSymlink {
			target, err := root.Readlink(name)
			if err != nil {
				return err
			}
			_, err = io.WriteString(member, target)
			return err
		}
		f, err := root.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.CopyN(member, f, info.Size())
		return err
	}
	var err error
	if mac {
		_, err = walkMac(root, false, write)
	} else {
		err = walk(root, write)
	}
	return errors.Join(err, z.Close())
}

// Limit the central directory before archive/zip allocates one object per
// member. The publisher emits one disk, no archive comment or leading stub,
// and fewer than 65535 entries in a package under the 4 GiB size limit.
func readZIP(in *os.File) (*zip.Reader, error) {
	info, err := in.Stat()
	if err != nil {
		return nil, err
	}
	var end [22]byte
	offset := info.Size() - int64(len(end))
	if _, err := in.ReadAt(end[:], offset); err != nil {
		return nil, err
	}
	le := binary.LittleEndian
	count := le.Uint16(end[10:])
	size := int64(le.Uint32(end[12:]))
	start := int64(le.Uint32(end[16:]))
	if string(end[:4]) != "PK\x05\x06" || le.Uint32(end[4:]) != 0 || le.Uint16(end[8:]) != count ||
		count == 0 || count > maxEntries || size > maxEntries*(maxPath+128) || start+size != offset || le.Uint16(end[20:]) != 0 {
		return nil, errors.New("invalid ZIP directory or excessive entry count")
	}
	// A forged count wraps after 65535 members. Check the record boundaries
	// before letting archive/zip allocate based on the directory contents.
	cursor := start
	for range count {
		var header [46]byte
		if _, err := in.ReadAt(header[:], cursor); err != nil {
			return nil, err
		}
		if string(header[:4]) != "PK\x01\x02" || le.Uint16(header[28:]) > maxPath+1 {
			return nil, errors.New("invalid ZIP central record")
		}
		cursor += int64(len(header)) + int64(le.Uint16(header[28:])) + int64(le.Uint16(header[30:])) + int64(le.Uint16(header[32:]))
		if cursor > offset {
			return nil, errors.New("truncated ZIP central record")
		}
	}
	if cursor != offset {
		return nil, errors.New("inconsistent ZIP directory length")
	}
	z, err := zip.NewReader(in, info.Size())
	if err != nil {
		return nil, err
	}
	if len(z.File) != int(count) {
		return nil, errors.New("inconsistent ZIP entry count")
	}
	return z, nil
}

func unpackZIP(ctx context.Context, in *os.File, dest string, mac bool) error {
	z, err := readZIP(in)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	names := windowsNames{}
	var app appIndex
	var limits budget
	for _, member := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		mode := member.Mode()
		name := strings.TrimSuffix(member.Name, "/")
		if err := limits.add(name, int64(member.UncompressedSize64)); err != nil {
			return err
		}
		link := mac && mode.Type() == fs.ModeSymlink
		if member.NonUTF8 || member.Flags & ^uint16(0x808) != 0 || member.ExternalAttrs&0x400 != 0 ||
			(mode.Type() != 0 && mode.Type() != fs.ModeDir && !link) || mode&(fs.ModeSticky|fs.ModeSetuid|fs.ModeSetgid) != 0 ||
			(member.Method != zip.Store && member.Method != zip.Deflate) {
			return errors.New("unsupported ZIP mode, reparse point, link or encoding")
		}
		if mac {
			var target string
			if link {
				r, err := member.Open()
				if err != nil {
					return err
				}
				data, err := io.ReadAll(io.LimitReader(r, maxPath+1))
				if err := errors.Join(err, r.Close()); err != nil {
					return err
				}
				target = string(data)
			}
			if err := app.add(name, mode, target); err != nil {
				return err
			}
			if link {
				continue
			}
		} else if err := names.add(name); err != nil {
			return err
		}
		if mode.IsDir() {
			if name == member.Name || member.UncompressedSize64 != 0 || member.CompressedSize64 != 0 {
				return errors.New("invalid ZIP directory")
			}
			if err := root.Mkdir(name, 0755); err != nil {
				return err
			}
			continue
		}
		reader, err := member.Open()
		if err != nil {
			return err
		}
		execBit := strings.HasSuffix(strings.ToLower(name), ".exe")
		if mac {
			execBit = mode&0100 != 0
		}
		err = writeEntry(root, name, int64(member.UncompressedSize64), execBit, cancellable{ctx, reader})
		if err := errors.Join(err, reader.Close()); err != nil {
			return err
		}
	}
	if mac {
		return errors.Join(app.finish(root), syncTree(dest))
	}
	return syncTree(dest)
}
