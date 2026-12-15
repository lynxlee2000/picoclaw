package controlapi

import (
	"crypto/rand"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/events"
	fstools "github.com/sipeed/picoclaw/pkg/tools/fs"
)

var personaFiles = []string{"AGENT.md", "AGENTS.md", "SOUL.md", "IDENTITY.md", "USER.md", "HEARTBEAT.md"}

func writableWorkspacePath(name string) bool {
	return fs.ValidPath(name) && !strings.ContainsAny(name, "\\:") && (slices.Contains(personaFiles, name) ||
		(path.Dir(name) == "memory" && path.Ext(name) == ".md" && !strings.HasPrefix(path.Base(name), ".")))
}

const workspacePreviewBytes = 384 << 10

func readableWorkspacePath(name string) bool {
	if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:") {
		return false
	}
	for part := range strings.SplitSeq(strings.ToLower(name), "/") {
		switch part {
		case ".git", ".ssh", "sessions", "state", "cron", ".env", ".netrc", ".npmrc",
			".security.yml", "control-tokens.json", "credentials.json", "id_rsa", "id_ed25519":
			return false
		}
		if strings.HasPrefix(part, ".env.") || strings.Contains(part, ".db-") ||
			strings.HasSuffix(part, ".db") || strings.HasSuffix(part, ".sqlite") ||
			strings.HasSuffix(part, ".sqlite3") || strings.HasSuffix(part, ".key") ||
			strings.HasSuffix(part, ".pem") || strings.HasSuffix(part, ".p12") ||
			strings.HasSuffix(part, ".pfx") {
			return false
		}
	}
	return true
}

func (s *server) mountWorkspace(mux *http.ServeMux) {
	var locks [32]sync.Mutex
	mux.HandleFunc("GET /v1/workspace/files", func(w http.ResponseWriter, r *http.Request) {
		root, err := os.OpenRoot(s.options.Agent.GetConfig().WorkspacePath())
		if err != nil {
			s.problemDetail(w, http.StatusServiceUnavailable, "workspace_unavailable", err.Error())
			return
		}
		defer root.Close()
		files := make([]string, 0)
		for _, name := range personaFiles {
			if info, err := root.Stat(name); err == nil && info.Mode().IsRegular() {
				files = append(files, name)
			}
		}
		if memory, err := fs.ReadDir(root.FS(), "memory"); err == nil {
			for _, f := range memory {
				name := "memory/" + f.Name()
				if f.Type().IsRegular() && writableWorkspacePath(name) {
					files = append(files, name)
				}
			}
		}
		respond(w, http.StatusOK, files)
	})
	content := func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("path")
		writing := r.Method == http.MethodPut
		if !readableWorkspacePath(name) || (writing && !writableWorkspacePath(name)) {
			s.problemDetail(
				w,
				http.StatusForbidden,
				"path_forbidden",
				"This workspace path is unavailable for this operation.",
			)
			return
		}
		var doc struct {
			Content *string `json:"content"`
		}
		if writing {
			if !readJSON(w, r, &doc) {
				return
			}
			if doc.Content == nil || strings.ContainsRune(*doc.Content, 0) {
				s.problemDetail(w, http.StatusBadRequest, "content_required", "Provide text content for this file.")
				return
			}
		}

		workspace := s.options.Agent.GetConfig().WorkspacePath()
		root, err := os.OpenRoot(workspace)
		if err != nil {
			s.problemDetail(w, http.StatusServiceUnavailable, "workspace_unavailable", err.Error())
			return
		}
		defer root.Close()
		resolved, err := resolveWorkspacePath(workspace, name)
		if err != nil || (writing && resolved != name) {
			s.problemDetail(
				w,
				http.StatusForbidden,
				"path_unreadable",
				"The path must resolve to an allowed workspace file.",
			)
			return
		}
		hash := fnv.New32a()
		_, _ = io.WriteString(hash, strings.ToLower(resolved))
		mu := &locks[hash.Sum32()%uint32(len(locks))]
		mu.Lock()
		defer mu.Unlock()

		data, info, err := readWorkspace(root, resolved)
		missing := errors.Is(err, fs.ErrNotExist)
		if err != nil && !missing {
			s.problemDetail(w, http.StatusForbidden, "path_unreadable", err.Error())
			return
		}
		etag := workspaceETag(data, info)
		w.Header().Set("ETag", etag)
		if !writing {
			if missing {
				s.problemDetail(w, http.StatusNotFound, "file_not_found", "The workspace file does not exist.")
				return
			}
			text, truncated, ok := workspacePreview(data)
			if !ok {
				s.problemDetail(
					w,
					http.StatusForbidden,
					"path_unreadable",
					"The workspace file must contain UTF-8 text.",
				)
				return
			}
			respond(w, http.StatusOK, protocol.WorkspaceFileContent{Path: name, Content: text, Truncated: truncated})
			return
		}
		if match := r.Header.Get("If-Match"); match != "" && match != etag {
			s.problemDetail(
				w,
				http.StatusPreconditionFailed,
				"workspace_file_changed",
				"The workspace file has changed.",
			)
			return
		}
		if writeErr := writeWorkspace(root, name, []byte(*doc.Content)); writeErr != nil {
			s.problemDetail(w, http.StatusInternalServerError, "workspace_write_failed", writeErr.Error())
			return
		}
		info, err = root.Stat(name)
		if err == nil {
			w.Header().Set("ETag", workspaceETag([]byte(*doc.Content), info))
		} else {
			w.Header().Del("ETag")
		}
		s.publish(events.KindControlWorkspaceUpdated, map[string]string{"path": name})
		w.WriteHeader(http.StatusNoContent)
	}
	mux.HandleFunc("GET /v1/workspace/files/content", content)
	mux.HandleFunc("PUT /v1/workspace/files/content", content)
	mux.HandleFunc("GET "+protocol.PicoUploadsRoute+"{id}/{name}", s.workspaceUpload)
}

