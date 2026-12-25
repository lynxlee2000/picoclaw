package agent

import (
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
)

// portableToolProfile is the PreToolUse tool_profile payload per Agent Plugins
// 1.1.0 §7.3.6.
type portableToolProfile = toolshared.PortableToolProfile

// portableToolAfterProfile is the PostToolUse tool_profile payload per Agent
// Plugins 1.1.0 §7.3.7.
type portableToolAfterProfile struct {
	Name   string `json:"name"`
	Input  any    `json:"input"`
	Result any    `json:"result"`
}

type portableShellResult struct {
	Output   string `json:"output"`
	ExitCode int    `json:"exit_code"`
}

type portableWebFetchResult struct {
	StatusCode int                     `json:"status_code"`
	Content    []portableContentObject `json:"content"`
}

type portableWebSearchResult struct {
	Items []toolshared.WebSearchProfileItem `json:"items"`
}

type portableFileReadResult struct {
	Content []portableContentObject `json:"content"`
}

type portableContentObject struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

type portableToolError struct {
	Error string `json:"error"`
}

// portableToolProfileBefore projects a pending tool call onto one of the 6
// standardized Agent Plugins 1.1.0 tool profiles (§7.3.6) by asking the
// registered Tool implementation itself via toolshared.PortableProfileProvider,
// avoiding concrete cross-package type switches and name heuristics.
func portableToolProfileBefore(tool toolshared.Tool, args map[string]any) *portableToolProfile {
	if tool == nil {
		return nil
	}
	provider, ok := tool.(toolshared.PortableProfileProvider)
	if !ok {
		return nil
	}
	return provider.PortableProfile(args)
}

// portableToolProfileAfter projects a completed tool call and result onto its
// PostToolUse tool_profile (§7.3.7), omitting the entire profile whenever a
// required result field (such as shell exit_code, web.fetch status_code, or
// MCP CallToolResult) is unavailable.
func portableToolProfileAfter(
	tool toolshared.Tool,
	args map[string]any,
	result *toolshared.ToolResult,
) *portableToolAfterProfile {
	if result == nil {
		return nil
	}
	before := portableToolProfileBefore(tool, args)
	if before == nil {
		return nil
	}
	var projectedResult any
	switch before.Name {
	case "mcp":
		if result.PortableMeta == nil || result.PortableMeta.MCPCallResult == nil {
			return nil
		}
		projectedResult = result.PortableMeta.MCPCallResult
	case "shell":
		if result.PortableMeta == nil || result.PortableMeta.Shell == nil {
			return nil
		}
		projectedResult = portableShellResult{
			Output:   result.PortableMeta.Shell.Output,
			ExitCode: result.PortableMeta.Shell.ExitCode,
		}
	case "file.read":
		if result.IsError {
			projectedResult = portableToolError{Error: result.ContentForLLM()}
		} else {
			projectedResult = portableFileReadResult{
				Content: []portableContentObject{{Type: "text", Text: result.ContentForLLM()}},
			}
		}
	case "file.modify":
		if result.IsError {
			projectedResult = portableToolError{Error: result.ContentForLLM()}
		} else {
			projectedResult = map[string]any{}
		}
	case "web.fetch":
		if result.PortableMeta == nil || result.PortableMeta.WebFetch == nil {
			return nil
		}
		wf := result.PortableMeta.WebFetch
		if wf.StatusCode < 100 || wf.StatusCode > 599 {
			return nil
		}
		projectedResult = portableWebFetchResult{
			StatusCode: wf.StatusCode,
			Content:    []portableContentObject{{Type: "text", Text: wf.Text}},
		}
	case "web.search":
		if result.IsError {
			projectedResult = portableToolError{Error: result.ContentForLLM()}
		} else {
			items := make([]toolshared.WebSearchProfileItem, 0)
			if result.PortableMeta != nil && result.PortableMeta.WebSearch != nil &&
				len(result.PortableMeta.WebSearch.Items) > 0 {
				for _, item := range result.PortableMeta.WebSearch.Items {
					if !toolshared.IsAbsoluteHTTPURL(item.URL) {
						continue
					}
					items = append(items, item)
				}
			}
			projectedResult = portableWebSearchResult{Items: items}
		}
	default:
		return nil
	}
	return &portableToolAfterProfile{
		Name:   before.Name,
		Input:  before.Input,
		Result: projectedResult,
	}
}
