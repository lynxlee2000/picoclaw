package controlapi

import (
	"net/http"
	"slices"
	"strconv"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/modelregistry"
	"github.com/sipeed/picoclaw/pkg/skills"
)

type managedSkill struct {
	skills.SkillInfo
	OriginKind string `json:"origin_kind,omitempty"`
	Registry   string `json:"registry_name,omitempty"`
	Slug       string `json:"slug,omitempty"`
	Version    string `json:"installed_version,omitempty"`
	ID         string `json:"id"`
	Revision   string `json:"revision"`
	Enabled    bool   `json:"enabled"`
	CanDelete  bool   `json:"can_delete"`
	HasLogo    bool   `json:"has_logo,omitempty"`
}

func skillRevision(id, raw string, logo skills.SkillLogo, hasLogo bool) string {
	if !hasLogo {
		return tokenHash(id + raw)
	}
	return tokenHash(id + raw + "\x00" + logo.ContentType + "\x00" + string(logo.Data))
}

func (s *server) listManagedSkills(w http.ResponseWriter, r *http.Request) {
	cfg := s.readConfig(w)
	if cfg == nil {
		return
	}
	loader := s.skillsLoader()
	items := []managedSkill{}
	for _, info := range loader.ManagedSkills() {
		id := loader.InstallationID(info)
		raw, _ := loader.RawContent(info)
		logo, hasLogo := loader.SkillLogo(info)
		item := managedSkill{
			SkillInfo: info,
			ID:        id,
			Revision:  skillRevision(id, raw, logo, hasLogo),
			Enabled:   !slices.Contains(cfg.DisabledSkills, id),
			CanDelete: info.Source == "workspace" && hasScope(principalFrom(r).Device, "admin"),
			HasLogo:   hasLogo,
		}
		if info.Source == "workspace" || info.Source == "global" {
			meta := skills.ReadOriginMeta(info.Path)
			item.OriginKind, item.Registry, item.Slug, item.Version = meta.OriginKind, meta.Registry, meta.Slug, meta.InstalledVersion
		}
		item.Path = ""
		items = append(items, item)
	}
	respond(w, 200, items)
}

func (s *server) installedSkill(w http.ResponseWriter, r *http.Request, requireVersion bool) (skills.SkillInfo, bool) {
	info, _, _, ok := s.installedSkillWithLogo(w, r, requireVersion)
	return info, ok
}

func (s *server) installedSkillWithLogo(w http.ResponseWriter, r *http.Request, requireVersion bool) (skills.SkillInfo, skills.SkillLogo, bool, bool) {
	loader := s.skillsLoader()
	query := r.URL.Query()
	name := r.PathValue("name")
	wantVersion := requireVersion || query.Has("id")
	wantID := query.Get("id")
	wantSource := query.Get("source")
	wantRevision := query.Get("revision")

	nameMatched := false
	for _, info := range loader.ManagedSkills() {
		if info.Name != name {
			continue
		}
		nameMatched = true
		if !wantVersion {
			return info, skills.SkillLogo{}, false, true
		}
		id := loader.InstallationID(info)
		if id != wantID || info.Source != wantSource {
			continue
		}
		raw, ok := loader.RawContent(info)
		logo, hasLogo := loader.SkillLogo(info)
		if !ok || skillRevision(id, raw, logo, hasLogo) != wantRevision {
			problem(w, 409, "skill_changed")
			return skills.SkillInfo{}, skills.SkillLogo{}, false, false
		}
		return info, logo, hasLogo, true
	}
	if nameMatched && wantVersion {
		problem(w, 409, "skill_changed")
		return skills.SkillInfo{}, skills.SkillLogo{}, false, false
	}
	problem(w, 404, "skill_not_found")
	return skills.SkillInfo{}, skills.SkillLogo{}, false, false
}

func (s *server) skillLogo(w http.ResponseWriter, r *http.Request) {
	info, logo, hasLogo, ok := s.installedSkillWithLogo(w, r, false)
	if !ok {
		return
	}
	if !hasLogo && !r.URL.Query().Has("id") {
		logo, hasLogo = s.skillsLoader().SkillLogo(info)
	}
	if !hasLogo {
		problem(w, http.StatusNotFound, "skill_logo_not_found")
		return
	}
	w.Header().Set("Content-Type", logo.ContentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if logo.ContentType == "image/svg+xml" {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(logo.Data)
}

func (s *server) skillContent(w http.ResponseWriter, r *http.Request) {
	info, ok := s.installedSkill(w, r, false)
	if !ok {
		return
	}
	body, ok := s.skillsLoader().RawContent(info)
	if !ok {
		problem(w, 404, "skill_not_found")
		return
	}
	respond(w, 200, map[string]string{"name": info.Name, "content": body, "body": skills.MarkdownBody(body), "source": info.Source, "description": info.Description})
}

func (s *server) enableSkill(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Enabled == nil {
		problem(w, 400, "enabled_required")
		return
	}
	s.skillMu.Lock()
	defer s.skillMu.Unlock()
	info, ok := s.installedSkill(w, r, true)
	if !ok {
		return
	}
	id := s.skillsLoader().InstallationID(info)
	s.applyConfig(w, r, func(c *config.Config) error {
		if c.WorkspacePath() != s.options.Agent.GetConfig().WorkspacePath() {
			return modelregistry.Conflict("skill_changed", nil)
		}
		c.DisabledSkills = slices.DeleteFunc(c.DisabledSkills, func(k string) bool { return k == id })
		if !*in.Enabled {
			c.DisabledSkills = append(c.DisabledSkills, id)
		}
		return nil
	})
}
func (s *server) skillWriteVersion(w http.ResponseWriter, r *http.Request) bool {
	c := &s.config
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, _, err := c.snapshot(); err != nil {
		problem(w, 500, "config_read_failed")
		return false
	}
	match, rev := r.Header.Get("If-Match"), r.URL.Query().Get("expected_version")
	if match == "" && rev == "" {
		problem(w, 428, "config_revision_required")
		return false
	}
	if match != "" && match != c.etag || rev != "" && rev != strconv.FormatUint(c.version, 10) {
		w.Header().Set("ETag", c.etag)
		respond(w, 412, map[string]any{"error": "config_changed", "version": c.version, "etag": c.etag})
		return false
	}
	if c.pending != nil {
		problem(w, 409, "reload_in_progress")
		return false
	}
	return true
}
