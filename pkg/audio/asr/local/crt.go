package local

import (
	"archive/zip"
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/sipeed/picoclaw/pkg/fileutil"
)

// Only the three release DLLs imported by the pinned engine.
var crtFiles = [...]string{"vcruntime140.dll", "vcruntime140_1.dll", "msvcp140.dll"}

// The pinned VSIX stores DLL version 14.44.35211.0 under the MSVC
// directory 14.44.35112. Do not derive this path from the DLL version.
const crtBase = "Contents/VC/Redist/MSVC/14.44.35112/x64/Microsoft.VC143.CRT/"

func stageCRT(path, dir string, a artifact) error {
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return errors.New("invalid private CRT directory")
	}
	data, err := verifiedArchive(path, a)
	if err != nil {
		return err
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	for _, name := range crtFiles {
		dll, err := fs.ReadFile(archive, crtBase+name)
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, name)
		info, err := fileInfo(dst)
		if err != nil {
			return err
		}
		if info != nil && info.Size() == int64(len(dll)) {
			if existing, readErr := os.ReadFile(dst); readErr == nil && bytes.Equal(existing, dll) {
				continue
			}
		}
		if err = fileutil.WriteFileAtomic(dst, dll, 0o700); err != nil {
			return err
		}
	}
	return nil
}
