package plugins

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestPortableHookHelper doubles as an offline portable hook subprocess.
func TestPortableHookHelper(t *testing.T) {
	if os.Getenv("PICOCLAW_PORTABLE_HOOK_HELPER") != "1" {
		return
	}
	stdin, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(9)
	}
	var mode string
	var echoEnv string
	for i, arg := range os.Args {
		switch {
		case strings.HasPrefix(arg, "-mode="):
			mode = strings.TrimPrefix(arg, "-mode=")
		case arg == "-mode" && i+1 < len(os.Args):
			mode = os.Args[i+1]
		case strings.HasPrefix(arg, "-echo-arg="):
			echoEnv = strings.TrimPrefix(arg, "-echo-arg=")
		}
	}
	switch mode {
	case "no-opinion":
		_, _ = os.Stdout.WriteString("   \n\t\r\n")
		os.Exit(0)
	case "empty-obj":
		_, _ = os.Stdout.WriteString("{}")
		os.Exit(0)
	case "nonzero":
		_, _ = os.Stderr.WriteString("boom")
		os.Exit(3)
	case "trailing":
		_, _ = os.Stdout.WriteString(`{"additional_context":"a"}{"additional_context":"b"}`)
		os.Exit(0)
	case "overflow-hang":
		chunk := strings.Repeat("x", 64<<10)
		for range 20 {
			_, _ = os.Stdout.WriteString(chunk)
		}
		time.Sleep(15 * time.Second)
		os.Exit(0)
	case "echo":
		cwd, _ := os.Getwd()
		var req map[string]any
		_ = json.Unmarshal(stdin, &req)
		summary := map[string]any{
			"cwd":         cwd,
			"plugin_root": os.Getenv("PLUGIN_ROOT"),
			"plugin_data": os.Getenv("PLUGIN_DATA"),
			"arg":         echoEnv,
			"event":       req["hook_event_name"],
		}
		raw, _ := json.Marshal(summary)
		resp, _ := json.Marshal(map[string]any{"additional_context": string(raw)})
		_, _ = os.Stdout.Write(resp)
		os.Exit(0)
	default:
		os.Exit(1)
	}
}

func TestParsePortableHooksValidationAndBoundaries(t *testing.T) {
	t.Run("valid empty hooks object", func(t *testing.T) {
		raw := []byte(`{"$schema":"` + HooksSchema110 + `","hooks":{}}`)
		parsed, diags, err := ParsePortableHooks(raw, SpecVersion110)
		if err != nil || len(diags) != 0 || len(parsed) != 0 {
			t.Fatalf("parsed=%v diags=%v err=%v", parsed, diags, err)
		}
	})

	t.Run("outer violations disable hooks component", func(t *testing.T) {
		for _, bad := range []string{
			`null`,
			`{}`,
			`{"$schema":"wrong","hooks":{}}`,
			`{"$schema":"` + HooksSchema110 + `","hooks":null}`,
			`{"$schema":"` + HooksSchema110 + `","hooks":{},"extra":1}`,
		} {
			if _, _, err := ParsePortableHooks([]byte(bad), SpecVersion110); err == nil {
				t.Fatalf("accepted invalid outer hooks.json: %s", bad)
			}
		}
	})

	t.Run("version mismatch with 1.0.0 plugin.json", func(t *testing.T) {
		raw := []byte(`{"$schema":"` + HooksSchema110 + `","hooks":{}}`)
		if _, _, err := ParsePortableHooks(raw, SpecVersion100); err == nil {
			t.Fatal("accepted 1.1.0 hooks.json for 1.0.0 plugin")
		}
	})

	t.Run("per-event and per-handler failure isolation", func(t *testing.T) {
		doc := map[string]any{
			"$schema": HooksSchema110,
			"hooks": map[string]any{
				"UnknownEvent": []any{map[string]any{"command": "echo"}},
				"SessionStart": []any{}, // empty array skipped
				"PreToolUse": []any{
					map[string]any{"command": "./hooks/ok", "args": []string{"${PLUGIN_ROOT}/p"}, "extensions": map[string]any{"com.example.x": map[string]any{"a": 1}}},
					map[string]any{"command": "/abs/path"}, // invalid command
					map[string]any{"command": "echo", "extra": true},
					map[string]any{"command": "echo", "extensions": "not-an-object"},
					map[string]any{"command": "echo", "extensions": map[string]any{"com.example.x": 123}},
					map[string]any{"command": "echo", "args": []any{nil}},
				},
			},
		}
		raw, _ := json.Marshal(doc)
		parsed, diags, err := ParsePortableHooks(raw, SpecVersion110)
		if err != nil {
			t.Fatalf("unexpected outer error: %v", err)
		}
		if len(parsed["PreToolUse"]) != 1 {
			t.Fatalf("expected 1 valid PreToolUse handler, got %+v", parsed)
		}
		if len(diags) != 7 {
			t.Fatalf("expected 7 isolated diagnostics, got %d: %+v", len(diags), diags)
		}
	})
}

