// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package model defines the v1 on-disk formats shared by the publisher and runtime.
package model

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

// Version is shared by the CLI, launcher, helper and export stamp. A release
// build replaces this literal. A tool installed from a tagged module adopts
// the tag instead, see installedVersion.
var Version = "0.1.0-dev"

const (
	// MaxPackage bounds the authenticated compressed payload length in bytes.
	MaxPackage int64 = 4 << 30
	// Linux identifies the x86-64 Linux distribution format.
	Linux = "linux-x86_64"
	// Windows identifies the x86-64 Windows distribution format.
	Windows = "windows-x86_64"
	// MacOS identifies the Apple Silicon application bundle format.
	MacOS = "macos-arm64"
)

// Release identifies a prepared build. Feed is the pinned repository base URL.
type Release struct {
	Schema            int    `json:"schema"`
	GameID            string `json:"game_id"`
	Channel           string `json:"channel"`
	Target            string `json:"target"`
	Build             int    `json:"build"`
	Version           string `json:"version"`
	Feed              string `json:"feed"`
	Entrypoint        string `json:"entrypoint"`
	Publisher         string `json:"publisher,omitempty"`
	BootstrapProtocol int    `json:"bootstrap_protocol"`
}

// Selector names the one confirmed build within an installation.
type Selector struct {
	Schema  int    `json:"schema"`
	GameID  string `json:"game_id"`
	Channel string `json:"channel"`
	Target  string `json:"target"`
	Build   int    `json:"build"`
}

// Selector returns the stable launcher's view of r.
func (r Release) Selector() Selector {
	return Selector{1, r.GameID, r.Channel, r.Target, r.Build}
}

// Record describes the two publisher artifacts. Paths are relative to the record on disk.
type Record struct {
	Release       Release `json:"release"`
	Payload       string  `json:"payload"`
	SHA256        string  `json:"sha256"`
	Size          int64   `json:"size"`
	Initial       string  `json:"initial"`
	InitialSHA256 string  `json:"initial_sha256"`
	InitialSize   int64   `json:"initial_size"`
	Notes         string  `json:"notes,omitempty"`
}

var (
	gameID    = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9-]*(\.[a-zA-Z][a-zA-Z0-9-]*)+$`)
	channel   = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)
	teamID    = regexp.MustCompile(`^[A-Z0-9]{10}$`)
	publisher = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Validate rejects an invalid selector without using any values as paths.
func (s Selector) Validate() error {
	if s.Schema != 1 || (s.Target != Linux && s.Target != Windows && s.Target != MacOS) || s.Build < 1 || s.Build > 2147483647 ||
		len(s.GameID) > 253 || !gameID.MatchString(s.GameID) || !channel.MatchString(s.Channel) {
		return errors.New("unsupported installation identity or build")
	}
	return nil
}

// Validate checks the release contract before use by any component.
func (r Release) Validate() error {
	if err := r.Selector().Validate(); err != nil {
		return err
	}
	if r.Schema != 1 || r.BootstrapProtocol != 1 {
		return errors.New("unsupported schema or bootstrap protocol")
	}
	if r.Target == MacOS {
		if !teamID.MatchString(r.Publisher) {
			return errors.New("macOS requires a Developer ID team identifier")
		}
	} else if r.Publisher != "" && (r.Target != Windows || !publisher.MatchString(r.Publisher)) {
		return errors.New("invalid Windows publisher")
	}
	if strings.TrimSpace(r.Version) == "" || len(r.Version) > 256 || strings.IndexFunc(r.Version, unicode.IsControl) >= 0 {
		return errors.New("invalid display version")
	}
	if !fs.ValidPath(r.Entrypoint) || r.Entrypoint == "." || len(r.Entrypoint) > 255 || strings.Contains(r.Entrypoint, "/") || strings.ContainsAny(r.Entrypoint, "\\:") ||
		strings.IndexFunc(r.Entrypoint, unicode.IsControl) >= 0 {
		return errors.New("invalid relative entry point")
	}
	return ValidateFeed(r.Feed)
}

// ValidateFeed checks the one accepted form of a public repository base URL.
func ValidateFeed(feed string) error {
	u, err := url.Parse(feed)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(feed, "#") || !strings.HasSuffix(feed, "/") || len(feed) > 2048 {
		return errors.New("feed must be an HTTPS base URL with a trailing slash and no credentials, query or fragment")
	}
	return nil
}

// SameInstall compares the immutable scope of two validated releases.
func (r Release) SameInstall(other Release) bool {
	return r.GameID == other.GameID && r.Channel == other.Channel && r.Target == other.Target && r.Feed == other.Feed && r.Publisher == other.Publisher
}

// Package returns the logical TUF target for this validated release.
func (r Release) Package() string {
	if r.Target == Windows || r.Target == MacOS {
		return fmt.Sprintf("builds/%s/%d/payload.zip", r.Target, r.Build)
	}
	return fmt.Sprintf("builds/%s/%d/payload.tar.gz", r.Target, r.Build)
}

// Read decodes a single, bounded UTF-8 JSON document without unknown fields.
func Read(path string, dst any) error {
	f, err := openForRead(path)
	if err != nil {
		return err
	}
	defer f.Close()
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return err
	}
	if len(data) > limit || !utf8.Valid(data) || !json.Valid(data) {
		return errors.New("invalid or oversized JSON document")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

// Write atomically replaces a JSON file and syncs its containing directory.
func Write(path string, value any) error {
	return ReplaceFile(path, func(w io.Writer) error { return json.NewEncoder(w).Encode(value) })
}

// ReplaceFile streams new contents to a private temporary file beside path,
// flushes it and atomically moves it into place.
func ReplaceFile(path string, write func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".gdupdater-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = write(f)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return Replace(f.Name(), path)
}

// VerifyFile checks that path is a regular file with exactly the given length
// and lowercase hexadecimal SHA-256, copying the checked bytes to w.
func VerifyFile(path string, size int64, digest string, w io.Writer) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != size || size <= 0 || size > MaxPackage {
		return errors.New("invalid artifact type or size")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, hash), io.LimitReader(f, size+1))
	if err != nil {
		return err
	}
	if n != size || hex.EncodeToString(hash.Sum(nil)) != digest {
		return errors.New("artifact length or SHA-256 mismatch")
	}
	return nil
}

type problem struct {
	code string
	error
}

func (p problem) Unwrap() error { return p.error }

// Error tags a failure for safe reporting to the game. A nil error stays nil.
func Error(code string, err error) error {
	if err == nil {
		return nil
	}
	return problem{code, err}
}

// Code returns the public failure code without exposing the underlying diagnostic.
func Code(err error) string {
	switch {
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT), volumeFull(err):
		return "no_space"
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EROFS):
		return "not_writable"
	}
	if p, ok := errors.AsType[problem](err); ok {
		return p.code
	}
	return "helper_failed"
}
