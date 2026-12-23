// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bundle

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cafecito-games/gdupdater/internal/model"
)

const recordFile = "record.json"

func archiveNames(target string) (string, string) {
	if target == model.Windows || target == model.MacOS {
		return "initial.zip", "payload.zip"
	}
	return "initial.tar.gz", "payload.tar.gz"
}

// Package produces deterministic first-install and update archives from
// the same prepared tree, plus a portable release record for publication.
func Package(input, output, notes string) (model.Record, error) {
	record := model.Record{Notes: notes}
	if len(notes) > 8<<10 {
		return record, errors.New("release notes exceed 8 KiB")
	}
	if err := checkDestination(input, output); err != nil {
		return record, err
	}
	version, err := checkLayout(input, &record.Release)
	if err != nil {
		return record, err
	}
	target := record.Release.Target
	record.Initial, record.Payload = archiveNames(target)
	err = stage(output, func(tmp string) error {
		record.SHA256, record.Size, err = archive(version, filepath.Join(tmp, record.Payload), record.Release, false)
		if err != nil {
			return err
		}
		if target == model.MacOS {
			// Reopen the exact distribution on a Mac before releasing it.
			payload := filepath.Join(tmp, record.Payload)
			check := filepath.Join(tmp, "validation")
			if err := Extract(payload, check, record.Release); err != nil {
				return err
			}
			if err := os.RemoveAll(check); err != nil {
				return err
			}
			err = linkOrCopy(payload, filepath.Join(tmp, record.Initial), 0644)
			record.InitialSHA256, record.InitialSize = record.SHA256, record.Size
		} else {
			record.InitialSHA256, record.InitialSize, err = archive(input, filepath.Join(tmp, record.Initial), record.Release, true)
		}
		if err != nil {
			return err
		}
		return model.Write(filepath.Join(tmp, recordFile), record)
	})
	return record, err
}

// Require an unopened, single-build installation. In particular, never
// sweep a player's mutable state or a backup into the initial archive.
func checkLayout(input string, release *model.Release) (string, error) {
	entries, err := os.ReadDir(input)
	if err != nil {
		return "", err
	}
	if len(entries) != 1 || !entries[0].IsDir() || !validPath(entries[0].Name()) {
		return "", errors.New("expected a single prepared game folder")
	}
	name := entries[0].Name()
	if strings.HasSuffix(name, ".app") {
		if model.Target != model.MacOS {
			return "", errors.New("packaging signed macOS apps requires Apple Silicon macOS")
		}
		*release, err = checkMac(input)
		return input, err
	}
	dir := filepath.Join(input, name)
	game := filepath.Join(dir, "game")
	if err := checkDir(dir); err != nil {
		return "", err
	}
	if err := contents(game, 3); err != nil {
		return "", err
	}
	if err := contents(filepath.Join(game, "state"), 0); err != nil {
		return "", err
	}
	versions := filepath.Join(game, "versions")
	if err := contents(versions, 1); err != nil {
		return "", err
	}
	var s model.Selector
	if err := readJSON(filepath.Join(game, "current.json"), &s); err != nil {
		return "", err
	}
	if err := s.Validate(); err != nil {
		return "", err
	}
	if err := launcherContents(dir, s.Target); err != nil {
		return "", err
	}
	version := filepath.Join(versions, strconv.Itoa(s.Build))
	if err := checkDir(version); err != nil {
		return "", err
	}
	if err := readJSON(filepath.Join(version, "release.json"), release); err != nil {
		return "", err
	}
	if s != release.Selector() {
		return "", errors.New("selector disagrees with prepared release")
	}
	if err := release.Validate(); err != nil {
		return "", err
	}
	if err := executable(filepath.Join(dir, binaryName(name, release.Target)), release.Target, release.Publisher); err != nil {
		return "", err
	}
	return version, CheckTree(version, *release)
}

func contents(dir string, count int) error {
	if err := checkDir(dir); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(entries) != count {
		return fmt.Errorf("unexpected prepared contents in %q", dir)
	}
	return nil
}

func readJSON(file string, dst any) error {
	if err := checkFile(file, 64<<10); err != nil {
		return err
	}
	return model.Read(file, dst)
}

// ReadRecord resolves the two archive names relative to a publisher's
// package directory, never to an arbitrary path supplied in the record.
func ReadRecord(dir string) (model.Record, error) {
	var r model.Record
	abs, err := filepath.Abs(dir)
	if err != nil {
		return r, err
	}
	if err := checkDir(abs); err != nil {
		return r, err
	}
	if err := readJSON(filepath.Join(abs, recordFile), &r); err != nil {
		return r, err
	}
	initialFile, payloadFile := archiveNames(r.Release.Target)
	if r.Initial != initialFile || r.Payload != payloadFile {
		return r, errors.New("unexpected archive names in release record")
	}
	r.Initial = filepath.Join(abs, r.Initial)
	r.Payload = filepath.Join(abs, r.Payload)
	return r, r.Release.Validate()
}
