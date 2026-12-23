// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

// Package macbundle verifies and atomically exchanges whole macOS applications.
// The caller owns TUF verification, the installation lock and supervision.
package macbundle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// Identity pins both the bundle's identifier and its Developer ID publisher.
// Supply trusted installation policy, never values learned from a candidate.
type Identity struct {
	BundleID string
	TeamID   string
}

var (
	bundleID = regexp.MustCompile(`^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)
	teamID   = regexp.MustCompile(`^[A-Z0-9]{10}$`)
)

// The Developer ID Application requirement from Apple TN3127. Include the
// intermediate issuer as well as the leaf extension and Apple trust anchor.
func (id Identity) requirement() (string, error) {
	if len(id.BundleID) > 255 || !bundleID.MatchString(id.BundleID) || !teamID.MatchString(id.TeamID) {
		return "", errors.New("invalid bundle identifier or Developer ID team")
	}
	return fmt.Sprintf(`=anchor apple generic and identifier "%s" and certificate 1[field.1.2.840.113635.100.6.2.6] exists and certificate leaf[field.1.2.840.113635.100.6.1.13] exists and certificate leaf[subject.OU] = "%s"`, id.BundleID, id.TeamID), nil
}

func appPath(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Ext(path) != ".app" {
		return errors.New("expected an absolute .app path")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if resolved != path {
		return errors.New("bundle path must be canonical and free of symlinks")
	}
	return directory(path)
}

func directory(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("expected a real bundle directory")
	}
	return nil
}

func plistString(ctx context.Context, plist, key string) (string, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/plutil", "-extract", key, "raw", "-expect", "string", "-n", "-o", "-", plist)
	value, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("read %s from Info.plist: %w", key, err)
	}
	return string(value), nil
}

func checkInfo(ctx context.Context, path, expectedID string) error {
	contents := filepath.Join(path, "Contents")
	if err := directory(contents); err != nil {
		return err
	}
	plist := filepath.Join(contents, "Info.plist")
	info, err := os.Lstat(plist)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return errors.New("missing, linked or oversized Info.plist")
	}
	id, err := plistString(ctx, plist, "CFBundleIdentifier")
	if err != nil {
		return err
	}
	if id != expectedID {
		return errors.New("CFBundleIdentifier differs from expected bundle identity")
	}
	name, err := plistString(ctx, plist, "CFBundleExecutable")
	if err != nil {
		return err
	}
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\:`) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return errors.New("invalid CFBundleExecutable")
	}
	bin := filepath.Join(contents, "MacOS")
	if err := directory(bin); err != nil {
		return err
	}
	entry, err := os.Lstat(filepath.Join(bin, name))
	if err != nil || !entry.Mode().IsRegular() || entry.Mode()&0100 == 0 {
		return errors.New("missing, linked or non-executable application entry point")
	}
	return nil
}

// Validate requires a matching Info.plist, a sealed bundle with valid nested
// signatures, a matching Developer ID Application and a successful assessment
// under the host's security policy. It never launches or modifies the app.
func Validate(path string, id Identity) error {
	requirement, err := id.requirement()
	if err != nil {
		return err
	}
	if err := appPath(path); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := checkInfo(ctx, path, id.BundleID); err != nil {
		return err
	}
	// Nested helpers have their own identifiers. Apply our external identity
	// requirement only to the outer app, independently of deep verification.
	if err := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", "--all-architectures", path).Run(); err != nil {
		return fmt.Errorf("invalid application or nested code signature: %w", err)
	}
	if err := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--strict", "--all-architectures", "-R", requirement, path).Run(); err != nil {
		return fmt.Errorf("Developer ID or bundle signing identity mismatch: %w", err)
	}
	if err := exec.CommandContext(ctx, "/usr/sbin/spctl", "--assess", "--type", "execute", path).Run(); err != nil {
		return fmt.Errorf("system security assessment failed: %w", err)
	}
	return nil
}
