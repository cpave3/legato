package crispasr

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"
)

// ErrHashMismatch is a download whose bytes are not the pinned file's. It
// is deleted, never kept.
var ErrHashMismatch = errors.New("the download does not match its pinned SHA-256")

// Progress is how far a download has come: Done of Total bytes of the file
// Name.
type Progress struct {
	Name  string `json:"name"`
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
}

// Percent is how much of the file is down, 0 to 100.
func (p Progress) Percent() int {
	if p.Total <= 0 {
		return 0
	}
	return int(p.Done * 100 / p.Total)
}

// Fetcher downloads a pinned file to a path. A partial download is kept
// beside the path as <path>.part and resumed with a Range request; a failed
// request is tried again after a pause, up to Attempts times in all.
type Fetcher struct {
	// Client makes the requests; http.DefaultClient when nil. Redirects
	// are followed: what arrives is checked against the pin, wherever it
	// came from.
	Client *http.Client
	// Attempts is how many requests a download may take; 5 when 0.
	Attempts int
	// Pause is the wait before attempt n (from 1); 2s × n when nil.
	Pause func(n int) time.Duration
}

// Fetch downloads url to path, checked against size and sha256 (hex): only
// a file that matches is renamed to path. progress, when not nil, is called
// as bytes arrive.
func (f *Fetcher) Fetch(ctx context.Context, url, path string, size int64, sum string, progress func(Progress)) error {
	name := baseName(path)
	report := func(done int64) {
		if progress != nil {
			progress(Progress{Name: name, Done: done, Total: size})
		}
	}
	part := path + ".part"
	attempts := f.Attempts
	if attempts <= 0 {
		attempts = 5
	}
	var last error
	for n := 1; n <= attempts; n++ {
		if n > 1 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(f.pause(n - 1)):
			}
		}
		done, err := f.once(ctx, url, part, size, report)
		if err == nil && done == size {
			break
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			err = fmt.Errorf("the download ended at %d of %d bytes", done, size)
		}
		last = err
		if errors.Is(err, errTooLong) {
			// Bytes past the pinned size: whatever is in the part file is
			// not the pinned file. Start again.
			_ = os.Remove(part)
		}
		if n == attempts {
			return fmt.Errorf("downloading %s: %w", name, last)
		}
	}
	if err := CheckFile(part, size, sum); err != nil {
		_ = os.Remove(part)
		return fmt.Errorf("%s: %w", name, err)
	}
	return os.Rename(part, path)
}

func (f *Fetcher) pause(n int) time.Duration {
	if f.Pause != nil {
		return f.Pause(n)
	}
	return time.Duration(n) * 2 * time.Second
}

var errTooLong = errors.New("the server sent more bytes than the pinned file has")

// once makes one request, appending to part from where it ends, and returns
// how many bytes part holds after it.
func (f *Fetcher) once(ctx context.Context, url, part string, size int64, report func(int64)) (int64, error) {
	file, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	have, err := file.Seek(0, io.SeekEnd)
	if err != nil || have >= size {
		if have > size {
			err = errTooLong
		}
		report(have)
		return have, err
	}
	resp, err := f.request(ctx, url, have)
	if err != nil {
		return have, err
	}
	defer resp.Body.Close()
	if have, err = resume(file, resp, have); err != nil {
		return have, err
	}
	report(have)
	return copyBody(file, resp.Body, have, size, report)
}

// request asks for url from byte have on.
func (f *Fetcher) request(ctx context.Context, url string, have int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if have > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(have, 10)+"-")
	}
	client := f.Client
	if client == nil {
		client = http.DefaultClient
	}
	return client.Do(req)
}

// resume keeps the part's bytes when the server sent the rest, and starts
// the part again when it sent the whole file.
func resume(file *os.File, resp *http.Response, have int64) (int64, error) {
	switch {
	case resp.StatusCode == http.StatusPartialContent && have > 0:
		return have, nil
	case resp.StatusCode == http.StatusOK:
		if err := file.Truncate(0); err != nil {
			return have, err
		}
		_, err := file.Seek(0, io.SeekStart)
		return 0, err
	}
	return have, fmt.Errorf("%s answered %s", resp.Request.URL.Host, resp.Status)
}

// copyBody appends body to file, refusing bytes past size.
func copyBody(file *os.File, body io.Reader, have, size int64, report func(int64)) (int64, error) {
	buf := make([]byte, 256<<10)
	for {
		n, rerr := body.Read(buf)
		if have+int64(n) > size {
			return have, errTooLong
		}
		if _, err := file.Write(buf[:n]); err != nil {
			return have, err
		}
		have += int64(n)
		if n > 0 {
			report(have)
		}
		if rerr == io.EOF {
			return have, nil
		}
		if rerr != nil {
			return have, rerr
		}
	}
}

// CheckFile reports whether the file at path has size bytes and the
// SHA-256 sum (hex); ErrHashMismatch when not.
func CheckFile(path string, size int64, sum string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != size {
		return fmt.Errorf("%w: %d bytes, not %d", ErrHashMismatch, info.Size(), size)
	}
	got, err := hashReader(file)
	if err != nil {
		return err
	}
	if got != sum {
		return fmt.Errorf("%w: sha256 %s, not %s", ErrHashMismatch, got, sum)
	}
	return nil
}

func hashReader(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func baseName(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		if os.IsPathSeparator(path[i]) {
			return path[i+1:]
		}
	}
	return path
}
