// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package feed

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/cafecito-games/gdupdater/internal/bundle"
	"github.com/cafecito-games/gdupdater/internal/model"
	"github.com/sigstore/sigstore/pkg/signature"
	"github.com/theupdateframework/go-tuf/v2/metadata"
	"github.com/theupdateframework/go-tuf/v2/metadata/trustedmetadata"
)

// Init creates an empty signed repository and disposable Ed25519 keys for test
// use only. Separate the root key from online signing roles in production.
func Init(repository, keys string) error {
	return InitFor(repository, keys, DefaultRootDays)
}

const (
	// DefaultRootDays is the life of a new or renewed root.
	DefaultRootDays = 365
	// MaxRootDays bounds how long a compromised root key stays trusted.
	MaxRootDays = 1095
	minRootDays = 30
)

func rootLifetime(days int) error {
	if days < minRootDays || days > MaxRootDays {
		return fmt.Errorf("root lifetime must be between %d and %d days", minRootDays, MaxRootDays)
	}
	return nil
}

// InitFor is Init with a root that expires after rootDays days.
func InitFor(repository, keys string, rootDays int) error {
	if err := rootLifetime(rootDays); err != nil {
		return err
	}
	for _, dir := range []string{repository, keys} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	lock, err := lockDirectory(repository)
	if err != nil {
		return err
	}
	defer lock.Close()
	for _, dir := range []string{repository, keys} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		if len(entries) != 0 {
			return errors.New("initialization requires empty repository and key directories")
		}
	}
	if err := separateKeys(repository, keys); err != nil {
		return err
	}
	root := metadata.Root(expiry(rootDays))
	for _, role := range metadata.TOP_LEVEL_ROLE_NAMES {
		pub, priv, err := ed25519.GenerateKey(nil)
		if err != nil {
			return err
		}
		key, err := metadata.KeyFromPublicKey(pub)
		if err != nil {
			return err
		}
		if err := root.Signed.AddKey(key, role); err != nil {
			return err
		}
		name := filepath.Join(keys, role+".key")
		file, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = file.Write(priv.Seed())
		if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
			return err
		}
	}
	p := publisher{repository: repository, keys: keys, root: root}
	data, err := sign(p, metadata.ROOT, root)
	if err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(keys, "root.json"), data); err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(repository, "metadata", "1.root.json"), data); err != nil {
		return err
	}
	return p.commit(1, metadata.Targets(), false)
}

func separateKeys(repository, keys string) error {
	if keys == "" || repository == "" {
		return errors.New("repository and key directories required")
	}
	absolute := func(dir string) (string, error) {
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return "", err
		}
		return filepath.Abs(resolved)
	}
	repo, err := absolute(repository)
	if err != nil {
		return err
	}
	dir, err := absolute(keys)
	if err != nil {
		return err
	}
	relative, err := filepath.Rel(repo, dir)
	if err != nil {
		return err
	}
	reverse, err := filepath.Rel(dir, repo)
	if err != nil {
		return err
	}
	if filepath.IsLocal(relative) || filepath.IsLocal(reverse) {
		return errors.New("key and repository directories must be separate")
	}
	return nil
}

func expiry(days int) time.Time {
	return time.Now().UTC().Truncate(time.Second).AddDate(0, 0, days)
}

type publisher struct {
	repository string
	keys       string
	root       *metadata.Metadata[metadata.RootType]
	pending    []object
}

func sign[T metadata.Roles](p publisher, role string, m *metadata.Metadata[T]) ([]byte, error) {
	name := filepath.Join(p.keys, role+".key")
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) || info.Size() != ed25519.SeedSize {
		return nil, fmt.Errorf("expected private 0600 Ed25519 seed for %s", role)
	}
	seed, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	if len(seed) != ed25519.SeedSize {
		return nil, errors.New("incorrect key size")
	}
	signer, err := signature.LoadSigner(ed25519.NewKeyFromSeed(seed), crypto.Hash(0))
	if err != nil {
		return nil, err
	}
	m.ClearSignatures()
	if _, err := m.Sign(signer); err != nil {
		return nil, err
	}
	if err := p.root.VerifyDelegate(role, m); err != nil {
		return nil, err
	}
	return m.ToBytes(false)
}

