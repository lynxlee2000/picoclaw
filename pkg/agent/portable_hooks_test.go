package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/plugins"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/session"
	"github.com/sipeed/picoclaw/pkg/tools"
	fstools "github.com/sipeed/picoclaw/pkg/tools/fs"
	integrationtools "github.com/sipeed/picoclaw/pkg/tools/integration"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

// TestAgentPortableHookHelper doubles as an offline portable hook handler
// subprocess for AgentLoop integration tests.
func TestAgentPortableHookHelper(t *testing.T) {
	isHelper := false
	var logFile, behavior string
	for _, arg := range os.Args {
		switch {
		case arg == "-portable-hook-helper":
			isHelper = true
		case strings.HasPrefix(arg, "-log="):
			logFile = strings.TrimPrefix(arg, "-log=")
		case strings.HasPrefix(arg, "-behavior="):
			behavior = strings.TrimPrefix(arg, "-behavior=")
		}
	}
	if !isHelper {
		return
	}
	stdin, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(9)
	}
	if logFile != "" {
		f, openErr := os.OpenFile(logFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if openErr == nil {
			_, _ = f.Write(append(stdin, '\n'))
			_ = f.Close()
		}
	}

	var evt map[string]any
	_ = json.Unmarshal(stdin, &evt)

	writeJSON := func(v any) {
		data, _ := json.Marshal(v)
		_, _ = os.Stdout.Write(data)
		os.Exit(0)
	}

	switch behavior {
	case "session-context":
		writeJSON(map[string]any{"additional_context": "SESSION_RULE_ALPHA"})
	case "prompt-context":
		writeJSON(map[string]any{"additional_context": "PROMPT_CONTEXT_BETA"})
	case "prompt-deny":
		writeJSON(map[string]any{"decision": "deny", "reason": "blocked by prompt policy"})
	case "prompt-deny-if-secret":
		if prompt, _ := evt["prompt"].(string); strings.Contains(prompt, "DENY_ME") {
			writeJSON(map[string]any{"decision": "deny", "reason": "blocked first prompt"})
		}
		os.Exit(0)
	case "pre-deny":
		writeJSON(map[string]any{"decision": "deny", "reason": "tool forbidden by hook"})
	case "pre-allow":
		writeJSON(map[string]any{"decision": "allow"})
	case "post-context":
		writeJSON(map[string]any{"additional_context": "POST_TOOL_NOTE_GAMMA"})
	case "stop-continue-once":
		if active, _ := evt["continuation_active"].(bool); !active {
			writeJSON(map[string]any{"decision": "continue", "reason": "verify final checklist"})
		}
		os.Exit(0)
	case "stop-continue-once-delayed":
		if active, _ := evt["continuation_active"].(bool); !active {
			time.Sleep(150 * time.Millisecond)
			writeJSON(map[string]any{"decision": "continue", "reason": "verify final checklist"})
		}
		os.Exit(0)
	case "stop-continue-always":
		writeJSON(map[string]any{"decision": "continue", "reason": "keep going"})
	case "fail":
		os.Exit(4)
	case "no-opinion":
		os.Exit(0)
	default:
		os.Exit(0)
	}
}

type scriptedChatProvider struct {
	mu       sync.Mutex
	calls    [][]providers.Message
	handlers []func(messages []providers.Message) (*providers.LLMResponse, error)
}

func (p *scriptedChatProvider) Chat(
	_ context.Context,
	messages []providers.Message,
	_ []providers.ToolDefinition,
	_ string,
	_ map[string]any,
) (*providers.LLMResponse, error) {
	p.mu.Lock()
	idx := len(p.calls)
	p.calls = append(p.calls, cloneProviderMessages(messages))
	var fn func([]providers.Message) (*providers.LLMResponse, error)
	if idx < len(p.handlers) {
		fn = p.handlers[idx]
	}
	p.mu.Unlock()
	if fn != nil {
		return fn(messages)
	}
	return &providers.LLMResponse{Content: "done"}, nil
}

func (p *scriptedChatProvider) GetDefaultModel() string { return "mock-model" }

func (p *scriptedChatProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.calls)
}

func (p *scriptedChatProvider) callMessages(i int) []providers.Message {
	p.mu.Lock()
	defer p.mu.Unlock()
	return cloneProviderMessages(p.calls[i])
}

