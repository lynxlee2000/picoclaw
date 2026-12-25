package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/sipeed/picoclaw/pkg/isolation"
)

const (
	PortableHookEventSessionStart     = "SessionStart"
	PortableHookEventUserPromptSubmit = "UserPromptSubmit"
	PortableHookEventPreToolUse       = "PreToolUse"
	PortableHookEventPostToolUse      = "PostToolUse"
	PortableHookEventStop             = "Stop"

	// maxPortableHookOutputBytes bounds stdout read from a portable hook process.
	// Exceeding it fails the invocation per Agent Plugins 1.1.0 §7.3.3.
	maxPortableHookOutputBytes = 1 << 20 // 1 MiB
	maxPortableHookStderrBytes = 8 << 10 // 8 KiB
)

var portableHookEventOrder = []string{
	PortableHookEventSessionStart,
	PortableHookEventUserPromptSubmit,
	PortableHookEventPreToolUse,
	PortableHookEventPostToolUse,
	PortableHookEventStop,
}

func isValidPortableHookEvent(name string) bool {
	switch name {
	case PortableHookEventSessionStart,
		PortableHookEventUserPromptSubmit,
		PortableHookEventPreToolUse,
		PortableHookEventPostToolUse,
		PortableHookEventStop:
		return true
	default:
		return false
	}
}

// PortableHookSpec is one parsed handler declaration from hooks.json.
type PortableHookSpec struct {
	Command    string                     `json:"command"`
	Args       []string                   `json:"args,omitempty"`
	Extensions map[string]json.RawMessage `json:"extensions,omitempty"`
}

// PortableHook is a validated, resolved portable hook handler ready for
// per-occurrence execution under Agent Plugins 1.1.0 §7.3.
type PortableHook struct {
	PluginID   string
	Name       string
	Event      string
	Command    string
	Args       []string
	Dir        string
	Env        []string
	Extensions map[string]json.RawMessage
}

// ParsePortableHooks validates a hooks.json document per Agent Plugins 1.1.0
// §7.3.1, §7.3.2, and §10.1. Outer errors disable portable hooks for the plugin;
// per-event and per-handler violations are isolated into diagnostics.
func ParsePortableHooks(data []byte, expectedVersion string) (map[string][]PortableHookSpec, []Diagnostic, error) {
	fields, err := object(data)
	if err != nil {
		return nil, nil, err
	}
	for key := range fields {
		if key != "$schema" && key != "hooks" {
			return nil, nil, fmt.Errorf("unknown hooks field %q", key)
		}
	}
	var schema string
	if err = decodeField(fields["$schema"], &schema); err != nil || schema != HooksSchema110 {
		return nil, nil, fmt.Errorf("missing or unsupported hooks $schema")
	}
	if expectedVersion != "" && expectedVersion != SpecVersion110 {
		return nil, nil, fmt.Errorf(
			"hooks $schema version %s does not match plugin.json version %s",
			SpecVersion110,
			expectedVersion,
		)
	}
	hooksObj, err := object(fields["hooks"])
	if err != nil {
		return nil, nil, fmt.Errorf("hooks: %w", err)
	}

	parsed := map[string][]PortableHookSpec{}
	var diagnostics []Diagnostic
	for _, eventName := range sortedKeys(hooksObj) {
		if !isValidPortableHookEvent(eventName) {
			diagnostics = append(diagnostics, Diagnostic{
				Component: "hooks:" + eventName,
				Message:   fmt.Sprintf("unsupported portable hook event %q", eventName),
			})
			continue
		}
		var rawHandlers []json.RawMessage
		if err := decodeField(hooksObj[eventName], &rawHandlers); err != nil {
			diagnostics = append(diagnostics, Diagnostic{
				Component: "hooks:" + eventName,
				Message:   fmt.Sprintf("handlers must be a nonempty array: %v", err),
			})
			continue
		}
		if len(rawHandlers) == 0 {
			diagnostics = append(diagnostics, Diagnostic{
				Component: "hooks:" + eventName,
				Message:   "handlers array must not be empty",
			})
			continue
		}
		var valid []PortableHookSpec
		for i, rawHandler := range rawHandlers {
			spec, err := parsePortableHookHandler(rawHandler)
			if err != nil {
				diagnostics = append(diagnostics, Diagnostic{
					Component: fmt.Sprintf("hooks:%s[%d]", eventName, i),
					Message:   err.Error(),
				})
				continue
			}
			valid = append(valid, spec)
		}
		if len(valid) > 0 {
			parsed[eventName] = valid
		}
	}
	return parsed, diagnostics, nil
}

