package preferences

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRestartAndFailedSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs.json")
	events := make(chan func(), 12)
	post := func(fn func()) { events <- fn }
	p := Open(path, post)
	v := p.Value
	if v.Appearance != "system" || v.Accent != 0 || !v.Stream || !v.ShowTools || v.OnboardingCompleted {
		t.Fatal("wrong first launch defaults")
	}
	v.Locale = "zh-Hans"
	v.Accent = 3
	v.OnboardingCompleted = true
	p.Set(v)
	v.Stream = false
	v.ShowTools = false
	p.Set(v)
	p.Close()
	for len(events) > 0 {
		(<-events)()
	}
	p = Open(path, post)
	defer p.Close()
	if !reflect.DeepEqual(p.Value, v) {
		t.Fatalf("restart: %+v", p.Value)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	next := v
	next.Appearance = "dark"
	p.Set(next)
	(<-events)()
	if !reflect.DeepEqual(p.Value, v) || p.Error == nil {
		t.Fatal("failed write did not roll back")
	}
}

func TestLenientFieldParsingPreservesOnboarding(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs.json")
	raw := `{
		"version": 99,
		"locale": "zh-Hans",
		"appearance": "sepia",
		"accent": 42,
		"stream": false,
		"show_tools": "bad-type",
		"onboarding_completed": true,
		"favorite_models": ["m1", "m2"]
	}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	p := Open(path, nil)
	defer p.Close()

	if p.Error != nil {
		t.Fatalf("expected lenient parse without fatal error, got %v", p.Error)
	}
	if !p.Value.OnboardingCompleted {
		t.Fatal("OnboardingCompleted was lost when another field was invalid")
	}
	if p.Value.Locale != "zh-Hans" || p.Value.Stream != false {
		t.Fatalf("valid fields were not preserved: %+v", p.Value)
	}
	if p.Value.Version != 1 || p.Value.Appearance != "system" || p.Value.Accent != 0 || !p.Value.ShowTools {
		t.Fatalf("invalid fields did not fall back to defaults: %+v", p.Value)
	}
	if !reflect.DeepEqual(p.Value.FavoriteModels, []string{"m1", "m2"}) {
		t.Fatalf("favorite_models = %v", p.Value.FavoriteModels)
	}
}

func TestCorruptJSONBackedUpAndRecovers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs.json")
	if err := os.WriteFile(path, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := Open(path, nil)
	if p.Error == nil {
		t.Fatal("expected error for corrupt JSON")
	}
	if !reflect.DeepEqual(p.Value, Defaults()) {
		t.Fatalf("expected defaults after corrupt JSON, got %+v", p.Value)
	}
	backup, err := os.ReadFile(path + ".corrupt")
	if err != nil || string(backup) != "{corrupt" {
		t.Fatalf("expected .corrupt backup, got %q err=%v", string(backup), err)
	}
	next := p.Value
	next.OnboardingCompleted = true
	p.Set(next)
	p.Close()

	p2 := Open(path, nil)
	defer p2.Close()
	if p2.Error != nil || !p2.Value.OnboardingCompleted {
		t.Fatalf("expected recovery after corrupt backup: err=%v val=%+v", p2.Error, p2.Value)
	}
}

func TestWriteSuccessDoesNotInvokeChangedTwice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs.json")
	events := make(chan func(), 8)
	p := Open(path, func(fn func()) { events <- fn })
	calls := 0
	p.Changed = func(Value) { calls++ }

	next := p.Value
	next.Appearance = "dark"
	next.FavoriteModels = []string{"a"}
	p.Set(next)
	// Mutating caller slice must not mutate stored preferences.
	next.FavoriteModels[0] = "mutated"
	p.Close()
	for len(events) > 0 {
		(<-events)()
	}
	if calls != 1 {
		t.Fatalf("Changed called %d times on successful write, want 1", calls)
	}
	if len(p.Value.FavoriteModels) != 1 || p.Value.FavoriteModels[0] != "a" {
		t.Fatalf("FavoriteModels was aliased: %v", p.Value.FavoriteModels)
	}
}

func TestCloseAndSetConcurrentSafe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs.json")
	p := Open(path, nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 20 {
			next := Defaults()
			next.Accent = i % 6
			p.Set(next)
			p.ToggleFavoriteModel("m1")
		}
	}()
	p.Close()
	p.Close()
	<-done
	// Set after Close must not panic.
	next := Defaults()
	next.Appearance = "light"
	p.Set(next)
}