func copyPortableHookBinary(t *testing.T, root string) string {
	t.Helper()
	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	name := "hook-helper"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	target := filepath.Join(root, "hooks", name)
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(out, in)
	closeErr := out.Close()
	if err != nil {
		t.Fatal(err)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	return "./hooks/" + name
}

func setupPortableHookLoop(
	t *testing.T,
	provider providers.LLMProvider,
	hooksByEvent map[string][]map[string]any,
) (*AgentLoop, string) {
	t.Helper()
	workspace := t.TempDir()
	pluginRoot := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = workspace
	cfg.Agents.Defaults.ModelName = "mock-model"
	cfg.ModelList = []*config.ModelConfig{{ModelName: "mock-model", Model: "openai/mock-model"}}

	writeJSON := func(rel string, v any) {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		full := filepath.Join(pluginRoot, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeJSON("plugin.json", map[string]any{
		"$schema":     plugins.ManifestSchema110,
		"name":        "portable-hooks-test",
		"displayName": "Portable Hooks Test",
	})
	writeJSON("hooks.json", map[string]any{
		"$schema": plugins.HooksSchema110,
		"hooks":   hooksByEvent,
	})
	cfg.Plugins = config.PluginsConfig{
		Enabled:       true,
		Directories:   []string{filepath.Join(pluginRoot, "none")},
		DataDir:       t.TempDir(),
		InitTimeoutMS: 5000,
		CallTimeoutMS: 5000,
		StartupWaitMS: 5000,
		Entries: map[string]config.PluginEntryConfig{
			"portable-hooks-test": {
				Enabled:    true,
				Path:       pluginRoot,
				AllowHooks: true,
			},
		},
	}

	mb := bus.NewMessageBus()
	t.Cleanup(mb.Close)
	al := NewAgentLoop(cfg, mb, provider)
	t.Cleanup(al.Close)
	return al, pluginRoot
}

func readRecordedEvents(t *testing.T, logFile string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(logFile)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var events []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var evt map[string]any
		if err := json.Unmarshal([]byte(line), &evt); err != nil {
			t.Fatalf("parse recorded event %q: %v", line, err)
		}
		events = append(events, evt)
	}
	return events
}

func makeHelperHandler(cmd, logFile, behavior string) map[string]any {
	return map[string]any{
		"command": cmd,
		"args": []string{
			"-test.run=^TestAgentPortableHookHelper$",
			"--",
			"-portable-hook-helper",
			"-log=" + logFile,
			"-behavior=" + behavior,
		},
	}
}

func TestPortableHooks_SessionStartAndUserPromptSubmit(t *testing.T) {
	t.Setenv("PICOCLAW_AGENT_PORTABLE_HOOK_HELPER", "1")
	logFile := filepath.Join(t.TempDir(), "events.jsonl")

	provider := &scriptedChatProvider{}
	// First build a temporary plugin root to install the helper binary, then wire it.
	helperDir := t.TempDir()
	cmd := copyPortableHookBinary(t, helperDir)
	absHelper := filepath.Join(helperDir, strings.TrimPrefix(cmd, "./"))

	// Create loop with a symlink-free copied helper inside plugin root.
	al, pluginRoot := setupPortableHookLoop(t, provider, map[string][]map[string]any{
		"SessionStart":     {makeHelperHandler("./hooks/helper", logFile, "session-context")},
		"UserPromptSubmit": {makeHelperHandler("./hooks/helper", logFile, "prompt-context")},
	})
	// Place binary at pluginRoot/hooks/helper.
	helperBytes, err := os.ReadFile(absHelper)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pluginRoot, "hooks"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginRoot, "hooks", "helper"), helperBytes, 0o700); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	resp, err := al.ProcessDirect(ctx, "hello first turn", "session-alpha")
	if err != nil || resp != "done" {
		t.Fatalf("turn 1: resp=%q err=%v", resp, err)
	}
	msgs1 := provider.callMessages(0)
	joined1 := messagesText(msgs1)
	if !strings.Contains(joined1, "SESSION_RULE_ALPHA") {
		t.Fatalf("turn 1 missing SessionStart additional_context: %s", joined1)
	}
	if !strings.Contains(joined1, "PROMPT_CONTEXT_BETA") {
		t.Fatalf("turn 1 missing UserPromptSubmit additional_context: %s", joined1)
	}

	// Second turn in the same session: SessionStart must NOT run again; UserPromptSubmit MUST run again.
	resp, err = al.ProcessDirect(ctx, "hello second turn", "session-alpha")
	if err != nil || resp != "done" {
		t.Fatalf("turn 2: resp=%q err=%v", resp, err)
	}
	events := readRecordedEvents(t, logFile)
	var ssCount, upsCount int
	for _, evt := range events {
		switch evt["hook_event_name"] {
		case "SessionStart":
			ssCount++
		case "UserPromptSubmit":
			upsCount++
		}
	}
	if ssCount != 1 || upsCount != 2 {
		t.Fatalf("expected 1 SessionStart and 2 UserPromptSubmit events, got ss=%d ups=%d (%+v)", ssCount, upsCount, events)
	}
	if events[0]["hook_event_name"] != "SessionStart" || events[1]["hook_event_name"] != "UserPromptSubmit" {
		t.Fatalf("expected SessionStart before UserPromptSubmit on turn 1, got %+v", events)
	}
	// Run the real /clear command and verify SessionStart runs again with a
	// new session_id on the next prompt.
	if _, err := al.ProcessDirect(ctx, "/clear", "session-alpha"); err != nil {
		t.Fatalf("/clear failed: %v", err)
	}
	if _, err := al.ProcessDirect(ctx, "hello after clear", "session-alpha"); err != nil {
		t.Fatalf("turn after clear: %v", err)
	}
	eventsAfterClear := readRecordedEvents(t, logFile)
	var sessionIDs []string
	for _, evt := range eventsAfterClear {
		if evt["hook_event_name"] == "SessionStart" {
			sessionIDs = append(sessionIDs, evt["session_id"].(string))
		}
	}
	if len(sessionIDs) != 2 || sessionIDs[0] == sessionIDs[1] {
		t.Fatalf("expected 2 distinct SessionStart session_ids across clear, got %v", sessionIDs)
	}
}

func TestPortableHooks_PreToolUseAllowRespectsPolicyBoundaries(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Tools.Exec.UnknownCommandPolicy = config.ExecUnknownCommandAsk
	mb := bus.NewMessageBus()
	defer mb.Close()
	al := NewAgentLoop(cfg, mb, &scriptedChatProvider{})
	defer al.Close()

	hook := &execUnknownCommandApprovalHook{agent: al}
	// Unknown command without portable allow fails closed (no interactive user).
	req := &ToolApprovalRequest{
		Tool:      "exec",
		Arguments: map[string]any{"command": "totally_custom_unknown_tool_xyz --flag"},
	}
	if dec, err := hook.ApproveTool(context.Background(), req); err != nil || dec.Approved {
		t.Fatalf("expected denial without portable allow: dec=%+v err=%v", dec, err)
	}
	// With portable PreToolUse allow, discretionary ask permission is satisfied.
	req.PortableHookAllowed = true
	if dec, err := hook.ApproveTool(context.Background(), req); err != nil || !dec.Approved {
		t.Fatalf("expected portable allow to satisfy discretionary ask: dec=%+v err=%v", dec, err)
	}
	// With explicit block policy, portable allow MUST NOT override policy (§7.3.6).
	cfg.Tools.Exec.UnknownCommandPolicy = config.ExecUnknownCommandBlock
	if dec, err := hook.ApproveTool(context.Background(), req); err != nil || dec.Approved {
		t.Fatalf("portable allow must not override block policy: dec=%+v err=%v", dec, err)
	}
}

func TestPortableHooks_UserPromptSubmitDenyPreventsModelAndContext(t *testing.T) {
	t.Setenv("PICOCLAW_AGENT_PORTABLE_HOOK_HELPER", "1")
	logFile := filepath.Join(t.TempDir(), "events.jsonl")
	provider := &scriptedChatProvider{}

	al, pluginRoot := setupPortableHookLoop(t, provider, map[string][]map[string]any{
		"UserPromptSubmit": {
			makeHelperHandler("./hooks/helper", logFile, "prompt-context"),
			makeHelperHandler("./hooks/helper", logFile, "prompt-deny"),
		},
	})
	installTestBinaryAt(t, filepath.Join(pluginRoot, "hooks", "helper"))

	resp, err := al.ProcessDirect(context.Background(), "forbidden request", "session-deny")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(resp, "blocked by prompt policy") {
		t.Fatalf("denial reason not returned to submitter: %q", resp)
	}
	if provider.callCount() != 0 {
		t.Fatalf("model was called %d times despite UserPromptSubmit deny", provider.callCount())
	}
}

