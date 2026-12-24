package config

import "testing"

func TestModelConfigValidateSessionHeader(t *testing.T) {
	tests := []struct {
		name    string
		header  string
		wantErr bool
	}{
		{"empty is allowed", "", false},
		{"plain token", "x-opencode-session", false},
		{"token with dots and underscore", "X-Session_ID.1", false},
		{"space", "x session", true},
		{"tab", "x\tsession", true},
		{"vertical tab", "x\vsession", true},
		{"form feed", "x\fsession", true},
		{"carriage return", "x\rsession", true},
		{"line feed", "x\nsession", true},
		{"unicode space", "x\u00a0y", true},
		{"colon", "x:y", true},
		{"slash", "x/y", true},
		{"empty after spaces", "   ", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &ModelConfig{ModelName: "zen", Model: "openai/gpt-5.4", SessionHeader: tt.header}
			err := cfg.Validate()
			if tt.wantErr && err == nil {
				t.Fatalf("Validate() = nil, want error for session_header %q", tt.header)
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("Validate() = %v, want nil for session_header %q", err, tt.header)
			}
		})
	}
}

func TestMultiKeySelectionPreservesSessionHeader(t *testing.T) {
	m := &ModelConfig{ModelName: "m", Provider: "openai", Model: "upstream", SessionHeader: "x-opencode-session", Account: &RuntimeAccount{ID: "p"}, APIKeys: SimpleSecureStrings("key-1", "key-2")}
	for _, want := range []string{"key-1", "key-2", "key-1"} {
		if m.RequestKey() != want || m.SessionHeader != "x-opencode-session" {
			t.Fatal("dispatch mutated model settings")
		}
	}
}
