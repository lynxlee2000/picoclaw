package memory

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/usage"
)

// SessionFileBase returns the sanitized filename stem shared by a session's
// JSONL history and metadata files.
func SessionFileBase(sessionKey string) string {
	return sanitizeKey(sessionKey)
}

func validSessionFileBase(base string) bool {
	if base == "" || base == "." || base == ".." {
		return false
	}
	if strings.ContainsAny(base, "/\\\x00") {
		return false
	}
	return filepath.Base(base) == base
}

func sessionBasePath(dir, sessionKey string) string {
	base := SessionFileBase(sessionKey)
	if !validSessionFileBase(base) {
		return filepath.Join(dir, "_invalid_session_")
	}
	return filepath.Join(dir, base)
}

// sessionFile is one session of a sessions directory.
type sessionFile struct {
	key       string
	meta      SessionMeta
	jsonlPath string
}

// readSessionFiles lists the sessions of a directory from their metadata files.
// A missing directory holds no sessions.
func readSessionFiles(dir string) ([]sessionFile, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("memory: read session directory: %w", err)
	}

	var files []sessionFile
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".meta.json") {
			continue
		}
		metaPath := filepath.Join(dir, entry.Name())
		meta, _, readErr := readMetaFile(metaPath)
		if readErr != nil {
			log.Printf("memory: skipping metadata %s: %v", entry.Name(), readErr)
			continue
		}
		if meta.Key == "" {
			continue
		}
		files = append(files, sessionFile{
			key:       meta.Key,
			meta:      meta,
			jsonlPath: strings.TrimSuffix(metaPath, ".meta.json") + ".jsonl",
		})
	}
	return files, nil
}

// The first entry in a replacement log names its generation. The marker
// is part of an ordinary JSONL entry, so source positions do not shift.
type journalManifest struct {
	SessionMeta
	Previous *SessionMeta `json:"previous,omitempty"`
}

func (m journalManifest) selectJournal(path string) (SessionMeta, error) {
	if m.Previous == nil {
		return m.SessionMeta, nil
	}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return *m.Previous, nil
	}
	if err != nil {
		return SessionMeta{}, err
	}
	defer f.Close()
	var first struct {
		Generation string `json:"journal_generation"`
	}
	err = json.NewDecoder(io.LimitReader(f, maxLineSize)).Decode(&first)
	if err == nil && first.Generation == m.HistoryEpoch || err == io.EOF && m.JournalBytes == 0 {
		return m.SessionMeta, nil
	}
	return *m.Previous, nil
}

// A file with malformed JSON still exists. Directory walks can skip
// corrupt entries while surfacing filesystem errors.
func readMetaFile(path string) (SessionMeta, bool, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return SessionMeta{}, false, nil
	}
	if err != nil {
		return SessionMeta{}, false, fmt.Errorf("memory: read meta: %w", err)
	}
	var manifest journalManifest
	if err = json.Unmarshal(data, &manifest); err != nil {
		return SessionMeta{}, true, fmt.Errorf("memory: decode meta: %w", err)
	}
	meta, err := manifest.selectJournal(strings.TrimSuffix(path, ".meta.json") + ".jsonl")
	return meta, true, err
}

// ReadSessionMeta reads the metadata of sessionKey from dir. A missing file is
// not an error: hasMeta is false. Zero timestamps are filled from the JSONL
// modification time so callers do not need a second stat for sessions written
// before timestamps were tracked.
func ReadSessionMeta(dir, sessionKey string) (SessionMeta, bool, error) {
	if !validSessionFileBase(SessionFileBase(sessionKey)) {
		return SessionMeta{}, false, nil
	}
	base := sessionBasePath(dir, sessionKey)
	meta, hasMeta, err := readMetaFile(base + ".meta.json")
	if err != nil {
		return SessionMeta{}, hasMeta, err
	}
	if meta.CreatedAt.IsZero() || meta.UpdatedAt.IsZero() {
		if info, statErr := os.Stat(base + ".jsonl"); statErr == nil {
			if meta.CreatedAt.IsZero() {
				meta.CreatedAt = info.ModTime()
			}
			if meta.UpdatedAt.IsZero() {
				meta.UpdatedAt = info.ModTime()
			}
		}
	}
	return meta, hasMeta, nil
}

// ReadSessionMessages returns the retained messages of sessionKey. found
// reports whether the JSONL file exists: cleared sessions keep an empty file
// and are still found, while a missing file is not an error.
func ReadSessionMessages(
	dir, sessionKey string, skip int,
) ([]providers.Message, bool, error) {
	if !validSessionFileBase(SessionFileBase(sessionKey)) {
		return nil, false, nil
	}
	return readMessagesFile(sessionBasePath(dir, sessionKey)+".jsonl", skip)
}

// SessionUsageFor returns the cumulative usage recorded for sessionKey. It
// reads the counters from metadata or, for sessions written before counters
// existed, streams the JSONL file. It never rewrites the session.
func SessionUsageFor(dir, sessionKey string) (usage.Summary, error) {
	if !validSessionFileBase(SessionFileBase(sessionKey)) {
		return usage.Summary{}, nil
	}
	meta, _, err := ReadSessionMeta(dir, sessionKey)
	if err != nil {
		return usage.Summary{}, err
	}

	jsonlPath := sessionBasePath(dir, sessionKey) + ".jsonl"
	if !meta.UsageTracked {
		if _, statErr := os.Stat(jsonlPath); os.IsNotExist(statErr) {
			return usage.Summary{}, nil
		}
	}
	return usageOf(jsonlPath, meta), nil
}
