package controlapi

import (
	"archive/zip"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/logger"
	"github.com/sipeed/picoclaw/pkg/skills"
	"github.com/sipeed/picoclaw/pkg/utils"
)

func (s *server) mountSkillWrites(mux *http.ServeMux) {
	mu := &s.skillMu
	mux.HandleFunc("DELETE /v1/skills/{name}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if !s.skillWriteVersion(w, r) {
			return
		}
		info, ok := s.installedSkill(w, r, true)
		if !ok {
			return
		}
		if info.Source != "workspace" {
			problem(w, 403, "workspace_skill_required")
			return
		}
		installID := s.skillsLoader().InstallationID(info)
		name := filepath.Base(filepath.Dir(info.Path))
		if skills.ValidateSkillName(name) != nil {
			problem(w, 400, "invalid_skill_name")
			return
		}
		root, err := os.OpenRoot(s.options.Agent.GetConfig().WorkspacePath())
		if err != nil {
			s.problemDetail(
				w,
				http.StatusServiceUnavailable,
				"workspace_unavailable",
				"The workspace could not be opened.",
			)
			return
		}
		defer root.Close()
		target := filepath.Join("skills", name)
		dir, err := root.Lstat(target)
		if err != nil || !dir.IsDir() {
			s.problemDetail(w, http.StatusNotFound, "workspace_skill_not_found", "The workspace skill does not exist.")
			return
		}
		if err := root.RemoveAll(target); err != nil {
			s.problemDetail(
				w,
				http.StatusInternalServerError,
				"skill_delete_failed",
				"The workspace skill could not be removed.",
			)
			return
		}
		s.removeDisabledSkill(installID)
		s.publish(events.KindControlSkillsUpdated, map[string]string{"name": name})
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/skills/install", func(w http.ResponseWriter, r *http.Request) {
		if !s.skillWriteVersion(w, r) {
			return
		}
		var input struct {
			Registry string `json:"registry"`
			Slug     string `json:"slug"`
			Version  string `json:"version"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		cfg := s.options.Agent.GetConfig()
		if !cfg.Tools.InstallSkill.Enabled {
			s.problemDetail(w, http.StatusConflict, "skill_install_disabled", "Skill installation is disabled.")
			return
		}
		if input.Registry == "" {
			input.Registry = "clawhub"
		}
		registry := skills.NewRegistryManagerFromToolsConfig(cfg.Tools.Skills).GetRegistry(input.Registry)
		if registry == nil || skills.ValidateInstallTarget(input.Slug) != nil {
			s.problemDetail(
				w,
				http.StatusBadRequest,
				"invalid_skill_source",
				"Provide a configured registry and a valid skill slug.",
			)
			return
		}
		name, err := registry.ResolveInstallDirName(input.Slug)
		if err != nil || skills.ValidateSkillName(name) != nil {
			s.problemDetail(w, http.StatusBadRequest, "invalid_skill_name", "Provide a valid skill name.")
			return
		}
		var origin skills.OriginMeta
		s.stageSkill(w, r, mu, name, &origin, func(dir string) error {
			result, err := registry.DownloadAndInstall(r.Context(), input.Slug, input.Version, dir)
			if err != nil {
				return &skillDownloadError{err}
			}
			origin = skills.NewOriginMeta(registry, input.Slug, result.Version)
			if result.IsMalwareBlocked || result.IsSuspicious {
				return &configError{http.StatusForbidden, "skill_registry_flagged_content"}
			}
			return nil
		})
	})
	mux.HandleFunc("POST /v1/skills/import", func(w http.ResponseWriter, r *http.Request) {
		if !s.skillWriteVersion(w, r) {
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
				s.problemDetail(
					w,
					http.StatusRequestEntityTooLarge,
					"body_too_large",
					"Skill uploads are limited to 16 MiB.",
				)
				return
			}
			s.problemDetail(
				w,
				http.StatusBadRequest,
				"invalid_upload",
				"Provide a multipart upload with a ZIP or Markdown file.",
			)
			return
		}
		defer r.MultipartForm.RemoveAll()
		file, header, err := r.FormFile("file")
		if err != nil {
			s.problemDetail(
				w,
				http.StatusBadRequest,
				"skill_file_required",
				"The multipart upload must include a file field.",
			)
			return
		}
		defer file.Close()
		name := strings.TrimSpace(r.FormValue("name"))
		if name == "" {
			name = strings.ToLower(strings.TrimSuffix(header.Filename, filepath.Ext(header.Filename)))
		}
		if skills.ValidateSkillName(name) != nil {
			s.problemDetail(w, http.StatusBadRequest, "invalid_skill_name", "Provide a valid skill name.")
			return
		}
		origin := skills.NewOriginMeta(nil, "", "")
		s.stageSkill(w, r, mu, name, &origin, func(dir string) error {
			if strings.EqualFold(filepath.Ext(header.Filename), ".zip") {
				archive, err := os.CreateTemp("", "picobot-skill-*.zip")
				if err != nil {
					return err
				}
				defer os.Remove(archive.Name())
				_, err = io.Copy(archive, file)
				if err = errors.Join(err, archive.Close()); err != nil {
					return err
				}
				if err := utils.ExtractZipFile(archive.Name(), dir); err != nil {
					return &configError{http.StatusBadRequest, "invalid_skill_archive"}
				}
				return nil
			}
			if !strings.EqualFold(filepath.Ext(header.Filename), ".md") {
				return &configError{http.StatusBadRequest, "skill_file_must_be_markdown_or_zip"}
			}
			const maxSkillMarkdownBytes = 1 << 20
			content, err := io.ReadAll(io.LimitReader(file, maxSkillMarkdownBytes+1))
			if err != nil {
				return err
			}
			if len(content) > maxSkillMarkdownBytes {
				return &configError{http.StatusBadRequest, "invalid_skill_markdown"}
			}
			return os.WriteFile(filepath.Join(dir, "SKILL.md"), content, 0o600)
		})
	})
}

func (s *server) removeDisabledSkill(id string) {
	if id == "" {
		return
	}
	c := &s.config
	c.mu.Lock()
	defer c.mu.Unlock()
	current, security, err := c.snapshot()
	if err != nil {
		return
	}
	cfg, err := config.ParseControlConfigSnapshot(c.path, current, security)
	if err != nil {
		return
	}
	if !slices.Contains(cfg.DisabledSkills, id) {
		return
	}
	cfg.DisabledSkills = slices.DeleteFunc(cfg.DisabledSkills, func(k string) bool { return k == id })
	if err := s.commitCandidate(cfg, config.ConfigSnapshot{Data: current, Security: security}); err != nil {
		logger.WarnCF("controlapi", "Failed to remove deleted skill from disabled_skills", map[string]any{
			"skill_id": id,
			"error":    err.Error(),
		})
	}
}

func (s *server) stageSkill(w http.ResponseWriter, r *http.Request, mu *sync.Mutex, name string, origin *skills.OriginMeta, stage func(string) error) {
	root, openErr := os.OpenRoot(s.options.Agent.GetConfig().WorkspacePath())
	if openErr != nil {
		s.problemDetail(w, http.StatusServiceUnavailable, "workspace_unavailable", "The workspace could not be opened.")
		return
	}
	defer root.Close()
	if err := root.MkdirAll("skills", 0o700); err != nil {
		s.problemDetail(
			w,
			http.StatusInternalServerError,
			"skills_directory_failed",
			"The skills directory could not be created.",
		)
		return
	}
	staged := ".picobot-skill-" + rand.Text()
	if err := root.Mkdir(staged, 0o700); err != nil {
		s.problemDetail(w, http.StatusInternalServerError, "skill_stage_failed", "The skill could not be staged.")
		return
	}
	defer root.RemoveAll(staged)
	if err := stage(filepath.Join(root.Name(), staged)); err != nil {
		if download, ok := errors.AsType[*skillDownloadError](err); ok {
			s.problemDetail(w, http.StatusBadGateway, "skill_download_failed", download.Error())
			return
		}
		var apiErr *configError
		if errors.As(err, &apiErr) {
			s.problemDetail(w, apiErr.status, apiErr.code, strings.ReplaceAll(apiErr.code, "_", " "))
			return
		}
		s.problemDetail(w, http.StatusInternalServerError, "skill_stage_failed", "The skill could not be staged.")
		return
	}
	skillStage := staged
	if info, _ := root.Lstat(filepath.Join(staged, "SKILL.md")); info == nil {
		dir, err := root.Open(staged)
		if err != nil {
			s.problemDetail(w, http.StatusBadRequest, "invalid_skill", "The archive must contain a skill directory.")
			return
		}
		entries, err := dir.ReadDir(-1)
		_ = dir.Close()
		if err == nil && len(entries) == 1 && entries[0].IsDir() {
			skillStage = filepath.Join(staged, entries[0].Name())
		}
	}
	info, err := root.Lstat(filepath.Join(skillStage, "SKILL.md"))
	var invalid string
	switch {
	case err != nil || !info.Mode().IsRegular():
		invalid = "The package must contain SKILL.md at its root or inside a single folder."
	case info.Size() == 0:
		invalid = "SKILL.md is empty."
	case info.Size() > 1<<20:
		invalid = "SKILL.md exceeds the 1 MiB size limit."
	}
	if invalid != "" {
		s.problemDetail(w, http.StatusBadRequest, "invalid_skill_markdown", invalid)
		return
	}
	mu.Lock()
	defer mu.Unlock()
	if !s.skillWriteVersion(w, r) {
		return
	}
	entries := s.skillsLoader().ManagedSkills()
	if slices.ContainsFunc(entries, func(skill skills.SkillInfo) bool { return strings.EqualFold(skill.Name, name) }) {
		s.problemDetail(w, 409, "skill_name_conflict", "A skill named "+name+" is already installed.")
		return
	}
	if err := skills.CheckInstall(filepath.Join(root.Name(), skillStage, "SKILL.md"), name); err != nil {
		s.problemDetail(w, 400, "invalid_skill_markdown", err.Error())
		return
	}
	target := filepath.Join("skills", name)
	if _, err := root.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		s.problemDetail(
			w,
			http.StatusConflict,
			"skill_already_exists",
			"A workspace skill with this name already exists.",
		)
		return
	}
	if err := origin.Write(filepath.Join(root.Name(), skillStage)); err != nil {
		s.problemDetail(w, 500, "skill_origin_failed", "Could not save the installation source.")
		return
	}
	if err := root.Rename(skillStage, target); err != nil {
		s.problemDetail(
			w,
			http.StatusInternalServerError,
			"skill_activation_failed",
			"The staged skill could not be activated.",
		)
		return
	}
	s.publish(events.KindControlSkillsUpdated, map[string]string{"name": name})
	respond(w, http.StatusCreated, map[string]string{"name": name})
}

// Only expose the status, never registry response bodies, URLs or local paths.
type skillDownloadError struct{ cause error }

var registryStatus = regexp.MustCompile(`\bHTTP [1-5][0-9]{2}\b`)

func (e *skillDownloadError) Error() string {
	if status := registryStatus.FindString(e.cause.Error()); status != "" {
		return status
	}
	if err, ok := errors.AsType[net.Error](e.cause); ok {
		if err.Timeout() {
			return "Registry request timed out."
		}
		return "Could not connect to the registry."
	}
	if errors.Is(e.cause, zip.ErrFormat) {
		return "The registry returned an invalid ZIP archive."
	}
	if strings.Contains(e.cause.Error(), "download too large") {
		return "The archive exceeds the download size limit."
	}
	return "Could not download or unpack the skill archive."
}
