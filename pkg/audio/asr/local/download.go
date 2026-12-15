package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

const attempts = 3

func (s *storage) fetch(
	ctx context.Context,
	client *http.Client,
	a artifact,
	mirror string,
	base int64,
	report reportFunc,
) error {
	var err error
	for i := 0; i < attempts; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After((250 * time.Millisecond) << uint(i-1)):
			}
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		n, e := s.partialSize(a)
		if e != nil {
			return e
		}
		if n < a.Size {
			report(Downloading, base+n, 0)
			if err = s.checkSpace(a.Size - n); err != nil {
				return err
			}
			err = s.transfer(ctx, client, a, mirror, base, n, report)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if !errors.Is(err, errNetwork) {
					return err
				}
				continue
			}
		}
		report(Verifying, base+a.Size, 0)
		part := s.part(a)
		if err = checksum(ctx, part, a); err != nil {
			if !errors.Is(err, errChecksum) {
				return err
			}
			if e = os.Remove(part); e != nil {
				return e
			}
			report(Downloading, base, 0)
			continue
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = os.Rename(part, s.path(a)); err != nil {
			return err
		}
		info, statErr := fileInfo(s.path(a))
		if statErr != nil {
			return statErr
		}
		s.verified[s.path(a)] = info
		return nil
	}
	return err
}

// A stall timeout allows slow connections without a wall-clock limit on
// the entire model. Each retry starts at the bytes actually written to disk.
func (s *storage) transfer(
	ctx context.Context,
	client *http.Client,
	a artifact,
	mirror string,
	base, offset int64,
	report reportFunc,
) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	const stall = 45 * time.Second
	timer := time.AfterFunc(stall, cancel)
	defer timer.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url(mirror), nil)
	if err != nil {
		return fmt.Errorf("%w: build request: %w", errNetwork, err)
	}
	if req.URL.Scheme != "https" || req.URL.User != nil {
		return fmt.Errorf("%w: disallowed download URL scheme or credentials", errNetwork)
	}
	req.Header.Set("Accept-Encoding", "identity")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", errNetwork, err)
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		// A server ignoring Range returned a whole new representation.
		if offset != 0 {
			if spaceErr := s.checkSpace(a.Size - offset); spaceErr != nil {
				return spaceErr
			}
		}
		offset = 0
	case http.StatusPartialContent:
		if res.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", offset, a.Size-1, a.Size) {
			return fmt.Errorf("%w: unexpected content-range %q", errNetwork, res.Header.Get("Content-Range"))
		}
	case http.StatusRequestedRangeNotSatisfiable:
		if offset > 0 {
			if removeErr := os.Remove(s.part(a)); removeErr != nil {
				return removeErr
			}
		}
		return fmt.Errorf("%w: HTTP 416 range not satisfiable", errNetwork)
	default:
		return fmt.Errorf("%w: HTTP %d", errNetwork, res.StatusCode)
	}
	if res.ContentLength >= 0 && res.ContentLength != a.Size-offset {
		return fmt.Errorf("%w: unexpected content-length %d (want %d)", errNetwork, res.ContentLength, a.Size-offset)
	}
	flags := os.O_CREATE | os.O_WRONLY
	if offset == 0 {
		flags |= os.O_TRUNC
	} else {
		flags |= os.O_APPEND
	}
	f, err := os.OpenFile(s.part(a), flags, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	start := time.Now()
	last := start
	current := offset
	// Publish the precise persisted offset even when the user cancels
	// between progress ticks. A complete transfer next enters verification.
	defer func() {
		if current < a.Size {
			report(Downloading, base+current, 0)
		}
	}()
	buf := make([]byte, 128<<10)
	for {
		n, readErr := res.Body.Read(buf)
		if n > 0 {
			if int64(n) > a.Size-current {
				return fmt.Errorf("%w: response exceeded expected size", errNetwork)
			}
			timer.Reset(stall)
			if _, err = f.Write(buf[:n]); err != nil {
				return err
			}
			current += int64(n)
			if now := time.Now(); now.Sub(last) >= 200*time.Millisecond {
				speed := int64(float64(current-offset) / now.Sub(start).Seconds())
				report(Downloading, base+current, speed)
				last = now
			}
		}
		if ctx.Err() != nil {
			return fmt.Errorf("%w: %w", errNetwork, ctx.Err())
		}
		if readErr != nil {
			if readErr != io.EOF || current != a.Size {
				return fmt.Errorf("%w: %w", errNetwork, readErr)
			}
			return f.Sync()
		}
	}
}
