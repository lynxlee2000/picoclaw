package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"gopkg.in/yaml.v3"
)

// CheckBinding is the last check at the point of dispatch. A reload may
// still be draining old providers after a credential revocation or a new
// catalog denial has committed. Do not start new requests with stale grants.
// Injected providers and uncommitted candidates have no backing config file.
func (m *ModelConfig) CheckBinding(purpose string) error {
	a := m.Account
	if a == nil || a.ConfigPath == "" || a.Revision == 0 {
		return nil
	}
	data, err := readConfigData(a.ConfigPath)
	if err != nil {
		return errors.New("cannot verify account binding")
	}
	if SnapshotVersion(data) == a.Revision {
		return nil
	}
	var stored struct {
		Registry *ModelRegistry `json:"model_registry"`
	}
	if err := json.Unmarshal(data, &stored); err != nil {
		return errors.New("cannot verify account binding")
	}
	p := stored.Registry.Provider(a.ID)
	current := stored.Registry.Model(m.ModelName)
	if p == nil || p.Generation != a.Generation || p.APIBase != m.APIBase ||
		p.Protocol != m.Provider || p.ChatFormat != a.ChatFormat || p.AuthType != m.AuthMethod ||
		current == nil || current.ProviderID != a.ID || current.UpstreamID != m.Model ||
		!current.Enabled || !current.Evidence()[purpose] {
		return errors.New("model selection changed")
	}
	return nil
}

// preserveRestrictions handles the two non-reversible effects of a failed
// reload. A provider's explicit denial is a fact about the target. A cleared
// authorization no longer grants access. Ordinary credential replacements,
// model settings and unrelated fields still roll back together.
func preserveRestrictions(target ConfigSnapshot, old *ConfigSnapshot, raw map[string]json.RawMessage) error {
	if len(raw["model_registry"]) == 0 {
		return nil
	}
	var before ModelRegistry
	var after struct {
		Registry *ModelRegistry `json:"model_registry"`
	}
	if json.Unmarshal(raw["model_registry"], &before) != nil || json.Unmarshal(target.Data, &after) != nil || after.Registry == nil {
		return errors.New("invalid model registry during recovery")
	}
	changed := false
	for i := range before.Models {
		prev := &before.Models[i]
		next := after.Registry.Model(prev.ID)
		if next == nil || next.ProviderID != prev.ProviderID || next.UpstreamID != prev.UpstreamID {
			continue
		}
		oldAccount, newAccount := before.Provider(prev.ProviderID), after.Registry.Provider(next.ProviderID)
		if oldAccount == nil || newAccount == nil || oldAccount.APIBase != newAccount.APIBase || ProtocolFamily(oldAccount.Protocol) != ProtocolFamily(newAccount.Protocol) {
			continue
		}
		retain := func(from PurposeEvidence, into *PurposeEvidence) {
			for purpose, yes := range from {
				if yes {
					continue
				}
				if *into == nil {
					*into = PurposeEvidence{}
				}
				(*into)[purpose] = false
				stripConflictingOverride(&prev.Overrides, purpose)
				changed = true
			}
		}
		retain(next.Upstream, &prev.Upstream)
		for _, source := range slices.Sorted(maps.Keys(next.Discovered)) {
			metadata := next.Discovered[source]
			if source == UpstreamSource {
				retain(metadata.Evidence(), &prev.Upstream)
				continue
			}
			for purpose, yes := range metadata.Evidence() {
				if yes {
					continue
				}
				if prev.Discovered == nil {
					prev.Discovered = map[string]ModelMetadata{}
				}
				md := prev.Discovered[source]
				if md.Capabilities == nil {
					md.Capabilities = map[string]bool{}
				} else {
					md.Capabilities = maps.Clone(md.Capabilities)
				}
				md.Capabilities[purpose] = false
				prev.Discovered[source] = md
				if upstreamYes, known := prev.Upstream[purpose]; !known || !upstreamYes {
					stripConflictingOverride(&prev.Overrides, purpose)
				}
				changed = true
			}
		}
	}
	var newSecrets struct {
		Entries map[string]ProviderSecret `yaml:"provider_secrets"`
	}
	if err := yaml.Unmarshal(target.Security, &newSecrets); err != nil {
		return errors.New("invalid account bindings during recovery")
	}
	removed := make(map[string]bool)
	for i := range before.Providers {
		p := &before.Providers[i]
		next := after.Registry.Provider(p.ID)
		if next == nil || next.Generation <= p.Generation || next.AuthType != p.AuthType ||
			next.APIBase != p.APIBase || ProtocolFamily(next.Protocol) != ProtocolFamily(p.Protocol) {
			continue
		}
		binding := newSecrets.Entries[p.ID]
		if binding.OAuth == "" && len(binding.Keys) == 0 {
			p.Generation = next.Generation
			removed[p.ID] = true
			changed = true
		}
	}
	if len(removed) != 0 && len(old.Security) > 0 {
		var doc yaml.Node
		if err := yaml.Unmarshal(old.Security, &doc); err != nil {
			return errors.New("invalid previous account bindings")
		}
		if len(doc.Content) > 0 {
			if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
				return errors.New("invalid previous account bindings")
			}
			root := doc.Content[0].Content
			for i := 0; i+1 < len(root); i += 2 {
				if root[i].Value != "provider_secrets" {
					continue
				}
				accounts := root[i+1]
				if accounts.Kind != yaml.MappingNode {
					return errors.New("invalid account bindings")
				}
				for j := len(accounts.Content) - 2; j >= 0; j -= 2 {
					if removed[accounts.Content[j].Value] {
						accounts.Content = append(accounts.Content[:j], accounts.Content[j+2:]...)
					}
				}
			}
			data, err := yaml.Marshal(&doc)
			if err != nil {
				return fmt.Errorf("cannot restore protected bindings: %w", err)
			}
			old.Security = data
		}
	}
	if changed {
		b, err := json.Marshal(before)
		if err != nil {
			return err
		}
		raw["model_registry"] = b
	}
	return nil
}

// stripConflictingOverride removes any modality override that could resurrect
// an explicitly denied purpose across a failed-reload rollback.
func stripConflictingOverride(o *ModelOverrides, purpose string) {
	if o == nil {
		return
	}
	remove := func(list []string, target string) []string {
		if len(list) == 0 {
			return list
		}
		filtered := slices.DeleteFunc(slices.Clone(list), func(v string) bool { return v == target })
		if len(filtered) == 0 {
			return nil
		}
		return filtered
	}
	switch purpose {
	case PurposeVision:
		o.Input = remove(o.Input, "image")
	case PurposeVideo:
		o.Input = remove(o.Input, "video")
	case PurposeImage:
		o.Output = remove(o.Output, "image")
	case PurposeASR:
		o.Input = remove(o.Input, "audio")
	case PurposeTTS:
		o.Output = remove(o.Output, "audio")
	case PurposeChat:
		o.Input = remove(o.Input, "text")
		o.Output = remove(o.Output, "text")
	}
}
