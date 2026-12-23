// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package feed

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/cafecito-games/gdupdater/internal/model"
	"github.com/theupdateframework/go-tuf/v2/metadata"
)

// source supports the same client workflow for a local publishing directory and HTTPS.
// A local source never interprets its input as a remote URL.
type source struct {
	base string
	dir  string
}

func repositorySource(repository string, localOK bool) (source, error) {
	if repository == "" {
		return source{}, errors.New("missing repository")
	}
	if localOK && !strings.Contains(repository, "://") {
		return source{base: "https://local.invalid/", dir: repository}, nil
	}
	u, err := url.Parse(repository)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return source{}, errors.New("expected HTTPS repository without credentials, query or fragment")
	}
	return source{base: strings.TrimRight(u.String(), "/") + "/"}, nil
}

func (s source) open(ctx context.Context, address string) (io.ReadCloser, error) {
	name, ok := strings.CutPrefix(address, s.base)
	if !ok || !fs.ValidPath(name) || strings.ContainsAny(name, `\:`) || name == "." {
		return nil, errors.New("invalid repository object")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.dir != "" {
		file, err := os.OpenInRoot(s.dir, name)
		if errors.Is(err, os.ErrNotExist) {
			return nil, &metadata.ErrDownloadHTTP{StatusCode: http.StatusNotFound, URL: address}
		}
		return file, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Encoding", "identity")
	client := http.Client{CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) > 3 || next.URL.Scheme != "https" || next.URL.User != nil || !strings.EqualFold(next.URL.Host, req.URL.Host) {
			return model.Error("untrusted", errors.New("redirect outside repository origin or too many redirects"))
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		if model.Code(err) == "untrusted" {
			return nil, err
		}
		return nil, model.Error("offline", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, &metadata.ErrDownloadHTTP{StatusCode: resp.StatusCode, URL: address}
	}
	return resp.Body, nil
}

// fetcher carries the caller's cancellation through go-tuf's context-free API.
type fetcher struct {
	ctx context.Context
	source
}

const metadataLimit = 5_000_000

// DownloadFile implements the go-tuf Fetcher for metadata and small descriptors.
func (f fetcher) DownloadFile(address string, limit int64, _ time.Duration) ([]byte, error) {
	if limit <= 0 || limit > metadataLimit {
		return nil, errors.New("invalid metadata size")
	}
	ctx, cancel := context.WithTimeout(f.ctx, 30*time.Second)
	defer cancel()
	r, err := f.open(ctx, address)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, model.Error("offline", err)
	}
	if int64(len(data)) > limit {
		return nil, errors.New("metadata exceeds download limit")
	}
	return data, nil
}

// go-tuf's DownloadTarget computes the consistent-snapshot URL but normally
// expects a complete []byte. Stop at the fetch boundary so a multi-GB payload
// can be streamed and checked against the authenticated TargetFiles instead.
type resolveURL struct{}

// DownloadFile returns the resolved URL without fetching any bytes.
func (resolveURL) DownloadFile(address string, _ int64, _ time.Duration) ([]byte, error) {
	return nil, resolved(address)
}

type resolved string

// Error identifies the intentional stop at the fetch boundary.
func (resolved) Error() string { return "streaming target" }

type countedWriter struct {
	written int64
	report  func(int64)
	last    time.Time
}

func (w *countedWriter) Write(p []byte) (int, error) {
	w.written += int64(len(p))
	if w.report != nil && time.Since(w.last) >= 100*time.Millisecond {
		w.last = time.Now()
		w.report(w.written)
	}
	return len(p), nil
}

// Download streams into a new, private file, removing it on any error. The
// authenticated length and SHA-256 apply independently of HTTP headers.
func (c *Candidate) Download(ctx context.Context, dest string, progress func(int64)) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Minute)
	defer cancel()
	r, err := c.source.open(ctx, c.address)
	if err != nil {
		return classify(err)
	}
	defer r.Close()
	file, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	complete := false
	defer func() {
		if !complete {
			file.Close()
			os.Remove(dest)
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, h, &countedWriter{report: progress}), io.LimitReader(r, c.Size+1))
	// The transport can return EOF as cancellation closes the body. Honor
	// cancellation before interpreting a short read as an integrity failure.
	if cause := ctx.Err(); cause != nil {
		return classify(cause)
	}
	if err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return model.Error("untrusted", errors.New("truncated payload"))
		}
		var local *os.PathError
		if errors.As(err, &local) {
			return err
		}
		return model.Error("offline", err)
	}
	if n != c.Size || hex.EncodeToString(h.Sum(nil)) != c.SHA256 {
		return model.Error("untrusted", fmt.Errorf("payload length or SHA-256 mismatch for build %d", c.Release.Build))
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	complete = true
	return nil
}
