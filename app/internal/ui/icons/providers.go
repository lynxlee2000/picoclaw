package icons

import (
	"embed"
	"net/url"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
)

// Sources and license details are in app/resources/licenses/provider-marks.txt.
// Keep the SVGs local. Never load icons from a configured endpoint.
//
//go:embed providers/*.svg providers/*.png
var providerFiles embed.FS

var (
	validSVGKeys    map[string]struct{}
	validRasterKeys map[string]struct{}

	svgMarksMu    sync.RWMutex
	svgMarksCache = map[string]*ui.SVG{}

	rasterMarksMu    sync.RWMutex
	rasterMarksCache = map[string]ui.ImageSource{}
)

func init() {
	entries, err := providerFiles.ReadDir("providers")
	if err != nil {
		return
	}
	validSVGKeys = make(map[string]struct{}, len(entries))
	validRasterKeys = make(map[string]struct{})
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if key, ok := strings.CutSuffix(name, ".svg"); ok {
			validSVGKeys[key] = struct{}{}
		} else if key, ok := strings.CutSuffix(name, ".png"); ok {
			validRasterKeys[key] = struct{}{}
		}
	}
}

func loadProviderSVG(key string) *ui.SVG {
	if _, ok := validSVGKeys[key]; !ok {
		return nil
	}
	svgMarksMu.RLock()
	mark, ok := svgMarksCache[key]
	svgMarksMu.RUnlock()
	if ok {
		return mark
	}
	var parsed *ui.SVG
	if data, err := providerFiles.ReadFile("providers/" + key + ".svg"); err == nil {
		if svg, err := ui.ParseSVG(data); err == nil {
			parsed = svg
		}
	}
	svgMarksMu.Lock()
	if existing, exists := svgMarksCache[key]; exists {
		svgMarksMu.Unlock()
		return existing
	}
	svgMarksCache[key] = parsed
	svgMarksMu.Unlock()
	return parsed
}

func loadProviderRaster(key string) ui.ImageSource {
	if _, ok := validRasterKeys[key]; !ok {
		return nil
	}
	rasterMarksMu.RLock()
	mark, ok := rasterMarksCache[key]
	rasterMarksMu.RUnlock()
	if ok {
		return mark
	}
	var decoded ui.ImageSource
	if data, err := providerFiles.ReadFile("providers/" + key + ".png"); err == nil {
		if img, err := ui.DecodeImage(data); err == nil {
			decoded = img
		}
	}
	rasterMarksMu.Lock()
	if existing, exists := rasterMarksCache[key]; exists {
		rasterMarksMu.Unlock()
		return existing
	}
	rasterMarksCache[key] = decoded
	rasterMarksMu.Unlock()
	return decoded
}

// ProviderMark is cosmetic. A user-supplied display name or a compatible
// protocol does not identify a service.
func ProviderMark(base string) (string, *ui.SVG) {
	u, err := url.Parse(base)
	if err != nil || u.User != nil {
		return "", nil
	}
	host := strings.ToLower(u.Hostname())
	if (host == "localhost" || host == "127.0.0.1" || host == "::1") && u.Port() == "11434" && (u.Scheme == "http" || u.Scheme == "https") {
		return "ollama", loadProviderSVG("ollama")
	}
	if u.Scheme != "https" || u.Port() != "" && u.Port() != "443" {
		return "", nil
	}
	var id string
	switch host {
	case "api.siliconflow.cn", "api.siliconflow.com":
		id = "siliconcloud"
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
	return id, loadProviderSVG(id)
}

// Brand aliases affect presentation only, never routing or capability decisions.
var brands = map[string]string{
	"siliconflow":              "siliconcloud",
	"siliconflow-cn":           "siliconcloud",
	"openai-responses":         "openai",
	"anthropic-messages":       "anthropic",
	"claude-cli":               "anthropic",
	"codex-cli":                "openai",
	"google":                   "gemini",
	"qwen-portal":              "qwen",
	"qwen-intl":                "qwen",
	"qwen-us":                  "qwen",
	"alibaba":                  "qwen",
	"tongyi-mai":               "qwen",
	"funaudiollm":              "qwen",
	"alibaba-coding":           "alibabacloud",
	"alibaba-coding-anthropic": "alibabacloud",
	"deepseek-ai":              "deepseek",
	"moonshotai":               "kimi",
	"minimaxai":                "minimax",
	"zai-org":                  "zhipu",
	"zhipuai":                  "zhipu",
	"meituan-longcat":          "longcat",
	"meituan":                  "longcat",
	"bytedance-seed":           "bytedance",
	"tencent":                  "hunyuan",
	"black-forest-labs":        "bfl",
	"inclusionai":              "ling",
	"meta-llama":               "meta",
	"mistralai":                "mistral",
	"openmoss-team":            "openmoss",
	"github-copilot":           "githubcopilot",
	"opencode-go":              "opencode",
	"mimo":                     "xiaomimimo",
	"xingchenagi":              "teleai",
	"01-ai":                    "yi",
}

func brandID(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if id := brands[name]; id != "" {
		return id
	}
	return name
}

func ProtocolMark(protocol string) (string, ui.ImageSource) {
	key := brandID(protocol)
	if mark := loadProviderSVG(key); mark != nil {
		return key, mark
	}
	return key, loadProviderRaster(key)
}

// Prefer the actual model publisher over the reseller or transport.
func ModelMark(canonical, upstream, family string) ui.ImageSource {
	namespace, id, ok := strings.Cut(strings.ToLower(upstream), "/")
	if !ok {
		id = namespace
		namespace = ""
	}
	for _, prefix := range []string{"gemma", "kimi", "flux", "doubao", "grok"} {
		if strings.HasPrefix(id, prefix) {
			return loadProviderSVG(prefix)
		}
	}
	owner, _, _ := strings.Cut(canonical, "/")
	for _, name := range []string{namespace, owner, family} {
		if _, mark := ProtocolMark(name); mark != nil {
			return mark
		}
	}
	for _, prefix := range []string{"gpt", "codex", "o1", "o3", "o4", "claude", "glm", "gemini", "deepseek", "qwen", "minimax", "hunyuan", "llama", "mistral", "longcat", "dall-e", "whisper", "text-embedding"} {
		if id == prefix || strings.HasPrefix(id, prefix+"-") || strings.HasPrefix(id, prefix+".") || len(id) > len(prefix) && strings.HasPrefix(id, prefix) && id[len(prefix)] >= '0' && id[len(prefix)] <= '9' {
			key := prefix
			switch prefix {
			case "gpt", "codex", "o1", "o3", "o4", "dall-e", "whisper", "text-embedding":
				key = "openai"
			case "claude":
				key = "anthropic"
			case "glm":
				key = "zhipu"
			case "llama":
				key = "meta"
			}
			return loadProviderSVG(key)
		}
	}
	return nil
}