func TestInvokePortableHookContract(t *testing.T) {
	root := fixturePlugin(t)
	dataDir, _ := canonicalRoot(t.TempDir())
	env := append(Environment(root, dataDir, nil), "PICOCLAW_PORTABLE_HOOK_HELPER=1")
	helperPath := filepath.Join(root, "helper.exe")

	makeHook := func(mode, extraArg string) PortableHook {
		args := []string{"-test.run=^TestPortableHookHelper$", "--", "-mode=" + mode}
		if extraArg != "" {
			args = append(args, "-echo-arg="+Expand(extraArg, root, dataDir))
		}
		return PortableHook{
			PluginID: "demo",
			Name:     "demo:SessionStart#1",
			Event:    PortableHookEventSessionStart,
			Command:  helperPath,
			Args:     args,
			Dir:      root,
			Env:      env,
		}
	}

	ctx := context.Background()
	input := map[string]any{"hook_event_name": "SessionStart", "session_id": "s1", "cwd": root}

	// No opinion (JSON whitespace only)
	raw, hasOut, err := InvokePortableHook(ctx, makeHook("no-opinion", ""), input, 5*time.Second)
	if err != nil || hasOut || len(raw) != 0 {
		t.Fatalf("no-opinion: raw=%q hasOut=%v err=%v", raw, hasOut, err)
	}

	// Empty object {} is valid JSON object at transport level, rejected by every event schema parser.
	raw, hasOut, err = InvokePortableHook(ctx, makeHook("empty-obj", ""), input, 5*time.Second)
	if err != nil || !hasOut {
		t.Fatalf("empty-obj invoke: raw=%q hasOut=%v err=%v", raw, hasOut, err)
	}
	if _, err := ParseSessionStartOutput(raw); err == nil {
		t.Fatal("ParseSessionStartOutput accepted {}")
	}
	if _, err := ParseUserPromptSubmitOutput(raw); err == nil {
		t.Fatal("ParseUserPromptSubmitOutput accepted {}")
	}
	if _, err := ParsePreToolUseOutput(raw); err == nil {
		t.Fatal("ParsePreToolUseOutput accepted {}")
	}
	if _, err := ParsePostToolUseOutput(raw); err == nil {
		t.Fatal("ParsePostToolUseOutput accepted {}")
	}
	if _, err := ParseStopOutput(raw); err == nil {
		t.Fatal("ParseStopOutput accepted {}")
	}

	// Nonzero exit is a handler failure.
	if _, _, err := InvokePortableHook(ctx, makeHook("nonzero", ""), input, 5*time.Second); err == nil {
		t.Fatal("nonzero exit did not fail")
	}

	// Multiple JSON objects on stdout is invalid.
	if _, _, err := InvokePortableHook(ctx, makeHook("trailing", ""), input, 5*time.Second); err == nil {
		t.Fatal("trailing JSON object did not fail")
	}

	// Exceeding stdout cap cancels the runaway child immediately instead of
	// waiting out the full timeout.
	start := time.Now()
	_, _, overflowErr := InvokePortableHook(ctx, makeHook("overflow-hang", ""), input, 15*time.Second)
	elapsed := time.Since(start)
	if overflowErr == nil || !strings.Contains(overflowErr.Error(), "exceeded") {
		t.Fatalf("expected overflow error, got: %v", overflowErr)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("overflow did not cancel runaway child promptly: elapsed=%v", elapsed)
	}

	// Echo verifies cwd=PLUGIN_ROOT, env PLUGIN_ROOT/PLUGIN_DATA, and single non-recursive arg expansion.
	raw, hasOut, err = InvokePortableHook(ctx, makeHook("echo", "${PLUGIN_ROOT}/x:${PLUGIN_DATA}/y:${UNKNOWN}"), input, 5*time.Second)
	if err != nil || !hasOut {
		t.Fatalf("echo invoke failed: hasOut=%v err=%v", hasOut, err)
	}
	ctxText, err := ParseSessionStartOutput(raw)
	if err != nil {
		t.Fatalf("ParseSessionStartOutput: %v", err)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(ctxText), &got); err != nil {
		t.Fatalf("unmarshal echo payload: %v", err)
	}
	if got["cwd"] != root || got["plugin_root"] != root || got["plugin_data"] != dataDir {
		t.Fatalf("unexpected env/cwd: %+v", got)
	}
	if wantArg := root + "/x:" + dataDir + "/y:${UNKNOWN}"; got["arg"] != wantArg {
		t.Fatalf("arg=%q, want %q", got["arg"], wantArg)
	}
}

