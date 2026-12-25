package config

import "testing"

func TestSecurityPolicyRoundTrip(t *testing.T) {
	cfg := DefaultConfig()
	if got := cfg.EffectiveSecurityPolicy(); got != SecurityPolicyDefault {
		t.Fatalf("DefaultConfig().EffectiveSecurityPolicy() = %q, want %q", got, SecurityPolicyDefault)
	}

	if err := cfg.ApplySecurityPolicy(SecurityPolicyReadOnly); err != nil {
		t.Fatalf("ApplySecurityPolicy(read_only): %v", err)
	}
	if got := cfg.EffectiveSecurityPolicy(); got != SecurityPolicyReadOnly {
		t.Fatalf("EffectiveSecurityPolicy() = %q, want %q", got, SecurityPolicyReadOnly)
	}
	if !cfg.Agents.Defaults.RestrictToWorkspace || cfg.Tools.Exec.GetUnknownCommandPolicy() != ExecUnknownCommandAsk {
		t.Fatalf("read_only should keep workspace restricted and unknown command ask")
	}

	if err := cfg.ApplySecurityPolicy(SecurityPolicyFullAccess); err != nil {
		t.Fatalf("ApplySecurityPolicy(full_access): %v", err)
	}
	if got := cfg.EffectiveSecurityPolicy(); got != SecurityPolicyFullAccess {
		t.Fatalf("EffectiveSecurityPolicy() = %q, want %q", got, SecurityPolicyFullAccess)
	}
	if cfg.Agents.Defaults.RestrictToWorkspace || cfg.Tools.Exec.IsRiskClassifierEnabled() || cfg.Tools.Exec.IsDefaultDenyEnabled() || cfg.Tools.Exec.GetUnknownCommandPolicy() != ExecUnknownCommandAllow {
		t.Fatalf("full_access did not relax workspace and exec guards: restrict=%v risk=%v deny=%v unknown=%q",
			cfg.Agents.Defaults.RestrictToWorkspace, cfg.Tools.Exec.IsRiskClassifierEnabled(),
			cfg.Tools.Exec.IsDefaultDenyEnabled(), cfg.Tools.Exec.GetUnknownCommandPolicy())
	}

	if err := cfg.ApplySecurityPolicy(SecurityPolicyDefault); err != nil {
		t.Fatalf("ApplySecurityPolicy(default): %v", err)
	}
	if got := cfg.EffectiveSecurityPolicy(); got != SecurityPolicyDefault {
		t.Fatalf("EffectiveSecurityPolicy() = %q, want %q", got, SecurityPolicyDefault)
	}

	if err := cfg.ApplySecurityPolicy("invalid"); err == nil {
		t.Fatal("expected error for invalid security policy")
	}
}