func parsePortableHookHandler(raw []byte) (PortableHookSpec, error) {
	var spec PortableHookSpec
	fields, err := object(raw)
	if err != nil {
		return spec, err
	}
	for key, value := range fields {
		switch key {
		case "command":
			if err := decodeField(value, &spec.Command); err != nil {
				return spec, fmt.Errorf("command: %w", err)
			}
		case "args":
			var rawArgs []json.RawMessage
			if err := decodeField(value, &rawArgs); err != nil {
				return spec, fmt.Errorf("args: %w", err)
			}
			spec.Args = make([]string, 0, len(rawArgs))
			for _, elem := range rawArgs {
				var s string
				if err := decodeField(elem, &s); err != nil {
					return spec, fmt.Errorf("args: %w", err)
				}
				spec.Args = append(spec.Args, s)
			}
		case "extensions":
			exts, err := parseExtensionsObject(value, true)
			if err != nil {
				return spec, fmt.Errorf("extensions: %w", err)
			}
			spec.Extensions = exts
		default:
			return spec, fmt.Errorf("unknown hook handler field %q", key)
		}
	}
	if err := validateCommand(spec.Command); err != nil {
		return spec, err
	}
	return spec, nil
}

// discoverPortableHooks reads, validates, and resolves portable hooks from root
// hooks.json. When resolveCommands is true (runtime loading), commands must
// resolve to an executable and remain within the plugin root. When false
// (static Validate), lexical escapes and existing symlink escapes are checked
// without requiring unbuilt local binaries to exist yet.
func discoverPortableHooks(
	manifest PluginManifest,
	pc PluginContext,
	resolveCommands bool,
) ([]PortableHook, []Diagnostic) {
	if !pc.AllowHooks {
		return nil, nil
	}
	if !componentExists(pc.Root, "hooks.json") {
		return nil, nil
	}
	var diagnostics []Diagnostic
	report := func(component string, err error) {
		diagnostics = append(diagnostics, Diagnostic{Plugin: pc.ID, Component: component, Message: err.Error()})
	}
	data, err := ReadPackageFile(pc.Root, "hooks.json")
	if err != nil {
		report("hooks", err)
		return nil, diagnostics
	}
	byEvent, parseDiags, err := ParsePortableHooks(data, manifest.SpecVersion())
	for _, d := range parseDiags {
		d.Plugin = pc.ID
		diagnostics = append(diagnostics, d)
	}
	if err != nil {
		report("hooks", err)
		return nil, diagnostics
	}
	if len(byEvent) == 0 {
		return nil, diagnostics
	}
	if resolveCommands && pc.DataDir == "" {
		report("hooks", fmt.Errorf("plugin data directory is unavailable"))
		return nil, diagnostics
	}

	env := Environment(pc.Root, pc.DataDir, nil)
	var handlers []PortableHook
	for _, eventName := range portableHookEventOrder {
		specs := byEvent[eventName]
		for i, spec := range specs {
			component := fmt.Sprintf("hooks:%s[%d]", eventName, i)
			resolvedCmd, err := resolvePortableHookCommand(pc.Root, spec.Command, resolveCommands)
			if err != nil {
				report(component, err)
				continue
			}
			args := make([]string, len(spec.Args))
			for j, arg := range spec.Args {
				args[j] = Expand(arg, pc.Root, pc.DataDir)
			}
			handlers = append(handlers, PortableHook{
				PluginID:   pc.ID,
				Name:       fmt.Sprintf("%s:%s#%d", pc.ID, eventName, i+1),
				Event:      eventName,
				Command:    resolvedCmd,
				Args:       args,
				Dir:        pc.Root,
				Env:        env,
				Extensions: spec.Extensions,
			})
		}
	}
	return handlers, diagnostics
}

func resolvePortableHookCommand(root, command string, resolveRuntime bool) (string, error) {
	if strings.HasPrefix(command, "./") {
		if err := validateCommand(command); err != nil {
			return "", err
		}
		if !resolveRuntime {
			// In static validation, check containment for the path itself or its
			// nearest existing ancestor directory (catches symlinked parent dirs
			// even when an unbuilt binary does not exist on disk yet).
			resolved, exists, err := checkStaticPathBoundary(root, command)
			if err != nil {
				return "", err
			}
			if exists {
				info, err := os.Stat(resolved)
				if err != nil {
					return "", err
				}
				if info.IsDir() {
					return "", fmt.Errorf("hook command is a directory: %s", command)
				}
			}
			return command, nil
		}
		resolved, err := ResolvePath(root, command)
		if err != nil {
			return "", err
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return "", err
		}
		if info.IsDir() {
			return "", fmt.Errorf("hook command is a directory: %s", command)
		}
		return resolved, nil
	}
	if !resolveRuntime {
		return command, nil
	}
	return exec.LookPath(command)
}