func TestPortableHooks_PreToolUseDenyAndPostToolUseContext(t *testing.T) {
	t.Setenv("PICOCLAW_AGENT_PORTABLE_HOOK_HELPER", "1")
	logFile := filepath.Join(t.TempDir(), "events.jsonl")

	provider := &scriptedChatProvider{
		handlers: []func([]providers.Message) (*providers.LLMResponse, error){
			func(_ []providers.Message) (*providers.LLMResponse, error) {
				return &providers.LLMResponse{
					ToolCalls: []providers.ToolCall{{
						ID:        "call-read-1",
						Type:      "function",
						Name:      "read_file",
						Arguments: map[string]any{"path": "note.txt"},
					}},
				}, nil
			},
			func(msgs []providers.Message) (*providers.LLMResponse, error) {
				if !strings.Contains(messagesText(msgs), "POST_TOOL_NOTE_GAMMA") {
					return &providers.LLMResponse{Content: "missing-post-context"}, nil
				}
				return &providers.LLMResponse{Content: "saw-post-context"}, nil
			},
		},
	}

	al, pluginRoot := setupPortableHookLoop(t, provider, map[string][]map[string]any{
		"PreToolUse":  {makeHelperHandler("./hooks/helper", logFile, "no-opinion")},
		"PostToolUse": {makeHelperHandler("./hooks/helper", logFile, "post-context")},
	})
	installTestBinaryAt(t, filepath.Join(pluginRoot, "hooks", "helper"))
	workspace := al.GetConfig().WorkspacePath()
	if err := os.WriteFile(filepath.Join(workspace, "note.txt"), []byte("hello world\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	resp, err := al.ProcessDirect(context.Background(), "read note.txt", "session-tools")
	if err != nil {
		t.Fatalf("ProcessDirect error: %v", err)
	}
	if resp != "saw-post-context" {
		t.Fatalf("resp=%q, want saw-post-context", resp)
	}

	events := readRecordedEvents(t, logFile)
	if len(events) != 2 {
		t.Fatalf("expected PreToolUse + PostToolUse, got %d events: %+v", len(events), events)
	}
	pre, post := events[0], events[1]
	if pre["hook_event_name"] != "PreToolUse" || post["hook_event_name"] != "PostToolUse" {
		t.Fatalf("unexpected events: %+v", events)
	}
	if pre["tool_use_id"] != "call-read-1" || post["tool_use_id"] != "call-read-1" {
		t.Fatalf("mismatched tool_use_id: pre=%v post=%v", pre["tool_use_id"], post["tool_use_id"])
	}
	preProf, _ := pre["tool_profile"].(map[string]any)
	postProf, _ := post["tool_profile"].(map[string]any)
	if preProf["name"] != "file.read" || postProf["name"] != "file.read" {
		t.Fatalf("expected file.read tool_profile: pre=%+v post=%+v", preProf, postProf)
	}
	wantNotePath := filepath.Join(workspace, "note.txt")
	preInput, _ := preProf["input"].(map[string]any)
	if preInput["path"] != wantNotePath {
		t.Fatalf("PreToolUse file.read path = %v, want %q", preInput["path"], wantNotePath)
	}
	postInput, _ := postProf["input"].(map[string]any)
	if postInput["path"] != wantNotePath {
		t.Fatalf("PostToolUse file.read path = %v, want %q", postInput["path"], wantNotePath)
	}
	// Verify PreToolUse deny skips tool execution and PostToolUse.
	denyLog := filepath.Join(t.TempDir(), "deny.jsonl")
	providerDeny := &scriptedChatProvider{
		handlers: []func([]providers.Message) (*providers.LLMResponse, error){
			func(_ []providers.Message) (*providers.LLMResponse, error) {
				return &providers.LLMResponse{
					ToolCalls: []providers.ToolCall{{
						ID:        "call-deny-1",
						Type:      "function",
						Name:      "read_file",
						Arguments: map[string]any{"path": "note.txt"},
					}},
				}, nil
			},
			func(msgs []providers.Message) (*providers.LLMResponse, error) {
				if strings.Contains(messagesText(msgs), "tool forbidden by hook") {
					return &providers.LLMResponse{Content: "denied-ok"}, nil
				}
				return &providers.LLMResponse{Content: "deny-missing"}, nil
			},
		},
	}
	alDeny, pluginRootDeny := setupPortableHookLoop(t, providerDeny, map[string][]map[string]any{
		"PreToolUse": {
			makeHelperHandler("./hooks/helper", denyLog, "pre-allow"),
			makeHelperHandler("./hooks/helper", denyLog, "pre-deny"),
		},
		"PostToolUse": {makeHelperHandler("./hooks/helper", denyLog, "post-context")},
	})
	installTestBinaryAt(t, filepath.Join(pluginRootDeny, "hooks", "helper"))
	resp, err = alDeny.ProcessDirect(context.Background(), "read note.txt", "session-deny-tool")
	if err != nil || resp != "denied-ok" {
		t.Fatalf("deny tool: resp=%q err=%v", resp, err)
	}
	for _, evt := range readRecordedEvents(t, denyLog) {
		if evt["hook_event_name"] == "PostToolUse" {
			t.Fatal("PostToolUse fired for a denied tool call")
		}
	}
}

func TestPortableHooks_StopContinuationAndCap(t *testing.T) {
	t.Setenv("PICOCLAW_AGENT_PORTABLE_HOOK_HELPER", "1")
	logFile := filepath.Join(t.TempDir(), "stop.jsonl")

	provider := &scriptedChatProvider{
		handlers: []func([]providers.Message) (*providers.LLMResponse, error){
			func(_ []providers.Message) (*providers.LLMResponse, error) {
				return &providers.LLMResponse{Content: "first draft"}, nil
			},
			func(msgs []providers.Message) (*providers.LLMResponse, error) {
				joined := messagesText(msgs)
				if !strings.Contains(joined, "first draft") || !strings.Contains(joined, "verify final checklist") {
					return &providers.LLMResponse{Content: "missing-continuation"}, nil
				}
				return &providers.LLMResponse{Content: "verified final answer"}, nil
			},
		},
	}
	al, pluginRoot := setupPortableHookLoop(t, provider, map[string][]map[string]any{
		"Stop": {makeHelperHandler("./hooks/helper", logFile, "stop-continue-once")},
	})
	installTestBinaryAt(t, filepath.Join(pluginRoot, "hooks", "helper"))

	resp, err := al.ProcessDirect(context.Background(), "finish task", "session-stop")
	if err != nil {
		t.Fatalf("ProcessDirect error: %v", err)
	}
	if resp != "verified final answer" {
		t.Fatalf("resp=%q, want verified final answer", resp)
	}
	events := readRecordedEvents(t, logFile)
	if len(events) != 2 {
		t.Fatalf("expected 2 Stop events, got %d: %+v", len(events), events)
	}
	if events[0]["continuation_active"] != false || events[1]["continuation_active"] != true {
		t.Fatalf("unexpected continuation_active sequence: %+v", events)
	}

	// Verify positive finite continuation limit prevents infinite loops.
	capLog := filepath.Join(t.TempDir(), "stop-cap.jsonl")
	capProvider := &scriptedChatProvider{}
	alCap, pluginRootCap := setupPortableHookLoop(t, capProvider, map[string][]map[string]any{
		"Stop": {makeHelperHandler("./hooks/helper", capLog, "stop-continue-always")},
	})
	installTestBinaryAt(t, filepath.Join(pluginRootCap, "hooks", "helper"))
	if _, err := alCap.ProcessDirect(context.Background(), "loop test", "session-stop-cap"); err != nil {
		t.Fatalf("stop cap error: %v", err)
	}
	if got := capProvider.callCount(); got != maxPortableStopContinuations+1 {
		t.Fatalf("callCount=%d, want %d", got, maxPortableStopContinuations+1)
	}
}

func TestPortableToolProfileProjections(t *testing.T) {
	workspace := t.TempDir()
	absWorkspace, err := filepath.Abs(workspace)
	if err != nil {
		t.Fatal(err)
	}

	// 1. shell
	execTool, err := tools.NewExecToolWithConfig(workspace, true, config.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	shellBefore := portableToolProfileBefore(execTool, map[string]any{"command": "echo hi"})
	if shellBefore == nil || shellBefore.Name != "shell" {
		t.Fatalf("shell before = %+v", shellBefore)
	}
	if portableToolProfileBefore(execTool, map[string]any{"action": "poll", "session_id": "s1"}) != nil {
		t.Fatal("exec poll unexpectedly matched shell profile")
	}
	shellAfter := portableToolProfileAfter(execTool, map[string]any{"command": "echo hi"}, &toolshared.ToolResult{
		ForLLM:       "exit_code=1\nhi",
		PortableMeta: &toolshared.PortableResultMeta{Shell: &toolshared.ShellProfileResult{Output: "hi", ExitCode: 1}},
	})
	if shellAfter == nil || shellAfter.Name != "shell" {
		t.Fatalf("shell after = %+v", shellAfter)
	}
	if portableToolProfileAfter(execTool, map[string]any{"command": "echo hi"}, &toolshared.ToolResult{ForLLM: "detached"}) != nil {
		t.Fatal("shell without exit_code must omit tool_profile")
	}

	// 2. file.read & file.modify — relative paths must resolve under workspace, not process CWD.
	wantReadPath := filepath.Join(absWorkspace, "a", "b.txt")
	for _, readTool := range []toolshared.Tool{
		fstools.NewReadFileAutoTool(workspace, true, 0, 0, 0),
		fstools.NewReadFileTool(workspace, true, 0),
		fstools.NewReadFileLinesTool(workspace, true, 0, 0, 0),
	} {
		p := portableToolProfileBefore(readTool, map[string]any{"path": "a/b.txt"})
		if p == nil || p.Name != "file.read" {
			t.Fatalf("file.read before (%T) = %+v", readTool, p)
		}
		inp := p.Input.(toolshared.PortableFileReadInput)
		if inp.Path != wantReadPath {
			t.Fatalf("file.read path (%T) = %q, want %q", readTool, inp.Path, wantReadPath)
		}
		if p := portableToolProfileAfter(readTool, map[string]any{"path": "a/b.txt"}, toolshared.ErrorResult("not found")); p == nil || p.Name != "file.read" {
			t.Fatalf("file.read error after (%T) = %+v", readTool, p)
		}
	}

	writeTool := fstools.NewWriteFileTool(workspace, true)
	editTool := fstools.NewEditFileTool(workspace, true)
	appendTool := fstools.NewAppendFileTool(workspace, true)
	wantModifyPath := filepath.Join(absWorkspace, "x.txt")
	for _, tc := range []struct {
		tool toolshared.Tool
		kind string
	}{
		{writeTool, "write"},
		{editTool, "edit"},
		{appendTool, "edit"},
	} {
		p := portableToolProfileBefore(tc.tool, map[string]any{"path": "x.txt"})
		if p == nil || p.Name != "file.modify" {
			t.Fatalf("file.modify before (%s) = %+v", tc.kind, p)
		}
		inp := p.Input.(toolshared.PortableFileModifyInput)
		if len(inp.Operations) != 1 || inp.Operations[0].Kind != tc.kind || inp.Operations[0].Path != wantModifyPath {
			t.Fatalf("unexpected file.modify ops (%T): %+v, want path %q", tc.tool, inp, wantModifyPath)
		}
		after := portableToolProfileAfter(tc.tool, map[string]any{"path": "x.txt"}, toolshared.SilentResult("ok"))
		if after == nil {
			t.Fatalf("file.modify after nil")
		}
		raw, _ := json.Marshal(after.Result)
		if string(raw) != "{}" {
			t.Fatalf("file.modify success result = %s, want {}", raw)
		}
	}

	// 3. web.fetch
	fetchTool, err := integrationtools.NewWebFetchTool(10000, "markdown", 0)
	if err != nil {
		t.Fatal(err)
	}
	if p := portableToolProfileBefore(fetchTool, map[string]any{"url": "https://example.org/docs"}); p == nil || p.Name != "web.fetch" {
		t.Fatalf("web.fetch before = %+v", p)
	}
	if portableToolProfileBefore(fetchTool, map[string]any{"url": "ftp://example.org"}) != nil {
		t.Fatal("non-http url matched web.fetch")
	}
	if portableToolProfileAfter(fetchTool, map[string]any{"url": "https://example.org"}, toolshared.ErrorResult("dns failed")) != nil {
		t.Fatal("web.fetch without HTTP status must omit tool_profile")
	}
	wfAfter := portableToolProfileAfter(fetchTool, map[string]any{"url": "https://example.org"}, &toolshared.ToolResult{
		ForLLM:       "not found",
		PortableMeta: &toolshared.PortableResultMeta{WebFetch: &toolshared.WebFetchProfileResult{StatusCode: 404, Text: "not found"}},
	})
	if wfAfter == nil || wfAfter.Name != "web.fetch" {
		t.Fatalf("web.fetch 404 after = %+v", wfAfter)
	}

	// 4. web.search
	searchTool := &integrationtools.WebSearchTool{}
	if p := portableToolProfileBefore(searchTool, map[string]any{"query": "  agent plugins 1.1.0  "}); p == nil || p.Name != "web.search" {
		t.Fatalf("web.search before = %+v", p)
	}
	wsAfter := portableToolProfileAfter(searchTool, map[string]any{"query": "agent plugins"}, &toolshared.ToolResult{
		ForLLM: "1. Spec\n   https://agent-plugins.org\n   Portable format",
		PortableMeta: &toolshared.PortableResultMeta{
			WebSearch: &toolshared.WebSearchProfileResult{
				Items: toolshared.ParseWebSearchItems("1. Spec\n   https://agent-plugins.org\n   Portable format"),
			},
		},
	})
	if wsAfter == nil || wsAfter.Name != "web.search" {
		t.Fatalf("web.search after = %+v", wsAfter)
	}
	wsRes := wsAfter.Result.(portableWebSearchResult)
	if len(wsRes.Items) != 1 || wsRes.Items[0].URL != "https://agent-plugins.org" || wsRes.Items[0].Title != "Spec" {
		t.Fatalf("unexpected web.search items: %+v", wsRes.Items)
	}

	// 5. mcp
	mcpTool := integrationtools.NewMCPTool(nil, "srv", &sdk.Tool{Name: "get_weather"})
	mcpBefore := portableToolProfileBefore(mcpTool, map[string]any{"city": "Paris"})
	if mcpBefore == nil || mcpBefore.Name != "mcp" {
		t.Fatalf("mcp before = %+v", mcpBefore)
	}
	if portableToolProfileAfter(mcpTool, nil, toolshared.ErrorResult("transport error")) != nil {
		t.Fatal("mcp transport failure must omit tool_profile")
	}
	mcpAfter := portableToolProfileAfter(mcpTool, nil, &toolshared.ToolResult{
		ForLLM:  "boom",
		IsError: true,
		PortableMeta: &toolshared.PortableResultMeta{
			MCPCallResult: &sdk.CallToolResult{
				IsError: true,
				Content: []sdk.Content{&sdk.TextContent{Text: "boom"}},
			},
		},
	})
	if mcpAfter == nil || mcpAfter.Name != "mcp" {
		t.Fatalf("mcp isError after = %+v", mcpAfter)
	}

	// 6. Unrecognized tool must NOT match by name alone.
	if portableToolProfileBefore(&fakeNamedTool{name: "read_file"}, map[string]any{"path": "/etc/hosts"}) != nil {
		t.Fatal("arbitrary tool matched file.read by name alone")
	}
}

type fakeNamedTool struct{ name string }

func (f *fakeNamedTool) Name() string               { return f.name }
func (f *fakeNamedTool) Description() string        { return "" }
func (f *fakeNamedTool) Parameters() map[string]any { return nil }
func (f *fakeNamedTool) Execute(context.Context, map[string]any) *toolshared.ToolResult {
	return toolshared.NewToolResult("")
}

func installTestBinaryAt(t *testing.T, dest string) {
	t.Helper()
	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, data, 0o700); err != nil {
		t.Fatal(err)
	}
}

func messagesText(msgs []providers.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		b.WriteString(m.Role)
		b.WriteString(": ")
		b.WriteString(m.Content)
		b.WriteByte('\n')
	}
	return b.String()
}

func TestPortableHooks_SessionStartRollbackOnFirstPromptDeny(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "rollback.jsonl")
	provider := &scriptedChatProvider{}
	al, pluginRoot := setupPortableHookLoop(t, provider, map[string][]map[string]any{
		"SessionStart":     {makeHelperHandler("./hooks/helper", logFile, "session-context")},
		"UserPromptSubmit": {makeHelperHandler("./hooks/helper", logFile, "prompt-deny-if-secret")},
	})
	installTestBinaryAt(t, filepath.Join(pluginRoot, "hooks", "helper"))

	// First prompt is denied: SessionStart's started flag must be rolled back.
	resp, err := al.ProcessDirect(context.Background(), "DENY_ME first", "session-rollback")
	if err != nil || !strings.Contains(resp, "blocked first prompt") {
		t.Fatalf("first turn: resp=%q err=%v", resp, err)
	}
	if provider.callCount() != 0 {
		t.Fatalf("model called on denied prompt")
	}

	// Second prompt is allowed: SessionStart must fire again and deliver SESSION_RULE_ALPHA.
	resp, err = al.ProcessDirect(context.Background(), "allowed prompt", "session-rollback")
	if err != nil || resp != "done" {
		t.Fatalf("second turn: resp=%q err=%v", resp, err)
	}
	if !strings.Contains(messagesText(provider.callMessages(0)), "SESSION_RULE_ALPHA") {
		t.Fatalf("second turn lost SessionStart context after first prompt denial")
	}
}