func resolveWorkspacePath(workspace, name string) (string, error) {
	target, err := fstools.ValidateReadablePathWithAllowPaths(name, workspace, true, nil)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(target)
	if errors.Is(err, fs.ErrNotExist) {
		return name, nil
	}
	if err != nil {
		return "", err
	}
	base, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return "", err
	}
	base, err = filepath.Abs(base)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(base, resolved)
	rel = filepath.ToSlash(rel)
	if err != nil || !readableWorkspacePath(rel) {
		return "", fs.ErrPermission
	}
	return rel, nil
}

func readWorkspace(root *os.Root, name string) ([]byte, fs.FileInfo, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fs.ErrPermission
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fs.ErrPermission
	}
	data, err := io.ReadAll(io.LimitReader(f, workspacePreviewBytes+1))
	return data, info, err
}

func workspaceETag(data []byte, info fs.FileInfo) string {
	if info == nil {
		return `"file-missing"`
	}
	value := string(data[:min(len(data), workspacePreviewBytes+1)])
	if len(value) > workspacePreviewBytes {
		// Include metadata for bytes beyond the preview window.
		value += fmt.Sprintf(":%d:%d", info.Size(), info.ModTime().UnixNano())
	}
	return `"file-` + tokenHash(value)[:16] + `"`
}

func workspacePreview(data []byte) (text string, truncated, valid bool) {
	truncated = len(data) > workspacePreviewBytes
	if truncated {
		end := workspacePreviewBytes
		for end > 0 && !utf8.RuneStart(data[end]) {
			end--
		}
		data = data[:end]
	}
	text = string(data)
	return text, truncated, utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

func writeWorkspace(root *os.Root, name string, data []byte) error {
	dir := path.Dir(name)
	if dir != "." {
		if err := root.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		info, err := root.Lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fs.ErrPermission
		}
		parent, err := root.OpenRoot(dir)
		if err != nil {
			return err
		}
		defer parent.Close()
		opened, err := parent.Stat(".")
		if err != nil || !os.SameFile(info, opened) {
			return fs.ErrPermission
		}
		root, name = parent, path.Base(name)
	}
	temp := ".picobot-" + rand.Text()
	f, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer root.Remove(temp)
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return root.Rename(temp, name)
}
