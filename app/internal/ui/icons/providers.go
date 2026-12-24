package icons

import (
	"embed"
	"net/url"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
)

// The eight LobeHub Icons marks in the supplied PicoBot settings artwork.
// Keep the SVGs local. Never load icons from a configured endpoint.
//
//go:embed providers/*.svg
var providerFiles embed.FS

var providerMarks = sync.OnceValue(func() map[string]*ui.SVG {
	marks := make(map[string]*ui.SVG)
	entries, err := providerFiles.ReadDir("providers")
	if err != nil {
		panic(err)
	}
	for _, entry := range entries {
		data, err := providerFiles.ReadFile("providers/" + entry.Name())
		if err != nil {
			panic(err)
		}
		marks[strings.TrimSuffix(entry.Name(), ".svg")] = ui.MustParseSVG(data)
	}
	return marks
})

// ProviderMark is cosmetic. A user-supplied display name or a compatible
// protocol does not identify a service.
func ProviderMark(base string) (string, *ui.SVG) {
	u, err := url.Parse(base)
	if err != nil || u.User != nil {
		return "", nil
	}
	host := strings.ToLower(u.Hostname())
	if (host == "localhost" || host == "127.0.0.1" || host == "::1") && u.Port() == "11434" && (u.Scheme == "http" || u.Scheme == "https") {
		return "ollama", providerMarks()["ollama"]
	}
	if u.Scheme != "https" || u.Port() != "" && u.Port() != "443" {
		return "", nil
	}
	var id string
	switch host {
	case "api.openai.com":
		id = "openai"
	case "api.anthropic.com":
		id = "anthropic"
	case "api.deepseek.com":
		id = "deepseek"
	case "openrouter.ai":
		id = "openrouter"
	case "generativelanguage.googleapis.com":
		id = "gemini"
	case "api.moonshot.cn":
		id = "moonshot"
	case "dashscope.aliyuncs.com":
		id = "qwen"
	default:
		return "", nil
	}
	return id, providerMarks()[id]
}