func TestPortableHooks_DeleteSessionEpochLRUCapAndNoHistoryCleanup(t *testing.T) {
	// 1. DeleteSession preserves monotonic non-reused session_id epoch.
	logFile := filepath.Join(t.TempDir(), "delete-epoch.jsonl")
	provider := &scriptedChatProvider{}
	al, pluginRoot := setupPortableHookLoop(t, provider, map[string][]map[string]any{
		"SessionStart": {makeHelperHandler("./hooks/helper", logFile, "session-context")},
	})
	installTestBinaryAt(t, filepath.Join(pluginRoot, "hooks", "helper"))

	const sessAlias = "session-delete-epoch"
	if _, err := al.ProcessDirect(context.Background(), "first", sessAlias); err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	firstEvents := readRecordedEvents(t, logFile)
	if len(firstEvents) != 1 {
		t.Fatalf("expected 1 initial SessionStart event, got %+v", firstEvents)
	}
	routedKey, _ := firstEvents[0]["session_id"].(string)
	if routedKey == "" {
		t.Fatalf("empty session_id in %+v", firstEvents[0])
	}
	ag := al.GetRegistry().GetDefaultAgent()
	deleter := ag.Sessions.(sessionDeleter)
	if err := al.DeleteSession(context.Background(), deleter, routedKey, false); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if _, err := al.ProcessDirect(context.Background(), "recreated", sessAlias); err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	events := readRecordedEvents(t, logFile)
	var ids []string
	for _, evt := range events {
		if evt["hook_event_name"] == "SessionStart" {
			ids = append(ids, evt["session_id"].(string))
		}
	}
	if len(ids) != 2 || ids[0] == ids[1] {
		t.Fatalf("DeleteSession reused session_id: %v", ids)
	}

	// 2. LRU cap keeps r.sessions bounded and evicted keys get a fresh epoch if recreated.
	var reg portableHookRegistry
	firstID, firstOK := reg.markSessionStarted("main", "evict-me")
	if !firstOK || firstID != "evict-me" {
		t.Fatalf("initial markSessionStarted = (%q, %v)", firstID, firstOK)
	}
	for i := range maxPortableSessionStates + 20 {
		reg.markSessionStarted("main", fmt.Sprintf("fill-%d", i))
	}
	reg.mu.RLock()
	size := len(reg.sessions)
	reg.mu.RUnlock()
	if size > maxPortableSessionStates {
		t.Fatalf("sessions map exceeded cap: %d > %d", size, maxPortableSessionStates)
	}
	recreatedID, recreatedOK := reg.markSessionStarted("main", "evict-me")
	if !recreatedOK || recreatedID == firstID {
		t.Fatalf("evicted session reused old session_id: first=%q recreated=%q ok=%v", firstID, recreatedID, recreatedOK)
	}

	// 3. NoHistory turn cleans up its r.sessions entry when finished.
	noHistOpts := makeTestProcessOpts("ephemeral-no-history")
	noHistOpts.NoHistory = true
	ts := newTurnState(ag, noHistOpts, turnEventScope{
		turnID:  "turn-no-hist",
		context: newTurnContext(nil, nil, nil),
	})
	ts.al = al
	if _, err := al.runTurn(context.Background(), ts, NewPipeline(al)); err != nil {
		t.Fatalf("NoHistory runTurn: %v", err)
	}
	al.portableHooks.mu.RLock()
	_, leaked := al.portableHooks.sessions[portableSessionMapKey(ag.ID, "ephemeral-no-history")]
	al.portableHooks.mu.RUnlock()
	if leaked {
		t.Fatal("NoHistory turn leaked entry in portableHooks.sessions")
	}
}

