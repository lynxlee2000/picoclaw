package controlapi

import (
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/sipeed/picoclaw/pkg/events"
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
		s.stageSkill(w, r, mu, name, func(dir string) error {
			result, err := registry.DownloadAndInstall(r.Context(), input.Slug, input.Version, dir)
			if err != nil {
				return &configError{http.StatusBadGateway, "skill_download_failed"}
			}
			if result.IsMalwareBlocked || result.IsSuspicious {
				return &configError{http.StatusForbidden, "skill_registry_flagged_content"}
			}
			return nil
		})
	})
	mux.HandleFunc("POST /v1/skills/import", func(w http.ResponseWriter, r *http.Request) {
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
		s.stageSkill(w, r, mu, name, func(dir string) error {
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
			content, err := io.ReadAll(file)
			if err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, "SKILL.md"), content, 0o600)
		})
	})
}

func (s *server) stageSkill(w http.ResponseWriter, r *http.Request, mu *sync.Mutex, name string, stage func(string) error) {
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
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 1<<20 {
		s.problemDetail(w, http.StatusBadRequest, "invalid_skill_markdown", "The skill must contain a valid SKILL.md.")
		return
	}
	mu.Lock()
	defer mu.Unlock()
	if !s.skillWriteVersion(w, r) {
		return
	}
	entries := s.skillsLoader().ManagedSkills()
	if slices.ContainsFunc(entries, func(skill skills.SkillInfo) bool { return strings.EqualFold(skill.Name, name) }) {
		problem(w, 409, "skill_name_conflict")
		return
	}
	if err := skills.CheckInstall(filepath.Join(root.Name(), skillStage, "SKILL.md"), name); err != nil {
		problem(w, 400, "invalid_skill_markdown")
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
