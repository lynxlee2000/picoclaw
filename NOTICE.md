# Third-party notices

PicoClaw was originally created and released by Sipeed as
[`sipeed/picoclaw`](https://github.com/sipeed/picoclaw) under the MIT License.

This repository, [`afjcjsbx/picoclaw`](https://github.com/afjcjsbx/picoclaw),
is an actively maintained community fork that continues upstream development
with fixes, dependency updates, and new features.

Both the original project and this fork are distributed under the MIT License.
See `LICENSE` for the copyright and permission terms.

## Local dictation

PicoBot desktop releases can include [transcribe.cpp v0.6.0](https://github.com/handy-computer/transcribe.cpp/tree/v0.6.0) (MIT). The native package includes its license and the notices for ggml, miniz and Silero VAD under `licenses/`. The Go binding uses [purego v0.11.3](https://github.com/ebitengine/purego/tree/v0.11.3) (Apache-2.0).

The Gateway downloads the weights separately on first use of local dictation. See the [Qwen3-ASR 0.6B license and notice](https://huggingface.co/handy-computer/Qwen3-ASR-0.6B-gguf/tree/7e7c69a577fa2725dfedbe34b5e999336e30a19b) (Apache-2.0) and [Silero VAD v6.2 license and notice](https://huggingface.co/handy-computer/silero-vad-v6.2-gguf/tree/a9b2d61c20ae4ddf3644edb34969e8185a485448) (MIT).

On Windows x64 the first install retrieves the Visual C++ 14.44.35211 CRT directly from Microsoft. It loads only the three release DLLs required by the engine from the private runtime folder. The installer does not redistribute the Microsoft package. See [Microsoft's redistribution guidance and license terms](https://learn.microsoft.com/en-us/cpp/windows/redistributing-visual-cpp-files/).
