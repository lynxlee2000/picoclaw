package skills

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/sipeed/picoclaw/pkg/fileutil"
)

// OriginMeta tracks which registry a skill was installed from.
type OriginMeta struct {
	Version          int    `json:"version"`
	OriginKind       string `json:"origin_kind,omitempty"`
	Registry         string `json:"registry"`
	Slug             string `json:"slug"`
	RegistryURL      string `json:"registry_url,omitempty"`
	InstalledVersion string `json:"installed_version"`
	InstalledAt      int64  `json:"installed_at"`
}

func NewOriginMeta(registry SkillRegistry, slug, version string) OriginMeta {
	normalizedSlug, registryURL := BuildInstallMetadataForRegistryInstance(registry, slug, version)
	registryName, kind := "", "manual"
	if registry != nil {
		registryName, kind = registry.Name(), "third_party"
	}

	return OriginMeta{
		Version:          1,
		OriginKind:       kind,
		Registry:         registryName,
		Slug:             normalizedSlug,
		RegistryURL:      registryURL,
		InstalledVersion: version,
		InstalledAt:      time.Now().UnixMilli(),
	}
}

func (meta OriginMeta) Write(targetDir string) error {
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}

	// Use unified atomic write utility with explicit sync for flash storage reliability.
	return fileutil.WriteFileAtomic(filepath.Join(targetDir, ".skill-origin.json"), data, 0o600)
}

// ReadOriginMeta reads optional local provenance without following a package symlink.
func ReadOriginMeta(skillPath string) OriginMeta {
	root, err := os.OpenRoot(filepath.Dir(skillPath))
	if err != nil {
		return OriginMeta{}
	}
	defer root.Close()
	f, err := root.Open(".skill-origin.json")
	if err != nil {
		return OriginMeta{}
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > 16<<10 {
		return OriginMeta{}
	}
	data, err := io.ReadAll(io.LimitReader(f, 16<<10+1))
	var meta OriginMeta
	if err != nil || len(data) > 16<<10 || json.Unmarshal(data, &meta) != nil || meta.Version != 1 {
		return OriginMeta{}
	}
	return meta
}
