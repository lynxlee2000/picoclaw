package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sipeed/picoclaw/pkg/credential"
)

func registryFixture(t *testing.T) (string, *Config) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	c := DefaultConfig()
	c.ModelRegistry.Providers = []ProviderAccount{
		{ID: "p1", Protocol: "openai", Name: "same", APIBase: "https://example.org/v1", AuthType: "api_key"},
		{ID: "p2", Protocol: "openai", Name: "same", APIBase: "https://example.org/v1", AuthType: "api_key"},
	}
	c.ModelRegistry.Models = []RegisteredModel{
		{ID: "m1", ProviderID: "p1", UpstreamID: "Vendor/Model", Enabled: true, Fallbacks: []string{"m2"}},
		{ID: "m2", ProviderID: "p2", UpstreamID: "Vendor/Model", Enabled: true},
	}
	c.ProviderSecrets = map[string]ProviderSecret{}
	return path, c
}

func TestRegistryRetiresOldModelData(t *testing.T) {
	for _, old := range []string{`[]`, `[null]`, `[{"model":"openai/x","model_name":"alias","api_keys":["simulated-legacy-key"]}]`} {
		path := filepath.Join(t.TempDir(), "config.json")
		os.WriteFile(path, []byte(`{"version":3,"agents":{"defaults":{"provider":"obsolete-protocol","max_tokens":10,"model_name":"alias","auxiliary":{"vision":"alias"}}},"model_list":`+old+`,"gateway":{"port":12345},"voice":{"model_name":"alias","provider":"local","local":{"idle_timeout_seconds":5}}}`), 0600)
		os.WriteFile(securityPath(path), []byte("model_list:\n  alias:0:\n    api_keys: [enc://obsolete]\n"), 0600)
		c, err := LoadConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(c.ModelList)+len(c.ModelRegistry.Models)+len(c.ModelReferences()) != 0 || len(c.ProviderSecrets) != 0 {
			t.Fatal("legacy models or bindings active")
		}
		if c.Gateway.Port != 12345 || c.Voice.Local.IdleTimeoutSeconds != 5 || c.Voice.Provider != "local" {
			t.Fatal("unrelated configuration lost")
		}
		if err = SaveConfig(path, c); err != nil {
			t.Fatal(err)
		}
		pair, err := ReadConfigSnapshot(path)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(pair.Data, []byte("obsolete-protocol")) || bytes.Contains(pair.Data, []byte("model_list")) || bytes.Contains(pair.Security, []byte("model_list")) || !bytes.Contains(pair.Data, []byte("model_registry")) {
			t.Fatal("old model storage retained")
		}
	}
}

func TestRegistryPlaintextAndRemoteReferences(t *testing.T) {
	path, c := registryFixture(t)
	t.Setenv(credential.PassphraseEnvVar, "")
	secret, err := ProtectKeys([]string{"test-literal", "test-literal"})
	if err != nil || len(secret.Keys) != 1 {
		t.Fatal("failed to prepare literal keys", err)
	}
	c.ProviderSecrets["p1"] = secret
	if err = SaveConfig(path, c); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if keys := loaded.RegistryKeys("p1"); len(keys) != 1 || keys[0].String() != "test-literal" {
		t.Fatal("literal key did not survive reload")
	}
	for _, v := range []string{"file://unexpected", "enc://copied", " ", "a\r\nb"} {
		if _, err := ProtectKeys([]string{v}); err == nil {
			t.Fatal("unsafe credential accepted")
		}
	}
}

func TestRegistryEncryptionFailureDoesNotWriteLiteral(t *testing.T) {
	t.Setenv(credential.PassphraseEnvVar, "configured")
	t.Setenv("PICOCLAW_SSH_KEY_PATH", filepath.Join(t.TempDir(), "missing"))
	if secret, err := ProtectKeys([]string{"test-key"}); err == nil || len(secret.Keys) != 0 {
		t.Fatal("expected encryption failure without plaintext fallback")
	}
}

