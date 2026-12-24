package config

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
)

func TestRegistryMultipleKeysNeverCreateModels(t *testing.T) {
	path, c := registryFixture(t)
	for key, value := range map[string]string{"k1": "one", "k2": "two", "duplicate": "one\n", "blank": "  "} {
		if err := os.WriteFile(filepath.Join(filepath.Dir(path), key), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	c.ProviderSecrets["p1"] = ProviderSecret{Keys: []string{"file://absent", "file://k1", "file://duplicate", "file://blank", "file://k2"}}
	c.ModelRegistry.Models = append(c.ModelRegistry.Models, RegisteredModel{ID: "m3", ProviderID: "p1", UpstreamID: "Other", Enabled: true})
	temperature := 0.0
	c.ModelRegistry.Models[0].Params.Temperature = &temperature
	if err := c.BindRegistry(path); err != nil {
		t.Fatal(err)
	}
	a, err := c.GetModelConfig("m1")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := c.GetModelConfig("m3")
	if len(c.ModelList) != 3 || !slices.Equal(a.Fallbacks, []string{"m2"}) || !slices.Equal(a.APIKeys.Values(), []string{"one", "two"}) {
		t.Fatal("key resolution changed model identities, fallbacks or key ordering")
	}
	if _, err := c.GetModelConfig("m1__key_1"); err == nil {
		t.Fatal("virtual names must never resolve")
	}
	if a.RequestKey() != "one" {
		t.Fatal("wrong first key")
	}
	for range 10 {
		_, _ = c.GetModelConfig("m1")
		_ = c.RegistryKeys("p1")
	}
	if b.RequestKey() != "two" || a.RequestKey() != "one" {
		t.Fatal("lookups advanced the shared cursor")
	}
	if a.Temperature == nil || *a.Temperature != 0 || b.Temperature != nil {
		t.Fatal("sampling settings leaked across the account")
	}
}

func TestConcurrentAccountRequestsAreIndependent(t *testing.T) {
	a, b := &RuntimeAccount{ID: "a"}, &RuntimeAccount{ID: "b"}
	var counts [3]atomic.Int32
	var wg sync.WaitGroup
	for range 300 {
		wg.Go(func() { counts[a.Next(3)].Add(1) })
	}
	wg.Wait()
	for i := range counts {
		if counts[i].Load() != 100 {
			t.Fatal("unbalanced key rotation")
		}
	}
	if b.Next(2) != 0 || b.Next(2) != 1 || a.Next(3) != 0 {
		t.Fatal("account cursors were shared")
	}
}
