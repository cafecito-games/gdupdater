// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

//go:build linux || darwin

package deploy

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/gdupdater/internal/model"
	"github.com/theupdateframework/go-tuf/v2/metadata"
	"github.com/theupdateframework/go-tuf/v2/metadata/trustedmetadata"
)

const metadataLimit = 5_000_000

type object struct {
	name   string
	hash   string
	length int64
}

func document(name string, data []byte) object { return object{name, digest(data), int64(len(data))} }

type releasePlan struct {
	roots    []*metadata.Metadata[metadata.RootType]
	stamp    *metadata.Metadata[metadata.TimestampType]
	snapshot *metadata.Metadata[metadata.SnapshotType]
	objects  []object
	releases map[string]model.Release
	targets  *metadata.Metadata[metadata.TargetsType]
}

func readMetadata(root *os.Root, name string) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > metadataLimit {
		return nil, fmt.Errorf("invalid metadata object %q", name)
	}
	return root.ReadFile(name)
}

var targetName = regexp.MustCompile(`^(builds/[a-z0-9_-]+/[1-9][0-9]*/payload\.(tar\.gz|zip)|releases/[a-z0-9_-]+\.json)$`)

// inspect follows only signed references, never a recursive copy of the
// publisher's working directory. The old state may have expired. Check its
// signatures and links without confusing it with a fresh client refresh.
func inspect(root *os.Root, trustFile, origin string) (plan *releasePlan, err error) {
	defer func() {
		if recover() != nil {
			plan = nil
			err = errors.New("malformed deployment metadata")
		}
	}()
	anchor, err := os.ReadFile(trustFile)
	if err != nil {
		return nil, err
	}
	trusted, err := trustedmetadata.New(anchor)
	if err != nil {
		return nil, err
	}
	if trusted.Root.Signed.Version != 1 {
		return nil, errors.New("use the original version 1 root to verify the full rotation chain")
	}
	plan = &releasePlan{releases: map[string]model.Release{}}
	var roots []object
	for version := 1; ; version++ {
		name := fmt.Sprintf("metadata/%d.root.json", version)
		data, err := readMetadata(root, name)
		if version > 1 && errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return nil, err
		}
		if version == 1 {
			if digest(data) != digest(anchor) {
				return nil, errors.New("unexpected initial root")
			}
		} else if _, err := trusted.UpdateRoot(data); err != nil {
			return nil, err
		}
		roots = append(roots, document(name, data))
		plan.roots = append(plan.roots, trusted.Root)
	}
	stampData, err := readMetadata(root, timestamp)
	if err != nil {
		return nil, err
	}
	stamp, err := metadata.Timestamp().FromBytes(stampData)
	if err != nil {
		return nil, err
	}
	if err := trusted.Root.VerifyDelegate(metadata.TIMESTAMP, stamp); err != nil {
		return nil, err
	}
	version := stamp.Signed.Version
	getRole := func(role string, ref *metadata.MetaFiles) (object, []byte, error) {
		if version < 1 || ref == nil || ref.Version != version || len(ref.Hashes["sha256"]) != 32 {
			return object{}, nil, errors.New("invalid signed role reference")
		}
		name := fmt.Sprintf("metadata/%d.%s.json", version, role)
		data, err := readMetadata(root, name)
		if err != nil {
			return object{}, nil, err
		}
		return document(name, data), data, ref.VerifyLengthHashes(data)
	}
	snapshotFile, snapshotData, err := getRole("snapshot", stamp.Signed.Meta["snapshot.json"])
	if err != nil {
		return nil, err
	}
	snapshot, err := metadata.Snapshot().FromBytes(snapshotData)
	if err != nil {
		return nil, err
	}
	if err := trusted.Root.VerifyDelegate(metadata.SNAPSHOT, snapshot); err != nil {
		return nil, err
	}
	targetsFile, targetsData, err := getRole("targets", snapshot.Signed.Meta["targets.json"])
	if err != nil {
		return nil, err
	}
	targets, err := metadata.Targets().FromBytes(targetsData)
	if err != nil {
		return nil, err
	}
	if err := trusted.Root.VerifyDelegate(metadata.TARGETS, targets); err != nil {
		return nil, err
	}
	if targets.Signed.Version != version || snapshot.Signed.Version != version || targets.Signed.Delegations != nil {
		return nil, errors.New("unsupported role layout")
	}
	plan.stamp, plan.snapshot, plan.targets = stamp, snapshot, targets
	names := make([]string, 0, len(targets.Signed.Targets))
	for name := range targets.Signed.Targets {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		info := targets.Signed.Targets[name]
		if !targetName.MatchString(name) || info == nil || info.Length < 1 || info.Length > model.MaxPackage || len(info.Hashes["sha256"]) != 32 {
			return nil, errors.New("unsupported deployment object")
		}
		hash := hex.EncodeToString(info.Hashes["sha256"])
		file := path.Join("targets", path.Dir(name), hash+"."+path.Base(name))
		plan.objects = append(plan.objects, object{file, hash, info.Length})
		if strings.HasPrefix(name, "releases/") {
			data, err := readMetadata(root, file)
			if err != nil {
				return nil, err
			}
			if err := info.VerifyLengthHashes(data); err != nil {
				return nil, err
			}
			var r model.Release
			if json.Unmarshal(data, &r) != nil || r.Validate() != nil || r.Feed != origin || name != "releases/"+r.Target+".json" {
				return nil, errors.New("invalid release or wrong public feed URL")
			}
			plan.releases[name] = r
		}
	}
	plan.objects = append(plan.objects, targetsFile, snapshotFile)
	plan.objects = append(plan.objects, roots...)
	plan.objects = append(plan.objects, document(timestamp, stampData))
	return plan, nil
}

func (p *releasePlan) advances(previous *releasePlan) error {
	if p.stamp.Signed.Version <= previous.stamp.Signed.Version || len(p.roots) < len(previous.roots) {
		return errors.New("cannot reuse or roll back deployed metadata")
	}
	// Roots are discoverable independently of timestamp.json. A client
	// refreshing between writes must still trust the live metadata.
	for _, root := range p.roots[len(previous.roots):] {
		if root.Signed.IsExpired(time.Now()) || !root.Signed.ConsistentSnapshot ||
			root.VerifyDelegate(metadata.TIMESTAMP, previous.stamp) != nil ||
			root.VerifyDelegate(metadata.SNAPSHOT, previous.snapshot) != nil ||
			root.VerifyDelegate(metadata.TARGETS, previous.targets) != nil {
			return errors.New("intermediate root invalidates the deployed release")
		}
	}
	for name, r := range previous.releases {
		newer := p.releases[name]
		if !newer.SameInstall(r) || newer.Build < r.Build || newer.Build == r.Build && newer != r {
			return errors.New("missing, changed or decreasing deployed release")
		}
	}
	for name, old := range previous.targets.Signed.Targets {
		if !strings.HasPrefix(name, "builds/") {
			continue
		}
		next := p.targets.Signed.Targets[name]
		if next == nil || !old.Equal(*next) || old.Custom == nil || next.Custom == nil || string(*old.Custom) != string(*next.Custom) {
			return errors.New("cannot remove or change deployed build bytes")
		}
	}
	return nil
}