func TestRegistryEncryptedAndFileKeysStayBoundOnReorder(t *testing.T) {
	path, c := registryFixture(t)
	mustSetupSSHKey(t)
	t.Setenv(credential.PassphraseEnvVar, "")
	prior := credential.PassphraseProvider
	credential.PassphraseProvider = func() string { return "test-passphrase" }
	t.Cleanup(func() { credential.PassphraseProvider = prior })
	s, err := ProtectKeys([]string{" test-private-1 ", "test-private-2", "test-private-1", ""})
	if err != nil || len(s.Keys) != 2 {
		t.Fatalf("protect: %v", err)
	}
	if err = os.WriteFile(filepath.Join(filepath.Dir(path), "key"), []byte("test-local-3\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c.ProviderSecrets["p1"] = s
	c.ProviderSecrets["p2"] = ProviderSecret{Keys: []string{"file://key"}}
	for i := 0; i < 3; i++ {
		if err = SaveConfig(path, c); err != nil {
			t.Fatal(err)
		}
		pair, err := ReadConfigSnapshot(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(pair.Security, []byte(s.Keys[0])) || !bytes.Contains(pair.Security, []byte("file://key")) {
			t.Fatal("bindings not preserved")
		}
		for _, needle := range []string{"test-private", "test-local", "__key_", "model_list"} {
			if strings.Contains(string(pair.Data)+string(pair.Security), needle) {
				t.Fatalf("unexpected secret or runtime field %q", needle)
			}
		}
		c, err = LoadConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		a, err := c.GetModelConfig("m1")
		if err != nil {
			t.Fatal(err)
		}
		b, err := c.GetModelConfig("m2")
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(a.APIKeys.Values(), []string{"test-private-1", "test-private-2"}) || b.APIKey() != "test-local-3" || len(c.ModelList) != 2 || !slices.Equal(a.Fallbacks, []string{"m2"}) {
			t.Fatal("wrong account, fallback or runtime key count")
		}
		slices.Reverse(c.ModelRegistry.Models)
		slices.Reverse(c.ModelRegistry.Providers)
	}
	credential.PassphraseProvider = func() string { return "" }
	locked, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := locked.GetModelConfig("m1")
	b, _ := locked.GetModelConfig("m2")
	if a.APIKey() != "" || b.APIKey() != "test-local-3" {
		t.Fatal("an unavailable encrypted account must not disable an unrelated file binding")
	}
	if err = SaveConfig(path, locked); err != nil {
		t.Fatal(err)
	}
	pair, _ := ReadConfigSnapshot(path)
	if !bytes.Contains(pair.Security, []byte(s.Keys[0])) {
		t.Fatal("locked binding was silently cleared")
	}
}

func TestRegistryReferencesParametersAndGraph(t *testing.T) {
	path, c := registryFixture(t)
	zero := 0.0
	g := 0.5
	maxOut := 1024
	window := 512
	c.ModelRegistry.GlobalParams = ModelParams{Temperature: &g, MaxTokens: &maxOut}
	m := &c.ModelRegistry.Models[0]
	m.Params = ModelParams{Temperature: &zero, ContextWindow: &window}
	if err := c.BindRegistry(path); err == nil {
		t.Fatal("accepted output over context")
	}
	window = 2048
	if err := c.BindRegistry(path); err != nil {
		t.Fatal(err)
	}
	if *c.ModelList[0].Temperature != 0 || *c.ModelList[1].Temperature != g {
		t.Fatal("zero must override, absent must inherit")
	}
	c.ModelRegistry.Models[1].Fallbacks = []string{"m1"}
	if err := c.BindRegistry(path); err == nil {
		t.Fatal("cycle not detected")
	}
	c.ModelRegistry.Models[1].Fallbacks = nil
	c.ModelRegistry.Models[1].ProviderID = "p1"
	if err := c.BindRegistry(path); err == nil {
		t.Fatal("duplicate provider and upstream ID allowed")
	}
	c.ModelRegistry.Models[1].UpstreamID = "vendor/Model"
	if err := c.BindRegistry(path); err != nil {
		t.Fatal("case-sensitive upstream IDs collapsed")
	}
	c.Agents.Defaults.Auxiliary = AuxiliaryModels{Title: "m1", Vision: "m1", Compaction: "m1"}
	c.Voice.ModelName = "m1"
	c.Voice.TTSModelName = "m1"
	c.Tools.LoadVideo.ModelName = "m1"
	c.Tools.ImageGenerate.ModelName = "m1"
	if len(c.ReferencesTo("m1")) != 7 {
		t.Fatalf("references: %+v", c.ReferencesTo("m1"))
	}
}

func TestConfigWriteConcurrentAndInterrupted(t *testing.T) {
	path, c := registryFixture(t)
	if err := SaveConfig(path, c); err != nil {
		t.Fatal(err)
	}
	snap, _ := ReadConfigSnapshot(path)
	var group sync.WaitGroup
	results := make(chan error, 2)
	for i := range 2 {
		group.Go(func() {
			candidate, err := ParseControlConfigSnapshot(path, snap.Data, snap.Security)
			if err == nil {
				candidate.Gateway.Port = 9000 + i
				_, err = CommitConfig(path, candidate, &snap)
			}
			results <- err
		})
	}
	group.Wait()
	a, b := <-results, <-results
	if !(a == nil && errors.Is(b, ErrConfigChanged) || b == nil && errors.Is(a, ErrConfigChanged)) {
		t.Fatalf("conflict: %v %v", a, b)
	}
	after, _ := ReadConfigSnapshot(path)
	record, err := json.Marshal(previousConfig{filepath.Base(path), after})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(securityPath(path)+".pending", record, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(securityPath(path), []byte("incomplete: true"), 0600); err != nil {
		t.Fatal(err)
	}
	restored, err := ReadConfigSnapshot(path)
	if err != nil || !bytes.Equal(after.Data, restored.Data) || !bytes.Equal(after.Security, restored.Security) {
		t.Fatal("interrupted pair did not recover")
	}
	if err = RestoreConfig(path, snap, after); !errors.Is(err, ErrConfigChanged) {
		t.Fatal("stale rollback clobbered newer revision")
	}
}

func TestRecoveryPreservesDenialsAndClearedAuthorizations(t *testing.T) {
	path, c := registryFixture(t)
	c.ModelRegistry.Models[0].Discovered = map[string]ModelMetadata{"models.dev": {Modalities: Modalities{Input: []string{"image"}}}}
	c.ModelRegistry.Models[0].Upstream = PurposeEvidence{PurposeChat: true}
	c.ModelRegistry.Providers[1].AuthType = "oauth"
	c.ProviderSecrets["p1"] = ProviderSecret{Keys: []string{"file://unrelated"}}
	c.ProviderSecrets["p2"] = ProviderSecret{OAuth: "file://deleted-token"}
	if err := SaveConfig(path, c); err != nil {
		t.Fatal(err)
	}
	before, err := ReadConfigSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	old, err := ParseControlConfigSnapshot(path, before.Data, before.Security)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := old.GetModelConfig("m1")
	b, _ := old.GetModelConfig("m2")
	if a.CheckBinding(PurposeVision) != nil {
		t.Fatal("current model rejected")
	}
	c.ModelRegistry.Models[0].Upstream[PurposeVision] = false
	c.ModelRegistry.Models[0].Name = "unapplied"
	c.ModelRegistry.Providers[1].Generation++
	delete(c.ProviderSecrets, "p2")
	target, err := CommitConfig(path, c, &before)
	if err != nil {
		t.Fatal(err)
	}
	if a.CheckBinding(PurposeVision) == nil || b.CheckBinding(PurposeChat) == nil || a.CheckBinding(PurposeChat) != nil {
		t.Fatal("provider still accepts revoked requests or refuses unrelated requests while reload is pending")
	}
	if err = RestoreConfig(path, target, before); err != nil {
		t.Fatal(err)
	}
	recovered, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	m := recovered.ModelRegistry.Model("m1")
	if supported, known := m.Evidence()[PurposeVision]; !known || supported || m.Name == "unapplied" {
		t.Fatal("restore lost a denial or retained an ordinary edit")
	}
	if a.CheckBinding(PurposeVision) == nil || a.CheckBinding(PurposeChat) != nil || b.CheckBinding(PurposeChat) == nil {
		t.Fatal("restored configuration made a stale request eligible")
	}
	if _, ok := recovered.ProviderSecrets["p2"]; ok || len(recovered.ProviderSecrets["p1"].Keys) != 1 {
		t.Fatal("logout was reversed or an unrelated binding was removed")
	}
	if err := RestoreConfig(path, target, before); !errors.Is(err, ErrConfigChanged) {
		t.Fatalf("late rollback: %v", err)
	}
}

func TestRestoreFirstWriteKeepsMonotonicRevision(t *testing.T) {
	path, c := registryFixture(t)
	first, err := CommitConfig(path, c, &ConfigSnapshot{})
	if err != nil {
		t.Fatal(err)
	}
	if err = RestoreConfig(path, first, ConfigSnapshot{}); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfig(path)
	if err != nil || loaded.Revision <= SnapshotVersion(first.Data) || len(loaded.ModelList) != 0 {
		t.Fatalf("failed to restore initial setup state: %v", err)
	}
}

func TestReleaseRequiresExactReferenceAndDoesNotDeleteModels(t *testing.T) {
	_, c := registryFixture(t)
	c.Agents.Defaults.ModelName = "m1"
	c.Agents.Defaults.ModelFallbacks = []string{"m2"}
	c.Agents.Defaults.Auxiliary.Vision = "m1"
	c.Agents.Defaults.ImageModelFallbacks = []string{"m2"}
	c.Tools.LoadVideo.Enabled = true
	c.Tools.LoadVideo.ModelName = "m1"
	c.Tools.ImageGenerate.Enabled = true
	c.Tools.ImageGenerate.ModelName = "m1"
	c.Voice.ModelName = "m1"
	c.Voice.TTSModelName = "m1"
	c.Agents.List = []AgentConfig{{Model: &AgentModelConfig{Primary: "m1", Fallbacks: []string{"m2"}}, Subagents: &SubagentsConfig{Model: &AgentModelConfig{Primary: "m1"}}}}
	c.Agents.Defaults.Auxiliary.Compaction = "m1"
	bad := ModelReference{ModelID: "m2", Purpose: PurposeChat, Path: "agents.defaults.model_name"}
	if c.ReleaseModelReference(bad) || c.Agents.Defaults.ModelName != "m1" {
		t.Fatal("wrong model affected binding")
	}
	bad = ModelReference{ModelID: "m1", Purpose: PurposeVision, Path: "agents.defaults.model_name"}
	if c.ReleaseModelReference(bad) {
		t.Fatal("wrong purpose affected binding")
	}
	for _, ref := range c.ReferencesTo("m1") {
		if !c.ReleaseModelReference(ref) || c.ReleaseModelReference(ref) {
			t.Fatalf("release was not exact: %+v", ref)
		}
	}
	if len(c.ModelRegistry.Models) != 2 || c.Tools.LoadVideo.Enabled || c.Tools.ImageGenerate.Enabled ||
		len(c.Agents.Defaults.ModelFallbacks) != 0 || len(c.Agents.Defaults.ImageModelFallbacks) != 0 ||
		len(c.Agents.List[0].Model.Fallbacks) != 1 || len(c.ReferencesTo("m1")) != 0 || len(c.ReferencesTo("m2")) != 2 {
		t.Fatal("wrong bindings released")
	}
	for _, ref := range c.ReferencesTo("m2") {
		if !c.ReleaseModelReference(ref) {
			t.Fatal("cannot release fallback")
		}
	}
	if len(c.ModelReferences()) != 0 {
		t.Fatal("still referenced")
	}
}

func TestSecondConfigFileFailureRestoresCredentialPair(t *testing.T) {
	path, c := registryFixture(t)
	c.ProviderSecrets["p1"] = ProviderSecret{Keys: []string{"file://first"}}
	if err := SaveConfig(path, c); err != nil {
		t.Fatal(err)
	}
	before, err := ReadConfigSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate the public filename becoming unwritable between staging and
	// replacement. The journal must also survive the first failed recovery.
	err = configLocked(path, func() error {
		if e := os.Remove(path); e != nil {
			return e
		}
		if e := os.Mkdir(path, 0700); e != nil {
			return e
		}
		return commitPair(path, before, ConfigSnapshot{Data: []byte(`{"config_revision":99}`), Security: []byte("provider_secrets: {}\n")})
	})
	if err == nil {
		t.Fatal("second-file replacement unexpectedly succeeded")
	}
	if _, err = os.Stat(securityPath(path) + ".pending"); err != nil {
		t.Fatal("lost pending recovery record")
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	after, err := ReadConfigSnapshot(path)
	if err != nil || !bytes.Equal(before.Data, after.Data) || !bytes.Equal(before.Security, after.Security) {
		t.Fatalf("mixed credential/config revision after recovery: %v", err)
	}
	if _, err = os.Stat(securityPath(path) + ".pending"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("recovery record not retired")
	}
}

func TestReadConfigSnapshotRecoversPendingWithoutLockFile(t *testing.T) {
	path, c := registryFixture(t)
	c.ProviderSecrets["p1"] = ProviderSecret{Keys: []string{"file://orig"}}
	if err := SaveConfig(path, c); err != nil {
		t.Fatal(err)
	}
	before, err := ReadConfigSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	// Remove the lock file while leaving a .pending journal and torn files behind.
	if err = os.Remove(securityPath(path) + ".lock"); err != nil {
		t.Fatal(err)
	}
	record, err := json.Marshal(previousConfig{filepath.Base(path), before})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(securityPath(path)+".pending", record, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(securityPath(path), []byte("provider_secrets:\n  p1: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte(`{"version":3,"config_revision":999}`), 0600); err != nil {
		t.Fatal(err)
	}

	recovered, err := ReadConfigSnapshot(path)
	if err != nil {
		t.Fatalf("ReadConfigSnapshot() error = %v", err)
	}
	if !bytes.Equal(recovered.Data, before.Data) || !bytes.Equal(recovered.Security, before.Security) {
		t.Fatal("ReadConfigSnapshot did not recover pending journal when lock file was absent")
	}
	if _, err = os.Stat(securityPath(path) + ".pending"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("pending journal was not removed after recovery")
	}
}

func TestCheckBindingSkipsSecurityFileAndHandlesReadOnlyLock(t *testing.T) {
	path, c := registryFixture(t)
	c.ModelRegistry.Models[0].Upstream = PurposeEvidence{PurposeChat: true}
	if err := SaveConfig(path, c); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	mc, err := loaded.GetModelConfig("m1")
	if err != nil {
		t.Fatal(err)
	}
	// Corrupt .security.yml; CheckBinding only inspects config.json.
	if err := os.WriteFile(securityPath(path), []byte(":::invalid-yaml\n\t["), 0600); err != nil {
		t.Fatal(err)
	}
	if err := mc.CheckBinding(PurposeChat); err != nil {
		t.Fatalf("CheckBinding() failed when only .security.yml was unreadable/corrupt: %v", err)
	}

	// Verify concurrent shared-lock reads work even when the lock file and
	// directory are read-only (Unix only, non-root).
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		lockPath := securityPath(path) + ".lock"
		dir := filepath.Dir(path)
		if err := os.Chmod(lockPath, 0o400); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o500); err != nil {
			_ = os.Chmod(lockPath, 0o600)
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = os.Chmod(dir, 0o700)
			_ = os.Chmod(lockPath, 0o600)
		})
		var wg sync.WaitGroup
		errs := make(chan error, 8)
		for range 8 {
			wg.Go(func() {
				errs <- mc.CheckBinding(PurposeChat)
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("CheckBinding() in read-only directory failed: %v", err)
			}
		}
	}
}

func TestPreserveRestrictionsDiscoveredDenialsProtocolFamilyAndCommentOnlySecurity(t *testing.T) {
	t.Run("retains negative discovered evidence and strips conflicting override", func(t *testing.T) {
		path, c := registryFixture(t)
		c.ModelRegistry.Models[0].Upstream = PurposeEvidence{PurposeChat: true}
		c.ModelRegistry.Models[0].Discovered = map[string]ModelMetadata{
			"models.dev": {Modalities: Modalities{Input: []string{"text", "image"}, Output: []string{"text"}}},
		}
		c.ModelRegistry.Models[0].Overrides = ModelOverrides{Input: []string{"text", "image"}}
		if err := SaveConfig(path, c); err != nil {
			t.Fatal(err)
		}
		before, err := ReadConfigSnapshot(path)
		if err != nil {
			t.Fatal(err)
		}
		c.ModelRegistry.Models[0].Discovered = map[string]ModelMetadata{
			"models.dev": {Modalities: Modalities{Input: []string{"text"}, Output: []string{"text"}}},
		}
		c.ModelRegistry.Models[0].Overrides = ModelOverrides{}
		target, err := CommitConfig(path, c, &before)
		if err != nil {
			t.Fatal(err)
		}
		if err = RestoreConfig(path, target, before); err != nil {
			t.Fatalf("RestoreConfig() error = %v", err)
		}
		recovered, err := LoadConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		m := recovered.ModelRegistry.Model("m1")
		if supported, known := m.Evidence()[PurposeVision]; !known || supported {
			t.Fatalf("discovered vision denial was lost on restore: evidence=%v overrides=%+v", m.Evidence(), m.Overrides)
		}
	})

	t.Run("preserves cleared authorization across protocol family switch and comment-only old security", func(t *testing.T) {
		path, c := registryFixture(t)
		c.ModelRegistry.Providers[0].Protocol = "openai"
		c.ProviderSecrets["p1"] = ProviderSecret{Keys: []string{"file://k1"}}
		if err := SaveConfig(path, c); err != nil {
			t.Fatal(err)
		}
		before, err := ReadConfigSnapshot(path)
		if err != nil {
			t.Fatal(err)
		}
		// Switch within the same protocol family (openai -> openai-responses) and clear credentials.
		c.ModelRegistry.Providers[0].Protocol = "openai-responses"
		c.ModelRegistry.Providers[0].Generation++
		delete(c.ProviderSecrets, "p1")
		target, err := CommitConfig(path, c, &before)
		if err != nil {
			t.Fatal(err)
		}
		if err = RestoreConfig(path, target, before); err != nil {
			t.Fatalf("RestoreConfig() across protocol family failed: %v", err)
		}
		recovered, err := LoadConfig(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(recovered.ProviderSecrets["p1"].Keys) != 0 {
			t.Fatal("cleared credential was resurrected after same-family protocol switch")
		}
		if recovered.ModelRegistry.Provider("p1").Generation != c.ModelRegistry.Providers[0].Generation {
			t.Fatal("provider generation was not advanced to invalidate old binding")
		}

		// Comment-only previous .security.yml must not block rollback.
		before2, err := ReadConfigSnapshot(path)
		if err != nil {
			t.Fatal(err)
		}
		before2CommentOnly := ConfigSnapshot{Data: before2.Data, Security: []byte("# only comments\n\n")}
		c2, err := ParseControlConfigSnapshot(path, before2.Data, before2.Security)
		if err != nil {
			t.Fatal(err)
		}
		c2.ModelRegistry.Providers[0].Generation++
		delete(c2.ProviderSecrets, "p1")
		target2, err := CommitConfig(path, c2, &before2)
		if err != nil {
			t.Fatal(err)
		}
		if err = RestoreConfig(path, target2, before2CommentOnly); err != nil {
			t.Fatalf("RestoreConfig() with comment-only previous .security.yml failed: %v", err)
		}
	})
}
