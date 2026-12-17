package controlapi

import (
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (s *server) workspaceUpload(w http.ResponseWriter, r *http.Request) {
	upload, valid := protocol.PicoUploadPath(r.PathValue("id"), r.PathValue("name"))
	if !valid || !readableWorkspacePath(upload) {
		problem(w, http.StatusNotFound, "upload_not_found")
		return
	}
	file, info, err := openWorkspaceUpload(s.options.Agent.GetConfig().WorkspacePath(), upload)
	if err != nil {
		problem(w, http.StatusNotFound, "upload_not_found")
		return
	}
	defer file.Close()
	if info.Size() > protocol.MaxStreamFrameBytes {
		problem(w, http.StatusRequestEntityTooLarge, "upload_too_large")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, info.Name(), info.ModTime(), io.NewSectionReader(file, 0, info.Size()))
}

// Open each directory under its own root and reject symlinks at every level.
func openWorkspaceUpload(workspace, name string) (*os.File, fs.FileInfo, error) {
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = root.Close() }()
	for part := range strings.SplitSeq(path.Dir(name), "/") {
		info, statErr := root.Lstat(part)
		if statErr != nil || !info.IsDir() {
			return nil, nil, fs.ErrNotExist
		}
		next, openErr := root.OpenRoot(part)
		if openErr != nil {
			return nil, nil, openErr
		}
		opened, verifyErr := next.Stat(".")
		if verifyErr != nil || !os.SameFile(info, opened) {
			next.Close()
			return nil, nil, fs.ErrPermission
		}
		root.Close()
		root = next
	}
	base := path.Base(name)
	info, err := root.Lstat(base)
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil, fs.ErrNotExist
	}
	file, err := root.Open(base)
	if err != nil {
		return nil, nil, err
	}
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		file.Close()
		return nil, nil, fs.ErrPermission
	}
	return file, opened, nil
}