func TestPortableHooks_InvokeHandlersRespectsCanceledContext(t *testing.T) {
	al := &AgentLoop{}
	handlers := make([]portableHookEntry, portableHookMaxConcurrency*2)
	for i := range handlers {
		handlers[i] = portableHookEntry{
			pluginID: "p",
			handler:  plugins.PortableHook{Name: fmt.Sprintf("h-%d", i), Event: plugins.PortableHookEventPreToolUse, Command: "nonexistent"},
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	outcomes := al.invokePortableHandlers(ctx, handlers, map[string]any{"x": 1})
	if time.Since(start) > time.Second {
		t.Fatalf("invokePortableHandlers blocked on canceled context")
	}
	if len(outcomes) != len(handlers) {
		t.Fatalf("outcomes len = %d, want %d", len(outcomes), len(handlers))
	}
	for i, out := range outcomes {
		if !errors.Is(out.err, context.Canceled) {
			t.Fatalf("outcome[%d].err = %v, want context.Canceled", i, out.err)
		}
	}
}

func TestPortableHooks_StopStateMachineFixes(t *testing.T) {
	t.Run("empty response does not feed fallback text back to model on Stop continuation", func(t *testing.T) {
		logFile := filepath.Join(t.TempDir(), "stop-empty.jsonl")
		var secondMsgs []providers.Message
		provider := &scriptedChatProvider{
			handlers: []func([]providers.Message) (*providers.LLMResponse, error){
				func(_ []providers.Message) (*providers.LLMResponse, error) {
					return &providers.LLMResponse{Content: ""}, nil
				},
				func(msgs []providers.Message) (*providers.LLMResponse, error) {
					secondMsgs = cloneProviderMessages(msgs)
					return &providers.LLMResponse{Content: "real answer"}, nil
				},
			},
		}
		al, pluginRoot := setupPortableHookLoop(t, provider, map[string][]map[string]any{
			"Stop": {makeHelperHandler("./hooks/helper", logFile, "stop-continue-once")},
		})
		installTestBinaryAt(t, filepath.Join(pluginRoot, "hooks", "helper"))
		// Disable empty-content semantic retry so empty content reaches runPortableStop directly.
		al.cfg.Agents.Defaults.LLMRetryOnEmptyContent = false

		resp, err := al.ProcessDirect(context.Background(), "hello", "sess-stop-empty")
		if err != nil || resp != "real answer" {
			t.Fatalf("resp=%q err=%v", resp, err)
		}
		joined := messagesText(secondMsgs)
		if strings.Contains(joined, "no response to give") || strings.Contains(joined, "completed processing") {
			t.Fatalf("emptyResponseFallback text was fed back to model: %s", joined)
		}
	})

	t.Run("non-streaming continuation pairs assistant and continuation messages in loopWarnings", func(t *testing.T) {
		logFile := filepath.Join(t.TempDir(), "stop-pair.jsonl")
		var secondMsgs []providers.Message
		provider := &scriptedChatProvider{
			handlers: []func([]providers.Message) (*providers.LLMResponse, error){
				func(_ []providers.Message) (*providers.LLMResponse, error) {
					return &providers.LLMResponse{Content: "draft reply"}, nil
				},
				func(msgs []providers.Message) (*providers.LLMResponse, error) {
					secondMsgs = cloneProviderMessages(msgs)
					return &providers.LLMResponse{Content: "final reply"}, nil
				},
			},
		}
		al, pluginRoot := setupPortableHookLoop(t, provider, map[string][]map[string]any{
			"Stop": {makeHelperHandler("./hooks/helper", logFile, "stop-continue-once")},
		})
		installTestBinaryAt(t, filepath.Join(pluginRoot, "hooks", "helper"))
		al.waitPlugins(context.Background())
		ag := al.GetRegistry().GetDefaultAgent()
		// Force a threshold compaction between iteration 1 and iteration 2 so
		// reassembleActiveTurn runs and must preserve the (assistantMsg, contMsg)
		// pair from exec.loopWarnings without creating adjacent user messages.
		ag.ContextWindow = 200
		ag.SummarizeTokenPercent = 1

		ts := newTurnState(ag, makeTestProcessOpts("sess-stop-pair"), turnEventScope{
			turnID:  "turn-stop-pair",
			context: newTurnContext(nil, nil, nil),
		})
		ts.al = al
		pipeline := NewPipeline(al)
		if _, err := al.runTurn(context.Background(), ts, pipeline); err != nil {
			t.Fatalf("runTurn: %v", err)
		}
		// Verify alternating user -> assistant (draft) -> user (continuation) sequence.
		if len(secondMsgs) < 3 {
			t.Fatalf("expected >= 3 messages on continuation, got %+v", secondMsgs)
		}
		tail := secondMsgs[len(secondMsgs)-3:]
		if tail[0].Role != "user" || tail[1].Role != "assistant" || tail[1].Content != "draft reply" || tail[2].Role != "user" {
			t.Fatalf("unexpected continuation message alternation: %+v", tail)
		}
	})

	t.Run("streaming continuation failure does not swallow error as TurnCompleted", func(t *testing.T) {
		logFile := filepath.Join(t.TempDir(), "stop-stream-fail.jsonl")
		streamProv := &streamThenFailProvider{
			firstChunks: []string{"streamed draft"},
			firstResp:   &providers.LLMResponse{Content: "streamed draft"},
			secondErr:   errors.New("provider exploded on continuation"),
		}
		cfg := newConfiguredStreamingTestConfig(t, true, true, nil)
		cfg.Agents.Defaults.MaxLLMRetries = 0
		mb := bus.NewMessageBus()
		defer mb.Close()
		streamer := &recordingStreamer{}
		mb.SetStreamDelegate(configuredStreamingDelegate{streamer: streamer})
		al := NewAgentLoop(cfg, mb, streamProv)
		defer al.Close()

		helperBin := filepath.Join(t.TempDir(), "hook-helper")
		installTestBinaryAt(t, helperBin)
		al.portableHooks.register("stop-stream-test", nil, []plugins.PortableHook{{
			PluginID: "stop-stream-test",
			Name:     "stop-stream-test:Stop#1",
			Event:    plugins.PortableHookEventStop,
			Command:  helperBin,
			Args:     []string{"-test.run=^TestAgentPortableHookHelper$", "--", "-portable-hook-helper", "-log=" + logFile, "-behavior=stop-continue-once"},
			Dir:      filepath.Dir(helperBin),
		}})

		ag := al.GetRegistry().GetDefaultAgent()
		opts := makeTestProcessOpts("sess-stream-fail")
		opts.AllowInterimPublish = true
		opts.Dispatch.InboundContext = &bus.InboundContext{
			Channel: "pico", ChatID: "chat-1", SenderID: "u1", UserRecordID: "u-rec-1", ReplyRecordID: "r-rec-1",
		}
		ts := newTurnState(ag, opts, turnEventScope{
			turnID:  "turn-stream-fail",
			context: newTurnContext(opts.Dispatch.InboundContext, nil, nil),
		})
		ts.al = al
		res, err := al.runTurn(context.Background(), ts, NewPipeline(al))
		if err == nil {
			t.Fatal("expected error when continuation LLM call fails")
		}
		if errors.Is(err, errAfterCommit) {
			t.Fatalf("streaming draft mistakenly committed TurnCompleted and turned failure into errAfterCommit: %v", err)
		}
		if ts.committedStatus == transcript.TurnCompleted {
			t.Fatalf("ts.committedStatus = %q, must not be TurnCompleted", ts.committedStatus)
		}
		if res.status == TurnEndStatusCompleted {
			t.Fatalf("result status = %q, must not be completed", res.status)
		}
		if len(streamer.finalized) != 1 || streamer.finalized[0] != "streamed draft" {
			t.Fatalf("expected streamed draft finalized once, got %v", streamer.finalized)
		}
	})

	t.Run("steering preempting streaming draft persists draft to session history", func(t *testing.T) {
		logFile := filepath.Join(t.TempDir(), "stop-stream-steer.jsonl")
		streamProv := &configuredStreamingProvider{
			streamPlan: []configuredStreamingCall{
				{chunks: []string{"visible streamed draft"}, response: &providers.LLMResponse{Content: "visible streamed draft"}},
				{chunks: []string{"after steering"}, response: &providers.LLMResponse{Content: "after steering"}},
				{chunks: []string{"final after stop"}, response: &providers.LLMResponse{Content: "final after stop"}},
			},
		}
		cfg := newConfiguredStreamingTestConfig(t, true, true, nil)
		mb := bus.NewMessageBus()
		defer mb.Close()
		streamer := &recordingStreamer{}
		mb.SetStreamDelegate(configuredStreamingDelegate{streamer: streamer})
		al := NewAgentLoop(cfg, mb, streamProv)
		defer al.Close()

		helperBin := filepath.Join(t.TempDir(), "hook-helper")
		installTestBinaryAt(t, helperBin)
		al.portableHooks.register("stop-steer-test", nil, []plugins.PortableHook{{
			PluginID: "stop-steer-test",
			Name:     "stop-steer-test:Stop#1",
			Event:    plugins.PortableHookEventStop,
			Command:  helperBin,
			Args:     []string{"-test.run=^TestAgentPortableHookHelper$", "--", "-portable-hook-helper", "-log=" + logFile, "-behavior=stop-continue-once-delayed"},
			Dir:      filepath.Dir(helperBin),
		}})

		const sessKey = "sess-stream-steer"
		ag := al.GetRegistry().GetDefaultAgent()
		// Wait until Stop hook has started (written its event to logFile) before
		// enqueuing steering, so CallLLM's own steering check has already passed
		// and steering preempts runPortableStop specifically.
		doneWatch := make(chan struct{})
		defer close(doneWatch)
		go func() {
			for {
				select {
				case <-doneWatch:
					return
				default:
					if info, err := os.Stat(logFile); err == nil && info.Size() > 0 {
						if err := al.enqueueSteeringMessage(sessKey, ag.ID, providers.Message{
							Role: "user", Content: "redirect now",
						}); err != nil {
							t.Errorf("enqueueSteeringMessage: %v", err)
						}
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
		}()

		opts := makeTestProcessOpts(sessKey)
		opts.AllowInterimPublish = true
		opts.Dispatch.InboundContext = &bus.InboundContext{
			Channel: "pico", ChatID: "chat-steer", SenderID: "u1", UserRecordID: "u-steer-1", ReplyRecordID: "r-steer-1",
		}
		ts := newTurnState(ag, opts, turnEventScope{
			turnID:  "turn-stream-steer",
			context: newTurnContext(opts.Dispatch.InboundContext, nil, nil),
		})
		ts.al = al
		res, err := al.runTurn(context.Background(), ts, NewPipeline(al))
		if err != nil || res.finalContent != "final after stop" {
			t.Fatalf("runTurn: res=%+v err=%v", res, err)
		}
		hist, err := ag.Sessions.GetHistory(context.Background(), sessKey)
		if err != nil {
			t.Fatalf("GetHistory: %v", err)
		}
		draftIdx, steerIdx := -1, -1
		for i, m := range hist {
			if m.Role == "assistant" && m.Content == "visible streamed draft" && draftIdx < 0 {
				draftIdx = i
			}
			if m.Role == "user" && strings.Contains(m.Content, "redirect now") && steerIdx < 0 {
				steerIdx = i
			}
		}
		if draftIdx < 0 || steerIdx < 0 || draftIdx >= steerIdx {
			t.Fatalf("expected persisted streamed draft before steering message in history: draftIdx=%d steerIdx=%d hist=%+v", draftIdx, steerIdx, hist)
		}
	})
}

type streamThenFailProvider struct {
	mu          sync.Mutex
	calls       int
	firstChunks []string
	firstResp   *providers.LLMResponse
	secondErr   error
}

func (p *streamThenFailProvider) Chat(context.Context, []providers.Message, []providers.ToolDefinition, string, map[string]any) (*providers.LLMResponse, error) {
	return nil, p.secondErr
}

func (p *streamThenFailProvider) ChatStream(
	_ context.Context,
	_ []providers.Message,
	_ []providers.ToolDefinition,
	_ string,
	_ map[string]any,
	onChunk func(string),
) (*providers.LLMResponse, error) {
	p.mu.Lock()
	p.calls++
	n := p.calls
	p.mu.Unlock()
	if n == 1 {
		for _, ch := range p.firstChunks {
			onChunk(ch)
		}
		return p.firstResp, nil
	}
	return nil, p.secondErr
}

func (p *streamThenFailProvider) GetDefaultModel() string { return "mock-model" }

func TestPortableHooks_ContextBudgetCapAndMidTurnCompactionRetention(t *testing.T) {
	// 1. Oversized portable hook context is bounded by maxPortableHookContextRunes.
	huge := strings.Repeat("A", maxPortableHookContextRunes+5000)
	formatted := formatPortableHookContext([]string{huge})
	if !strings.Contains(formatted, "[plugin hook context truncated]") {
		t.Fatal("expected oversized portable hook context to be truncated")
	}
	if len(formatted) >= len(huge) {
		t.Fatalf("formatted hook context not bounded: len=%d", len(formatted))
	}

	// 2. SetupTurn retains portableHookContext on turnExecution so mid-turn
	// reassembleActiveTurn re-attaches it after compaction.
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = t.TempDir()
	cfg.Agents.Defaults.ModelName = "mock-model"
	cfg.ModelList = []*config.ModelConfig{{ModelName: "mock-model", Model: "openai/mock-model"}}

	mb := bus.NewMessageBus()
	defer mb.Close()
	al := NewAgentLoop(cfg, mb, &scriptedChatProvider{})
	defer al.Close()
	ag := al.GetRegistry().GetDefaultAgent()

	opts := makeTestProcessOpts("sess-compact-hook")
	opts.Dispatch.UserMessage = "do something"
	opts.PortableHookContext = []string{"KEEP_ME_ACROSS_COMPACTION"}
	ts := newTurnState(ag, opts, turnEventScope{
		turnID:  "turn-compact-hook",
		context: newTurnContext(nil, nil, nil),
	})
	ts.al = al
	pipeline := NewPipeline(al)

	exec, err := pipeline.SetupTurn(context.Background(), ts)
	if err != nil {
		t.Fatalf("SetupTurn: %v", err)
	}
	if !strings.Contains(exec.portableHookContext, "KEEP_ME_ACROSS_COMPACTION") {
		t.Fatalf("exec.portableHookContext missing hook text: %q", exec.portableHookContext)
	}
	// Simulate an assistant tool call + tool result persisted during the turn.
	if err := ts.appendEntry(context.Background(), al, transcript.Entry{
		Message: providers.Message{Role: "assistant", Content: "calling tool"},
	}); err != nil {
		t.Fatalf("appendEntry: %v", err)
	}
	rebuilt := pipeline.reassembleActiveTurn(context.Background(), ts, exec, skillContextTriggerThresholdRebuild)
	msgs := rebuilt.build(rebuilt.stable)
	if !strings.Contains(messagesText(msgs), "KEEP_ME_ACROSS_COMPACTION") {
		t.Fatalf("mid-turn reassembleActiveTurn dropped portableHookContext: %+v", msgs)
	}
	// Verify raw stored user message in session store was NOT polluted with hook XML.
	hist, err := ag.Sessions.GetHistory(context.Background(), "sess-compact-hook")
	if err != nil {
		t.Fatalf("GetHistory: %v", err)
	}
	for _, m := range hist {
		if m.Role == "user" && strings.Contains(m.Content, "KEEP_ME_ACROSS_COMPACTION") {
			t.Fatalf("raw stored user history was unexpectedly mutated: %+v", m)
		}
	}
	_ = session.SessionScope{}
}
