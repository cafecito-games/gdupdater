// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package feed

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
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

// open returns a stream of the object starting at the returned offset. That
// offset is the requested one, or zero when the origin cannot resume.
func (s source) open(ctx context.Context, address string, offset int64) (io.ReadCloser, int64, error) {
	name, ok := strings.CutPrefix(address, s.base)
	if !ok || !fs.ValidPath(name) || strings.ContainsAny(name, `\:`) || name == "." {
		return nil, 0, errors.New("invalid repository object")
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if s.dir != "" {
		file, err := os.OpenInRoot(s.dir, name)
		if errors.Is(err, os.ErrNotExist) {
			return nil, 0, &metadata.ErrDownloadHTTP{StatusCode: http.StatusNotFound, URL: address}
		}
		if err != nil {
			return nil, 0, err
		}
		if _, err := file.Seek(offset, io.SeekStart); err != nil {
			file.Close()
			return nil, 0, err
		}
		return file, offset, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept-Encoding", "identity")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	client := http.Client{CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) > 3 || next.URL.Scheme != "https" || next.URL.User != nil || !strings.EqualFold(next.URL.Host, req.URL.Host) {
			return model.Error("untrusted", errors.New("redirect outside repository origin or too many redirects"))
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		if model.Code(err) == "untrusted" {
			return nil, 0, err
		}
		return nil, 0, model.Error("offline", err)
	}
	switch {
	case resp.StatusCode == http.StatusOK:
		return resp.Body, 0, nil
	case resp.StatusCode == http.StatusPartialContent && offset > 0 && strings.HasPrefix(resp.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", offset)):
		return resp.Body, offset, nil
	case offset > 0:
		// The origin rejected or misreported the range. Fetch the whole object.
		resp.Body.Close()
		return s.open(ctx, address, 0)
	}
	resp.Body.Close()
	return nil, 0, &metadata.ErrDownloadHTTP{StatusCode: resp.StatusCode, URL: address}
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
	r, _, err := f.open(ctx, address, 0)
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

// stallTimeout bounds a silent connection. A slow but live transfer of any
// length continues; an interrupted one resumes from its partial file.
var stallTimeout = 60 * time.Second

var errStalled = errors.New("download stalled")

type watched struct {
	reader io.Reader
	timer  *time.Timer
}

func (w watched) Read(p []byte) (int, error) {
	n, err := w.reader.Read(p)
	if n > 0 {
		w.timer.Reset(stallTimeout)
	}
	return n, err
}

// partial reopens the retained prefix of an interrupted download and returns
// its length and running digest. Anything unusable is replaced by a new file.
func (c *Candidate) partial(ctx context.Context, dest string) (*os.File, int64, hash.Hash, error) {
	digest := sha256.New()
	if info, err := os.Lstat(dest); err == nil && info.Mode().IsRegular() && info.Size() > 0 && info.Size() < c.Size {
		if file, err := os.OpenFile(dest, os.O_RDWR, 0); err == nil {
			n, err := io.Copy(digest, readerFunc(func(p []byte) (int, error) {
				if err := ctx.Err(); err != nil {
					return 0, err
				}
				return file.Read(p)
			}))
			if err == nil && n == info.Size() {
				return file, n, digest, nil
			}
			file.Close()
			if err := ctx.Err(); err != nil {
				return nil, 0, nil, err
			}
			digest.Reset()
		}
	}
	if err := os.Remove(dest); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil, err
	}
	file, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	return file, 0, digest, err
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// Download streams into a private file. An interrupted transfer leaves its
// prefix at dest, and the next call continues it with a range request. The
// authenticated length and SHA-256 cover the whole file, including any
// retained prefix, independently of HTTP headers. A rejected file is removed.
func (c *Candidate) Download(ctx context.Context, dest string, progress func(int64)) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	file, offset, digest, err := c.partial(ctx, dest)
	if err != nil {
		return classify(err)
	}
	keep := true
	defer func() {
		file.Close()
		if !keep {
			os.Remove(dest)
		}
	}()
	timer := time.AfterFunc(stallTimeout, func() { cancel(errStalled) })
	defer timer.Stop()
	r, start, err := c.source.open(ctx, c.address, offset)
	if err != nil {
		if context.Cause(ctx) == errStalled {
			return model.Error("offline", errStalled)
		}
		return classify(err)
	}
	defer r.Close()
	if start != offset {
		if err := file.Truncate(0); err != nil {
			return err
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		digest.Reset()
		offset = 0
	}
	counter := &countedWriter{written: offset, report: progress}
	n, err := io.Copy(io.MultiWriter(file, digest, counter), io.LimitReader(watched{r, timer}, c.Size-offset+1))
	n += offset
	// The transport can return EOF as cancellation closes the body. Honor
	// cancellation before interpreting a short read as an integrity failure.
	if cause := context.Cause(ctx); cause == errStalled {
		return model.Error("offline", cause)
	} else if cause != nil {
		return classify(ctx.Err())
	}
	if err != nil {
		var local *os.PathError
		if errors.As(err, &local) {
			return err
		}
		return model.Error("offline", err)
	}
	if n != c.Size || hex.EncodeToString(digest.Sum(nil)) != c.SHA256 {
		keep = false
		return model.Error("untrusted", fmt.Errorf("payload length or SHA-256 mismatch for build %d", c.Release.Build))
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return err
	}
	if progress != nil {
		progress(c.Size)
	}
	return nil
}