func TestPortableHookOutputParsers(t *testing.T) {
	// UserPromptSubmit
	if dec, err := ParseUserPromptSubmitOutput([]byte(`{"additional_context":"hi"}`)); err != nil || dec.AdditionalContext != "hi" {
		t.Fatalf("ups context: %+v %v", dec, err)
	}
	if dec, err := ParseUserPromptSubmitOutput([]byte(`{"decision":"deny","reason":"nope"}`)); err != nil || dec.Decision != "deny" || dec.Reason != "nope" {
		t.Fatalf("ups deny: %+v %v", dec, err)
	}
	for _, bad := range []string{
		`{"additional_context":""}`,
		`{"decision":"deny","reason":""}`,
		`{"decision":"allow"}`,
		`{"additional_context":"a","decision":"deny","reason":"b"}`,
	} {
		if _, err := ParseUserPromptSubmitOutput([]byte(bad)); err == nil {
			t.Fatalf("ParseUserPromptSubmitOutput accepted %s", bad)
		}
	}

	// PreToolUse
	if dec, err := ParsePreToolUseOutput([]byte(`{"decision":"allow"}`)); err != nil || dec.Decision != "allow" {
		t.Fatalf("pre allow: %+v %v", dec, err)
	}
	if dec, err := ParsePreToolUseOutput([]byte(`{"decision":"deny","reason":"blocked"}`)); err != nil || dec.Decision != "deny" || dec.Reason != "blocked" {
		t.Fatalf("pre deny: %+v %v", dec, err)
	}
	for _, bad := range []string{
		`{"decision":"allow","reason":"extra"}`,
		`{"decision":"deny"}`,
		`{"decision":"deny","reason":""}`,
		`{"decision":"ask"}`,
	} {
		if _, err := ParsePreToolUseOutput([]byte(bad)); err == nil {
			t.Fatalf("ParsePreToolUseOutput accepted %s", bad)
		}
	}

	// Stop
	if dec, err := ParseStopOutput([]byte(`{"decision":"continue","reason":"run tests"}`)); err != nil || dec.Decision != "continue" || dec.Reason != "run tests" {
		t.Fatalf("stop continue: %+v %v", dec, err)
	}
	for _, bad := range []string{
		`{"decision":"continue"}`,
		`{"decision":"continue","reason":""}`,
		`{"decision":"stop","reason":"x"}`,
		`{"decision":"continue","reason":"x","extra":true}`,
	} {
		if _, err := ParseStopOutput([]byte(bad)); err == nil {
			t.Fatalf("ParseStopOutput accepted %s", bad)
		}
	}
}
