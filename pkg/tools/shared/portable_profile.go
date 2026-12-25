package toolshared

import (
	"net/url"
	"strconv"
	"strings"
)

// PortableToolProfile is the Agent Plugins 1.1.0 PreToolUse tool_profile
// payload (§7.3.6).
type PortableToolProfile struct {
	Name  string `json:"name"`
	Input any    `json:"input"`
}

// PortableProfileProvider is optionally implemented by Tool implementations
// that map onto one of the 6 standardized Agent Plugins 1.1.0 tool profiles.
type PortableProfileProvider interface {
	PortableProfile(args map[string]any) *PortableToolProfile
}

// ReadOnlySecurityTool is optionally implemented by tools that are safe to
// invoke while security_policy is read_only.
type ReadOnlySecurityTool interface {
	ReadOnlySecurity() bool
}

type PortableMCPInput struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

type PortableShellInput struct {
	Command string `json:"command"`
}

type PortableFileReadInput struct {
	Path string `json:"path"`
}

type PortableFileModifyInput struct {
	Operations []PortableFileOperation `json:"operations"`
}

type PortableFileOperation struct {
	Kind string `json:"kind"`
	Path string `json:"path,omitempty"`
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
}

type PortableWebFetchInput struct {
	URL string `json:"url"`
}

type PortableWebSearchInput struct {
	Queries []string `json:"queries"`
}

// PortableArgsMap returns a non-nil arguments map for portable profile inputs.
func PortableArgsMap(args map[string]any) map[string]any {
	if args == nil {
		return map[string]any{}
	}
	return args
}

// IsAbsoluteHTTPURL reports whether raw is an absolute http:// or https:// URL
// with a non-empty host.
func IsAbsoluteHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil || u.Host == "" {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

// PortableResultMeta carries structured outcome details used by Agent Plugins
// 1.1.0 PostToolUse tool_profile projections (§7.3.7). It is never serialized
// into model prompts or session transcripts.
type PortableResultMeta struct {
	// MCPCallResult holds the completed *mcp.CallToolResult returned by an MCP
	// server (including IsError=true results), without its JSON-RPC envelope.
	MCPCallResult any
	// Shell holds the merged output and exit code for a completed shell command.
	Shell *ShellProfileResult
	// WebFetch holds the HTTP response status code and returned text.
	WebFetch *WebFetchProfileResult
	// WebSearch holds the parsed search sources returned to the model.
	WebSearch *WebSearchProfileResult
}

type ShellProfileResult struct {
	Output   string
	ExitCode int
}

type WebFetchProfileResult struct {
	StatusCode int
	Text       string
}

type WebSearchProfileItem struct {
	URL     string `json:"url"`
	Title   string `json:"title"`
	Snippet string `json:"snippet,omitempty"`
}

type WebSearchProfileResult struct {
	Items []WebSearchProfileItem
}

// ParseWebSearchItems extracts structured search items from the shared numbered
// layout produced by WebSearchTool providers ("<N>. <title>\n   <url>\n   <snippet>").
func ParseWebSearchItems(text string) []WebSearchProfileItem {
	items := make([]WebSearchProfileItem, 0)
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); {
		title, ok := parseNumberedSearchHeader(lines[i])
		if !ok {
			i++
			continue
		}
		i++
		if i >= len(lines) || !strings.HasPrefix(lines[i], "   ") {
			continue
		}
		rawURL := strings.TrimSpace(lines[i])
		if !IsAbsoluteHTTPURL(rawURL) {
			continue
		}
		i++
		var snippetLines []string
		for i < len(lines) {
			if _, nextItem := parseNumberedSearchHeader(lines[i]); nextItem {
				break
			}
			if strings.TrimSpace(lines[i]) == "" {
				// Blank separator between blocks.
				i++
				break
			}
			if strings.HasPrefix(lines[i], "   ") {
				snippetLines = append(snippetLines, strings.TrimPrefix(lines[i], "   "))
			} else if len(snippetLines) > 0 {
				// Continuation lines of a multi-line snippet (appendSearchResult indents the first line only).
				snippetLines = append(snippetLines, lines[i])
			} else {
				// Non-indented trailing line when no snippet started (e.g. footer or section header).
				break
			}
			i++
		}
		item := WebSearchProfileItem{
			URL:     rawURL,
			Title:   title,
			Snippet: strings.TrimSpace(strings.Join(snippetLines, "\n")),
		}
		items = append(items, item)
	}
	return items
}

func parseNumberedSearchHeader(line string) (string, bool) {
	if line == "" || line[0] < '1' || line[0] > '9' {
		return "", false
	}
	dot := strings.IndexByte(line, '.')
	if dot <= 0 || dot+1 >= len(line) || line[dot+1] != ' ' {
		return "", false
	}
	if _, err := strconv.Atoi(line[:dot]); err != nil {
		return "", false
	}
	return strings.TrimSpace(line[dot+2:]), true
}
