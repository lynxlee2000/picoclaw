package logger

import (
	"bytes"
	"sync"
	"unicode/utf8"
)

const (
	defaultMemoryCapacity = 1024
	maxMemoryLineBytes    = 4 << 10
)

type logRing struct {
	mu    sync.Mutex
	lines []string
	next  int
	size  int
}

// EnableMemoryBuffer starts retaining recent log lines in memory.
// A non-positive capacity uses the default. Re-enabling at the same capacity retains history.
func EnableMemoryBuffer(capacity int) {
	if capacity <= 0 {
		capacity = defaultMemoryCapacity
	}
	mu.Lock()
	defer mu.Unlock()
	if memBuf == nil || len(memBuf.lines) != capacity {
		memBuf = &logRing{lines: make([]string, capacity)}
		rebuildOutputLocked()
	}
}

// RecentLogs returns the latest limit lines in chronological order.
// A non-positive limit returns all retained lines.
func RecentLogs(limit int) []string {
	mu.RLock()
	ring := memBuf
	mu.RUnlock()
	if ring == nil {
		return nil
	}
	ring.mu.Lock()
	defer ring.mu.Unlock()
	if limit <= 0 {
		limit = ring.size
	}
	count := min(limit, ring.size)
	lines := make([]string, count)
	start := (ring.next + len(ring.lines) - count) % len(ring.lines)
	copied := copy(lines, ring.lines[start:])
	copy(lines[copied:], ring.lines[:start])
	return lines
}

func (r *logRing) Write(p []byte) (int, error) {
	line := bytes.TrimRight(p, "\r\n")
	if len(line) > maxMemoryLineBytes {
		end := maxMemoryLineBytes
		for end > 0 && !utf8.RuneStart(line[end]) {
			end--
		}
		line = line[:end]
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines[r.next] = string(line)
	r.next = (r.next + 1) % len(r.lines)
	r.size = min(r.size+1, len(r.lines))
	return len(p), nil
}
