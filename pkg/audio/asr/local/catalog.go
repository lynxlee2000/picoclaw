// Package local manages the Gateway's private speech models and native engine.
package local

import (
	"runtime"
	"strings"

	"github.com/sipeed/picoclaw/pkg/config"
)

const (
	engineVersion = "0.6.0"
	huggingFace   = "https://huggingface.co"
	releases      = "https://github.com/handy-computer/transcribe.cpp/releases/download/v" + engineVersion
)

type artifact struct {
	Filename string `json:"filename"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
	Repo     string `json:"repo,omitempty"`
	Revision string `json:"revision"`
}

func (a artifact) url(mirror string) string {
	if a == windowsCRT {
		return "https://download.visualstudio.microsoft.com/download/pr/45d3b8dd-bced-4b37-9974-142f748d710c/" +
			a.SHA256 + "/" + a.Filename
	}
	if a.Repo == "" {
		// Model mirrors must never select the native code we run.
		return releases + "/" + a.Filename
	}
	if mirror == "" {
		mirror = huggingFace
	}
	return strings.TrimRight(mirror, "/") + "/" + a.Repo + "/resolve/" + a.Revision + "/" + a.Filename
}

func (a artifact) dir() string {
	if a.Repo == "" {
		return "runtime"
	}
	return "models"
}

// SHA-256 and logical sizes are pinned to the LFS objects, not the git blobs.
var qwen = artifact{
	Filename: "Qwen3-ASR-0.6B-Q8_0.gguf", Size: 850423456,
	SHA256: "f081b2d5e23bd669d92cc331d722a8a0681943b8e6f34b48996fd5c319b5acd8",
	Repo:   "handy-computer/Qwen3-ASR-0.6B-gguf", Revision: "7e7c69a577fa2725dfedbe34b5e999336e30a19b",
}

var silero = artifact{
	Filename: "silero-vad-v6.2-F32.gguf", Size: 1241056,
	SHA256: "0d871a800c420fdd5d1b17a3aea4296d1c39608f0ff4a9295eb76457eb1c88e6",
	Repo:   "handy-computer/silero-vad-v6.2-gguf", Revision: "a9b2d61c20ae4ddf3644edb34969e8185a485448",
}

// The Windows release imports MSVCP140 and VCRUNTIME140[_1]. Fetch the
// x64 release CRT directly from Microsoft on consent. Do not ship it as
// part of the installer or assume a system-wide Visual Studio installation.
var windowsCRT = artifact{
	Filename: "Microsoft.VC.14.44.17.14.CRT.Redist.X64.base.vsix", Size: 3224191,
	SHA256:   "4aaf54db0bfc9435f7c3660e1a00237a4b556042bfeea64bde44c2e0194e6ee5",
	Revision: "14.44.35211",
}

// Official v0.6.0 GitHub release assets. The compressed archive is the
// persistent unit of trust. Never search PATH, system libraries or other apps.
func nativeArchive(platform string) (artifact, bool) {
	var lane, digest string
	var size int64
	switch platform {
	case "darwin/arm64":
		lane, size, digest = "macos-arm64-metal", 2823711, "fd0449374270bf29e38669dbb503d9ab646b0ee6f04a6fff208f2e76c41bde2a"
	case "darwin/amd64":
		lane, size, digest = "macos-x86_64-cpu", 1913238, "0b5382a82b973c6d2bed58a6fb309af0eb863fc3296a220d5f548dc2c7c3967f"
	case "linux/amd64":
		lane, size, digest = "linux-x86_64-cpu-vulkan", 22614272, "6c5825c73f98f7413c66450fabb31e9c3213434f9491356aa78e09ea8964da6d"
	case "linux/arm64":
		lane, size, digest = "linux-aarch64-cpu-vulkan", 18271700, "22f68478b923c78cb3a9bd2e7a014dc3f978397db81cffc379d47c53299184f4"
	case "windows/amd64":
		lane, size, digest = "windows-x86_64-cpu-vulkan", 18044508, "d30604227513b5b6545544940806379b5d4e2349efd47265d4db6611cdab453f"
	default:
		return artifact{}, false
	}
	return artifact{
		Filename: "transcribe-native-" + engineVersion + "-" + lane + ".tar.gz",
		SHA256:   digest, Size: size, Revision: "v" + engineVersion,
	}, true
}

func catalog(o Options) ([]artifact, State) {
	engine, ok := nativeArchive(runtime.GOOS + "/" + runtime.GOARCH)
	info := State{
		ID: config.DefaultSpeechModel, Name: "Qwen3-ASR 0.6B · Q8_0", Engine: "transcribe.cpp", Version: engineVersion,
		Filename: qwen.Filename, Size: qwen.Size, SHA256: qwen.SHA256, Revision: qwen.Revision, Status: NotInstalled,
	}
	if !ok || !nativeEnabled || o.Model != info.ID {
		info.Status, info.Error = Unsupported, "unsupported_platform"
		if ok && !nativeEnabled {
			info.Error = "native_runtime_not_built"
		}
		if o.Model != info.ID {
			info.Error = "unknown_model"
		}
		return nil, info
	}
	var files []artifact
	if !bundled {
		files = append(files, engine)
	}
	if runtime.GOOS == "windows" {
		files = append(files, windowsCRT)
	}
	if o.VAD {
		files = append(files, silero)
	}
	files = append(files, qwen)
	for _, f := range files {
		info.TotalBytes += f.Size
	}
	return files, info
}

// Models only enumerates the compiled catalog, never directory contents.
func (m *Manager) Models() []ModelEntry {
	return []ModelEntry{
		{
			State:       m.Status(),
			License:     "Apache-2.0",
			Recommended: true,
			Languages: strings.Fields(
				"zh en yue ar de fr es pt id it ko ru th vi ja tr hi ms nl sv da fi pl cs fil fa el ro hu mk",
			),
		},
	}
}
