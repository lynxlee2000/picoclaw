package icons

import (
	"fmt"
	"strings"
	"testing"
)

func TestProviderMarks(t *testing.T) {
	for endpoint, want := range map[string]string{
		"https://api.openai.com/v1": "openai", "https://API.ANTHROPIC.COM:443/v1": "anthropic",
		"https://api.deepseek.com": "deepseek", "https://openrouter.ai/api/v1": "openrouter",
		"https://generativelanguage.googleapis.com/v1beta/openai": "gemini", "http://localhost:11434/v1": "ollama",
		"https://api.moonshot.cn": "moonshot", "https://dashscope.aliyuncs.com/compatible-mode/v1": "qwen",
		"https://api.openai.com.example.org/v1": "", "https://api.openai.com@localhost:8080": "", "http://localhost:2000/v1": "",
		"https://localhost:8888/api.openai.com": "", "https://api.openai.com:9000": "", "": "",
	} {
		id, mark := ProviderMark(endpoint)
		if id != want || (mark == nil) != (want == "") {
			t.Errorf("%q: got %q, want %q", endpoint, id, want)
		}
		if mark != nil && len(mark.Unsupported()) != 0 {
			t.Errorf("%s: %v", id, mark.Unsupported())
		}
	}
}

func TestCatalogLogos(t *testing.T) {
	entries, err := providerFiles.ReadDir("providers")
	if err != nil {
		t.Fatalf("read embedded providers dir: %v", err)
	}
	svgCount, pngCount := 0, 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		switch {
		case strings.HasSuffix(name, ".svg"):
			svgCount++
			key := strings.TrimSuffix(name, ".svg")
			if target, shadowed := brands[key]; shadowed && target != key {
				t.Errorf("embedded SVG %q is shadowed by brands[%q] = %q", name, key, target)
			}
			mark := loadProviderSVG(key)
			if mark == nil {
				t.Errorf("SVG %q failed to parse", name)
				continue
			}
			if len(mark.Unsupported()) != 0 {
				t.Errorf("%s: unsupported SVG primitives: %v", name, mark.Unsupported())
			}
		case strings.HasSuffix(name, ".png"):
			pngCount++
			key := strings.TrimSuffix(name, ".png")
			if target, shadowed := brands[key]; shadowed && target != key {
				t.Errorf("embedded PNG %q is shadowed by brands[%q] = %q", name, key, target)
			}
			if img := loadProviderRaster(key); img == nil {
				t.Errorf("PNG %q failed to decode", name)
			}
		default:
			t.Errorf("unexpected file in providers/: %q", name)
		}
	}
	if svgCount == 0 || pngCount == 0 {
		t.Fatalf("expected both SVG and PNG marks, got svg=%d png=%d", svgCount, pngCount)
	}

	for _, id := range []string{"tencent/Hy4.1-flash", "MiniMaxAI/MiniMax-H3", "Qwen/Qwen3.8-27B", "moonshotai/Kimi-K3.1-Pro", "deepseek-ai/DeepSeek-V4", "zai-org/GLM-5.3", "gpt-6", "OpenMOSS-Team/MOSS-Image", "XingChenAGI/Xing4.1-Preview", "FunAudioLLM/CosyVoice2", "google/gemma-4", "inclusionAI/Ling-flash", "black-forest-labs/FLUX.1-dev"} {
		if ModelMark("", id, "") == nil {
			t.Error(id)
		}
	}
}

func TestUnknownMarkKeysDoNotGrowCache(t *testing.T) {
	svgMarksMu.RLock()
	svgBefore := len(svgMarksCache)
	svgMarksMu.RUnlock()
	rasterMarksMu.RLock()
	rasterBefore := len(rasterMarksCache)
	rasterMarksMu.RUnlock()

	for i := range 256 {
		unknown := fmt.Sprintf("unknown-vendor-%d/nonexistent-model-%d", i, i)
		if mark := ModelMark(unknown, unknown, "unknown-family"); mark != nil {
			t.Fatalf("unexpected mark for %q", unknown)
		}
		if _, mark := ProtocolMark(fmt.Sprintf("custom-proto-%d", i)); mark != nil {
			t.Fatalf("unexpected protocol mark for %d", i)
		}
	}

	svgMarksMu.RLock()
	svgAfter := len(svgMarksCache)
	svgMarksMu.RUnlock()
	rasterMarksMu.RLock()
	rasterAfter := len(rasterMarksCache)
	rasterMarksMu.RUnlock()

	if svgAfter != svgBefore {
		t.Fatalf("svgMarksCache grew on unknown keys: before=%d after=%d", svgBefore, svgAfter)
	}
	if rasterAfter != rasterBefore {
		t.Fatalf("rasterMarksCache grew on unknown keys: before=%d after=%d", rasterBefore, rasterAfter)
	}
}