// boundedDiscardWriter keeps up to limit bytes and discards the rest so stderr
// never blocks a child process from exiting.
type boundedDiscardWriter struct {
	buf   bytes.Buffer
	limit int
}

func (w *boundedDiscardWriter) Write(p []byte) (int, error) {
	n := len(p)
	if rem := w.limit - w.buf.Len(); rem > 0 {
		if len(p) > rem {
			p = p[:rem]
		}
		_, _ = w.buf.Write(p)
	}
	return n, nil
}

// limitedOutputWriter buffers stdout up to limit bytes and cancels the
// subprocess immediately upon overflow while draining remaining bytes so the
// child does not stall on pipe I/O before termination completes.
type limitedOutputWriter struct {
	buf      bytes.Buffer
	limit    int
	overflow atomic.Bool
	cancel   context.CancelFunc
}

func (w *limitedOutputWriter) Write(p []byte) (int, error) {
	n := len(p)
	if w.overflow.Load() {
		return n, nil
	}
	if w.buf.Len()+len(p) > w.limit {
		if w.overflow.CompareAndSwap(false, true) && w.cancel != nil {
			w.cancel()
		}
		return n, nil
	}
	_, _ = w.buf.Write(p)
	return n, nil
}

// InvokePortableHook launches a fresh subprocess for one portable hook event
// occurrence per Agent Plugins 1.1.0 §7.3.3. It returns:
//   - (nil, false, nil) when the handler exited 0 with empty or JSON-whitespace stdout (no opinion)
//   - (jsonObj, true, nil) when the handler exited 0 with exactly one JSON object
//   - (nil, false, err) when the handler failed or emitted invalid output
func InvokePortableHook(
	ctx context.Context,
	h PortableHook,
	input any,
	timeout time.Duration,
) ([]byte, bool, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return nil, false, fmt.Errorf("marshal hook input: %w", err)
	}
	payload = append(payload, '\n')

	var (
		runCtx context.Context
		cancel context.CancelFunc
	)
	if timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, timeout)
	} else {
		runCtx, cancel = context.WithCancel(ctx)
	}
	defer cancel()

	cmd := exec.CommandContext(runCtx, h.Command, h.Args...)
	cmd.Dir = h.Dir
	cmd.Env = h.Env
	cmd.Stdin = bytes.NewReader(payload)
	cmd.WaitDelay = 2 * time.Second
	configurePortableHookProcess(cmd)

	stdout := &limitedOutputWriter{limit: maxPortableHookOutputBytes, cancel: cancel}
	stderr := &boundedDiscardWriter{limit: maxPortableHookStderrBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := isolation.Run(cmd); err != nil {
		if stdout.overflow.Load() {
			return nil, false, fmt.Errorf("hook stdout exceeded %d bytes", maxPortableHookOutputBytes)
		}
		if msg := strings.TrimSpace(stderr.buf.String()); msg != "" {
			return nil, false, fmt.Errorf("%w (stderr: %s)", err, msg)
		}
		return nil, false, err
	}
	if stdout.overflow.Load() {
		return nil, false, fmt.Errorf("hook stdout exceeded %d bytes", maxPortableHookOutputBytes)
	}
	raw := stdout.buf.Bytes()
	if !utf8.Valid(raw) {
		return nil, false, fmt.Errorf("hook stdout is not valid UTF-8")
	}
	trimmed := trimJSONWhitespace(raw)
	if len(trimmed) == 0 {
		return nil, false, nil
	}
	if err := validateSingleJSONObject(trimmed); err != nil {
		return nil, false, err
	}
	return trimmed, true, nil
}

// trimJSONWhitespace trims only RFC 8259 JSON whitespace (SP, HTAB, CR, LF).
func trimJSONWhitespace(b []byte) []byte {
	return bytes.Trim(b, " \t\r\n")
}