// InheritMinimum keeps each target's previously published minimum build.
const InheritMinimum = -1

// Options selects how a publication treats the minimum playable build.
type Options struct {
	// Minimum is the lowest build allowed to keep playing without updating,
	// or InheritMinimum to carry forward the published value.
	Minimum int
	// AllowLowerMinimum permits Minimum to drop below the published value.
	AllowLowerMinimum bool
	// DryRun validates the inputs, including online signing keys, without writes.
	DryRun bool
}

// Publish validates all records under a single-writer lock, retaining other
// targets. An empty records slice renews the signed metadata without a build.
// A minimum below the published one is refused.
func Publish(repository, keys string, records []model.Record, minimum int, dryRun bool) error {
	return PublishWith(repository, keys, records, Options{Minimum: minimum, DryRun: dryRun})
}

// PublishWith is Publish with an explicit policy for the minimum build.
func PublishWith(repository, keys string, records []model.Record, options Options) error {
	dryRun := options.DryRun
	if err := separateKeys(repository, keys); err != nil {
		return err
	}
	lock, err := lockDirectory(repository)
	if err != nil {
		return err
	}
	defer lock.Close()
	rootData, err := os.ReadFile(filepath.Join(keys, "root.json"))
	if err != nil {
		return err
	}
	trusted, err := trustedmetadata.New(rootData)
	if err != nil {
		return err
	}
	if !trusted.Root.Signed.ConsistentSnapshot {
		return errors.New("publisher root incompatible")
	}
	if trusted.Root.Signed.IsExpired(time.Now()) {
		return errors.New("publisher root expired: run rotate-root with the offline root key")
	}
	p := publisher{repository: repository, keys: keys, root: trusted.Root}
	targets, err := p.current()
	if err != nil {
		return err
	}
	// Read only committed descriptors. A multi-platform publication also
	// has new descriptors in memory that do not exist on disk until commit.
	previous := map[string]descriptor{}
	for name, info := range targets.Signed.Targets {
		if strings.HasPrefix(name, "releases/") {
			d, err := p.previous(name, info)
			if err != nil {
				return err
			}
			previous[d.Target] = d
		}
	}
	seen := map[string]bool{}
	for i, record := range records {
		r := record.Release
		if i > 0 && !sameFeed(records[0].Release, r) {
			return errors.New("mixed feeds")
		}
		for _, prior := range previous {
			if !sameFeed(prior.Release, r) || prior.Target == r.Target && prior.Build > r.Build {
				return errors.New("mixed feed or decreasing build")
			}
		}
		target := record.Release.Target
		if seen[target] {
			return errors.New("multiple release records for one target")
		}
		seen[target] = true
		minimum := options.Minimum
		prior, published := previous[target]
		switch {
		case minimum == InheritMinimum && published:
			minimum = prior.Minimum
		case minimum == InheritMinimum:
			minimum = 0
		case published && minimum < prior.Minimum && !options.AllowLowerMinimum:
			return fmt.Errorf("minimum build %d is below the published minimum %d for %s", minimum, prior.Minimum, target)
		}
		if err := p.merge(targets.Signed.Targets, record, minimum); err != nil {
			return err
		}
	}
	if len(records) > 0 && len(p.pending) == 0 {
		return nil
	}
	version := targets.Signed.Version + 1
	// A crash before timestamp publication can leave unreachable versioned
	// objects. Skip those versions without overwriting or pruning anything.
	for ; version > 0; version++ {
		free, err := p.unused(version)
		if err != nil {
			return err
		}
		if free {
			return p.commit(version, targets, dryRun)
		}
	}
	return errors.New("metadata version exhausted")
}

