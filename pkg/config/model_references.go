package config

import (
	"fmt"
	"slices"

	modeltypes "github.com/sipeed/picoclaw/pkg/modelregistry/types"
)

type ModelReference = modeltypes.ModelReference

// ModelReferences and release use exactly the same set of bindings. Paths
// are descriptive, never interpreted as arbitrary JSON pointers.
func (c *Config) ModelReferences() []ModelReference {
	refs := []ModelReference{}
	c.walkModelReferences(func(r ModelReference, _ func()) { refs = append(refs, r) })
	return refs
}

// ReleaseModelReference only mutates a private candidate after the entire
// (model, purpose, path) tuple has been checked against its current bindings.
func (c *Config) ReleaseModelReference(ref ModelReference) bool {
	var release func()
	c.walkModelReferences(func(current ModelReference, clear func()) {
		if ref == current {
			release = clear
		}
	})
	if release == nil {
		return false
	}
	release()
	return true
}

func (c *Config) walkModelReferences(visit func(ModelReference, func())) {
	one := func(id *string, purpose, path string, extra func()) {
		if *id == "" {
			return
		}
		visit(ModelReference{ModelID: *id, Purpose: purpose, Path: path}, func() {
			*id = ""
			if extra != nil {
				extra()
			}
		})
	}
	many := func(ids *[]string, purpose, path string) {
		for i, id := range *ids {
			if id != "" {
				visit(ModelReference{ModelID: id, Purpose: purpose, Path: fmt.Sprintf("%s[%d]", path, i)}, func() {
					*ids = slices.Delete(slices.Clone(*ids), i, i+1)
				})
			}
		}
	}
	d := &c.Agents.Defaults
	one(&d.ModelName, PurposeChat, "agents.defaults.model_name", func() { d.ModelFallbacks = nil })
	many(&d.ModelFallbacks, PurposeChat, "agents.defaults.model_fallbacks")
	many(&d.ImageModelFallbacks, PurposeVision, "agents.defaults.image_model_fallbacks")
	one(&d.Auxiliary.Title, PurposeChat, "agents.defaults.auxiliary.title", nil)
	one(&d.Auxiliary.Compaction, PurposeChat, "agents.defaults.auxiliary.compaction", nil)
	one(&d.Auxiliary.Vision, PurposeVision, "agents.defaults.auxiliary.vision", func() { d.ImageModelFallbacks = nil })
	if d.Routing != nil {
		one(&d.Routing.LightModel, PurposeChat, "agents.defaults.routing.light_model", func() { d.Routing.Enabled = false })
	}
	for i, a := range c.Agents.List {
		agent := func(m *AgentModelConfig, path string) {
			if m == nil {
				return
			}
			one(&m.Primary, PurposeChat, path+".primary", nil)
			many(&m.Fallbacks, PurposeChat, path+".fallbacks")
		}
		agent(a.Model, fmt.Sprintf("agents.list[%d].model", i))
		if a.Subagents != nil {
			agent(a.Subagents.Model, fmt.Sprintf("agents.list[%d].subagents.model", i))
		}
	}
	if c.ModelRegistry != nil {
		for i := range c.ModelRegistry.Models {
			many(&c.ModelRegistry.Models[i].Fallbacks, PurposeChat, fmt.Sprintf("model_registry.models[%d].fallbacks", i))
		}
	}
	one(&c.Tools.ImageGenerate.ModelName, PurposeImage, "tools.image_generate.model_name", func() { c.Tools.ImageGenerate.Enabled = false })
	one(&c.Tools.LoadVideo.ModelName, PurposeVideo, "tools.load_video.model_name", func() { c.Tools.LoadVideo.Enabled = false })
	one(&c.Voice.ModelName, PurposeASR, "voice.model_name", nil)
	one(&c.Voice.TTSModelName, PurposeTTS, "voice.tts_model_name", nil)
	one(&c.Evolution.Model, PurposeChat, "evolution.model", nil)
}

func (c *Config) ReferencesTo(ids ...string) []ModelReference {
	refs := c.ModelReferences()
	return slices.DeleteFunc(refs, func(ref ModelReference) bool { return !slices.Contains(ids, ref.ModelID) })
}

func (c *Config) clearObsoleteSelections() {
	d := &c.Agents.Defaults
	d.ModelName = ""
	d.ModelFallbacks = nil
	d.ImageModelFallbacks = nil
	d.Auxiliary = AuxiliaryModels{}
	if d.Routing != nil {
		d.Routing.LightModel = ""
	}
	for i := range c.Agents.List {
		a := &c.Agents.List[i]
		a.Model = nil
		if a.Subagents != nil {
			a.Subagents.Model = nil
		}
	}
	c.Tools.ImageGenerate.ModelName = ""
	c.Tools.ImageGenerate.Enabled = false
	c.Tools.LoadVideo.ModelName = ""
	c.Voice.ModelName = ""
	c.Voice.TTSModelName = ""
	c.Evolution.Model = ""
}