func validateSingleJSONObject(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	var value json.RawMessage
	if err := dec.Decode(&value); err != nil {
		return fmt.Errorf("invalid hook output JSON: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return fmt.Errorf("hook output must contain a single JSON object")
	}
	if _, err := object(value); err != nil {
		return fmt.Errorf("hook output must be a JSON object: %w", err)
	}
	return nil
}

// PortableHookDecision represents a parsed portable decision output.
type PortableHookDecision struct {
	Decision          string
	Reason            string
	AdditionalContext string
}

// ParseSessionStartOutput validates SessionStart stdout JSON per §7.3.4.
func ParseSessionStartOutput(raw []byte) (string, error) {
	return parseAdditionalContextOutput(raw)
}

// ParsePostToolUseOutput validates PostToolUse stdout JSON per §7.3.7.
func ParsePostToolUseOutput(raw []byte) (string, error) {
	return parseAdditionalContextOutput(raw)
}

func parseAdditionalContextOutput(raw []byte) (string, error) {
	fields, err := object(raw)
	if err != nil {
		return "", err
	}
	if len(fields) != 1 {
		return "", fmt.Errorf("expected only additional_context")
	}
	rawCtx, ok := fields["additional_context"]
	if !ok {
		return "", fmt.Errorf("missing additional_context")
	}
	var ctxText string
	if err := decodeField(rawCtx, &ctxText); err != nil || ctxText == "" {
		return "", fmt.Errorf("additional_context must be a nonempty string")
	}
	return ctxText, nil
}

// ParseUserPromptSubmitOutput validates UserPromptSubmit stdout JSON per §7.3.5.
func ParseUserPromptSubmitOutput(raw []byte) (PortableHookDecision, error) {
	fields, err := object(raw)
	if err != nil {
		return PortableHookDecision{}, err
	}
	if _, hasCtx := fields["additional_context"]; hasCtx {
		if len(fields) != 1 {
			return PortableHookDecision{}, fmt.Errorf("additional_context cannot be combined with other fields")
		}
		var ctxText string
		if err := decodeField(fields["additional_context"], &ctxText); err != nil || ctxText == "" {
			return PortableHookDecision{}, fmt.Errorf("additional_context must be a nonempty string")
		}
		return PortableHookDecision{AdditionalContext: ctxText}, nil
	}
	if len(fields) == 2 {
		rawDec, okDec := fields["decision"]
		rawReason, okReason := fields["reason"]
		if okDec && okReason {
			var decision, reason string
			if err := decodeField(rawDec, &decision); err != nil || decision != "deny" {
				return PortableHookDecision{}, fmt.Errorf("decision must be \"deny\"")
			}
			if err := decodeField(rawReason, &reason); err != nil || reason == "" {
				return PortableHookDecision{}, fmt.Errorf("reason must be a nonempty string")
			}
			return PortableHookDecision{Decision: "deny", Reason: reason}, nil
		}
	}
	return PortableHookDecision{}, fmt.Errorf("invalid UserPromptSubmit output shape")
}

// ParsePreToolUseOutput validates PreToolUse stdout JSON per §7.3.6.
func ParsePreToolUseOutput(raw []byte) (PortableHookDecision, error) {
	fields, err := object(raw)
	if err != nil {
		return PortableHookDecision{}, err
	}
	rawDec, ok := fields["decision"]
	if !ok {
		return PortableHookDecision{}, fmt.Errorf("missing decision")
	}
	var decision string
	if err := decodeField(rawDec, &decision); err != nil {
		return PortableHookDecision{}, fmt.Errorf("decision: %w", err)
	}
	switch decision {
	case "allow":
		if len(fields) != 1 {
			return PortableHookDecision{}, fmt.Errorf("allow decision must not include extra fields")
		}
		return PortableHookDecision{Decision: "allow"}, nil
	case "deny":
		if len(fields) != 2 {
			return PortableHookDecision{}, fmt.Errorf("deny decision must contain only decision and reason")
		}
		rawReason, ok := fields["reason"]
		if !ok {
			return PortableHookDecision{}, fmt.Errorf("deny decision requires reason")
		}
		var reason string
		if err := decodeField(rawReason, &reason); err != nil || reason == "" {
			return PortableHookDecision{}, fmt.Errorf("reason must be a nonempty string")
		}
		return PortableHookDecision{Decision: "deny", Reason: reason}, nil
	default:
		return PortableHookDecision{}, fmt.Errorf("unsupported PreToolUse decision %q", decision)
	}
}

// ParseStopOutput validates Stop stdout JSON per §7.3.8.
func ParseStopOutput(raw []byte) (PortableHookDecision, error) {
	fields, err := object(raw)
	if err != nil {
		return PortableHookDecision{}, err
	}
	if len(fields) != 2 {
		return PortableHookDecision{}, fmt.Errorf("Stop output must contain only decision and reason")
	}
	rawDec, okDec := fields["decision"]
	rawReason, okReason := fields["reason"]
	if !okDec || !okReason {
		return PortableHookDecision{}, fmt.Errorf("Stop output requires decision and reason")
	}
	var decision, reason string
	if err := decodeField(rawDec, &decision); err != nil || decision != "continue" {
		return PortableHookDecision{}, fmt.Errorf("decision must be \"continue\"")
	}
	if err := decodeField(rawReason, &reason); err != nil || reason == "" {
		return PortableHookDecision{}, fmt.Errorf("reason must be a nonempty string")
	}
	return PortableHookDecision{Decision: "continue", Reason: reason}, nil
}
