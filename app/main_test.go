package main

import (
	"path/filepath"
	"testing"

	"github.com/sipeed/picoclaw/app/internal/preferences"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/pkg/config"
)

type testSecretStore struct{ data map[string][]byte }

func (s *testSecretStore) Get(k string) ([]byte, error) {
	if v, ok := s.data[k]; ok {
		return v, nil
	}
	return nil, store.ErrSecretNotFound
}
func (s *testSecretStore) Set(k string, v []byte) error {
	if s.data == nil {
		s.data = map[string][]byte{}
	}
	s.data[k] = append([]byte(nil), v...)
	return nil
}
func (s *testSecretStore) Delete(k string) error {
	delete(s.data, k)
	return nil
}

func TestShouldStartOnboarding(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(config.EnvConfig, filepath.Join(dir, "missing-config.json"))

	prefs := preferences.Open("", nil)
	reg := store.NewRegistry(filepath.Join(dir, "gateways.json"), &testSecretStore{})

	if !shouldStartOnboarding(reg, prefs, true, func() bool { return false }) {
		t.Fatal("fresh desktop install should start onboarding")
	}
	if !shouldStartOnboarding(reg, prefs, false, nil) {
		t.Fatal("fresh mobile install without paired gateways should start onboarding")
	}

	// Desktop with a configured local model skips onboarding.
	prefsLocal := preferences.Open("", nil)
	if shouldStartOnboarding(reg, prefsLocal, true, func() bool { return true }) {
		t.Fatal("desktop with configured local model should skip onboarding")
	}
	if !prefsLocal.Value.OnboardingCompleted {
		t.Fatal("expected OnboardingCompleted to be marked true for configured desktop user")
	}

	// Desktop that exited onboarding after connecting "local" (before configuring a model)
	// must NOT permanently skip onboarding on the next launch.
	if err := reg.Save(store.SavedGateway{ID: "local", Name: "Local Gateway", Endpoint: "http://127.0.0.1:18790"}, "local-tok"); err != nil {
		t.Fatal(err)
	}
	prefsMidway := preferences.Open("", nil)
	if !shouldStartOnboarding(reg, prefsMidway, true, func() bool { return false }) {
		t.Fatal("desktop with only saved local gateway and no configured model should still start onboarding")
	}
	if prefsMidway.Value.OnboardingCompleted {
		t.Fatal("mid-onboarding desktop user must not be marked OnboardingCompleted")
	}

	// Paired remote gateway skips onboarding on both desktop and mobile and persists completion.
	if err := reg.Save(store.SavedGateway{ID: "gw-1", Name: "Home", Endpoint: "https://gw.local"}, "tok"); err != nil {
		t.Fatal(err)
	}
	prefsDesktopRemote := preferences.Open("", nil)
	if shouldStartOnboarding(reg, prefsDesktopRemote, true, func() bool { return false }) {
		t.Fatal("desktop with saved remote gateway should skip onboarding")
	}
	if !prefsDesktopRemote.Value.OnboardingCompleted {
		t.Fatal("expected OnboardingCompleted to be marked true for desktop user with paired remote gateway")
	}
	if shouldStartOnboarding(reg, prefs, false, nil) {
		t.Fatal("mobile with saved gateway should skip onboarding")
	}
	if !prefs.Value.OnboardingCompleted {
		t.Fatal("expected OnboardingCompleted to be marked true for existing mobile user")
	}

	// Once completed, desktop skips onboarding as well.
	if shouldStartOnboarding(reg, prefs, true, func() bool { return false }) {
		t.Fatal("completed onboarding should not run again")
	}
}
