package icons

import "testing"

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
