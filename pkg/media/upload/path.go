// Package upload validates the portable workspace references shared by
// upload writers and transcript readers.
package upload

import (
	"regexp"
	"strings"
)

const Directory = ".artifacts/uploads"

var uploadID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Path accepts only the ID and basename produced by the Pico uploader.
func Path(id, name string) (string, bool) {
	if !uploadID.MatchString(id) || name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\:\x00") {
		return "", false
	}
	return Directory + "/" + id + "/" + name, true
}

// Parts validates a persisted upload reference and extracts its public identity.
// The stored path may be absolute and may have come from a different OS.
func Parts(storedPath string) (string, string, bool) {
	normalized := "/" + strings.ReplaceAll(storedPath, "\\", "/")
	prefix := "/" + Directory + "/"
	start := strings.LastIndex(normalized, prefix)
	if start < 0 {
		return "", "", false
	}
	id, name, ok := strings.Cut(normalized[start+len(prefix):], "/")
	if _, valid := Path(id, name); !ok || !valid {
		return "", "", false
	}
	return id, name, true
}
