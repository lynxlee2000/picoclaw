package config

import (
	"encoding/json"
	"errors"
	"fmt"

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
	pair, err := ReadConfigSnapshot(a.ConfigPath)
	if err != nil {
		return errors.New("cannot verify account binding")
	}
	if SnapshotVersion(pair.Data) == a.Revision {
		return nil
	}
	var stored struct {
		Registry *ModelRegistry `json:"model_registry"`
	}
	if err := json.Unmarshal(pair.Data, &stored); err != nil {
		return errors.New("cannot verify account binding")
	}
	p := stored.Registry.Provider(a.ID)
	current := stored.Registry.Model(m.ModelName)
	if p == nil || p.Generation != a.Generation || p.APIBase != m.APIBase ||
		p.Protocol != m.Provider || p.AuthType != m.AuthMethod ||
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
		if oldAccount == nil || newAccount == nil || oldAccount.APIBase != newAccount.APIBase || oldAccount.Protocol != newAccount.Protocol {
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
				delete(prev.Declarations, purpose)
				changed = true
			}
		}
		retain(next.Upstream, &prev.Upstream)
		retain(next.Gateway, &prev.Gateway)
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
			next.APIBase != p.APIBase || next.Protocol != p.Protocol {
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
		if yaml.Unmarshal(old.Security, &doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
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
	if changed {
		b, err := json.Marshal(before)
		if err != nil {
			return err
		}
		raw["model_registry"] = b
	}
	return nil
}