// unused reports whether no role file of an interrupted publication or
// upload already occupies version. Versioned objects are never overwritten.
func (p publisher) unused(version int64) (bool, error) {
	for _, role := range []string{metadata.TARGETS, metadata.SNAPSHOT} {
		_, err := os.Lstat(p.metadataPath(version, role))
		if err == nil {
			return false, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	return true, nil
}

// RotateRoot signs the next root version with the existing root key, keeping
// every role key and extending the root's life by a year. Installed games
// follow the published chain from the root they shipped with, so this also
// recovers a feed whose root has already expired. The online roles are
// re-signed in the same call.
func RotateRoot(repository, keys string, dryRun bool) error {
	return RotateRootFor(repository, keys, DefaultRootDays, dryRun)
}

// RotateRootFor is RotateRoot with a successor that expires after rootDays days.
func RotateRootFor(repository, keys string, rootDays int, dryRun bool) error {
	if err := rootLifetime(rootDays); err != nil {
		return err
	}
	if err := separateKeys(repository, keys); err != nil {
		return err
	}
	lock, err := lockDirectory(repository)
	if err != nil {
		return err
	}
	defer lock.Close()
	trustFile := filepath.Join(keys, "root.json")
	rootData, err := os.ReadFile(trustFile)
	if err != nil {
		return err
	}
	trusted, err := trustedmetadata.New(rootData)
	if err != nil {
		return err
	}
	root := trusted.Root
	if !root.Signed.ConsistentSnapshot {
		return errors.New("publisher root incompatible")
	}
	p := publisher{repository: repository, keys: keys, root: root}
	targets, err := p.current()
	if err != nil {
		return err
	}
	published := filepath.Join(repository, "metadata", fmt.Sprintf("%d.root.json", root.Signed.Version+1))
	data, err := os.ReadFile(published)
	if err == nil {
		// An interrupted rotation already published this link. Adopt it only
		// as a properly signed successor of the root trusted here.
		if _, err := trusted.UpdateRoot(data); err != nil {
			return fmt.Errorf("unexpected root already published as %s: %w", filepath.Base(published), err)
		}
		p.root = trusted.Root
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	} else {
		// Installed games walk consecutive numbered roots. Never sign past a
		// link that the repository does not hold, such as one lost before
		// an interrupted deployment uploaded it.
		link := filepath.Join(repository, "metadata", fmt.Sprintf("%d.root.json", root.Signed.Version))
		if held, err := os.ReadFile(link); err != nil || !bytes.Equal(held, rootData) {
			return fmt.Errorf("repository lacks the trusted root as %s: restore it from the keys directory before rotating again", filepath.Base(link))
		}
		root.Signed.Version++
		root.Signed.Expires = expiry(rootDays)
		if data, err = sign(p, metadata.ROOT, root); err != nil {
			return fmt.Errorf("root rotation needs the offline root key: %w", err)
		}
		// The successor must stand alone as a trust anchor for new builds.
		if _, err := trustedmetadata.New(data); err != nil {
			return err
		}
	}
	version := targets.Signed.Version + 1
	for ; ; version++ {
		free, err := p.unused(version)
		if err != nil {
			return err
		}
		if free {
			break
		}
	}
	if dryRun {
		return p.commit(version, targets, true)
	}
	// Publish the chain link before trusting it locally. A crash between the
	// two writes leaves a root the old anchor can still reach and re-sign.
	if err := writeAtomic(published, data); err != nil {
		return err
	}
	if err := writeAtomic(trustFile, data); err != nil {
		return err
	}
	return p.commit(version, targets, false)
}

// RootExpiry returns when the publisher's trusted root stops being accepted.
func RootExpiry(keys string) (time.Time, error) {
	data, err := os.ReadFile(filepath.Join(keys, "root.json"))
	if err != nil {
		return time.Time{}, err
	}
	trusted, err := trustedmetadata.New(data)
	if err != nil {
		return time.Time{}, err
	}
	return trusted.Root.Signed.Expires, nil
}

func (p publisher) metadataPath(version int64, role string) string {
	return filepath.Join(p.repository, "metadata", fmt.Sprintf("%d.%s.json", version, role))
}

// Use the signed timestamp as the sole committed pointer. Unlike a player,
// the publisher must be able to re-sign a chain after online roles expire.
func (p publisher) current() (result *metadata.Metadata[metadata.TargetsType], err error) {
	defer func() {
		if recover() != nil {
			result = nil
			err = errors.New("malformed publisher metadata")
		}
	}()
	stamp, err := metadata.Timestamp().FromFile(filepath.Join(p.repository, "metadata", "timestamp.json"))
	if err != nil {
		return nil, err
	}
	if err := p.root.VerifyDelegate(metadata.TIMESTAMP, stamp); err != nil {
		return nil, err
	}
	version := stamp.Signed.Version
	snapshot := metadata.Snapshot()
	targets := metadata.Targets()
	if err := readRole(p, version, metadata.SNAPSHOT, stamp.Signed.Meta["snapshot.json"], snapshot); err != nil {
		return nil, err
	}
	if err := readRole(p, version, metadata.TARGETS, snapshot.Signed.Meta["targets.json"], targets); err != nil {
		return nil, err
	}
	if version < 1 || snapshot.Signed.Version != version || targets.Signed.Version != version || targets.Signed.Delegations != nil {
		return nil, errors.New("unsupported metadata layout")
	}
	return targets, nil
}

func readRole[T metadata.Roles](p publisher, version int64, role string, ref *metadata.MetaFiles, m *metadata.Metadata[T]) error {
	if ref == nil || ref.Version != version || ref.Length <= 0 || ref.Length > metadataLimit || len(ref.Hashes["sha256"]) != sha256.Size {
		return errors.New("invalid role reference")
	}
	data, err := os.ReadFile(p.metadataPath(version, role))
	if err != nil {
		return err
	}
	if err := ref.VerifyLengthHashes(data); err != nil {
		return err
	}
	if _, err := m.FromBytes(data); err != nil {
		return err
	}
	return p.root.VerifyDelegate(role, m)
}

func targetPath(repository string, info *metadata.TargetFiles) string {
	dir, name := path.Split(info.Path)
	return filepath.Join(repository, "targets", dir, hex.EncodeToString(info.Hashes["sha256"])+"."+name)
}

func (p publisher) previous(name string, info *metadata.TargetFiles) (descriptor, error) {
	var prior descriptor
	if !validTarget(info, descriptorLimit) || !filepath.IsLocal(name) || info.Path != name {
		return prior, errors.New("invalid previous descriptor")
	}
	data, err := os.ReadFile(targetPath(p.repository, info))
	if err != nil {
		return prior, err
	}
	if err := info.VerifyLengthHashes(data); err != nil {
		return prior, err
	}
	if err := json.Unmarshal(data, &prior); err != nil {
		return prior, err
	}
	return prior, prior.validate(name)
}

// The initial archive is distributed separately. Pin its identity alongside
// the update payload to prevent reusing a build with a different bootstrap.
type initialArchive struct {
	Digest string `json:"initial_sha256"`
	Length int64  `json:"initial_size"`
}

func (p *publisher) merge(targets map[string]*metadata.TargetFiles, record model.Record, minimum int) error {
	r := record.Release
	name := descriptorName(r.Target)
	d := descriptor{r, minimum, r.Package(), record.Notes}
	if err := d.validate(name); err != nil {
		return err
	}
	data, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if len(data) > descriptorLimit {
		return errors.New("release descriptor too large")
	}
	digest, err := hex.DecodeString(record.SHA256)
	if err != nil {
		return err
	}
	initial := initialArchive{record.InitialSHA256, record.InitialSize}
	custom, err := json.Marshal(initial)
	if err != nil {
		return err
	}
	payload := &metadata.TargetFiles{Path: r.Package(), Length: record.Size, Hashes: metadata.Hashes{"sha256": digest}, Custom: (*json.RawMessage)(&custom)}
	info, err := metadata.TargetFile().FromBytes(name, data, "sha256")
	if err != nil {
		return err
	}
	if existing := targets[r.Package()]; existing != nil {
		var original initialArchive
		if !payload.Equal(*existing) || existing.Custom == nil || json.Unmarshal(*existing.Custom, &original) != nil || original != initial {
			return errors.New("cannot replace immutable release archives")
		}
	}
	if err := model.VerifyFile(record.Initial, record.InitialSize, record.InitialSHA256, io.Discard); err != nil {
		return fmt.Errorf("initial archive: %w", err)
	}
	if existing := targets[r.Package()]; existing != nil {
		// A repeated publication stores nothing. Both local archives must
		// still match their record, but the trial extraction can be skipped.
		if prior := targets[name]; prior != nil && info.Equal(*prior) {
			if err := model.VerifyFile(record.Payload, record.Size, record.SHA256, io.Discard); err != nil {
				return fmt.Errorf("payload: %w", err)
			}
			return nil
		}
	}
	tmp, err := p.scratch()
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := bundle.ExtractVerified(context.Background(), record.Payload, filepath.Join(tmp, "game"), r, record.Size, record.SHA256); err != nil {
		return fmt.Errorf("payload: %w", err)
	}
	targets[r.Package()] = payload
	targets[name] = info
	p.pending = append(p.pending, object{info: payload, file: record.Payload}, object{info: info, data: data})
	return nil
}

// scratch prefers the repository's own volume for the multi-gigabyte trial
// extraction. The system temporary directory is often memory-backed.
func (p publisher) scratch() (string, error) {
	if tmp, err := os.MkdirTemp(p.repository, ".gdupdater-publish-"); err == nil {
		return tmp, nil
	}
	return os.MkdirTemp("", "gdupdater-publish-")
}

func reference(version int64, data []byte) *metadata.MetaFiles {
	sum := sha256.Sum256(data)
	return &metadata.MetaFiles{Length: int64(len(data)), Hashes: metadata.Hashes{"sha256": sum[:]}, Version: version}
}

func (p publisher) commit(version int64, targets *metadata.Metadata[metadata.TargetsType], dryRun bool) error {
	targets.Signed.Version = version
	targets.Signed.Expires = expiry(30)
	t, err := sign(p, metadata.TARGETS, targets)
	if err != nil {
		return err
	}
	if len(t) > metadataLimit {
		return errors.New("targets exceed client metadata limit")
	}
	snapshot := metadata.Snapshot(expiry(7))
	snapshot.Signed.Version = version
	snapshot.Signed.Meta["targets.json"] = reference(version, t)
	s, err := sign(p, metadata.SNAPSHOT, snapshot)
	if err != nil {
		return err
	}
	stamp := metadata.Timestamp(expiry(1))
	stamp.Signed.Version = version
	stamp.Signed.Meta["snapshot.json"] = reference(version, s)
	ts, err := sign(p, metadata.TIMESTAMP, stamp)
	if err != nil || dryRun {
		return err
	}
	for _, obj := range p.pending {
		if err := obj.store(p.repository); err != nil {
			return err
		}
	}
	if err := writeAtomic(p.metadataPath(version, metadata.TARGETS), t); err != nil {
		return err
	}
	if err := writeAtomic(p.metadataPath(version, metadata.SNAPSHOT), s); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(p.repository, "metadata", "timestamp.json"), ts)
}

type object struct {
	info *metadata.TargetFiles
	file string
	data []byte
}

func (obj object) store(repository string) error {
	dest := targetPath(repository, obj.info)
	hash := hex.EncodeToString(obj.info.Hashes["sha256"])
	if _, err := os.Lstat(dest); err == nil {
		return model.VerifyFile(dest, obj.info.Length, hash, io.Discard)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return replaceFile(dest, func(w io.Writer) error {
		if obj.file != "" {
			return model.VerifyFile(obj.file, obj.info.Length, hash, w)
		}
		_, err := w.Write(obj.data)
		return err
	})
}
